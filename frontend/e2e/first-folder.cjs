const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });
const dirName = 'Материалы-по-договору-' + 'длинноеназваниедокументов'.repeat(3);
const disabled = { id: 'catalog-1', kind: 'catalog', path: '/cfg/catalog.json', enabled: false };
const profile = { sources: [disabled], exclude: ['cache'] };

async function open(browser, width, height, os, theme, deferredPdf = false) {
  let indexedPdfAvailable = !deferredPdf;
  const page = await browser.newPage({
    viewport: { width, height }, colorScheme: theme, reducedMotion: 'reduce',
    userAgent: os === 'windows' ? 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chromium' : undefined,
  });
  const windows = os === 'windows';
  const dir = windows ? `C:\\Docs\\${dirName}` : `/Users/example/${dirName}`;
  const makeFile = name => ({
    path: dir + (windows ? '\\' : '/') + name,
    name, kind: 'doc', modified: '2026-12-01T00:00:00Z',
  });
  const docx = makeFile('Финальный Регламент.docx');
  const pdf = makeFile('Тендерный Архив.pdf');
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.addInitScript(({ dir, profile }) => {
    const base = profile;
    if (!sessionStorage.getItem('cfg')) sessionStorage.setItem('cfg', JSON.stringify(base));
    const cfg = () => JSON.parse(sessionStorage.getItem('cfg'));
    window.folderOps = { picked: 0, save: [], opened: [], building: false, extracting: false, count: 2 };
    const ops = window.folderOps;
    window.go = { main: { App: {
      Sources: async () => cfg(),
      Tabs: async () => [{ name: 'Документы', kind: 'type', value: 'doc' }],
      Modules: async () => [],
      Accents: async () => JSON.parse(sessionStorage.getItem('accents') || '{"off":[]}'),
      SetAccents: async v => { sessionStorage.setItem('accents', JSON.stringify(v)); },
      UpdateState: async () => ({}),
      ServerStates: async () => [],
      PickFolder: async () => ++ops.picked === 1 ? '' : dir,
      IndexStatus: async () => ({ building: ops.building, extracting: ops.extracting, indexed: 12, skipped: 0 }),
      SetSources: async (sources, exclude, tokens) => {
        ops.save.push({ sources, exclude, tokens });
        await new Promise(resolve => { ops.release = resolve; });
        ops.building = true;
        const saved = sources.map(s => s.kind === 'folder'
          ? { ...s, id: 'folder-1', state: 'ok', count: ops.count }
          : s);
        sessionStorage.setItem('cfg', JSON.stringify({ sources: saved, exclude }));
      },
      Open: async path => { ops.opened.push(path); },
    } } };
  }, { dir, profile });
  await page.route(site + '**', async route => {
    const url = new URL(route.request().url());
    const q = url.searchParams.get('q') || '';
    if (url.pathname === '/api/sources/search') {
      const hits = q === 'сбой' ? [{ source: 'catalog', entry: { id: 'sample', title: 'Карточка' } }] : [];
      return route.fulfill({ json: { hits, sources: [{ id: 'folder-1', kind: 'folder', name: 'Материалы', path: dir, root: dir, found: 1 }] } });
    }
    if (url.pathname === '/api/files/search') {
      if (q === 'сбой') return route.fulfill({ status: 500, body: 'index failure' });
      const hits = q === 'Регламент' ? [docx] : q === 'эталонная фраза' && indexedPdfAvailable ? [pdf] : [];
      return route.fulfill({ json: { indexed: 12, skipped: 0, hits } });
    }
    if (url.pathname === '/api/files/read') return route.fulfill({ json: { text: 'эталонная фраза' } });
    if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
    return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
  });
  await page.goto(site);
  const finishPdfExtraction = async () => {
    indexedPdfAvailable = true;
    await page.evaluate(() => { window.folderOps.extracting = false; });
  };
  return { page, errors, docx, pdf, finishPdfExtraction };
}

async function boundsWithinViewport(el, width, height) {
  const box = await el.boundingBox();
  assert.ok(box && box.x >= 0 && box.y >= 0 && box.x + box.width <= width && box.y + box.height <= height,
    `out of viewport: ${JSON.stringify(box)} in ${width}x${height}`);
}

