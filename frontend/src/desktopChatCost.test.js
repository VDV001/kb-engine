import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

const estimate = {
  currency: 'USD', model: 'one/chat', route: 'local', inputTokens: 42, maxOutputTokens: 100,
  inputPico: '0', atLimitPico: '10000000000', components: ['Вопрос'], limitations: ['<img src=x>'], partial: true,
}
async function setup(overrides = {}) {
  const api = {
    Ask: vi.fn(), Chats: async () => [], Portrait: async () => ({}),
    ChatSettings: async () => ({ model: estimate.model, url: 'https://example.test', secondModel: 'two/chat' }),
    ChatComposer: async () => ({ text: 'Вопрос' }),
    ChatCostEstimate: vi.fn(async () => estimate), ...overrides,
  }
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), api)
  const el = selector => win.document.querySelector(selector)
  await new Promise(resolve => win.setTimeout(resolve, 0))
  win.showModule('chat')
  await vi.waitFor(() => expect(el('#chat-q').value).toBe('Вопрос'))
  function input(value, id = '#chat-q') {
    el(id).value = value
    el(id).dispatchEvent(new win.Event('input', { bubbles: true }))
  }
  return { api, win, el, input, box: el('#chat-cost') }
}

it('отбрасывает запоздалый ответ даже при возврате к тому же черновику', async () => {
  const late = Promise.withResolvers()
  const quote = vi.fn().mockReturnValueOnce(late.promise).mockResolvedValue(estimate)
  const { api, input, box, el } = await setup({ ChatCostEstimate: quote })
  await vi.waitFor(() => expect(quote).toHaveBeenCalledTimes(1))
  input('Другой')
  input('Вопрос')
  await vi.waitFor(() => expect(box.hidden).toBe(false))
  expect(quote).toHaveBeenCalledTimes(2)
  expect(quote).toHaveBeenLastCalledWith({ id: '', question: 'Вопрос', refs: [], sources: [], role: '', portrait: '' })
  late.resolve({ ...estimate, quotePico: '9000000000000' })
  await late.promise
  expect(box.textContent).not.toContain('$9')
  expect(box.textContent).toContain('Только вход · $0,00')
  expect(box.textContent).toContain('При лимите ответа · $0,01')
  expect(el('#chat-cost img')).toBeNull()
  expect(el('#chat-cost summary').dataset.tipB).toContain('одного вызова')
  input('  ')
  expect(box.hidden).toBe(true)
  expect(api.Ask).not.toHaveBeenCalled()
})

it('обновляет вложения и вторую модель, игнорирует старую роль', async () => {
  const late = Promise.withResolvers()
  const quote = vi.fn().mockReturnValueOnce(late.promise).mockResolvedValue({ ...estimate, model: 'two/chat', quotePico: '0' })
  const { el, box } = await setup({
    ChatCostEstimate: quote,
    ChatComposer: async () => ({ text: 'Вопрос', attached: [{ ref: 'file:/test/a.txt', title: 'a.txt', via: 'с диска' }] }),
    ChatHint: async () => ({ role: 'second', model: 'two/chat', reason: 'короткий вопрос' }),
  })
  await vi.waitFor(() => expect(quote).toHaveBeenCalledTimes(1))
  expect(quote.mock.calls[0][0].refs).toEqual(['file:/test/a.txt'])
  el('[data-unattach]').click()
  el('[data-hint-apply]').click()
  await vi.waitFor(() => expect(box.hidden).toBe(false))
  expect(quote).toHaveBeenLastCalledWith(expect.objectContaining({ role: 'second', refs: [] }))
  late.resolve(estimate)
  await late.promise
  expect(box.textContent).toContain('Оценка · $0,00')
  expect(box.textContent).toContain('two/chat')
})

it('показывает отдельно оценку и известную часть оплаты, оставляет старые ответы без расхода', async () => {
  const cost = { estimate, actualPico: '0', calls: 3, billedCalls: 1, note: '<b>Данные неполные</b>' }
  const { win, el } = await setup({
    Chat: async id => ({ id, messages: [{ role: 'assistant', text: 'Раньше' }, { role: 'assistant', text: 'Теперь', cost }] }),
    ChatCostEstimate: async () => ({ ...estimate, inputPico: undefined, atLimitPico: undefined }),
  })
  await win.selectChat('history')
  const log = el('#chat-log')
  expect(log.querySelectorAll('.chat-cost')).toHaveLength(1)
  expect(log.textContent).toContain('По данным провайдера · $0,00 (частично)')
  expect(log.textContent).toContain('1 из 3')
  expect(log.textContent).toContain('<b>Данные неполные</b>')
  await vi.waitFor(() => expect(el('#chat-cost').textContent).toContain('Оценка недоступна'))
  expect(el('#chat-cost').textContent).not.toContain('$0')
})

