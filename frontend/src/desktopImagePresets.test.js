// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { expect, it, vi } from 'vitest'

async function settings(saved) {
  const app = readFileSync('../desktop/frontend/app.js', 'utf8')
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  document.body.innerHTML = new DOMParser().parseFromString(html, 'text/html').querySelector('#chat-model').outerHTML
  const $ = selector => document.querySelector(selector)
  const toast = vi.fn()
  const backend = { ImageSettings: async () => saved, SetImageSettings: vi.fn(), SetChatSettings: vi.fn() }
  const source = app.slice(app.indexOf('$("#chat-model").addEventListener("submit"'), app.indexOf('// --- Портрет «Что DVK помнит обо мне»'))
  const eye = app.slice(app.indexOf('function setEye('), app.indexOf('async function loadChatSettings('))
  const load = new Function('$', 'native', 'toast', 'errText', 'chatState', 'loadChatSettings', 'renderChat', eye + source + '\nreturn loadImageSettings')
  await load($, () => backend, toast, String, { settings: {} }, async () => {}, () => {})()
  return { $, backend, toast }
}

it('заполняет адрес и модель без сохранения и просит ключ при выборе другого шлюза', async () => {
  const { $, backend } = await settings({
    url: 'https://ai-gateway.vercel.sh/v1',
    model: 'google/gemini-3-pro-image',
    hasKey: true,
  })
  const preset = $('#img-preset')
  expect(preset.value).toBe('vercel-pro')
  expect($('#img-key-saved').hidden).toBe(false)
  expect(preset.options).toHaveLength(6)

  $('#img-key').value = 'typed-for-vercel'
  preset.value = 'openrouter-2'
  preset.dispatchEvent(new Event('change'))
  expect($('#img-url').value).toBe('https://openrouter.ai/api/v1')
  expect($('#img-name').value).toBe('google/gemini-3.1-flash-image')
  expect($('#img-key').value).toBe('')
  expect($('#img-key-saved').hidden).toBe(true)
  expect(backend.SetImageSettings).not.toHaveBeenCalled()
})

it('оставляет вручную заданный шлюз и снимает выбор пресета при правке модели', async () => {
  const { $ } = await settings({
    url: 'https://gateway.example/v1',
    model: 'custom-image',
    hasKey: true,
  })
  const preset = $('#img-preset')
  expect(preset.value).toBe('')
  expect($('#img-url').value).toBe('https://gateway.example/v1')
  preset.value = 'vercel-2'
  preset.dispatchEvent(new Event('change'))
  $('#img-name').value = 'custom-vercel-model'
  $('#img-name').dispatchEvent(new Event('input'))
  expect(preset.value).toBe('')
  expect($('#img-url').value).toBe('https://ai-gateway.vercel.sh/v1')
  expect($('#img-name').value).toBe('custom-vercel-model')
})

it('сбрасывает набранный ключ при ручной смене хоста, сохраняя его при правке пути', async () => {
  const { $ } = await settings({
    url: 'https://ai-gateway.vercel.sh/v1',
    model: 'google/gemini-3-pro-image',
    hasKey: true,
  })
  const address = $('#img-url')
  const key = $('#img-key')
  key.value = 'typed-for-vercel'
  address.value = 'https://ai-gateway.vercel.sh/v2'
  address.dispatchEvent(new Event('input'))
  expect(key.value).toBe('typed-for-vercel')

  address.value = 'https://openrouter.ai/api/v1'
  address.dispatchEvent(new Event('input'))
  expect(key.value).toBe('')
  expect($('#img-key-saved').hidden).toBe(true)
})

it('показывает название шлюза в выбранном пресете', async () => {
  const { $ } = await settings({
    url: 'https://openrouter.ai/api/v1',
    model: 'google/gemini-3.1-flash-image',
    hasKey: true,
  })
  expect($('#img-model').getAttribute('aria-labelledby')).toBe('img-title')
  expect($('#img-preset').selectedOptions[0].textContent).toContain('OpenRouter')
})

it('использует штатную кнопку показа набранного ключа', async () => {
  const { $ } = await settings({ url: '', model: '', hasKey: false })
  expect($('#img-key').type).toBe('password')
  expect($('#img-key + button.reveal[data-eye="img-key"]').getAttribute('aria-pressed')).toBe('false')
})