async function checkLook(page, width, height, tag) {
  const search = page.getByRole('searchbox');
  const card = page.locator('#first-folder');
  const palette = page.getByLabel('Акцент статусов');
  await page.locator('#open-prefs').click();
  await page.getByRole('button', { name: 'Оформление', exact: true }).click();
  await palette.selectOption('gold');
  await expect(palette).toHaveValue('gold');
  await expect(card.locator('.feedback-accent')).toHaveClass(/ink-gold/);
  await palette.selectOption('custom');
  await page.getByLabel('Первый цвет акцента поиска').fill('#d65084');
  await page.getByLabel('Второй цвет акцента поиска').fill('#247e85');
  await expect.poll(() => page.evaluate(() => JSON.parse(sessionStorage.getItem('accents')).look)).toMatchObject({
    'search-grad': 'custom', 'search-c1': '#d65084', 'search-c2': '#247e85',
  });
  await expect(card.locator('.feedback-accent')).toHaveCSS('background-image', /214, 80, 132.*36, 126, 133/);
  await palette.scrollIntoViewIfNeeded();
  await boundsWithinViewport(palette, width, height);
  assert.ok(await page.locator(".settings-main").evaluate(el => el.scrollWidth <= el.clientWidth));
  if (output) await page.screenshot({ path: join(output, `look-${tag}.png`) });

  const setting = page.locator('[data-accent="search-feedback"]');
  await setting.click();
  await expect(setting).toHaveAttribute('aria-checked', 'false');
  await expect(card.locator('.feedback-accent')).toBeHidden();
  await setting.click();
  await expect(setting).toHaveAttribute('aria-checked', 'true');

  await page.locator('#close-settings').click();
  const lightInk = await card.locator('p').evaluate(el => getComputedStyle(el).color);
  await page.locator('#theme-btn').click(); // системная → светлая
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  const light = await card.locator('p').evaluate(el => getComputedStyle(el).color);
  await page.locator('#theme-btn').click(); // светлая → тёмная
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  const dark = await card.locator('p').evaluate(el => getComputedStyle(el).color);
  assert.notEqual(light, dark);
  assert.ok(lightInk === light || lightInk === dark);
  await expect(card.locator('.feedback-accent')).toHaveCSS('background-image', /214, 80, 132.*36, 126, 133/);
  await page.reload();
  await expect(card.locator('.feedback-accent')).toHaveCSS('background-image', /214, 80, 132.*36, 126, 133/);
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await search.focus();
}

