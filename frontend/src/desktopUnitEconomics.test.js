// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { describe, expect, it, vi } from 'vitest'

const app = readFileSync('../desktop/frontend/app.js', 'utf8')
const handoff = readFileSync('../desktop/frontend/ozon-analog-extension/handoff.js', 'utf8')
const calculator = app.slice(app.indexOf('const shUnitScenarios'), app.indexOf('const shCostSaves'))

function setup(calculate = vi.fn(async () => ({ profit: '600.00', margin: '60.00' })), adsReport = null, reserve = vi.fn(async value => ({
  '101,15': '50.58', '1 000,01 ₽': '500.01', '130': '65', '0': '0',
})[value] ?? ''), saveCost = vi.fn(async () => {})) {
  document.body.innerHTML = `<main id="mk-shop"><aside id="sh-card"></aside></main>
    <select id="ads-cab"><option value="ozads-test">Рекламный кабинет</option></select>
    <select id="ads-campaign"><option value="42">Тестовая кампания</option></select>`
  const select = (selector) => document.querySelector(selector)
  const escape = (value) => String(value).replaceAll('"', '&quot;')
  const shop = { v: { path: 'ozon:test', from: '2026-11-01', to: '2026-11-07' }, sel: 0 }
  const renderCalculator = new Function('$', 'esc', 'sh', 'native', 'errText', 'adsReport', 'adsReportRevision', 'shSaveCost', handoff + '\n' + calculator + '\nreturn shUnitEconomicsCard')
  const readSheet = vi.fn()
  const prices = vi.fn()
  const renderCard = renderCalculator(select, escape, shop, () => ({ MarketsOzonUnitPrices: prices, MarketsUnitSheet: readSheet, MarketsUnitEconomics: calculate, MarketsUnitReturnReserve: reserve }), String, adsReport, 1, saveCost)
  const product = { sku: '1', article: 'a', scheme: 'FBO', avgPrice: 1000, money: { hasCost: true, unitCost: 350 } }
  shop.v.products = [product]
  const render = () => {
    select('#sh-card').innerHTML = renderCard(product)
    return select('form')
  }
  const edit = (name, value) => {
    const input = select(`input[name="${name}"]`)
    input.value = value
    input.dispatchEvent(new Event('input', { bubbles: true }))
  }
  const submit = () => select('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  return { prices, readSheet, calculate, edit, product, render, saveCost, select, shop, submit }
}

describe('Юнит-экономика в карточке DVK', () => {
  it('сохраняет цену с витрины отдельно от расчётной цены, даже при повторном открытии', () => {
    localStorage.clear()
    const first = setup()
    first.shop.v.source = 'ozon'
    first.render()
    first.edit('price', '850')
    first.edit('sitePrice', '799,50')
    expect(first.select('[name="price"]').value).toBe('850')
    expect(first.select('[data-open-url]').dataset.openUrl).toBe('https://www.ozon.ru/product/1/')

    const reopened = setup()
    reopened.shop.v.source = 'ozon'
    reopened.render()
    expect(reopened.select('[name="sitePrice"]').value).toBe('799,50')
    expect(reopened.select('[name="price"]').value).toBe('')
    localStorage.clear()
  })

  it('подставляет начисления и сохраняет отдельно введенную последнюю милю', () => {
    const { edit, product, render } = setup()
    product.unitExpenses = { commission: 15.1, acquiring: 0, logistics: 140 }
    let form = render()
    expect(form.elements.commission.value).toBe('15,1')
    expect(form.elements.acquiring.value).toBe('0')
    expect(form.elements.logistics.value).toBe('140')
    expect(form.elements.storage.value).toBe('')
    expect(form.elements.storage.placeholder).toBe('—')
    expect(form.elements.lastMile.value).toBe('')
    edit('lastMile', '12,50')
    edit('commission', '14')
    product.unitExpenses = { commission: 16, logistics: 155 }
    form = render()
    expect(form.elements.commission.value).toBe('14')
    expect(form.elements.logistics.value).toBe('155')
    expect(form.elements.lastMile.value).toBe('12,50')
    expect(form.elements.acquiring.value).toBe('')
  })

  it('отличает начисления, ручные значения, подтвержденный ноль и пропуски', () => {
    const { edit, product, render, select } = setup()
    product.unitExpenses = { commission: 15.1, acquiring: 0, advertising: 4.25 }
    render()
    const source = (name) => select(`[data-sh-unit-source="${name}"]`).textContent
    expect(source('price')).toBe('Средняя цена заказов за период')
    expect(source('cost')).toBe('Локальная себестоимость DVK')
    expect(source('acquiring')).toBe('Начисления Ozon за период')
    expect(source('advertising')).toBe('Начисления Ozon за период')
    expect(source('storage')).toBe('Нет данных')
    edit('commission', '0')
    expect(source('commission')).toBe('Вручную')
    expect(render().elements.commission.value).toBe('0')
    expect(source('commission')).toBe('Вручную')
  })

  it('пустая правка не скрывает сохранённую себестоимость и сохраняет ручной ноль', () => {
    const { edit, product, render, select, shop } = setup()
    shop.v.source = 'ozon'
    render()
    edit('cost', '')
    const cost = select('[name="cost"]')
    expect(cost.value).toBe('')
    cost.dispatchEvent(new Event('change', { bubbles: true }))
    expect(cost.value).toBe('350')
    expect(select('[data-sh-unit-source="cost"]').textContent).toBe('Локальная себестоимость DVK')

    edit('cost', '0')
    product.money.unitCost = 400
    expect(render().elements.cost.value).toBe('0')
    expect(select('[data-sh-unit-source="cost"]').textContent).toBe('Вручную')

    edit('cost', ' ')
    product.money.unitCost = 450
    expect(render().elements.cost.value).toBe('450')
  })

  it('сохраняет вручную введённую себестоимость без повторной записи автоподстановки', async () => {
    const { edit, render, saveCost, select, shop } = setup()
    shop.v.source = 'ozon'
    render()
    edit('cost', '')
    select('[name="cost"]').dispatchEvent(new Event('change', { bubbles: true }))
    expect(select('[name="cost"]').value).toBe('350')
    expect(select('[data-sh-unit-save-cost]').disabled).toBe(true)
    select('[data-sh-unit-save-cost]').click()
    expect(saveCost).not.toHaveBeenCalled()

    edit('cost', '0')
    expect(select('[data-sh-unit-save-cost]').disabled).toBe(false)
    select('[data-sh-unit-save-cost]').click()
    expect(saveCost).toHaveBeenCalledWith('ozon:test', 'a', '0', expect.any(Function))
    await Promise.resolve()
  })

  it('не подставляет себестоимость в активное пустое поле после фонового ответа', async () => {
    let finish
    const reserve = vi.fn(() => new Promise(resolve => { finish = resolve }))
    const { edit, render, select } = setup(undefined, null, reserve)
    render()
    edit('logistics', '200')
    const cost = select('[name="cost"]')
    cost.focus()
    edit('cost', '')
    await vi.waitFor(() => expect(finish).toBeTypeOf('function'))
    finish('100')
    await vi.waitFor(() => expect(select('[name="returns"]').value).toBe('100'))
    expect(cost.value).toBe('')
    cost.dispatchEvent(new Event('change', { bubbles: true }))
    expect(cost.value).toBe('350')
  })

  it('считает резерв от текущей прямой логистики и оставляет факт возвратов справкой', async () => {
    const { calculate, edit, product, render, select, submit } = setup()
    product.unitExpenses = { logistics: 101.15, returns: 30 }
    render()
    await vi.waitFor(() => expect(select('[name=returns]').value).toBe('50,58'))
    expect(select('[data-sh-unit-source="returns"]').textContent).toBe('50% от логистики')
    expect(select('[data-sh-unit-returns-fact]').textContent).toContain('30 ₽')
    edit('logistics', '1 000,01 ₽')
    await vi.waitFor(() => expect(select('[name="returns"]').value).toBe('500,01'))
    submit()
    await Promise.resolve()
    expect(calculate).toHaveBeenCalledWith(expect.objectContaining({ logistics: '1 000,01 ₽', returns: '500,01' }))
    edit('returns', '75')
    edit('logistics', '200')
    product.unitExpenses = { logistics: 130, returns: 25 }
    expect(render().elements.logistics.value).toBe('200')
    expect(select('[name="returns"]').value).toBe('75')
    expect(select('[data-sh-unit-source="returns"]').textContent).toBe('Вручную')
    select('[data-sh-unit-reset]').click()
    expect(select('[name="logistics"]').value).toBe('130')
    await vi.waitFor(() => expect(select('[name="returns"]').value).toBe('65'))
    expect(select('output').textContent).toBe('')
  })

  it('оставляет резерв пустым при неизвестной или неверной логистике и считает нулевую', async () => {
    const { edit, product, render, select } = setup()
    product.unitExpenses = { returns: 5 }
    expect(render().elements.returns.value).toBe('')
    expect(select('[data-sh-unit-source="returns"]').textContent).toBe('Укажите логистику')
    edit('logistics', '0')
    await vi.waitFor(() => expect(select('[name="returns"]').value).toBe('0'))
    edit('logistics', '1,005')
    expect(select('[name="returns"]').value).toBe('')
    edit('logistics', '1e2')
    expect(select('[name="returns"]').value).toBe('')
  })

  it('ждёт резерв для текущей логистики и игнорирует устаревший ответ', async () => {
    const replies = new Map()
    const reserve = vi.fn(value => new Promise(resolve => replies.set(value, resolve)))
    const { calculate, edit, render, select, submit } = setup(undefined, null, reserve)
    render()
    edit('logistics', '101')
    edit('logistics', '200')
    submit()
    expect(calculate).not.toHaveBeenCalled()
    await vi.waitFor(() => expect(replies.has('200')).toBe(true))
    replies.get('200')('100')
    await vi.waitFor(() => expect(select('[name=returns]').value).toBe('100'))
    replies.get('101')('50.5')
    await Promise.resolve()
    expect(select('[name=returns]').value).toBe('100')
    submit()
    expect(calculate).toHaveBeenCalledWith(expect.objectContaining({ logistics: '200', returns: '100' }))
  })

  it('берёт расходы только из явно выбранной кампании за совпадающий период', () => {
    const report = { campaign: '42', model: 'CPC', from: '2026-11-01', to: '2026-11-07', rows: [{ sku: '1', spend: '75.00', sales: '100.00' }] }
    const { product, render, select } = setup(undefined, report)
    product.money.sales = 1000
    expect(render().elements.advertising.value).toBe('')
    select('[data-sh-unit-ads]').click()
    expect(select('[name="advertising"]').value).toBe('7,5')
    expect(select('[data-sh-unit-source="advertising"]').textContent)
      .toBe('Кабинет «Рекламный кабинет» (ozads-test) · Кампания «Тестовая кампания» (#42)')
    report.to = '2026-11-08'
    render()
    expect(select('[data-sh-unit-ads]')).toBeNull()
    expect(select('[name="advertising"]').value).toBe('')
  })

  it('сохраняет ручной сценарий, когда в новом периоде у товара нет схемы доставки', () => {
    const { edit, product, render, select } = setup()
    render()
    select('details').open = true
    edit('commission', '5')
    product.scheme = ''
    expect(render().elements.commission.value).toBe('5')
    expect(select('details').open).toBe(true)
  })

  it('поясняет, что автоподстановка учитывает и отменённые заказы', () => {
    const { render, select } = setup()
    render()
    expect(select('form .note').textContent).toContain('по заказам за период, включая отмененные')
  })

  it('обновляет автоподстановки и сохраняет только изменённые вручную поля', async () => {
    const { edit, product, render, select, submit } = setup()
    render()
    edit('commission', '5')
    submit()
    await Promise.resolve()
    expect(select('output').textContent).toContain('600,00')
    product.avgPrice = 1200
    product.money.unitCost = 400
    const form = render()
    expect(form.elements.price.value).toBe('1200')
    expect(form.elements.cost.value).toBe('400')
    expect(form.elements.commission.value).toBe('5')
    expect(select('output').textContent).toBe('')
    edit('price', '1300')
    product.avgPrice = 1350
    expect(render().elements.price.value).toBe('1300')
  })

  it('сохраняет раскрытие и блокирует повторную отправку после перерисовки', async () => {
    let finish
    const calculate = vi.fn(() => new Promise(resolve => { finish = resolve }))
    const { edit, render, select, submit } = setup(calculate)
    render()
    select('details').open = true
    render()
    expect(select('details').open).toBe(true)
    submit()
    render()
    expect(select('button[type=submit]').disabled).toBe(true)
    submit()
    expect(calculate).toHaveBeenCalledTimes(1)
    edit('commission', '5')
    finish({ profit: '650.00', margin: '65.00' })
    await Promise.resolve()
    expect(select('button[type=submit]').disabled).toBe(false)
    expect(select('output').textContent).toBe('')
    select('details').open = false
    render()
    expect(select('details').open).toBe(false)
  })
})


it('берёт данные из выгрузки только для пустых полей, сохраняя цену продавца', async () => {
  localStorage.clear()
  const {shop,product,readSheet,render,edit,select}=setup()
  shop.v.source='ozon'
  product.money=null
  readSheet.mockResolvedValue({cost:'225.04',sitePrice:'899.10'})
  const form=render()
  edit('price','990')
  select('[data-sh-unit-file]').click()
  await vi.waitFor(()=>expect(form.elements.cost.value).toBe('225,04'))
  expect(readSheet).toHaveBeenCalledWith('a','1')
  expect(form.elements.sitePrice.value).toBe('899,10')
  expect(form.elements.price.value).toBe('990')
  expect(select('[data-sh-unit-source="cost"]').textContent).toContain('Выгрузка')
  edit('cost','270')
  edit('sitePrice','900')
  select('[data-sh-unit-file]').click()
  await vi.waitFor(()=>expect(select('[data-sh-sheet-status]').textContent).toContain('без изменений'))
  expect(form.elements.cost.value).toBe('270')
  expect(form.elements.sitePrice.value).toBe('900')
  localStorage.clear()
})

it('не применяет ответ файла после смены периода в открытой форме', async () => {
  const { shop, product, readSheet, render, select } = setup()
  shop.v.source = 'ozon'
  product.money = null
  const form = render()
  readSheet.mockResolvedValue({ cost: '10.50', sitePrice: '70.00' })
  select('[data-sh-unit-file]').click()
  shop.v.to = '2026-11-08'
  await Promise.resolve()
  expect(readSheet).toHaveBeenCalledOnce()
  expect(form.elements.cost.value).toBe('')
  expect(form.elements.sitePrice.value).toBe('')
  expect(select('[data-sh-unit-file]').disabled).toBe(false)
})

it('различает время импорта и дату цены, убирает пометку файла после ручной правки', async () => {
  const { shop, readSheet, edit, render, select } = setup()
  shop.v.source = 'ozon'
  render()
  readSheet.mockResolvedValue({ sitePrice: '70.00' })
  select('[data-sh-unit-file]').click()
  await Promise.resolve()
  const note = () => select('#sh-unit-site-price-note').textContent
  expect(note()).toMatch(/Импорт.*\d\d:\d\d/)
  expect(note()).toContain('Дата цены и скидка по карте неизвестны')
  render()
  expect(note()).toContain('Импорт')
  edit('sitePrice', '80')
  expect(note()).toContain('Введено вручную')
  expect(note()).not.toContain('Импорт')
  localStorage.clear()
})

it.each(['cost', 'sitePrice'])('уважает ручную очистку %s во время импорта и заполняет соседнее поле', async name => {
  const { shop, product, readSheet, edit, render, select } = setup()
  shop.v.source = 'ozon'
  product.money = null
  const form = render()
  edit(name, '900')
  readSheet.mockResolvedValue({ cost: '10.50', sitePrice: '70.00' })
  select('[data-sh-unit-file]').click()
  edit(name, '')
  await Promise.resolve()
  expect(form.elements.cost.value).toBe(name === 'cost' ? '' : '10,50')
  expect(form.elements.sitePrice.value).toBe(name === 'sitePrice' ? '' : '70,00')
  localStorage.clear()
})

it('поясняет цену реализации Ozon и сохраняет цену продавца', async () => {
  const { shop, readSheet, edit, render, select } = setup()
  shop.v.source = 'ozon'
  const form = render()
  edit('price', '800')
  readSheet.mockResolvedValue({ sitePrice: '752.35', realizationPrice: true })
  select('[data-sh-unit-file]').click()
  await vi.waitFor(() => expect(form.elements.sitePrice.value).toBe('752,35'))
  expect(form.elements.price.value).toBe('800')
  const note = () => select('#sh-unit-site-price-note').textContent
  expect(note()).toContain('Цена реализации')
  expect(note()).toContain('без обработки заказа в ПВЗ')
  render()
  expect(note()).toContain('Цена реализации')
  edit('sitePrice', '700')
  expect(note()).not.toContain('Цена реализации')
  localStorage.clear()
})

describe('Себестоимость из Ozon Seller', () => {
  function fixture() {
    const f = setup()
    f.shop.v.source = 'ozon'
    f.product.money = null
    f.prices.mockResolvedValue({ price: '900.00', cost: '211.57' })
    const refresh = async () => {
      f.select('[data-sh-unit-seller-price]').click()
      await vi.waitFor(() => expect(f.select('[data-sh-unit-seller-price]').disabled).toBe(false))
    }
    return { ...f, refresh }
  }

  it('использует себестоимость за штуку в расчёте, без автосохранения и подмены витрины', async () => {
    localStorage.clear()
    const { render, prices, refresh, select, calculate, submit, saveCost } = fixture()
    const form = render()
    await refresh()
    expect(prices).toHaveBeenCalledExactlyOnceWith('ozon:test', 'a')
    expect(form.elements.price.value).toBe('900,00')
    expect(form.elements.cost.value).toBe('211,57')
    expect(form.elements.sitePrice.value).toBe('')
    expect(select('[data-sh-unit-source="cost"]').textContent).toContain('Ozon Seller')
    expect(select('[data-sh-unit-price-status]').textContent).toMatch(/\d\d:\d\d/)
    submit()
    await Promise.resolve()
    expect(calculate).toHaveBeenCalledWith(expect.objectContaining({ cost: '211,57' }))
    expect(saveCost).not.toHaveBeenCalled()
    select('[data-sh-unit-save-cost]').click()
    expect(saveCost).toHaveBeenCalledWith('ozon:test', 'a', '211,57', expect.any(Function))
  })

  it('сохраняет локальный ноль, ручной ввод и цену продавца при обновлении', async () => {
    const { product, render, refresh, edit, select } = fixture()
    product.money = { hasCost: true, unitCost: 0 }
    const form = render()
    await refresh()
    expect(form.elements.cost.value).toBe('0')
    expect(select('[data-sh-unit-price-status]').textContent).toContain('211,57')
    expect(select('[data-sh-unit-save-cost]').disabled).toBe(true)
    edit('cost', '270')
    edit('price', '930')
    await refresh()
    expect(form.elements.cost.value).toBe('270')
    expect(form.elements.price.value).toBe('930')
    expect(select('[data-sh-unit-source="cost"]').textContent).toBe('Вручную')
  })

  it('не переносит цену и себестоимость между кабинетами и вариантами', async () => {
    const { render, shop, product, refresh } = fixture()
    render()
    await refresh()
    expect(render().elements.cost.value).toBe('211,57')
    product.sku = '2'
    expect(render().elements.cost.value).toBe('')
    product.sku = '1'
    shop.v.path = 'ozon:other'
    expect(render().elements.cost.value).toBe('')
  })

  it('не восстанавливает очищенную себестоимость по запоздалому ответу', async () => {
    const { render, refresh, edit } = fixture()
    const form = render()
    const done = refresh()
    edit('cost', '123')
    edit('cost', '')
    await done
    expect(form.elements.cost.value).toBe('')
    expect(form.elements.price.value).toBe('900,00')
  })

  it('объясняет отсутствие себестоимости без подстановки цены продажи', async () => {
    const { render, refresh, select, prices } = fixture()
    prices.mockResolvedValue({ price: '900.00', cost: '' })
    const form = render()
    await refresh()
    expect(form.elements.price.value).toBe('900,00')
    expect(form.elements.cost.value).toBe('')
    expect(select('[data-sh-unit-price-status]').textContent).toContain('вручную')
  })
})

it('не возвращает старое значение Ozon после удаления локальной себестоимости', async () => {
  const { product, prices, shop, render, select } = setup()
  shop.v.source = 'ozon'
  product.money = null
  prices.mockResolvedValueOnce({ price: '900.00', cost: '211.57' }).mockResolvedValueOnce({ price: '900.00', cost: '' })
  render()
  select('[data-sh-unit-seller-price]').click()
  await vi.waitFor(() => expect(select('[name=cost]').value).toBe('211,57'))
  product.money = { hasCost: true, unitCost: 300 }
  render()
  select('[data-sh-unit-seller-price]').click()
  await vi.waitFor(() => expect(select('[data-sh-unit-seller-price]').disabled).toBe(false))
  product.money = null
  expect(render().elements.cost.value).toBe('')
  expect(select('[data-sh-unit-save-cost]').disabled).toBe(true)
})

it('не предлагает сохранить скрытую сумму при фокусе в пустом поле', async () => {
  const { product, prices, shop, render, select } = setup()
  shop.v.source = 'ozon'
  product.money = null
  prices.mockResolvedValue({ price: '900.00', cost: '211.57' })
  const form = render()
  select('[data-sh-unit-seller-price]').click()
  form.elements.cost.focus()
  await vi.waitFor(() => expect(select('[data-sh-unit-seller-price]').disabled).toBe(false))
  expect(form.elements.cost.value).toBe('211,57')
  expect(select('[data-sh-unit-save-cost]').disabled).toBe(false)
})

it('не применяет ответ Ozon при смене периода и позволяет обновить заново', async () => {
  const { product, prices, shop, render, select } = setup()
  shop.v.source = 'ozon'
  product.money = null
  prices.mockResolvedValue({ price: '900.00', cost: '211.57' })
  render()
  select('[data-sh-unit-seller-price]').click()
  shop.v.to = '2026-11-08'
  await vi.waitFor(() => expect(select('[data-sh-unit-seller-price]').disabled).toBe(false))
  const form = render()
  expect(form.elements.price.value).toBe('')
  expect(form.elements.cost.value).toBe('')
  select('[data-sh-unit-seller-price]').click()
  await vi.waitFor(() => expect(form.elements.cost.value).toBe('211,57'))
})

it('по сбросу возвращает последнюю сумму Ozon после ручной правки и обновления', async () => {
  const { product, prices, shop, render, select, edit } = setup()
  shop.v.source = 'ozon'
  product.money = null
  prices.mockResolvedValueOnce({ price: '900.00', cost: '211.57' }).mockResolvedValueOnce({ price: '900.00', cost: '212.01' })
  const form = render()
  select('[data-sh-unit-seller-price]').click()
  await vi.waitFor(() => expect(form.elements.cost.value).toBe('211,57'))
  edit('cost', '300')
  select('[data-sh-unit-seller-price]').click()
  await vi.waitFor(() => expect(select('[data-sh-unit-seller-price]').disabled).toBe(false))
  expect(form.elements.cost.value).toBe('300')
  select('[data-sh-unit-reset]').click()
  expect(form.elements.cost.value).toBe('212,01')
  expect(select('[data-sh-unit-source="cost"]').textContent).toContain('Ozon Seller')
})

it('не подставляет ДРР по первой строке повторяющегося SKU и сохраняет ручной ввод', () => {
  const report = { campaign: '42', model: 'CPC', from: '2026-11-01', to: '2026-11-07',
    rows: [{ sku: '1', spend: '50.00' }, { sku: '1', spend: '450.00', inCampaign: false }, { sku: '2', spend: '0.00' }] }
  const { product, render, select, edit } = setup(undefined, report)
  product.money.sales = 1000
  render()
  edit('advertising', '8')
  expect(select('[data-sh-unit-ads]')).toBeNull()
  expect(select('form').textContent).toContain('несколько строк')
  expect(render().elements.advertising.value).toBe('8')
  product.sku = '2'
  render()
  select('[data-sh-unit-ads]').click()
  expect(select('[name="advertising"]').value).toBe('0')
  expect(select('form').textContent).not.toContain('несколько строк')
})

describe('Сверка цен покупателя Ozon', () => {
  const prepare = () => {
    const ctx = setup()
    ctx.shop.v.source = 'ozon'
    ctx.render()
    return ctx
  }
  it('отделяет цены по карте от расчета и восстанавливает сверку только для своего товара', async () => {
    localStorage.clear()
    const { edit, select, submit, calculate } = prepare()
    edit('price','1400')
    edit('sitePrice','1350')
    const form = select('[data-sh-check]')
    expect(form).not.toBeNull()
    expect(form.querySelector('[data-open-url]').dataset.openUrl).toBe('https://www.ozon.ru/product/1/')
    edit('region','Екатеринбург')
    edit('withCard','1 090,25 ₽')
    edit('withoutCard','1200.50')
    form.requestSubmit()
    expect(form.textContent).toContain('110,25')
    expect(form.textContent).toContain('Екатеринбург')
    expect(calculate).not.toHaveBeenCalled()
    submit()
    await vi.waitFor(()=>expect(calculate).toHaveBeenCalledOnce())
    const sent = calculate.mock.calls[0][0]
    expect(sent.price).toBe('1400')
    expect(sent).not.toHaveProperty('withCard')
    expect(sent).not.toHaveProperty('withoutCard')
    expect(sent).not.toHaveProperty('region')
    const again = prepare()
    expect(again.select('[data-sh-check]').textContent).toContain('110,25')
    expect(again.select('[name=sitePrice]').value).toBe('1350')
    again.product.sku='2'
    again.render()
    expect(again.select('[data-sh-check]').textContent).not.toContain('Екатеринбург')
    again.product.sku='1'
    again.shop.v.path='ozon:other'
    again.render()
    expect(again.select('[data-sh-check]').textContent).not.toContain('110,25')
    localStorage.clear()
  })
  it('не перезаписывает прежнюю сверку при ошибке или отсутствии второй цены', () => {
    localStorage.clear()
    const { edit, select } = prepare()
    const form = select('[data-sh-check]')
    expect(form).not.toBeNull()
    edit('region','Омск')
    edit('withCard','50')
    edit('withoutCard','60')
    form.requestSubmit()
    const saved = select('[data-sh-snapshot]').textContent
    expect(saved).toContain('Омск')
    for(const bad of ['', '0', '10,007', '1e6','-8','1 2 3']) {
      edit('region','Тула')
      edit('withCard','40')
      edit('withoutCard',bad)
      form.requestSubmit()
      expect(select('[data-sh-snapshot]').textContent).toBe(saved)
      expect(select('[data-sh-check-status]').textContent).toContain('без карты')
    }
    localStorage.clear()
  })
})

it('сохраняет незавершенную сверку только у выбранного товара при перерисовке', () => {
  localStorage.clear()
  const { shop, render, product, edit, select } = setup()
  shop.v.source = 'ozon'
  render()
  select('.sh-price-check').open = true
  edit('region','Казань')
  edit('withCard','270')
  render()
  expect(select('[name=region]').value).toBe('Казань')
  expect(select('[name=withCard]').value).toBe('270')
  expect(select('.sh-price-check').open).toBe(true)
  product.sku = '2'
  render()
  expect(select('[name=region]').value).toBe('')
  product.sku = '1'
  render()
  expect(select('[name=withCard]').value).toBe('270')
  edit('withoutCard','300')
  select('[data-sh-check]').requestSubmit()
  render()
  expect(select('[name=withCard]').value).toBe('')
  expect(select('[data-sh-snapshot]').textContent).toContain('Казань')
  localStorage.clear()
})
