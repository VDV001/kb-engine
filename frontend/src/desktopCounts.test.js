// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'

const src = readFileSync('../desktop/frontend/app.js', 'utf8')
function section(start, end) {
  return src.slice(src.indexOf(start), src.indexOf(end, src.indexOf(start)))
}
const counts = new Function('$', 'shOzon', [
  'const state = {}, sh = {v: {periodDays: 30}}, fitBar = () => {}',
  section('const fmt = (n)', '\n//'),
  section('function setIndexed(', '\n//'),
  section('const SH_ADV =', 'const SH_ADV_ICON'),
  section('function shTagWhy(', 'function shTagsCard('),
  'return { setIndexed, advice: SH_ADV, shTagWhy }',
].join('\n'))

it.each([
  [0, 'файлов', 'товаров', 'запросов'], [1, 'файл', 'товар', 'запрос'],
  [2, 'файла', 'товара', 'запроса'], [5, 'файлов', 'товаров', 'запросов'],
  [11, 'файлов', 'товаров', 'запросов'], [21, 'файл', 'товар', 'запрос'],
  [22, 'файла', 'товара', 'запроса'], [25, 'файлов', 'товаров', 'запросов'],
  [101, 'файл', 'товар', 'запрос'], [111, 'файлов', 'товаров', 'запросов'],
])('Счетчик файлов и рекомендации при количестве %i', (n, file, product, query) => {
  document.body.innerHTML = '<div><span id="indexed"></span></div><i id="settings-dot"></i><div id="chat-view" hidden></div>'
  for (const ozon of [true, false]) {
    const { setIndexed, advice, shTagWhy } = counts(s => document.querySelector(s), () => ozon)
    setIndexed(n, 0)
    expect(document.querySelector('.idx-n').textContent).toBe(n + ' ' + file)
    for (const render of Object.values(advice)) {
      expect(render({units: 30}, n)[0]).toContain(n + ' ' + product)
    }
    expect(advice.keep({}, n)[0].includes('отказов')).toBe(ozon)
    for (const why of ['ok', 'new']) {
      expect(shTagWhy({ demand: n, why })).toContain(n + ' ' + query + ' в месяц')
    }
  }
})