async function scenario(browser, width, height, os, theme, full) {
  const { page, errors, docx, pdf } = await open(browser, width, height, os, theme);
  const card = page.locator('#first-folder');
  const status = card.getByRole('status');
  const add = card.getByRole('button', { name: 'Добавить папку' });
  const search = page.getByRole('searchbox');
  const tag = `${width}-${os}-${theme}`;
  try {
    await expect(page.locator('html')).toHaveAttribute('data-os', os);
    await expect(add).toBeVisible();
    await boundsWithinViewport(add, width, height);
    const topic = card.getByRole('button', { name: 'Как найти первый документ' });
    await topic.click();
    const guide = page.getByRole('dialog', { name: 'Первый документ' });
    await expect(guide.getByRole('heading', { name: 'Если документа нет в выдаче' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(guide).toBeHidden();
    await expect(topic).toBeFocused();
    if (full || width === 320) await checkLook(page, width, height, tag);
    await search.focus();
    await page.keyboard.press('Tab');
    await expect(add).toBeFocused();
    assert.ok(await add.evaluate(el => getComputedStyle(el).outlineStyle === 'solid'));
    if (output) await page.screenshot({ path: join(output, `ready-to-pick-${tag}.png`) });
    await page.keyboard.press('Enter'); // первый системный выбор отменён
    await expect(add).toBeFocused();
    await expect.poll(() => page.evaluate(() => folderOps.picked)).toBe(1);
    assert.deepEqual(await page.evaluate(() => folderOps.save), []);
    await page.keyboard.press('Space');
    const connect = card.getByRole('button', { name: 'Подключить папку' });
    await expect(connect).toBeFocused();
    await expect(status).toContainText(dirName);
    await boundsWithinViewport(connect, width, height);
    assert.ok(await card.evaluate(el => el.scrollWidth <= el.clientWidth));
    if (!full) {
      console.log(`${tag}: CTA, focus and long path fit`);
      return;
    }
    await page.keyboard.press('Enter');
    await expect(status).toContainText('Подключаем папку');
    await expect.poll(() => page.evaluate(() => folderOps.save.length)).toBe(1);
    const [saved] = await page.evaluate(() => folderOps.save);
    assert.deepEqual(saved.exclude, ['cache']);
    assert.equal(saved.sources[0].id, 'catalog-1');
    assert.equal(saved.sources[0].enabled, false);
    await page.evaluate(() => folderOps.release());
    await expect(status).toContainText('Ищем документы в папке');
    await expect(status).not.toContainText('Введите часть имени');
    await page.evaluate(() => { folderOps.building = false; });
    await expect(status).toContainText('Введите слово из имени или фразу из документа');
    await expect(search).toBeFocused();
    const results = page.locator('#results');
    await search.fill('Регламент');
    await expect(results).toContainText(docx.name);
    await page.locator('#strip button[data-src="folder-1"]').click();
    await expect(results).toContainText(docx.name);
    await search.focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => page.evaluate(() => folderOps.opened)).toEqual([docx.path]);
    await search.fill('эталонная фраза');
    await expect(results).toContainText(pdf.name);
    await page.keyboard.press('Enter');
    await expect.poll(() => page.evaluate(() => folderOps.opened)).toEqual([docx.path, pdf.path]);
    await search.fill('сбой');
    await expect(page.locator('#search-status-text')).toContainText('Проверены не все источники');
    await expect(page.locator('#search-status .feedback-accent')).toHaveCSS('background-image', /214, 80, 132.*36, 126, 133/);
    if (output) await page.screenshot({ path: join(output, `search-error-${tag}.png`) });
    await page.reload();
    await expect(add).toBeHidden();
    assert.deepEqual(errors, []);
    console.log(`${tag}: themes, palette, persistence, picker, indexing, DOCX/PDF search and open passed`);
  } finally {
    await page.close();
  }
}

async function settingsRefreshesSearchAfterRecognition(browser, width, height, os, theme) {
  const { page, errors, pdf, finishPdfExtraction } = await open(browser, width, height, os, theme, true);
  try {
    await page.getByRole('searchbox').fill('эталонная фраза');
    const hit = page.locator('#results').getByText(pdf.name, { exact: true });
    await expect(hit).toHaveCount(0);

    await page.evaluate(() => openSettings('sources'));
    await page.locator('[data-kind="folder"]').click();
    await page.locator('#na').fill(pdf.path.slice(0, -pdf.name.length - 1));
    await page.locator('[data-addok]').click();
    await page.locator('#save-settings').click();
    await expect.poll(() => page.evaluate(() => Boolean(window.folderOps.release))).toBe(true);
    await page.evaluate(() => {
      window.folderOps.extracting = true;
      window.folderOps.release();
    });
    await expect.poll(() => page.evaluate(() => window.folderOps.building)).toBe(true);
    await page.evaluate(() => { window.folderOps.building = false; });
    await expect(page.locator('#save-settings')).toBeDisabled();
    await expect(page.locator('#app')).not.toHaveClass(/busy/);
    await expect(hit).toHaveCount(0);
    await page.locator('#close-settings').click();
    await finishPdfExtraction();
    await expect(hit).toBeVisible({ timeout: 8000 });
    await expect(page.getByRole('searchbox')).toHaveValue('эталонная фраза');
    assert.deepEqual(errors, []);
    console.log(`${width}px: search refreshes automatically after saving a source and recognizing a PDF`);
  } finally {
    await page.close();
  }
}

async function runInBrowser(check, ...args) {
  const browser = await chromium.launch({
    executablePath: process.env.DVK_CHROMIUM_BIN,
    args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
  });
  try { await check(browser, ...args); }
  finally { await browser.close(); }
}

(async () => {
  for (const args of [[320, 568, 'windows', 'light', false], [390, 844, 'mac', 'light', true],
    [680, 720, 'windows', 'dark', false], [681, 720, 'mac', 'dark', false], [1280, 800, 'windows', 'dark', true]]) {
    await runInBrowser(scenario, ...args);
    if (args[4]) await runInBrowser(settingsRefreshesSearchAfterRecognition, ...args);
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
