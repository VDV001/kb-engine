import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

async function setup(api) {
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), {
    Ask: vi.fn(), Chats: async () => [], ChatDraft: async () => '', ChatSettings: async () => ({ url: 'https://text.test/v1', model: 'chat' }),
    Portrait: async () => ({}), ...api,
  })
  await new Promise(resolve => win.setTimeout(resolve, 0))
  win.showModule('chat')
  const el = selector => win.document.querySelector(selector)
  await vi.waitFor(() => expect(el('#chat-model-chip').textContent).toBe('chat'))
  const type = (selector, value) => {
    el(selector).value = value
    el(selector).dispatchEvent(new win.Event('input', { bubbles: true }))
  }
  return { el, type, win }
}
const offer = { provider: 'image.test', model: 'model-1', ticket: 'demo', sizes: ['1728x2304', '2048x2048'] }

it('разделяет текст и описание, не передаёт документы и не повторяет платное действие', async () => {
  const job = Promise.withResolvers()
  const Ask = vi.fn(), CreateChatImage = vi.fn(() => job.promise)
  const { el, type, win } = await setup({ Ask, ChatImageOffer: async () => offer, CreateChatImage })
  type('#chat-q', 'Личный вопрос')
  el('#chat-attach').click()
  el('#chat-create-image').click()
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toContain('image.test'))
  expect(el('#chat-ask').hidden).toBe(true)
  type('#ci-prompt', 'Лес')
  el('#ci-size').value = '2048x2048'
  el('#ci-send').click()
  el('#ci-send').click()
  await vi.waitFor(() => expect(CreateChatImage).toHaveBeenCalledExactlyOnceWith({
    ticket: 'demo', prompt: 'Лес', size: '2048x2048', reference: '',
  }))
  expect(Ask).not.toHaveBeenCalled()
  job.reject(new Error('secret provider response'))
  await vi.waitFor(() => expect(el('#ci-error').hidden).toBe(false))
  expect(el('#ci-error').textContent).not.toContain('secret')
  expect(el('#ci-prompt').value).toBe('Лес')
  el('#ci-dismiss').click()
  expect(el('#ci-error').hidden).toBe(true)
  el('#chat-text-mode').click()
  expect(el('#chat-q').value).toBe('Личный вопрос')
  expect(el('#chat-provider').textContent).toContain('text.test')
  expect(el('#voice-guide-toggle').closest('[hidden]')).toBeNull()
  el('#chat-image-mode').click()
  expect(el('#ci-prompt').value).toBe('Лес')
  win.document.dispatchEvent(new win.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
  expect(el('#chat-ask').hidden).toBe(false)
})

it('без подключения открывает режим с настройкой, без отправки текста', async () => {
  const { el, type } = await setup({ ChatImageOffer: async () => ({}) })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Опишите кадр')
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toContain('Настроить'))
  expect(el('#ci-send').disabled).toBe(true)
  expect(el('#ci-price').textContent).toContain('Цена неизвестна')
})

it('оставляет цену на виду и предлагает обрезку только для других пропорций', async () => {
  const CreateChatImage = vi.fn(async () => ({
    prompt: 'Кадр', model: 'bytedance/seedream-4.5', provider: 'image.test', cost: '0.04',
    connection: 'Студия', created: '2026-12-21T09:02:01Z', data: 'data:image/png;base64,aW1n',
  }))
  const { el, type, win } = await setup({ ChatImageOffer: async () => offer, CreateChatImage })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Кадр')
  await vi.waitFor(() => expect(el('#ci-send').disabled).toBe(false))
  el('#ci-send').click()
  await vi.waitFor(() => expect(el('.ci-result img')).toBeTruthy())
  const img = el('.ci-result img')
  for (const width of [180, 240]) {
    Object.defineProperties(img, { naturalWidth: { value: width, configurable: true }, naturalHeight: { value: 240, configurable: true } })
    img.dispatchEvent(new win.Event('load'))
    expect(el('.ci-result select').hidden).toBe(width === 180)
    expect(el('.ci-result summary').textContent).toContain('$0.04')
    expect(el('.ci-result summary').textContent).not.toContain('image.test')
    expect(el('.ci-result details').open).toBe(false)
    expect(el('.ci-result details').textContent).toContain('Студия')
    expect(el('.ci-result details').textContent).toContain('bytedance/seedream-4.5')
  }
  expect(CreateChatImage).toHaveBeenCalledOnce()
})