it('разделяет модели на два аккордеона в одной форме', () => {
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const chat = doc.querySelector('#chat-key').closest('details')
  const image = doc.querySelector('#img-key').closest('details')
  const form = doc.querySelector('#chat-model')
  expect(chat.querySelector('summary').textContent).toContain('Модель чата')
  expect(image.querySelector('summary').textContent).toContain('Модель изображений')
  expect(image.previousElementSibling).toBe(chat)
  expect(doc.querySelector('#chat-key').form).toBe(form)
  expect(doc.querySelector('#img-key').form).toBe(form)
  expect(form.querySelectorAll('button[type="submit"]')).toHaveLength(1)
  expect(doc.querySelector('#img-save')).toBeNull()
})

it('просит ключ OpenRouter вместо сообщения об успешном сохранении без ключа', async () => {
  const { $, backend, toast } = await settings({ url: '', model: '', hasKey: false })
  const preset = $('#img-preset')
  preset.value = 'openrouter-2'
  preset.dispatchEvent(new Event('change'))
  $('#img-key').value = '  '
  $('#chat-model').dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect($('#img-note').textContent).toContain('API-ключ OpenRouter'))
  expect($('#img-note').textContent).toContain('MPStats')
  expect(backend.SetImageSettings).not.toHaveBeenCalled()
  expect(toast).toHaveBeenCalledWith('Нужен ключ', expect.any(String), null, 'bad')
  expect(preset.value).toBe('openrouter-2')
  preset.value = 'vercel-2'
  preset.dispatchEvent(new Event('change'))
  expect($('#img-note').textContent).toContain('API-ключ Vercel AI Gateway')
})

it('показывает недостающий ключ у уже сохранённого пресета', async () => {
  const { $ } = await settings({
    url: 'https://ai-gateway.vercel.sh/v1', model: 'google/gemini-3-pro-image', hasKey: false,
  })
  expect($('#img-note').textContent).toContain('API-ключ Vercel AI Gateway')
})

it('сохраняет новую модель на том же шлюзе с сохранённым ключом', async () => {
  const { $, backend } = await settings({
    url: 'https://openrouter.ai/api/v1', model: 'google/gemini-3-pro-image', hasKey: true,
  })
  const preset = $('#img-preset')
  preset.value = 'openrouter-2'
  preset.dispatchEvent(new Event('change'))
  $('#chat-model').dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(backend.SetImageSettings).toHaveBeenCalledWith(
    'https://openrouter.ai/api/v1', 'google/gemini-3.1-flash-image', '',
  ))
})

it('по общей кнопке записывает изменённые настройки изображений без записи настроек чата', async () => {
  const { $, backend } = await settings({ url: '', model: '', hasKey: false })
  const preset = $('#img-preset')
  preset.value = 'openrouter-2'
  preset.dispatchEvent(new Event('change'))
  $('#img-key').value = 'sample-key'
  expect(backend.SetImageSettings).not.toHaveBeenCalled()
  $('#chat-model').dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => {
    expect(backend.SetImageSettings).toHaveBeenCalledWith('https://openrouter.ai/api/v1', 'google/gemini-3.1-flash-image', 'sample-key')
  })
  expect(backend.SetChatSettings).not.toHaveBeenCalled()
})
it('запоминает формат сохранения независимо от ключа модели', async () => {
  localStorage.clear()
  try {
    const first = await settings({ url: '', hasKey: false })
    const format = first.$('#img-export-format')
    expect(format.value).toBe('original')
    format.value = 'ozon'
    format.dispatchEvent(new Event('change'))
    expect(first.backend.SetImageSettings).not.toHaveBeenCalled()

    const reopened = await settings({ url: '', hasKey: false })
    expect(reopened.$('#img-export-format').value).toBe('ozon')
  } finally {
    localStorage.clear()
  }
})

it('подставляет Seedream 4.5 и запоминает формат без полей', async () => {
  localStorage.clear()
  try {
    const { $, backend } = await settings({ url: '', hasKey: false })
    const preset = $('#img-preset')
    preset.value = 'vercel-seedream'
    preset.dispatchEvent(new Event('change'))
    expect($('#img-url').value).toBe('https://ai-gateway.vercel.sh/v1')
    expect($('#img-name').value).toBe('bytedance/seedream-4.5')
    const format = $('#img-export-format')
    format.value = 'crop'
    format.dispatchEvent(new Event('change'))
    expect(backend.SetImageSettings).not.toHaveBeenCalled()
    expect((await settings({ url: '', hasKey: false })).$('#img-export-format').value).toBe('crop')
  } finally {
    localStorage.clear()
  }
})

