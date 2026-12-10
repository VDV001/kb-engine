const assert = require('node:assert/strict');
const { mkdirSync, readFileSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });

async function downloadOzonAnalog(context) {
  const popup = await context.newPage();
  const origin = 'https://extension.test';
  const extension = join(root, 'ozon-analog-extension');
  try {
    await popup.addInitScript(() => {
      Object.defineProperty(globalThis, 'chrome', {
        value: { tabs: {
          query: async ({ active, currentWindow }) => {
            if (active !== true || currentWindow !== true) throw new Error('Expected active tab in the current window');
            return [{ url: new URL(location.href).searchParams.get('tab') }];
          },
        } },
      });
    });
    await popup.route('**/*', route => {
      const url = new URL(route.request().url());
      return url.origin === origin ? route.fulfill({ path: join(extension, url.pathname) }) : route.abort();
    });
    const open = tab => popup.goto(origin + '/popup.html?tab=' + encodeURIComponent(tab));
    const preview = popup.getByRole('link', { name: 'Открыть в DVK' });
    const save = popup.getByRole('link', { name: 'Скачать файл для DVK' });
    for (const tab of ['https://example.test/product/202/', 'https://ozon.ru/product/missing-sku/']) {
      await open(tab);
      await expect(popup.getByRole('status')).toHaveText('Откройте карточку товара на ozon.ru.');
      await expect(preview).toBeHidden();
      await expect(save).toBeHidden();
    }

    await open('https://ozon.ru/product/fixture-202/?ref=fixture');
    await expect(preview).toHaveAttribute('href', 'dvk-ozon://preview/v1/202');
    await expect(popup.getByText('Если DVK не открылся')).toBeVisible();
    const [download] = await Promise.all([popup.waitForEvent('download', { timeout: 6000 }), save.click()]);
    const name = download.suggestedFilename();
    assert.equal(name, 'ozon-202.dvk-ozon.json');
    const buffer = readFileSync(await download.path());
    assert.deepEqual(JSON.parse(buffer), { version: 1, url: 'https://www.ozon.ru/product/202/' });
    return { name, mimeType: 'application/json', buffer };
  } finally {
    await popup.close();
  }
}

