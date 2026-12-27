import { readFileSync } from 'node:fs'
import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

const view = { scope: 'connection', model: 'one/chat', options: ['low', 'high'], effort: 'low' }

async function setup(overrides = {}) {
  const api = {
    Ask: vi.fn(), Chats: async () => [], Portrait: async () => ({}),
    ChatComposer: async () => ({ text: 'Вопрос', attached: [{ ref: 'file:/test/a.txt', title: 'a.txt', via: 'с диска' }] }),
    ChatSettings: async () => ({ model: view.model, url: 'https://example.test' }),
    ChatReasoning: vi.fn(async () => view), SetChatReasoning: vi.fn(async () => {}),
    ...overrides,
  }
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), api)
  const el = selector => win.document.querySelector(selector)
  await new Promise(resolve => win.setTimeout(resolve, 0))
  win.showModule('chat')
  await vi.waitFor(() => expect(el('#chat-attached').textContent).toContain('a.txt'))
  const select = el('#chat-effort')
  function change(value) {
    select.value = value
    select.dispatchEvent(new win.Event('change', { bubbles: true }))
  }
  return { el, api, win, select, change }
}

it('переносит подписи, предлагает только подтверждённые уровни и сохраняет черновик при записи и сбросе', async () => {
  const write = Promise.withResolvers()
  const levels = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']
  const { el, api, select, change, win } = await setup({
    ChatReasoning: async () => ({ ...view, options: [...levels, 'max', 'bad', 'constructor'] }),
    SetChatReasoning: vi.fn().mockReturnValueOnce(write.promise).mockResolvedValue(undefined),
  })
  const css = readFileSync('../desktop/frontend/style.css', 'utf8')
  expect(css).toMatch(/#chat-reasoning, \.msg-reasoning\s*\{[^}]*flex-wrap:\s*wrap[^}]*overflow-wrap:\s*anywhere/)
  expect(select.closest('#chat-ask')).toBeTruthy()
  expect(select.closest('[hidden]')).toBeNull()
  expect(select.dataset.tipB).toContain('дороже')
  expect([...select.options].map(o => o.value)).toEqual(['', ...levels])
  expect([...select.options].map(o => o.text)).toEqual(['По умолчанию', 'Без рассуждения', 'Минимальная', 'Низкая', 'Средняя', 'Высокая', 'Очень высокая', 'Максимальная'])
  expect(select.value).toBe('low')
  const q = el('#chat-q'), attachment = el('#chat-attached').firstElementChild
  change('max')
  expect(api.SetChatReasoning).toHaveBeenCalledExactlyOnceWith(view.scope, view.model, 'max')
  expect(select.disabled).toBe(true)
  expect(el('#chat-effort-status').textContent).toContain('Сохраняю')
  q.dispatchEvent(new win.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
  expect(api.Ask).not.toHaveBeenCalled()
  write.resolve()
  await vi.waitFor(() => expect(select.disabled).toBe(false))
  change('')
  await vi.waitFor(() => expect(select.disabled).toBe(false))
  expect(api.SetChatReasoning).toHaveBeenLastCalledWith(view.scope, view.model, '')
  expect(el('#chat-q')).toBe(q)
  expect(q.value).toBe('Вопрос')
  expect(el('#chat-attached').firstElementChild).toBe(attachment)
})

it('отклоняет подмену уровня, при ошибке возвращает выбор и даёт перечитать настройки', async () => {
  const { el, select, change, api, win } = await setup({
    SetChatReasoning: vi.fn().mockRejectedValue(new Error('private')),
  })
  select.add(new win.Option('Лишний', 'max'))
  change('max')
  expect(api.SetChatReasoning).not.toHaveBeenCalled()
  change('high')
  await vi.waitFor(() => expect(el('#chat-effort-status').textContent).toContain('не сохранена'))
  expect(select.value).toBe('low')
  expect(select.disabled).toBe(false)
  el('#chat-reasoning button').click()
  await vi.waitFor(() => expect(select.querySelector('[value=max]')).toBeNull())
  expect(api.ChatReasoning).toHaveBeenCalledTimes(2)
})

it('не подставляет уровень другой модели с таким же коротким именем', async () => {
  const { el, select } = await setup({ ChatReasoning: async () => ({ ...view, model: 'two/chat' }) })
  expect(el('#chat-reasoning').hidden).toBe(true)
  expect(select.options).toHaveLength(0)
})

it('сверяет подключение при совпадающем ID и отбрасывает чужие настройки', async () => {
  const pending = Promise.withResolvers()
  const { el, select } = await setup({
    ChatReasoning: () => pending.promise,
    ChatModels: async () => ({ current: view.model, scope: 'other', connection: 'Другое', all: [] }),
  })
  el('#chat-model-chip').click()
  await vi.waitFor(() => expect(el('.md-connection')?.textContent).toContain('Другое'))
  pending.resolve(view)
  await vi.waitFor(() => expect(el('#chat-reasoning').hidden).toBe(true))
  expect(select.options).toHaveLength(0)
})

it('позволяет сбросить неподтверждённое значение без подстановки другого уровня', async () => {
  const { el, select, change, api } = await setup({
    ChatReasoning: async () => ({ ...view, options: [], note: 'Нет данных о модели' }),
  })
  expect(select.selectedOptions[0].disabled).toBe(true)
  expect([...select.options].filter(o => !o.disabled).map(o => o.value)).toEqual([''])
  expect(el('#chat-effort-status').textContent).toBe('Нет данных о модели')
  change('')
  await vi.waitFor(() => expect(select.disabled).toBe(false))
  expect(api.SetChatReasoning).toHaveBeenCalledExactlyOnceWith(view.scope, view.model, '')
  expect(select.querySelector('option:disabled')).toBeNull()
})

it.each(['чтение', 'запись'])('при смене модели игнорирует запоздалый ответ на %s', async operation => {
  const old = Promise.withResolvers()
  let model = view.model
  const { el, select, change } = await setup({
    ChatReasoning: vi.fn().mockReturnValueOnce(operation === 'чтение' ? old.promise : view)
      .mockResolvedValue({ ...view, model: 'two/chat', options: ['max'], effort: 'max' }),
    SetChatReasoning: () => old.promise,
    ChatSettings: async () => ({ model }),
    ChatModels: async () => ({ current: model, scope: view.scope, all: [{ id: 'two/chat', in: '', out: '' }] }),
    ChooseChatModel: async (_, id) => { model = id },
  })
  if (operation === 'запись') change('high')
  el('#chat-model-chip').click()
  await vi.waitFor(() => expect(el('[data-mdl="two/chat"]')).toBeTruthy())
  el('[data-mdl="two/chat"]').click()
  await vi.waitFor(() => expect(select.value).toBe('max'))
  if (operation === 'чтение') old.resolve(view)
  else old.reject(new Error('Старая модель'))
  await old.promise.catch(() => {})
  expect(select.value).toBe('max')
  expect(select.disabled).toBe(false)
  expect(el('#chat-effort-status').textContent).toBe('')
  expect([...select.options].map(o => o.value)).toEqual(['', 'max'])
  expect(el('#chat-q').value).toBe('Вопрос')
  expect(el('#chat-attached').textContent).toContain('a.txt')
})

it('показывает только данные конкретного ответа, отличает ноль от отсутствия счётчика', async () => {
  const messages = [
    { role: 'user', text: 'Вопрос', reasoningTokens: 10 },
    { role: 'assistant', text: 'Старый ответ' },
    { role: 'assistant', text: 'Первый', reasoningEffort: 'high', reasoningTokens: 0 },
    { role: 'assistant', text: 'Второй', reasoningEffort: 'none' },
    { role: 'assistant', text: 'Третий', reasoningTokens: 42 },
  ]
  const { el, win } = await setup({
    Chats: async () => [{ id: 'a', title: 'Чат' }],
    Chat: async () => ({ id: 'a', messages, docs: [] }),
  })
  el('[data-chat="a"]').click()
  await vi.waitFor(() => expect(el('.msg-reasoning')).toBeTruthy())
  const rows = [...win.document.querySelectorAll('#chat-log .msg')].map(m => m.querySelector('.msg-reasoning'))
  expect(rows.slice(0, 2)).toEqual([null, null])
  expect(rows[2].textContent).toContain('Запрошенная глубина · Высокая')
  expect(rows[2].textContent).toContain('Токены рассуждения · 0')
  expect(rows[3].textContent).toContain('Запрошенная глубина · Без рассуждения')
  expect(rows[3].textContent).toContain('Токены рассуждения · нет данных')
  expect(rows[4].textContent).toBe('Токены рассуждения · 42')
  for (const tag of rows[2].children) expect(tag.dataset.tipB).toMatch(/дороже|стоимость/)
})
