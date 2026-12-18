const assert = require('node:assert/strict');
const { join, resolve } = require('node:path');
const { mkdirSync } = require('node:fs');
const { chromium, webkit } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test';
const web = resolve(__dirname, '../dist');
const phone = resolve(__dirname, '../../internal/adapter/phonepage/static');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });

async function serve(route, fixtures) {
  const url = new URL(route.request().url());
  if (url.origin !== site) return route.abort();
  if (url.pathname.startsWith('/api/')) return fixtures(route, url.pathname);
  const root = url.pathname.startsWith('/m/') ? phone : web;
  const path = root === phone ? url.pathname.slice(3) : url.pathname.slice(1);
  return route.fulfill({ path: join(root, path || 'index.html') });
}

async function webRecovery(page) {
  let stats = 0;
  await page.route('**/*', route => serve(route, (r, pathname) => {
    if (pathname === '/api/stats' && ++stats === 1) return r.fulfill({ status: 503, body: 'fixture offline' });
    const fixtures = {
      '/api/stats': { total: 0, by_category: {}, by_lifecycle: {}, by_verdict: {}, by_kind: {}, health: { total: 0, processed: 0, with_notes: 0, notes_base: 0 } },
      '/api/entries': [],
      '/api/audits': {},
      '/api/duplicates': [],
      '/api/sources': { sources: [] },
      '/api/finances': { accounts: [], transactions: [] },
      '/api/search': { entries: [], results: [] },
    };
    return r.fulfill({ json: fixtures[pathname] ?? {} });
  }));
  // Open the same direct archive route used when sharing a catalog search.
  await page.goto(site + '/?tab=archives');
  const query = page.getByRole('textbox', { name: 'Поиск по записям' }).or(page.getByRole('searchbox', { name: 'Поиск по записям' }));
  await query.fill('Ход проекта');
  await expect(page.getByRole('alert')).toContainText('503');
  const retry = page.getByRole('button', { name: 'Повторить загрузку' });
  await retry.focus();
  await page.keyboard.press('Enter');
  await expect(query).toHaveValue('Ход проекта');
  await expect(page.getByRole('heading', { name: 'Каталог записей.' })).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
  assert.equal(stats, 2);
}

