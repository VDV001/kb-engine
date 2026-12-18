import { expect, it, vi } from 'vitest'
import { openDesktopPage } from './desktopTestPage.js'

it('reviews an external revision locally, keeps drafts on failure and submits once', async () => {
  const versions = [
    { path: '/test/Offer_2026_12_10.docx', date: '10.12.2026', size: 130, note: 'Первая версия' },
    { path: '/test/Offer_2026_12_11.docx', date: '11.12.2026', size: 143, note: 'Добавлена доставка', review: 'pair' },
  ]
  const save = vi.fn().mockRejectedValueOnce(new Error('private-error')).mockResolvedValueOnce(undefined)
  const describe = vi.fn()
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), {
    Versions: async () => [{ name: 'Предложение', versions }],
    VersionConfirmExternal: save,
    VersionDescribe: describe,
  })
  Object.assign(win.HTMLDialogElement.prototype, {
    showModal() { this.open = true },
    close() { this.open = false; this.dispatchEvent(new win.Event("close")) },
  })
  const find = selector => win.document.querySelector(selector)
  await new Promise(resolve => win.setTimeout(resolve, 0))
  win.setCurrentTab('artifacts')
  win.render()
  await vi.waitFor(() => expect(find('[data-act=review]')).toBeTruthy())
  find('[data-act=review]').click()
  expect(find('#ver-changes').value).toBe(versions[1].note)
  find('#ver-review button[type=button]').click()
  await vi.waitFor(() => expect(find('#ver-review')).toBeNull())
  expect(save).not.toHaveBeenCalled()
  find('[data-act=review]').click()
  find('#ver-changes').value = 'Изменен срок'
  const form = find('#ver-review form')
  form.requestSubmit()
  await vi.waitFor(() => expect(find('#ver-review [role=alert]').hidden).toBe(false))
  expect(form.textContent).not.toContain('private-error')
  expect(find('#ver-changes').value).toBe('Изменен срок')
  form.requestSubmit()
  form.requestSubmit()
  await vi.waitFor(() => expect(find('#ver-review')).toBeNull())
  expect(save).toHaveBeenCalledTimes(2)
  expect(save).toHaveBeenLastCalledWith(versions[1].path, 'pair', 'Предложение', 'Изменен срок')
  expect(describe).not.toHaveBeenCalled()
})

it('keeps the first render in charge if focus returns during a slow scan', async () => {
  const wait = Promise.withResolvers()
  const read = vi.fn(() => wait.promise)
  const win = openDesktopPage(async () => Response.json({ hits: [], indexed: 0, skipped: 0 }), { Versions: read })
  await new Promise(resolve => win.setTimeout(resolve, 0))
  win.setCurrentTab('artifacts')
  win.render()
  await vi.waitFor(() => expect(read).toHaveBeenCalledTimes(1))
  const refresh = win.checkVersions()
  wait.resolve([])
  await refresh
  expect(read).toHaveBeenCalledTimes(1)
  await vi.waitFor(() => expect(win.document.querySelector('#ver-list').textContent).toContain('несколькими версиями нет'))
})
