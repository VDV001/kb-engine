const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const origin = 'https://dvk.test';
const root = resolve(__dirname, '../../internal/adapter/phonepage/static');
const reference = '0123456789abcdef0123456789abcdef';
const phoneToken = 'fixture-token';
const phoneKey = Buffer.alloc(32, 7).toString('base64url');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });

async function scenario(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 760 }, reducedMotion: 'reduce', serviceWorkers: 'block' });
  const errors = [];
  const commands = [];
  const receipts = [];
  page.on('pageerror', error => errors.push(error.message));
  try {
    await page.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname === '/api/mail/push/key') return route.fulfill({ status: 404 });
      if (url.pathname === '/api/mail') {
        const after = Number(url.searchParams.get('after'));
        return route.fulfill({ json: { messages: receipts.filter(receipt => receipt.seq > after), first: 0, more: false } });
      }
      if (url.pathname === '/api/mail/ozon-summary-command-v1' && route.request().method() === 'POST') {
        commands.push({ body: route.request().postDataJSON(), token: route.request().headers()['x-kb-token'] });
        return route.fulfill({ json: { seq: 1 } });
      }
      if (!url.pathname.startsWith('/m/')) return route.abort();
      if (url.pathname === '/m/') return route.fulfill({ path: join(root, 'index.html') });
      return route.fulfill({ path: join(root, url.pathname.slice(3)) });
    });
    await page.goto(origin + '/m/#ozon-summary=' + reference);
    await expect(page.getByText('Сначала привяжите этот телефон к DVK, затем откройте ссылку из Telegram снова.')).toBeVisible();
    await expect(page).toHaveURL(origin + '/m/');
    assert.equal(commands.length, 0);
    await page.goto(origin + '/m/#pair=' + phoneToken + '.' + phoneKey);
    await expect(page.getByRole('button', { name: '+ Новый чат', exact: true })).toBeVisible();
    const url = origin + '/m/ozon-summary.html#';
    const desktop = page.getByRole('link', { name: 'Открыть в DVK на этом компьютере' });
    const phone = page.getByRole('link', { name: 'Передать в привязанный DVK' });

    await page.goto(url + reference + '?token=fixture');
    await expect(page.getByRole('status')).toHaveText('Ссылка на сводку недействительна.');
    await expect(desktop).toBeHidden();
    await expect(phone).toBeHidden();

    await page.goto(url + reference);
    await expect(desktop).toHaveAttribute('href', 'dvk-ozon://attention/v1/' + reference);
    await expect(phone).toHaveAttribute('href', '/m/#ozon-summary=' + reference);
    if (output) await page.screenshot({ path: join(output, `ozon-summary-link-${width}.png`) });
    await page.goto(url + 'invalid');
    await expect(page.locator('#open-here')).toBeHidden();
    await expect(page.locator('#open-here')).toHaveAttribute('hidden', '');
    await expect(page.locator('#open-here')).not.toHaveAttribute('href', /.+/);
    await page.goto(url + reference);
    await expect(phone).toBeVisible();
    await phone.click();
    const dialog = page.getByRole('dialog', { name: 'Передать сводку Ozon в DVK' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Отмена' })).toBeFocused();
    if (output) await page.screenshot({ path: join(output, `ozon-summary-confirm-${width}.png`) });
    assert.equal(commands.length, 0);
    await dialog.getByRole('button', { name: 'Отмена' }).click();
    await expect(dialog).toBeHidden();
    assert.equal(commands.length, 0);

    await page.goto(url + reference);
    await phone.click();
    await dialog.getByRole('button', { name: 'Передать в DVK' }).click();
    await expect.poll(() => commands.length).toBe(1);
    await expect(dialog).toBeHidden();
    assert.equal(commands[0].token, phoneToken);
    assert.deepEqual(Object.keys(commands[0].body), ['sealed']);
    const opened = await page.evaluate(async ({ key, sealed }) => {
      const { importKey, open } = await import('/m/crypto.js');
      const bytes = Uint8Array.from(atob(sealed), ch => ch.charCodeAt(0));
      const payload = await open(await importKey(key), 'ozon-summary-command-v1', 'phone', bytes);
      return {
        command: JSON.parse(new TextDecoder().decode(payload.plain)),
        sender: Array.from(payload.sender, byte => byte.toString(16).padStart(2, '0')).join(''),
      };
    }, { key: phoneKey, sealed: commands[0].body.sealed });
    assert.equal(opened.command.kind, 'open-ozon-summary-v1');
    assert.equal(opened.command.text, reference);
    assert.match(opened.command.requestId, /^[0-9a-f-]{36}$/);
    assert.ok(Date.parse(opened.command.expiresAt) > Date.now());
    const resultChat = 'ozon-summary-result-v1';
    const makeReceipt = fields => page.evaluate(async ({ key, chat, fields }) => {
      const { importKey, seal } = await import('/m/crypto.js');
      const data = new TextEncoder().encode(JSON.stringify({
        kind: 'ozon-summary-accepted-v1', request: fields.request, requestSender: fields.sender,
      }));
      const sealed = await seal(await importKey(key), {
        chat, from: 'desk', sender: new Uint8Array(8), counter: fields.seq,
      }, data);
      return { seq: fields.seq, chat, from: 'desk', at: new Date().toISOString(), sealed: btoa(String.fromCharCode(...sealed)) };
    }, { key: phoneKey, chat: resultChat, fields });
    receipts.push(await makeReceipt({ seq: 2, request: opened.command.requestId, sender: 'ffeeddccbbaa9988' }));
    const polled = page.waitForResponse(r => new URL(r.url()).pathname === '/api/mail');
    await page.evaluate(() => dispatchEvent(new Event('online')));
    await polled;
    const accepted = page.getByText('DVK принял команду открыть сводку Ozon.', { exact: true });
    await expect(accepted).toBeHidden();
    receipts.push(await makeReceipt({ seq: 3, request: opened.command.requestId, sender: opened.sender }));
    await page.evaluate(() => dispatchEvent(new Event('online')));
    await expect(accepted).toBeVisible();

    await page.evaluate(ref => {
      Object.defineProperty(navigator, 'onLine', { configurable: true, value: false });
      location.hash = 'ozon-summary=' + ref;
    }, reference);
    await dialog.getByRole('button', { name: 'Передать в DVK' }).click();
    await expect(dialog).toBeHidden();
    await page.evaluate(qr => { location.hash = qr; }, 'pair=fixture-reissued.' + phoneKey);
    // The phone no longer shows a success toast. Wait for the new pairing to persist.
    await expect.poll(() => page.evaluate(() => new Promise((resolve, reject) => {
      const open = indexedDB.open('dvk-phone', 1);
      open.onerror = () => reject(open.error);
      open.onsuccess = () => {
        const db = open.result;
        const read = db.transaction('kv').objectStore('kv').get('state');
        read.onsuccess = () => resolve(read.result?.pair?.token === 'fixture-reissued');
        read.onerror = () => reject(read.error);
        db.close();
      };
    }))).toBe(true);
    const afterRebind = page.waitForResponse(r => new URL(r.url()).pathname === '/api/mail' &&
      r.request().headers()['x-kb-token'] === 'fixture-reissued');
    await page.evaluate(() => {
      Object.defineProperty(navigator, 'onLine', { configurable: true, value: true });
      dispatchEvent(new Event('online'));
    });
    await afterRebind;
    assert.equal(commands.length, 1, 'an offline command from the former pairing was sent with the new token');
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
      console.log(`Ozon summary link ${width}px: native target and same-origin phone click — OK`);
    } finally {
      await browser.close();
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
