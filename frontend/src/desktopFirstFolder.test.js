import { getByRole, queryByRole, waitFor, within } from '@testing-library/dom'
import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

const path = '/Users/example/Материалы'
const folder = { id: 'folder-1', kind: 'folder', name: '', path, enabled: true, state: 'ok', count: 2 }
const disabled = { id: 'catalog-1', kind: 'catalog', path: '/tmp/catalog.json', enabled: false }

function openFirstFolder(overrides = {}) {
  const sources = { sources: [disabled], exclude: ['cache'] }
  const bindings = {
    Sources: vi.fn(async () => sources),
    PickFolder: vi.fn(async () => path),
    SetSources: vi.fn(async () => { sources.sources = [disabled, folder] }),
    IndexStatus: vi.fn(async () => ({ building: false, indexed: 20, skipped: 0 })),
    ...overrides,
  }
  const window = openDesktopPage(async () => Response.json({ indexed: 20, skipped: 0, hits: [] }), bindings)
  const { document } = window
  const panel = document.getElementById('first-folder')
  const actions = within(panel)
  const button = name => actions.getByRole('button', { name })
  // Пока меняется hidden, не строим диагностику всего документа на каждой попытке.
  const shown = name => waitFor(() => {
    const action = actions.queryByRole('button', { name })
    if (!action) throw new Error(`В приглашении нет кнопки «${name}»`)
    return action
  }, { container: panel })
  return { bindings, window, document, button, shown, choose: async () => (await shown('Добавить папку')).click() }
}

it('выбирает кнопку в приглашении, даже если снаружи есть одноимённая', async () => {
  const ui = openFirstFolder()
  const other = ui.document.createElement('button')
  other.textContent = 'Добавить папку'
  ui.document.body.prepend(other)

  await ui.choose()
  expect(ui.bindings.PickFolder).toHaveBeenCalledTimes(1)
  expect(ui.bindings.SetSources).not.toHaveBeenCalled()
})

it('отмена системного выбора оставляет начальный экран и конфигурацию', async () => {
  const ui = openFirstFolder({ PickFolder: vi.fn(async () => '') })
  await ui.choose()
  await vi.waitFor(() => expect(ui.document.activeElement).toBe(ui.button('Добавить папку')))
  expect(ui.bindings.PickFolder).toHaveBeenCalledTimes(1)
  expect(ui.bindings.SetSources).not.toHaveBeenCalled()
})

it('ждёт сборку добавленной папки, сохраняет исключения и переводит фокус в поиск', async () => {
  let building = true
  const status = vi.fn(async () => ({ building, indexed: 20, skipped: 0 }))
  const ui = openFirstFolder({ IndexStatus: status })
  await ui.choose()
  expect(ui.bindings.SetSources).not.toHaveBeenCalled()
  expect(await ui.shown('Подключить папку')).toBeTruthy()
  expect(ui.document.body.textContent).toContain('Материалы')
  ui.button('Подключить папку').click()
  await vi.waitFor(() => expect(status).toHaveBeenCalled())
  expect(ui.bindings.SetSources).toHaveBeenCalledTimes(1)
  const [next, exclude, tokens] = ui.bindings.SetSources.mock.calls[0]
  expect(next).toEqual([expect.objectContaining(disabled), expect.objectContaining({ path, enabled: true })])
  expect(exclude).toEqual(['cache'])
  expect(tokens).toEqual({})
  expect(ui.document.body.textContent).toContain('Ищем документы в папке')
  expect(ui.document.body.textContent).not.toContain('Введите слово из имени или фразу из документа')

  building = false
  await vi.waitFor(() => expect(ui.document.body.textContent).toContain('Введите слово из имени или фразу из документа'))
  expect(ui.document.activeElement).toBe(getByRole(ui.document.body, 'searchbox'))
  expect(queryByRole(ui.document.body, 'button', { name: 'Добавить папку' })).toBeNull()
})

it('после отказа сборки повторяет проверку без добавления второго источника', async () => {
  let error = 'сбой индекса'
  const ui = openFirstFolder({ IndexStatus: vi.fn(async () => ({ building: false, indexed: 20, skipped: 0, error })) })
  await ui.choose()
  ;(await ui.shown('Подключить папку')).click()
  const retry = await ui.shown('Повторить проверку')
  expect(ui.document.body.textContent).toContain(error)
  error = ''
  retry.click()
  await vi.waitFor(() => expect(ui.document.body.textContent).toContain('Введите слово из имени или фразу из документа'))
  expect(ui.bindings.SetSources).toHaveBeenCalledTimes(2)
  expect(ui.bindings.SetSources.mock.calls[1][0].filter(row => row.path === path)).toHaveLength(1)
})

