// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { expect, it, vi } from 'vitest'

it('сохраняет только подписку Ozon', async () => {
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  const code = readFileSync('../desktop/frontend/marketattention.js', 'utf8')
  const root = new DOMParser().parseFromString(html, 'text/html').querySelector('#mk-attention')
  const init = new Function(code + '\nreturn initMarketAttention')()
  const settings = {
    enabled: false, shopId: '', adsId: '', chatId: '', lastSent: '', lastError: '', checkStatus: '',
    linkServerId: '', linkServers: [{ id: 'kb-fixture', name: 'Тестовый kb-сервер' }],
  }
  const app = {
    Connections: async () => [{ id: 'ads-fixture', name: 'Реклама', enabled: true, kind: 'ozon-ads' }],
    MarketsOzonAttention: async () => ({ ads: 'missing', shop: 'missing', items: [] }),
    MarketsOzonTelegram: async () => ({ ...settings }),
    MarketsOzonSubscriptionSave: vi.fn(async (values) => { Object.assign(settings, { dailyTime: '', timeZone: '', ...values }) }),
    MarketsOzonTelegramTest: vi.fn(async () => {}),
  }
  const attention = init(root, () => app, () => {})
  await attention.open()

  const form = root.querySelector('#attention-telegram-form')
  const { enabled, adsId, linkServerId, delivery, dailyTime, timeZone } = form.elements
  expect(root.querySelector('#attention-telegram').hidden).toBe(false)
  expect(enabled.checked).toBe(false)
  expect(app.MarketsOzonTelegramTest).not.toHaveBeenCalled()
  expect(delivery.value).toBe('instant')
  expect(dailyTime.closest('label').hidden).toBe(true)

  enabled.click()
  adsId.value = 'ads-fixture'
  linkServerId.value = 'kb-fixture'
  form.dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(form.elements.enabled.disabled).toBe(false))
  expect(app.MarketsOzonSubscriptionSave).toHaveBeenCalledExactlyOnceWith({
    enabled: true, shopId: '', adsId: 'ads-fixture', linkServerId: 'kb-fixture',
  })
  expect(app.MarketsOzonTelegramTest).not.toHaveBeenCalled()

  delivery.value = 'daily'
  delivery.dispatchEvent(new Event('input', { bubbles: true }))
  expect(dailyTime.closest('label').hidden).toBe(false)
  dailyTime.value = '08:30'
  timeZone.value = 'Asia/Yekaterinburg'
  form.dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(form.elements.enabled.disabled).toBe(false))
  expect(app.MarketsOzonSubscriptionSave).toHaveBeenLastCalledWith({
    enabled: true, shopId: '', adsId: 'ads-fixture', linkServerId: 'kb-fixture',
    dailyTime: '08:30', timeZone: 'Asia/Yekaterinburg',
  })

  delivery.value = 'instant'
  linkServerId.value = ''
  await attention.open()
  expect(linkServerId.value).toBe('kb-fixture')
  expect(delivery.value).toBe('daily')
  expect(dailyTime.value).toBe('08:30')
  expect(timeZone.value).toBe('Asia/Yekaterinburg')

  delivery.value = 'instant'
  delivery.dispatchEvent(new Event('input', { bubbles: true }))
  form.dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(form.elements.enabled.disabled).toBe(false))
  expect(app.MarketsOzonSubscriptionSave).toHaveBeenLastCalledWith({
    enabled: true, shopId: '', adsId: 'ads-fixture', linkServerId: 'kb-fixture',
  })
})

it('показывает сохранённый общий бот и отправляет тест только по кнопке', async () => {
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  const root = new DOMParser().parseFromString(html, 'text/html').querySelector('#conn-telegram-grid')
  const code = readFileSync('../desktop/frontend/telegramconnection.js', 'utf8')
  const init = new Function(code + '\nreturn initTelegramConnection')()
  const state = { chatId: '-100123', hasToken: true, status: 'Настроен', lastError: '' }
  const app = {
    TelegramConnection: async () => ({ ...state }),
    TelegramConnectionDiscover: vi.fn(async () => [{ id: '-200123', title: 'Тестовый чат' }]),
    TelegramConnectionProbe: vi.fn(async () => {}),
    TelegramConnectionSave: vi.fn(async (input) => { state.chatId = input.chatId }),
    TelegramConnectionTest: vi.fn(async () => { throw new Error('Чат недоступен') }),
  }
  const notify = vi.fn()
  await init(root, () => app, notify)()
  const form = root.querySelector('form')
  const test = root.querySelector('[data-telegram-test]')
  expect(form.elements.token.type).toBe('password')
  expect(form.elements.token.value).toBe('')
  expect(form.elements.chatId.value).toBe('-100123')
  expect(app.TelegramConnectionTest).not.toHaveBeenCalled()
  root.querySelector('[data-telegram-find]').click()
  const choices = root.querySelector('[data-telegram-chat-choice]')
  await vi.waitFor(() => expect(choices.options.length).toBe(2))
  form.elements.token.value = 'new-fixture'
  form.elements.token.dispatchEvent(new Event('input',{bubbles:true}))
  expect(choices.closest('label').hidden).toBe(true)
  expect(choices.options.length).toBe(0)
  form.elements.token.value = ''
  form.elements.chatId.value = '-200123'
  form.elements.chatId.dispatchEvent(new Event('input', { bubbles: true }))
  expect(test.disabled).toBe(false)
  const save = form.querySelector('button[type="submit"]')
  expect(save.disabled).toBe(true)
  test.click()
  await vi.waitFor(() => expect(save.disabled).toBe(false))
  expect(app.TelegramConnectionProbe).toHaveBeenCalledExactlyOnceWith({ chatId: '-200123', token: '' })
  expect(app.TelegramConnectionSave).not.toHaveBeenCalled()
  form.dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(test.disabled).toBe(false))
  expect(app.TelegramConnectionSave).toHaveBeenCalledWith({ chatId: '-200123', token: '' })
  test.click()
  await vi.waitFor(() => expect(notify).toHaveBeenLastCalledWith('Чат недоступен', true))
  expect(root.querySelector('[data-telegram-status]').textContent).toBe('Чат недоступен')
})

