const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });

const report = {
  campaign: '42', model: 'CPC', from: '2026-11-02', to: '2026-11-03',
  loadedAt: '2026-11-04T07:00:00Z', bidsAt: '2026-11-04T07:00:02Z',
  bidsWarnings: ['Конкурентные ставки не удалось загрузить полностью.'],
  rows: [
    { sku: '101', impressions: 100, clicks: 20, ctr: 20, carts: 0, orders: 2,
      soldUnits: 3, spend: '60.00', sales: '500.00', actualDrr: 12, overallDrr: 5,
      averageCpc: 3, currentBid: '10', competitiveBid: '11' },
    { sku: '102', impressions: 100, clicks: 0, ctr: 0, spend: '0.00' },
  ],
};

async function scenario(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 920 }, reducedMotion: 'reduce' });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    await page.addInitScript(savedReport => {
      const readAccents = () => JSON.parse(sessionStorage.getItem('accents') || '{"off":[]}');
      window.adsCalls = [];
      window.go = { main: { App: {
        Sources: async () => ({ sources: [], exclude: [] }),
        Tabs: async () => [],
        Modules: async () => [{ id: 'markets', enabled: true }],
        Accents: async () => readAccents(),
        SetAccents: async value => sessionStorage.setItem('accents', JSON.stringify(value)),
        UpdateState: async () => ({}),
        IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }),
        ServerStates: async () => [],
        Connections: async () => [{ kind: 'ozon-ads', enabled: true, name: 'Тестовый кабинет', id: 'fixture' }],
        MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания CPC' }],
        MarketsOzonAdsLast: async () => null,
        MarketsOzonAdsReport: async (...args) => {
          window.adsCalls.push(args);
          return savedReport;
        },
        // The Go unit tests cover the calculations. This stub checks routing
        // from the native report row and renders the values returned by Wails.
        MarketsOzonAdsScenario: async (bid, clicks, sales) => {
          window.adsCalls.push([bid, clicks, sales]);
          const expense = Number(bid.replace(',', '.')) * clicks;
          return { expenseCap: expense.toFixed(2), drr: Number(sales) ? expense / Number(sales) * 100 : null };
        },
        MarketsOzonAdsTarget: async (target, clicks, sales) => {
          window.adsCalls.push([target, clicks, sales]);
          return clicks && Number(sales)
            ? (Math.floor(Number(target.replace(',', '.')) * Number(sales) / clicks) / 100).toFixed(2)
            : '';
        },
      } } };
    }, report);
    await page.route(site + '**', route => {
      const { pathname } = new URL(route.request().url());
      if (pathname.startsWith('/api/')) {
        return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [], sources: [] } });
      }
      return route.fulfill({ path: join(root, pathname === '/' ? 'index.html' : pathname) });
    });

    await page.goto(site);
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Реклама', exact: true }).click();
    await page.locator('#ads-from').fill(report.from);
    await page.locator('#ads-to').fill(report.to);
    await page.locator('#ads-load').click();
    const rows = page.locator('#ads-rows tr');
    await expect(rows).toHaveCount(2);
    await expect(rows.first().locator('td')).toHaveText([
      '10', '11', '3', '100', '20', '20 %', '0', '2', '3', '60,00', '500,00', '12 %', '5 %',
    ]);
    await expect(rows.last().locator('td')).toHaveText([
      '—', '—', '—', '100', '0', '0 %', '—', '—', '—', '0,00', '—', '—', '—',
    ]);
    await expect(page.locator('#ads-bid-note')).toContainText('Конкурентные ставки не удалось загрузить полностью.');

    const card = page.locator('#ads-scenario');
    const choice = card.getByLabel('SKU');
    const target = card.getByLabel('Целевой ДРР, %');
    await expect(card.getByLabel('Ставка А, ₽/клик')).toHaveValue('5');
    await expect(card.getByLabel('Ставка Б, ₽/клик')).toHaveValue('10,00');
    await expect(card.getByLabel('Ставка В, ₽/клик')).toHaveValue('11,00');
    await target.fill('12,5');
    const calculate = card.getByRole('button', { name: 'Рассчитать' });
    await calculate.click();
    await expect(card.locator('#ads-scenario-answer p')).toHaveText([
      'Ставка А (5 ₽) · потолок расхода 100,00 ₽ · сценарный ДРР 20 %',
      'Ставка Б (10,00 ₽) · потолок расхода 200,00 ₽ · сценарный ДРР 40 %',
      'Ставка В (11,00 ₽) · потолок расхода 220,00 ₽ · сценарный ДРР 44 %',
      'Для ДРР 12,5% при том же объеме · до 3,12 ₽ за клик',
    ]);
    await expect(card).toContainText('Для прогноза показов, CTR и заказов нужно накопить дневную историю');
    assert.deepEqual(await page.evaluate(() => window.adsCalls), [
      ['fixture', '42', report.from, report.to], ['5', 20, '500.00'],
      ['10,00', 20, '500.00'], ['11,00', 20, '500.00'], ['12,5', 20, '500.00'],
    ]);
    await expect(card).toHaveCSS('background-image', /linear-gradient.*linear-gradient/);
    assert.ok(await page.locator('#ads-details').evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    if (output) {
      await page.locator('#ads-summary').scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(output, `ozon-ads-${width}.png`) });
      await card.locator('#ads-scenario-answer p').last().scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(output, `ozon-ads-scenario-${width}.png`) });
    }

    await choice.selectOption('102');
    await calculate.click();
    await expect(card.locator('#ads-scenario-answer p').first()).toContainText('потолок расхода 0,00 ₽ · сценарный ДРР —');
    await expect(card).toContainText('Предел ставки для заданного ДРР недоступен без кликов и суммы продаж.');
    await page.locator('#ads-q').fill('не существует');
    await expect(card).toBeHidden();
    await expect(page.locator('#ads-count')).toContainText('не найдены');

    await page.locator('#open-prefs').click();
    await page.getByRole('button', { name: 'Оформление', exact: true }).click();
    const accent = page.locator('[data-accent="mk-ads"]');
    await accent.click();
    await expect(accent).toHaveAttribute('aria-checked', 'false');
    await page.locator('#close-settings').click();
    await page.locator('#ads-q').fill('');
    await expect(card).toHaveCSS('background-image', 'none');
    assert.deepEqual(errors, []);
    console.log(`Chromium desktop ${width}px: CPC statistics, three bids, target DRR and appearance toggle — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  for (const width of [390, 1280]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try {
      await scenario(browser, width);
    } finally {
      await browser.close();
    }
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
