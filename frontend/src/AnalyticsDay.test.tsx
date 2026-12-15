// @vitest-environment jsdom
import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { AnalyticsView } from './AnalyticsView'
import { api } from './api'

vi.mock('./api', () => ({
  api: {
    graph: vi.fn(async () => ({ nodes: [], edges: [] })),
    engine: vi.fn(async () => ({ sources: [] })),
  },
}))

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.clearAllMocks()
})

const stats = {
  total: 2, by_category: { meta: 1, docs: 1 }, by_lifecycle: {}, by_verdict: {}, by_kind: {},
  health: { total: 2, processed: 2, with_notes: 0, notes_base: 2 },
}
const entries = ['meta', 'docs'].map((category, id) => ({
  id, category, title: category, kind: 'article', lifecycle: 'active', date_added: '2026-01-01',
}))

it('аналитика обновляет дату и окно в 12 недель вместе', async () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date(2026, 2, 25, 23, 59, 59))
  const config = { patterns: null, gaps: null, contradictions: null, manifesto_quotes: null }
  const props = { stats, entries, config }
  const { rerender } = render(<AnalyticsView {...props} />)
  await act(async () => {})
  expect(screen.getByText('25.03.2026')).toBeDefined()
  expect(screen.getByText(/\+2 · ср/)).toBeDefined()
  await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
  rerender(<AnalyticsView {...props} />)
  expect(screen.getByText('26.03.2026')).toBeDefined()
  expect(api.graph).toHaveBeenCalledTimes(1)
  expect(api.engine).toHaveBeenCalledTimes(1)
  expect(screen.queryByText('Рост за 12 недель')).toBeNull()
})
