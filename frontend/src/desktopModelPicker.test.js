import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

const scope = 'opaque:01/ABC=='
const a = { id: 'one/nova', name: 'Nova', catalog: true, in: '10', out: '0', capabilities: { tools: true, reasoning: true } }
const b = { id: 'two/nova', name: 'Nova', catalog: true, in: '2', out: '11', capabilities: { tools: true, imageInput: true, structuredOutput: true } }
const c = { id: 'three/base', in: '0', out: '2', tiered: true, inRange: '0–5', outRange: '2–12' }
const d = { id: 'four/unknown', in: '', out: '' }

async function picker(view = {}, overrides = {}) {
  const api = {
    Ask: vi.fn(), Chats: async () => [], Portrait: async () => ({}),
    ChatComposer: async () => ({ text: 'Вопрос', attached: [{ ref: 'file:/test/a.txt', title: 'a.txt', via: 'с диска' }] }),
    ChatSettings: async () => ({ url: 'https://example.test/v1', model: 'initial' }),
    ChatModels: async () => ({
      gateway: true, current: 'initial', connection: 'Стенд <A>', scope,
      all: [a, b, c, d], recent: [b, b], favorites: [a.id], ...view,
    }),
    ChooseChatModel: vi.fn(async () => {}), SetChatModel: vi.fn(),
    SetChatFavorite: vi.fn(async () => {}), SetChatPhoneModel: vi.fn(async () => {}),
    SetChatSecondModel: vi.fn(async () => {}), ...overrides,
  }
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), api)
  const el = selector => win.document.querySelector(selector)
  const ids = () => [...win.document.querySelectorAll('#md-list [data-mdl]')].map(btn => btn.dataset.mdl)
  const filter = key => el(`[data-md-filter="${key}"]`).click()
  function change(selector, value, event) {
    el(selector).value = value
    el(selector).dispatchEvent(new win.Event(event, { bubbles: true }))
  }
  const search = value => change('#md-q', value, 'input')
  const sort = value => change('#md-sort', value, 'change')
  const key = key => el('#md-q').dispatchEvent(new win.KeyboardEvent('keydown', { key, bubbles: true }))
  await new Promise(resolve => win.setTimeout(resolve, 0))
  win.showModule('chat')
  await vi.waitFor(() => expect(el('#chat-attached').textContent).toContain('a.txt'))
  el('#chat-model-chip').click()
  await vi.waitFor(() => expect(el('#md-q')).toBeTruthy())
  return { win, api, el, ids, filter, search, sort, key }
}

it('группирует без дублей и сравнивает обе цены численно, неизвестные всегда в конце', async () => {
  const { el, ids, sort, search, filter } = await picker()
  expect(el('.md-connection').textContent).toContain('Стенд <A>')
  expect(ids()).toEqual([b.id, a.id, c.id, d.id])
  expect(el('[data-mdl="three/base"]').dataset.tipB).toContain('$0–5')
  expect(el('[data-mdl="three/base"]').dataset.tipB).toContain('$2–12')
  for (const [order, expected] of [
    ['in-asc', [c, b, a, d]], ['in-desc', [a, b, c, d]],
    ['out-asc', [a, c, b, d]], ['out-desc', [b, c, a, d]],
  ]) {
    sort(order)
    expect(ids()).toEqual(expected.map(m => m.id))
  }
  filter('tools')
  search('nov')
  expect(ids()).toEqual([b.id, a.id])
  filter('imageInput')
  filter('structuredOutput')
  expect(ids()).toEqual([b.id])
  filter('reasoning')
  expect(ids()).toEqual([])
  expect(el('#md-list').textContent).toContain('Нет подходящих')
  el('#md-reset').click()
  expect(el('#md-q').value).toBe('')
  expect(el('#md-sort').value).toBe('')
  expect(ids()).toEqual([b.id, a.id, c.id, d.id])
  filter('reasoning')
  expect(ids()).toEqual([a.id])
})

