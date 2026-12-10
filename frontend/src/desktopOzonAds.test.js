// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { expect, it, vi } from 'vitest'

function setup(backend) {
  const app = readFileSync('../desktop/frontend/app.js', 'utf8')
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  document.body.innerHTML = new DOMParser().parseFromString(html, "text/html").querySelector("#mk-ads").outerHTML
  const select = (selector) => document.querySelector(selector)
  const script = app.slice(app.indexOf('let adsSeq'), app.indexOf('// Ниша из MPStats (#580): обе ниши'))
  const loadAds = new Function('$', 'native', 'errText', 'esc', 'fmt', 'shOzonSKU', script + '\nreturn { openAds, adsSelectCabinet }')
  return { select, ...loadAds(select, () => backend, String, String, String, String) }
}

it('ожидает текущую выгрузку при возвращении к рекламному кабинету', async () => {
  const report = { campaign: '42', from: '2026-11-02', to: '2026-11-03', rows: [], loadedAt: '2026-11-04T00:00:00Z' }
  let finish
  const calculate = vi.fn(() => new Promise(resolve => { finish = resolve }))
  const backend = {
    Connections: async () => ['one', 'two'].map(id => ({ id, name: id, kind: 'ozon-ads', enabled: true })),
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания' }],
    MarketsOzonAdsLast: async () => null,
    MarketsOzonAdsReport: calculate,
  }
  const { select, openAds, adsSelectCabinet } = setup(backend)
  const submit = () => select('#ads-form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))

  await openAds()
  expect(select('#ads-load').disabled).toBe(false)
  select('#ads-from').value = report.from
  select('#ads-to').value = report.to
  submit()
  select('#ads-cab').value = 'two'
  await adsSelectCabinet()
  select('#ads-cab').value = 'one'
  const returning = adsSelectCabinet()
  await Promise.resolve()
  await Promise.resolve()
  expect(select('#ads-load').disabled).toBe(true)
  expect(select('#ads-note').textContent).toContain('готовит отчет')
  submit()
  expect(calculate).toHaveBeenCalledTimes(1)
  finish(report)
  await returning
  expect(select('#ads-summary').textContent).toContain('2026-11-02')
  expect(select('#ads-load').disabled).toBe(false)
})

it('не сбрасывает новый период при возврате к кабинету с незавершённой выгрузкой', async () => {
  const report = { campaign: '42', from: '2026-12-01', to: '2026-12-09', rows: [], loadedAt: '2026-12-10T00:00:00Z' }
  let finish
  const backend = {
    Connections: async () => ['one', 'two'].map(id => ({ id, name: id, kind: 'ozon-ads', enabled: true })),
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания' }],
    MarketsOzonAdsLast: async () => null,
    MarketsOzonAdsReport: () => new Promise(resolve => { finish = resolve }),
  }
  const { select, openAds, adsSelectCabinet } = setup(backend)
  await openAds()
  select('#ads-from').value = report.from
  select('#ads-to').value = report.to
  select('#ads-form').dispatchEvent(new Event('submit', { cancelable: true }))
  select('#ads-cab').value = 'two'
  await adsSelectCabinet()
  select('#ads-cab').value = 'one'
  const returning = adsSelectCabinet()
  select('#ads-from').value = '2026-12-03'
  select('#ads-from').dispatchEvent(new Event('change'))
  finish(report)
  await returning
  expect(select('#ads-from').value).toBe('2026-12-03')
  expect(select('#ads-campaign').value).toBe('42')
  expect(select('#ads-summary').hidden).toBe(true)
  expect(select('#ads-load').disabled).toBe(false)
})

it('скрывает прежний отчёт, если список доступных кабинетов больше не читается', async () => {
  const connections = vi.fn(async () => [{ id: 'one', name: 'Первый', kind: 'ozon-ads', enabled: true }])
  const backend = {
    Connections: connections,
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания' }],
    MarketsOzonAdsLast: async () => ({
      campaign: '42',
      model: 'CPC',
      from: '2026-11-02',
      to: '2026-11-03',
      loadedAt: '2026-11-04T00:00:00Z',
      rows: [{ sku: '123', impressions: 100, clicks: 7, orders: 1, spend: '35.00', sales: '250.00' }],
    }),
  }
  const { select, openAds } = setup(backend)

  await openAds()
  expect(select('#ads-summary').hidden).toBe(false)
  expect(select('#ads-result').hidden).toBe(false)
  expect(select('#ads-profit-unit-offer').hidden).toBe(true)

  connections.mockRejectedValueOnce('Подключения недоступны')
  await openAds()
  expect(select('#ads-note').textContent).toBe('Подключения недоступны')
  expect(select('#ads-load').disabled).toBe(true)
  expect(select('#ads-summary').hidden).toBe(true)
  expect(select('#ads-result').hidden).toBe(true)

  await openAds()
  expect(select('#ads-result').hidden).toBe(false)
})

it('отбрасывает историю прежнего SKU и различает отсутствие результата и ноль', async () => {
  let finish
  const history = vi.fn((_cabinet, _campaign, sku) => sku === '101'
    ? new Promise(resolve => { finish = resolve })
    : Promise.resolve({ bidSnapshots: [], dailyResults: [{ date: '2026-11-03', loadedAt: '2026-11-04T07:00:00Z', clicks: 0, impressions: 5, spend: '0.00', ctr: 0 }] }))
  const backend = {
    Connections: async () => [{ id: 'one', name: 'Первый', kind: 'ozon-ads', enabled: true }],
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания' }],
    MarketsOzonAdsLast: async () => ({
      campaign: '42', from: '2026-11-02', to: '2026-11-03', loadedAt: '2026-11-04T00:00:00Z',
      rows: [{ sku: '101' }, { sku: '102' }],
    }),
    MarketsOzonAdsHistory: history,
  }
  const { select, openAds } = setup(backend)
  await openAds()
  const panel = select('#ads-history')
  panel.open = true
  panel.dispatchEvent(new Event('toggle'))
  const sku = select('#ads-history-sku')
  sku.value = '102'
  sku.dispatchEvent(new Event('change'))
  await Promise.resolve()
  finish({ bidSnapshots: [{ at: '2026-11-05T00:00:00Z', currentBid: '999' }], dailyResults: [] })
  await Promise.resolve()

  expect(history.mock.calls).toEqual([['one', '42', '101'], ['one', '42', '102']])
  expect(select('#ads-history-bids').textContent).toContain('Снимков ставок пока нет')
  expect(select('#ads-history-bids').textContent).not.toContain('999')
  expect([...select('#ads-history-days').querySelectorAll('tbody tr td')].map(cell => cell.textContent)).toEqual([
    '5', '0', '0 %', '—', '0,00 ₽', '—', expect.any(String),
  ])
})
