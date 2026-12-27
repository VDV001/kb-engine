import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

const day = { date: '2026-12-01', calls: 3, in: 3, out: 3, failed: 0 }
const call = (source, pico, extra = {}) => ({
  at: day.date + 'T10:00:00Z', purpose: 'answer', title: 'Ответ', model: 'alias',
  route: 'gateway', counted: true, in: 1, out: 1, firstMs: 2, tookMs: 5,
  price: { source, pico }, ...extra,
})
const stats = calls => ({
  calls, days: [day], total: { ...day, calls: calls.length }, prev: day, models: [], purposes: [],
})
const spend = (estimatedPico = '500000000000') => ({
  actualPico: '1200000000000', actualCalls: 1, estimatedPico, estimatedCalls: 1, unknownCalls: 1,
})
function page(app) {
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), app)
  const el = selector => win.document.querySelector(selector)
  el('#st-t-log').click()
  return { win, el }
}

it('суммирует все совпадения до ограничения в 200 строк, сохраняя пикодоллары', async () => {
  const calls = [
    call('actual', '9007199254740993'), call('own', '1'), call('catalog', '2'),
    ...Array.from({ length: 197 }, () => call('actual', '0')),
    call('actual', '1'), call('unknown'),
    ...[{ model: 'other' }, { route: 'custom' }, { chat: 'other' }, { purpose: 'search' },
      { at: '2026-11-30T10:00:00Z' }, { at: '2026-12-02T10:00:00Z' }]
      .map(fields => call('actual', '1000000000000', fields)),
  ].map(c => ({ chat: 'one', ...c }))
  const { win, el } = page({ Stats: async () => stats(calls) })
  await win.openStats()
  win.stGo('log', {
    from: day.date, to: day.date, model: 'canonical', logIDs: ['alias', 'canonical'],
    route: 'gateway', chat: 'one', purpose: 'answer',
  })
  expect(win.document.querySelectorAll('#st-body tr.row')).toHaveLength(200)
  const summary = el('.st-spend').textContent.replace(/\s/g, '')
  expect(summary).toContain('Факт$9007,199254740994')
  expect(summary).toContain('Оценка$0,000000000003')
  expect(summary).toContain('Безцены1')
  expect(el('[data-i="1"]').textContent).toContain('свой тариф')
  expect(el('[data-i="2"]').textContent).toContain('каталог')
})

it('отличает нулевой факт от неизвестной цены даже при старом billedUSD', async () => {
  const calls = [call('actual', '0'), call('unknown', '', { billedUSD: 2 }), call('catalog', '')]
  const { win, el } = page({ Stats: async () => stats(calls) })
  await win.openStats()
  expect(el('[data-i="0"]').textContent).toContain('Факт · $0,00')
  expect(el('[data-i="1"]').textContent).toContain('Цена неизвестна')
  el('[data-i="2"]').click()
  expect(el('#st-card').textContent).toContain('Цена неизвестна')
  expect(el('.st-spend').textContent).toContain('Без цены 2')
})

it('показывает группы Пульта и пересчитывает выделение Ленты, включая вызов без токенов', async () => {
  const calls = [
    call('actual', '1200000000000'), call('unknown', undefined, { counted: false }),
    call('catalog', '500000000000', { at: '2026-12-02T11:00:00Z' }),
  ]
  const data = stats(calls)
  const first = { ...day, spend: { ...spend(), estimatedCalls: 0 }, calls: 2 }
  data.days = [first, { ...day, date: '2026-12-02', calls: 1, spend: { ...spend(), actualCalls: 0, unknownCalls: 0 } }]
  data.total.spend = spend()
  data.prev.spend = spend('300000000000')
  data.purposes = [{ ...data.total, id: 'answer', title: 'Ответ' }]
  data.models = [{ ...data.total, id: 'alias', title: 'Модель' }]
  const Stats = vi.fn(async () => data)
  const { win, el } = page({ Stats })
  el('#st-t-pulse').click()
  await win.openStats()
  expect(el('.st-spend-summary details').textContent).toContain('$0,30')
  expect(el('[data-model]').textContent).toContain('$1,20')
  expect(el('.st-purpose').textContent).toContain('Без цены 1')
  win.eval('st.feedSel = { from: "2026-12-01", to: "2026-12-01" }')
  el('#st-t-feed').click()
  expect(el('.st-spend-summary').textContent).toContain('Оценка —')
  expect(el('[data-fm]').textContent).toContain('Без цены 1')
  el('#st-feed-log').click()
  expect(el('.st-spend-summary').textContent).toContain('Факт $1,20')
  expect(el('.st-spend-summary').textContent).not.toContain('$0,50')
  expect(Stats).toHaveBeenCalledTimes(1)
})

