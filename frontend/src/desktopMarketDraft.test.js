// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { describe, expect, it, vi } from 'vitest'

const handoff = readFileSync('../desktop/frontend/ozon-analog-extension/handoff.js', 'utf8')
const code = handoff + '\n' + readFileSync('../desktop/frontend/marketdraft.js', 'utf8')

function sources() {
  return new Function(code + '\nreturn { draftReadSources, draftEditSources, draftUpsertAnalog, draftFormatSources }')()
}

describe('Источники черновика Ozon', () => {
  it('переносит старые источники, сохраняет ручной текст и заменяет аналог по SKU', () => {
    const { draftReadSources, draftUpsertAnalog, draftFormatSources } = sources()
    const legacy = 'Аналог MPStats — Старая карточка · SKU: 42 · https://www.ozon.ru/product/42/'
    const manual = 'Проверенный источник https://example.com/item'
    const original = draftReadSources({ references: `${manual}\n\n${legacy}\nЗаметка владельца` })
    expect(draftFormatSources(original)).toBe(`${manual}\n\n${legacy}\nЗаметка владельца`)
    const item = { sku: '0042', title: 'Новая карточка', seller: 'Магазин', price: 500, photos: 4 }
    const updated = draftUpsertAnalog(draftUpsertAnalog(original, item, 'Одежда'), item, 'Одежда')
    expect(updated.filter(entry => entry.analog)).toHaveLength(1)
    expect(draftFormatSources(updated)).toContain('Цена: 500 ₽')
    expect(draftFormatSources(updated)).toContain('Фото: 4')
    expect(draftFormatSources(updated)).toContain(`${manual}\n\n`)
    expect(draftFormatSources(updated)).toContain('Заметка владельца')
    expect(draftFormatSources(draftReadSources({ sources: JSON.parse(JSON.stringify(updated)) }))).toBe(draftFormatSources(updated))
  })

  it('сохраняет ручные изменения и удаление автоматически добавленного источника', () => {
    const { draftEditSources, draftUpsertAnalog, draftFormatSources } = sources()
    let entries = draftUpsertAnalog([{ text: 'Ручная заметка' }], { sku: '42', title: 'Аналог', price: 500 }, '')
    entries = draftEditSources(draftFormatSources(entries).replace('Ручная заметка', 'Уточнённая заметка'), entries)
    expect(entries[1].analog.price).toBe(500)
    expect(draftEditSources('Уточнённая заметка', entries)).toEqual([{ text: 'Уточнённая заметка' }])
  })

  it('сохраняет ручные примечания к старому аналогу при дополнении из MPStats', () => {
    const { draftReadSources, draftUpsertAnalog, draftFormatSources } = sources()
    const url = 'https://www.ozon.ru/product/42/'
    const old = draftReadSources({ references: `Аналог Ozon — SKU: 42 · Проверить цвет · ${url} · сверить фото` })
    const next = draftUpsertAnalog(old, { sku: '42', title: 'Аналог из MPStats', price: 610 }, '')
    expect(next).toHaveLength(1)
    const reopened = draftReadSources({ sources: JSON.parse(JSON.stringify(next)) })
    expect(draftFormatSources(reopened)).toContain('Проверить цвет · сверить фото')
    expect(draftFormatSources(reopened)).toContain('Цена: 610 ₽')
    expect(draftFormatSources(reopened).split(url)).toHaveLength(2)
  })
})

