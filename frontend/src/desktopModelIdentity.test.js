import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

it('поиск по названию отправляет ID, при коллизии требует явного выбора', async () => {
  const name = 'Muse Ember 1.1'
  const model = { id: 'meta/muse-ember-1.1', name, catalog: true, in: '0.07', out: '0.35' }
  const all = [model]
  const SetChatModel = vi.fn()
  let finishPhoneSave
  const SetChatPhoneModel = vi.fn(() => new Promise(resolve => { finishPhoneSave = resolve }))
  const SetChatSecondModel = vi.fn(async () => {})
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), {
    Ask: vi.fn(), Chats: async () => [], ChatDraft: async () => '', Portrait: async () => ({}),
    ChatSettings: async () => ({ url: 'https://text.test/v1', model: name }),
    ChatModels: async () => ({ gateway: true, current: name, recent: [model], all, phone: [name], second: name }),
    SetChatModel, SetChatPhoneModel, SetChatSecondModel,
  })
  await new Promise(resolve => win.setTimeout(resolve, 0))
  win.showModule('chat')
  const el = selector => win.document.querySelector(selector)
  await vi.waitFor(() => expect(el('#chat-model-chip').textContent).toBe(name))
  async function search(value) {
    el('#chat-model-chip').click()
    await vi.waitFor(() => expect(el('#md-q')).toBeTruthy())
    const input = el('#md-q')
    input.value = value
    input.dispatchEvent(new win.Event('input', { bubbles: true }))
    return () => input.dispatchEvent(new win.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
  }
  el('#chat-model-chip').click()
  const savedPhone = '#md-saved [data-mdl-phone="Muse Ember 1.1"]'
  const savedSecond = '#md-saved [data-mdl-second="Muse Ember 1.1"]'
  await vi.waitFor(() => expect(el(savedPhone)).toBeTruthy())
  expect(el(savedPhone).dataset.tipB).toContain('Основная модель чата всегда доступна с телефона')
  expect(el(savedSecond).textContent).toContain('Сбросить выбор второй модели')
  expect(el(savedSecond).dataset.tipB).toContain('для коротких и простых вопросов')
  for (const [selector, title] of [[savedPhone, 'Убрать доступ с телефона'], [savedSecond, 'Сбросить выбор второй модели']]) {
    el(selector).dispatchEvent(new win.MouseEvent('mouseover', { bubbles: true }))
    await vi.waitFor(() => {
      expect(el('#tip').hidden).toBe(false)
      expect(el('#tip .tip-t').textContent).toBe(title)
      expect(el(selector).getAttribute('aria-describedby')).toBe('tip')
    })
  }
  el(savedPhone).focus()
  await vi.waitFor(() => expect(el('#tip .tip-t').textContent).toBe('Убрать доступ с телефона'))
  el(savedPhone + ' span').click()
  await vi.waitFor(() => expect(SetChatPhoneModel).toHaveBeenCalledExactlyOnceWith(name, false))
  el(savedSecond).focus()
  finishPhoneSave()
  await vi.waitFor(() => expect(el(savedPhone)).toBeNull())
  await vi.waitFor(() => expect(win.document.activeElement).toBe(el(savedSecond)))
  el(savedSecond + ' span').click()
  await vi.waitFor(() => expect(SetChatSecondModel).toHaveBeenCalledExactlyOnceWith(''))
  await vi.waitFor(() => expect(win.document.activeElement).toBe(el('#md-q')))
  expect(SetChatModel).not.toHaveBeenCalled()
  el('#chat-model-chip').click()
  const enter = await search(name)
  expect(el('#md-saved').hidden).toBe(true)
  expect(el('#md-list').querySelectorAll('[data-mdl]')).toHaveLength(1)
  expect(el('[data-mdl]').dataset.mdl).toBe(model.id)
  expect(el('.pr').textContent).toBe('$0.07 / $0.35')
  expect(el('[data-mdl-phone]').getAttribute('aria-pressed')).toBe('false')
  expect(el('[data-mdl-second]').getAttribute('aria-pressed')).toBe('false')
  enter()
  await vi.waitFor(() => expect(SetChatModel).toHaveBeenCalledExactlyOnceWith(model.id))
  all.push({ ...model, id: 'other/muse-ember-1.1' })
  const ambiguous = await search(name)
  ambiguous()
  expect(SetChatModel).toHaveBeenCalledTimes(1)
  el('[data-mdl="other/muse-ember-1.1"]').click()
  expect(SetChatModel).toHaveBeenLastCalledWith('other/muse-ember-1.1')
  const partial = await search('Muse Ember')
  partial()
  expect(SetChatModel).toHaveBeenLastCalledWith('Muse Ember')
  const manual = await search('private/Custom-123')
  manual()
  expect(SetChatModel).toHaveBeenLastCalledWith('private/Custom-123')
})

it('переход из расходов модели фильтрует журнал по маршруту и исходному ID', async () => {
  const id = 'meta/muse-ember-1.1'
  const label = 'Muse Ember 1.1'
  const at = '2026-11-13T09:00:00Z'
  const month = '2026-11'
  const day = 13
  const totals = { calls: 3, failed: 0, uncounted: 0, in: 3, out: 3 }
  const row = { at, purpose: 'answer', title: 'Ответ', counted: true, in: 1, out: 1, firstMs: 5, tookMs: 10 }
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), {
    Stats: async () => ({ total: totals, prev: totals, days: [], models: [], purposes: [], calls: [
      { ...row, model: label, route: 'gateway' },
      { ...row, model: id, route: 'custom' },
      { ...row, model: id, route: '' },
    ] }),
    StatsMoney: async () => ({
      month, daysPassed: day, daysInMonth: day, days: Array(day).fill(0), spent: 3, forecast: 3,
      limit: '', purposes: [], chats: [], models: [
        { id, route: 'gateway', logIDs: [id, label], priceScope: 'шлюз', cost: 2, calls: 1, priced: true },
        { id, route: 'custom', logIDs: [id], priceScope: 'свой сервер', cost: 1, calls: 1, priced: true },
      ],
    }),
  })
  await win.openStats()
  const el = selector => win.document.querySelector(selector)
  el('#stats-view [data-st="money"]').click()
  await vi.waitFor(() => expect(el('[data-tip-i]')?.parentElement.textContent).toContain('шлюз'))
  el('[data-tip-i]').click()
  await vi.waitFor(() => {
    expect(win.document.querySelectorAll('#st-body tr.row')).toHaveLength(1)
    expect(el('#st-body tr.row').textContent).toContain(label)
  })
})
