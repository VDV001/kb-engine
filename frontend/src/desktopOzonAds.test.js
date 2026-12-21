// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { expect, it, vi } from 'vitest'

function setup(backend) {
  const app = readFileSync('../desktop/frontend/app.js', 'utf8')
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  document.body.innerHTML = new DOMParser().parseFromString(html, "text/html").querySelector("#mk-ads").outerHTML
  const select = (selector) => document.querySelector(selector)
  const script = app.slice(app.indexOf('let adsSeq'), app.indexOf('// Ниша из MPStats (#580): обе ниши'))
  const toast = vi.fn()
  const loadAds = new Function('$', 'native', 'errText', 'esc', 'fmt', 'shOzonSKU', 'toast', script + '\nreturn { openAds, adsSelectCabinet }')
  return { select, toast, ...loadAds(select, () => backend, String, String, String, String, toast) }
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

it('показывает готовящийся отчёт и повторную проверку без уведомления об ошибке', async () => {
  const dates = { campaign: '42', from: '2026-11-02', to: '2026-11-03' }
  let pending = true
  const report = vi.fn(async () => ({ ...dates, pending: true }))
  const backend = {
    Connections: async () => [{ id: 'one', name: 'one', kind: 'ozon-ads', enabled: true }],
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания' }],
    MarketsOzonAdsLast: async () => null,
    MarketsOzonAdsPending: async () => pending ? { ...dates, pending: true } : null,
    MarketsOzonAdsReport: report,
  }
  const { select, toast, openAds } = setup(backend)
  await openAds()
  select('#ads-from').value = dates.from
  select('#ads-to').value = dates.to
  select('#ads-to').dispatchEvent(new Event('change'))
  await vi.waitFor(() => expect(select('#ads-load').textContent).toBe('Проверить готовность'))
  const submit = () => select('#ads-form').dispatchEvent(new Event('submit', { cancelable: true }))
  submit()
  await vi.waitFor(() => expect(select('#ads-load').disabled).toBe(false))
  expect(select('#ads-note').textContent).toContain('ещё формирует отчёт')
  expect(select('#ads-summary').hidden).toBe(true)
  expect(toast).not.toHaveBeenCalled()
  pending = false
  report.mockRejectedValueOnce('Сервер не смог сформировать отчёт')
  submit()
  await vi.waitFor(() => expect(toast).toHaveBeenCalledWith(expect.any(String), expect.stringContaining('Сервер не смог'), null, 'bad'))
  expect(select('#ads-note').textContent).toContain('Сервер не смог')
  expect(select('#ads-load').textContent).toBe('Загрузить статистику')
})

it('восстанавливает незавершённый отчёт без списка кампаний', async () => {
  const job = { campaign: '99', from: '2026-11-02', to: '2026-11-03', pending: true, pendingMessage: 'Запрос мог быть принят Ozon' }
  const report = vi.fn(async () => ({ ...job, pending: false, rows: [] }))
  const { select, openAds } = setup({
    Connections: async () => [{ id: 'one', name: 'one', kind: 'ozon-ads', enabled: true }],
    MarketsOzonAdsCampaigns: async () => { throw Error('список недоступен') },
    MarketsOzonAdsLast: async () => null,
    MarketsOzonAdsPending: async () => job,
    MarketsOzonAdsReport: report,
  })
  await openAds()
  expect(select('#ads-campaign').value).toBe(job.campaign)
  expect(select('#ads-from').value).toBe(job.from)
  expect(select('#ads-to').value).toBe(job.to)
  expect(select('#ads-load').disabled).toBe(false)
  expect(select('#ads-note').textContent).toContain(job.pendingMessage)
  select('#ads-form').dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(report).toHaveBeenCalledWith('one', job.campaign, job.from, job.to))
})

