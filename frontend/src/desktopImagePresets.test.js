// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { expect, it, vi } from 'vitest'

async function settings(saved) {
  const app = readFileSync('../desktop/frontend/app.js', 'utf8')
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  document.body.innerHTML = new DOMParser().parseFromString(html, 'text/html').querySelector('#img-model').outerHTML
  const $ = selector => document.querySelector(selector)
  const backend = { ImageSettings: async () => saved, SetImageSettings: vi.fn() }
  const source = app.slice(app.indexOf('const shImg ='), app.indexOf('// --- Портрет «Что DVK помнит обо мне»'))
  const load = new Function('$', 'native', 'toast', 'errText', source + '\nreturn loadImageSettings')
  await load($, () => backend, () => {}, String)()
  return { $, backend }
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
  expect(preset.options).toHaveLength(5)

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
