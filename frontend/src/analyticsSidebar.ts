import type { Entry } from './api'
import { dateOf } from './catalog'

// Оба расчета берут dateOf — то есть date_added, а при его отсутствии
// date_created. Исходный дашборд считал ТОЛЬКО по date_created, и на этой базе
// это другой факт: 862 записи несут только date_added, 461 только
// date_created. По исходной формуле «рост за 12 недель» получался +92, потому
// что считалась треть базы; здесь выходит +582, потому что считается вся.
// Вопрос «когда категорию пополняли» отвечает дата попадания в базу, а не
// дата, когда автор написал статью. Лента активности на дашборде считает так
// же — два вида, отвечающие на один вопрос, обязаны отвечать одинаково.

/** Категория, которую давно не пополняли. */
export interface StaleCategory {
  category: string
  /** Полных недель с последнего пополнения. */
  weeks: number
  /** Размер категории целиком: вопрос «сколько знания стынет», а не
   * «сколько записей просрочено». */
  count: number
}

const DAY_MS = 24 * 60 * 60 * 1000
const DAYS_PER_WEEK = 7

// Shift by the offset at this instant before choosing its local calendar day.
function localDay(date: Date): number {
  return Math.floor((date.getTime() - date.getTimezoneOffset() * 60_000) / DAY_MS)
}

function entryDay(entry: Entry): number {
  const date = dateOf(entry)
  const time = Date.parse(date)
  // A catalog date without a time already names a calendar day.
  return /^\d{4}-\d{2}-\d{2}$/.test(date) ? time / DAY_MS : localDay(new Date(time))
}

/**
 * staleCategories ranks categories by how long it has been since anything was
 * added to them. A category with no dated entry at all is left out rather than
 * ranked as infinitely stale: absence of a date is absence of an answer.
 */
export function staleCategories(entries: Entry[], today: Date, limit: number): StaleCategory[] {
  const end = localDay(today)
  const latest = new Map<string, number>()
  const size = new Map<string, number>()
  for (const e of entries) {
    size.set(e.category, (size.get(e.category) ?? 0) + 1)
    const day = entryDay(e)
    if (Number.isNaN(day)) continue
    latest.set(e.category, Math.max(latest.get(e.category) ?? -Infinity, day))
  }
  return [...latest.entries()]
    .map(([category, day]) => ({
      category,
      weeks: Math.floor((end - day) / DAYS_PER_WEEK),
      count: size.get(category) ?? 0,
    }))
    .sort((a, b) => b.weeks - a.weeks)
    .slice(0, limit)
}

/** Рост по неделям: сколько записей добавлено в каждую из последних недель. */
export interface Growth {
  weeks: number[]
  total: number
  /** Среднее за неделю, округленное до десятой: «7.7/нед» как в исходнике. */
  perWeek: number
}

/**
 * weeklyGrowth buckets entries into the last n weeks, oldest first. The window
 * ends today, so the rightmost bucket is the current, partial week — that is
 * what «за последние n недель» means to a reader.
 */
export function weeklyGrowth(entries: Entry[], today: Date, n: number): Growth {
  const weeks = new Array<number>(n).fill(0)
  const end = localDay(today)
  for (const e of entries) {
    const day = entryDay(e)
    if (Number.isNaN(day)) continue
    const back = Math.floor((end - day) / DAYS_PER_WEEK)
    if (back < 0 || back >= n) continue
    weeks[n - 1 - back]++
  }
  const total = weeks.reduce((s, x) => s + x, 0)
  return { weeks, total, perWeek: Math.round((total / n) * 10) / 10 }
}