it('загружает лимит, сохраняет его в настройках и сбрасывает пустым полем', async () => {
  let saved = { model: estimate.model, url: 'https://example.test', maxOutputTokens: 250 }
  const { win, api, el, input } = await setup({
    ChatSettings: async () => saved, SetChatSettings: vi.fn(async next => { saved = next }),
    ImageSettings: async () => ({}), SetImageSettings: vi.fn(),
  })
  await win.openSettings('chat')
  expect(el('#chat-max-output').value).toBe('250')
  input('2000001', '#chat-max-output')
  expect(el('#chat-max-output').checkValidity()).toBe(false)
  for (const limit of [2000000, 0]) {
    input(limit || '', '#chat-max-output')
    expect(el('#chat-settings-save').disabled).toBe(false)
    el('#chat-settings-save').click()
    await vi.waitFor(() => expect(saved.maxOutputTokens).toBe(limit))
    await vi.waitFor(() => expect(el('#chat-max-output').disabled).toBe(false))
    expect(el('#chat-max-output').value).toBe(String(limit || ''))
  }
  expect(api.SetChatSettings).toHaveBeenCalledTimes(2)
})

it('не показывает старую модель после смены настроек и не принимает ответ с чужим ID модели', async () => {
  const late = Promise.withResolvers()
  const quote = vi.fn().mockReturnValueOnce(late.promise).mockResolvedValue(estimate)
  let model = estimate.model
  const { win, box, input } = await setup({ ChatSettings: async () => ({ model }), ChatCostEstimate: quote })
  await vi.waitFor(() => expect(quote).toHaveBeenCalledTimes(1))
  model = 'other/chat'
  await win.loadChatSettings()
  late.resolve(estimate)
  await vi.waitFor(() => expect(quote).toHaveBeenCalledTimes(2))
  expect(box.hidden).toBe(true)
  quote.mockResolvedValue({ ...estimate, model })
  input('Новый')
  await vi.waitFor(() => expect(box.textContent).toContain('other/chat'))
})

it('прячет оценку в режиме изображений и во время ответа, не отправляет вопрос при вводе', async () => {
  const pending = Promise.withResolvers()
  const { api, el, box, input } = await setup({
    ChatImageOffer: async () => ({ provider: 'image.test', model: 'image', ticket: 'demo', sizes: ['1024x1024'] }),
    Ask: vi.fn(() => pending.promise),
  })
  await vi.waitFor(() => expect(box.hidden).toBe(false))
  el('#chat-image-mode').click()
  expect(box.hidden).toBe(true)
  el('#chat-text-mode').click()
  await vi.waitFor(() => expect(box.hidden).toBe(false))
  expect(api.Ask).not.toHaveBeenCalled()
  el('#chat-send').click()
  await vi.waitFor(() => expect(api.Ask).toHaveBeenCalledTimes(1))
  input('Следующий вопрос')
  expect(box.hidden).toBe(true)
  pending.resolve({ id: 'new', messages: [], docs: [] })
  await vi.waitFor(() => expect(box.hidden).toBe(false))
  expect(api.ChatCostEstimate).toHaveBeenLastCalledWith(expect.objectContaining({ id: 'new', question: 'Следующий вопрос' }))
})

it('пересчитывает после сжатия и сохранения глубины, не повторяет при перерисовке', async () => {
  const { win, api, el } = await setup({
    Chat: async id => ({ id, messages: [{ role: 'assistant', text: 'Ответ' }], context: { used: 200, window: 1000 } }),
    CompressChat: async id => ({ id, messages: [{ role: 'assistant', text: 'Ответ' }], compressed: { folded: 1, text: 'Итог' } }),
    ChatReasoning: async () => ({ model: estimate.model, scope: 'test', options: ['low', 'high'], effort: 'low' }),
    SetChatReasoning: vi.fn(async () => {}),
  })
  await win.selectChat('a')
  await vi.waitFor(() => expect(api.ChatCostEstimate).toHaveBeenCalledTimes(1))
  win.renderChat()
  win.fitChatQ()
  await win.compressChat(false)
  await vi.waitFor(() => expect(api.ChatCostEstimate).toHaveBeenCalledTimes(2))
  el('#chat-effort').value = 'high'
  el('#chat-effort').dispatchEvent(new win.Event('change'))
  await vi.waitFor(() => expect(api.ChatCostEstimate).toHaveBeenCalledTimes(3))
  expect(api.SetChatReasoning).toHaveBeenCalledOnce()
})