it('обновляет оценку в Деньгах и Журнале один раз после сохранения тарифа', async () => {
  let rate = '500000000000'
  const Stats = vi.fn(async () => stats([call('actual', '1200000000000'), call('own', rate), call('unknown')]))
  const StatsMoney = vi.fn(async () => ({
    month: '2026-12', daysPassed: 1, daysInMonth: 31, days: [1.7], spent: 1.7, forecast: 3,
    limit: '', spend: spend(rate), daySpend: [spend(rate)],
    purposes: [{ id: 'answer', title: 'Ответ', cost: 1.7, spend: spend(rate) }],
    chats: [{ id: 'chat', title: 'Чат', cost: 0, share: 0, calls: 1, spend: { unknownCalls: 1 } }],
    models: [{ id: 'alias', calls: 3, priceable: true, source: 'своя', in: '1', out: '2', spend: spend(rate) }],
  }))
  const SetModelPrice = vi.fn(async () => { rate = '750000000000' })
  const SetSpendLimit = vi.fn(async () => {})
  const { win, el } = page({ Stats, StatsMoney, SetModelPrice, SetSpendLimit })
  await win.openStats()
  el('#st-t-money').click()
  await vi.waitFor(() => expect(el('[data-psave]')).toBeTruthy())
  expect(el('[data-mp]').textContent).toContain('$0,50')
  expect(el('[data-mc]').textContent).toContain('Без цены 1')
  const chart = el('#st-c6 svg')
  chart.getBoundingClientRect = () => ({ left: 0, width: 1000 })
  chart.dispatchEvent(new win.MouseEvent('pointermove', { clientX: 0 }))
  expect(el('.st-tip').textContent).toContain('Оценка $0,50')
  el('#st-lim').value = '5'
  el('#st-lim-save').click()
  await vi.waitFor(() => expect(StatsMoney).toHaveBeenCalledTimes(2))
  expect(SetSpendLimit).toHaveBeenCalledExactlyOnceWith('5')
  expect(Stats).toHaveBeenCalledTimes(1)
  el('[data-pin]').value = '1.5'
  el('[data-psave]').click()
  await vi.waitFor(() => expect(el('[data-mi]')?.textContent).toContain('$0,75'))
  expect(SetModelPrice).toHaveBeenCalledExactlyOnceWith('alias', '1.5', '2')
  el('[data-mk="spent"]').click()
  await vi.waitFor(() => expect(el('[data-i="1"]')?.textContent).toContain('$0,75'))
  expect(el('[data-i="0"]').textContent).toContain('Факт · $1,20')
  expect(Stats).toHaveBeenCalledTimes(2)
  expect(StatsMoney).toHaveBeenCalledTimes(3)
})

it('переиспользует загруженные 90 дней календаря при переходе в Журнал', async () => {
  const Stats = vi.fn(async days => ({
    ...stats([call('own', '100000000000')]),
    days: days === 90 ? [day] : [{ ...day, date: '2026-12-02' }],
  }))
  const { win, el } = page({ Stats })
  await win.openStats()
  el('#st-t-heat').click()
  await vi.waitFor(() => expect(el('[data-day]')).toBeTruthy())
  el('[data-day]').click()
  el('#st-calday-log').click()
  await vi.waitFor(() => expect(el('[data-i="0"]')?.textContent).toContain('$0,10'))
  expect(Stats.mock.calls).toEqual([[30], [90]])
})