it('сохраняет неоднозначность после фильтра и передаёт scope только при явном выборе', async () => {
  const { api, el, key, filter, search, win } = await picker()
  search('Nova')
  filter('favorites')
  key('Enter')
  expect(el('[aria-selected="true"][data-mdl]')).toBeNull()
  expect(api.ChooseChatModel).not.toHaveBeenCalled()
  key('ArrowDown')
  key('Enter')
  await vi.waitFor(() => expect(api.ChooseChatModel).toHaveBeenCalledExactlyOnceWith(scope, a.id))
  expect(api.SetChatModel).not.toHaveBeenCalled()
  expect(el('#chat-q').value).toBe('Вопрос')
  expect(el('#chat-attached').textContent).toContain('a.txt')
  el('#chat-model-chip').click()
  await vi.waitFor(() => expect(el('#md-q')).toBeTruthy())
  search('private/demo')
  filter('tools')
  key('Enter')
  expect(api.ChooseChatModel).toHaveBeenCalledTimes(1)
  key('Escape')
  expect(el('#chat-mdl-pop').hidden).toBe(true)
  expect(win.document.activeElement).toBe(el('#chat-q'))
})

it('копирует точный ID и снимает недоступное избранное без назначения модели', async () => {
  const id = 'old/<gone>"'
  const { api, el, filter, key, search, win } = await picker({ favorites: [id], all: [{ id, unavailable: true }], recent: [] })
  const ClipboardSetText = vi.fn(async () => true)
  win.runtime = { ClipboardSetText }
  filter('favorites')
  expect(el('#md-list [data-mdl]')).toBeNull()
  expect(el('#md-list [data-mdl-phone], #md-list [data-mdl-second]')).toBeNull()
  key('ArrowUp')
  key('Enter')
  el('[data-mdl-copy] svg').dispatchEvent(new win.MouseEvent('click', { bubbles: true }))
  expect(ClipboardSetText).toHaveBeenCalledExactlyOnceWith(id)
  el('[data-mdl-favorite]').click()
  await vi.waitFor(() => expect(el('#md-list').textContent).toContain('пока пусто'))
  expect(api.SetChatFavorite).toHaveBeenCalledExactlyOnceWith(scope, id, false)
  el('#md-reset').click()
  search(id)
  key('Enter')
  expect(api.ChooseChatModel).not.toHaveBeenCalled()
  expect(api.SetChatPhoneModel).not.toHaveBeenCalled()
  expect(api.SetChatSecondModel).not.toHaveBeenCalled()
})

it('не подменяет исчезнувший короткий ID и позволяет отозвать старые разрешения', async () => {
  const id = 'nova'
  const { api, el, key, search } = await picker({
    favorites: [id], phone: [id], second: id, recent: [],
    all: [{ id, unavailable: true }, a],
  })
  expect(el('#md-saved [data-mdl-second]').dataset.mdlSecond).toBe(id)
  expect(el('#md-saved [data-mdl-phone]').dataset.mdlPhone).toBe(id)
  search(id)
  key('Enter')
  expect(api.ChooseChatModel).not.toHaveBeenCalled()
  key('ArrowDown')
  key('Enter')
  await vi.waitFor(() => expect(api.ChooseChatModel).toHaveBeenCalledExactlyOnceWith(scope, a.id))
})

it('отклонённый выбор не вызывает старый API, позднее сохранение не меняет другое меню', async () => {
  const save = Promise.withResolvers()
  const { win, api, el, key, search, filter, ids } = await picker({}, {
    SetChatFavorite: vi.fn(() => save.promise),
    ChooseChatModel: vi.fn(async () => { throw new Error('Подключение изменилось') }),
  })
  const star = el('[data-mdl-favorite="two/nova"]')
  star.click()
  star.click()
  expect(api.SetChatFavorite).toHaveBeenCalledExactlyOnceWith(scope, b.id, true)
  key('Escape')
  win.go.main.App.ChatModels = async () => ({ connection: 'Другой', scope: 'new', all: [b], recent: [], favorites: [] })
  el('#chat-model-chip').click()
  await vi.waitFor(() => expect(el('.md-connection')?.textContent).toContain('Другой'))
  save.resolve()
  await save.promise
  filter('favorites')
  expect(ids()).toEqual([])
  el('#md-reset').click()
  search('private/id')
  key('Enter')
  await vi.waitFor(() => expect(el('#chat-note').textContent).toContain('Подключение изменилось'))
  expect(api.ChooseChatModel).toHaveBeenCalledExactlyOnceWith('new', 'private/id')
  expect(api.SetChatModel).not.toHaveBeenCalled()
})

