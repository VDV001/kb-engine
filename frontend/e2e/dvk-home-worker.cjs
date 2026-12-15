// Run via TestHomeChromium. The Go fixture is the only network endpoint.
const assert = require('node:assert/strict');
const { mkdir } = require('node:fs/promises');
const { join } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const origin = process.argv[2];
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
const home = origin + '/m/';
const artifacts = process.env.DVK_HOME_ARTIFACTS;
const draft = 'Черновик HOME';
const timeout = 15_000;

async function lifecycle(browser, choice) {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 }, serviceWorkers: 'allow' });
  context.setDefaultTimeout(timeout);
  let page = await context.newPage();
  let phase, a, b;
  const stage = name => { phase = name; console.log(choice, phase); };
  const revision = async id => {
    const res = await context.request.post(origin + '/revision/' + id);
    assert.equal(res.status(), 204);
  };
  const version = async () => {
    const res = await context.request.get(home + 'sw.js');
    assert.equal(res.status(), 200);
    const hash = res.headers()['x-dvk-shell-version'];
    assert.match(hash, /^[a-f0-9]{64}$/);
    return hash;
  };
  const build = async hash => {
    await expect(page.locator('#phone-version')).toHaveText(hash.slice(0, 12), { timeout });
    await page.waitForFunction(() => !!navigator.serviceWorker.controller);
  };
  const offline = async hash => {
    // A network fallback cannot satisfy this assertion even if Chromium
    // happens to let the worker itself fetch while the page is offline.
    await revision('offline');
    await context.setOffline(true);
    const response = await page.goto(home);
    assert.ok(response.fromServiceWorker());
    await build(hash);
  };
  let tracing = false;
  try {
    if (artifacts) {
      await context.tracing.start({ screenshots: true, snapshots: true });
      tracing = true;
    }
    stage('install A');
    await revision('a');
    a = await version();
    await page.goto(home + '#pair=fixture-only.' + Buffer.alloc(32, 41).toString('base64url'));
    await expect(page.locator('#new-chat')).toBeVisible({ timeout });
    await build(a);
    stage('offline A');
    await offline(a);
    await revision('a');
    await context.setOffline(false);
    await page.locator('#new-chat').click();
    await page.locator('#q').fill(draft);
    await page.waitForFunction(() => new Promise(resolve => {
      const req = indexedDB.open('dvk-phone');
      req.onsuccess = () => {
        const db = req.result;
        const keys = db.transaction('kv').objectStore('kv').getAllKeys();
        keys.onsuccess = () => { db.close(); resolve(keys.result.some(k => k.startsWith('draft:'))); };
      };
    }));

    let navigations = 0;
    page.on('framenavigated', frame => { if (frame === page.mainFrame()) navigations++; });
    if (choice === 'now') {
      await page.evaluate(() => {
        const banner = document.querySelector('#update-notice');
        window.offeredBrokenBuild = !banner.hidden;
        new MutationObserver(records => {
          if (!banner.hidden || records.some(r => r.oldValue === null)) window.offeredBrokenBuild = true;
        }).observe(banner, { attributes: true, attributeFilter: ['hidden'], attributeOldValue: true });
      });
      stage('reject B with stale app.js');
      await revision('broken');
      b = await version();
      assert.notEqual(a, b);
      const script = await (await context.request.get(home + 'sw.js')).text();
      const weakened = process.env.DVK_HOME_MUTATE === '1';
      assert.equal(script.includes('if (!res.ok || false)'), weakened, 'unexpected test worker');
      const asset = await context.request.get(home + 'app.js');
      assert.equal(asset.headers()['x-dvk-shell-version'], a);
      console.log('mixed installation', { a, b, weakened });
      // A status message may refer to an earlier check. Follow this installer.
      await page.evaluate(async () => {
        const reg = await navigator.serviceWorker.ready;
        window.fixtureInstaller = null;
        reg.addEventListener('updatefound', () => { window.fixtureInstaller = reg.installing; }, { once: true });
        await reg.update();
      });
      await page.waitForFunction(() => ['installed', 'activating', 'activated', 'redundant'].includes(window.fixtureInstaller?.state));
      const state = await page.evaluate(() => window.fixtureInstaller.state);
      console.log('mixed installer state', state);
      assert.equal(state, 'redundant', 'mixed shell accepted as an update');
      assert.equal(await page.evaluate(async () => !!(await navigator.serviceWorker.ready).waiting), false);
      assert.equal(navigations, 0, 'unexpected navigation during broken install');
      assert.equal(await page.evaluate(() => window.offeredBrokenBuild), false);
      await expect(page.locator('#update-notice')).toBeHidden();
      await build(a);
      stage('offline A after failed B');
      await offline(a);
      assert.equal(navigations, 1, 'only the deliberate offline navigation is expected');
      navigations = 0;
      await page.locator('#chat-list [data-chat]').first().click();
      await expect(page.locator('#q')).toHaveValue(draft);
    }

    stage('install B without reloading A');
    const controller = await page.evaluateHandle(() => navigator.serviceWorker.controller);
    await revision('b');
    const repaired = await version();
    if (b) assert.equal(repaired, b);
    b = repaired;
    assert.notEqual(a, b);
    console.log(choice, 'A', a.slice(0, 12), 'B', b.slice(0, 12));
    if (choice === 'now') await context.setOffline(false); // application online trigger
    else await page.evaluate(async () => { await (await navigator.serviceWorker.ready).update(); });
    await expect(page.locator('#update-notice')).toBeVisible({ timeout });
    await build(a);
    const awaitingConsent = () => page.evaluate(async original => {
      const reg = await navigator.serviceWorker.ready;
      return navigator.serviceWorker.controller === original && reg.active === original &&
        reg.waiting?.state === 'installed';
    }, controller);
    assert.equal(await awaitingConsent(), true);
    assert.equal(navigations, 0);
    await expect(page.locator('#q')).toHaveValue(draft);
    if (choice === 'now') {
      stage('apply B');
      await page.locator('#update-now').click();
      await build(b);
    } else {
      stage('dismiss B, close all clients and reopen offline');
      await page.locator('#update-later').click();
      await expect(page.locator('#update-notice')).toBeHidden();
      await build(a);
      assert.equal(navigations, 0);
      assert.equal(await awaitingConsent(), true, 'Later must leave A in control and B waiting');
      await page.close();
      assert.equal(context.pages().length, 0);
      page = await context.newPage();
      // Outside /m/ this document never becomes a client of A.
      await page.goto(origin + '/control');
      await page.waitForFunction(async () => {
        const reg = await navigator.serviceWorker.getRegistration('/m/');
        return reg?.active?.state === 'activated' && !reg.waiting && !reg.installing;
      });
      await offline(b);
    }
    stage('restore draft');
    await page.locator('#chat-list [data-chat]').first().click();
    await expect(page.locator('#q')).toHaveValue(draft, { timeout });
    await expect(page.locator('#update-notice')).toBeHidden();
    assert.equal(navigations, choice === 'now' ? 1 : 0);
    console.log(choice, 'PASS');
  } catch (e) {
    console.error({ choice, phase, a, b });
    if (artifacts) {
      await mkdir(artifacts, { recursive: true });
      await page.screenshot({ path: join(artifacts, choice + '.png'), timeout: 3000 }).catch(() => {});
      if (tracing) await context.tracing.stop({ path: join(artifacts, choice + '.zip') });
    }
    throw e;
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ executablePath: process.env.DVK_CHROMIUM_BIN });
  try {
    for (const choice of ['now', 'later']) await lifecycle(browser, choice);
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
