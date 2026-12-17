import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

const hotText = '# HOT\nПравило <пример> & детали'

async function openMemory(topics, problems = []) {
  const memory = {
    dir: '/Users/example/memory',
    exists: true,
    hot: { text: hotText, runes: Array.from(hotText).length, tokens: 10, limit: 200, topics },
    cold: [],
    queue: [],
    journal: [],
    problems,
    decisions: [],
    health: { mode: 'ok', total: 100, today: '2026-01-15', parts: [], reasons: [], rules: [], events: [] },
  }
  const { document } = openDesktopPage(async () => Response.json({ hits: [], indexed: 0 }), {
    Modules: async () => [{ id: 'memory', enabled: true }],
    MemoryState: async () => memory,
  })

  const memoryButton = await vi.waitFor(() => {
    const button = document.querySelector('[data-tab="module:memory"]')
    expect(button).toBeTruthy()
    return button
  })
  memoryButton.click()
  await vi.waitFor(() => expect(document.querySelector('.mm-pane h3')?.textContent).toContain('Здоровье'))

  return id => {
    document.querySelector(`[data-mm="sel"][data-v="${id}"]`).click()
    return document.querySelector('.mm-pane')
  }
}

it('открывает HOT.md с topics: null и сохраняет текст и метрики при переключении вкладок', async () => {
  const select = await openMemory(null)
  let pane = select('hot')
  expect(pane.querySelector('h3').textContent).toContain('HOT.md')
  expect(pane.querySelector('.mm-topics').textContent).toContain('тем нет')
  expect(pane.querySelector('.mm-text').textContent).toBe(hotText)
  expect(pane.querySelector('.mm-count').textContent).toContain('31 из 200 знаков · 16% · на глаз 10 токенов')
  expect(pane.querySelector('[role="meter"]').getAttribute('aria-valuenow')).toBe('31')
  expect(pane.querySelector('[role="meter"]').getAttribute('aria-valuemax')).toBe('200')

  for (const [id, message] of [
    ['cold', 'Холодный слой пуст'],
    ['journal', 'Файлов нет'],
    ['queue', 'Очередь пуста'],
    ['health', 'Память в порядке'],
  ]) {
    expect(select(id).textContent).toContain(message)
  }

  pane = select('hot')
  expect(pane.querySelector('.mm-text').textContent).toBe(hotText)
})

it('показывает названия тем в HOT.md, когда они есть', async () => {
  const select = await openMemory(['Архитектура & API', 'Решения <DVK>'])
  const pane = select('hot')
  expect(Array.from(pane.querySelectorAll('.mm-topics .mm-chip'), chip => chip.textContent))
    .toEqual(['Архитектура & API', 'Решения <DVK>'])
})

it('поясняет расчет заполнения HOT.md и оставляет только оценку доверия при успехе', async () => {
  const select = await openMemory(null)
  const pane = select('health')
  const doc = pane.ownerDocument
  const hot = doc.querySelector('[data-mm="sel"][data-v="hot"]')
  expect(hot.dataset.tipB).toContain('весь файл относительно лимита')
  const rules = doc.querySelector('.mh-nav [data-v="rules"]')
  expect(rules.dataset.tipB).toContain('раздела «Правила работы»')
  expect(doc.querySelector('.mm-head').textContent).not.toContain('check: ok')
  expect(doc.querySelector('.mm-head').textContent).toContain('100/100')
  rules.click()
  expect(doc.querySelector('.mm-pane').textContent).toContain('заполнение всего файла')
})

it('сохраняет сообщение при нарушении проверки памяти', async () => {
  const select = await openMemory(null, [{ kind: 'hot-too-big', file: 'HOT.md', detail: 'Превышен лимит' }])
  const doc = select('health').ownerDocument
  expect(doc.querySelector('.mm-head [role="status"]').textContent).toBe('Нарушений: 1')
  expect(doc.querySelector('.mm-problems').textContent).toContain('Превышен лимит')
})

it('после клавиатурного выбора Пульта оставляет фокус на вкладке, а не в шапке', async () => {
  const select = await openMemory(null)
  const doc = select('health').ownerDocument
  const pulse = doc.querySelector('.mh-nav [data-v="pulse"]')
  const matches = pulse.matches.bind(pulse)
  vi.spyOn(pulse, 'matches').mockImplementation(selector => {
    if (selector === '[data-mm-tip]:focus-visible') return true
    return matches(selector)
  })
  pulse.focus()
  pulse.click()
  expect(doc.activeElement).toBe(doc.querySelector('.mh-nav [data-v="pulse"]'))
})
