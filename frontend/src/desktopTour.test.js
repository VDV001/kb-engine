import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

async function profile(first = true, saved = null) {
  const app = { FirstLaunch: vi.fn(async () => first), PickFolder: vi.fn(), SetSources: vi.fn(), Open: vi.fn() }
  const w = openDesktopPage(async () => Response.json({ indexed: 0, hits: [] }), app)
  const get = id => w.document.getElementById(id)
  const click = id => get(id).click()
  const tour = get('tour')
  expect(tour).toBeTruthy()
  for (const dialog of [tour, get('task-guide')]) {
    dialog.showModal = () => { dialog.open = true }
    dialog.close = () => { dialog.open = false; dialog.dispatchEvent(new w.Event('close')) }
  }
  if (saved) w.localStorage.setItem('dvk.tour', saved)
  get('q').focus()
  await new Promise(resolve => setTimeout(resolve, 0))
  return { w, get, click, app, tour }
}

it('предлагает урок только новому профилю и помнит пропуск', async () => {
  const fresh = await profile()
  expect(fresh.tour.open).toBe(true)
  fresh.click('tour-skip')
  expect(fresh.tour.open).toBe(false)
  expect(fresh.w.localStorage.getItem('dvk.tour')).toBe('skipped')
  expect(fresh.w.document.activeElement).toBe(fresh.get('q'))
  expect((await profile(false)).tour.open).toBe(false)
  expect((await profile(true, 'skipped')).tour.open).toBe(false)
})

it('даёт пройти маршрут с клавиатуры без изменений источников и повторить его из настроек', async () => {
  const { app, tour, click, get, w } = await profile(false)
  get('open-prefs').click()
  w.document.querySelector('[data-go="prefs"]').click()
  expect(get('tour-repeat').textContent).toBe('Пройти первый урок')
  get('tour-repeat').focus()
  click('tour-repeat')
  expect(tour.open).toBe(true)
  click('tour-source')
  const input = get('tour-query')
  expect(w.document.activeElement).toBe(input)
  input.value = 'другой запрос'
  input.dispatchEvent(new w.Event('input'))
  expect(get('tour-result').hidden).toBe(true)
  input.value = 'АТЛАС'
  input.dispatchEvent(new w.Event('input'))
  input.dispatchEvent(new w.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
  expect(get('tour-open').closest('[hidden]')).toBeNull()
  click('tour-back')
  expect(input.value).toBe('АТЛАС')
  click('tour-result')
  click('tour-open')
  click('tour-help')
  expect(get('task-guide').open).toBe(true)
  expect(get('task-guide-title').textContent).toBe('Первый документ')
  get('task-guide').close()
  click('tour-example')
  get('tour-matches').querySelector('button').click()
  click('tour-correct')
  expect(get('tour-finish').closest('[hidden]')).toBeNull()
  click('tour-finish')
  expect(w.localStorage.getItem('dvk.tour')).toBe('completed')
  expect(w.document.activeElement).toBe(get('tour-repeat'))
  expect(get('tour-repeat').textContent).toBe('Повторить первый урок')
  expect(get('q').value).toBe('')
  for (const method of [app.PickFolder, app.SetSources, app.Open]) expect(method).not.toHaveBeenCalled()
  click('tour-repeat')
  expect(tour.open).toBe(true)
  expect(input.value).toBe('')
  tour.dispatchEvent(new w.Event('cancel', { cancelable: true }))
  expect(tour.open).toBe(false)
  expect(w.localStorage.getItem('dvk.tour')).toBe('completed')
  expect((await profile(true, 'completed')).tour.open).toBe(false)
})

it('открывает уроки из настроек и связывает каждый с подробной справкой', async () => {
  const { get, click, w, app } = await profile(false)
  click('open-prefs')
  click('tour-library')
  const ids = [...get('tour-list').querySelectorAll('[data-topic]')].map(b => b.dataset.topic)
  expect(new Set(ids).size).toBe(29)
  for (const id of ids.filter(id => id !== 'first-document')) {
    get('tour-list').querySelector('[data-topic="' + id + '"]').click()
    expect(get('tour-details').querySelectorAll('li').length).toBeGreaterThan(0)
    expect(get('tour-question').textContent).not.toBe('')
    click('tour-catalog')
  }
  click('tour-size')
  expect(get('tour').dataset.large).toBe('true')
  get('tour-list').querySelector('[data-topic="chat-stats"]').click()
  const answers = [...get('tour-answers').querySelectorAll('button')]
  answers.find(b => b.textContent === 'Верить на слово').click()
  expect(get('tour-next').hidden).toBe(true)
  expect(get('tour-reply').textContent).toContain('ошибиться')
  answers.find(b => b.textContent === 'Открыть источник').click()
  expect(get('tour-next').hidden).toBe(false)
  click('tour-catalog')
  expect(get('tour-list').querySelector('[data-topic="chat-stats"]').textContent).toContain('Пройдено')
  expect(app.SetSources).not.toHaveBeenCalled()
  expect(w.localStorage.getItem('dvk.tour.done')).toContain('chat-stats')
})

it('проверяет самостоятельный поиск и не засчитывает неверный ответ', async () => {
  const { get, click, w } = await profile()
  click('tour-start')
  click('tour-source')
  click('tour-fill')
  click('tour-result')
  click('tour-open')
  click('tour-help')
  get('task-guide').close()
  expect(get('tour-finish').closest('[hidden]')).toBeTruthy()
  const field = get('tour-practice')
  field.value = 'плавание'
  field.dispatchEvent(new w.Event('input'))
  get('tour-matches').querySelector('button').click()
  click('tour-wrong')
  expect(get('tour-finish').closest('[hidden]')).toBeTruthy()
  click('tour-correct')
  click('tour-finish')
  expect(w.localStorage.getItem('dvk.tour.done')).toContain('first-document')
})

it('не открывает настоящие настройки под уроком и ищет по полному тексту', async () => {
  const { w, get, click } = await profile()
  click('tour-start')
  click('tour-source')
  const field = get('tour-query')
  field.dispatchEvent(new w.KeyboardEvent('keydown', { key: ',', metaKey: true, bubbles: true }))
  expect.soft(get('settings').classList.contains('open')).toBe(false)
  for (const term of ['10:00', 'маршрута']) {
    field.value = term
    field.dispatchEvent(new w.Event('input'))
    expect.soft(get('tour-result').hidden).toBe(false)
  }
})

it('объединяет действия и ищет урок во всех разделах, сохраняя выбранную тему', async () => {
  const { get, click, w } = await profile(false)
  click('open-prefs')
  click('tour-library')
  expect(get('tour-library').parentElement).toBe(get('tour-repeat').parentElement)
  const groups = get('tour-sections').querySelectorAll('button')
  const visible = () => [...get('tour-list').querySelectorAll('[data-topic]')].filter(row => !row.hidden)
  expect(groups.length).toBe(6)
  expect(visible()).toHaveLength(5)
  groups[1].click()
  expect(visible().some(row => row.dataset.topic === 'chat-stats')).toBe(true)
  const field = get('tour-filter')
  function search(value) {
    field.value = value
    field.dispatchEvent(new w.Event('input'))
  }
  search('  ПЛАВАНИЕ-404  ')
  expect(get('tour-empty').hidden).toBe(false)
  search('ПЕРВЫЙ ПОИСК')
  expect(visible().map(row => row.dataset.topic)).toEqual(['first-document'])
  search('')
  expect(groups[1].getAttribute('aria-current')).toBe('true')
  visible()[0].click()
  click('tour-catalog')
  expect(get('tour-section').value).toBe('Документы и ответы')
})
