// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { beforeEach, expect, it, vi } from 'vitest'

const app = readFileSync('../desktop/frontend/app.js', 'utf8')
const html = readFileSync('../desktop/frontend/index.html', 'utf8')
const tooltipMarkup = app.slice(app.indexOf('const mkTip = '), app.indexOf('\nconst tip = Object.assign'))
const niche = app.slice(app.indexOf('const mk = { tb:'), app.indexOf('// --- Маркеты → Прогноз'))
const navigation = app.slice(app.indexOf('$("#markets-view").addEventListener("click", (e) => {\n  const page'), app.indexOf('// «Маркеты → Реклама»'))
const $ = selector => document.querySelector(selector)
const tick = () => new Promise(resolve => setTimeout(resolve, 0))
const fields = [{ id: 'revenue', label: 'Выручка' }, { id: 'price', label: 'Цена' }]
function table(path, picks = []) {
  const columns = ['X', 'Y'].map((header, index) => ({ header, index, field: picks.find(p => p.index === index)?.field }))
  const niches = ['Зонты', 'Сумки'].map((name, i) => ({
    name, months: [], markets: [], score: { missing: ['growth'], parts: [] },
    values: Object.fromEntries(columns.filter(c => c.field).map(c => [c.field, [890, 35][c.index] + i])),
  }))
  return { path, file: path, columns, fields, niches, headerRow: 1, problems: [] }
}
function setup() {
  document.body.innerHTML = '<main id="markets-view"><button data-mk-tab="niche" aria-selected="true"></button>' +
    html.slice(html.indexOf('<div class="mk-lead" data-mk-pane="niche">'), html.indexOf('<section class="mk-shop ym-view"')) + '</main>'
  const files = [], remote = [], seasons = []
  const defer = queue => (path, picks) => {
    const request = Promise.withResolvers()
    queue.push({ ...request, path, picks, finish: () => request.resolve(table(path, Array.isArray(picks) ? picks : [])) })
    return request.promise
  }
  const api = {
    MarketsPickFile: vi.fn(async () => 'B.csv'), MarketsRead: defer(files),
    MarketsNichesMPStats: defer(remote), MarketsNichesMPStatsSeason: defer(seasons),
    MarketsMPStatsCategories: async () => [],
  }
  const toast = vi.fn()
  const mount = new Function('$', 'native', 'fmt', 'esc', 'plural', 'isoDay', 'errText', 'toast', 'hideTip', 'srcTag', 'focusSoon',
    [tooltipMarkup, niche, navigation, 'return {mk, mkRead, mkReadMPS, mkLoad, openMarkets}'].join('\n'))
  const view = mount($, () => api, String, String, () => 'ниши', d => d.toISOString().slice(0, 10), String, toast, vi.fn(), vi.fn(), vi.fn())
  return { ...view, api, files, remote, seasons, toast }
}
function change(index, field) {
  const select = $('#mk-c' + index)
  select.value = field
  select.dispatchEvent(new Event('change', { bubbles: true }))
}
async function opened() {
  const v = setup()
  const first = v.mkRead('A.csv', [])
  v.files[0].finish()
  await first
  return v
}
beforeEach(() => localStorage.clear())

