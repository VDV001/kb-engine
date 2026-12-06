const assert = require('node:assert/strict');
const { mkdirSync, existsSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const desktop = resolve(__dirname, '../../desktop/frontend');
const dist = resolve(__dirname, '../dist');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });
const summary = {
  expenseCount: 0, expenses: '0.00', incomeCount: 0, income: '0.00', net: '0.00',
  byCategory: [], byAccount: [], byPlace: [], bySource: [], incomeBySource: [],
  bySubcategory: [], byMonth: [], byDay: [],
};

async function exercise(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 820 }, reducedMotion: 'reduce' });
  page.setDefaultTimeout(8000);
  const errors = [];
  const transactions = [];
  let staleRead = false;
  page.on('pageerror', error => errors.push(error.message));
  await page.addInitScript(() => {
    const source = { id: 'remote', kind: 'server', name: 'Подключенный сервер', url: 'https://source.test', enabled: true };
    const initial = [{ id: 'help', enabled: true }, { id: 'finances', enabled: false, server: '' }];
    const read = () => JSON.parse(sessionStorage.getItem('modules') || JSON.stringify(initial));
    const save = patch => sessionStorage.setItem('modules', JSON.stringify(read().map(item => item.id === 'finances' ? { ...item, ...patch } : item)));
    window.finCalls = { start: 0, ensure: 0, folder: 0 };
    window.go = { main: { App: {
      Sources: async () => ({ sources: [source], exclude: [] }),
      Tabs: async () => [], Modules: async () => read(),
      Accents: async () => JSON.parse(sessionStorage.getItem('accents') || '{"off":[]}'),
      SetAccents: async v => sessionStorage.setItem('accents', JSON.stringify(v)),
      UpdateState: async () => ({}), IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }),
      ServerStates: async () => [],
      UseLocalFinances: async () => {
        window.finCalls.start++;
        if (window.finCalls.start === 1) throw new Error('synthetic startup failure');
        save({ enabled: true, server: '@local-finances' });
      },
      EnsureLocalFinances: async () => { window.finCalls.ensure++; },
      LocalFinancesFolder: async () => '/Users/example/DVK-Финансы/data/users/personal/fin',
      OpenLocalFinancesFolder: async () => { window.finCalls.folder++; },
      SetModuleServer: async (id, server) => { if (id === 'finances') save({ server }); },
    } } };
  });
  await page.route('**/*', async route => {
    const url = new URL(route.request().url());
    if (!url.href.startsWith(site)) return route.abort();
    const path = url.pathname;
    if (path === '/api/files/search') return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [] } });
    if (path === '/app/api/finances/transactions') {
      const row = route.request().postDataJSON();
      if (row.kind === 'expense') {
        assert.equal(row.amount, '350,75');
        assert.equal(row.currency, 'RUB');
        assert.equal(row.category, 'Еда');
        assert.equal(row.subcategory, 'Супермаркет');
        assert.equal(row.place, 'Магазин');
      } else {
        assert.equal(row.kind, 'income');
        assert.equal(row.amount, '19.99');
        assert.equal(row.currency, 'EUR');
        assert.equal(row.source, 'Работа → Премия');
        assert.equal(row.category, undefined);
        assert.equal(row.account, undefined);
      }
      const transaction = { ...row, id: `synthetic-${transactions.length}`, amount: row.amount.replace(',', '.') };
      transactions.push(transaction);
      if (transactions.length === 1) staleRead = true;
      return route.fulfill({ status: 201, json: transaction });
    }
    if (path === '/app/api/finances' && staleRead) {
      staleRead = false;
      return route.fulfill({ json: { accounts: [], transactions: [] } });
    }
    if (path.startsWith('/app/api/')) {
      const fixtures = {
        '/app/api/stats': { total: 0 }, '/app/api/entries': [], '/app/api/audits': {},
        '/app/api/duplicates': [], '/app/api/capabilities': [],
        '/app/api/finances': { accounts: [], transactions }, '/app/api/finances/summary': summary,
        '/app/api/engine': { sources: [{ flag: 'ledger', connected: true }] },
      };
      return route.fulfill({ json: fixtures[path] || {} });
    }
    if (path.startsWith('/api/')) return route.fulfill({ json: {} });
    if (path.startsWith('/app/')) {
      const file = join(dist, path === '/app/' ? 'index.html' : path.slice('/app/'.length));
      assert.ok(existsSync(file), `build frontend before running Playwright: ${file}`);
      return route.fulfill({ path: file });
    }
    return route.fulfill({ path: join(desktop, path === '/' ? 'index.html' : path) });
  });
  const settings = page.getByRole('button', { name: 'Настройки', exact: true });
  const openPrefs = async () => {
    await settings.click();
    await page.getByRole('button', { name: 'Окно', exact: true }).click();
  };
  const openModule = async name => {
    const button = page.getByRole('button', { name, exact: true });
    if (!await button.isVisible()) await page.locator('.hdr-more-btn').click();
    await button.click();
  };
  const start = page.locator('#fin-local-settings-start');
  const frame = page.frameLocator('#module-frame');
  await page.goto(site);
  await page.getByRole('button', { name: 'Тема окна' }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await openPrefs();
  assert.deepEqual(errors, []);
  await expect(start).toBeVisible();
  await start.scrollIntoViewIfNeeded();
  assert.match(await start.evaluate(el => getComputedStyle(el).backgroundImage), /gradient/);
  if (output) await page.screenshot({ path: join(output, `local-finances-setup-${width}.png`) });
  await start.click();
  await expect(page.locator('#fin-local-settings-status')).toContainText('Попробуйте еще раз');
  await expect(start).toBeEnabled();
  await start.click();
  await expect(page.locator('#fin-src-name')).toHaveText('Локальный журнал');
  await expect(frame.getByText(/в журнале пока нет записей/i)).toBeVisible();
  await frame.getByRole('button', { name: 'Операция' }).click();
  const amount = frame.getByLabel('Сумма', { exact: true });
  const category = frame.getByRole('combobox', { name: 'Категория', exact: true });
  const subcategory = frame.getByRole('combobox', { name: 'Подкатегория', exact: true });
  const currency = frame.getByRole('combobox', { name: 'Валюта', exact: true });
  const submit = frame.getByRole('button', { name: 'Записать', exact: true });
  await expect(currency.locator('option')).toHaveText(['Рубль', 'Доллар США', 'Евро']);
  await expect(subcategory).toBeDisabled();
  await category.selectOption('Еда');
  await subcategory.selectOption('Супермаркет');
  await frame.getByLabel('Место', { exact: true }).fill('Магазин');
  await amount.fill('350,755');
  await submit.click();
  await expect(frame.getByRole('alert')).toContainText('до двух знаков');
  assert.equal(transactions.length, 0);
  await amount.fill('350,75');
  await submit.click();
  await expect(frame.getByText(/Сервер принял операцию, но журнал пока её не показывает/)).toBeVisible();
  await frame.getByRole('button', { name: 'Перечитать журнал' }).click();
  await expect(frame.getByText('Записано: первая операция в журнале')).toBeVisible();
  assert.equal(transactions.length, 1);

  await frame.getByRole('radio', { name: 'Доход' }).click();
  await category.selectOption('Работа');
  await subcategory.selectOption('Премия');
  await currency.selectOption('EUR');
  await amount.fill('19.99');
  await submit.click();
  await expect.poll(() => transactions.length).toBe(2);
  await expect(frame.getByText(/serve с флагом/)).toHaveCount(0);
  await expect(frame.getByRole('heading', { name: 'Финансы', exact: true })).toBeVisible();
  if (output) await page.screenshot({ path: join(output, `local-finances-entry-${width}.png`) });

  await page.locator('#fin-src-change').click();
  await expect(page.locator('#fin-advanced')).toHaveJSProperty('open', true);
  const folder = page.locator('#fin-server-folder');
  await expect(folder).toContainText('/Users/example/DVK-Финансы/data/users/personal/fin');
  assert.ok(await folder.evaluate(el => el.scrollWidth <= el.clientWidth));
  if (output) await page.screenshot({ path: join(output, `local-finances-folder-${width}.png`) });
  await folder.getByRole('button', { name: 'Открыть папку' }).click();
  await expect.poll(() => page.evaluate(() => window.finCalls.folder)).toBe(1);
  await page.locator('#fin-server-pick').selectOption('remote');
  await expect(page.locator('#fin-server-pick')).toHaveValue('remote');
  await expect(folder).toBeHidden();
  await start.click();
  await expect(page.locator('#fin-src-name')).toHaveText('Локальный журнал');
  assert.equal(transactions.length, 2);

  await settings.click();
  await page.getByRole('button', { name: 'Оформление', exact: true }).click();
  await page.locator('[data-accent="buttons"]').click();
  await expect(page.locator('body')).toHaveClass(/no-buttons/);
  await page.reload();
  await expect(page.locator('body')).toHaveClass(/no-buttons/);
  await openPrefs();
  assert.equal(await start.evaluate(el => getComputedStyle(el).backgroundImage), 'none');
  await page.getByRole('button', { name: 'Закрыть', exact: true }).click();
  await openModule('Финансы');
  await expect(page.locator('#fin-src-name')).toHaveText('Локальный журнал');
  await expect(frame.getByText(/в журнале пока нет записей/i)).toHaveCount(0);
  await expect(frame.getByRole('heading', { name: 'Финансы', exact: true })).toBeVisible();
  assert.equal(await page.evaluate(() => window.finCalls.ensure), 1);
  assert.equal(transactions.length, 2);

  await openModule('Справка');
  await page.locator('#hp-q').fill('записать доход');
  await expect(page.locator('#hp-main')).toContainText('Операция');
  await page.locator('#hp-q').fill('журнал после перезапуска');
  await page.getByRole('button', { name: 'Перейти к настройкам финансов' }).click();
  await expect(page.locator('#settings-title')).toHaveText('Окно');
  await expect(page.locator('#fin-local-settings-start')).toBeVisible();
  assert.deepEqual(errors, []);
  await page.close();
  console.log(`${width}px: локальный журнал, повтор запуска, расход, настройка источника, градиент, перезапуск и справка — OK`);
}

(async () => {
  for (const width of [390, 1280]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try { await exercise(browser, width); } finally { await browser.close(); }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
