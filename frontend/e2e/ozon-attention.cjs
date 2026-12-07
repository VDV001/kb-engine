const assert = require('node:assert/strict');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const origin = 'https://dvk.test';
const root = resolve(__dirname, '../../desktop/frontend');

async function scenario(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 900 }, reducedMotion: 'reduce' });
  const errors = [];
  page.on('pageerror', error => errors.push(error.stack || error.message));
  try {
    await page.addInitScript(() => {
      const range = { from: '2026-12-01', to: '2026-12-06', loadedAt: '2026-12-07T07:00:00Z' };
      window.attentionCalls = [];
      window.go = { main: { App: {
        Sources: async () => ({ sources: [], exclude: [] }),
        Tabs: async () => [],
        Modules: async () => [{ id: 'markets', enabled: true }],
        Accents: async () => ({ off: [] }),
        UpdateState: async () => ({}),
        IndexStatus: async () => ({ indexed: 0, skipped: 0 }),
        ServerStates: async () => [],
        Connections: async () => [
          { kind: 'ozon', enabled: true, name: 'Тестовый магазин', id: 'store' },
          { kind: 'ozon-ads', enabled: true, name: 'Тестовая реклама', id: 'ads' },
        ],
        MarketsOzonAttention: async (store, ads) => {
          window.attentionCalls.push([store, ads]);
          return {
            shop: store ? 'ready' : 'missing', ads: ads ? 'ready' : 'missing',
            adsIncomplete: ads ? 1 : 0, shopIncomplete: 0,
            items: [
              ...(ads ? [{ kind: 'cpc_no_orders', sku: '101', campaign: '42', spend: '100.00', window: range }] : []),
              ...(store ? [{ kind: 'low_stock', sku: '202', stock: 0, ordersPerDay: 2, window: range }] : []),
            ],
          };
        },
        MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Тестовая кампания' }],
        MarketsOzonAdsLast: async () => ({
          ...range, campaign: '42', model: 'CPC',
          rows: [{ sku: '101', impressions: 100, clicks: 5, spend: '100.00', orders: 0 },
            { sku: '303', impressions: 50, clicks: 2, spend: '50.00', orders: 1 }],
        }),
      } } };
    });
    await page.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [], sources: [] } });
      return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
    });
    await page.goto(origin);
    const markets = page.getByRole('button', { name: 'Маркеты', exact: true }).first();
    if (!await markets.isVisible()) await page.locator('.hdr-more-btn').click();
    await markets.click();
    const tab = page.getByRole('tab', { name: 'Что проверить сегодня' });
    await tab.click();
    const panel = page.locator('#mk-attention');
    const adsChoice = panel.getByLabel('Кабинет рекламы');
    const items = panel.getByRole('listitem');
    await expect(items).toHaveCount(2);
    await expect(items.nth(0)).toContainText('Расход CPC без заказов');
    await expect(items.nth(1)).toContainText('Остаток 0 шт.');
    await expect(panel.getByRole('status')).toContainText('Строк с неполными данными: 1');
    await adsChoice.selectOption('');
    await expect(items).toHaveCount(1);
    await expect(items.first()).toContainText('SKU 202');
    await adsChoice.selectOption('ads');
    await panel.getByRole('button', { name: 'Открыть отчёт CPC' }).click();
    await expect(page.locator('#ads-cab')).toHaveValue('ads');
    await expect(page.locator('#ads-campaign')).toHaveValue('42');
    await expect(page.locator('#ads-q')).toHaveValue('101');
    assert.deepEqual(await page.evaluate(() => window.attentionCalls), [['store', 'ads'], ['store', ''], ['store', 'ads']]);
    assert.deepEqual(errors, []);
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
      console.log(`Ozon attention ${width}px: source selection, unknown values and CPC navigation — OK`);
    } finally {
      await browser.close();
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
