// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'

it('centers the update label in Settings and lets it wrap when space runs out', () => {
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  const settings = new DOMParser().parseFromString(html, 'text/html').querySelector('.settings-nav')
  const style = document.createElement('style')
  style.textContent = readFileSync('../desktop/frontend/style.css', 'utf8')
  document.head.append(style)
  document.body.append(settings)
  try {
    const button = settings.querySelector('#settings-update')
    const label = button.querySelector('.upd-run-t')
    expect(getComputedStyle(button).justifyContent).toBe('center')
    expect(getComputedStyle(label).flexWrap).toBe('wrap')
  } finally {
    settings.remove()
    style.remove()
  }
})