async function phoneRecovery(page) {
  let polls = 0;
  let working = false;
  await page.route('**/*', route => serve(route, (r, pathname) => {
    if (pathname === '/api/mail' && r.request().method() === 'HEAD') {
      const token = r.request().headers()['x-kb-token'];
      return r.fulfill({ status: token === 'fixture-token' ? 204 : 401 });
    }
    if (r.request().method() === 'POST' && /^\/api\/mail\/desk-link-[a-z0-9-]+$/.test(pathname)) {
      const body = r.request().postDataJSON();
      assert.deepEqual(Object.keys(body), ['sealed']);
      assert.ok(body.sealed);
      return r.fulfill({ status: 204 });
    }
    if (pathname === '/api/mail' && r.request().method() === 'GET') {
      polls++;
      return working ? r.fulfill({ json: { messages: [], more: false } }) : r.fulfill({ status: 503 });
    }
    return r.fulfill({ status: 404 });
  }));
  await page.goto(site + '/m/');
  await expect(page.getByRole('heading', { name: 'Подключите телефон к DVK' })).toBeVisible();
  await expect(page.locator('#unpaired')).toContainText('Подключить телефон');
  const key = Buffer.alloc(32, 28).toString('base64url');
  await page.goto(site + '/m/?fixture=rejected#pair=expired-token.' + key);
  await expect(page.locator('#note')).toContainText('Ссылка привязки больше не действует');
  await expect(page.locator('#shell')).toBeHidden();
  assert.equal(new URL(page.url()).hash, '');
  await page.goto(site + '/m/?fixture=pair#pair=fixture-token.' + key);
  await expect(page.locator('#shell')).toBeVisible();
  assert.equal(new URL(page.url()).hash, '');
  await page.reload();
  await expect(page.locator('#shell')).toBeVisible();
  await expect(page.locator('#note')).toContainText('Нет связи с kb-сервером');
  await page.getByRole('button', { name: 'Связь и уведомления', exact: true }).first().click();
  await expect(page.locator('#desk-view')).toBeVisible();
  const before = polls;
  working = true;
  const retry = page.getByRole('button', { name: 'Проверить связь' });
  await retry.focus();
  await page.keyboard.press('Enter');
  await expect.poll(() => polls).toBeGreaterThan(before);
  await expect(page.locator('#note')).toBeHidden();
  await page.getByRole('button', { name: 'Назад', exact: true }).click();
  await page.getByRole('button', { name: 'Поиск', exact: true }).click();
  await expect(page.getByRole('searchbox', { name: 'Поиск по базе и файлам' })).toBeVisible();

  // Use a paired phone with a synced chat and a synthetic source list.
  await page.evaluate(() => new Promise((resolve, reject) => {
    const request = indexedDB.open('dvk-phone', 1);
    request.onerror = () => reject(request.error);
    request.onsuccess = () => {
      const db = request.result;
      const tx = db.transaction('kv', 'readwrite');
      const kv = tx.objectStore('kv');
      const read = kv.get('state');
      read.onsuccess = () => {
        const state = read.result;
        state.desk = { model: 'fixture-model', sources: [
          { id: 'a', name: 'Документы' }, { id: 'b', name: 'Заметки' },
        ] };
        state.chats = { fixture: { title: 'Тестовый чат', updated: Date.now(),
          msgs: [{ who: 'desk', text: 'Тестовый ответ', at: Date.now() }] } };
        kv.put(state, 'state');
      };
      tx.oncomplete = () => { db.close(); resolve(); };
      tx.onerror = () => { db.close(); reject(tx.error); };
    };
  }));
  await page.reload();
  await page.getByRole('button', { name: /Тестовый чат/ }).click();
  const sources = page.locator('#srcs');
  const picker = page.locator('#pick');
  const outside = page.getByText('Тестовый ответ', { exact: true }).last();
  await sources.tap();
  await expect(picker).toBeVisible();
  await expect(sources).toHaveAttribute('aria-expanded', 'true');
  await picker.getByRole('button', { name: 'Документы' }).tap();
  await expect(picker).toBeVisible();
  await outside.tap();
  await expect(picker).toBeHidden();
  await expect(sources).toHaveAttribute('aria-expanded', 'false');
  await sources.tap();
  await outside.evaluate(el => {
    el.dispatchEvent(new PointerEvent('pointerup', { bubbles: true, pointerType: 'touch' }));
  });
  await expect(picker).toBeHidden();
  await sources.tap();
  await sources.tap();
  await expect(picker).toBeHidden();
}

(async () => {
  for (const [name, width, exercise] of [['web', 390, webRecovery], ['web', 1280, webRecovery], ['phone', 390, phoneRecovery]]) {
    if (process.argv[2] && process.argv[2] !== name) continue;
    const isPhone = name === 'phone';
    const useWebKit = isPhone && process.env.DVK_PHONE_WEBKIT === '1';
    if (useWebKit && process.platform === 'darwin' && process.env.CODEX_SANDBOX === 'seatbelt') {
      throw new Error('WebKit can abort during macOS app registration in this Codex session. Run the phone WebKit check from a regular Terminal.');
    }
    const browser = useWebKit ? await webkit.launch() : await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try {
      const page = await browser.newPage({
        viewport: { width, height: 850 }, reducedMotion: 'reduce', serviceWorkers: 'block',
        hasTouch: isPhone, isMobile: isPhone,
      });
      const errors = [];
      page.on('pageerror', error => errors.push(error.message));
      try {
        await exercise(page);
        assert.ok(await page.locator('body').evaluate(el => el.scrollWidth <= el.clientWidth + 1));
        assert.deepEqual(errors, []);
        if (output) await page.screenshot({ path: join(output, `surface-recovery-${name}-${width}.png`) });
        console.log(`${name} ${width}px (${useWebKit ? "WebKit" : "Chromium"}): recovery, navigation and input — OK`);
      } catch (error) {
        console.error('Page errors:', errors);
        if (name === 'phone') console.error('Phone note:', await page.locator('#note').textContent());
        throw error;
      }
    } finally {
      await browser.close();
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
