const assert = require('node:assert/strict');
const { mkdir } = require('node:fs/promises');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const origin = 'https://dvk.test';
const root = resolve(__dirname, '../../desktop/frontend');
const screenshots = process.env.DVK_E2E_OUTPUT;

async function run(browser, width, colorScheme) {
  const page = await browser.newPage({ viewport: { width, height: 900 }, colorScheme, reducedMotion: 'reduce' });
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.addInitScript(() => {
    const existing = { id: 'fixture', name: 'Учебный кабинет', kind: 'ozon-ads', enabled: true, own: true, detail: 'Ozon Performance API' };
    const other = { ...existing, id: 'other', name: 'Другой кабинет', kind: 'ozon', ok: true, status: 'подключен' };
    let updated = false, checks = 0;
    window.adsUpdates = [];
    window.go = { main: { App: {
      Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [],
      Modules: async () => [{ id: 'markets', enabled: true }], Accents: async () => ({ off: [] }),
      UpdateState: async () => ({}), IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }), ServerStates: async () => [],
      Connections: async () => [{ ...existing, ok: updated, status: updated ? 'секрет в Связке ключей' : 'нет секрета' }, other],
      CheckConnection: async id => {
        if (id === other.id) return { ok: true, note: 'Другой кабинет отвечает' };
        if (++checks === 1) return { ok: false, note: 'Старый ключ отозван' };
        if (checks === 2) return new Promise(resolve => {
          window.adsCompleteOldCheck = () => resolve({ ok: false, note: 'Запоздалый ответ старого ключа' });
        });
        return { ok: true, note: 'Новый ключ отвечает' };
      },
      AddOzonAdsConnection: async () => { throw Error('Client ID уже подключён. Выберите «Заменить ключ».'); },
      ReplaceOzonAdsSecret: async (id, secret) => {
        window.adsUpdates.push(id);
        if (secret !== 'test-new') {
          await new Promise(resolve => { window.adsRejectCredential = resolve; });
          throw Error('Ключ Performance API не принят или отозван.');
        }
        await new Promise(resolve => { window.adsAcceptCredential = resolve; });
        updated = true;
        return { ...existing, ok: true };
      },
      MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания из истории' }],
      MarketsOzonAdsLast: async () => ({ campaign: '42', model: 'CPC', from: '2026-11-01', to: '2026-11-07',
        loadedAt: '2026-11-08T12:00:00Z', rows: [{ sku: '101', spend: '12.34', sales: '80.00', clicks: 7 }] }),
    } } };
  });
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname.startsWith('/api/')) return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [], sources: [] } });
    return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
  });
  try {
    await page.goto(origin);
    await page.evaluate(() => openSettings('conn'));
    const form = page.locator('#conn-ozon-ads');
    const replace = page.getByRole('button', { name: 'Заменить ключ', exact: true });
    const add = page.locator('#conn-add-ozon-ads');
    const secret = form.getByLabel('Client secret', { exact: true });
    const cancel = form.getByRole('button', { name: 'Отмена' });
    const eye = form.getByRole('button', { name: 'Показать набранный секрет' });
    const cabinetCheck = page.locator('[data-conn-name="Учебный кабинет"] .conn-check');
    const otherCheck = page.locator('[data-conn-name="Другой кабинет"] .conn-check');
    const runCheck = id => page.locator(`[data-conn-check="${id}"]`).click();
    await runCheck('fixture');
    await expect(cabinetCheck).toContainText('Старый ключ отозван');
    await runCheck('other');
    await expect(otherCheck).toContainText('Другой кабинет отвечает');
    await replace.click();
    await expect(form).toContainText('Учебный кабинет');
    await expect(form.getByLabel('Client ID', { exact: true })).toBeHidden();
    await expect(secret).toBeFocused();
    await secret.fill('test-cancel');
    await form.getByRole('button', { name: 'Показать набранный секрет' }).click();
    await cancel.click();
    await expect(form).toBeHidden();
    await expect(replace).toBeFocused();
    await add.click();
    await expect(form.getByLabel('Client ID', { exact: true })).toBeVisible();
    await expect(secret).toHaveValue('');
    await expect(secret).toHaveAttribute('type', 'password');
    await cancel.click();
    await replace.click();
    const submit = form.getByRole('button', { name: 'Проверить и заменить' });
    await secret.fill('test-expired');
    await submit.click();
    await page.waitForFunction(() => typeof window.adsRejectCredential === 'function');
    await expect(eye).toBeDisabled();
    await expect(secret).not.toBeEditable();
    await page.evaluate(() => window.adsRejectCredential());
    await expect(form.getByRole('status')).toContainText('Ключ Performance API не принят');
    await expect(eye).toBeEnabled();
    await expect(secret).toBeEditable();
    await expect(secret).toHaveAttribute('type', 'password');
    await expect(submit).toBeEnabled();
    await secret.fill('test-new');
    if (screenshots) {
      await submit.scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(screenshots, `ozon-ads-replace-${width}.png`) });
    }
    const query = page.locator('#q');
    const rotate = async (closeSettingsDuringSave = false) => {
      await submit.click();
      await expect(submit).toBeDisabled();
      await expect(cancel).toBeDisabled();
      await page.waitForFunction(() => typeof window.adsAcceptCredential === 'function');
      if (closeSettingsDuringSave) {
        await page.locator('#close-settings').click();
        await expect(query).toBeFocused();
      }
      await page.evaluate(() => {
        window.adsAcceptCredential();
        delete window.adsAcceptCredential;
      });
      await expect(form).toBeHidden();
      await expect(closeSettingsDuringSave ? query : replace).toBeFocused();
      await expect(page.getByText('Ключ заменён', { exact: true })).toBeVisible();
    };
    await rotate();
    await expect(cabinetCheck).toHaveCount(0);
    await expect(otherCheck).toContainText('Другой кабинет отвечает');

    await runCheck('fixture');
    await page.waitForFunction(() => typeof window.adsCompleteOldCheck === 'function');
    await expect(cabinetCheck).toContainText('проверяю');
    await replace.click();
    await secret.fill('test-new');
    await rotate(true);
    await page.evaluate(() => openSettings('conn'));
    await expect(cabinetCheck).toHaveCount(0);
    await runCheck('fixture');
    await expect(cabinetCheck).toContainText('Новый ключ отвечает');
    await page.evaluate(async () => {
      window.adsCompleteOldCheck();
      await new Promise(requestAnimationFrame);
    });
    await expect(cabinetCheck).toContainText('Новый ключ отвечает');
    await expect(otherCheck).toContainText('Другой кабинет отвечает');
    await expect(page.locator('#toast')).not.toContainText('Запоздалый ответ старого ключа');
    assert.deepEqual(await page.evaluate(() => window.adsUpdates), ['fixture', 'fixture', 'fixture']);
    await page.evaluate(() => closeSettings());
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Реклама', exact: true }).click();
    await expect(page.locator('#ads-cab')).toHaveValue('fixture');
    await expect(page.locator('#ads-summary')).toContainText('Кампания из истории');
    assert.deepEqual(errors, []);
    console.log(`${width}px/${colorScheme}: replace key, retry after rejection, stale checks, cancel and preserve cabinet — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  if (screenshots) await mkdir(screenshots, { recursive: true });
  for (const [width, colorScheme] of [[390, 'dark'], [1280, 'light']]) {
    const browser = await chromium.launch({ executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [] });
    try { await run(browser, width, colorScheme); }
    finally { await browser.close(); }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
