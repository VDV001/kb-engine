const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test';
const root = resolve(__dirname, '../../desktop/frontend');
const responses = ['Ключ Performance API не принят или отозван', 'У ключа нет доступа к статистике', null];

(async () => {
  for (const width of [390, 1280]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try {
      const page = await browser.newPage({ viewport: { width, height: 900 }, reducedMotion: 'reduce' });
      const errors = [];
      page.on('pageerror', e => errors.push(e.stack || e.message));
      await page.addInitScript(messages => {
        let tries = 0;
        window.go = { main: { App: {
          Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [],
          Modules: async () => [{ id: 'markets', enabled: true }], Accents: async () => ({ off: [] }),
          UpdateState: async () => ({}), IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }), ServerStates: async () => [],
          Connections: async () => [{ id: 'fixture', name: 'Учебный кабинет', kind: 'ozon-ads', enabled: true }],
          MarketsOzonAdsLast: async () => null,
          MarketsOzonAdsCampaigns: async () => {
            const error = messages[tries++];
            if (error) throw new Error(error);
            return [];
          },
        } } };
      }, responses);
      await page.route('**/*', route => {
        const url = new URL(route.request().url());
        if (url.origin !== site) return route.abort();
        if (url.pathname.startsWith('/api/')) return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [], sources: [] } });
        return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
      });
      await page.goto(site);
      await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
      await page.getByRole('tab', { name: 'Реклама', exact: true }).click();
      const note = page.locator('#ads-note');
      const retry = page.getByRole('button', { name: 'Повторить загрузку кампаний' });
      await expect(note).toContainText(responses[0]);
      await expect(page.locator('#ads-load')).toBeDisabled();
      await retry.click();
      await expect(note).toContainText(responses[1]);
      await expect(page.locator('#ads-cab')).toHaveValue('fixture');
      await retry.click();
      await expect(note).toContainText('нет кампаний с оплатой за клик');
      await expect(retry).toBeHidden();
      await expect(page.locator('#ads-load')).toBeDisabled();
      if (errors.length) throw new Error(errors.join('\n'));
      console.log(`${width}px: separate key, scope and empty states, retry in place — OK`);
    } finally {
      await browser.close();
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
