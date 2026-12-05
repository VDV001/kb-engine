const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });
const catalog = { id: 'catalog', kind: 'catalog', name: 'Рабочая база', path: '/catalog.json', found: 1 };
const folder = { id: 'docs', kind: 'folder', name: 'Документы проекта', path: '/docs', root: '/docs', found: 1 };
const archive = { id: 'remote', kind: 'server', name: 'Архив договоров', url: 'https://archive.test', error: 'нет ответа', found: 0 };
const entry = { id: 'kb-1', title: 'Карточка договора' };
const file = { path: '/docs/договор.pdf', name: 'договор.pdf', kind: 'doc', created: '2023-11-17T12:00:00Z', modified: '2026-12-01T12:00:00Z' };
const hits = [{ source: 'catalog', entry }];

async function open(browser, width, desktopMode) {
  const page = await browser.newPage({ viewport: { width, height: 800 }, reducedMotion: 'reduce' });
  await page.clock.setFixedTime(new Date(2026, 11, 4, 12));
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  const state = { fileCode: 500, fileBody: 'index failure', searches: [], archive: false, catalogCode: 200 };
  if (desktopMode) await page.addInitScript(configuredFolder => {
    window.go = { main: { App: {
      Sources: async () => ({ sources: [configuredFolder], exclude: [] }),
      Tabs: async () => [{ name: 'Документы', kind: 'type', value: 'doc' }],
      Modules: async () => [],
      Accents: async () => ({ off: [] }),
      UpdateState: async () => ({}),
      IndexStatus: async () => ({ indexed: 1, skipped: 1, building: false }),
      ServerStates: async () => [],
    } } };
  }, folder);

  await page.route(site + '**', async route => {
    const url = new URL(route.request().url());
    const query = url.searchParams.get('q');
    switch (url.pathname) {
      case '/api/sources/search':
        if (!desktopMode) return route.fulfill({ status: 404 });
        if (state.catalogCode !== 200) return route.fulfill({ status: state.catalogCode });
        return route.fulfill({ json: { hits, sources: [catalog, folder, ...(state.archive ? [archive] : [])] } });
      case '/api/search':
        return route.fulfill(state.catalogCode === 200 ? { json: [entry] } : { status: state.catalogCode });
      case '/api/files/search':
        if (!desktopMode) return route.fulfill({ status: 404 });
        if (query === 'договор') {
          state.searches.push(query);
          if (state.fileCode !== 200) return route.fulfill({ status: state.fileCode, body: state.fileBody });
          return route.fulfill({ json: { indexed: 1, skipped: 1, hits: [file] } });
        }
        return route.fulfill({ status: 500, body: 'probe failure' });
      case '/api/files/read':
        return route.fulfill({ json: { text: 'Текст договора' } });
      default:
        if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
        return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
    }
  });
  await page.goto(site);
  return { page, state, errors };
}

async function desktop(browser, width) {
  const { page, state, errors } = await open(browser, width, true);
  try {
    const input = page.getByRole('searchbox');
    const panel = page.locator('.body > .panel').first();
    const status = panel.locator('#search-status-text');
    const results = panel.locator('#results');
    const retry = panel.getByRole('button', { name: 'Повторить' });
    const everywhere = panel.getByRole('button', { name: 'Искать везде' });
    await input.fill('договор');
    await expect(results).toContainText(entry.title);
    await expect(status).toContainText('Проверены не все источники');
    await expect(status).toContainText('поиск по файлам');
    await expect(page.locator('#indexing')).toBeHidden();
    await page.keyboard.press('Tab');
    await expect(retry).toBeFocused();
    const bounds = await retry.boundingBox();
    assert.ok(bounds.x >= 0 && bounds.x + bounds.width <= width && bounds.y + bounds.height <= 800);
    assert.ok(await page.locator('.body').evaluate(el => el.scrollWidth <= el.clientWidth));
    if (output) await page.screenshot({ path: join(output, `partial-search-${width}.png`) });

    state.fileCode = 200;
    await page.keyboard.press('Enter');
    await expect(results).toContainText(file.name);
    await expect(results).toContainText('Создан 3 года и 17 дней назад');
    await expect(results).toContainText('Изменен 3 дня назад');
    await expect(results.locator('time').first()).toHaveAttribute('title', '17 ноября 2023 г.');
    await expect(status).toBeEmpty();
    await expect(input).toBeFocused();
    assert.deepEqual(state.searches, ['договор', 'договор']);
    await page.keyboard.press('ArrowDown');
    await expect(results.locator('.sel')).toContainText(file.name);
    await page.keyboard.press('Tab');
    await expect(page.locator('#chips .active')).toContainText('Документы');
    await expect(results).not.toContainText(entry.title);
    await expect(everywhere).toBeVisible();

    state.archive = true;
    await input.fill('');
    await expect(results).toBeEmpty();
    await input.fill('договор');
    await expect(status).toContainText('Архив договоров');
    await expect(retry).toBeVisible();
    await expect(everywhere).toBeVisible();
    await page.keyboard.press('Tab');
    await expect(retry).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(everywhere).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await expect(retry).toBeFocused();
    await page.keyboard.press('Tab');
    await page.keyboard.press('Space');
    await expect(results).toContainText(entry.title);
    await expect(status).toContainText('Архив договоров');
    await expect(input).toHaveValue('договор');
    await page.locator('#strip button[data-src="catalog"]').click();
    await expect(results).not.toContainText(file.name);
    await everywhere.click();
    await expect(results).toContainText(file.name);

    state.archive = false;
    state.fileCode = 503;
    state.fileBody = 'file index is still building\n';
    await retry.click();
    await expect(status).toContainText('Индекс файлов собирается');
    await expect(results).toContainText(entry.title);
    state.fileBody = 'backend unavailable';
    state.catalogCode = 500;
    await retry.click();
    await expect(status).toContainText('Не удалось выполнить поиск');
    await expect(status).not.toContainText('Индекс файлов собирается');
    await expect(results).toBeEmpty();
    assert.deepEqual(errors, []);
    console.log(`Chromium desktop ${width}px: partial, retry, keyboard, filters, indexing, full failure — OK`);
  } finally {
    await page.close();
  }
}

async function browserFallback(browser) {
  const { page, state, errors } = await open(browser, 390, false);
  try {
    await page.getByRole('searchbox').fill('договор');
    await expect(page.locator('#results')).toContainText(entry.title);
    await expect(page.locator('#search-status-text')).toBeEmpty();
    await expect(page.locator('#indexing')).toBeHidden();
    state.catalogCode = 500;
    await page.getByRole('searchbox').fill('ошибка');
    await expect(page.locator('#search-status-text')).toContainText('Не удалось выполнить поиск');
    await expect(page.locator('#search-status-text')).not.toContainText('поиск по файлам');
    assert.deepEqual(errors, []);
    console.log('Chromium browser 390px: catalog fallback and fallback failure — OK');
  } finally {
    await page.close();
  }
}

(async () => {
  for (const scenario of [browser => desktop(browser, 390), browser => desktop(browser, 1280), browserFallback]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try {
      await scenario(browser);
    } finally {
      await browser.close();
    }
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
