import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

const settings = { model: 'one/chat', url: 'https://example.test/v1', hasKey: true }
const catalog = {
  supported: true, scope: 'connection', model: settings.model, mode: '', provider: '',
  providers: [
    { provider: 'A', availability: 'available', in: '0', out: '', cacheRead: '0.00000120', cacheWrite: '4' },
    { provider: 'B', availability: 'unavailable' },
    { provider: 'C', availability: 'unknown' },
  ],
}

async function setup(overrides = {}) {
  const api = {
    Ask: vi.fn(), Chats: async () => [], ChatDraft: async () => '', Portrait: async () => ({}),
    ChatSettings: vi.fn(async () => settings), SetChatSettings: vi.fn(),
    ImageSettings: async () => ({ model: '', url: '' }), SetImageSettings: vi.fn(),
    ChatProviderRouting: vi.fn(async () => catalog), SetChatProviderRouting: vi.fn(async scope => scope + '-next'),
    ...overrides,
  }
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), api)
  const el = selector => win.document.querySelector(selector)
  const change = (id, value) => {
    el(id).value = value
    el(id).dispatchEvent(new win.Event('change', { bubbles: true }))
  }
  await new Promise(resolve => win.setTimeout(resolve, 0))
  return { win, el, api, change }
}

it('читает каталог только в открытых настройках чата и игнорирует ответ прошлого подключения', async () => {
  const load = Promise.withResolvers()
  const { win, api, el } = await setup({ ChatProviderRouting: vi.fn().mockReturnValueOnce(load.promise).mockResolvedValue(catalog) })
  await win.openSettings('prefs')
  expect(api.ChatSettings).not.toHaveBeenCalled()
  win.showModule('chat')
  await vi.waitFor(() => expect(el('#chat-model-chip').textContent).toBe('chat'))
  expect(api.ChatProviderRouting).not.toHaveBeenCalled()
  await win.openSettings('chat')
  expect(el('#routing-status').textContent).toContain('Загружаю')
  el('#close-settings').click()
  await win.openSettings('chat')
  load.resolve({ ...catalog, scope: 'old', mode: 'strict', provider: 'B' })
  await load.promise
  expect(el('#chat-route').value).toBe('')
  expect(api.ChatProviderRouting).toHaveBeenCalledTimes(2)
})

it.each(['#chat-name', '#chat-url', '#chat-key'])('отменяет чтение при правке %s, даже после возврата', async id => {
  const load = Promise.withResolvers()
  const { win, api, el, change } = await setup({ ChatProviderRouting: vi.fn().mockReturnValueOnce(load.promise).mockResolvedValue(catalog) })
  await win.openSettings('chat')
  const old = el(id).value
  change(id, 'edited')
  expect(el('#chat-routing').hidden).toBe(true)
  change(id, old)
  await vi.waitFor(() => expect(el('#routing-provider').options).toHaveLength(4))
  load.resolve({ ...catalog, scope: 'stale', provider: 'A', mode: 'prefer' })
  await load.promise
  change('#routing-provider', 'A')
  el('#routing-save').click()
  expect(api.SetChatProviderRouting).toHaveBeenCalledExactlyOnceWith('connection', settings.model, 'prefer', 'A')
})

it('показывает четыре ставки и подсказки, сохраняет только маршрут, допускает сброс', async () => {
  const { win, api, el, change } = await setup()
  await win.openSettings('chat')
  change('#img-name', 'draft')
  change('#routing-provider', 'A')
  expect(el('#routing-provider option[value="B"]').disabled).toBe(true)
  expect(el('#routing-provider option[value="B"]').text).toContain('недоступен')
  expect(el('#chat-route').dataset.tipB).toContain('выбрать другого')
  expect([...el('[data-provider-rate="A"]').querySelectorAll('dd')].map(dd => dd.textContent))
    .toEqual(['$0', 'нет данных', '$0.00000120', '$4'])
  expect(el('[data-provider-rate="B"]').textContent).toContain('недоступен')
  change('#chat-route', 'strict')
  expect(el('#routing-hint').textContent).toContain('завершится ошибкой')
  expect(api.SetChatProviderRouting).not.toHaveBeenCalled()
  el('#routing-save').click()
  await vi.waitFor(() => expect(el('#routing-reset').hidden).toBe(false))
  expect(api.SetChatProviderRouting).toHaveBeenCalledExactlyOnceWith('connection', settings.model, 'strict', 'A')
  change('#chat-route', '')
  expect(el('#routing-save').hidden).toBe(false)
  expect(el('#routing-status').textContent).toContain('Изменение не сохранено')
  el('#routing-save').click()
  expect(api.SetChatProviderRouting).toHaveBeenLastCalledWith('connection-next', settings.model, '', '')
  expect(api.SetChatSettings).not.toHaveBeenCalled()
  expect(api.SetImageSettings).not.toHaveBeenCalled()
  expect(el('#img-name').value).toBe('draft')
})