it('не отправляет прошлый образец после неудачной замены', async () => {
  const CreateChatImage = vi.fn(async () => ({
    prompt: 'Кадр', model: 'model-1', provider: 'image.test', data: 'data:image/png;base64,aW1n',
  }))
  const { el, type, win } = await setup({ ChatImageOffer: async () => offer, CreateChatImage })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Кадр')
  await vi.waitFor(() => expect(el('#ci-send').disabled).toBe(false))
  el('#ci-send').click()
  await vi.waitFor(() => expect(el('[data-ci-edit]')?.disabled).toBe(false))
  win.HTMLImageElement.prototype.decode = async () => {}
  el('[data-ci-edit]').click()
  await vi.waitFor(() => expect(el('#ci-reference').hidden).toBe(false))
  Object.defineProperty(el('#ci-file'), 'files', { value: [new win.File(['x'], 'bad.svg', { type: 'image/svg+xml' })] })
  el('#ci-file').dispatchEvent(new win.Event('change'))
  expect(el('#ci-reference img').hasAttribute('src')).toBe(false)
  expect(el('#ci-send').disabled).toBe(true)
  expect(CreateChatImage).toHaveBeenCalledOnce()
})

it('при отказе записи сообщает о риске потери кадра и в текстовом режиме', async () => {
  const job = Promise.withResolvers()
  const { el, type } = await setup({ ChatImageOffer: async () => offer, CreateChatImage: () => job.promise })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Кадр')
  await vi.waitFor(() => expect(el('#ci-send').disabled).toBe(false))
  el('#ci-send').click()
  el('#chat-text-mode').click()
  job.resolve({ model: 'm', provider: 'image.test', data: 'data:image/png;base64,aW1n' })
  await vi.waitFor(() => expect(el('#toast').textContent).toContain('Сохраните'))
  expect(el('#chat-ask').hidden).toBe(false)
})

it('ждёт чтения локального образца до разрешения отправки', async () => {
  const { el, win } = await setup({ ChatImageOffer: async () => offer })
  const request = {}
  win.indexedDB = { open: () => request }
  el('#chat-image-mode').click()
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toBe('image.test'))
  expect(el('#ci-prompt').disabled).toBe(true)
  expect(el('#ci-send').disabled).toBe(true)
  request.onerror()
  await vi.waitFor(() => expect(el('#ci-prompt').disabled).toBe(false))
  expect(el('#ci-error').hidden).toBe(false)
})

it('не запускает второй запрос повторным кликом после быстрого ответа', async () => {
  const CreateChatImage = vi.fn().mockRejectedValue(new Error('fixture'))
  const { el, win, type } = await setup({ ChatImageOffer: async () => offer, CreateChatImage })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Тест')
  const send = el('#ci-send')
  await vi.waitFor(() => expect(send.disabled).toBe(false))
  send.click()
  await vi.waitFor(() => expect(send.disabled).toBe(false))
  send.dispatchEvent(new win.MouseEvent('click', { detail: 2, bubbles: true, cancelable: true }))
  expect(CreateChatImage).toHaveBeenCalledOnce()
})

it('различает одинаковые шлюзы и обновляет только модель чата с сохранением описания', async () => {
  let selected = 'a'
  const profiles = [
    { id: 'a', name: 'Первый', provider: 'ai-gateway.vercel.sh', models: ['m1', 'm2'] },
    { id: 'b', name: 'Второй', provider: 'ai-gateway.vercel.sh', models: ['m3'] },
  ]
  const SelectChatImage = vi.fn(async id => { selected = id })
  const SetImageSettings = vi.fn()
  const { el, type, win } = await setup({
    ChatImageOffer: async () => ({ ...offer, connection: profiles.find(p => p.id === selected).name, model: selected === 'a' ? 'm2' : 'm3' }),
    ChatImageProfiles: async () => ({ selected, model: 'm2', items: profiles }),
    SelectChatImage, SetImageSettings,
  })
  win.HTMLDialogElement.prototype.showModal = function () { this.open = true }
  win.HTMLDialogElement.prototype.close = function () { this.open = false; this.dispatchEvent(new win.Event('close')) }
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Тест')
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toContain('Первый'))
  el('#chat-provider').click()
  await vi.waitFor(() => expect(el('#ci-profiles').open).toBe(true))
  const profile = el('#ci-profile')
  await vi.waitFor(() => expect(profile.options.length).toBe(2))
  expect(profile.options[0].text).toBe('Первый · Vercel')
  profile.value = 'b'
  profile.dispatchEvent(new win.Event('change'))
  expect([...el('#ci-choice').options].map(o => o.value)).toEqual(['m3'])
  profile.value = 'a'
  profile.dispatchEvent(new win.Event('change'))
  expect.soft(el('#ci-choice').value).toBe('m2')
  el('#ci-add').click()
  el('#ci-gateway').value = 'openrouter'
  el('#ci-cancel').click()
  el('#ci-add').click()
  expect.soft(el('#ci-gateway').value).toBe('')
  el('#ci-key').dispatchEvent(new win.KeyboardEvent('keydown', { key: 'n', metaKey: true, bubbles: true }))
  expect.soft(el('#chat-image-mode').getAttribute('aria-pressed')).toBe('true')
  el('#ci-cancel').click()
  profile.value = 'b'
  profile.dispatchEvent(new win.Event('change'))
  el('#ci-select').click()
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toContain('Второй'))
  expect(SelectChatImage).toHaveBeenCalledExactlyOnceWith('b', 'm3')
  expect(SetImageSettings).not.toHaveBeenCalled()
  expect(el('#ci-prompt').value).toBe('Тест')
})

