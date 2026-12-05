import { readFileSync } from 'node:fs'
import { runInContext } from 'node:vm'
import { JSDOM } from 'jsdom'
import { onTestFinished } from 'vitest'

const read = name => readFileSync(`../desktop/frontend/${name}`, 'utf8')

export function openDesktopPage(fetch, app = {}) {
  const dom = new JSDOM(read('index.html'), {
    url: 'https://dvk.test/',
    runScripts: 'outside-only',
    pretendToBeVisual: true,
  })
  const { window } = dom
  const { document } = window
  onTestFinished(() => window.close())

  window.ResizeObserver = class { observe() {} }
  Object.defineProperty(document, 'fonts', { value: { ready: Promise.resolve() } })
  window.HTMLElement.prototype.scrollIntoView = () => {}
  window.matchMedia = () => ({ matches: false, addEventListener() {}, addListener() {} })
  if (app !== null) {
    window.go = { main: { App: {
      Sources: async () => ({ sources: [], exclude: [] }),
      Tabs: async () => [{ name: 'Документы', kind: 'type', value: 'doc' }],
      Modules: async () => [],
      Accents: async () => ({ off: [] }),
      UpdateState: async () => ({}),
      ServerStates: async () => [],
      IndexStatus: async () => ({ indexed: 1, skipped: 0, building: false }),
      ...app,
    } } }
  }
  window.fetch = fetch
  for (const script of document.querySelectorAll('script[src]')) {
    const filename = script.getAttribute('src')
    runInContext(read(filename), dom.getInternalVMContext(), { filename })
  }

  return window
}