it.each(['forward', 'reverse', 'reject'])('сохраняет оба назначения, порядок %s', async order => {
  const v = await opened()
  change(0, 'revenue')
  change(1, 'price')
  const [, a, b] = v.files
  if (order === 'forward') { a.finish(); await tick(); expect(v.mkLoad().picks).toEqual([]) }
  b.finish()
  await tick()
  if (order === 'reverse') a.finish()
  if (order === 'reject') a.reject(new Error('старый отказ'))
  await tick()
  expect(v.mk.tb.niches[0].values).toEqual({ revenue: 890, price: 35 })
  expect($('#mk-err').hidden).toBe(true)
  expect($('#mk-card').textContent).toContain('890')
  const next = setup()
  const opening = next.openMarkets()
  expect(next.files[0].picks).toEqual([{ index: 0, field: 'revenue' }, { index: 1, field: 'price' }])
  next.files[0].finish()
  await opening
  expect($('#mk-c1').value).toBe('price')
})
it('снятие выбора переживает ошибку и повтор последнего чтения', async () => {
  const v = await opened()
  change(0, 'revenue')
  change(0, 'price')
  change(0, '')
  v.files[3].reject(new Error('нет доступа'))
  await tick()
  expect($('#mk-file-error').textContent).toContain('нет доступа')
  expect(v.mkLoad().picks).toEqual([])
  expect($('#mk-file-error').hidden).toBe(false)
  $('#mk-retry').click()
  v.files[4].finish()
  await tick()
  v.files[2].finish()
  v.files[1].finish()
  await tick()
  expect(v.mkLoad().picks).toEqual([{ index: 0, field: '' }])
  expect($('#mk-c0').value).toBe('')
})
it.each(['B.csv', 'mpstats:A'])('не возвращает старый файл после перехода на %s', async path => {
  const v = await opened()
  change(0, 'price')
  if (path === 'B.csv') {
    $('#mk-open').click()
    await tick()
    v.files[2].finish()
  } else {
    v.mkReadMPS('A')
    v.remote[0].resolve(table(path))
  }
  await tick()
  v.files[1].finish()
  await tick()
  expect(v.mkLoad().path).toBe(path)
  expect(v.mk.tb.path).toBe(path)
})
it.each(['success', 'error', 'season'])('открытие файла отменяет индикаторы MPStats и игнорирует %s', async result => {
  const v = setup()
  v.mkReadMPS('A', null, null, 30, true)
  expect($('#mk-body').classList.contains('busy')).toBe(true)
  if (result === 'season') {
    v.remote[0].resolve(table('mpstats:A'))
    await tick()
    expect(v.mk.seasonBusy).toBe(true)
  }
  $('#mk-open').click()
  await tick()
  v.files[0].finish()
  await tick()
  expect($('#mk-body').classList.contains('busy')).toBe(false)
  expect(v.mk.seasonBusy).toBeFalsy()
  $('[data-mk-n="1"]').click()
  if (result === 'season') v.seasons[0].reject(new Error('сезон'))
  else if (result === 'error') v.remote[0].reject(new Error('отказ'))
  else v.remote[0].resolve(table('mpstats:A'))
  await tick()
  expect(v.mk.tb.path).toBe('B.csv')
  expect(v.mk.sel).toBe(1)
  expect(v.toast).not.toHaveBeenCalled()
  expect($('#mk-err').hidden).toBe(true)
  v.mkReadMPS('C')
  expect($('#mk-mps-go').disabled).toBe(true)
})
it('отмена диалога оставляет текущий запрос активным', async () => {
  const v = setup()
  v.api.MarketsPickFile.mockResolvedValue('')
  v.mkReadMPS('A', null, null, 30, true)
  $('#mk-open').click()
  await tick()
  expect(v.mk.busy).toBe('A')
  v.remote[0].resolve(table('mpstats:A'))
  await tick()
  expect(v.mk.tb.path).toBe('mpstats:A')
  expect(v.mk.busy).toBeFalsy()
})

it('показывает период загруженных данных до успеха следующего чтения', async () => {
  const v = setup()
  v.mkReadMPS('A', '2026-01-01', '2026-01-31')
  v.remote[0].resolve(table('mpstats:A'))
  await tick()
  v.mkReadMPS('A', '2026-02-01', '2026-02-28')
  expect($('#mk-file').textContent).toContain('01.01.2026')
  v.mkReadMPS('A', '2026-03-01', '2026-03-31')
  v.remote[1].resolve(table('mpstats:old'))
  await tick()
  expect($('#mk-mps-go').disabled).toBe(true)
  v.remote[2].reject(new Error('отказ'))
  await tick()
  expect($('#mk-mps-d1').value).toBe('2026-01-01')
  expect($('#mk-file').textContent).toContain('01.01.2026')
})
it('после ошибки справочника MPStats можно повторить открытие файла B', async () => {
  const v = await opened()
  $('#mk-open').click()
  await tick()
  v.files[1].reject(new Error('ошибка файла'))
  await tick()
  expect(v.mkLoad().path).toBe('A.csv')
  v.api.MarketsMPStatsCategories = async () => { throw new Error('ошибка справочника') }
  $('#mk-mps').click()
  await tick()
  expect($('#mk-file-error').hidden).toBe(false)
  $('#mk-retry').click()
  expect(v.files[2].path).toBe('B.csv')
  v.files[2].finish()
  await tick()
  expect(v.mkLoad().path).toBe('B.csv')
})
it('обновляет заголовок, карточку и сохранённый период вместе', async () => {
  const v = setup()
  v.mkReadMPS('A', '2026-01-01', '2026-01-31')
  v.remote[0].resolve(table('mpstats:A'))
  await tick()
  v.mkReadMPS('A', '2026-02-01', '2026-02-28')
  v.remote[1].resolve(table('mpstats:A', [{ index: 0, field: 'revenue' }]))
  await tick()
  expect($('#mk-file').textContent).toContain('01.02.2026')
  expect($('#mk-card').textContent).toContain('890')
  expect(v.mkLoad().mps.from).toBe('2026-02-01')
})
it('не восстанавливает временные строки всех категорий после отказа', async () => {
  const v = setup()
  v.api.MarketsMPStatsCategories = async () => ['Аксессуары/Зонты']
  v.mkReadMPS('A', '2026-01-01', '2026-01-31')
  v.remote[0].resolve(table('mpstats:A'))
  await tick()
  v.mkReadMPS('', '2026-02-01', '2026-02-28')
  await tick()
  expect($('#mk-file').textContent).toContain('цифры загружаются')
  v.mkReadMPS('B', '2026-03-01', '2026-03-31')
  v.remote[2].reject(new Error('отказ'))
  await tick()
  v.remote[1].resolve(table('mpstats:old'))
  await tick()
  expect(v.mk.tb.path).toBe('mpstats:A')
  expect($('#mk-file').textContent).toContain('01.01.2026')
  expect($('#mk-file').textContent).not.toContain('загружаются')
  expect(v.mkLoad().mps.path).toBe('A')
})