it.each([false, true])('ограничивает автопроверки видимого отчёта, ошибка последней проверки %s', async (failLast) => {
  vi.useFakeTimers()
  try {
    const job = { campaign: '42', from: '2026-11-02', to: '2026-11-03', pending: true }
    const check = vi.fn(async () => {
      if (failLast && check.mock.calls.length === 12) throw new Error('Нет связи')
      return job
    })
    const submit = vi.fn(async () => job)
    const pending = vi.fn(async () => job)
    const { select, openAds } = setup({
      Connections: async () => [{ id: 'one', name: 'one', kind: 'ozon-ads', enabled: true }],
      MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания' }],
      MarketsOzonAdsLast: async () => null,
      MarketsOzonAdsPending: pending,
      MarketsOzonAdsCheck: check,
      MarketsOzonAdsReport: submit,
    })
    vi.spyOn(select('#mk-ads'), 'getClientRects').mockReturnValue([{}])
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    await openAds()
    await vi.advanceTimersByTimeAsync(210000)
    expect(check).toHaveBeenCalledTimes(12)
    expect(select('#ads-note').textContent).toContain('Автопроверка завершена')
    if (failLast) expect(select('#ads-note').textContent).toContain('Нет связи')
    expect(submit).not.toHaveBeenCalled()
    expect(select('#ads-load').disabled).toBe(false)
    select('#ads-form').dispatchEvent(new Event('submit', { cancelable: true }))
    await vi.advanceTimersByTimeAsync(0)
    expect(check).toHaveBeenCalledTimes(13)
    check.mockRejectedValueOnce(new Error('Неверный период'))
    pending.mockResolvedValueOnce(null)
    select('#ads-form').dispatchEvent(new Event('submit', { cancelable: true }))
    await vi.advanceTimersByTimeAsync(0)
    expect(select('#ads-load').textContent).toBe('Загрузить статистику')
    select('#ads-form').dispatchEvent(new Event('submit', { cancelable: true }))
    await vi.advanceTimersByTimeAsync(15000)
    expect(submit).toHaveBeenCalledOnce()
    expect(check).toHaveBeenCalledTimes(15)
  } finally {
    vi.restoreAllMocks()
    vi.useRealTimers()
  }
})

it('отделяет текущий состав от отчётных строк и не теряет их расход',async()=>{
  const rows=[
    {sku:'101',inCampaign:true,impressions:200,clicks:100,spend:'275.17',sales:'10000.00',averageCpc:2.7517},
    {sku:'102',inCampaign:false,impressions:0,clicks:0,spend:'0.00',sales:'300.00'},
    {sku:'103',inCampaign:false,impressions:10,clicks:1,spend:'3.03',sales:'0.00'},
  ]
  const {select,openAds}=setup({
    Connections:async()=>[{id:'one',name:'Реклама',kind:'ozon-ads',enabled:true}],
    MarketsOzonAdsCampaigns:async()=>[{id:'42',title:'Кампания'}],
    MarketsOzonAdsLast:async()=>({campaign:'42',model:'CPC',from:'2026-11-02',to:'2026-11-03',loadedAt:'2026-11-04T00:00:00Z',rows}),
  })
  await openAds()
  expect(select('#ads-rows').rows.length).toBe(1)
  expect(select('#ads-count').textContent).toContain('278,20')
  expect(select('#ads-scenario-base').textContent).toContain('275,17')
  select('#ads-include-other').click()
  expect(select('#ads-rows').rows.length).toBe(3)
  expect(select('#ads-rows').textContent).toContain('вне текущего состава')
  select('#ads-q').value='102'
  select('#ads-q').dispatchEvent(new Event('input'))
  expect(select('#ads-rows').rows.length).toBe(1)
  expect(select('#ads-count').textContent).toContain('278,20')
})

it('различает одноимённые кампании по ID в списке и в заголовке отчёта', async () => {
  const { select, openAds } = setup({
    Connections: async () => [{ id: 'one', name: 'one', kind: 'ozon-ads', enabled: true }],
    MarketsOzonAdsCampaigns: async () => [{ id: '41', title: 'Весна' }, { id: '42', title: 'Весна' }, { id: '43' }],
    MarketsOzonAdsLast: async () => ({
      campaign: '42', from: '2026-11-02', to: '2026-11-03', rows: [], loadedAt: '2026-11-04T00:00:00Z',
    }),
  })
  await openAds()
  const list = select('#ads-campaign')
  expect(list.value).toBe('42')
  expect([...list.options].map(o => o.text)).toEqual(['Весна · ID 41', 'Весна · ID 42', 'ID 43'])
  expect(select('#ads-summary').textContent).toContain('Весна · ID 42')
})

async function scenarioFixture(rows) {
  const calculate = vi.fn(async () => ({ expenseCap: '450.00', drr: 5 }))
  const { select, openAds } = setup({
    Connections: async () => [{ id: 'one', name: 'Реклама', kind: 'ozon-ads', enabled: true }],
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Тест' }],
    MarketsOzonAdsLast: async () => ({ campaign: '42', from: '2026-11-02', to: '2026-11-03', loadedAt: '2026-11-04T00:00:00Z', rows }),
    MarketsOzonAdsScenario: calculate,
  })
  await openAds()
  return { select, calculate }
}

