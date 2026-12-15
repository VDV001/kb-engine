// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { api } from './api'
import { DocumentView, NowView } from './DocViews'

const imports = vi.hoisted(() => ({ count: 0 }))
vi.mock('react-markdown', async importOriginal => {
  imports.count++
  return importOriginal()
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('откладывает Markdown до появления документа и сохраняет таблицы GFM', async () => {
  const view = render(<DocumentView name="Team" load={async () => null} />)
  await screen.findByText(/не настроен/i)
  expect(imports.count).toBe(0)
  vi.spyOn(api, 'now').mockResolvedValue({ markdown: '## Отчёт\n\n| Название |\n|---|\n| Материалы |' })
  view.rerender(<NowView />)
  expect((await screen.findByRole('cell')).textContent).toBe('Материалы')
  expect(imports.count).toBe(1)
})
