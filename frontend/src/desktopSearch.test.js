import { readFileSync } from 'node:fs'
import { runInContext } from 'node:vm'
import { getByRole, queryByRole, queryByText } from '@testing-library/dom'
import { JSDOM } from 'jsdom'
import { expect, it, vi } from 'vitest'

const desktop = '../desktop/frontend'
const read = name => readFileSync(`${desktop}/${name}`, 'utf8')

it('сохраняет документ базы при сбое файлового поиска и повторяет тот же запрос', async () => {
  const dom = new JSDOM(read('index.html'), {
    url: 'https://dvk.test/',
    runScripts: 'outside-only',
    pretendToBeVisual: true,
  })
  const { window } = dom
  const { document } = window
  const fileQueries = []
  let fileStatus = 500

  try {
    window.ResizeObserver = class { observe() {} }
    Object.defineProperty(document, 'fonts', { value: { ready: Promise.resolve() } })
    window.HTMLElement.prototype.scrollIntoView = () => {}
    window.matchMedia = () => ({ matches: false, addEventListener() {}, addListener() {} })
    window.go = { main: { App: {
      Sources: async () => ({ sources: [], exclude: [] }),
      Tabs: async () => [],
      Modules: async () => [],
      Accents: async () => ({ off: [] }),
      UpdateState: async () => ({}),
      ServerStates: async () => [],
      IndexStatus: async () => ({ indexed: 1, skipped: 0, building: false }),
    } } }
    window.fetch = async path => {
      const url = new URL(path, window.location.href)
      const query = url.searchParams.get('q')
      if (url.pathname === '/api/sources/search') {
        return Response.json({
          hits: [{ entry: { id: 'kb-1', title: 'Карточка договора' }, source: 'catalog' }],
          sources: [],
        })
      }
      if (url.pathname === '/api/files/search' && query === 'договор') {
        fileQueries.push(query)
        if (fileStatus === 500) return new Response('сбой файлового индекса', { status: 500 })
        return Response.json({ hits: [{ path: '/docs/договор.pdf', name: 'договор.pdf', kind: 'doc' }] })
      }
      return Response.json({ indexed: 1, skipped: 0, hits: [] })
    }
    for (const script of document.querySelectorAll('script[src]')) {
      const filename = script.getAttribute('src')
      runInContext(read(filename), dom.getInternalVMContext(), { filename })
    }

    const input = getByRole(document.body, 'searchbox')
    input.value = 'договор'
    input.dispatchEvent(new window.Event('input', { bubbles: true }))

    const results = document.querySelector('#results')
    await vi.waitFor(() => expect(results.textContent).toContain('Карточка договора'))
    expect(fileQueries).toEqual(['договор'])
    expect(queryByText(document.body, /Проверены не все источники/), 'видна пометка о неполной выдаче').not.toBeNull()
    expect(queryByText(document.body, /поиск по файлам/i)).not.toBeNull()

    fileStatus = 200
    getByRole(document.body, 'button', { name: 'Повторить' }).click()

    await vi.waitFor(() => expect(results.textContent).toContain('договор.pdf'))
    expect(results.textContent).toContain('Карточка договора')
    expect(fileQueries).toEqual(['договор', 'договор'])
    expect(input.value).toBe('договор')
    expect(queryByRole(document.body, 'button', { name: 'Повторить' })).toBeNull()
  } finally {
    window.close()
  }
})
