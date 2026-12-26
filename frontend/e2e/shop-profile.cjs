// Профиль магазина на синтетических данных, #1000. Команда запуска в README.md.
const { chromium } = require('playwright')
const { join } = require('node:path')
const assert = require('node:assert/strict')
const run = async (page) => {
  const context = await page
    .context()
    .browser()
    .newContext({
      viewport: { width: 1280, height: 860 },
      colorScheme: 'light',
      reducedMotion: 'reduce',
      serviceWorkers: 'block',
    })
  try {
    const page = await context.newPage()
    await page.bringToFront()
    page.setDefaultTimeout(4500)
    const errors = []
    page.on('pageerror', (e) => errors.push(e.message))
    await page.addInitScript(() => {
      window.go = {
        main: {
          App: {
            MarketsManagementOzonAccounts: async () => [],
            Sources: async () => ({ sources: [], exclude: [] }),
            Tabs: async () => [],
            Modules: async () =>
              'chat finances stats access memory browser markets help'
                .split(' ')
                .map((id) => ({ id, enabled: true })),
            Accents: async () => ({ off: [] }),
            UpdateState: async () => ({}),
            IndexStatus: async () => ({ indexed: 1, skipped: 0, building: false }),
            ServerStates: async () => [],
            Connections: async () => [],
            ChatSettings: async () => ({ url: 'https://text.example/v1', model: 'example/text' }),
            Portrait: async () => ({}),
            Chats: async () => [],
          },
        },
      }
    })
    await context.route('**/*', (route) => {
      const url = new URL(route.request().url())
      if (url.origin !== 'https://dvk.test') return route.abort()
      const path = url.pathname,
        base = join(__dirname, '../..') + '/'
      const file = (s) => route.fulfill({ path: base + s }).catch(() => route.abort())
      if (path === '/browser/') return file('internal/adapter/cdpbrowser/start.html')
      if (path === '/app/' || path.startsWith('/app/assets/'))
        return file('frontend/dist/' + (path === '/app/' ? 'index.html' : path.slice(5)))
      if (['/market-report/', '/market-report/app.js', '/market-report/style.css'].includes(path))
        return file('internal/adapter/marketledger/web/' + (path.split('/').pop() || 'index.html'))
      if (path.startsWith('/market-report/')) return route.fulfill({ json: {} })
      if (path.startsWith('/app/api/'))
        return route.fulfill({ status: 503, json: { error: 'Сервис недоступен' } })
      if (path.startsWith('/api/')) return route.fulfill({ json: { indexed: 1, skipped: 0, hits: [] } })
      if (path === '/favicon.ico') return route.abort()
      return file('desktop/frontend' + (path === '/' ? '/index.html' : path))
    })
    // Expose the actual input handlers and table without a Seller account or a backend.
    const seedShop = (n) => {
      sh.v = {
        source: 'ozon',
        path: 'test',
        hints: {},
        products: Array.from({ length: n }, (_, i) => ({
          sku: String(300000 + i).padStart(10, '0'),
          article: i % 13 === 0 ? '' : 'DVK-' + String(i).padStart(5, '0'),
          name:
            (i % 17 === 0 ? 'Ёлка ' : 'Товар ') +
            String(i).padStart(5, '0') +
            ' ' +
            (i % 5 === 0 ? 'Футболка Синяя ' : 'Костюм Светлый ') +
            (i % 7 === 0 ? 'новаяколлекция'.repeat(5) : ''),
          ordered: i % 79,
          issues: [],
          stock: 10,
          buyout: 0,
          refuse: 0,
          cancel: 0,
          orderedSum: 0,
          reviews: 0,
          delivered: 0,
          boughtOut: 0,
          refused: 0,
          returned: 0,
          cancelled: 0,
          profit: i % 9 === 0 ? null : 150 - (i % 187),
        })),
      }
      Object.assign(sh, { q: '', sel: 0, sort: 'ordered', dir: -1, only: null, issue: '' })
      for (const id of ['sh-grid', 'sh-filters', 'sh-results', 'mk-shop'])
        document.getElementById(id).hidden = false
      shTable()
    }
    const phases = []
    const numbers = process.argv.length > 2 ? process.argv.slice(2).map(Number) : [1500, 5000, 10000],
      samples = [],
      long = []
    for (const n of numbers) {
      assert.ok(Number.isSafeInteger(n) && n >= 1500 && n <= 10000, 'size 1500..10000')
      await page.goto('https://dvk.test/')
      await page.click('[data-tab="module:markets"]')
      await page.click('[data-mk-tab="shop"]')
      const q = page.locator('#sh-q')
      await page.evaluate(seedShop, n)
      await q.waitFor({ state: 'visible' })
      await page.evaluate(() => {
        window.shopLong = []
        window.activeShop = null
        new PerformanceObserver((list) =>
          shopLong.push(...list.getEntries().map((e) => [e.startTime, e.duration])),
        ).observe({ type: 'longtask', buffered: false })
        const old = { list: shList, card: shCard, table: shTable }

        const wrap = (name, f) =>
          function (...a) {
            const s = performance.now()
            try {
              return f(...a)
            } finally {
              if (activeShop) activeShop[name] += performance.now() - s
            }
          }
        shList = wrap('list', old.list)
        shCard = wrap('card', old.card)
        shTable = wrap('table', old.table)
        const table = document.querySelector('#sh-table'),
          proto = Object.getOwnPropertyDescriptor(Element.prototype, 'innerHTML')
        // Measure the native setter separately, including cleanup of old nodes.
        Object.defineProperty(table, 'innerHTML', {
          get() {
            return proto.get.call(this)
          },
          set(v) {
            let t = performance.now()
            try {
              proto.set.call(this, v)
            } finally {
              if (activeShop) activeShop.dom += performance.now() - t
            }
          },
        })
        window.beginShop = () => {
          activeShop = {
            priorSelection: sh.sel,
            list: 0,
            card: 0,
            table: 0,
            dom: 0,
            first: null,
            last: null,
            count: 0,
          }
          shopLong.length = 0
        }
        for (const el of [document.querySelector('#sh-q'), table])
          for (const name of ['input', 'click'])
            el.addEventListener(
              name,
              (e) => {
                if (!activeShop) return
                if (e.type === 'click' && !e.target.closest('[data-sh-sort]')) return
                const now = performance.now()
                activeShop.first ??= now
                activeShop.last = now
                activeShop.count++
              },
              true,
            )
        window.endShop = async (which) => {
          // Two rAF callbacks bracket a rendering opportunity. This is not photon latency.
          const t = await new Promise((r) =>
            requestAnimationFrame(() => requestAnimationFrame(() => r(performance.now()))),
          )
          const a = activeShop
          activeShop = null
          await new Promise((resolve) => setTimeout(resolve, 0))
          const normalize = (s) => s.toLocaleLowerCase('ru').split('ё').join('е'),
            q = normalize(document.querySelector('#sh-q').value.trim()),
            v = sh.v.products
          const matches = v
            .map((p, i) => ({ p, i }))
            .filter(({ p }) => [p.name, p.article, p.sku].some((x) => normalize(x).includes(q)))
          const compare = (a, b) => {
            const k =
              which.startsWith('name') && which !== 'name'
                ? 'name'
                : which.startsWith('profit')
                  ? 'profit'
                  : sh.sort
            const direction = which.endsWith('Asc') ? 1 : which.endsWith('Desc') ? -1 : sh.dir
            if (k === 'name') return direction * a.p.name.localeCompare(b.p.name, 'ru')
            let x = a.p[k],
              y = b.p[k]
            if (k === 'profit' && (x == null || y == null)) return Number(x == null) - Number(y == null)
            return direction * ((x ?? 0) - (y ?? 0))
          }
          // Compare the rendered sequence and the selected item's card after timing.
          const expected = matches.sort(compare).map((r) => r.i),
            rows = [...table.querySelectorAll('tbody tr')],
            actual = rows.map((e) => Number(e.dataset.shN)),
            selected = table.querySelector('tbody [aria-selected="true"]')
          const heading = document.querySelector('#sh-card h3')?.textContent || ''
          const valid =
            sh.q.trim() === document.querySelector('#sh-q').value.trim() &&
            (which !== 'rapid' || q === 'елка') &&
            expected.length === actual.length &&
            expected.every((x, i) => {
              const first = rows[i].cells[0]
              return (
                x === actual[i] &&
                first.firstChild.textContent === v[x].name &&
                first.querySelector('.sku').textContent.includes(v[x].sku)
              )
            }) &&
            (expected.length
              ? Boolean(selected) &&
                Number(selected.dataset.shN) === sh.sel &&
                sh.sel === (expected.includes(a.priorSelection) ? a.priorSelection : expected[0]) &&
                heading === v[Number(selected.dataset.shN)].name
              : heading === '' && sh.sel === -1)
          return {
            ...a,
            firstFrame: a.first === null ? null : t - a.first,
            lastFrame: a.last === null ? null : t - a.last,
            valid,
            rows: actual.length,
            long: shopLong.filter((x) => x[0] + x[1] >= a.first && x[0] <= t).map((x) => x[1]),
            dir: sh.dir,
            sort: sh.sort,
          }
        }
      })
      const prof = await page.context().newCDPSession(page)
      await prof.send('Profiler.enable')
      await prof.send('Profiler.setSamplingInterval', { interval: 1000 })
      const selectors = { profit: '[data-sh-sort="profit"]', name: '[data-sh-sort="name"]' }
      const cases = [
        ['name', async () => q.pressSequentially('Фут', { delay: 8 })],
        ['sku', async () => q.fill('0000300231')],
        [
          'articlePaste',
          async () => {
            await q.focus()
            await page.evaluate(() => {
              let el = document.getElementById('sh-q')
              el.value = 'DVK-00012'
              el.dispatchEvent(
                new InputEvent('input', { bubbles: true, inputType: 'insertFromPaste', data: 'DVK-00012' }),
              )
            })
          },
        ],
        [
          'clearDelete',
          async () => {
            await q.fill('Футболка')
            await page.evaluate(() => beginShop())
            await q.press('ControlOrMeta+a')
            await q.press('Backspace')
          },
        ],
        ['miss', async () => q.fill('Нет такого 10000XYZ')],
        ['profitDesc', async () => page.click(selectors.profit)],
        ['profitAsc', async () => page.click(selectors.profit)],
        ['nameAsc', async () => page.click(selectors.name)],
        ['nameDesc', async () => page.click(selectors.name)],
        [
          'rapid',
          async () =>
            page.evaluate(() => {
              const el = document.querySelector('#sh-q')
              for (let s of ['к', 'ко', 'кос', 'Елка']) {
                el.value = s
                el.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText' }))
              }
            }),
        ],
      ]
      // Discard one warm-up for every operation and size.
      for (let i = 0; i <= 7; i++)
        for (const [caseName, f] of cases) {
          await q.fill('')
          if (caseName.endsWith('Asc') || caseName.endsWith('Desc'))
            await page.evaluate(
              ({ c }) => {
                sh.sort = c.startsWith('profit')
                  ? c === 'profitAsc'
                    ? 'profit'
                    : 'ordered'
                  : c === 'nameDesc'
                    ? 'name'
                    : 'ordered'
                sh.dir = c === 'profitAsc' ? -1 : 1
              },
              { c: caseName },
            )
          if (i === 7 && caseName === 'rapid') await prof.send('Profiler.start')
          await page.evaluate(() => beginShop())
          await f()
          const r = await page.evaluate((k) => endShop(k), caseName)
          if (caseName.endsWith('Asc') || caseName.endsWith('Desc')) {
            assert.equal(r.sort, caseName.startsWith('profit') ? 'profit' : 'name')
            assert.equal(r.dir, caseName.endsWith('Asc') ? 1 : -1)
          }
          assert.ok(r.valid && r.count && r.firstFrame !== null, JSON.stringify({ caseName, n, i, r }))
          if (i === 7 && caseName === 'rapid') {
            let profile = (await prof.send('Profiler.stop')).profile
            let counts = {}
            for (let id of profile.samples || []) {
              let name = profile.nodes.find((node) => node.id === id)?.callFrame.functionName || '(anonymous)'
              counts[name] = (counts[name] || 0) + 1
            }
            long.push([
              n,
              Object.entries(counts)
                .sort((a, b) => b[1] - a[1])
                .slice(0, 8),
            ])
          }

          if (i > 0) samples.push({ n, i, caseName, ...r })
        }
      // Separate warmed pass on the same catalog. Keep the timing hooks out of production.
      const detail = await page.evaluate(async () => {
        const table = document.querySelector('#sh-table'),
          query = document.querySelector('#sh-q')
        const saved = Array.prototype.sort,
          timed = []
        let sorting = 0
        const prior = shList
        for (const q of ['', 'фут', '0000300231']) {
          query.value = q
          query.dispatchEvent(new Event('input', { bubbles: true }))
          const reference = prior()
          for (let k = 0; k <= 7; k++) {
            sorting = 0
            const start = performance.now()
            let result
            try {
              Array.prototype.sort = function (...args) {
                const t = performance.now()
                try {
                  return saved.apply(this, args)
                } finally {
                  sorting += performance.now() - t
                }
              }
              result = prior()
            } finally {
              Array.prototype.sort = saved
            }
            const total = performance.now() - start
            if (result.length !== reference.length || result.some((v, i) => v !== reference[i]))
              throw Error('изменился состав выдачи')
            if (k) timed.push([q, total - sorting, sorting])
          }
        }
        const row = table.querySelector('tbody tr')
        if (!row || !row.innerText.includes('0000300231')) throw Error('SKU missing')
        query.focus()
        query.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
        if (query.value || sh.q || table.tBodies[0].rows.length !== sh.v.products.length) throw Error('Escape')
        if (sh.sel === 231) table.querySelector('[data-sh-n="232"]').click()
        if (sh.sel === 231) throw Error('select a different product first')
        const chosen = table.querySelector('tbody [data-sh-n="231"]')
        chosen.click()
        const verify = () => {
          const row = table.querySelector('tbody tr[aria-selected=true]')
          const h = document.querySelector('#sh-card h3')
          return row?.dataset.shN === '231' && h?.textContent === sh.v.products[231].name
        }
        if (!verify()) throw Error('selection')
        query.value = '000030023'
        query.dispatchEvent(new Event('input', { bubbles: true }))
        if (!verify()) throw Error('selection lost')
        query.value = '0000300232'
        query.dispatchEvent(new Event('input', { bubbles: true }))
        if (sh.sel !== 232 || document.querySelector('#sh-card h3')?.textContent !== sh.v.products[232].name)
          throw Error('stale selection')
        return timed
      })
      phases.push([n, detail])
    }
    assert.deepEqual(errors, [])
    const out = {
      samples,
      phases,

      long,
      errors,
      browser: page.context().browser().version(),
      ua: await page.evaluate(() => navigator.userAgent),
      viewport: page.viewportSize(),
    }
    return out
  } finally {
    await context.close()
  }
}
async function main() {
  const browser = await chromium.launch({
    headless: process.env.HEADED !== '1',
    executablePath: process.env.DVK_CHROMIUM_BIN,
  })
  try {
    console.log(JSON.stringify(await run(await browser.newPage())))
  } finally {
    await browser.close()
  }
}
main().catch((err) => {
  console.error(err)
  process.exitCode = 1
})