it('очищает ключ после отказа хранилища и отмены, не показывает ответ шлюза', async () => {
  const AddChatImageProfile = vi.fn().mockRejectedValue(new Error('private-error'))
  const { el, type, win } = await setup({
    ChatImageOffer: async () => ({}), ChatImageProfiles: async () => ({ items: [] }), AddChatImageProfile,
  })
  win.HTMLDialogElement.prototype.showModal = function () { this.open = true }
  win.HTMLDialogElement.prototype.close = function () { this.open = false; this.dispatchEvent(new win.Event('close')) }
  el('#chat-image-mode').click()
  el('#chat-provider').click()
  await vi.waitFor(() => expect(el('#ci-credentials').hidden).toBe(false))
  type('#ci-name', 'Тест')
  el('#ci-gateway').value = 'vercel'
  type('#ci-key', 'fixture-only')
  el('#ci-commit').click()
  await vi.waitFor(() => expect(el('#ci-profile-note').textContent).toContain('Не удалось'))
  expect(AddChatImageProfile).toHaveBeenCalledExactlyOnceWith('Тест', 'vercel', 'fixture-only')
  expect(el('#ci-key').value).toBe('')
  expect(el('#ci-profiles').textContent).not.toContain('private-error')
  type('#ci-key', 'replacement')
  el('#ci-cancel').click()
  expect(el('#ci-profiles').open).toBe(false)
  expect(el('#ci-key').value).toBe('')
  expect(JSON.stringify(win.localStorage)).not.toContain('fixture-only')
  expect(el('#ci-send').disabled).toBe(true)
})

it('оформляет действия изображений как кнопки DVK с отдельным основным выбором', async () => {
  const { el } = await setup({ ChatImageOffer: async () => ({}) })
  for (const id of ['ci-rotate', 'ci-enable', 'ci-add', 'ci-market-settings', 'ci-more', 'ci-remove', 'ci-dismiss']) {
    const control = el('#' + id)
    expect(control.tagName).toBe('BUTTON')
    expect(control.classList.contains('lnk')).toBe(false)
    expect(control.classList.contains('btn')).toBe(true)
  }
  expect(el('#ci-select').closest('.ci-profile-footer')).not.toBeNull()
  expect(el('#ci-add').parentElement.contains(el('#ci-profile'))).toBe(true)
  expect(el('#ci-close').getAttribute('aria-label')).toBe('Закрыть')
})

it('отличает цену шлюза от числа токенов, бесплатного и неизвестного вызова', async () => {
  const calls = [0.04, 0, undefined, 0.000001].map(billedUSD => ({
    at: '2026-12-21T12:30:00Z', purpose: 'image', title: 'Изображения', model: 'model · studio',
    counted: false, in: 0, out: 0, tookMs: 200, firstMs: 200, billedUSD,
  }))
  const { win, el } = await setup({ Stats: async () => ({ calls, total: { calls: calls.length }, purposes: [], models: [] }) })
  el('[data-st="log"]').click()
  await win.openStats()
  for (const [i, expected] of ['$0,04', '$0,00', 'Цена неизвестна', '$0,000001'].entries()) {
    const row = el('#st-body tr[data-i="' + i + '"]')
    expect(row.textContent).toContain(expected)
    row.click()
    expect(el('#st-card').textContent).toContain(expected)
    expect(el('#st-card').textContent).not.toContain('До первого слова')
  }
})