it('кадрирует в 3:4 без полей и растяжения по выбранной оси', () => {
  const app = readFileSync('../desktop/frontend/app.js', 'utf8')
  const crop = new Function(app.slice(app.indexOf('function shCropRect('), app.indexOf('function shOwnImageStatus(')) + '\nreturn shCropRect')()
  expect(crop(2048, 2048, 50)).toEqual([256, 0, 1536, 2048])
  expect(crop(2048, 2048, 100)).toEqual([512, 0, 1536, 2048])
  expect(crop(900, 1800, 0)).toEqual([0, 0, 900, 1200])
  expect(crop(900, 1800, 100)).toEqual([0, 600, 900, 1200])
  expect(crop(900, 1200, 50)).toEqual([0, 0, 900, 1200])
})

it('не отключает модель очисткой полей и не переносит набранный ключ на другой сервер', async () => {
  const { $, backend } = await settings({url: 'https://ai-gateway.vercel.sh/v1',model: 'bytedance/seedream-4.5',hasKey:true})
  $('#chat-url').value = 'https://first.example/v1'
  $('#chat-url').dispatchEvent(new Event('input',{bubbles:true}))
  $('#chat-key').value = 'test'
  $('#chat-url').value = 'https://other.example/v1'
  $('#chat-url').dispatchEvent(new Event('input',{bubbles:true}))
  expect($('#chat-key').value).toBe('')
  $('#chat-url').value = ''
  $('#img-url').value = ''
  $('#img-name').value = ''
  $('#chat-model').dispatchEvent(new Event('submit',{cancelable:true}))
  await Promise.resolve()
  expect(backend.SetImageSettings).not.toHaveBeenCalled()
  expect($('#img-result').textContent).toContain('Отключить')
})

it('проверяет без сохранения и игнорирует ответ после смены модели', async () => {
  const { $, backend, toast } = await settings({url:'https://ai-gateway.vercel.sh/v1',model:'google/gemini-3-pro-image',hasKey:true})
  const pending = Promise.withResolvers()
  backend.CheckModelConnection = vi.fn(() => pending.promise)
  $('#img-check').click()
  expect($('#img-check').disabled).toBe(true)
  $('#img-preset').value='vercel-seedream'
  $('#img-preset').dispatchEvent(new Event('change',{bubbles:true}))
  expect($('#img-key-saved').hidden).toBe(false)
  pending.resolve({ok:true,note:'Устаревший ответ'})
  await Promise.resolve()
  expect(toast).not.toHaveBeenCalled()
  expect($('#img-result').hidden).toBe(true)
  expect($('#chat-settings-save').disabled).toBe(false)
  expect(backend.SetImageSettings).not.toHaveBeenCalled()
  expect(backend.SetChatSettings).not.toHaveBeenCalled()
})

it.each(['chat', 'img'])('при успехе %s оставляет только уведомление, при ошибке сохраняет пояснение', async kind => {
  const { $, backend, toast } = await settings({ url: 'https://ai-gateway.vercel.sh/v1', model: 'bytedance/seedream-4.5', hasKey: true })
  backend.CheckModelConnection = vi.fn().mockResolvedValueOnce({ok:false,note:'Проверьте ключ'}).mockResolvedValueOnce({ok:true,note:'Ключ принят'})
  const box = $('#' + kind + '-result')
  const button = $('#' + kind + '-check')
  button.click()
  await vi.waitFor(() => expect(box.hidden).toBe(false))
  expect(box.textContent).toContain('Проверьте ключ')
  box.querySelector('button').click()
  expect(box.hidden).toBe(true)
  button.click()
  await vi.waitFor(() => expect(toast).toHaveBeenCalledTimes(2))
  expect(toast.mock.calls[1][1]).toContain('Ключ принят')
  expect(box.hidden).toBe(true)
  expect(box.textContent).not.toContain('Ключ принят')
})
