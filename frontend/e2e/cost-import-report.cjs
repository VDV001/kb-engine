const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });
const reportID = 'report-001';

async function open(browser, width, colorScheme) {
  const page = await browser.newPage({ viewport: { width, height: 900 }, colorScheme, reducedMotion: 'reduce', timezoneId: 'UTC' });
  page.setDefaultTimeout(7000);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.addInitScript(({ reportID }) => {
    const values = { ordered: 3, orderedSum: 3000, buyout: 1, boughtOut: 3, boughtSum: 3000, cancel: 0,
      cancelled: 0, refuse: 0, refused: 0, stock: 9, delivered: 3, returned: 0, onAccount: 1850 };
    const money = { hasCost: true, unitCost: 350, sales: 3000, units: 3, commission: -450, delivery: -400, partners: 0, other: 0, total: 2150 };
    const report = { id: reportID, createdAt: '2026-12-05T12:00:00Z', applied: 1, rejected: 1, rows: [
      { line: 2, article: 'sample-a', raw: '300', status: 'superseded', reason: 'Повтор в строке 3' },
      { line: 3, article: 'sample-a', raw: '400', status: 'applied', value: '400.00' },
      { line: 4, article: 'sample-b', raw: '<img src=x onerror=alert(1)>', status: 'rejected', value: '350.00', reason: 'Некорректная сумма' },
    ] };
    const cabinet = () => ({
      source: 'ozon', path: 'test-store', file: 'Тестовый кабинет', period: '01.11–07.11', periodDays: 7,
      from: '2026-11-01', to: '2026-11-07', counts: {}, hints: {}, problems: [], total: values,
      products: [
        { ...values, name: 'Тестовый товар', sku: '11', article: 'sample-a', scheme: 'FBO', avgPrice: 1000, reviews: 0, issues: [],
          money: { ...money, unitCost: localStorage.getItem('saved-import') ? 400 : 350 } },
        { ...values, ordered: 2, name: 'Тестовый комплект', sku: '22', article: 'sample-b', scheme: 'FBO', avgPrice: 900, reviews: 0, issues: [], money: { ...money } },
      ],
    });
    window.reportCalls = [];
    window.go = { main: { App: {
      Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [],
      Modules: async () => [{ id: 'markets', enabled: true }], Accents: async () => ({ off: [] }),
      UpdateState: async () => ({}), ServerStates: async () => [],
      IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }), MarketsRead: async () => ({}),
      Connections: async () => [{ id: 'test-store', name: 'Тестовый кабинет', enabled: true, kind: 'ozon' }],
      MarketsOzon: async () => cabinet(), MarketsOzonLast: async () => cabinet(),
      MarketsPickFileTitled: async () => {
        if (localStorage.getItem('source-removed')) throw new Error('Исходный файл уже недоступен');
        return '/fixtures/synthetic.csv';
      },
      MarketsImportCosts: async (id, path) => {
        if (id !== 'test-store' || path !== '/fixtures/synthetic.csv') throw new Error('Неожиданный источник импорта');
        if (localStorage.getItem('saved-import')) throw new Error('Повторное применение');
        localStorage.setItem('saved-import', JSON.stringify(report));
        localStorage.setItem('import-count', '1');
        return { read: 1, problems: [{ row: 4, reason: 'Некорректная сумма' }], costs: { 'sample-a': 400 }, report };
      },
      MarketsCostImportReport: async (cabinetID, id) => {
        window.reportCalls.push([cabinetID, id]);
        const stored = JSON.parse(localStorage.getItem('saved-import'));
        if (cabinetID !== 'test-store') throw new Error('Неожиданный кабинет отчета');
        return stored && (!id || stored.id === id) ? stored : null;
      },
    } } };
  }, { reportID });
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (!url.href.startsWith(site)) return route.abort();
    if (url.pathname === '/api/files/search') return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [] } });
    if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
    return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
  });
  await page.goto(site);
  return { page, errors };
}

async function openShop(page) {
  await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
  await page.getByRole('tab', { name: 'Магазин', exact: true }).click();
}

async function exercise(browser, width, scheme) {
  const { page, errors } = await open(browser, width, scheme);
  const report = page.getByRole('dialog', { name: 'Отчет об импорте себестоимости' });
  try {
    await openShop(page);
    await page.getByRole('button', { name: 'Последний отчет импорта', exact: true }).click();
    await expect(report).toContainText('Отчетов об импорте пока нет');
    await page.keyboard.press('Escape');
    await expect(report).toBeHidden();

    await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
    await page.getByRole('button', { name: 'Себестоимость…', exact: true }).click();
    await expect(report).toBeVisible();
    await expect(report.getByText(reportID, { exact: true })).toBeVisible();
    await expect(report).toContainText('Применено 1');
    await expect(report).toContainText('Отклонено 1');
    await expect(report).toContainText('Заменено 1');
    await expect(report).toContainText('Осталось 350.00 ₽');
    await expect(report).toContainText('<img src=x onerror=alert(1)>');
    await expect(report.locator('img')).toHaveCount(0);
    if (output) await page.screenshot({ path: join(output, `cost-import-report-${width}-${scheme}.png`) });
    await page.keyboard.press('Escape');
    await expect(report).toBeHidden();
    await expect(page.locator('#sh-card [data-sh-cost="sample-a"]')).toHaveValue('400');

    await page.evaluate(() => localStorage.setItem('source-removed', '1'));
    await page.reload();
    await openShop(page);
    await page.getByRole('button', { name: 'Последний отчет импорта', exact: true }).click();
    await expect(report.getByText(reportID, { exact: true })).toBeVisible();
    const id = report.getByLabel('Номер отчета');
    await id.fill('missing-report');
    await id.press('Enter');
    await expect(report).toContainText('Отчет с таким номером не найден');
    await id.fill(reportID);
    await report.getByRole('button', { name: 'Открыть по номеру' }).click();
    await expect(report.getByText(reportID, { exact: true })).toBeVisible();
    assert.deepEqual(await page.evaluate(() => window.reportCalls), [['test-store', ''], ['test-store', 'missing-report'], ['test-store', reportID]]);
    assert.equal(await page.evaluate(() => localStorage.getItem('import-count')), '1');
    await report.getByRole('button', { name: 'Закрыть', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Последний отчет импорта', exact: true })).toBeFocused();
    assert.deepEqual(errors, []);
    console.log(`${width}px/${scheme}: импорт, отчет и просмотр по номеру без исходного файла — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  for (const [width, scheme] of [[390, 'dark'], [1280, 'light']]) {
    const browser = await chromium.launch({ executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [] });
    try {
      await exercise(browser, width, scheme);
    } finally {
      await browser.close();
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