it('загружает ниши и копирует сохранённый аналог без DOM соседнего экрана', async () => {
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  const surface = new DOMParser().parseFromString(html, 'text/html')
  const template = surface.querySelector('#mk-draft')
  const preview = surface.querySelector('#mk-draft-import-preview')
  const init = new Function(code + '\nreturn initMarketDraft')()
  const fixture = { niche: 'Одежда', items: [{ sku: '42', title: 'Аналог', price: 500, photos: 4 }] }
  const app = { Connections: vi.fn(), MarketsDraftResearch: vi.fn(async () => fixture) }
  const copy = vi.fn(async () => true)
  const previousRuntime = window.runtime
  window.runtime = { ClipboardSetText: copy }
  try {
    localStorage.setItem('ozon-card-draft-v1', JSON.stringify({ title: 'Мой черновик', references: 'Ручной источник' }))
    const mount = () => {
      const root = template.cloneNode(true)
      document.body.replaceChildren(root, preview.cloneNode(true))
      const controller = init(root, () => app, async () => [], async () => ['Одежда'])
      return { root, controller }
    }
    const { root, controller } = mount()
    await controller.open()
    expect(document.querySelector('#mk-mps-cats')).toBeNull()
    expect(root.querySelector('#mk-draft-niche-paths option').value).toBe('Одежда')
    const research = root.querySelector('#mk-draft-research')
    research.elements.nicheChoice.value = 'Одежда'
    research.elements.nicheChoice.dispatchEvent(new Event('change'))
    research.dispatchEvent(new Event('submit', { cancelable: true }))
    await vi.waitFor(() => expect(research.querySelector('#mk-draft-analogs button.btn')).not.toBeNull())
    expect(app.MarketsDraftResearch).toHaveBeenCalledWith('', 'Одежда', '')
    expect(research.querySelector('#mk-draft-analogs button.lnk').dataset.openUrl).toBe('https://www.ozon.ru/product/42/')
    const keep = research.querySelector('#mk-draft-analogs button.btn')
    keep.click()
    keep.click()
    const stored = JSON.parse(localStorage.getItem('ozon-card-draft-v1'))
    expect(stored.title).toBe('Мой черновик')
    expect(stored.category).toBe('Одежда')
    expect(stored.article).toBe('')
    expect(stored.weight).toBe('')
    expect(stored.references).toContain('Ручной источник')
    expect(stored.references).toContain('SKU: 42')
    expect(stored.sources.filter(entry => entry.analog)).toHaveLength(1)

    const restored = mount().root.querySelector('#mk-draft-editor')
    expect(restored.elements.references.value.match(/product\/42\//g)).toHaveLength(1)
    restored.dispatchEvent(new Event('submit', { cancelable: true }))
    await vi.waitFor(() => expect(copy).toHaveBeenCalledWith(expect.stringMatching(/Мой черновик[\s\S]+Ручной источник[\s\S]+Цена: 500 ₽.*Фото: 4/)))
  } finally {
    window.runtime = previousRuntime
    localStorage.clear()
  }
})

it('ищет SKU из сохранённой ссылки и дополняет её только по подтверждению', async () => {
  const html = readFileSync('../desktop/frontend/index.html', 'utf8')
  const surface = new DOMParser().parseFromString(html, 'text/html')
  const root = surface.querySelector('#mk-draft')
  const preview = surface.querySelector('#mk-draft-import-preview')
  document.body.replaceChildren(root, preview)
  root.hidden = false
  preview.showModal = () => { preview.open = true }
  preview.close = () => { preview.open = false }
  const init = new Function(code + '\nreturn initMarketDraft')()
  const lookup = vi.fn()
    .mockResolvedValueOnce({ items: [{ sku: '42', title: '', photos: 0 }] })
    .mockResolvedValueOnce({
      niche: 'Ниша А',
      items: [{ sku: '42', title: 'Найденный аналог', brand: 'Бренд', price: 500, photos: 0 }, { sku: '43', title: 'Прежний аналог' }],
    })
    .mockResolvedValueOnce({ note: 'Частичный ответ.', items: [{ sku: '42', title: 'Без ниши' }] })
    .mockResolvedValueOnce({ niche: 'Ниша Б', note: 'Частичный ответ.', items: [{ sku: '42', title: 'Другая ниша' }] })
  const onImported = vi.fn(() => true)
  const readDraft = () => JSON.parse(localStorage.getItem('ozon-card-draft-v1'))
  try {
    localStorage.setItem('ozon-card-draft-v1', JSON.stringify({ title: 'Мой товар', references: 'Ручной источник' }))
    const controller = init(root, () => ({ MarketsDraftResearch: lookup }), vi.fn(), vi.fn(), onImported)
    const research = root.querySelector('#mk-draft-research')
    research.elements.niche.value = 'Прежняя ниша'
    research.elements.query.value = 'Чужой товар'
    controller.previewAnalog('42')
    expect(readDraft().references).toBe('Ручной источник')
    preview.querySelector('#mk-draft-import-confirm').click()
    expect(readDraft().references).toContain('Аналог Ozon')
    expect(readDraft().references).not.toContain('Бренд')
    expect(lookup).not.toHaveBeenCalled()
    expect(onImported).toHaveBeenCalledOnce()

    const saved = root.querySelector('#mk-draft-saved-analogs')
    const lookupButton = [...saved.querySelectorAll('button')].find(button => button.textContent === 'Найти данные в MPStats')
    expect(lookupButton).toBeDefined()
    lookupButton.click()
    await vi.waitFor(() => expect(research.querySelector('[role=status]').textContent).toContain('MPStats не вернул сведения по SKU 42'))
    expect(research.querySelector('#mk-draft-analogs button.btn')).toBeNull()
    expect(readDraft().references).toContain('Аналог Ozon')
    lookupButton.click()
    await vi.waitFor(() => expect(research.querySelector('#mk-draft-analogs button.btn')).not.toBeNull())
    expect(lookup.mock.calls).toEqual([['42', '', ''], ['42', '', '']])
    expect(readDraft().references).not.toContain('Найденный аналог')

    research.querySelector('#mk-draft-analogs button.btn').click()
    expect(readDraft().references).toMatch(/Найденный аналог.*Бренд.*500 ₽/)
    expect(readDraft().references).not.toContain('Фото: 0')
    expect(readDraft().references).toContain('Ручной источник')
    expect(readDraft().title).toBe('Мой товар')
    expect(readDraft().sources.filter(row => row.analog)).toHaveLength(1)

    const [, previous] = [...research.querySelectorAll('#mk-draft-analogs li')]
    expect(previous.textContent).toContain('Ниша А')
    const submit = research.querySelector('[type=submit]')
    submit.click()
    await vi.waitFor(() => expect(research.querySelector('#mk-draft-analogs li').textContent).toContain('Без ниши'))
    const [fresh, retained] = [...research.querySelectorAll('#mk-draft-analogs li')]
    expect(fresh.textContent).not.toContain('Ниша А')
    expect(retained.textContent).toContain('Ниша А')

    submit.click()
    await vi.waitFor(() => expect(research.querySelector('#mk-draft-analogs li').textContent).toContain('Другая ниша'))
    expect(research.querySelector('#mk-draft-analogs').textContent).not.toContain('Прежний аналог')
  } finally {
    localStorage.clear()
  }
})

it('объясняет пропуски, сохраняет правки и игнорирует поздний ответ другого SKU', async () => {
  localStorage.clear()
  const page = new DOMParser().parseFromString(readFileSync('../desktop/frontend/index.html', 'utf8'), 'text/html')
  const root = page.querySelector('#mk-draft')
  document.body.replaceChildren(root, page.querySelector('#mk-draft-import-preview'))
  const late = Promise.withResolvers()
  const lookup = vi.fn().mockReturnValueOnce(late.promise)
    .mockResolvedValueOnce({ items: [{ sku: '22', title: 'Я'.repeat(501) }] })
    .mockResolvedValueOnce({ niche: 'Обувь', items: [{ sku: '33', title: 'Туфли' }] })
  const init = new Function(code + '\nreturn initMarketDraft')()
  init(root, () => ({ MarketsDraftResearch: lookup }), vi.fn(), vi.fn())
  const search = root.querySelector('#mk-draft-research')
  const editor = root.querySelector('#mk-draft-editor')
  const origin = root.querySelector('#mk-draft-origin')
  const request = sku => {
    search.elements.reference.value = sku
    search.elements.reference.dispatchEvent(new Event('input', { bubbles: true }))
    search.requestSubmit()
  }
  const add = () => search.querySelector('#mk-draft-analogs button.btn').click()
  try {
    request('11')
    request('22')
    await Promise.resolve()
    late.resolve({ niche: 'Старая', items: [{ sku: '11', title: 'Старый' }] })
    await late.promise
    add()
    expect(editor.elements.title.value).toBe('')
    expect(origin.textContent).toContain('SKU 22')
    expect(origin.textContent).toContain('лимит 500')
    expect(origin.textContent).toContain('Категория — нет данных')
    request('33')
    editor.elements.title.value = 'Моё название'
    await Promise.resolve()
    add()
    expect(origin.textContent).toContain('Название — уже заполнено')
    expect(JSON.parse(localStorage.getItem('ozon-card-draft-v1'))).toMatchObject({
      title: 'Моё название', category: 'Обувь', article: '', weight: '',
    })
  } finally {
    localStorage.clear()
  }
})

async function ownDraft(lookup) {
  const page = new DOMParser().parseFromString(readFileSync('../desktop/frontend/index.html', 'utf8'), 'text/html')
  const root = page.querySelector('#mk-draft')
  document.body.replaceChildren(root, page.querySelector('#mk-draft-import-preview'))
  const init = new Function(code + '\nreturn initMarketDraft')()
  const controller = init(root, () => ({ Connections: vi.fn(), MarketsDraftOwn: lookup }),
    async () => [{ id: 'store', name: 'Магазин' }], vi.fn())
  await controller.open({ deferNiches: true })
  const own = root.querySelector('#mk-draft-own')
  const editor = root.querySelector('#mk-draft-editor')
  const search = async (kind = 'sku', id = '100') => {
    own.elements.kind.value = kind
    own.elements.identifier.value = id
    own.elements.identifier.dispatchEvent(new Event('input', { bubbles: true }))
    own.requestSubmit()
    await Promise.resolve()
  }
  return { root, editor, search, apply: () => root.querySelector('#mk-draft-apply').click() }
}

describe('Свой товар Ozon', () => {
  it('сохраняет прежние поля только до смены артикула в ответе по SKU', async () => {
    localStorage.clear()
    const lookup = vi.fn()
      .mockResolvedValueOnce({ article: 'OLD', title: 'Первый', weight: '200 г' })
      .mockResolvedValueOnce({ title: 'Первый обновлён' })
      .mockRejectedValueOnce(new Error('Нет связи'))
      .mockResolvedValueOnce({ article: 'NEW', title: 'Второй' })
    const { root, editor, search, apply } = await ownDraft(lookup)
    const fields = root.querySelector('#mk-draft-own-fields')
    await search()
    await search()
    expect(fields.textContent).toContain('200 г')
    await search()
    expect(root.querySelector('#mk-draft-own-status').textContent).toContain('Нет связи')
    await search()
    apply()
    expect(editor.elements.title.value).toBe('Второй')
    expect(editor.elements.weight.value).toBe('')
    expect(editor.elements.references.value).toContain('NEW')
    expect(editor.elements.article.value).toBe('')
    localStorage.clear()
  })

  it('указывает запрошенный SKU, если последний ответ не подтвердил артикул', async () => {
    localStorage.clear()
    const lookup = vi.fn().mockResolvedValueOnce({ article: 'OLD', title: 'Первый' })
      .mockResolvedValueOnce({ title: 'Обновлённый' })
    const { editor, search, apply } = await ownDraft(lookup)
    await search()
    await search()
    apply()
    expect(editor.elements.references.value).toContain('SKU 100')
    expect(editor.elements.references.value).not.toContain('OLD')
    localStorage.clear()
  })

  it('не обрезает описание и сохраняет ручную правку при поиске по артикулу и повторном открытии', async () => {
    localStorage.clear()
    const lookup = vi.fn().mockResolvedValue({ title: 'Старое', description: 'Я'.repeat(10001), color: 'Синий' })
    const { root, editor, search, apply } = await ownDraft(lookup)
    await search('article', '001')
    expect(lookup).toHaveBeenCalledWith('store', 'article', '001')
    editor.elements.title.value = 'Моё'
    apply()
    expect(editor.elements.description.value).toBe('')
    expect(root.querySelector('#mk-draft-origin').textContent).toContain('Описание — лимит 10000')
    const reopened = (await ownDraft(lookup)).editor
    expect(reopened.elements.title.value).toBe('Моё')
    expect(reopened.elements.color.value).toBe('Синий')
    expect(reopened.elements.references.value).toContain('001')
    localStorage.clear()
  })

  it('не даёт перенести прошлый ответ во время обновления и игнорирует опоздавшую карточку', async () => {
    localStorage.clear()
    const late = Promise.withResolvers()
    const lookup = vi.fn().mockResolvedValueOnce({ title: 'Первый' })
      .mockReturnValueOnce(late.promise).mockResolvedValueOnce({ title: 'Второй' })
    const { root, search, editor, apply } = await ownDraft(lookup)
    await search()
    await search()
    expect(root.querySelector('#mk-draft-apply').disabled).toBe(true)
    await search('article', '002')
    late.resolve({ title: 'Опоздал' })
    await late.promise
    apply()
    expect(editor.elements.title.value).toBe('Второй')
    localStorage.clear()
  })

  it('откатывает поля и источник при отказе хранилища и даёт повторить перенос', async () => {
    localStorage.clear()
    const { editor, search, apply } = await ownDraft(async () => ({ title: 'Рюкзак' }))
    await search()
    const spy = vi.spyOn(Storage.prototype, 'setItem').mockImplementationOnce(() => { throw new Error('quota') })
    try {
      apply()
      expect(editor.elements.title.value).toBe('')
      expect(editor.elements.references.value).toBe('')
      apply()
      expect(editor.elements.title.value).toBe('Рюкзак')
    } finally {
      spy.mockRestore()
      localStorage.clear()
    }
  })
})

it('показывает ожидание MPStats, защищает от дубля и сохраняет прежние поля при частичном ответе', async () => {
  vi.useFakeTimers()
  localStorage.clear()
  try {
    const page = new DOMParser().parseFromString(readFileSync('../desktop/frontend/index.html', 'utf8'), 'text/html')
    const root = page.querySelector('#mk-draft')
    document.body.replaceChildren(root, page.querySelector('#mk-draft-import-preview'))
    const late = Promise.withResolvers()
    const lookup = vi.fn().mockResolvedValueOnce({ niche: 'Обувь', items: [{ sku: '42', title: 'Туфли', price: 123 }] })
      .mockReturnValueOnce(late.promise).mockRejectedValueOnce(new Error('Нет ответа'))
    const init = new Function(code + '\nreturn initMarketDraft')()
    init(root, () => ({ MarketsDraftResearch: lookup }), vi.fn(), vi.fn())
    const f = root.querySelector('#mk-draft-research'), status = f.querySelector('[role=status]')
    f.elements.reference.value = '42'
    f.requestSubmit()
    await vi.advanceTimersByTimeAsync(0)
    f.requestSubmit()
    await vi.advanceTimersByTimeAsync(12000)
    expect(status.textContent).toContain('ожидание')
    f.requestSubmit()
    expect(lookup).toHaveBeenCalledTimes(2)
    late.resolve({ niche: 'Обувь', items: [{ sku: '42', title: 'Новые туфли' }], note: 'Истекло время ожидания' })
    await vi.advanceTimersByTimeAsync(0)
    expect(status.textContent).toContain('Истекло время')
    expect(f.textContent).toContain('Новые туфли')
    expect(f.textContent).not.toContain('123 ₽')
    f.requestSubmit()
    await vi.advanceTimersByTimeAsync(12000)
    expect(status.textContent).toContain('ранее')
    expect(f.textContent).toContain('Новые туфли')
    expect(lookup).toHaveBeenCalledTimes(3)
  } finally { vi.useRealTimers(); localStorage.clear() }
})