it('совмещает избранное с поиском и сохраняет фокус при временных действиях', async () => {
  const { win, api, el, filter, ids, search } = await picker()
  Object.defineProperty(win.navigator, 'clipboard', { value: { writeText: vi.fn(async () => {}) } })
  el('[data-mdl-copy="two/nova"]').click()
  expect(win.navigator.clipboard.writeText).toHaveBeenCalledExactlyOnceWith(b.id)
  const star = '[data-mdl-favorite="two/nova"]'
  el(star).focus()
  el(star).click()
  await vi.waitFor(() => expect(el(star).getAttribute('aria-pressed')).toBe('true'))
  expect(win.document.activeElement).toBe(el(star))
  filter('favorites')
  search('two/')
  expect(ids()).toEqual([b.id])
  el('[data-mdl-phone]').click()
  await vi.waitFor(() => expect(el('[data-mdl-phone]').getAttribute('aria-pressed')).toBe('true'))
  el('[data-mdl-second]').click()
  await vi.waitFor(() => expect(el('[data-mdl-second]').getAttribute('aria-pressed')).toBe('true'))
  expect(api.SetChatPhoneModel).toHaveBeenCalledExactlyOnceWith(b.id, true)
  expect(api.SetChatSecondModel).toHaveBeenCalledExactlyOnceWith(b.id)
  expect(api.ChooseChatModel).not.toHaveBeenCalled()
})

it('не подставляет ручной ID при скрытом точном совпадении и пропускает недоступные строки стрелками', async () => {
  const { api, ids, key, search, filter, el } = await picker({
    recent: [], all: [a, { id: 'old/model', unavailable: true }, b], favorites: ['old/model'],
  })
  search(a.id)
  filter('imageInput')
  expect(ids()).toEqual([])
  key('Enter')
  expect(api.ChooseChatModel).not.toHaveBeenCalled()
  el('#md-reset').click()
  key('ArrowUp')
  expect(el('.md-it[aria-selected="true"]').dataset.mdl).toBe(b.id)
  key('ArrowUp')
  expect(el('.md-it[aria-selected="true"]').dataset.mdl).toBe(a.id)
  key('ArrowDown')
  key('Enter')
  expect(api.ChooseChatModel).toHaveBeenCalledExactlyOnceWith(scope, b.id)
})

it('после ошибки записи оставляет звезду выключенной и разрешает повтор', async () => {
  const save = vi.fn().mockRejectedValueOnce(new Error('Нет подключения')).mockResolvedValueOnce(undefined)
  const { el, api } = await picker({}, { SetChatFavorite: save })
  const star = '[data-mdl-favorite="two/nova"]'
  el(star).click()
  await vi.waitFor(() => expect(el('#chat-note').textContent).toContain('Нет подключения'))
  expect(el(star).getAttribute('aria-pressed')).toBe('false')
  el(star).click()
  await vi.waitFor(() => expect(el(star).getAttribute('aria-pressed')).toBe('true'))
  expect(api.SetChatFavorite.mock.calls).toEqual([[scope, b.id, true], [scope, b.id, true]])
  expect(api.ChooseChatModel).not.toHaveBeenCalled()
})

it('различает ставки с точностью до пикодоллара и показывает диапазон в строке', async () => {
  const lower = { ...a, in: '999999999999.000001' }
  const upper = { ...b, in: '999999999999.000002' }
  const { el, ids, sort } = await picker({ all: [upper, lower, c, d], recent: [] })
  sort('in-asc')
  expect(ids()).toEqual([c.id, lower.id, upper.id, d.id])
  sort('in-desc')
  expect(ids()).toEqual([upper.id, lower.id, c.id, d.id])
  expect(el('[data-mdl="three/base"] .pr').textContent).toContain('$0–5 / $2–12')
})
