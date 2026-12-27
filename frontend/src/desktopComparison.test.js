import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

const task = { id: 1, group: 'Go', prompt: 'Условие <img src=x>', answer: 5 }
const dataset = { id: 'bench25', name: 'Встроенный', version: 1, tasks: [task] }
const models = ['A', 'B'].map(id => ({ id, model: id, name: id, connection: 'Шлюз', maxTokens: 1024 }))
const config = { dataset, models, requestLimit: 2 }
const result = modelId => ({ modelId, taskId: 1, state: 'completed', totalMs: 90, answer: '{"answer":"5"}' })
const verdict = modelId => ({ modelId, taskId: 1, group: 'Go', strict: false, mild: true, error: 'type' })
const metrics = modelId => ({ modelId, n: 1, strict: 0, mild: 1, valid: 1, costKnown: 0,
  input: 0, output: 0, inputKnown: 0, outputKnown: 0, timed: 1, medianMs: 90, p95Ms: 90, firstTimed: 0 })
const summary = models.map(m => metrics(m.id))
const archive = {
  run: { id: 'arc', archived: true, state: 'completed', config, results: models.map(m => result(m.id)) },
  report: { tasks: 1, commonTasks: 1, mismatchTasks: 1, models: summary, commonModels: summary, rows: models.map(m => verdict(m.id)) },
  references: { 1: '9007199254740993' },
}
function page(overrides = {}) {
  const calls = {
    BenchmarkHome: vi.fn(async () => ({ datasets: [dataset], models, runs: [], archive: 'archive', system: 'Системная инструкция Go' })),
    BenchmarkRun: vi.fn(async () => archive),
    BenchmarkPrepare: vi.fn(async () => ({ config, requests: 2, bytes: 100, upperPico: 15, token: 'preview' })),
    BenchmarkStart: vi.fn(async () => 'new-run'),
    BenchmarkExport: vi.fn(async () => '/tmp/report.csv'),
    ...overrides,
  }
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), calls)
  const el = selector => win.document.querySelector(selector)
  const change = (selector, value) => {
    const control = el(selector)
    control.value = value
    control.dispatchEvent(new win.Event('change', { bubbles: true }))
  }
  el('#st-t-comparison').click()
  return { el, calls, change }
}

it('открывает архив без статистики и запусков, фильтрует ответы и экспортирует без текстов', async () => {
  const { el, calls, change } = page()
  await vi.waitFor(() => expect(el('#cmp-view').hidden).toBe(false))
  expect(el('#st-t-comparison').getAttribute('aria-current')).toBe('page')
  expect(el('#cmp-state').textContent).toContain('2 из 2')
  expect(el('#cmp-best').textContent).toContain('Быстрее по медиане · A = B')
  expect(el('#cmp-rows img')).toBeNull()
  expect(el('#cmp-rows details pre').textContent).toBe(task.prompt)
  expect(el('#cmp-rows').textContent).toContain('9007199254740993')
  change('#cmp-model', 'A')
  change('#cmp-error-type', 'type')
  expect(el('#cmp-rows').children).toHaveLength(1)
  change('#cmp-grade', 'mild')
  expect(el('#cmp-count').textContent).toContain('0')
  change('#cmp-group', 'Go')
  el('#cmp-disputed').click()
  await vi.waitFor(() => expect(calls.BenchmarkRun).toHaveBeenLastCalledWith('archive', { group: 'Go', excludeDisputed: true }))
  el('[data-export="csv"]').click()
  expect(calls.BenchmarkExport).toHaveBeenCalledWith('archive', { group: 'Go', excludeDisputed: true }, 'csv', false)
  expect(calls.BenchmarkPrepare).not.toHaveBeenCalled()
  expect(calls.BenchmarkStart).not.toHaveBeenCalled()
})

