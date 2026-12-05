const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;

async function exercise(browser, width, theme) {
  const page = await browser.newPage({
    viewport: { width, height: 780 }, colorScheme: theme, reducedMotion: 'reduce',
  });
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  try {
    await page.addInitScript(() => {
      const chat = {
        id: 'test-chat', title: 'Рабочий вопрос',
        messages: [{ role: 'user', text: 'Как проверить работу?' }, { role: 'assistant', text: '**Готовый ответ.**' }],
      };
      const folder = { id: 'notes', name: 'Заметки', path: '/example/Справочник пользователя' };
      const fixture = window.noteFixture = { folder: false, fails: true, saves: [], opened: [], refreshes: 0 };
      window.go = { main: { App: {
        AppVersion: async () => 'v0.49.0', UpdateState: async () => ({}),
        Tabs: async () => [], Modules: async () => [{ id: 'chat', enabled: true }], Accents: async () => ({ off: [] }),
        Sources: async () => ({ sources: [], exclude: [] }), ServerStates: async () => [],
        IndexStatus: async () => ({ indexed: 0, skipped: 0 }), Connections: async () => [],
        Ask: async () => chat, Chats: async () => [chat], Chat: async () => chat, ChatDraft: async () => '',
        ChatSettings: async () => ({}), ChatModels: async () => ({}), Portrait: async () => ({}),
        ChatNoteFolders: async () => fixture.folder ? [folder] : [],
        SaveChatNote: async (...args) => {
          await new Promise(resolve => setTimeout(resolve, 50));
          fixture.saves.push(args);
          if (fixture.fails) throw new Error('Папка недоступна');
          return folder.path + '/' + args[1] + '.md';
        },
        Open: async path => { fixture.opened.push(path); },
        ChatNoteIndex: async () => fixture.refreshes ? { status: 'ready' } : { status: 'failed', error: 'Ошибка индекса' },
        RefreshChatNoteIndex: async () => { fixture.refreshes++; },
      } } };
    });
    await page.route('**/*', async route => {
      const url = new URL(route.request().url());
      if (!url.href.startsWith(site)) return route.abort();
      if (url.pathname === '/api/files/search') return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [] } });
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
      return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
    });
    await page.goto(site);
    await page.locator('button[data-tab="module:chat"]:visible').first().click();
    await page.locator('[data-chat="test-chat"]').click();
    const opener = page.getByRole('button', { name: 'Сохранить как заметку', exact: true });
    await expect(opener).toHaveCount(1);
    await opener.focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'Заметка из ответа' });
    const title = dialog.getByLabel('Заголовок', { exact: true });
    const body = dialog.getByLabel('Текст заметки');
    const save = dialog.getByRole('button', { name: 'Сохранить заметку', exact: true });
    await expect(body).toHaveValue('**Готовый ответ.**');
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(opener).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(save).toBeDisabled();
    await title.fill('Мой заголовок');
    await body.fill('Мой отредактированный текст.');
    await dialog.getByRole('button', { name: 'Подключить папку' }).click();
    await page.evaluate(() => { window.noteFixture.folder = true; });
    await page.locator('#close-settings').click();
    await expect(dialog).toBeVisible();
    await expect(title).toHaveValue('Мой заголовок');
    await expect(body).toHaveValue('Мой отредактированный текст.');
    await expect(dialog.getByText('/example/Справочник пользователя')).toBeVisible();
    assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth));
    if (output) await page.screenshot({ path: join(output, `chat-note-${width}-${theme}.png`) });

    await save.click();
    await expect(dialog.getByRole('alert')).toHaveText('Папка недоступна');
    await expect(body).toHaveValue('Мой отредактированный текст.');
    await page.evaluate(() => { window.noteFixture.fails = false; });
    await dialog.locator('form').evaluate(form => { form.requestSubmit(); form.requestSubmit(); });
    await expect(dialog.getByText('Заметка сохранена')).toBeVisible();
    await dialog.getByRole('button', { name: 'Открыть заметку' }).click();
    await expect(dialog.getByText('Ошибка индекса')).toBeVisible();
    await dialog.getByRole('button', { name: 'Повторить обновление поиска' }).click();
    await dialog.getByRole('button', { name: 'Найти по заголовку' }).click();
    await expect(page.locator('#q')).toHaveValue('Мой заголовок');

    const result = await page.evaluate(() => window.noteFixture);
    assert.deepEqual(result.saves, Array(2).fill(['notes', 'Мой заголовок', 'Мой отредактированный текст.']));
    assert.deepEqual(result.opened, ['/example/Справочник пользователя/Мой заголовок.md']);
    assert.deepEqual(errors, []);
    console.log(`${width}px ${theme}: keyboard, draft, save, open, search retry — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  if (output) mkdirSync(output, { recursive: true });
  for (const [width, theme] of [[390, 'light'], [1280, 'dark']]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try { await exercise(browser, width, theme); } finally { await browser.close(); }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
