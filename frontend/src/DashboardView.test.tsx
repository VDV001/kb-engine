// @vitest-environment jsdom
import { act, cleanup, render } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { DashboardView } from './DashboardView'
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

it('повторный рендер панели сохраняет сектора и активность без нового запроса', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(2026, 2, 25, 12))
  const props = { stats, entries, onPickTag: vi.fn() }
  const { container, rerender } = render(<DashboardView {...props} />)
  await act(async () => {})
  const offsets = () => Array.from(container.querySelectorAll('circle[stroke-dashoffset]'),
    circle => Number(circle.getAttribute('stroke-dashoffset')))
  const before = offsets()
  expect(before).toEqual([0, expect.any(Number)])
  expect(before[1]).toBeLessThan(0)
  const content = container.textContent
  rerender(<DashboardView {...props} />)
  expect(offsets()).toEqual(before)
  expect(container.textContent).toBe(content)
  expect(api.graph).toHaveBeenCalledTimes(1)
})

it('учитывает запись нового местного дня сразу после полуночи', async () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date(2026, 2, 25, 23, 59, 59))
  const { container } = render(<DashboardView stats={stats} entries={entries.map(e => ({ ...e, date_added: '2026-03-26' }))} onPickTag={vi.fn()} />)
  const last = () => container.querySelectorAll('div[title="2026-03-26: 2"]')
  const previous = last().length
  await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
  expect(last().length).toBeGreaterThan(previous)
  expect(api.graph).toHaveBeenCalledTimes(1)
})