it('обновляет каталог и отчет, сохраняя выбранный лимит, показывает подсказки к метрикам', async () => {
  const { el, calls } = page({
    BenchmarkRun: vi.fn(async () => ({ ...archive, run: { ...archive.run, config: { ...config, stream: true } } })),
  })
  await vi.waitFor(() => expect(el('#cmp-view').hidden).toBe(false))
  expect(el('#cmp-run').closest('label').firstChild.textContent.trim()).toBe('Отчет')
  expect(el('[data-tip="Медиана / P95"]').dataset.tipB).toContain('95%')
  expect(el('#cmp-summary').textContent).not.toContain('Первый фрагмент')
  expect(el('#cmp-rows').textContent).not.toContain('Первый фрагмент')
  el('#cmp-new').click()
  el('#cmp-models input[value="A"]').click()
  el('#cmp-models input[value="B"]').click()
  el('#cmp-limit').value = '1'
  el('#cmp-refresh').click()
  await vi.waitFor(() => expect(calls.BenchmarkRun).toHaveBeenCalledTimes(2))
  expect(calls.BenchmarkHome).toHaveBeenCalledTimes(2)
  expect(el('#cmp-limit').value).toBe('1')
  expect(el('#cmp-error').textContent).toBe('')
})

it('запускает только подтверждённый предпросмотр и отменяет его по изменению бюджета', async () => {
  const { el, calls } = page()
  await vi.waitFor(() => expect(el('#cmp-view').hidden).toBe(false))
  el('#cmp-new').click()
  el('#cmp-models input[value="A"]').click()
  el('#cmp-models input[value="B"]').click()
  el('#cmp-prepare').click()
  await vi.waitFor(() => expect(el('#cmp-start').hidden).toBe(false))
  expect(calls.BenchmarkPrepare.mock.calls[0][0]).toMatchObject({ datasetId: 'bench25', version: 1, budget: '1', requestLimit: 2 })
  expect(el('#cmp-plan').textContent).toContain('Системная инструкция Go')
  expect(calls.BenchmarkStart).not.toHaveBeenCalled()
  el('#cmp-cancel').click()
  expect(el('#cmp-start').hidden).toBe(true)
  el('#cmp-cap').click()
  el('#cmp-prepare').click()
  await vi.waitFor(() => expect(el('#cmp-start').hidden).toBe(false))
  expect(calls.BenchmarkPrepare.mock.calls[1][0].budget).toBe('')
  el('#cmp-cap').click()
  expect(el('#cmp-start').hidden).toBe(true)
  el('#cmp-prepare').click()
  await vi.waitFor(() => expect(el('#cmp-start').hidden).toBe(false))
  el('#cmp-start').click()
  expect(calls.BenchmarkStart).toHaveBeenCalledExactlyOnceWith('preview')
  await vi.waitFor(() => expect(calls.BenchmarkRun).toHaveBeenLastCalledWith('new-run', { group: '', excludeDisputed: false }))
})

it('импортирует, проверяет и сохраняет точный JSON, игнорирует отмену диалога и переоткрывает версию', async () => {
  const source = '{"name":"Локальный","tasks":[{"id":1,"group":"Go","prompt":"Текст","answer":9007199254740993}]}'
  const save = vi.fn(async () => ({ ...dataset, id: 'local', name: 'Локальный', version: 2 }))
  const { el, calls, change } = page({
    BenchmarkOpenDataset: vi.fn().mockResolvedValueOnce('').mockResolvedValueOnce(source),
    BenchmarkCheckDataset: vi.fn(async () => {}),
    BenchmarkDatasetSource: vi.fn(async () => source),
    BenchmarkSaveDataset: save,
  })
  await vi.waitFor(() => expect(el('#cmp-view').hidden).toBe(false))
  el('#cmp-new').click()
  el('#cmp-import').click()
  await vi.waitFor(() => expect(el('#cmp-import').disabled).toBe(false))
  expect(el('#cmp-editor').hidden).toBe(true)
  el('#cmp-import').click()
  await vi.waitFor(() => expect(el('#cmp-json').value).toBe(source))
  el('#cmp-parse').click()
  await vi.waitFor(() => expect(el('#cmp-prompt').textContent).toBe('Текст'))
  expect(calls.BenchmarkCheckDataset).toHaveBeenCalledWith(source)
  el('#cmp-save').click()
  await vi.waitFor(() => expect(el('#cmp-dataset').selectedOptions[0].textContent).toContain('Локальный · v2'))
  expect(save).toHaveBeenCalledWith(source, '')
  change('#cmp-dataset', '0')
  change('#cmp-dataset', '1')
  el('#cmp-edit').click()
  await vi.waitFor(() => expect(el('#cmp-editor').hidden).toBe(false))
  expect(calls.BenchmarkDatasetSource).toHaveBeenCalledWith('local', 2)
  expect(el('#cmp-json').value).toBe(source)
})