it('считает ставку по выбранной строке одинакового SKU и сохраняет выбор при фильтрации', async () => {
  const { select, calculate } = await scenarioFixture([
    { sku: '101', clicks: 10, sales: '1000.00', spend: '50.00', currentBid: '6' },
    { sku: '101', clicks: 90, sales: '9000.00', spend: '450.00', currentBid: '7' },
    { sku: '202', clicks: 5, sales: '500.00', spend: '25.00' },
  ])
  const choice = select('#ads-scenario-sku')
  choice.selectedIndex = 1
  choice.dispatchEvent(new Event('change'))
  select('#ads-scenario-form').dispatchEvent(new Event('submit', { cancelable: true }))
  expect(calculate).toHaveBeenCalledWith('5', 90, '9000.00')
  expect(choice.options[0].text).not.toBe(choice.options[1].text)
  expect(select('#ads-bid-b').value).toBe('7,00')
  select('#ads-q').value = '101'
  select('#ads-q').dispatchEvent(new Event('input'))
  expect(choice.selectedIndex).toBe(1)
  expect(select('#ads-scenario-base').textContent).toContain('90 кликов')
  await Promise.resolve()
  expect(select('#ads-scenario-answer').textContent).toBe('')
})

it('не завышает исходную ставку и поясняет доли копейки', async () => {
  const { select } = await scenarioFixture([
    { sku: '101', clicks: 1000, currentBid: '10.9995', competitiveBid: '0.004' },
    { sku: '202', clicks: 0, currentBid: '1.15' },
  ])
  expect(select('#ads-bid-b').value).toBe('10,99')
  expect(select('#ads-bid-c').value).toBe('')
  expect(select('#ads-scenario-base').textContent).toContain('10,9995')
  expect(select('#ads-scenario-base').textContent).toContain('меньше копейки')
  select('#ads-scenario-sku').value = '202'
  select('#ads-scenario-sku').dispatchEvent(new Event('change'))
  expect(select('#ads-bid-b').value).toBe('1,15')
  expect(select('#ads-scenario-base').textContent).not.toContain('меньше копейки')
})

it('оставляет выбранный уникальный SKU при обновлении отчёта и берёт новые клики', async () => {
  const base = { campaign: '42', from: '2026-11-02', to: '2026-11-03', loadedAt: '2026-11-04T00:00:00Z' }
  const { select, openAds } = setup({
    Connections: async () => [{ id: 'one', name: 'Реклама', kind: 'ozon-ads', enabled: true }],
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Тест' }],
    MarketsOzonAdsLast: async () => ({ ...base, rows: [{ sku: '101', clicks: 1 }, { sku: '202', clicks: 2 }] }),
    MarketsOzonAdsReport: async () => ({ ...base, rows: [{ sku: '101', clicks: 3 }, { sku: '202', clicks: 95 }] }),
  })
  await openAds()
  const choice = select('#ads-scenario-sku')
  choice.value = '202'
  choice.dispatchEvent(new Event('change'))
  select('#ads-form').dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(select('#ads-load').disabled).toBe(false))
  expect(choice.value).toBe('202')
  expect(select('#ads-scenario-base').textContent).toContain('95 кликов')
})

it('явно помечает старые суммы до ответа, при ошибке и после восстановления задания', async () => {
  const dates = { campaign: '42', from: '2026-11-02', to: '2026-11-03' }
  const saved = { ...dates, loadedAt: '2026-11-03T12:00:00Z', rows: [{ sku: '101', spend: '9.00', clicks: 2 }] }
  const job = { ...dates, pending: true }
  const result = Promise.withResolvers()
  const check = vi.fn().mockReturnValueOnce(result.promise)
    .mockRejectedValueOnce(new Error('Нет связи'))
    .mockResolvedValueOnce({ ...saved, loadedAt: '2026-11-04T08:00:00Z', rows: [{ sku: '101', spend: '12.00', clicks: 3 }] })
  const submit = vi.fn()
  const { select, openAds } = setup({
    Connections: async () => [{ id: 'one', name: 'Реклама', kind: 'ozon-ads', enabled: true }],
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Тест' }],
    MarketsOzonAdsLast: async () => saved,
    MarketsOzonAdsPending: async () => job,
    MarketsOzonAdsCheck: check,
    MarketsOzonAdsReport: submit,
  })
  const note = () => select('#ads-note').textContent
  const send = () => select('#ads-form').dispatchEvent(new Event('submit', { cancelable: true }))
  const idle = () => vi.waitFor(() => expect(select('#ads-load').disabled).toBe(false))
  await openAds()
  expect(note()).toContain('предыдущий отчёт')
  expect(note()).toContain(new Date(saved.loadedAt).toLocaleString('ru-RU', { dateStyle: 'short', timeStyle: 'short' }))
  send()
  expect(note()).toContain('предыдущий отчёт')
  result.resolve(job)
  await idle()
  expect(select('#ads-rows').textContent).toContain('9,00')
  send()
  await idle()
  expect(note()).toContain('Нет связи')
  expect(note()).toContain('предыдущий отчёт')
  send()
  await idle()
  expect(note()).not.toContain('предыдущий отчёт')
  expect(select('#ads-rows').textContent).toContain('12,00')
  expect(check).toHaveBeenCalledTimes(3)
  expect(submit).not.toHaveBeenCalled()
})