async function exercise(browser, width, colorScheme) {
  const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme, reducedMotion: 'reduce' });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    await page.addInitScript(() => {
      window.draftRequests = [];
      window.draftNicheCalls = 0;
      const listeners = new Map();
      window.runtime = {
        EventsOn: (name, callback) => listeners.set(name, callback),
        BrowserOpenURL: url => { window.openedDraftAnalog = url; },
      };
      const coldStart = !localStorage.getItem('ozon-card-draft-v1');
      let pendingPreview = coldStart ? '303' : '';
      window.receiveOzonPreview = sku => {
        pendingPreview = sku;
        listeners.get('ozon-analog:preview')();
      };
      Object.defineProperty(navigator, "clipboard", {value: {writeText: async text => { window.copiedDraft = text; }}});
      window.go = { main: { App: {
        TakeOzonAnalogPreview: async () => {
          const sku = pendingPreview;
          pendingPreview = '';
          return sku;
        },
        Sources: async () => ({ sources: [], exclude: [] }),
        Tabs: async () => [],
        Modules: async () => {
          if (coldStart) await new Promise(resolve => { window.releaseDraftModules = resolve; });
          return [{ id: 'markets', enabled: true }];
        },
        Accents: async () => ({ off: [] }),
        UpdateState: async () => ({}),
        IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }),
        ServerStates: async () => [],
        Connections: async () => [{ id: 'seller', kind: 'ozon', name: 'Тестовый магазин', enabled: true }],
        MarketsMPStatsCategories: async () => { window.draftNicheCalls++; return ['Термосы', 'Одежда/Костюмы']; },
        MarketsDraftOwn: async (...args) => {
          window.draftRequests.push(args);
          if (window.failOwn) throw new Error('Ozon временно недоступен');
          if (window.partialOwn) return {title: 'Обновлённое название'};
          return { title: 'Термос из моего магазина', article: 'OLD-12', description: 'Описание своего товара', color: 'Синий', weight: '250 g' };
        },
        MarketsDraftResearch: async (...args) => {
          window.draftRequests.push(args);
          if (args[0] === '99') await new Promise(resolve => { window.releaseObsoleteSearch = resolve; });
          if (window.failResearch) throw new Error('MPStats временно недоступен');
          if (window.partialResearch) return {niche: 'Термосы', note: 'Часть данных недоступна.', items: [{sku: '102', title: 'Свежий аналог'}]};
          return { niche: 'Термосы', items: [{ sku: args[0] || '101', title: 'Тестовый аналог', brand: 'Учебный бренд', seller: 'Тестовый продавец', price: 500, photos: 3 }] };
        },
      } } };
    });
    await page.route('**/*', async route => {
      const url = new URL(route.request().url());
      if (!url.href.startsWith(site)) return route.abort();
      if (url.pathname === '/api/files/search') return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [] } });
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
      return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
    });
    const open = async () => {
      await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
      await page.getByRole('tab', { name: 'Новая карточка' }).click();
      await expect(page.getByRole('heading', { name: 'Новая карточка Ozon' })).toBeVisible();
    };
    await page.goto(site);
    const importPreview = page.getByRole('dialog', { name: 'Аналог Ozon для черновика' });
    const draftStorage = () => page.evaluate(() => localStorage.getItem('ozon-card-draft-v1'));
    await expect(importPreview).toContainText('Ozon SKU 303');
    await expect(page.locator('#markets-view')).toBeHidden();
    assert.equal(await draftStorage(), null);
    await page.keyboard.press('Escape');
    await expect(importPreview).toBeHidden();
    assert.equal(await draftStorage(), null);
    await page.evaluate(() => window.receiveOzonPreview('404'));
    await expect(importPreview).toContainText('Ozon SKU 404');
    await expect(page.getByRole('button', { name: 'Отмена', exact: true })).toBeFocused();
    assert.equal(await draftStorage(), null);
    await importPreview.getByRole('button', { name: 'Сохранить ссылку в источниках' }).click();
    await expect(importPreview).toBeHidden();
    assert.match(await draftStorage(), /"sku":"404"/);
    await page.evaluate(() => window.releaseDraftModules());
    await expect(page.getByRole('heading', { name: 'Новая карточка Ozon' })).toBeVisible();
    const editor = page.locator('#mk-draft-editor'), own = page.locator('#mk-draft-own'), research = page.locator('#mk-draft-research');
    const savedAnalogs = editor.getByRole('region', { name: 'Аналоги в черновике' });
    const imported = savedAnalogs.getByRole('listitem').filter({ hasText: 'SKU: 404' });
    const lookup = imported.getByRole('button', { name: 'Найти данные в MPStats' });
    await expect(lookup).toBeFocused();
    assert.deepEqual(await page.evaluate(() => window.draftRequests), []);
    assert.equal(await page.evaluate(() => window.draftNicheCalls), 0);
    await lookup.click();
    await expect(research.getByRole('button', { name: 'Тестовый аналог' })).toBeVisible();
    assert.equal(await page.evaluate(() => window.draftNicheCalls), 0);
    await expect(imported).toContainText('Сохранена ссылка');
    await research.getByRole('button', { name: 'Добавить данные аналога в черновик' }).click();
    await expect(imported).toContainText('Учебный бренд');
    await expect(imported.getByRole('button', { name: 'Найти данные в MPStats' })).toHaveCount(0);
    assert.equal((await editor.getByLabel('Ссылки и примечания к источникам').inputValue()).match(/product\/404/g)?.length, 1);
    await editor.getByLabel('Название', { exact: true }).fill('Название нового товара');
    await own.getByLabel('Искать по').selectOption('article');
    await own.getByLabel('SKU или артикул').fill('OLD-12');
    await own.getByRole('button', { name: 'Загрузить товар' }).click();
    await expect(own.getByRole('status')).toContainText('Тестовый магазин');
    await own.getByRole('checkbox', { name: /Цвет/ }).uncheck();
    await own.getByRole('button', { name: 'Заполнить выбранные пустые поля' }).click();
    await expect(editor.getByLabel('Название', { exact: true })).toHaveValue('Название нового товара');
    await expect(editor.getByLabel('Артикул нового товара')).toHaveValue('');
    await expect(editor.getByLabel('Цвет')).toHaveValue('');
    await expect(editor.getByLabel('Вес с упаковкой')).toHaveValue('250 g');
    await expect(editor.getByLabel('Описание')).toHaveValue('Описание своего товара');
    await own.getByLabel('Искать по').selectOption('sku');
    await own.getByLabel('SKU или артикул').fill('1234');
    await own.getByRole('button', { name: 'Загрузить товар' }).click();
    await expect(own.getByRole('status')).toContainText('Ozon Seller');

    const reference = research.getByLabel('SKU или ссылка на товар Ozon');
    const find = research.getByRole('button', { name: 'Найти аналоги' });
    await reference.fill('https://www.ozon.ru/product/termos-99/');
    await find.click();
    await expect.poll(() => page.evaluate(() => typeof window.releaseObsoleteSearch)).toBe('function');
    await reference.fill('');
    await research.getByLabel('Ниша MPStats').focus();
    await expect(research.getByLabel('Ниша MPStats')).toHaveAttribute('list', 'mk-draft-niche-paths');
    await expect(research.locator('#mk-draft-niche-paths option')).toHaveCount(2);
    await research.getByLabel('Выбрать нишу из списка').selectOption('Термосы');
    await expect(research.getByLabel('Ниша MPStats')).toHaveValue('Термосы');
    await research.getByLabel('Слова в названии аналога').fill('термос');
    await find.click();
    const analogLink = research.getByRole('button', { name: 'Тестовый аналог' });
    await expect(analogLink).toHaveAttribute('data-open-url', 'https://www.ozon.ru/product/101/');
    await page.evaluate(() => window.releaseObsoleteSearch());
    await expect(analogLink).toHaveAttribute('data-open-url', 'https://www.ozon.ru/product/101/');
    await expect(analogLink).toHaveClass('lnk');
    await analogLink.click();
    await expect.poll(() => page.evaluate(() => window.openedDraftAnalog)).toBe('https://www.ozon.ru/product/101/');
    const addAnalog = research.getByRole('button', { name: 'Добавить данные аналога в черновик' });
    await page.evaluate(() => {
      const persist = Storage.prototype.setItem;
      Storage.prototype.setItem = function (key, data) {
        if (key === 'ozon-card-draft-v1' && data.includes('"sku":"101"')) throw new DOMException('Test quota', 'QuotaExceededError');
        return persist.call(this, key, data);
      };
      window.restoreDraftStorage = () => { Storage.prototype.setItem = persist; };
    });
    await addAnalog.click();
    await expect(research.getByRole('status')).toContainText('Не удалось сохранить черновик');
    await expect(editor.getByLabel('Ссылки и примечания к источникам')).not.toHaveValue(/product\/101/);
    await page.evaluate(() => window.restoreDraftStorage());
    await addAnalog.click();
    await expect(research.getByRole('status')).toHaveText('Данные аналога сохранены в черновике.');
    await expect(editor.getByLabel('Ссылки и примечания к источникам')).toHaveValue(/Ozon Seller[\s\S]+ozon\.ru\/product\/101/);
    await expect(savedAnalogs.getByRole('listitem').filter({ hasText: 'SKU: 101' })).toContainText('Учебный бренд');
    await expect(savedAnalogs.getByRole('listitem').filter({ hasText: 'SKU: 101' })).toContainText('500 ₽');
    if (output) await savedAnalogs.screenshot({ path: join(output, `ozon-saved-analogs-${width}-${colorScheme}.png`) });
    await editor.getByLabel('Артикул нового товара').fill('NEW-27');
    await editor.getByRole('button', { name: 'Скопировать черновик' }).click();
    await expect(editor.locator('#mk-draft-editor-status')).toContainText('скопирован');
    const state = await page.evaluate(() => ({ calls: window.draftRequests, clipboard: window.copiedDraft }));
    assert.deepEqual(state.calls, [['404', '', ''], ['seller', 'article', 'OLD-12'], ['seller', 'sku', '1234'], ['99', '', ''], ['', 'Термосы', 'термос']]);
    assert.match(state.clipboard, /Артикул: NEW-27/);
    assert.match(state.clipboard, /ozon\.ru\/product\/101/);
    assert.match(state.clipboard, /Тестовый аналог.*SKU: 101.*Бренд: Учебный бренд.*Продавец: Тестовый продавец.*Ниша MPStats: Термосы.*Цена: 500 ₽.*Фото: 3/);
    await research.getByRole('button', { name: 'Добавить данные аналога в черновик' }).click();
    assert.equal((await editor.getByLabel('Ссылки и примечания к источникам').inputValue()).match(/product\/101/g)?.length, 1);
    const handoff = editor.locator('#mk-draft-import-file');
    const downloaded = await downloadOzonAnalog(context);
    await handoff.setInputFiles(downloaded);
    await expect(importPreview).toBeVisible();
    await expect(handoff).toHaveValue('');
    await expect(editor.getByLabel('Ссылки и примечания к источникам')).not.toHaveValue(/product\/202/);
    await importPreview.getByRole('button', { name: 'Сохранить ссылку в источниках' }).click();
    await expect(editor.getByLabel('Ссылки и примечания к источникам')).toHaveValue(/Аналог Ozon.*SKU: 202/);
    await expect(savedAnalogs.getByRole('listitem').filter({ hasText: 'SKU: 202' })).toContainText('Сохранена ссылка');

    const references = editor.getByLabel('Ссылки и примечания к источникам');
    const onceImported = await references.inputValue();
    await handoff.setInputFiles(downloaded);
    await expect(importPreview).toContainText('Ozon SKU 202');
    await importPreview.getByRole('button', { name: 'Сохранить ссылку в источниках' }).click();
    await expect(importPreview).toBeHidden();
    await expect(references).toHaveValue(onceImported);
    await expect(savedAnalogs.getByRole('listitem').filter({ hasText: 'SKU: 202' })).toHaveCount(1);
    const duplicateNotice = page.locator('#toast');
    await expect(duplicateNotice).toContainText('Аналог уже в источниках');
    const noticeBounds = await duplicateNotice.boundingBox();
    assert.ok(noticeBounds && noticeBounds.x + noticeBounds.width <= width, 'The duplicate notice must fit in the viewport');

    const manualLinks = 'https://ozon.ru/product/test-505/?offer=7#details · https://ozon.ru/product/other-506/';
    const manualSources = onceImported + '\nМоя заметка\n' + manualLinks;
    await references.fill(manualSources);
    await page.evaluate(() => window.receiveOzonPreview('505'));
    await expect(importPreview).toContainText('Ozon SKU 505');
    await importPreview.getByRole('button', { name: 'Сохранить ссылку в источниках' }).click();
    await expect(importPreview).toBeHidden();
    await expect(references).toHaveValue(manualSources);
    await expect(savedAnalogs.getByRole('listitem').filter({ hasText: 'SKU: 505' })).toHaveCount(1);
    await expect(savedAnalogs.getByRole('listitem').filter({ hasText: 'SKU: 506' })).toHaveCount(1);

    await page.evaluate(() => { window.failOwn = true; window.partialResearch = true; });
    await own.getByRole('button', { name: 'Загрузить товар' }).click();
    await expect(own.getByRole('status')).toContainText('Показаны ранее загруженные поля');
    await expect(own.getByRole('checkbox', { name: /Вес с упаковкой.*250/ })).toBeVisible();
    await find.click();
    await expect(research.getByRole('button', { name: 'Свежий аналог' })).toBeVisible();
    await expect(analogLink).toBeVisible();
    await expect(research.getByRole('status')).toContainText('Часть прежних результатов сохранена');
    await page.evaluate(() => { window.failOwn = false; window.partialOwn = true; window.failResearch = true; });
    await own.getByRole('button', { name: 'Загрузить товар' }).click();
    await expect(own.getByRole('checkbox', { name: /Обновлённое название/ })).toBeVisible();
    await expect(own.getByRole('checkbox', { name: /Вес с упаковкой.*250/ })).toBeVisible();
    await find.click();
    await expect(research.getByRole('status')).toContainText('Показаны ранее найденные аналоги');
    await expect(research.getByRole('button', { name: 'Свежий аналог' })).toBeVisible();
    await research.getByLabel('Слова в названии аналога').fill('другой запрос');
    await find.click();
    await expect(research.getByRole('status')).toHaveText('MPStats временно недоступен');
    await expect(analogLink).toHaveCount(0);

    assert.ok(await page.locator('#mk-draft').evaluate(node => node.scrollWidth <= node.clientWidth));
    if (output) await page.screenshot({ path: join(output, `ozon-card-draft-${width}-${colorScheme}.png`) });
    await page.reload();
    await open();
    await expect(savedAnalogs.getByRole('listitem').filter({ hasText: 'SKU: 101' })).toHaveCount(1);
    await expect(savedAnalogs.getByRole('listitem').filter({ hasText: 'SKU: 101' })).toContainText('500 ₽');
    await expect(editor.getByLabel('Артикул нового товара')).toHaveValue('NEW-27');
    await expect(editor.getByLabel('Название', { exact: true })).toHaveValue('Название нового товара');
    await page.getByRole('button', { name: 'Как собрать карточку' }).click();
    await expect(page.getByRole('dialog', { name: 'Новая карточка Ozon' })).toContainText('Поля своего товара');
    assert.deepEqual(errors, []);
    console.log(`${width}px: extension popup and file handoff, native preview, MPStats, draft, reload and help — OK`);
  } catch (error) { console.error(errors); throw error; }
  finally { await context.close(); }
}

(async () => {
  for (const [width, theme] of [[390, 'light'], [1280, 'dark']]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try { await exercise(browser, width, theme); } finally { await browser.close(); }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