it.each([
  ['image:key', 'ключ'],
  ['image:credit', 'средств'],
  ['image:rate', 'частоту'],
  ['private gateway detail', 'расходы'],
])('объясняет отказ %s без автоповтора и сохраняет черновик', async (code, message) => {
  const CreateChatImage = vi.fn().mockRejectedValue(code)
  const { el, type } = await setup({ ChatImageOffer: async () => offer, CreateChatImage })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Кадр')
  await vi.waitFor(() => expect(el('#ci-send').disabled).toBe(false))
  el('#ci-send').click()
  await vi.waitFor(() => expect(el('#ci-error').hidden).toBe(false))
  expect(el('#ci-error').textContent).toContain(message)
  expect(el('#ci-error').textContent).not.toContain(code)
  expect(el('#ci-prompt').value).toBe('Кадр')
  expect(CreateChatImage).toHaveBeenCalledOnce()
})

it.each(['missing', 'ready'])('после перезапуска не отправляет описание без ожидаемого образца (%s)', async sampleState => {
  const CreateChatImage = vi.fn()
  const { el, win } = await setup({ ChatImageOffer: async () => offer, CreateChatImage })
  const draft = 'dvk.image.draft.v1'
  win.localStorage.setItem(draft, JSON.stringify({ prompt: 'Сменить фон', sampleState }))
  el('#chat-image-mode').click()
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toBe('image.test'))
  expect(el('#ci-send').disabled).toBe(true)
  expect(el('#ci-reference').hidden).toBe(false)
  el('#ci-dismiss').click()
  el('#ci-send').click()
  expect(CreateChatImage).not.toHaveBeenCalled()
  el('#ci-remove').click()
  expect(el('#ci-prompt').value).toBe('Сменить фон')
  expect(el('#ci-send').disabled).toBe(false)
  expect(JSON.parse(win.localStorage.getItem(draft)).sampleState).toBe('none')
})

it('поздняя запись А не разрешает восстановить его во время чтения Б', async () => {
  const { el, win, type } = await setup({ ChatImageOffer: async () => offer })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Сменить фон')
  await vi.waitFor(() => expect(el('#ci-send').disabled).toBe(false))
  const tx = { objectStore: () => ({ put: () => ({}) }) }
  const open = { result: { transaction: () => tx } }
  win.indexedDB = { open: () => open }
  win.HTMLImageElement.prototype.decode = async () => {}
  const readers = []
  win.FileReader = class {
    readAsDataURL() { readers.push(this) }
  }
  const select = name => {
    Object.defineProperty(el('#ci-file'), 'files', { configurable: true, value: [new win.File(['x'], name, { type: 'image/png' })] })
    el('#ci-file').dispatchEvent(new win.Event('change'))
  }
  select('a.png')
  readers[0].result = 'data:image/png;base64,YQ=='
  readers[0].onload()
  await vi.waitFor(() => expect(open.onsuccess).toBeTypeOf('function'))
  open.onsuccess()
  await vi.waitFor(() => expect(tx.oncomplete).toBeTypeOf('function'))
  select('b.png')
  expect(readers).toHaveLength(2)
  expect(el('#ci-send').disabled).toBe(true)
  tx.oncomplete()
  await new Promise(resolve => win.setTimeout(resolve, 0))
  expect(JSON.parse(win.localStorage.getItem('dvk.image.draft.v1')).sampleState).toBe('missing')
})

it('показывает ориентир только для текущего подключения и не выдаёт его за списание', async () => {
  const ChatImageOffer = vi.fn().mockResolvedValueOnce({ ...offer, estimateUSD: '0.04', estimateUntil: Date.now() + 60000 }).mockResolvedValue({ ...offer, model: 'other' })
  const CreateChatImage = vi.fn().mockResolvedValue({ model: offer.model, provider: offer.provider, data: 'data:image/png;base64,aW1n' })
  const { el, type } = await setup({ ChatImageOffer, CreateChatImage })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Кадр')
  await vi.waitFor(() => expect(el('#ci-send').disabled).toBe(false))
  expect(el('#ci-price').textContent).toBe('≈ $0,04')
  el('#ci-send').click()
  await vi.waitFor(() => expect(el('#ci-model').textContent).toBe('other'))
  expect(el('#ci-price').textContent).toBe('Цена неизвестна')
  expect(el('.ci-cost').textContent).toBe('Цена неизвестна')
  expect(CreateChatImage).toHaveBeenCalledOnce()
})

it('склоняет число вызовов в переходе из журнала за день', async () => {
  const calls = []
  const { win, el } = await setup({ Stats: async () => ({ calls, total: { calls: calls.length }, purposes: [], models: [] }) })
  el('[data-st="log"]').click()
  for (const [count, word] of [[1, 'вызов'], [2, 'вызова'], [5, 'вызовов'], [11, 'вызовов'], [14, 'вызовов'], [21, 'вызов'], [22, 'вызова']]) {
    while (calls.length < count) calls.push({ at: '2026-12-21T12:00:00Z', purpose: 'image', title: 'Кадр', model: 'm', firstMs: 0, tookMs: 20 })
    await win.openStats()
    if (!el('#st-card-day')) el('#st-body tr[data-i="0"]').click()
    expect(el('#st-card-day').textContent).toBe(count + ' ' + word + ' за день')
  }
})