it('отличает сохранённые цифры от обновления при ошибке восстановления задания', async () => {
  const { select, openAds } = setup({
    Connections: async () => [{ id: 'one', name: 'Реклама', kind: 'ozon-ads', enabled: true }],
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Тест' }],
    MarketsOzonAdsLast: async () => ({ campaign: '42', from: '2026-11-02', to: '2026-11-03',
      loadedAt: '2026-11-03T12:00:00Z', rows: [{ sku: '101', clicks: 1, spend: '5.00' }] }),
    MarketsOzonAdsPending: async () => { throw new Error('Нет связи') },
  })
  await openAds()
  expect(select('#ads-note').textContent).toContain('Нет связи')
  expect(select('#ads-note').textContent).toContain('предыдущий отчёт')
})

it('предупреждает о повторе SKU до ввода затрат даже при скрытой строке и снимает предупреждение после обновления', async () => {
  const unique = { sku: '101', clicks: 10, spend: '50.00', inCampaign: true }
  const base = { campaign: '42', model: 'CPC', from: '2026-11-02', to: '2026-11-03', loadedAt: '2026-11-04T00:00:00Z' }
  const calculate = vi.fn()
  const { select, openAds } = setup({
    Connections: async () => [{ id: 'one', name: 'Реклама', kind: 'ozon-ads', enabled: true }],
    MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Тест' }],
    MarketsOzonAdsLast: async () => ({ ...base, rows: [unique, { ...unique, inCampaign: false }] }),
    MarketsOzonAdsReport: async () => ({ ...base, rows: [unique] }),
    MarketsOzonAdsProfitability: calculate,
  })
  await openAds()
  expect(select('#ads-rows').rows.length).toBe(1)
  expect(select('#ads-profit-form').hidden).toBe(true)
  expect(select('#ads-profit-basis').textContent).toContain('SKU 101')
  expect(select('#ads-profit-basis').textContent).toContain('несколько строк')
  select('#ads-profit-form').dispatchEvent(new Event('submit', { cancelable: true }))
  expect(calculate).not.toHaveBeenCalled()
  select('#ads-form').dispatchEvent(new Event('submit', { cancelable: true }))
  await vi.waitFor(() => expect(select('#ads-profit-form').hidden).toBe(false))
  expect(select('#ads-profit-sku').value).toBe('101')
  expect(select('#ads-profit-basis').textContent).not.toContain('несколько строк')
})

it('показывает подсказки ДРР и расхода с клавиатуры и после касания', () => {
  const app = readFileSync('../desktop/frontend/app.js', 'utf8')
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const script = app.slice(app.indexOf('const tip = Object.assign'), app.indexOf('const reEsc ='))
  const init = new Function('document', 'esc', 'addEventListener', script + '\nreturn tip')
  const tip = init(doc, String, vi.fn())
  const target = doc.querySelector('#ads-target-drr')
  const spend = doc.querySelector('#ads-result th[data-tip]')
  for (const field of [target, spend]) {
    field.dispatchEvent(new FocusEvent('focusin', { bubbles: true }))
    expect(tip.hidden).toBe(false)
    expect(tip.textContent).toContain(field.dataset.tipB)
    expect(field.getAttribute('aria-describedby')).toBe('tip')
    field.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(tip.hidden).toBe(true)
    expect(field.hasAttribute('aria-describedby')).toBe(false)
    field.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    field.click()
    expect(tip.hidden).toBe(false)
    field.dispatchEvent(new FocusEvent('focusout', { bubbles: true }))
    expect(tip.hidden).toBe(true)
  }
})
