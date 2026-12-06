const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });

async function exercise(browser, width, windows, theme) {
  const page = await browser.newPage({
    viewport: { width, height: 820 }, colorScheme: theme, reducedMotion: 'reduce',
    userAgent: windows ? 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chromium' : undefined,
  });
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  const base = windows ? 'C:\\Users\\Example\\AppData\\Roaming\\DVK' : '/Users/example/Library/Application Support/DVK';
  const sep = windows ? '\\' : '/';
  const rows = [
    { id: 'chats', name: 'История чатов', bytes: 78000, files: 14, path: `${base}${sep}chats`, openMode: 'folder', loses: 'История будет удалена.' },
    { id: 'prices', name: 'Кэш цен моделей', bytes: windows ? 0 : 25000, files: windows ? 0 : 1, path: `${base}${sep}prices.json`, openMode: windows ? 'parent' : 'file' },
    { id: 'usage', name: 'Журнал вызовов модели', bytes: 0, files: 0, path: `${base}${sep}usage.jsonl`, openMode: 'parent' },
    { id: 'profile', name: 'Профиль браузера', bytes: 0, files: 0, path: `${base}${sep}${'ДлинноеИмяПапки'.repeat(6)}${sep}profile`, openMode: '', danger: true },
  ].map(row => ({ danger: false, loses: 'Данные этого пункта будут удалены.', ...row }));
  try {
    await page.addInitScript(({ rows }) => {
      window.storageOps = { opened: [], cleared: [] };
      window.go = { main: { App: {
        Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [], Modules: async () => [],
        Accents: async () => ({ off: [] }), IndexStatus: async () => ({ indexed: 0, skipped: 0 }),
        UpdateState: async () => ({}), ServerStates: async () => [],
        StorageItems: async () => rows,
        StorageOpen: async id => {
          window.storageOps.opened.push(id);
          if (id === 'usage') throw new Error('Папка стала недоступна');
        },
        StorageClear: async id => { window.storageOps.cleared.push(id); },
      } } };
    }, { rows });
    await page.route('**/*', async route => {
      const url = new URL(route.request().url());
      if (!url.href.startsWith(site)) return route.abort();
      if (url.pathname === '/api/files/search') return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [] } });
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
      return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
    });
    await page.goto(site);
    await page.locator('#open-prefs').click();
    await page.getByRole('button', { name: 'Хранилище', exact: true }).click();

    const help = page.getByRole('button', { name: 'Как открыть расположение' });
    await help.focus();
    await page.keyboard.press('Enter');
    const guide = page.getByRole('dialog', { name: 'Расположение данных DVK' });
    await expect(guide).toContainText('Показать файл');
    await expect(guide).toContainText('Открыть папку');
    await expect(guide.getByRole('button', { name: 'Закрыть справку' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(guide).toHaveCount(0);
    await expect(help).toBeFocused();

    const list = page.locator('#storage-list');
    const row = id => list.locator('li').filter({ has: page.locator(`[data-st-open="${id}"]`) });
    for (const item of rows) await expect(row(item.id).locator('.storage-path')).toHaveText(item.path);
    await expect(row('usage')).toContainText('Данных по этому пути пока нет');
    await expect(row('profile')).toContainText('Расположение пока недоступно');
    await expect(row('profile').locator('[data-st-open]')).toBeDisabled();
    await expect(row('usage').getByRole('button', { name: 'Очистить…' })).toBeDisabled();

    assert.ok(await page.locator('.settings-main').evaluate(el => el.scrollWidth <= el.clientWidth));
    for (const item of rows) {
      const path = row(item.id).locator('.storage-path');
      assert.ok(await path.evaluate(el => el.scrollWidth <= el.clientWidth));
    }
    if (output) await page.screenshot({ path: join(output, `storage-locations-${width}-${theme}.png`) });

    const openChats = row('chats').getByRole('button', { name: /Открыть папку.*История чатов/ });
    await openChats.focus();
    await expect(openChats).toBeFocused();
    await page.keyboard.press('Enter');
    if (windows) {
      await expect(row('prices')).toContainText('Кэш цен ещё не создан');
      await row('prices').getByRole('button', { name: /Открыть папку кэша.*Кэш цен/ }).click();
    } else {
      await row('prices').getByRole('button', { name: /Показать файл.*Кэш цен/ }).click();
    }
    const openUsage = row('usage').getByRole('button', { name: /Открыть папку.*Журнал вызовов/ });
    await openUsage.click();
    await expect(page.locator('#settings-error')).toContainText('Папка стала недоступна');
    await expect(openUsage).toBeEnabled();

    await row('chats').getByRole('button', { name: 'Очистить…' }).click();
    await row('chats').getByRole('button', { name: 'Отмена' }).click();
    assert.deepEqual(await page.evaluate(() => window.storageOps), { opened: ['chats', 'prices', 'usage'], cleared: [] });
    assert.deepEqual(errors, []);
    console.log(`${width}px ${windows ? 'Windows' : 'macOS'} ${theme}: paths, file-manager actions and unavailable states — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  for (const [width, windows, theme] of [[390, true, 'light'], [1280, false, 'dark']]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try { await exercise(browser, width, windows, theme); } finally { await browser.close(); }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
