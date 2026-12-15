// Compare two built directories on one Chromium/runner. No route interception:
// Playwright routes disable the HTTP cache. Only synthetic responses are served.
const assert = require('node:assert/strict')
const { createServer } = require('node:http')
const { readFileSync, readdirSync } = require('node:fs')
const { join } = require('node:path')
const { once } = require('node:events')
const { gzipSync } = require('node:zlib')
const { chromium } = require('playwright')

const data = {
  stats: { total: 0, by_category: {}, by_lifecycle: {} }, entries: [], audits: {}, duplicates: [],
  sources: { sources: [] }, graph: { nodes: [], edges: [] }, capabilities: [],
  finances: { accounts: [], transactions: [] }, engine: { sources: [{ flag: 'ledger', connected: true }] },
  now: { markdown: '## Пример\n\n| Раздел |\n|---|\n| Материалы |' },
}

function serve(dir) {
  const assets = new Map(['index.html', 'favicon.svg', ...readdirSync(join(dir, 'assets')).map(f => 'assets/' + f)]
    .map(path => [path, readFileSync(join(dir, path))]))
  const types = { html: 'text/html', js: 'text/javascript', css: 'text/css', svg: 'image/svg+xml', woff2: 'font/woff2' }
  return createServer((req, res) => {
    const path = new URL(req.url, 'http://localhost').pathname
    const embedded = path.startsWith('/app/')
    const file = path.slice(embedded ? 5 : 1) || 'index.html'
    if (file.startsWith('api/')) {
      res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' })
      return res.end(JSON.stringify(data[file.slice(4)] ?? {}))
    }
    if (!assets.has(file)) { res.writeHead(404); return res.end() }
    // spaHandler sets cache policy. serveAppUI has no explicit asset cache header.
    if (!embedded) res.setHeader('Cache-Control', file.startsWith('assets/') ? 'public, max-age=31536000, immutable' : 'no-cache')
    res.setHeader('Content-Type', types[file.split('.').pop()])
    res.setHeader('Content-Security-Policy', "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:")
    res.end(assets.get(file))
  })
}

async function sample(browser, origin, path, dir, candidate) {
  const ctx = await browser.newContext({ viewport: { width: 1920, height: 1000 } })
  const errors = []
  ctx.on('page', p => p.on('pageerror', e => errors.push(e.message)))
  await ctx.addInitScript(() => {
    const start = new MutationObserver(() => {
      if (!window.readyAt && document.querySelector('main h1, main button[aria-expanded]')) window.readyAt = performance.now()
      if (!window.markdownAt && document.querySelector('.now-prose td')) window.markdownAt = performance.now()
    })
    start.observe(document, { childList: true, subtree: true })
  })
  try {
    const results = []
    for (const cache of ['cold', 'repeat']) {
      const page = await ctx.newPage()
      page.setDefaultTimeout(10000)
      await page.goto(origin + path)
      await page.waitForFunction(() => window.readyAt)
      const { ready, scripts, resources } = await page.evaluate(() => {
        const resources = performance.getEntriesByType('resource')
        return { ready: window.readyAt,
          scripts: resources.filter(r => r.name.endsWith('.js')).map(r => [new URL(r.name).pathname.split('/').pop(), r.transferSize]),
          resources: resources.map(r => new URL(r.name).pathname) }
      })
      assert.equal(scripts.length, 1)
      if (cache === 'repeat' && path === '/') assert.equal(scripts[0][1], 0, 'web JS cache miss')
      const entry = readFileSync(join(dir, 'assets', scripts[0][0]))
      if (candidate) assert.ok(entry.length < 500000, 'review initial JS size before raising the budget')
      const start = await page.evaluate(() => {
        const button = [...document.querySelectorAll('nav button')].find(b => b.textContent === 'Now')
        const t = performance.now()
        button.click()
        return t
      })
      await page.waitForFunction(() => window.markdownAt)
      const now = await page.evaluate(() => window.markdownAt)
      const requested = await page.evaluate(() => performance.getEntriesByType('resource').filter(r => r.name.endsWith('.js')).map(r => new URL(r.name).pathname))
      if (candidate) assert.ok(requested.some(s => s.includes('/NowMarkdown-')), 'missing deferred asset')
      assert.equal(await page.locator('.now-prose td').innerText(), 'Материалы')
      results.push({ cache, ready, now: now - start, bytes: entry.length, gzip: gzipSync(entry).length,
        transfer: scripts[0][1], resources, requested })
      await page.close()
    }
    assert.deepEqual(errors, [])
    return results
  } finally { await ctx.close() }
}

async function directOpen(browser, origin, path) {
  // No cache or cookies from the timings. A fresh profile must fetch both scripts.
  const page = await browser.newPage()
  try {
    page.setDefaultTimeout(10000)
    const external = []
    page.on('request', r => { if (new URL(r.url()).origin !== origin) external.push(r.url()) })
    await page.goto(origin + path.split('?')[0] + '?tab=now')
    await page.waitForSelector('.now-prose td')
    await page.reload()
    await page.waitForSelector('.now-prose td')
    assert.deepEqual(external, [])
  } finally { await page.close() }
}

async function run() {
  const dirs = process.argv.slice(2)
  assert.equal(dirs.length, 2, 'pass baseline and candidate dist directories')
  const browser = await chromium.launch()
  const servers = dirs.map(serve)
  try {
    const origins = await Promise.all(servers.map(async s => {
      s.listen(0, '127.0.0.1')
      await once(s, 'listening')
      return 'http://127.0.0.1:' + s.address().port
    }))
    console.log('Environment', process.version, browser.version())
    const samples = []
    for (const path of ['/', '/app/?tab=finances']) {
      for (const origin of origins) await directOpen(browser, origin, path)
      for (let i = 0; i < 7; i++) {
        for (const v of i % 2 ? [1, 0] : [0, 1]) {
          for (const row of await sample(browser, origins[v], path, dirs[v], v === 1)) {
            const point = { path, variant: v ? 'candidate' : 'baseline', ...row }
            samples.push(point)
            console.log('sample', JSON.stringify(point))
          }
        }
      }
    }
    const median = arr => arr.sort((a, b) => a - b)[Math.floor(arr.length / 2)]
    for (const key of new Set(samples.map(x => [x.path, x.variant, x.cache].join(' ')))) {
      const rows = samples.filter(x => [x.path, x.variant, x.cache].join(' ') === key)
      console.log('median', key, ...['bytes', 'gzip', 'transfer', 'ready', 'now'].map(k => median(rows.map(r => r[k])).toFixed(1)))
    }
  } finally {
    for (const server of servers) server.close()
    await browser.close()
  }
}
run().catch(e => { console.error(e); process.exitCode = 1 })