it('оставляет поле доступным без метода оценки и при ошибке', async () => {
  const { box, el, input, api, win } = await setup({ ChatCostEstimate: undefined })
  expect(box.hidden).toBe(true)
  expect(el('#chat-send').disabled).toBe(false)
  const fail = vi.fn(async () => { throw new Error('private') })
  win.go.main.App.ChatCostEstimate = fail
  input('Повтор')
  await vi.waitFor(() => expect(fail).toHaveBeenCalledOnce())
  expect(box.hidden).toBe(true)
  expect(el('#chat-send').disabled).toBe(false)
  expect(api.Ask).not.toHaveBeenCalled()
})

it('обновляет истекший тариф поставщика без изменения черновика', async () => {
  const quote = vi.fn()
    .mockImplementationOnce(async () => ({ ...estimate, inputPico: '2500000000', expiresAt: Date.now() + 200 }))
    .mockResolvedValue({ ...estimate, inputPico: undefined, atLimitPico: undefined })
  const { box, api } = await setup({ ChatCostEstimate: quote })
  await vi.waitFor(() => expect(box.textContent).toContain('Только вход · $0,0025'))
  await vi.waitFor(() => expect(box.textContent).toContain('Оценка недоступна'), { timeout: 2000 })
  expect(quote).toHaveBeenCalledTimes(2)
  expect(api.Ask).not.toHaveBeenCalled()
})

it('пересчитывает черновик, когда открытые настройки получают новые ставки поставщика', async () => {
  const routing = Promise.withResolvers()
  const quote = vi.fn()
    .mockResolvedValueOnce({ ...estimate, inputPico: undefined, atLimitPico: undefined })
    .mockResolvedValue(estimate)
  const { win, box } = await setup({
    ChatSettings: async () => ({ model: estimate.model, url: 'https://ai-gateway.vercel.sh/v1' }),
    ChatCostEstimate: quote,
    ChatProviderRouting: () => routing.promise,
    SetChatProviderRouting: vi.fn(),
  })
  await vi.waitFor(() => expect(box.textContent).toContain('Оценка недоступна'))
  void win.openSettings('chat')
  routing.resolve({ supported: true, scope: 'route-scope', model: estimate.model, providers: [] })
  await vi.waitFor(() => expect(box.textContent).toContain('Только вход · $0,00'))
})

it('пересчитывает цену действующего маршрута после отказа сохранить другой', async () => {
  let price = estimate.inputPico
  const { win, box, el } = await setup({
    ChatSettings: async () => ({ model: estimate.model, url: 'https://ai-gateway.vercel.sh/v1' }),
    ChatCostEstimate: async () => ({ ...estimate, inputPico: price }),
    ChatProviderRouting: async () => ({
      supported: true, scope: 'route-scope', model: estimate.model, mode: 'strict', provider: 'first',
      providers: [{ provider: 'first', availability: 'available' }, { provider: 'other', availability: 'available' }],
    }),
    SetChatProviderRouting: async () => {
      price = '2500000000'
      throw new Error('provider not available')
    },
  })
  await win.openSettings('chat')
  const provider = el('#routing-provider')
  await vi.waitFor(() => expect(provider.value).toBe('first'))
  await vi.waitFor(() => expect(box.textContent).toContain('Только вход · $0,00'))
  provider.value = 'other'
  provider.dispatchEvent(new win.Event('change'))
  el('#routing-save').click()
  await vi.waitFor(() => expect(box.textContent).toContain('Только вход · $0,0025'))
})

it('обновляет предупреждение при включении и выключении разбора для портрета', async () => {
  let settings = { model: estimate.model, url: 'https://example.test', memoryDir: '/fixture', memoryOff: true }
  const warning = 'Фоновый разбор учитывается отдельно.'
  const { win, box, el } = await setup({
    ChatSettings: async () => settings,
    SetChatSettings: async saved => { settings = saved },
    ChatCostEstimate: async () => ({ ...estimate, limitations: settings.memoryOff ? [] : [warning] }),
  })
  await vi.waitFor(() => expect(box.hidden).toBe(false))
  expect(box.textContent).not.toContain(warning)
  const check = el('#mem-extract')
  check.checked = true
  check.dispatchEvent(new win.Event('change'))
  await vi.waitFor(() => expect(box.textContent).toContain(warning))
  check.checked = false
  check.dispatchEvent(new win.Event('change'))
  await vi.waitFor(() => {
    expect(box.hidden).toBe(false)
    expect(box.textContent).not.toContain(warning)
  })
})
