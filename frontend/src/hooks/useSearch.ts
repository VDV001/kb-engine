import { useEffect, useState } from 'react'
import { api } from '../api'

/** Сколько ждать после последнего нажатия, прежде чем спрашивать сервер. */
const DEBOUNCE_MS = 200

/**
 * Ответ витрине на вопрос «какие записи подходят под текст».
 *
 * Считает не витрина: текстовый поиск живет в usecase движка, и до #252 здесь
 * лежала вторая реализация того же правила на TypeScript — «кубернетес» давал
 * 10 записей в терминале и ноль в браузере.
 *
 * found === null означает «текст не спрашивали». Пустое множество означает
 * «спрашивали, не нашлось»: это разные ответы, и на отказе сети возвращается
 * ИМЕННО пустое множество вместе с текстом ошибки — молчаливый откат к полному
 * каталогу выдал бы неработающий поиск за плохо ищущий.
 */
export function useSearch(query: string): {
  found: Set<number> | null
  loading: boolean
  error: string
} {
  const q = query.trim()
  // Одинокая решетка — начало запроса про номер, а не сам запрос: пока цифру
  // не набрали, список не должен схлопываться в пустоту.
  const asked = q !== '' && q !== '#'

  // A new query invalidates the old error before the debounce starts.
  const [result, setResult] = useState<{ query: string; found: Set<number>; error: string } | null>(null)
  if (result && result.query !== q) setResult(null)

  useEffect(() => {
    if (!asked) return
    let live = true
    const timer = setTimeout(() => {
      api.search(q)
        .then(entries => {
          if (live) setResult({ query: q, found: new Set(entries.map(e => e.id)), error: '' })
        })
        .catch((err: unknown) => {
          if (live) setResult({ query: q, found: new Set(), error: err instanceof Error ? err.message : String(err) })
        })
    }, DEBOUNCE_MS)
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [q, asked])

  if (!asked || result?.query !== q) return { found: null, loading: asked, error: '' }
  return { found: result.found, loading: false, error: result.error }
}
