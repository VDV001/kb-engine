import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

async function tabs(app) {
  const w = openDesktopPage(async () => Response.json({ hits: [], indexed: 0 }), { Tabs: async () => [], ...app })
  const get = id => w.document.getElementById(id)
  await new Promise(resolve => setTimeout(resolve, 0))
  get('open-prefs').click()
  w.document.querySelector('[data-go="prefs"]').click()
  return get
}

it('объясняет режим только для чтения, когда в окне нет сохранения вкладок', async () => {
  const get = await tabs({})
  expect(get('tab-reset').disabled).toBe(true)
  expect(get('tab-add-type').disabled).toBe(true)
  expect(get('tab-status').textContent).toContain('только просмотр')
})

it('из одной «Все» восстанавливает пять вкладок после записи и разрешает вернуть прежний выбор', async () => {
  let finish
  const SetTabs = vi.fn().mockImplementationOnce(() => new Promise(resolve => { finish = resolve })).mockResolvedValue(undefined)
  const get = await tabs({ SetTabs })
  expect(get('tab-status').textContent).toContain('только «Все»')
  get('tab-reset').click()
  await vi.waitFor(() => expect(SetTabs).toHaveBeenCalledOnce())
  expect(get('toast').textContent).not.toContain('восстановлены')
  finish()
  await vi.waitFor(() => expect(get('tab-status').textContent).toContain('восстановлены'))
  expect(SetTabs.mock.calls[0][0].map(t => t.name)).toEqual(['База знаний', 'Документы', 'Код', 'Картинки', 'Артефакты'])
  expect(get('tab-reset').disabled).toBe(true)
  get('undo').click()
  await vi.waitFor(() => expect(SetTabs).toHaveBeenLastCalledWith([]))
  expect(get('tab-list').children).toHaveLength(1)
})

it('при отказе возвращает «Все» без технического текста и ложного успеха', async () => {
  const get = await tabs({ SetTabs: async () => { throw Error('internal detail') } })
  get('tab-reset').click()
  await vi.waitFor(() => expect(get('tab-status').textContent).toContain('Не удалось сохранить'))
  expect(get('tab-list').children).toHaveLength(1)
  expect(get('settings').textContent).not.toContain('internal detail')
  expect(get('toast').textContent).not.toContain('восстановлены')
  expect(get('tab-reset').disabled).toBe(false)
})

it('ждёт загрузки сохранённых вкладок перед редактированием', async () => {
  let load
  const get = await tabs({ Tabs: () => new Promise(resolve => { load = resolve }), SetTabs: vi.fn() })
  expect(get('tab-add-type').disabled).toBe(true)
  expect(get('tab-status').textContent).toContain('Загружаем')
  load([])
  await vi.waitFor(() => expect(get('tab-reset').disabled).toBe(false))
  expect(get('tab-list').children).toHaveLength(1)
})

it('не затирает пользовательские вкладки при ошибке чтения', async () => {
  const get = await tabs({ Tabs: async () => { throw Error('file path') }, SetTabs: vi.fn() })
  expect(get('tab-status').textContent).toContain('Не удалось загрузить')
  expect(get('tab-list').querySelector('button:enabled')).toBeNull()
})

it('скрывает предыдущую отмену, пока сохраняется новая правка', async () => {
  const SetTabs = vi.fn().mockResolvedValueOnce(undefined).mockImplementationOnce(() => new Promise(() => {}))
  const get = await tabs({ SetTabs })
  get('tab-reset').click()
  await vi.waitFor(() => expect(get('undo')).toBeTruthy())
  get('tab-list').querySelector('[data-tab-del]').click()
  expect(get('toast').classList.contains('show')).toBe(false)
})

it('при отказе убирает временные поля даже во время ввода', async () => {
  let reject
  const get = await tabs({ SetTabs: () => new Promise((_, fail) => { reject = fail }) })
  get('tab-reset').click()
  const input = get('tab-list').querySelector('input')
  input.focus()
  await vi.waitFor(() => expect(reject).toBeTypeOf('function'))
  reject(Error('write failed'))
  await vi.waitFor(() => expect(get('tab-list').children).toHaveLength(1))
  expect(input.isConnected).toBe(false)
  expect(get('tab-status').textContent).toContain('Не удалось сохранить')
})

it('две неудачные записи и отказ чтения оставляют последний подтверждённый набор', async () => {
  const Tabs = vi.fn().mockResolvedValueOnce([]).mockRejectedValue(Error('read failed'))
  const SetTabs = vi.fn().mockRejectedValue(Error('write failed'))
  const get = await tabs({ Tabs, SetTabs })
  get('tab-reset').click()
  get('tab-list').querySelector('[data-tab-del]').click()
  await vi.waitFor(() => expect(Tabs).toHaveBeenCalledTimes(2))
  expect(SetTabs).toHaveBeenCalledTimes(2)
  expect(get('tab-list').children).toHaveLength(1)
  expect(get('tab-status').textContent).toContain('Не удалось сохранить')
})

it('сохраняет ввод в соседней вкладке при отказе предыдущей записи', async () => {
  const original = [{ name: 'Код', kind: 'type', value: 'code' }, { name: 'Документы', kind: 'type', value: 'doc' }]
  let reject
  const SetTabs = vi.fn(() => new Promise((_, fail) => { reject = fail }))
  const get = await tabs({ Tabs: async () => original, SetTabs })
  const list = get('tab-list')
  const a = list.querySelector('input')
  a.value = 'Новый код'
  a.dispatchEvent(new a.ownerDocument.defaultView.Event('change', { bubbles: true }))
  const b = list.querySelector('[data-tab-name="1"]')
  b.focus()
  b.value = 'Черновик'
  b.setSelectionRange(2, 5)
  // Chromium commits a dirty input as the list is replaced. JSDOM omits this event.
  const win = list.ownerDocument.defaultView
  const html = Object.getOwnPropertyDescriptor(win.Element.prototype, 'innerHTML')
  Object.defineProperty(list, 'innerHTML', {
    configurable: true,
    set(value) {
      if (b.isConnected && list.ownerDocument.activeElement === b) b.dispatchEvent(new win.Event('change', { bubbles: true }))
      html.set.call(this, value)
    },
  })
  await vi.waitFor(() => expect(reject).toBeTypeOf('function'))
  reject(Error('failed'))
  await vi.waitFor(() => expect(get('tab-status').textContent).toContain('Не удалось сохранить'))
  const active = list.ownerDocument.activeElement
  expect(SetTabs).toHaveBeenCalledOnce()
  expect(active.value).toBe('Черновик')
  expect([active.selectionStart, active.selectionEnd]).toEqual([2, 5])
})

it('не теряет вкладки, которые нельзя добавить заново, при сбросе и отмене', async () => {
  const old = [{ name: 'Архив', kind: 'source', value: 'gone' }, { name: 'Видео', kind: 'type', value: 'video' }]
  const SetTabs = vi.fn().mockResolvedValue(undefined)
  const get = await tabs({ Tabs: async () => old, SetTabs })
  get('tab-reset').click()
  await vi.waitFor(() => expect(get('undo')).toBeTruthy())
  expect(SetTabs.mock.calls[0][0].slice(5)).toEqual(old)
  expect(get('tab-reset').disabled).toBe(true)
  get('undo').click()
  await vi.waitFor(() => expect(SetTabs).toHaveBeenLastCalledWith(old))
})
