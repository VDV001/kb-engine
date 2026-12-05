import { readFileSync } from 'node:fs'
import { runInContext } from 'node:vm'
import { getByRole, queryByRole } from '@testing-library/dom'
import { JSDOM } from 'jsdom'
import { expect, it, onTestFinished, vi } from 'vitest'

const read = name => readFileSync(`../desktop/frontend/${name}`, 'utf8')
const entry = { id: 'kb-1', title: 'Карточка договора' }
const catalog = { id: 'catalog', kind: 'catalog', name: 'Рабочая база', path: '/catalog.json', found: 1 }
const server = { id: 'remote', kind: 'server', name: 'Архив', url: 'https://archive.test', error: 'нет ответа', found: 0 }
const file = { path: '/docs/договор.pdf', name: 'договор.pdf', kind: 'doc', modified: '2026-12-01T00:00:00Z' }
const sources = (hits = [], rows = []) => Response.json({ hits, sources: rows })
const catalogHit = { entry, source: catalog.id }
const files = (hits = []) => Response.json({ indexed: 1, skipped: 0, hits })
const response = (status, body = '') => new Response(body, { status })

function openSearch(fetch, desktopMode = true) {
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
  if (desktopMode) {
    window.go = { main: { App: {
      Sources: async () => ({ sources: [], exclude: [] }),
      Tabs: async () => [{ name: 'Документы', kind: 'type', value: 'doc' }],
      Modules: async () => [],
      Accents: async () => ({ off: [] }),
      UpdateState: async () => ({}),
      ServerStates: async () => [],
      IndexStatus: async () => ({ indexed: 1, skipped: 0, building: false }),
    } } }
  }
  window.fetch = async (path, options) => {
    const url = new URL(path, window.location.href)
    const reply = fetch(url.pathname, url.searchParams.get('q'), options)
    return reply ?? (url.pathname === '/api/files/search' ? files() : Response.json({}))
  }
  for (const script of document.querySelectorAll('script[src]')) {
    const filename = script.getAttribute('src')
    runInContext(read(filename), dom.getInternalVMContext(), { filename })
  }

  const input = getByRole(document.body, 'searchbox')
  return {
    document,
    window: document.defaultView,
    input,
    results: document.querySelector('#results'),
    status: document.querySelector('#search-status-text'),
    type(query = 'договор') {
      input.value = query
      input.dispatchEvent(new window.Event('input', { bubbles: true }))
    },
  }
}

it('сохраняет документ базы при сбое файлового поиска и повторяет тот же запрос', async () => {
  const fileQueries = []
  let fileStatus = 500
  const ui = openSearch((path, query) => {
    if (path === '/api/sources/search') return sources([catalogHit], [catalog])
    if (path === '/api/files/search') {
      if (query === 'договор') fileQueries.push(query)
      return fileStatus === 500 ? response(500, 'сбой файлового индекса') : files([file])
    }
  })
  ui.type()

  await vi.waitFor(() => expect(ui.results.textContent).toContain(entry.title))
  expect(ui.document.querySelector('#indexing').hidden).toBe(true)
  expect(fileQueries).toEqual(['договор'])
  expect(ui.status.textContent).toContain('Проверены не все источники')
  expect(ui.status.textContent).toContain('поиск по файлам')

  fileStatus = 200
  getByRole(ui.document.body, 'button', { name: 'Повторить' }).click()

  await vi.waitFor(() => expect(ui.results.textContent).toContain(file.name))
  expect(ui.results.textContent).toContain(entry.title)
  expect(fileQueries).toEqual(['договор', 'договор'])
  expect(ui.input.value).toBe('договор')
  expect(ui.status.textContent).toBe('')
  expect(queryByRole(ui.document.body, 'button', { name: 'Повторить' })).toBeNull()
})

it('называет недоступный источник и ищет везде с тем же запросом', async () => {
  const search = vi.fn(path => {
    if (path === '/api/sources/search') return sources([catalogHit], [catalog, server])
  })
  const ui = openSearch(search)
  ui.type()
  await vi.waitFor(() => expect(ui.results.textContent).toContain(entry.title))
  getByRole(ui.document.body, 'button', { name: /Документы/ }).click()
  expect(ui.results.textContent).not.toContain(entry.title)
  expect(ui.status.textContent).toContain('Архив')
  expect(ui.status.textContent).not.toContain(server.error)

  getByRole(ui.document.body, 'button', { name: 'Искать везде' }).click()
  expect(ui.results.textContent).toContain(entry.title)
  expect(ui.status.textContent).toContain('Проверены не все источники')
  expect(ui.input.value).toBe('договор')
  expect(search.mock.calls.filter(([path]) => path === '/api/sources/search')).toHaveLength(1)
})

