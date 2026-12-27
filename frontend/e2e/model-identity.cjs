// Manual picker fixture. Use an existing Playwright installation, see README.md.
// Open the chip, search by name, press Enter, reload and reopen the chip.
// Set sessionStorage.collision = '1' in DevTools and reopen to test a duplicate.
const { join, resolve } = require('node:path')
const { chromium } = require('playwright')

async function main() {
  const browser = await chromium.launch({ headless: false, executablePath: process.env.DVK_CHROMIUM_BIN })
  try {
    const page = await browser.newPage({ serviceWorkers: 'block' })
    const root = resolve(__dirname, '../../desktop/frontend')
    const reportStyle = resolve(__dirname, '../../internal/adapter/marketledger/web/style.css')
    const site = 'https://dvk.test/'
    await page.route('**/*', route => {
      const url = new URL(route.request().url())
      if (url.origin !== new URL(site).origin) return route.abort()
      if (url.pathname === '/market-report/style.css') return route.fulfill({ path: reportStyle })
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: { hits: [], indexed: 0, skipped: 0 } })
      const file = join(root, url.pathname === '/' ? 'index.html' : url.pathname)
      if (!file.startsWith(root + '/')) return route.abort()
      return route.fulfill({ path: file })
    })
    await page.addInitScript(() => {
      const name = 'Muse Ember 1.1'
      const item = { id: 'meta/muse-ember-1.1', name, catalog: true, in: '0.07', out: '0.35' }
      const model = () => sessionStorage.model || name
      const empty = async () => []
      window.go = { main: { App: {
        AppVersion: async () => 'demo', UpdateState: async () => ({}),
        Tabs: empty, Modules: async () => [{ id: 'chat', enabled: true }], Accents: async () => ({ off: [] }),
        Sources: async () => ({ sources: [], exclude: [] }), ServerStates: empty,
        IndexStatus: async () => ({ indexed: 0, skipped: 0 }), Connections: empty,
        Chats: empty, ChatDraft: async () => '', Portrait: async () => ({}),
        ChatSettings: async () => ({ url: 'https://text.test/v1', model: model() }),
        ChatModels: async () => {
          const all = [item]
          if (sessionStorage.collision) all.push({ ...item, id: 'other/muse-ember-1.1', in: '1', out: '2' })
          return { gateway: true, current: model(), recent: [item], all, phone: [name], second: name }
        },
        SetChatModel: async id => { sessionStorage.model = id },
        Ask: async () => { throw new Error('Для проверки достаточно выбора модели') },
      } } }
    })
    await page.goto(site)
    await page.locator('button[data-tab="module:chat"]:visible').first().click()
    await page.locator('#chat-model-chip').click()
    await page.locator('#md-q').waitFor()
    await page.pause()
  } finally {
    await browser.close()
  }
}

main().catch(err => { console.error(err); process.exitCode = 1 })
