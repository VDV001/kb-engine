const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;

async function checkPaneDrag(page) {
  const grip = page.locator('#chat-grip-l');
  const moveToGrip = async () => {
    const { x, y, width, height } = await grip.boundingBox();
    await page.mouse.move(x + width / 2, y + height / 2);
  };
  await moveToGrip();
  await page.mouse.down();
  await page.mouse.up();
  for (const endEvent of ['pointercancel', 'lostpointercapture']) {
    await grip.evaluate(el => el.addEventListener('pointerdown', event => {
      window.noteFixture.dragPointer = event.pointerId;
    }, { once: true }));
    await moveToGrip();
    await page.mouse.down();
    const pointerId = await page.evaluate(() => window.noteFixture.dragPointer);
    await grip.evaluate((el, event) => el.dispatchEvent(new PointerEvent(event.type, { pointerId: event.pointerId })), {
      type: endEvent, pointerId,
    });
    await expect(page.locator('#chat-view')).not.toHaveClass(/\bdragging\b/);
    await page.mouse.up();
  }
  assert.equal(await page.evaluate(() => window.noteFixture.paneSaves), 3, 'each finished or interrupted drag saves once');
}

async function checkConstrainedPaneResize(page) {
  const left = page.locator('#chat-side');
  const right = page.locator('#chat-docs-pane');
  const center = page.locator('.chat-main');
  const leftGrip = page.locator('#chat-grip-l');
  const rightGrip = page.locator('#chat-grip-r');
  const width = pane => pane.evaluate(el => Math.round(el.getBoundingClientRect().width));
  const desired = () => page.evaluate(() => JSON.parse(localStorage.getItem('chat-panes')));
  const initialLeft = await width(left), initialRight = await width(right);

  const grip = await leftGrip.boundingBox();
  assert.ok(grip);
  const x = grip.x + grip.width / 2, y = grip.y + 40;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + 60, y, { steps: 4 });
  await page.mouse.up();
  await expect.poll(() => width(left)).toBeGreaterThan(initialLeft + 30);
  await expect.poll(() => width(right)).toBeLessThan(initialRight);
  await expect.poll(() => center.evaluate(el => el.clientWidth)).toBeGreaterThanOrEqual(320);
  assert.equal((await desired()).r.w, 520, 'the original width of the neighboring pane is preserved');

  const narrowRight = await width(right);
  await rightGrip.focus();
  await page.keyboard.press('ArrowLeft');
  await expect.poll(() => width(right)).toBeGreaterThan(narrowRight);
  await expect.poll(() => center.evaluate(el => el.clientWidth)).toBeGreaterThanOrEqual(320);
  const saved = await desired();

  await page.setViewportSize({ width: 1440, height: 780 });
  await expect.poll(() => width(left)).toBe(saved.l.w);
  await expect.poll(() => width(right)).toBe(saved.r.w);
  await page.setViewportSize({ width: 760, height: 780 });
  await expect(leftGrip).toBeHidden();
  await expect(rightGrip).toBeHidden();
  await expect.poll(() => width(center)).toBe(await width(left));
  await page.setViewportSize({ width: 960, height: 780 });
  assert.deepEqual(await desired(), saved);
  console.log('960px: mouse and keyboard resize the visible panes, wide widths survive compact layout — OK');
}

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
      localStorage.setItem('chat-panes', JSON.stringify({ l: { w: 440 }, r: { w: 520 } }));
      const fixture = window.noteFixture = { folder: false, fails: true, saves: [], opened: [], refreshes: 0, paneSaves: 0 };
      const write = Storage.prototype.setItem;
      Storage.prototype.setItem = function (key, value) {
        if (this === localStorage && key === 'chat-panes') fixture.paneSaves++;
        return write.call(this, key, value);
      };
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
        Open: path => {
          fixture.opened.push(path);
          if (fixture.delayOpen) return new Promise((_, reject) => { fixture.rejectOpen = reject; });
          if (fixture.openError) return Promise.reject(new Error(fixture.openError));
          return Promise.resolve();
        },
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
    if (width === 960) await checkConstrainedPaneResize(page);
    if (width === 1280) await checkPaneDrag(page);
    await expect.poll(() => page.locator('.chat-main').evaluate(el => el.clientWidth)).toBeGreaterThanOrEqual(300);
    await page.locator('[data-chat="test-chat"]').click();
    const opener = page.getByRole('button', { name: 'Сохранить как заметку', exact: true });
    await expect(opener).toHaveCount(1);
    const showDocs = page.getByRole('button', { name: 'Показать или скрыть документы чата' });
    await showDocs.click();
    await expect(showDocs).toHaveAttribute('aria-pressed', 'false');
    await expect(page.locator('#chat-docs-pane')).toHaveAttribute('inert', '');
    await showDocs.click();
    await expect(showDocs).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#chat-docs-pane')).not.toHaveAttribute('inert', '');
    if (output) await page.screenshot({ path: join(output, `chat-layout-${width}-${theme}.png`) });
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
    const openNote = dialog.getByRole('button', { name: 'Открыть заметку' });
    const alert = dialog.locator('[role="alert"]');
    await page.evaluate(() => { window.noteFixture.openError = 'Файл недоступен'; });
    await openNote.click();
    await expect(alert).toHaveText('Не удалось открыть заметку. Файл недоступен');
    await page.evaluate(() => { window.noteFixture.openError = ''; });
    await openNote.click();
    await expect(alert).toBeHidden();
    await page.evaluate(() => { window.noteFixture.delayOpen = true; });
    await openNote.click();
    await expect.poll(() => page.evaluate(() => typeof window.noteFixture.rejectOpen)).toBe('function');
    await expect(dialog.getByText('Ошибка индекса')).toBeVisible();
    await dialog.getByRole('button', { name: 'Повторить обновление поиска' }).click();
    await dialog.getByRole('button', { name: 'Найти по заголовку' }).click();
    await expect(page.locator('#q')).toHaveValue('Мой заголовок');
    await page.locator('button[data-tab="module:chat"]:visible').first().click();
    await opener.click();
    await expect(save).toBeEnabled();
    await title.fill('Другой черновик');
    await page.evaluate(async () => {
      window.noteFixture.rejectOpen(new Error('Старая ошибка открытия'));
      await Promise.resolve();
    });
    await expect(alert).toBeHidden({ timeout: 1000 });
    await expect(title).toHaveValue('Другой черновик');

    const result = await page.evaluate(() => window.noteFixture);
    assert.deepEqual(result.saves, Array(2).fill(['notes', 'Мой заголовок', 'Мой отредактированный текст.']));
    assert.deepEqual(result.opened, Array(3).fill('/example/Справочник пользователя/Мой заголовок.md'));
    assert.deepEqual(errors, []);
    console.log(`${width}px ${theme}: keyboard, draft, save, open errors and search retry — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  if (output) mkdirSync(output, { recursive: true });
  for (const [width, theme] of [[390, 'light'], [760, 'light'], [960, 'light'], [1280, 'dark']]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try { await exercise(browser, width, theme); } finally { await browser.close(); }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
