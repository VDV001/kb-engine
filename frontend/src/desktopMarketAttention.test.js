// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { expect, it, vi } from 'vitest'

it('сохраняет явное включение Telegram и отправляет тест по сохранённым настройкам', async () => {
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
    MarketsOzonTelegramSave: vi.fn(async ({ token: _token, ...values }) => { Object.assign(settings, values) }),
    MarketsOzonTelegramTest: vi.fn(async () => {}),
  }
  const attention = init(root, () => app, () => {})
  await attention.open()

  const form = root.querySelector('#attention-telegram-form')
  const { enabled, adsId, linkServerId, chatId, token, delivery, dailyTime, timeZone } = form.elements
  const test = root.querySelector('#attention-telegram-test')
  expect(root.querySelector('#attention-telegram').hidden).toBe(false)
  expect(enabled.checked).toBe(false)
  expect(test.disabled).toBe(true)
  expect(app.MarketsOzonTelegramTest).not.toHaveBeenCalled()
  expect(delivery.value).toBe('instant')
  expect(dailyTime.closest('label').hidden).toBe(true)

  enabled.click()
  adsId.value = 'ads-fixture'
  linkServerId.value = 'kb-fixture'
  chatId.value = '-100123'
  token.value = '123:fixture'
  form.dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(test.disabled).toBe(false))
  expect(app.MarketsOzonTelegramSave).toHaveBeenCalledExactlyOnceWith({
    enabled: true, shopId: '', adsId: 'ads-fixture', linkServerId: 'kb-fixture',
    chatId: '-100123', token: '123:fixture',
  })
  expect(token.value).toBe('')
  expect(app.MarketsOzonTelegramTest).not.toHaveBeenCalled()

  test.click()
  await vi.waitFor(() => expect(root.querySelector('#attention-telegram-status').textContent).toContain('Telegram принял'))
  expect(app.MarketsOzonTelegramTest).toHaveBeenCalledTimes(1)
  chatId.dispatchEvent(new Event('input', { bubbles: true }))
  expect(test.disabled).toBe(true)

  delivery.value = 'daily'
  delivery.dispatchEvent(new Event('input', { bubbles: true }))
  expect(dailyTime.closest('label').hidden).toBe(false)
  dailyTime.value = '08:30'
  timeZone.value = 'Asia/Yekaterinburg'
  form.dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(test.disabled).toBe(false))
  expect(app.MarketsOzonTelegramSave).toHaveBeenLastCalledWith({
    enabled: true, shopId: '', adsId: 'ads-fixture', linkServerId: 'kb-fixture', chatId: '-100123', token: '',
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
  await vi.waitFor(() => expect(test.disabled).toBe(false))
  expect(app.MarketsOzonTelegramSave).toHaveBeenLastCalledWith({
    enabled: true, shopId: '', adsId: 'ads-fixture', linkServerId: 'kb-fixture', chatId: '-100123', token: '',
  })
})
