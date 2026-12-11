const assert = require('node:assert/strict');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const origin = 'https://desktop.dvk.test';
const root = resolve(__dirname, '../../desktop/frontend');

async function scenario(width) {
  const browser = await chromium.launch({
    executablePath: process.env.DVK_CHROMIUM_BIN,
    args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
  });
  try {
    const page = await browser.newPage({ viewport: { width, height: 900 }, colorScheme: width === 860 ? "dark" : "light" });
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.addInitScript(() => {
      let issued = false;
      window.phoneLinkCopies = [];
      window.phoneLinkDiscarded = [];
      window.go = { main: { App: {
        Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [], Modules: async () => [],
        Accents: async () => ({ off: [] }),
        UpdateState: async () => ({ current: 'v0.51.7' }),
        UpdateCheck: async () => ({ current: 'v0.51.7', ...(window.testWindowUpdate || {}) }),
        ServerStates: async () => [],
        IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }),
        Connections: async () => [{ id: 'test-server', kind: 'kbserver', name: 'Тестовый сервер', ok: true, enabled: true, status: 'на связи', detail: 'тестовое подключение', section: 'sources', usedBy: [] }],
        MailPhones: async () => issued ? [{ device: 'test-phone', name: 'iPhone', at: '10.12.2026 23:01', seen: '', seenUnknown: !!window.phoneSeenUnknown }] : [],
        MailPairPhone: async () => {
          issued = true;
          return { device: 'test-phone', qr: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jMioAAAAASUVORK5CYII=' };
        },
        MailCopyPhoneLink: async (...args) => { window.phoneLinkCopies.push(args); },
        MailDiscardPhoneLink: async (...args) => { window.phoneLinkDiscarded.push(args); },
      } } };
    });
    await page.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [], sources: [] } });
      return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
    });
    await page.goto(origin);
    await page.getByRole('button', { name: 'Настройки', exact: true }).click();
    const checkUpdate = page.getByRole('button', { name: 'Проверить обновления' });
    const updateResult = page.locator('#toast.show');
    await expect(page.locator('#ver-current')).toHaveText('v0.51.7');
    await expect(checkUpdate).toHaveCSS('white-space', 'nowrap');
    await expect(checkUpdate).toHaveCSS('border-top-style', 'solid');
    await expect(checkUpdate).toHaveCSS('border-top-width', '1px');
    assert.equal(await checkUpdate.evaluate(button => button.offsetWidth), await page.locator('#ver-current').evaluate(version => version.parentElement.offsetWidth));
    await expect(page.locator('#settings-ver')).toHaveCSS('border-top-width', '0px');
    if (process.env.DVK_PHONE_SCREENSHOTS) await page.locator('#settings-ver').screenshot({
      path: join(process.env.DVK_PHONE_SCREENSHOTS, `desktop-version-${width}.png`),
    });
    await page.clock.install();
    await checkUpdate.click();
    await expect(updateResult).toHaveText('Версия актуальна');
    await expect(updateResult).toHaveCSS('left', '24px');
    const fitsAboveFooter = () => updateResult.evaluate(toast => {
      const message = toast.getBoundingClientRect();
      const footer = document.querySelector('#settings-ver').getBoundingClientRect();
      return message.right <= footer.left || message.bottom <= footer.top || message.top >= footer.bottom;
    });
    await expect.poll(fitsAboveFooter).toBe(true);
    if (width === 1280) await expect(updateResult).toHaveCSS('bottom', '24px');
    await page.clock.fastForward(4_100);
    await expect(updateResult).toHaveCount(0);
    await page.evaluate(() => { window.testWindowUpdate = { error: 'Канал недоступен.' }; });
    await checkUpdate.click();
    await expect(updateResult).toContainText('Канал недоступен.');
    await expect.poll(fitsAboveFooter).toBe(true);
    await page.evaluate(() => { window.testWindowUpdate = { available: true, version: 'v0.51.8' }; });
    await checkUpdate.click();
    await expect(updateResult).toHaveText('Доступна версия v0.51.8');
    await page.locator('#settings-update').click();
    await expect(page.getByRole('dialog', { name: 'Обновление DVK' })).toBeVisible();
    await page.getByRole('button', { name: 'Позже', exact: true }).click();
    await page.locator('#settings [data-go="conn"]').click();
    await page.locator('[data-conn-phones="test-server"]').click({ timeout: 6000 });
    await expect(page.getByText('Привязанных телефонов нет.', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Подключить телефон', exact: true }).click();
    const row = page.locator('.conn-phone-list li');
    await expect(row).toContainText('ожидает первого входа');
    await expect(row).toContainText('код создан');
    await expect(row).not.toContainText('привязан');
    const copy = page.getByRole('button', { name: 'Скопировать ссылку привязки' });
    if (process.env.DVK_PHONE_SCREENSHOTS) await page.locator('.conn-phones').screenshot({
      path: join(process.env.DVK_PHONE_SCREENSHOTS, `desktop-pair-${width}.png`),
    });
    await copy.click();
    assert.deepEqual(await page.evaluate(() => window.phoneLinkCopies), [['test-server', 'test-phone']]);
    await expect(page.getByText('Ссылка привязки скопирована', { exact: true })).toBeVisible();
    assert.ok(await page.locator('.conn-qr img').evaluate(image => image.getBoundingClientRect().right <= image.closest('.conn-qr').getBoundingClientRect().right));
    await page.getByRole('button', { name: 'Скрыть код' }).click();
    await expect(copy).toBeHidden();
    assert.deepEqual(await page.evaluate(() => window.phoneLinkDiscarded), [['test-server', 'test-phone']]);
    await page.evaluate(() => { window.phoneSeenUnknown = true; });
    await page.getByRole('button', { name: 'Подключить телефон', exact: true }).click();
    await expect(copy).toBeVisible();
    await page.clock.fastForward(3_500);
    await expect(page.getByText('Первый вход пока не подтверждён.', { exact: false })).toBeVisible();
    await page.clock.fastForward(10 * 60_000);
    await expect(copy).toBeHidden();
    assert.deepEqual(errors, []);
    console.log(`DVK pairing ${width}px: waiting status, native copy and QR disposal — OK`);
  } finally {
    await browser.close();
  }
}

(async () => {
  for (const width of [390, 860, 1280]) await scenario(width);
})().catch(error => { console.error(error); process.exitCode = 1; });