it('останавливает и продолжает сохранённый прогон по нажатию', async () => {
  const running = { ...archive, active: true, run: { ...archive.run, archived: false, state: 'running',
    results: [{ ...result('A'), state: 'unknown' }, { ...result('B'), state: 'pending' }] } }
  const paused = { ...running, active: false, run: { ...running.run, state: 'paused' } }
  const { el, calls } = page({
    BenchmarkRun: vi.fn().mockResolvedValueOnce(running).mockResolvedValueOnce(paused).mockResolvedValue(running),
    BenchmarkStop: vi.fn(async () => {}),
    BenchmarkResume: vi.fn(async () => {}),
  })
  await vi.waitFor(() => expect(el('#cmp-stop').hidden).toBe(false))
  expect(el('#cmp-state').textContent).toContain('Исход неизвестен · 1')
  el('#cmp-stop').click()
  await vi.waitFor(() => expect(el('#cmp-resume').hidden).toBe(false))
  expect(calls.BenchmarkStop).toHaveBeenCalledExactlyOnceWith('archive')
  expect(calls.BenchmarkResume).not.toHaveBeenCalled()
  el('#cmp-resume').click()
  await vi.waitFor(() => expect(el('#cmp-stop').hidden).toBe(false))
  expect(calls.BenchmarkResume).toHaveBeenCalledExactlyOnceWith('archive')
})

it('отбрасывает запоздалый предпросмотр после правки и показывает ошибку до запуска', async () => {
  const pending = Promise.withResolvers()
  const { el, calls } = page({ BenchmarkPrepare: vi.fn(() => pending.promise) })
  await vi.waitFor(() => expect(el('#cmp-view').hidden).toBe(false))
  el('#cmp-new').click()
  el('#cmp-prepare').click()
  await vi.waitFor(() => expect(el('#cmp-error').textContent).toContain('от двух до пяти'))
  expect(calls.BenchmarkPrepare).not.toHaveBeenCalled()
  el('#cmp-models input[value="A"]').click()
  el('#cmp-models input[value="B"]').click()
  el('#cmp-prepare').click()
  expect(calls.BenchmarkPrepare).toHaveBeenCalledTimes(1)
  el('#cmp-stream').click()
  pending.resolve({ config, requests: 2, token: 'expired' })
  await vi.waitFor(() => expect(el('#cmp-prepare').disabled).toBe(false))
  expect(el('#cmp-start').hidden).toBe(true)
  expect(calls.BenchmarkStart).not.toHaveBeenCalled()
})

it('игнорирует устаревший ответ фильтра и сохраняет фокус, выбор и открытое задание', async () => {
  const pending = Promise.withResolvers()
  const { el, change, calls } = page({
    BenchmarkRun: vi.fn().mockResolvedValueOnce(archive).mockReturnValueOnce(pending.promise).mockResolvedValue(archive),
  })
  await vi.waitFor(() => expect(el('#cmp-view').hidden).toBe(false))
  const model = el('#cmp-model')
  change('#cmp-model', 'B')
  const details = el('#cmp-rows details')
  details.open = true
  el('#stats-view').hidden = false
  model.focus()
  expect(model.ownerDocument.activeElement.id).toBe('cmp-model')
  change('#cmp-group', 'Go')
  change('#cmp-group', '')
  await vi.waitFor(() => expect(calls.BenchmarkRun).toHaveBeenCalledTimes(3))
  pending.resolve({ ...archive, report: { ...archive.report, tasks: 0, rows: [] } })
  await pending.promise
  expect(el('#cmp-model')).toBe(model)
  expect(model.ownerDocument.activeElement.id).toBe('cmp-model')
  expect(model.value).toBe('B')
  expect(el('#cmp-rows details').open).toBe(true)
  expect(el('#cmp-rows details').textContent).toContain('{"answer":"5"}')
  expect(el('#cmp-summary').textContent).not.toContain('undefined')
})