it('переходит из месячной сводки к тем же вызовам при отличающемся снимке статистики', async () => {
  const rows = [
    call('actual', '1200000000000', { chat: 'one' }),
    call('own', '500000000000', { chat: 'one' }),
    call('unknown', undefined, { chat: 'one' }),
    call('actual', '3000000000000', { chat: 'other' }),
  ]
  const Stats = vi.fn(async () => stats([]))
  const StatsMoney = vi.fn(async () => ({
    month: '2026-12', daysPassed: 1, daysInMonth: 31, days: [4.7], spent: 4.7, forecast: 4.7,
    limit: '', spend: { ...spend(), actualPico: '4200000000000', actualCalls: 2 }, journal: rows,
    purposes: [], models: [],
    chats: [{ id: 'one', title: 'Первый чат', cost: 1.7, share: 1.7 / 4.7, calls: 3, spend: spend() }],
  }))
  const { win, el } = page({ Stats, StatsMoney })
  await win.openStats()
  el('#st-t-money').click()
  await vi.waitFor(() => expect(el('[data-mc]')).toBeTruthy())
  el('[data-mc]').click()
  expect(win.document.querySelectorAll('#st-body tr.row')).toHaveLength(3)
  const summary = el('.st-spend-summary').textContent
  expect(summary).toContain('Факт $1,20 (1)')
  expect(summary).toContain('Оценка $0,50 (1)')
  expect(summary).toContain('Без цены 1')
  expect(el('#st-ctx-text').textContent).toContain('Первый чат')
  expect(Stats).toHaveBeenCalledTimes(1)
})

it('показывает ступенчатый тариф и открывает строки фактически ответившей модели', async () => {
  const rows = [
    call('catalog', '70000000', { reportingModel: 'provider/fallback', responseModel: 'provider/fallback' }),
    call('own', '50000000', { reportingModel: 'alias' }),
  ]
  const group = { actualPico: '0', actualCalls: 0, estimatedPico: '70000000', estimatedCalls: 1, unknownCalls: 0 }
  const { win, el } = page({
    Stats: async () => stats(rows),
    StatsMoney: async () => ({
      month: '2026-12', daysPassed: 1, daysInMonth: 31, days: [0.00012], spent: 0.00012, forecast: 0.00372,
      limit: '', purposes: [], chats: [], journal: rows,
      models: [{
        id: 'provider/fallback', route: 'gateway', logIDs: ['alias'], cost: 0.00007,
        calls: 1, priceable: true, source: 'шлюз', catalogPricing: 'tiered', spend: group,
      }],
    }),
  })
  await win.openStats()
  el('#st-t-money').click()
  await vi.waitFor(() => expect(el('[data-mi]')?.textContent).toContain('Каталог · ступени'))
  el('[data-model-spend]').click()
  expect(win.document.querySelectorAll('#st-body tr.row')).toHaveLength(1)
  expect(el('#st-body tr.row').textContent).toContain('Ответила provider/fallback')
  expect(el('.st-spend-summary').textContent).toContain('Оценка $0,00007 (1)')
})

it.each([
  ['9999999999999999999', 'Расход почти достиг лимита месяца.'],
  ['10000000000000000000', 'Лимит месяца достигнут.'],
  ['10000000000000000001', 'Лимит месяца превышен.'],
])('сравнивает расход %s с лимитом до округления', async (actualPico, warning) => {
  const { win, el } = page({
    Stats: async () => stats([]),
    StatsMoney: async () => ({
      month: '2026-12', daysPassed: 1, daysInMonth: 31, days: [10_000_000], spent: 10_000_000,
      forecast: 10_000_000, forecastPico: actualPico, limit: '10000000', purposes: [], chats: [], models: [],
      spend: { actualPico, actualCalls: 1, estimatedPico: '0', estimatedCalls: 0, unknownCalls: 0 },
    }),
  })
  await win.openStats()
  el('#st-t-money').click()
  await vi.waitFor(() => expect(el('.st-warn')?.textContent).toBe(warning))
})
