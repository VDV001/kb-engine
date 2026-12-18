import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

it('keeps the access list when a mode or environment has no matches', async () => {
  const account = { id: 'a', product: 'DVK', env: 'test', envName: 'Тест', login: 'demo', role: 'QA' }
  const win = openDesktopPage(async () => Response.json({ indexed: 1, skipped: 0, hits: [] }), {
    AccessOpen: async () => {},
    AccessList: async () => [account, { ...account, id: 'k', kind: 'key' }],
    MachineList: async () => [{ id: 'm', name: 'Demo', env: 'test', envName: 'Тест', host: 'test.invalid', user: 'demo', port: 22, auth: 'key', command: 'demo', projects: [] }],
  })
  win.matchMedia = () => ({ matches: true })
  win.acRender()
  await win.acOpen()
  const view = win.document.querySelector('#ac-body')
  for (let el = view; el; el = el.parentElement) el.hidden = false
  async function click(selector) {
    view.querySelector(selector).click()
    await Promise.resolve()
  }
  for (const mode of ['acc', 'key', 'mach']) {
    await click(`[data-ac="mode"][data-mode="${mode}"]`)
    expect(win.document.activeElement.dataset.mode).toBe(mode)
    await click('[data-ac="env"][data-env="test"]')
    expect(view.querySelectorAll('.ac-list .ac-acc')).toHaveLength(1)
    await click('[data-ac="env"][data-env="prod"]')
    expect(view.querySelector('.ac-list')).not.toBeNull()
    expect(view.querySelector('.ac-acc')).toBeNull()
    expect(view.querySelector('.ac-card h3')).toBeNull()
    expect(win.document.activeElement.dataset.env).toBe('prod')
    await click('.ac-list [data-ac="reset-env"]')
    expect(win.document.activeElement.dataset.env).toBe('')
    expect(view.querySelectorAll('.ac-list .ac-acc')).toHaveLength(1)
  }
})

it('ignores a late response from a previous access search', async () => {
  const slow = Promise.withResolvers()
  const win = openDesktopPage(async () => Response.json({ indexed: 1, skipped: 0, hits: [] }), {
    AccessOpen: async () => {},
    AccessList: q => q === 'old' ? slow.promise : Promise.resolve([]),
    MachineList: async () => [],
  })
  win.matchMedia = () => ({ matches: true })
  win.acRender()
  await win.acOpen()
  const input = win.document.querySelector('#ac-q')
  input.value = 'old'
  input.dispatchEvent(new win.Event('input', { bubbles: true }))
  const first = win.acLoad()
  input.value = 'new'
  input.dispatchEvent(new win.Event('input', { bubbles: true }))
  await win.acLoad()
  slow.resolve([{ id: 'secret', product: 'Stale', env: 'prod', envName: 'Прод', login: 'demo', role: 'QA' }])
  await first
  win.acRender()
  expect(win.document.querySelector('#ac-q').value).toBe('new')
  expect(win.document.querySelector('#ac-body').textContent).not.toContain('Stale')
})

it('distinguishes a failed load from an empty list and retries without exposing errors', async () => {
  const api = { AccessOpen: async () => {}, MachineList: async () => [] }
  const win = openDesktopPage(async () => Response.json({ indexed: 1, skipped: 0, hits: [] }), api)
  win.matchMedia = () => ({ matches: true })
  win.acRender()
  await win.acOpen()
  win.showModule('access')
  await vi.waitFor(() => expect(win.document.querySelector('#toast').dataset.tone).toBe('bad'))
  const view = win.document.querySelector('#access-view')
  const failure = () => view.querySelector('.ac-grid [role="alert"]')
  expect(failure()?.textContent).toContain('Не удалось загрузить учетные записи')
  expect(view.textContent).not.toMatch(/AccessList|not a function|Список пока пуст/)
  expect(win.document.querySelector('#toast').textContent).not.toContain('AccessList')
  win.go.main.App.AccessList = async () => { throw new Error('private-detail') }
  await win.acLoad()
  win.acRender()
  expect(failure().textContent).toContain('Повторить')
  expect(view.textContent).not.toContain('private-detail')
  win.go.main.App.AccessList = async () => []
  win.go.main.App.MachineList = async () => { throw new Error('private-detail') }
  failure().querySelector('button').click()
  await vi.waitFor(() => expect(failure()).toBeNull())
  expect(view.textContent).toContain('Список пока пуст')
  expect(win.document.querySelector('#toast').textContent).toContain('Список загружен')
  view.querySelector('[data-mode="mach"]').click()
  expect(failure().textContent).toContain('Не удалось загрузить список машин')
  expect(view.textContent).not.toContain('private-detail')
})
