const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });

async function open(browser, width, colorScheme) {
  const page = await browser.newPage({ viewport: { width, height: 900 }, colorScheme, reducedMotion: 'reduce' });
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.addInitScript(() => {
    let runs = 0, accents = { off: [] };
    window.unitRequests = [];
    const values = { ordered: 3, orderedSum: 3000, buyout: 1, boughtOut: 3, boughtSum: 3000, cancel: 0,
      cancelled: 0, refuse: 0, refused: 0, stock: 9, delivered: 3, returned: 0, onAccount: 1850 };
    const cabinet = () => ({
      source: 'ozon', path: 'test-store', file: 'Тестовый кабинет', period: '01.11–07.11', periodDays: 7,
      from: '2026-11-01', to: '2026-11-07', counts: {}, hints: {}, problems: [], total: values,
      products: [{ ...values, name: 'Тестовый товар', sku: '11', article: 'test-11', scheme: 'FBO', avgPrice: 1000, reviews: 0, issues: [],
        money: { hasCost: true, unitCost: 350, sales: 3000, units: 3, commission: -450, delivery: -400, partners: 0, other: 0, total: 2150 },
        unitExpenses: { logistics: ++runs === 1 ? 101.15 : 140, commission: 15, acquiring: 0, returns: 30 } }],
    });
    window.go = { main: { App: {
      Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [],
      Modules: async () => [{ id: 'markets', enabled: true }], Accents: async () => accents,
      SetAccents: async next => { accents = next; }, UpdateState: async () => ({}), ServerStates: async () => [],
      IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }), MarketsRead: async () => ({}),
      Connections: async () => [{ id: 'test-store', name: 'Тестовый кабинет', enabled: true, kind: 'ozon' }],
      MarketsOzon: async () => cabinet(),
      MarketsUnitEconomics: async fields => { window.unitRequests.push(fields); return { profit: '390.00', margin: '39.00' }; },
    } } };
  });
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

async function run(browser, width, scheme) {
  const { page, errors } = await open(browser, width, scheme);
  try {
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Магазин', exact: true }).click();
    await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
    await page.locator('.sh-unit summary').click();
    const form = page.locator('form[data-sh-unit]');
    const field = name => form.locator(`[name="${name}"]`);
    const source = name => form.locator(`[data-sh-unit-source="${name}"]`);
    await expect(field('commission')).toHaveValue('15');
    await expect(field('acquiring')).toHaveValue('0');
    await expect(source('acquiring')).toHaveText('Начисления Ozon за период');
    await expect(field('storage')).toHaveValue('');
    await expect(source('storage')).toHaveText('Нет данных');
    await expect(field('returns')).toHaveValue('50,58');
    await expect(form.locator('[data-sh-unit-returns-fact]')).toContainText('30 ₽');
    await field('logistics').fill('200');
    await expect(field('returns')).toHaveValue('100');
    await field('returns').fill('75');
    await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
    await expect(field('logistics')).toHaveValue('200');
    await expect(field('returns')).toHaveValue('75');
    await form.getByRole('button', { name: 'Рассчитать' }).click();
    await expect(form.locator('output')).toContainText('390,00');
    assert.equal(await page.evaluate(() => window.unitRequests.at(-1).returns), '75');
    await form.getByRole('button', { name: 'Сбросить ручные правки' }).click();
    await expect(field('logistics')).toHaveValue('140');
    await expect(field('returns')).toHaveValue('70');
    await expect(form.locator('output')).toBeEmpty();

    const calculate = form.getByRole('button', { name: 'Рассчитать' });
    const originalGradient = await calculate.evaluate(button => getComputedStyle(button).backgroundImage);
    assert.match(originalGradient, /linear-gradient/);
    await page.locator('#open-prefs').click();
    await page.getByRole('button', { name: 'Оформление', exact: true }).click();
    await page.locator('#look-markets [data-ml="grad"][data-v="emerald"]').click();
    await expect(page.locator('body')).toHaveAttribute('data-mk', 'emerald');
    await page.getByRole('button', { name: 'Закрыть', exact: true }).click();
    const emeraldGradient = await calculate.evaluate(button => getComputedStyle(button).backgroundImage);
    assert.match(emeraldGradient, /linear-gradient/);
    assert.notEqual(emeraldGradient, originalGradient);
    await expect(field('returns')).toHaveValue('70');
    await expect(form).toBeVisible();
    if (output) {
      await form.locator(".sh-unit-fields").scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(output, `unit-economics-${width}-${scheme}.png`) });
    }
    assert.deepEqual(errors, []);
    console.log(`${width}px/${scheme}: источники, резерв, reload, расчет, сброс и палитра Ozon — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  for (const [width, scheme] of [[390, 'dark'], [1280, 'light']]) {
    const browser = await chromium.launch({ executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [] });
    try {
      await run(browser, width, scheme);
    } finally {
      await browser.close();
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