it('скрывает приглашение после перезапуска с подключённой папкой', async () => {
  const load = vi.fn(async () => ({ sources: [folder], exclude: [] }))
  const ui = openFirstFolder({ Sources: load })
  await vi.waitFor(() => expect(load).toHaveBeenCalled())
  expect(queryByRole(ui.document.body, 'button', { name: 'Добавить папку' })).toBeNull()
})

it('отмена подтверждения возвращает приглашение без сохранения', async () => {
  const ui = openFirstFolder()
  await ui.choose()
  await ui.shown('Подключить папку')
  ui.button('Отмена').click()
  expect(ui.document.activeElement).toBe(ui.button('Добавить папку'))
  expect(ui.bindings.SetSources).not.toHaveBeenCalled()
})

it('явно показывает ошибку чтения источников, пока конфигурация недоступна', async () => {
  const Sources = vi.fn()
    .mockRejectedValueOnce(new Error('Доступ к настройкам запрещён'))
    .mockResolvedValue({ sources: [], exclude: [] })
  const ui = openFirstFolder({ Sources })
  const retry = await ui.shown('Повторить проверку')
  expect(queryByRole(ui.document.body, 'button', { name: 'Добавить папку' })).toBeNull()
  expect(ui.document.querySelector('#first-folder-status').textContent).toContain('Доступ к настройкам запрещён')
  retry.click()
  await ui.shown('Добавить папку')
})

it('показывает варианты действий для пустой папки и для ошибки доступа', async () => {
  let asSaved = false
  const ui = openFirstFolder({
    Sources: vi.fn(async () => ({ sources: asSaved ? [{ ...folder, count: 0 }] : [], exclude: [] })),
    SetSources: vi.fn()
      .mockRejectedValueOnce(new Error('Доступ к папке запрещён'))
      .mockImplementation(async () => { asSaved = true }),
  })
  await ui.choose()
  await ui.shown('Подключить папку')
  ui.button('Подключить папку').click()
  const retry = await ui.shown('Повторить проверку')
  expect(ui.document.querySelector('#first-folder-status').textContent).toContain('Доступ к папке запрещён')
  retry.click()
  const status = ui.document.querySelector('#first-folder-status')
  await vi.waitFor(() => expect(status.textContent).toContain('нет документов, доступных для поиска'))
  expect(ui.button('Выбрать другую папку')).toBeTruthy()
  expect(ui.button('Открыть источники')).toBeTruthy()
})

it('отклоняет уже подключённую папку перед записью', async () => {
  const Sources = vi.fn()
    .mockResolvedValueOnce({ sources: [], exclude: [] })
    .mockResolvedValue({ sources: [folder], exclude: [] })
  const ui = openFirstFolder({ Sources })
  await ui.choose()
  await ui.shown('Подключить папку')
  ui.button('Подключить папку').click()
  await vi.waitFor(() => expect(ui.document.querySelector('#first-folder-status').textContent).toContain('Эта папка уже подключена'))
  expect(ui.bindings.SetSources).not.toHaveBeenCalled()
})


it('оставляет обработку PDF в фоне и не называет папку пустой до её завершения', async () => {
  let added = false
  let extracting = true
  const ui = openFirstFolder({
    Sources: async () => ({ sources: added ? [{ ...folder, count: extracting ? 0 : 1 }] : [], exclude: [] }),
    SetSources: async () => { added = true },
    IndexStatus: async () => ({ building: false, extracting, indexed: extracting ? 0 : 1, skipped: 0 }),
  })
  await ui.choose()
  await ui.shown('Подключить папку')
  ui.button('Подключить папку').click()
  const status = ui.document.querySelector('#first-folder-status')
  await vi.waitFor(() => expect(status.textContent).toContain('Обработка PDF и изображений продолжается в фоне'))
  expect(status.textContent).not.toContain('нет документов')
  expect(ui.document.activeElement).toBe(getByRole(ui.document.body, 'searchbox'))

  extracting = false
  await ui.window.pollIndex()
  expect(status.textContent).toContain('Введите слово из имени или фразу из документа')
})


it('возвращает в панель источников и сохраняет черновик с удалённой последней строкой', async () => {
  const ui = openFirstFolder()
  const $ = selector => ui.document.querySelector(selector)
  await ui.shown('Добавить папку')
  $('#open-settings').click()
  await vi.waitFor(() => expect($('#sources [data-del]')).not.toBeNull())
  $('#sources [data-del]').click()
  $('#sources [data-dodel]').click()
  $('#close-settings').click()

  await ui.choose()
  expect($('#settings').classList.contains('open')).toBe(true)
  expect($('#sources [data-key]')).toBeNull()
  expect(ui.bindings.PickFolder).not.toHaveBeenCalled()
  expect(ui.bindings.SetSources).not.toHaveBeenCalled()
})