it('не отправляет запрос по устаревшему ориентиру после сна окна', async () => {
  const CreateChatImage = vi.fn()
  const until = Date.now() + 60000
  const { win, el, type } = await setup({ ChatImageOffer: async () => ({ ...offer, estimateUSD: '0.04', estimateUntil: until }), CreateChatImage })
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Кадр')
  await vi.waitFor(() => expect(el('#ci-price').textContent).toBe('≈ $0,04'))
  win.Date.now = () => until
  el('#ci-send').click()
  expect(CreateChatImage).not.toHaveBeenCalled()
  expect(el('#ci-price').textContent).toBe('Цена неизвестна')
})

it('выбирает связку от модели, различает шлюзы и не отправляет запрос до подтверждения', async () => {
  let selected = 'a', model = 'same'
  const items = [
    { id: 'a', name: 'Студия', provider: 'ai-gateway.vercel.sh', models: ['one', 'same'] },
    { id: 'b', name: 'Второй', provider: 'openrouter.ai', models: ['same', 'two'] },
    { id: 'c', name: 'Отключён', provider: 'openrouter.ai', disabled: true, models: ['three'] },
  ]
  const SelectChatImage = vi.fn(async (id, m) => { selected = id; model = m })
  const CreateChatImage = vi.fn()
  const { win, el, type } = await setup({
    ChatImageProfiles: async () => ({ selected, model, items }),
    ChatImageOffer: async () => ({ ...offer, model, provider: items.find(p => p.id === selected).provider }),
    SelectChatImage, CreateChatImage,
  })
  win.HTMLDialogElement.prototype.showModal = function () { this.open = true }
  win.HTMLDialogElement.prototype.close = function () { this.open = false; this.dispatchEvent(new win.Event('close')) }
  el('#chat-image-mode').click()
  type('#ci-prompt', 'Фон')
  await vi.waitFor(() => expect(el('#ci-model').textContent).toBe('same'))
  el('#ci-model').click()
  const choice = el('#ci-choice')
  await vi.waitFor(() => expect(choice.options.length).toBeGreaterThan(0))
  expect([...choice.querySelectorAll('optgroup')].map(g => g.label)).toEqual(['Студия · Vercel', 'Второй · OpenRouter'])
  expect(choice.selectedIndex).toBe(1)
  choice.selectedIndex = 2
  choice.dispatchEvent(new win.Event('change'))
  expect(el('#ci-profile').value).toBe('b')
  expect(SelectChatImage).not.toHaveBeenCalled()
  el('#ci-select').click()
  await vi.waitFor(() => expect(el('#chat-provider').textContent).toBe('openrouter.ai'))
  expect(SelectChatImage).toHaveBeenCalledExactlyOnceWith('b', 'same')
  expect(el('#ci-prompt').value).toBe('Фон')
  expect(CreateChatImage).not.toHaveBeenCalled()
})

it('после отключения активного профиля предлагает модель без автоматической смены ключа', async () => {
  const items = [
    { id: 'a', name: 'Первый', provider: 'image.test', models: ['m'], disabled: true },
    { id: 'b', name: 'Другой', provider: 'other.test', models: ['m'] },
  ]
  const SelectChatImage = vi.fn()
  const { win, el } = await setup({
    ChatImageProfiles: async () => ({ selected: 'a', model: 'm', items }),
    ChatImageOffer: async () => ({}), SelectChatImage,
  })
  win.HTMLDialogElement.prototype.showModal = function () { this.open = true }
  el('#chat-image-mode').click()
  el('#ci-model').click()
  const choice = el('#ci-choice')
  await vi.waitFor(() => expect(choice.options.length).toBeGreaterThan(0))
  expect(choice.disabled).toBe(false)
  expect(choice.value).toBe('')
  expect(el('#ci-profile').value).toBe('a')
  expect(el('#ci-select').disabled).toBe(true)
  expect(SelectChatImage).not.toHaveBeenCalled()
  choice.value = 'm'
  choice.dispatchEvent(new win.Event('change'))
  expect(el('#ci-profile').value).toBe('b')
  expect(el('#ci-select').disabled).toBe(false)
  expect(SelectChatImage).not.toHaveBeenCalled()
})
