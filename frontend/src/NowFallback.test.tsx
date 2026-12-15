// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { api } from './api'
import { NowView } from './DocViews'

vi.mock('./NowMarkdown', () => { throw new Error('chunk no longer available') })

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('оставляет текст доступным при смене версии на сервере', async () => {
  const markdown = '## План <b>на сегодня</b>'
  vi.spyOn(api, 'now').mockResolvedValue({ markdown })
  render(<NowView />)
  const text = await screen.findByText(markdown)
  expect(text.tagName).toBe('PRE')
  expect(text.querySelector('b')).toBeNull()
})
