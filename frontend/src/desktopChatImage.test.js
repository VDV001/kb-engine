import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

async function setup(api) {
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), {
    Ask: vi.fn(), Chats: async () => [], ChatDraft: async () => '', ChatSettings: async () => ({ url: 'https://text.test/v1', model: 'chat' }),
    Portrait: async () => ({}), ...api,
  })
  await new Promise(resolve => win.setTimeout(resolve, 0))
  win.showModule('chat')
  const el = selector => win.document.querySelector(selector)
  await vi.waitFor(() => expect(el('#chat-model-chip').textContent).toBe('chat'))
  const type = (selector, value) => {
    el(selector).value = value
    el(selector).dispatchEvent(new win.Event('input', { bubbles: true }))
  }
  return { el, type, win }
}
const offer = { provider: 'image.test', model: 'model-1', ticket: 'demo', sizes: ['1728x2304', '2048x2048'] }

it('разделяет текст и описание, не передаёт документы и не повторяет платное действие', async () => {
  const job = Promise.withResolvers()
  const Ask = vi.fn(), CreateChatImage = vi.fn(() => job.promise)
  const { el, type, win } = await setup({ Ask, ChatImageOffer: async () => offer, CreateChatImage })
  type('#chat-q', 'Личный вопрос')
  el('#chat-attach').click()
  el('#chat-create-image').click()
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toContain('image.test'))
  expect(el('#chat-ask').hidden).toBe(true)
  type('#ci-prompt', 'Лес')
  el('#ci-size').value = '2048x2048'
  el('#ci-send').click()
  el('#ci-send').click()
  await vi.waitFor(() => expect(CreateChatImage).toHaveBeenCalledExactlyOnceWith({
    ticket: 'demo', prompt: 'Лес', size: '2048x2048', reference: '',
  }))
  expect(Ask).not.toHaveBeenCalled()
  job.reject(new Error('secret provider response'))
  await vi.waitFor(() => expect(el('#ci-error').hidden).toBe(false))
  expect(el('#ci-error').textContent).not.toContain('secret')
  expect(el('#ci-prompt').value).toBe('Лес')
  el('#ci-dismiss').click()
  expect(el('#ci-error').hidden).toBe(true)
  el('#chat-text-mode').click()
  expect(el('#chat-q').value).toBe('Личный вопрос')
  expect(el('#chat-provider').textContent).toContain('text.test')
  expect(el('#voice-guide-toggle').closest('[hidden]')).toBeNull()
  el('#chat-image-mode').click()
  expect(el('#ci-prompt').value).toBe('Лес')
  win.document.dispatchEvent(new win.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
  expect(el('#chat-ask').hidden).toBe(false)
})

it('без подключения открывает режим с настройкой, без отправки текста', async () => {
  const { el, type } = await setup({ ChatImageOffer: async () => ({}) })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Опишите кадр')
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toContain('Настроить'))
  expect(el('#ci-send').disabled).toBe(true)
  expect(el('#ci-price').textContent).toContain('Цена неизвестна')
})

it('не отправляет прошлый образец после неудачной замены', async () => {
  const CreateChatImage = vi.fn(async () => ({
    prompt: 'Кадр', model: 'model-1', provider: 'image.test', data: 'data:image/png;base64,aW1n',
  }))
  const { el, type, win } = await setup({ ChatImageOffer: async () => offer, CreateChatImage })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Кадр')
  await vi.waitFor(() => expect(el('#ci-send').disabled).toBe(false))
  el('#ci-send').click()
  await vi.waitFor(() => expect(el('[data-ci-edit]')?.disabled).toBe(false))
  win.HTMLImageElement.prototype.decode = async () => {}
  el('[data-ci-edit]').click()
  await vi.waitFor(() => expect(el('#ci-reference').hidden).toBe(false))
  Object.defineProperty(el('#ci-file'), 'files', { value: [new win.File(['x'], 'bad.svg', { type: 'image/svg+xml' })] })
  el('#ci-file').dispatchEvent(new win.Event('change'))
  expect(el('#ci-reference img').hasAttribute('src')).toBe(false)
  expect(el('#ci-send').disabled).toBe(true)
  expect(CreateChatImage).toHaveBeenCalledOnce()
})

it('при отказе записи сообщает о риске потери кадра и в текстовом режиме', async () => {
  const job = Promise.withResolvers()
  const { el, type } = await setup({ ChatImageOffer: async () => offer, CreateChatImage: () => job.promise })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Кадр')
  await vi.waitFor(() => expect(el('#ci-send').disabled).toBe(false))
  el('#ci-send').click()
  el('#chat-text-mode').click()
  job.resolve({ model: 'm', provider: 'image.test', data: 'data:image/png;base64,aW1n' })
  await vi.waitFor(() => expect(el('#toast').textContent).toContain('Сохраните'))
  expect(el('#chat-ask').hidden).toBe(false)
})

it('ждёт чтения локального образца до разрешения отправки', async () => {
  const { el, win } = await setup({ ChatImageOffer: async () => offer })
  const request = {}
  win.indexedDB = { open: () => request }
  el('#chat-image-mode').click()
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toBe('image.test'))
  expect(el('#ci-prompt').disabled).toBe(true)
  expect(el('#ci-send').disabled).toBe(true)
  request.onerror()
  await vi.waitFor(() => expect(el('#ci-prompt').disabled).toBe(false))
  expect(el('#ci-error').hidden).toBe(false)
})

it('не запускает второй запрос повторным кликом после быстрого ответа', async () => {
  const CreateChatImage = vi.fn().mockRejectedValue(new Error('fixture'))
  const { el, win, type } = await setup({ ChatImageOffer: async () => offer, CreateChatImage })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Тест')
  const send = el('#ci-send')
  await vi.waitFor(() => expect(send.disabled).toBe(false))
  send.click()
  await vi.waitFor(() => expect(send.disabled).toBe(false))
  send.dispatchEvent(new win.MouseEvent('click', { detail: 2, bubbles: true, cancelable: true }))
  expect(CreateChatImage).toHaveBeenCalledOnce()
})