it('настраивает расписание проблем DVK отдельно от явного включения', async () => {
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  const root = new DOMParser().parseFromString(html, 'text/html').querySelector('#conn-telegram-grid')
  const code = readFileSync('../desktop/frontend/telegramconnection.js', 'utf8')
  const init = new Function(code + '\nreturn initTelegramConnection')()
  const state = { enabled: false, dailyTime: '', timeZone: '', destinationRevision: 7, status: 'Подписка выключена.', lastSent: '' }
  const app = {
    TelegramConnection: async () => ({ chatId: '42', hasToken: true }),
    ProblemsTelegram: async () => ({ ...state }),
    ProblemsTelegramSave: vi.fn(async input => Object.assign(state, input)),
  }
  await init(root, () => app, vi.fn())()
  const toggle = root.querySelector('[data-telegram-problems]')
  const settings = root.querySelector('[data-telegram-problems-settings]')
  const form = root.querySelector('#telegram-problems-form')
  expect(toggle.getAttribute('aria-pressed')).toBe('false')
  settings.click()
  expect(form.hidden).toBe(false)
  form.elements.mode.value = 'daily'
  form.elements.mode.dispatchEvent(new Event('change'))
  form.elements.dailyTime.value = '08:30'
  form.dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(toggle.disabled).toBe(false))
  expect(app.ProblemsTelegramSave).toHaveBeenLastCalledWith({ enabled: false, dailyTime: '08:30', timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC', destinationRevision: 7 })
  toggle.click()
  await vi.waitFor(() => expect(toggle.getAttribute('aria-pressed')).toBe('true'))
  expect(app.ProblemsTelegramSave).toHaveBeenLastCalledWith({ enabled: true, dailyTime: '08:30', timeZone: state.timeZone, destinationRevision: 7 })
})

it('разрешает разовую сводку без ссылки и не показывает успех при отказе Telegram', async () => {
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  const code = readFileSync('../desktop/frontend/marketattention.js', 'utf8')
  const root = new DOMParser().parseFromString(html, 'text/html').querySelector('#mk-attention')
  const init = new Function(code + '\nreturn initMarketAttention')()
  const notify = vi.fn()
  let paused = false
  const app = {
    Connections: async () => [{ id: 'seller', name: 'Магазин', enabled: true, kind: 'ozon' }],
    MarketsOzonAttention: async () => ({ shop: 'ready', ads: 'missing', items: [] }),
    MarketsOzonTelegram: async () => ({ shopId: 'seller', chatId: '42', linkServerId: '', destinationRevision: 7, awaitingDeliveryCheck: paused }),
    MarketsOzonTelegramSendNow: vi.fn().mockRejectedValueOnce(new Error('HTTP 429')).mockResolvedValueOnce(undefined),
  }
  await init(root, () => app, vi.fn(), notify).open()
  const send = root.querySelector('#attention-telegram-send-now')
  expect(send.disabled).toBe(false)
  paused = true
  send.click()
  await vi.waitFor(() => expect(notify).toHaveBeenCalledWith('HTTP 429', true))
  expect(app.MarketsOzonTelegramSendNow).toHaveBeenCalledExactlyOnceWith(7)
  expect(notify).not.toHaveBeenCalledWith('Разовая сводка отправлена.', false)
  expect(send.disabled).toBe(true)
  paused = false
  root.querySelector('#attention-telegram-refresh').click()
  await vi.waitFor(() => expect(send.disabled).toBe(false))
  send.click()
  await vi.waitFor(() => expect(notify).toHaveBeenCalledWith('Разовая сводка отправлена.', false))
  root.querySelector('[name=enabled]').click()
  expect(send.disabled).toBe(true)
})