it('предлагает сброс без каталога и позволяет повторить запись после ошибки', async () => {
  const { win, api, el } = await setup({
    ChatProviderRouting: async () => ({ ...catalog, mode: 'strict', provider: '<old>', providers: null, note: 'Нет каталога' }),
    SetChatProviderRouting: vi.fn().mockRejectedValueOnce(new Error('secret')).mockResolvedValue('connection-next'),
  })
  await win.openSettings('chat')
  expect(el('#routing-status').textContent).toContain('<old>')
  expect(el('#routing-reset').hidden).toBe(false)
  el('#routing-reset').click()
  await vi.waitFor(() => expect(el('#routing-status').textContent).toContain('Не удалось'))
  el('#routing-reset').click()
  await vi.waitFor(() => expect(el('#routing-reset').hidden).toBe(true))
  expect(api.SetChatProviderRouting).toHaveBeenCalledTimes(2)
})

it('в Журнале различает запрос и ответ, сохраняет счётчики и экранирует имена', async () => {
  const day = { date: '2026-12-01', calls: 3, in: 6, out: 9, failed: 0 }
  const call = {
    at: day.date + 'T10:00:00Z', purpose: 'answer', title: 'Ответ', model: 'alias',
    route: 'gateway', counted: true, in: 2, out: 3, firstMs: 2, tookMs: 5,
    requestedProvider: '<A>', price: { source: 'unknown' },
  }
  const { win, el } = await setup({
    Stats: async () => ({
      calls: [call, { ...call, provider: 'B' }, { ...call, route: 'custom', requestedProvider: '' }],
      days: [day], total: day, prev: day, models: [], purposes: [],
    }),
  })
  el('#st-t-log').click()
  await win.openStats()
  const first = el('[data-i="0"]')
  expect(first.textContent).toContain('Маршрут неизвестен')
  expect(first.textContent.match(/<A>/g)).toHaveLength(1)
  expect(first.querySelector('a')).toBeNull()
  expect(el('[data-i="1"]').textContent).toContain('Ответил · B')
  expect(el('[data-i="2"]').textContent).not.toContain('Маршрут неизвестен')
  expect(el('#st-body').textContent).toContain('3 вызова')
  expect(el('#st-body').textContent).toContain('вход 6, выход 9')
})

it('после сбоя повторяет загрузку, блокирует неизвестную доступность и отклоняет чужую модель', async () => {
  const read = vi.fn().mockRejectedValueOnce(new Error('secret'))
    .mockResolvedValueOnce({ ...catalog, model: 'another' }).mockResolvedValue(catalog)
  const { win, api, el, change } = await setup({ ChatProviderRouting: read })
  await win.openSettings('chat')
  expect(el('#routing-status').textContent).toBe('Не удалось загрузить маршрут.')
  el('#routing-retry').click()
  await vi.waitFor(() => expect(el('#routing-retry').hidden).toBe(false))
  expect(el('.routing-fields').hidden).toBe(true)
  el('#routing-retry').click()
  await vi.waitFor(() => expect(el('.routing-fields').hidden).toBe(false))
  for (const id of ['B', 'C']) {
    change('#routing-provider', id)
    expect(el('#routing-save').disabled).toBe(true)
    el('#routing-save').click()
  }
  expect(api.SetChatProviderRouting).not.toHaveBeenCalled()
})

it('сохраняет черновик и вложения, устаревший ответ записи не меняет новую форму', async () => {
  const pending = Promise.withResolvers()
  const { win, el, api, change } = await setup({
    ChatComposer: async () => ({ text: 'Черновик', attached: [{ ref: 'file:/test/a.txt', title: 'a.txt', via: 'с диска' }] }),
    SetChatProviderRouting: vi.fn(() => pending.promise),
  })
  win.showModule('chat')
  await vi.waitFor(() => expect(el('#chat-attached').textContent).toContain('a.txt'))
  const attachment = el('#chat-attached').firstElementChild
  await win.openSettings('chat')
  change('#routing-provider', 'A')
  el('#routing-save').click()
  expect(el('#routing-save').disabled).toBe(true)
  el('#close-settings').click()
  await win.openSettings('chat')
  pending.resolve()
  await pending.promise
  expect(el('#chat-route').value).toBe('')
  expect(el('#chat-q').value).toBe('Черновик')
  expect(el('#chat-attached').firstElementChild).toBe(attachment)
  expect(api.SetChatProviderRouting).toHaveBeenCalledTimes(1)
})

it('не затирает ввод ключа, пока загружается сохранённая модель', async () => {
  const pending = Promise.withResolvers()
  const { win, el, api } = await setup({ ChatSettings: () => pending.promise })
  const opening = win.openSettings('chat')
  el('#chat-key').value = 'draft'
  el('#chat-key').dispatchEvent(new win.Event('input', { bubbles: true }))
  pending.resolve(settings)
  await opening
  expect(el('#chat-key').value).toBe('draft')
  expect(api.ChatProviderRouting).not.toHaveBeenCalled()
})