it.each([
  ['здоровая пустая выдача', () => sources(), () => files(), '', 'Ничего не нашлось'],
  ['неполная пустая выдача', () => sources(), () => response(500), 'Проверены не все источники', ''],
  ['полный сбой', () => response(500), () => response(503, 'temporarily unavailable'), 'Не удалось выполнить поиск', ''],
  ['единственный источник недоступен', () => sources([], [server]), () => files(), 'Не удалось выполнить поиск', ''],
  ['сборка индекса', () => sources(), () => response(503, 'file index is still building\n'), 'Индекс файлов собирается', ''],
])('различает состояние «%s»', async (_case, kb, fileSearch, message, empty) => {
  const ui = openSearch((path, query) => {
    if (path === '/api/sources/search') return kb()
    if (path === '/api/files/search' && query === 'договор') return fileSearch()
  })
  ui.type()
  await vi.waitFor(() => expect(ui.document.querySelector('#branch-label').textContent).toContain('договор'))
  await vi.waitFor(() => expect(ui.document.querySelector('#app').classList.contains('busy')).toBe(false))
  if (message) expect(ui.status.textContent).toContain(message)
  else expect(ui.status.textContent).toBe('')
  expect(ui.results.textContent).toBe(empty)
})

it.each([200, 500])('в браузере использует fallback и показывает его итог при HTTP %i', async status => {
  const ui = openSearch(path => (
    path === '/api/search' && status === 200 ? Response.json([entry]) : response(path === '/api/search' ? status : 404)
  ), false)
  ui.type()
  if (status === 200) {
    await vi.waitFor(() => expect(ui.results.textContent).toContain(entry.title))
    expect(ui.status.textContent).toBe('')
  } else {
    await vi.waitFor(() => expect(ui.status.textContent).toContain('Не удалось выполнить поиск'))
    expect(ui.status.textContent).not.toContain('поиск по файлам')
  }
})

it('отменяет прежний запрос при вводе и игнорирует его запоздалые результаты и ошибки', async () => {
  let finish
  let oldSignal
  const ui = openSearch((path, query, options) => {
    if (query === 'старый') {
      oldSignal = options.signal
      if (path === '/api/sources/search') return new Promise(resolve => { finish = resolve })
      return response(500)
    }
    if (path === '/api/sources/search') return sources([catalogHit], [catalog])
  })
  ui.type('старый')
  await vi.waitFor(() => expect(finish).toBeTypeOf('function'))

  ui.type()
  expect(oldSignal.aborted).toBe(true)
  await vi.waitFor(() => expect(ui.results.textContent).toContain(entry.title))

  finish(sources([{ entry: { id: 'old', title: 'Старая карточка' }, source: catalog.id }], [catalog]))
  await new Promise(resolve => setTimeout(resolve, 0))
  expect(ui.results.textContent).not.toContain('Старая карточка')
  expect(ui.status.textContent).toBe('')
})


it('показывает отдельный возраст создания и изменения файла с годами и днями', async () => {
  const ui = openSearch((path, query) => {
    if (path === '/api/sources/search') return sources()
    if (path === '/api/files/search' && query === 'договор') {
      return files([{ ...file, created: '2023-11-17T12:00:00Z', modified: '2026-12-01T12:00:00Z' }])
    }
    if (path === '/api/files/read') return Response.json({ text: 'Текст договора' })
  })
  ui.window.Date.now = () => new Date('2026-12-04T12:00:00Z').getTime()
  ui.type()
  await vi.waitFor(() => expect(ui.results.textContent).toContain('Создан 3 года и 17 дней назад'))
  expect(ui.results.textContent).toContain('Изменен 3 дня назад')
  expect(ui.results.querySelector('time[datetime="2023-11-17T12:00:00Z"]')).not.toBeNull()
})