it('различает текущую категорию и переходы, сохраняет фокус при загрузке и откате', async () => {
  const v = setup()
  const calls = vi.spyOn(v.api, 'MarketsNichesMPStats')
  const current = () => $('#mk-mps-crumbs [aria-current="location"]')
  const initial = v.mkReadMPS('Одежда/Пижамы', '2026-02-01', '2026-02-28')
  v.remote[0].resolve(table('mpstats:Одежда/Пижамы'))
  await initial
  expect(current().textContent).toBe('Пижамы')
  expect(current().tagName).toBe('SPAN')
  expect([...document.querySelectorAll('#mk-mps-crumbs button')].map(button => button.dataset.mkCrumb)).toEqual(['', 'Одежда'])

  const parent = $('[data-mk-crumb="Одежда"]')
  expect(parent.dataset.tipB).toContain('за выбранный период')
  parent.focus()
  parent.click()
  expect(calls).toHaveBeenCalledTimes(2)
  expect(calls).toHaveBeenLastCalledWith('Одежда', '2026-02-01', '2026-02-28')
  expect(current().textContent).toBe('Одежда')
  expect(document.activeElement).toBe(current())
  expect($('#mk-mps-status').textContent).toContain('Загружаем данные')
  expect($('#mk-mps-crumbs').textContent).not.toContain('Загружаем')

  v.remote[1].reject(new Error('отказ'))
  await tick()
  expect(current().textContent).toBe('Пижамы')
  expect(document.activeElement).toBe(current())
  expect($('#mk-mps-status').textContent).toBe('')
})

it('показывает верхний уровень как текущий после перехода ко всем категориям', async () => {
  const v = setup()
  const calls = vi.spyOn(v.api, 'MarketsNichesMPStats')
  const initial = v.mkReadMPS('Одежда', '2026-02-01', '2026-02-28')
  v.remote[0].resolve(table('mpstats:Одежда'))
  await initial
  $('[data-mk-crumb=""]').click()
  await tick()
  expect(calls).toHaveBeenCalledTimes(2)
  expect(calls).toHaveBeenLastCalledWith('', '2026-02-01', '2026-02-28')
  const current = $('#mk-mps-crumbs [aria-current="location"]')
  expect(current.textContent).toBe('Все категории')
  expect($('#mk-mps-crumbs button')).toBeNull()
  v.remote[1].resolve(table('mpstats:'))
  await tick()
  expect($('#mk-mps-crumbs [aria-current="location"]')).toBe(current)
})

it.each(['inside', 'crumb', 'search'])('переход %s в незавершённом запросе использует показанный период', async kind => {
  const v = setup()
  v.api.MarketsMPStatsCategories = async () => ['Зонты/Складные']
  const calls = vi.spyOn(v.api, 'MarketsNichesMPStats')
  v.mkReadMPS('A', '2026-01-01', '2026-01-31')
  v.remote[0].resolve(table('mpstats:A'))
  await tick()
  v.mkReadMPS(kind === 'inside' ? '' : 'Зонты/Складные', '2026-02-01', '2026-02-28')
  await tick()
  if (kind === 'search') {
    $('#mk-q').value = 'Зонты'
    $('#mk-q').dispatchEvent(new Event('input', { bubbles: true }))
    $('[data-mk-path]').click()
  } else {
    $(kind === 'inside' ? '[data-mk-in]' : '[data-mk-crumb="Зонты"]').click()
  }
  expect(calls).toHaveBeenLastCalledWith(kind === 'search' ? 'Зонты/Складные' : 'Зонты', '2026-02-01', '2026-02-28')
  v.remote[2].resolve(table('mpstats:Зонты'))
  v.remote[1].resolve(table('mpstats:old'))
  await tick()
  expect(v.mkLoad().mps.from).toBe('2026-02-01')
  expect(v.mk.tb.path).toBe('mpstats:Зонты')
})
