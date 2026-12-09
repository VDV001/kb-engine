import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Entry } from './api'
import { staleCategories, weeklyGrowth } from './analyticsSidebar'

const e = (over: Partial<Entry>): Entry => ({
  id: 1,
  title: 'x',
  category: 'meta',
  kind: 'article',
  lifecycle: 'active',
  ...over,
})

// «Сегодня» передается, а не берется из часов: тест, зависящий от текущей даты,
// начинает падать сам по себе через неделю после написания.
const today = new Date('2026-07-31')

describe('staleCategories', () => {
  it('сортирует по давности последнего пополнения', () => {
    const got = staleCategories(
      [
        e({ id: 1, category: 'design-tools', date_added: '2026-03-27' }),
        e({ id: 2, category: 'golang', date_added: '2026-07-30' }),
        e({ id: 3, category: 'nodejs', date_added: '2026-04-03' }),
        e({ id: 4, category: 'golang', date_added: '2026-07-01' }),
      ],
      today,
      2,
    )
    expect(got.map((c) => c.category)).toEqual(['design-tools', 'nodejs'])
    expect(got[0].weeks).toBe(18)
    // Счетчик — размер категории целиком, а не число старых записей: вопрос
    // «сколько знания стынет», а не «сколько записей просрочено».
    expect(got[0].count).toBe(1)
  })

  it('категория без дат не выдает себя за свежую', () => {
    const got = staleCategories([e({ category: 'meta' })], today, 5)
    expect(got).toHaveLength(0)
  })
})

describe('weeklyGrowth', () => {
  it('складывает записи по неделям и считает итог', () => {
    const got = weeklyGrowth(
      [
        e({ id: 1, date_added: '2026-07-30' }),
        e({ id: 2, date_added: '2026-07-29' }),
        e({ id: 3, date_added: '2026-07-20' }),
      ],
      today,
      2,
    )
    expect(got.weeks).toHaveLength(2)
    expect(got.total).toBe(3)
    // Последняя неделя — правый край: 29 и 30 июля попадают в нее вдвоем.
    expect(got.weeks[got.weeks.length - 1]).toBe(2)
  })
})

describe('календарные границы в Europe/Berlin', () => {
  beforeEach(() => vi.stubEnv('TZ', 'Europe/Berlin'))
  afterEach(() => vi.unstubAllEnvs())

  it.each([0, 23])('учитывает весь местный день и первое число окна (час %i)', (hour) => {
    const now = new Date(2026, 2, 30, hour, 15)
    expect(now.getTimezoneOffset()).toBe(-120)
    expect(new Date(2026, 2, 24).getTimezoneOffset()).toBe(-60)
    const got = weeklyGrowth(
      [
        e({ date_added: '2026-03-23' }),
        e({ date_added: '2026-03-24' }),
        e({ date_created: '2026-03-30' }),
        e({ date_added: '2026-03-30' }),
        e({ date_added: '2026-03-31', date_created: '2026-03-30' }),
      ],
      now,
      2,
    )
    expect(got).toEqual({ weeks: [1, 3], total: 4, perWeek: 2 })
  })

  it('считает давность категории в полных календарных неделях', () => {
    const now = new Date(2026, 2, 30, 0, 15)
    const got = staleCategories(
      [
        e({ category: 'week-old', date_added: '2026-03-23' }),
        e({ category: 'current', date_added: '2026-03-24' }),
        e({ category: 'today', date_added: '2026-03-30' }),
        e({ category: 'week-old', date_added: '2026-03-31' }),
        e({ category: 'future-only', date_added: '2026-03-31' }),
      ],
      now,
      5,
    )
    expect(got.map(({ category, weeks }) => [category, weeks])).toEqual([
      ['week-old', 1],
      ['current', 0],
      ['today', 0],
    ])
    expect(got[0].count).toBe(2)
  })
})
