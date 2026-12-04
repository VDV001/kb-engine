import { getByRole, queryByRole } from '@testing-library/dom'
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
  const { document } = openDesktopPage(async () => Response.json({ indexed: 20, skipped: 0, hits: [] }), bindings)
  const button = name => getByRole(document.body, 'button', { name })
  const shown = name => vi.waitFor(() => button(name))
  return { bindings, document, button, shown, choose: async () => (await shown('Добавить папку')).click() }
}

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
  expect(ui.document.body.textContent).not.toContain('Введите часть имени или фразу из документа')

  building = false
  await vi.waitFor(() => expect(ui.document.body.textContent).toContain('Введите часть имени или фразу из документа'))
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
  await vi.waitFor(() => expect(ui.document.body.textContent).toContain('Введите часть имени или фразу из документа'))
  expect(ui.bindings.SetSources).toHaveBeenCalledTimes(2)
  expect(ui.bindings.SetSources.mock.calls[1][0].filter(row => row.path === path)).toHaveLength(1)
})

it('скрывает приглашение после перезапуска с подключённой папкой', async () => {
  const load = vi.fn(async () => ({ sources: [folder], exclude: [] }))
  const ui = openFirstFolder({ Sources: load })
  await vi.waitFor(() => expect(load).toHaveBeenCalled())
  expect(queryByRole(ui.document.body, 'button', { name: 'Добавить папку' })).toBeNull()
})
