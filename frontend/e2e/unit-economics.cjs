const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });

async function open(browser, width, colorScheme) {
  const page = await browser.newPage({ viewport: { width, height: 900 }, colorScheme, reducedMotion: 'reduce' });
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.addInitScript(() => {
    let runs = 0, accents = { off: [] };
    window.unitRequests = [];
    window.unitExcelRequests = [];
    window.unitPendingPeriods = [];
    window.unitPendingCosts = [];
    const savedCosts = new Map([['test-store', 350], ['other-store', 500]]);
    const seller = { id: 'test-store', name: 'Тестовый кабинет', enabled: true, kind: 'ozon',
      own: true, ok: true, status: 'ключ в Связке ключей', detail: 'Client-Id fixture', usedBy: [] };
    const otherSeller = { ...seller, id: 'other-store', name: 'Другой кабинет' };
    const advertiser = { ...seller, id: 'test-ads', name: 'Рекламный кабинет', kind: 'ozon-ads' };
    window.imageRequests = [];
    window.imageSaves = [];
    window.imageSettingsReads = 0;
    let imageSettings = { url: '', model: '', hasKey: false };
    const values = { ordered: 3, orderedSum: 3000, buyout: 1, boughtOut: 3, boughtSum: 3000, cancel: 0,
      cancelled: 0, refuse: 0, refused: 0, stock: 9, delivered: 3, returned: 0, onAccount: 1850 };
    const cabinet = (id = seller.id) => ({
      source: 'ozon', path: id, file: id === seller.id ? seller.name : otherSeller.name, period: '01.11–07.11', periodDays: 7,
      from: window.unitReloadFrom || (window.unitOtherYear ? '2027-11-01' : '2026-11-01'),
      to: window.unitOtherYear ? '2027-11-07' : '2026-11-07',
      windowFrom: window.unitOtherYear ? '2027-10-01' : '2026-10-01',
      windowTo: window.unitOtherYear ? '2027-11-07' : '2026-11-07',
      counts: {}, hints: {}, problems: [], total: values,
      products: [{ ...values, name: 'Тестовый товар', sku: '11', article: 'test-11', scheme: 'FBO', avgPrice: 1000, reviews: 0, issues: [],
        money: { hasCost: true, unitCost: savedCosts.get(id), sales: 3000, units: 3, commission: -450, delivery: -400, partners: 0, other: 0, total: 2150 },
        unitExpenses: { logistics: ++runs === 1 ? 101.15 : 140, commission: 15, acquiring: 0, returns: 30 } },
      { ...values, ordered: 2, name: 'Тестовый комплект', sku: '22', article: 'test-22', scheme: 'FBO', avgPrice: 900, reviews: 0, issues: [] }],
    });
    window.go = { main: { App: {
      Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [],
      Modules: async () => [{ id: 'markets', enabled: true }], Accents: async () => accents,
      SetAccents: async next => { accents = next; }, UpdateState: async () => ({}), ServerStates: async () => [],
      IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }), MarketsRead: async () => ({}),
      Connections: async () => {
        const rows = [seller, ...(window.unitExtraCabinet ? [otherSeller] : []), ...(window.unitAdSpend ? [advertiser] : [])];
        if (window.unitHoldConnections) {
          window.unitHoldConnections = false;
          await new Promise(resolve => { window.finishUnitConnections = resolve; });
        }
        return rows;
      },
      MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания <Зимняя>' }],
      MarketsOzonAdsLast: async () => ({
        campaign: '42', model: 'CPC', from: window.unitAdFrom || '2026-11-01', to: '2026-11-07', loadedAt: '2026-11-08T12:00:00Z',
        rows: [{ sku: window.unitAdSKU || '11', spend: String(window.unitAdSpend), soldUnits: 2, sales: '1500.00' }],
      }),
      MarketsOzonAdsProfitability: async (rows, sku) => {
        window.transferredCostRequest = [rows, sku];
        const result = { outcome: 'recoups', spend: '300.00', sales: '1500.00', contributionBeforeAds: '475.94', profitAfterAds: '175.94' };
        return { product: result, campaign: result };
      },
      MarketsOzon: async id => cabinet(id),
      CheckConnection: async () => ({ ok: true, note: 'Доступ подтвержден' }),
      MarketsOzonLast: async id => {
        if (!window.unitDelayRestore) return cabinet(id);
        return new Promise(resolve => { window.unitFinishCachedCabinet = () => resolve(cabinet(id)); });
      },
      MarketsSetCost: (id, article, value) => new Promise(resolve => {
        window.unitPendingCosts.push({ id, article, value, finish: () => {
          savedCosts.set(id, Number(value));
          resolve(Number(value));
        } });
      }),
      MarketsOzonPeriod: (path, from, to) => new Promise((resolve, reject) => {
        const snapshot = { ...cabinet(), path, from, to, period: 'Устаревший ответ периода' };
        window.unitPendingPeriods.push({ resolve: () => resolve(snapshot), reject });
      }),
      MarketsOzonUnitPrice: async (cabinet, article) => {
        window.unitPriceRequest = [cabinet, article];
        if (window.unitPriceHangs) return new Promise(resolve => { window.finishStaleUnitPrice = resolve; });
        if (window.unitPriceUnavailable) throw new Error('Цены Ozon временно недоступны');
        return window.unitFreshPrice || '875.00';
      },
      MarketsUnitReturnReserve: async value => {
        const normalized = value.replace(/[\s₽]/g, '').replace(',', '.');
        if (!/^\d+(?:\.\d{1,2})?$/.test(normalized)) return '';
        return String(Math.ceil(Math.round(Number(normalized) * 100) / 2) / 100);
      },
      MarketsUnitEconomics: async fields => {
        window.unitRequests.push(fields);
        if (fields.cost === '0' && fields.commission === '100') {
          return { profit: '-125.00', margin: '-12.50', roiUnavailable: 'себестоимость равна нулю',
            breakEvenReason: 'сумма процентных расходов составляет 100% или больше' };
        }
        return { profit: '390.00', margin: '39.00', roi: '111.43', breakEven: '540.01', costBeforeAds: '512.03' };
      },
      MarketsUnitEconomicsExcel: async request => {
        window.unitExcelRequests.push(request);
        return 'fixture.xlsx';
      },
      ChatSettings: async () => ({}),
      SetChatSettings: async () => {},
      ImageSettings: async () => {
        if (++window.imageSettingsReads === 1) {
          return new Promise(resolve => { window.resolveShopImageSettings = () => resolve({ url: '', model: '', hasKey: false }); });
        }
        return imageSettings;
      },
      SetImageSettings: async (url, model, key) => {
        imageSettings = { url, model, hasKey: key === 'only-a-test-key' };
      },
      MarketsPhotos: async () => new Promise(resolve => {
        window.finishOwnPhotoComparison = () => {
          delete window.finishOwnPhotoComparison;
          resolve({ own: [], leaders: [], advice: [], ownCount: 0 });
        };
      }),
      MarketsImageSave: async (data, sku) => {
        window.imageSaves.push({ data, sku });
        if (window.imageSaves.length === 1) await new Promise(resolve => { window.finishOwnSave = resolve; });
        return 'fixture.png';
      },
      MarketsImageGenerate: async (...args) => {
        window.imageRequests.push(args);
        return { data: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/W8sAAAAASUVORK5CYII=',
          cost: '0.07', model: imageSettings.model };
      },
    } } };
  });
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (!url.href.startsWith(site)) return route.abort();
    if (url.pathname === '/api/files/search') return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [] } });
    if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
    if (url.pathname.startsWith('/market-report/')) return route.fulfill({ path: resolve(root, '../../internal/adapter/marketledger/web', url.pathname.slice('/market-report/'.length)) });
    return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
  });
  await page.goto(site);
  return { page, errors };
}

async function verifyOzonErrors(browser, width, scheme) {
  const { page, errors } = await open(browser, width, scheme);
  try {
    const message = 'ключ кабинета «Тестовый кабинет» не принят: проверьте Client-Id и ключ в Ozon Seller → Настройки → Seller API';
    await page.evaluate(message => {
      const app = window.go.main.App;
      const load = app.MarketsOzon;
      app.MarketsOzon = async (...args) => {
        if (!window.unitShopRetry) throw new Error(message);
        await new Promise(resolve => { window.finishOzonShopRetry = resolve; });
        return load(...args);
      };
      app.CheckConnection = async () => {
        if (!window.unitConnRetry) return { ok: false, note: message };
        await new Promise(resolve => { window.finishOzonConnRetry = resolve; });
        return { ok: true, note: 'Доступ подтвержден' };
      };
    }, message);
    await page.clock.install();
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    const shop = page.getByRole('tab', { name: 'Магазин', exact: true });
    await shop.click();
    const load = page.getByRole('button', { name: 'Загрузить из Ozon', exact: true });
    const toast = page.locator('#toast');
    const shopError = page.locator('#sh-load-error');
    await load.click();
    await expect(toast).toHaveClass(/show/);
    await expect(toast).toContainText('Не удалось загрузить кабинет Ozon');
    await expect(shopError).toContainText(message);
    await expect(shopError.locator('strong')).toHaveText('Не удалось загрузить кабинет Ozon');
    await expect(shopError.locator('.dvk-inline-error-dismiss')).toBeVisible();
    if (output) await shopError.screenshot({ path: join(output, `ozon-shop-error-${width}-${scheme}.png`) });
    await page.clock.fastForward(12_100);
    await expect(toast).not.toHaveClass(/show/);
    await page.getByRole('tab', { name: 'Ниша', exact: true }).click();
    await shop.click();
    await expect(shopError).toBeVisible();
    await shopError.getByRole('button', { name: 'Скрыть ошибку' }).click();
    await expect(shopError).toBeHidden();
    await load.click();
    await expect(shopError).toContainText(message);
    await page.evaluate(() => { window.unitShopRetry = true; });
    await load.click();
    await expect.poll(() => page.evaluate(() => !!window.finishOzonShopRetry)).toBe(true);
    await expect(shopError).toContainText(message);
    await page.evaluate(() => window.finishOzonShopRetry());
    await expect(shopError).toBeHidden();
    await expect(toast).toContainText('Загружено из Ozon');
    await expect(toast).toHaveCSS('left', '24px');
    await expect(toast).toHaveCSS('bottom', '24px');
    await expect(page.locator('#sh-progress-t')).not.toContainText('Загружено из Ozon');

    await page.getByRole('button', { name: 'Настройки', exact: true }).click();
    await page.getByRole('button', { name: 'Подключения', exact: true }).click();
    const check = page.locator('[data-conn-check="test-store"]');
    const card = page.locator('[data-conn-name="Тестовый кабинет"]');
    const note = card.locator('.dvk-inline-error');
    await check.click();
    await expect(toast).toHaveAttribute('data-placement', '');
    await expect(toast).toHaveCSS('bottom', '24px');
    await expect(toast).toHaveCSS('left', '24px');
    await expect(note).toContainText(message);
    await expect(note.locator('strong')).toHaveText('Не удалось проверить подключение');
    await expect(card.locator('.mk-cn-st.bad')).toHaveText('ошибка проверки');
    assert.ok(await note.evaluate(el => el.scrollWidth <= el.clientWidth + 1), 'error card must fit its layout');
    if (output) await note.screenshot({ path: join(output, `ozon-connection-error-${width}-${scheme}.png`) });
    await page.clock.fastForward(12_100);
    await expect(toast).not.toHaveClass(/show/);
    await page.locator('[data-conn-name="Тестовый кабинет"]').getByRole('button', { name: 'Скрыть ошибку' }).click();
    await expect(note).toBeHidden();
    await expect(card.locator('.mk-cn-st.bad')).toHaveText('ошибка проверки');
    await check.click();
    await expect(note).toContainText(message);
    await page.evaluate(() => { window.unitConnRetry = true; });
    await check.click();
    await expect.poll(() => page.evaluate(() => !!window.finishOzonConnRetry)).toBe(true);
    await expect(note).toContainText(message);
    await page.evaluate(() => window.finishOzonConnRetry());
    await expect(note).toBeHidden();
    await expect(card.locator('.mk-cn-st.ok')).toHaveText('подключен');
    assert.deepEqual(errors, []);
  } finally {
    await page.close();
  }
}

async function checkShopSplit(page, width, scheme) {
  const query = page.getByRole('searchbox', { name: 'Найти товар' });
  const table = page.locator('#sh-results');
  const detail = page.locator('#sh-card');
  const divider = page.getByRole('separator', { name: 'Ширина таблицы товаров' });
  const toggle = page.locator('#sh-card-toggle');
  const paneWidth = locator => locator.evaluate(element => element.offsetWidth);
  await query.fill('Тестовый');
  await table.getByRole('row', { name: /Тестовый комплект/ }).locator('td').first().click();
  await expect(detail.getByRole('heading', { name: 'Тестовый комплект' })).toBeVisible();
  const expanded = await paneWidth(table);

  if (width > 900) {
    const original = await paneWidth(detail);
    await divider.scrollIntoViewIfNeeded();
    const box = await divider.boundingBox();
    assert.ok(box);
    const x = box.x + box.width / 2, y = Math.min(810, Math.max(24, box.y + 40));
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x - 120, y, { steps: 6 });
    await page.mouse.up();
    assert.ok(await paneWidth(detail) > original + 90);
    assert.ok(await paneWidth(table) < expanded - 90);
    await expect(divider).toBeFocused();
    await page.keyboard.press('ArrowRight');
    assert.equal(await paneWidth(detail), original + 96);
    await expect(divider).toHaveAttribute('aria-valuetext', /Таблица \d+ пикселей, карточка \d+ пикселей/);
    assert.equal(await page.evaluate(() => localStorage.getItem('shop-card-width')), String(original + 96));
    await page.keyboard.press('Home');
    assert.equal(await paneWidth(table), 320);
    await page.keyboard.press('End');
    assert.equal(await paneWidth(detail), 300);
    await page.keyboard.press('ArrowLeft');
    assert.equal(await paneWidth(detail), 324);
  } else {
    await expect(divider).toBeHidden();
    assert.equal(await paneWidth(detail), expanded);
    const tableBox = await table.boundingBox(), detailBox = await detail.boundingBox();
    assert.ok(detailBox.y >= tableBox.y + tableBox.height);
  }

  const adjusted = await paneWidth(detail);
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(detail).toBeHidden();
  await expect(divider).toBeHidden();
  assert.ok(width > 900 ? await paneWidth(table) > expanded : await paneWidth(table) === expanded);
  if (output) await page.screenshot({ path: join(output, `shop-collapsed-${width}-${scheme}.png`) });
  await expect(toggle).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await expect(query).toHaveValue('Тестовый');
  await expect(detail.getByRole('heading', { name: 'Тестовый комплект' })).toBeVisible();
  assert.equal(await paneWidth(detail), adjusted);
  if (output) await page.screenshot({ path: join(output, `shop-expanded-${width}-${scheme}.png`) });

  await query.fill('');
  await table.getByRole('row', { name: /Тестовый товар/ }).locator('td').first().click();
  console.log(`${width}px/${scheme}: таблица, ширина, стрелка и выбранный товар — OK`);
}

async function verifyOwnImage(page, width, scheme) {
  // A background read from Shop is deliberately held while the form is edited.
  await expect.poll(() => page.evaluate(() => !!window.resolveShopImageSettings)).toBe(true);
  await page.getByRole('button', { name: 'Настроить свою модель' }).click();
  await expect.poll(() => page.evaluate(() => window.imageSettingsReads)).toBeGreaterThan(1);
  const provider = page.getByLabel('Модель и шлюз');
  await expect(provider).toBeFocused();
  const defaultExport = page.getByLabel('Предпочтительный формат инфографики');
  await expect(defaultExport).toHaveValue('original');
  await defaultExport.selectOption('ozon');
  const key = page.getByLabel('API-ключ выбранного шлюза');
  await provider.selectOption('openrouter-2');
  await key.fill('only-a-test-key');
  await page.evaluate(async () => {
    window.resolveShopImageSettings();
    await new Promise(requestAnimationFrame);
  });
  await expect(provider).toHaveValue('openrouter-2');
  await expect(key).toHaveValue('only-a-test-key');
  await page.locator('#chat-settings-save').click();
  await expect(page.locator('#img-key-saved')).toBeVisible();
  await expect(key).toHaveValue('');
  await page.getByRole('button', { name: 'Закрыть', exact: true }).click();

  const own = page.getByRole('button', { name: 'Нарисовать своей моделью' });
  await expect(own).toBeDisabled();
  await page.getByLabel('Задание для своей модели').fill('Тестовое задание без запроса во внешний шлюз');
  await expect(own).toBeEnabled();
  await own.click();
  await expect(page.getByText('1 × 1 px')).toBeVisible();
  await expect(page.getByText('Перед загрузкой в Ozon приведите изображение к пропорции 3:4.')).toBeVisible();
  assert.deepEqual(await page.evaluate(() => window.imageRequests), [['test-store', '11', 'Тестовое задание без запроса во внешний шлюз']]);
  const exportFormat = page.getByLabel('Формат файла');
  const source = await page.getByRole('img', { name: 'инфографика своей моделью' }).getAttribute('src');
  const save = page.getByRole('button', { name: 'Сохранить…', exact: true });
  await expect(exportFormat).toHaveValue('ozon');
  await page.getByRole('button', { name: 'Сравнить фото с лидерами', exact: true }).click();
  await expect.poll(() => page.evaluate(() => !!window.finishOwnPhotoComparison)).toBe(true);
  await save.focus();
  await page.keyboard.press('Enter');
  await expect.poll(() => page.evaluate(() => !!window.finishOwnSave)).toBe(true);
  await page.evaluate(() => window.finishOwnPhotoComparison());
  await expect(page.getByRole('button', { name: 'Сравнить еще раз', exact: true })).toBeVisible();
  await expect(save).toBeDisabled();
  await page.evaluate(() => window.finishOwnSave());
  await expect(save).toBeEnabled();
  await expect(save).toBeFocused();
  const first = await page.evaluate(async () => {
    const { data, sku } = window.imageSaves[0];
    const saved = new Image();
    saved.src = data;
    await saved.decode();
    return { sku, width: saved.naturalWidth, height: saved.naturalHeight };
  });
  assert.deepEqual(first, { sku: '11', width: 3, height: 4 });
  await page.getByRole('button', { name: 'Сравнить еще раз', exact: true }).click();
  await expect.poll(() => page.evaluate(() => !!window.finishOwnPhotoComparison)).toBe(true);
  await exportFormat.selectOption('original');
  await page.evaluate(() => window.finishOwnPhotoComparison());
  await expect(page.getByRole('button', { name: 'Сравнить еще раз', exact: true })).toBeVisible();
  await expect(exportFormat).toHaveValue('original');
  await save.click();
  await expect.poll(() => page.evaluate(() => window.imageSaves.length)).toBe(2);
  assert.deepEqual(await page.evaluate(() => window.imageSaves[1]), { data: source, sku: '11' });
  assert.equal(await page.evaluate(() => window.imageRequests.length), 1);
  if (output) {
    await page.getByText('Перед загрузкой в Ozon приведите изображение к пропорции 3:4.').scrollIntoViewIfNeeded();
    await page.screenshot({ path: join(output, `own-image-${width}-${scheme}.png`) });
  }
  console.log(`${width}px/${scheme}: пресет, сохранение черновика, первый запуск и пропорция файла — OK`);
}

async function verifyPeriodBoundaries(page) {
  const form = page.locator('form[data-sh-unit]');
  const calculate = form.getByRole('button', { name: 'Рассчитать' });
  const excel = form.getByRole('button', { name: 'Сохранить Excel' });
  const date = page.locator('#sh-d1');
  const old = await date.inputValue();
  const year = old.slice(0, 4);
  const revised = `${year}-11-02`;
  const reloaded = `${year}-10-22`;
  await calculate.click();
  await expect(excel).toBeEnabled();

  await date.fill(revised);
  const editing = { calculate: await calculate.isDisabled(), excel: await excel.isDisabled() };
  await expect.poll(() => page.evaluate(() => window.unitPendingPeriods.length)).toBe(1);
  await expect(page.locator('#sh-period-status')).toContainText('Применяю выбранные даты');
  await expect(form).toHaveAttribute('aria-busy', 'true');
  const pending = { calculate: await calculate.isDisabled(), excel: await excel.isDisabled() };
  await page.evaluate(() => window.unitPendingPeriods[0].reject(new Error('ошибка тестового периода')));
  await expect(page.locator('#mk-err')).toContainText('ошибка тестового периода');
  const restored = await date.inputValue();
  await expect(excel).toBeEnabled();
  await expect(form).toHaveAttribute('aria-busy', 'false');
  await expect(form.locator('output')).toContainText('390,00');

  // A new request is delayed while a full refresh of the same path succeeds.
  await date.fill(revised);
  await expect.poll(() => page.evaluate(() => window.unitPendingPeriods.length)).toBe(2);
  await page.evaluate(value => { window.unitReloadFrom = value; }, reloaded);
  await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
  await expect(date).toHaveValue(reloaded);
  await page.evaluate(async () => {
    window.unitPendingPeriods[1].resolve();
    await new Promise(requestAnimationFrame);
  });
  assert.deepEqual({
    editing, pending, restored,
    current: await date.inputValue(),
    stale: (await page.locator('#sh-file').textContent()).includes('Устаревший ответ периода'),
  }, {
    editing: { calculate: true, excel: true },
    pending: { calculate: true, excel: true },
    restored: old, current: reloaded, stale: false,
  });
  await expect(excel).toBeDisabled();
  await calculate.click();
  await expect(excel).toBeEnabled();
  assert.equal(await page.evaluate(() => window.unitExcelRequests.length), 1);

  // Changing the selected product during a period request is intentional.
  await date.fill(revised);
  await expect.poll(() => page.evaluate(() => window.unitPendingPeriods.length)).toBe(3);
  await page.locator('#sh-results').getByRole('row', { name: /Тестовый комплект/ }).locator('td').first().click();
  await expect(page.locator('#sh-card').getByRole('heading', { name: 'Тестовый комплект' })).toBeVisible();
  await page.evaluate(() => window.unitPendingPeriods[2].resolve());
  await expect(form).toHaveAttribute('aria-busy', 'false');
  await expect(page.locator('#sh-card').getByRole('heading', { name: 'Тестовый комплект' })).toBeVisible();
  await expect(date).toHaveValue(revised);
  await expect(excel).toBeDisabled();
  await form.locator('[name="cost"]').fill('270');
  await calculate.click();
  await expect(excel).toBeEnabled();
  await excel.click();
  await expect.poll(() => page.evaluate(() => window.unitExcelRequests.length)).toBe(2);
  const current = await page.evaluate(() => window.unitExcelRequests[1]);
  assert.equal(current.product.sku, '22');
  assert.equal(current.product.from, revised);
}

async function verifyCostSaveOrder(browser, width, scheme) {
  const { page, errors } = await open(browser, width, scheme);
  try {
    await page.evaluate(() => { window.unitExtraCabinet = true; });
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Магазин', exact: true }).click();
    const load = page.getByRole('button', { name: 'Загрузить из Ozon', exact: true });
    const sellers = page.locator('#sh-cab');
    const cost = page.locator('[data-sh-cost="test-11"]');
    const changeCost = value => cost.evaluate((input, value) => {
      input.value = value;
      input.dispatchEvent(new Event('change', { bubbles: true }));
    }, value);
    const calls = () => page.evaluate(() => window.unitPendingCosts.map(({ id, article, value }) => [id, article, value]));
    const finish = index => page.evaluate(index => window.unitPendingCosts[index].finish(), index);

    await load.click();
    await expect(cost).toHaveValue('350');
    await changeCost('420');
    await expect.poll(calls).toEqual([['test-store', 'test-11', '420']]);
    await sellers.selectOption('other-store');
    await load.click();
    await expect(cost).toHaveValue('500');
    await finish(0);
    await expect(cost).toHaveValue('500');

    await sellers.selectOption('test-store');
    await load.click();
    await expect(cost).toHaveValue('420');
    await changeCost('430');
    await changeCost('440');
    await expect.poll(calls).toEqual([
      ['test-store', 'test-11', '420'], ['test-store', 'test-11', '430'],
    ]);
    await finish(1);
    await expect.poll(calls).toEqual([
      ['test-store', 'test-11', '420'], ['test-store', 'test-11', '430'], ['test-store', 'test-11', '440'],
    ]);
    await expect(cost).toHaveValue('440');
    await finish(2);
    await expect(cost).toHaveValue('440');
    await load.click();
    await expect(cost).toHaveValue('440');
    console.log(`${width}px/${scheme}: позднее сохранение привязано к кабинету, записи по артикулу идут по порядку — OK`);
    await verifyCPCReportRevision(page, width, scheme);
    await verifyCachedCabinetDoesNotOverrideSelection(page, width, scheme);
    assert.deepEqual(errors, []);
  } finally {
    await page.close();
  }
}

async function verifyShopInputRaces(browser, width, scheme) {
  const { page, errors } = await open(browser, width, scheme);
  try {
    await page.evaluate(() => { window.unitExtraCabinet = true; });
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Магазин', exact: true }).click();
    const sellers = page.locator('#sh-cab');
    const load = page.locator('#sh-ozon');
    await expect(sellers).toBeVisible();
    await page.evaluate(() => {
      const app = window.go.main.App;
      const connections = app.Connections;
      const marketsOzon = app.MarketsOzon;
      window.unitPendingConnections = [];
      window.unitShopLoads = [];
      app.Connections = () => new Promise(resolve => {
        window.unitPendingConnections.push(async () => resolve(await connections()));
      });
      app.MarketsOzon = (...args) => {
        window.unitShopLoads.push(args[0]);
        return marketsOzon(...args);
      };
    });
    const lookups = () => page.evaluate(() => window.unitPendingConnections.length);
    const loads = () => page.evaluate(() => window.unitShopLoads);
    const lookupDone = index => page.evaluate(index => window.unitPendingConnections[index](), index);
    const firstCost = page.locator('[data-sh-cost="test-11"]');

    await sellers.selectOption('test-store');
    await load.click();
    await expect.poll(lookups).toBe(1);
    await sellers.selectOption('other-store');
    await load.click();
    await expect.poll(lookups).toBe(2);
    await lookupDone(1);
    await expect(firstCost).toHaveValue('500');
    await expect(load).toBeEnabled();
    await lookupDone(0);
    assert.deepEqual(await loads(), ['other-store']);
    await expect(sellers).toHaveValue('other-store');

    await firstCost.fill('420');
    await page.locator('#sh-q').focus();
    await expect.poll(() => page.evaluate(() => window.unitPendingCosts.length)).toBe(1);
    await page.getByRole('row', { name: /Тестовый комплект/ }).locator('td').first().click();
    const secondCost = page.locator('[data-sh-cost="test-22"]');
    await secondCost.fill('999');
    await page.evaluate(() => window.unitPendingCosts[0].finish());
    await expect(secondCost).toBeFocused();
    await expect(secondCost).toHaveValue('999');
    await page.locator('#sh-q').focus();
    await expect.poll(() => page.evaluate(() => window.unitPendingCosts.map(({ id, article, value }) => [id, article, value]))).toEqual([
      ['other-store', 'test-11', '420'], ['other-store', 'test-22', '999'],
    ]);
    await page.evaluate(() => window.unitPendingCosts[1].finish());
    await expect(secondCost).toHaveValue('999');

    await secondCost.fill('1000');
    await page.locator('#sh-q').focus();
    await expect.poll(() => page.evaluate(() => window.unitPendingCosts.length)).toBe(3);
    await secondCost.fill('1010');
    await page.evaluate(() => window.unitPendingCosts[2].finish());
    await expect(secondCost).toBeFocused();
    await expect(secondCost).toHaveValue('1010');
    await page.locator('#sh-q').focus();
    await expect.poll(() => page.evaluate(() => window.unitPendingCosts.at(-1)?.value)).toBe('1010');
    await page.evaluate(() => window.unitPendingCosts[3].finish());
    await expect(secondCost).toHaveValue('1010');
    assert.deepEqual(errors, []);
    console.log(`${width}px/${scheme}: поздний список кабинетов и сохранение другого артикула — OK`);
  } finally {
    await page.close();
  }
}

async function verifyShopSnapshotsKeepSavedCost(browser, width, scheme) {
  const { page, errors } = await open(browser, width, scheme);
  try {
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Магазин', exact: true }).click();
    const load = page.locator('#sh-ozon');
    await load.click();
    const cost = page.locator('[data-sh-cost="test-11"]');
    const calculationCost = page.locator('form[data-sh-unit] [name="cost"]');
    const date = page.locator('#sh-d1');
    const pendingPeriods = () => page.evaluate(() => window.unitPendingPeriods.length);
    const saveCost = async (value, index) => {
      await cost.fill(value);
      await page.locator('#sh-q').focus();
      await expect.poll(() => page.evaluate(() => window.unitPendingCosts.length)).toBe(index + 1);
      await page.evaluate(index => window.unitPendingCosts[index].finish(), index);
    };
    await expect(cost).toHaveValue('350');

    await date.fill('2026-11-02');
    await expect.poll(pendingPeriods).toBe(1);
    await date.fill('2026-11-03');
    await expect.poll(pendingPeriods).toBe(2);
    await saveCost('420', 0);
    await expect(cost).toHaveValue('420');
    await page.evaluate(() => window.unitPendingPeriods[0].resolve());
    await expect(page.locator('#sh-period-status')).toContainText('Применяю выбранные даты');
    await page.evaluate(() => window.unitPendingPeriods[1].resolve());
    await expect(page.locator('#sh-period-status')).toBeEmpty();
    await expect(date).toHaveValue('2026-11-03');
    await expect(cost).toHaveValue('420', { timeout: 1000 });
    await expect(calculationCost).toHaveValue('420');

    await page.evaluate(() => {
      const app = window.go.main.App;
      const marketsOzon = app.MarketsOzon;
      app.MarketsOzon = async (...args) => {
        const snapshot = await marketsOzon(...args);
        return new Promise(resolve => { window.unitFinishShopRefresh = () => resolve(snapshot); });
      };
    });
    await load.click();
    await page.waitForFunction(() => typeof window.unitFinishShopRefresh === 'function');
    await saveCost('470', 1);
    await expect(cost).toHaveValue('470');
    await page.evaluate(() => window.unitFinishShopRefresh());
    await expect(load).toBeEnabled();
    await expect(date).toHaveValue('2026-11-01');
    await expect(cost).toHaveValue('470');
    await expect(calculationCost).toHaveValue('470');
    assert.deepEqual(errors, []);
    console.log(`${width}px/${scheme}: себестоимость сохранена при позднем периоде и загрузке кабинета — OK`);
  } finally {
    await page.close();
  }
}

async function verifyCPCReportRevision(page, width, scheme) {
  const ads = page.getByRole('tab', { name: 'Реклама', exact: true });
  const shop = page.getByRole('tab', { name: 'Магазин', exact: true });
  const advertising = page.locator('form[data-sh-unit] [name="advertising"]');
  const transfer = page.getByRole('button', { name: /Взять ДРР кампании/ });
  const advertisingSource = page.locator('[data-sh-unit-source="advertising"]');

  await page.evaluate(() => { window.unitAdSpend = 300; });
  await ads.click();
  await expect(page.locator('#ads-rows')).toContainText('300');
  await shop.click();
  await page.locator('.sh-unit > summary').click();
  await transfer.click();
  await expect(advertising).toHaveValue('10');
  const exportedSource = 'Кабинет «Рекламный кабинет» (test-ads) · Кампания «Кампания <Зимняя>» (#42)';
  const excel = page.getByRole('button', { name: 'Сохранить Excel' });
  const calculate = page.getByRole('button', { name: 'Рассчитать', exact: true });
  const exports = () => page.evaluate(() => window.unitExcelRequests);
  await expect(advertisingSource).toHaveText(exportedSource);
  await calculate.click();
  await excel.click();
  await expect.poll(exports).toHaveLength(1);
  assert.equal((await exports())[0].sources.advertising, exportedSource);

  await page.evaluate(() => { window.unitAdSpend = 450; });
  await ads.click();
  await expect(page.locator('#ads-rows')).toContainText('450');
  await shop.click();
  await expect(advertising).toHaveValue('');
  await expect(advertisingSource).toHaveText('Нет данных');
  await transfer.click();
  await expect(advertising).toHaveValue('15');
  await expect(excel).toBeDisabled();
  await advertising.fill('7');
  await expect(advertisingSource).toHaveText('Вручную');
  await calculate.click();
  await excel.click();
  await expect.poll(exports).toHaveLength(2);
  assert.equal((await exports())[1].sources.advertising, 'Вручную');
  console.log(`${width}px/${scheme}: старый ДРР сбрасывается после замены отчета, новый требует явного выбора — OK`);
}

async function verifyUnitCostTransfer(browser, width, scheme) {
  const { page, errors } = await open(browser, width, scheme);
  try {
    await page.evaluate(() => {
      window.unitAdSpend = 300;
      window.unitExtraCabinet = true;
      Object.defineProperty(navigator, 'clipboard', { value: {
        writeText: async text => { window.transferredCostPrompt = text; },
      } });
    });
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    const shop = page.getByRole('tab', { name: 'Магазин', exact: true });
    const ads = page.getByRole('tab', { name: 'Реклама', exact: true });
    await ads.click();
    await expect(page.locator('#ads-rows')).toContainText('300');
    await shop.click();
    await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
    await page.locator('.sh-unit > summary').click();
    const form = page.locator('form[data-sh-unit]');
    await expect(form.locator('[name="price"]')).toHaveValue('875,00');
    await form.getByRole('button', { name: /Взять ДРР кампании/ }).click();
    await expect(form.locator('[name="advertising"]')).toHaveValue('10');
    await form.getByRole('button', { name: 'Рассчитать', exact: true }).click();
    await expect(form.locator('output')).toContainText('390,00');

    await ads.click();
    const region = page.getByRole('region', { name: 'Окупаемость рекламы' });
    const offer = region.getByRole('button', { name: 'Взять затраты из юнит-экономики' });
    const cost = region.getByLabel('Затраты без рекламы, ₽ за шт.');
    await expect(offer).toBeVisible();
    await expect(region).toContainText('Тестовый кабинет');
    await expect(cost).toHaveValue('');
    await cost.fill('222');
    await expect(cost).toHaveValue('222');
    await offer.click();
    await expect(cost).toHaveValue('512,03');
    await expect(cost).toBeFocused();
    await expect(offer).toBeHidden();
    await expect(region).toContainText('Из юнит-экономики магазина «Тестовый кабинет»');
    await region.getByRole('button', { name: 'Рассчитать окупаемость' }).click();
    await expect(region).toContainText('175,94 ₽');
    const [rows, sku] = await page.evaluate(() => window.transferredCostRequest);
    assert.equal(rows[0].costPerUnit, '512,03');
    assert.equal(sku, '11');
    await region.getByRole('button', { name: 'Скопировать вопрос для чата' }).click();
    const prompt = await page.evaluate(() => window.transferredCostPrompt);
    assert.match(prompt, /Кампания 42.*2026-11-01.*2026-11-07/);
    assert.match(prompt, /SKU 11/);
    assert.match(prompt, /512,03 ₽.*Тестовый кабинет/);
    assert.match(prompt, /175,94 ₽/);
    if (output) await region.screenshot({ path: join(output, `cpc-unit-cost-transfer-${width}-${scheme}.png`) });
    await cost.fill('250');
    await expect(region.getByText('Из юнит-экономики магазина «Тестовый кабинет»')).toBeHidden();
    await expect(offer).toBeVisible();

    await shop.click();
    await page.evaluate(() => { window.unitAdFrom = '2026-11-02'; });
    await ads.click();
    await expect(region).toContainText('2026-11-02');
    await expect(offer).toBeHidden();
    await expect(cost).toHaveValue('');

    await shop.click();
    await page.evaluate(() => { window.unitAdFrom = ''; window.unitAdSKU = '22'; });
    await ads.click();
    await expect(region).toContainText('SKU 22');
    await expect(offer).toBeHidden();

    await shop.click();
    await page.locator('#sh-cab').selectOption('other-store');
    await page.evaluate(() => { window.unitAdSKU = '11'; });
    await ads.click();
    await expect(region).toContainText('SKU 11');
    await expect(offer).toBeHidden();
    assert.deepEqual(errors, []);
    console.log(`${width}px/${scheme}: затраты перенесены вручную, чужие SKU, период и кабинет отклонены — OK`);
  } finally {
    await page.close();
  }
}

async function verifyCachedCabinetDoesNotOverrideSelection(page, width, scheme) {
  await page.addInitScript(() => {
    window.unitExtraCabinet = true;
    window.unitDelayRestore = true;
  });
  await page.reload();
  await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
  await page.getByRole('tab', { name: 'Магазин', exact: true }).click();
  await page.waitForFunction(() => typeof window.unitFinishCachedCabinet === 'function');
  const sellers = page.locator('#sh-cab');
  const cost = page.locator('[data-sh-cost="test-11"]');
  await sellers.selectOption('other-store');
  await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
  await expect(cost).toHaveValue('500');
  await page.evaluate(() => window.unitFinishCachedCabinet());
  await expect(sellers).toHaveValue('other-store');
  await expect(cost).toHaveValue('500');
  console.log(`${width}px/${scheme}: позднее открытие кэша не заменяет выбранный кабинет — OK`);
}

async function verifyPriceSettingsFocusAfterRefresh(browser, width, scheme) {
  const { page } = await open(browser, width, scheme);
  try {
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Магазин', exact: true }).click();
    await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
    await checkShopSplit(page, width, scheme);
    await page.locator('.sh-unit > summary').click();
    const form = page.locator('form[data-sh-unit]');
    const price = form.locator('[name="price"]');
    await expect(price).toHaveValue('875,00');
    await price.fill('900');
    await page.evaluate(() => { window.unitPriceUnavailable = true; });
    await form.getByRole('button', { name: 'Обновить цену из Ozon' }).click();
    const connection = form.getByRole('button', { name: 'Открыть подключение Ozon' });
    await expect(connection).toBeVisible();
    await page.getByRole('button', { name: 'Сравнить фото с лидерами', exact: true }).click();
    await expect.poll(() => page.evaluate(() => !!window.finishOwnPhotoComparison)).toBe(true);
    await connection.click();
    await expect(page.locator('#conn-list [data-conn-check="test-store"]')).toBeFocused();
    await page.evaluate(() => window.finishOwnPhotoComparison());
    await expect(page.getByRole('button', { name: 'Сравнить еще раз', exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Закрыть', exact: true }).click();
    await expect(connection).toBeFocused();
    await expect(price).toHaveValue('900');
    console.log(`${width}px/${scheme}: переход и восстановление фокуса после обновления карточки — OK`);
  } finally {
    await page.close();
  }
}

async function run(browser, width, scheme) {
  const { page, errors } = await open(browser, width, scheme);
  try {
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Магазин', exact: true }).click();
    await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
    await checkShopSplit(page, width, scheme);
    await page.locator('.sh-unit > summary').click();
    const form = page.locator('form[data-sh-unit]');
    const field = name => form.locator(`[name="${name}"]`);
    const source = name => form.locator(`[data-sh-unit-source="${name}"]`);
    await expect(field('price')).toHaveValue('875,00');
    await expect(source('price')).toHaveText('Цены на товары · Ozon Seller');
    await form.getByLabel('Цена на сайте, ₽').fill('799,50');
    await expect(field('price')).toHaveValue('875,00');
    assert.deepEqual(await page.evaluate(() => window.unitPriceRequest), ['test-store', 'test-11']);
    const loadPrice = form.getByRole('button', { name: 'Обновить цену из Ozon' });
    const priceStatus = form.locator('[data-sh-unit-price-status]');
    const connection = form.getByRole('button', { name: 'Открыть подключение Ozon' });
    await expect(connection).toBeHidden();
    await page.evaluate(() => { window.unitPriceUnavailable = true; window.unitExtraCabinet = true; });
    await loadPrice.click();
    await expect(priceStatus).toContainText('Оставлена последняя полученная цена');
    await expect(field('price')).toHaveValue('875,00');
    await expect(source('price')).toHaveText('Последняя полученная цена · Ozon Seller');
    await expect(connection).toBeVisible();
    await connection.click();
    await expect(page.getByRole('heading', { name: 'Подключения', exact: true })).toBeVisible();
    await expect(page.locator('#conn-list [data-conn-check="test-store"]')).toBeFocused();
    await expect(page.locator('#conn-list [data-conn-check="other-store"]')).toBeVisible();
    if (output) await page.screenshot({ path: join(output, `ozon-price-recovery-${width}-${scheme}.png`) });
    await page.getByRole('button', { name: 'Закрыть', exact: true }).click();
    await expect(connection).toBeFocused();
    await expect(field('price')).toHaveValue('875,00');
    await expect(form.getByLabel('Цена на сайте, ₽')).toHaveValue('799,50');
    await page.evaluate(() => { window.unitHoldConnections = true; });
    await connection.click();
    await expect.poll(() => page.evaluate(() => !!window.finishUnitConnections)).toBe(true);
    await page.getByRole('button', { name: 'Закрыть', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Подключения', exact: true })).toBeHidden();
    await expect(connection).toBeFocused();
    await page.getByRole('button', { name: 'Настройки', exact: true }).click();
    await page.locator('#settings [data-go="conn"]').click();
    const otherCabinet = page.locator('#conn-list [data-conn-check="other-store"]');
    await expect(otherCabinet).toBeVisible();
    await otherCabinet.focus();
    await page.evaluate(async () => {
      window.finishUnitConnections();
      await new Promise(requestAnimationFrame);
      await new Promise(requestAnimationFrame);
    });
    await expect(otherCabinet).toBeFocused();
    await page.getByRole('button', { name: 'Закрыть', exact: true }).click();
    await page.evaluate(() => { window.unitExtraCabinet = false; });
    await page.clock.install();
    await page.evaluate(() => { window.unitPriceUnavailable = false; window.unitPriceHangs = true; });
    await loadPrice.click();
    await expect(loadPrice).toBeDisabled();
    await page.clock.fastForward(21_000);
    await expect(priceStatus).toContainText('Не удалось дождаться цены');
    await expect(loadPrice).toBeEnabled();
    await expect(field('price')).toHaveValue('875,00');
    await field('price').fill('900');
    await page.evaluate(() => { window.unitPriceHangs = false; window.unitFreshPrice = '880.00'; });
    await loadPrice.click();
    await expect(priceStatus).toContainText('880,00 ₽');
    await expect(connection).toBeHidden();
    await page.evaluate(() => window.finishStaleUnitPrice('100.00'));
    await expect(field('price')).toHaveValue('900');
    await form.getByRole('button', { name: 'Сбросить ручные правки' }).click();
    await expect(field('price')).toHaveValue('880,00');
    await expect(form.getByLabel('Цена на сайте, ₽')).toHaveValue('799,50');
    await expect(source('price')).toHaveText('Цены на товары · Ozon Seller');
    await expect(field('commission')).toHaveValue('15');
    await expect(field('acquiring')).toHaveValue('0');
    await expect(source('acquiring')).toHaveText('Начисления Ozon за период');
    await expect(field('storage')).toHaveValue('');
    await expect(field('lastMile')).toHaveValue('');
    await expect(source('lastMile')).toHaveText('Нет данных');
    await expect(source('storage')).toHaveText('Нет данных');
    await expect(field('returns')).toHaveValue('50,58');
    await expect(form.locator('[data-sh-unit-returns-fact]')).toContainText('30 ₽');
    await field('logistics').fill('200');
    await expect(field('returns')).toHaveValue('100');
    await field('returns').fill('75');
    await field('lastMile').fill('25');
    await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
    await expect(field('logistics')).toHaveValue('200');
    await expect(field('returns')).toHaveValue('75');
    await expect(field('lastMile')).toHaveValue('25');
    await expect(source('lastMile')).toHaveText('Вручную');
    const excel = form.getByRole('button', { name: 'Сохранить Excel' });
    await expect(excel).toBeDisabled();
    await form.getByRole('button', { name: 'Рассчитать' }).click();
    await expect(form.locator('output')).toContainText('390,00');
    await expect(excel).toBeEnabled();
    await excel.click();
    await expect.poll(() => page.evaluate(() => window.unitExcelRequests.length)).toBe(1);
    const report = await page.evaluate(() => window.unitExcelRequests[0]);
    assert.equal(report.product.sku, '11');
    assert.equal(report.product.period, '01.11–07.11');
    assert.equal(report.product.from, '2026-11-01');
    assert.equal(report.product.to, '2026-11-07');
    assert.equal(report.fields.lastMile, '25');
    assert.equal(report.fields.storage, '');
    assert.equal(report.sources.lastMile, 'Вручную');
    await expect(page.getByText('fixture.xlsx')).toBeVisible();
    if (output) {
      await excel.scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(output, `unit-economics-excel-${width}-${scheme}.png`) });
    }
    const table = page.locator('#sh-results');
    await table.getByRole('row', { name: /Тестовый комплект/ }).locator('td').first().click();
    await page.locator('.sh-unit > summary').click();
    await expect(field('cost')).toHaveValue('');
    await expect(source('cost')).toHaveText('Введите себестоимость и сохраните её в DVK');
    await expect(excel).toBeDisabled();
    await table.getByRole('row', { name: /Тестовый товар/ }).locator('td').first().click();
    await expect(excel).toBeEnabled();
    await expect(form.locator('output')).toContainText('ROI: 111,43 %');
    await expect(form.locator('output')).toContainText('Цена безубыточности: 540,01 ₽');
    await form.getByText('Как считаются ROI и цена безубыточности').click();
    await expect(form.getByText(/одну выкупленную штуку/)).toBeVisible();
    assert.equal(await page.evaluate(() => window.unitRequests.at(-1).returns), '75');
    assert.equal(await page.evaluate(() => window.unitRequests.at(-1).lastMile), '25');
    await page.evaluate(() => { window.unitOtherYear = true; });
    await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
    await expect(field('lastMile')).toHaveValue('25');
    await expect(excel).toBeDisabled();
    await expect(form.locator('output')).toBeEmpty();
    await field('cost').fill('0');
    await expect(excel).toBeDisabled();
    await field('commission').fill('100');
    await form.getByRole('button', { name: 'Рассчитать' }).click();
    await expect(form.locator('output')).toContainText('ROI: — (себестоимость равна нулю)');
    await expect(form.locator('output')).toContainText('Цена безубыточности: — (сумма процентных расходов составляет 100% или больше)');
    assert.equal(await form.locator('output').evaluate(el => el.scrollWidth <= el.clientWidth), true);
    if (output) {
      await form.locator('output').scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(output, `unit-economics-roi-${width}-${scheme}.png`) });
    }
    await form.getByRole('button', { name: 'Сбросить ручные правки' }).click();
    await expect(field('logistics')).toHaveValue('140');
    await expect(field('lastMile')).toHaveValue('');
    await expect(field('returns')).toHaveValue('70');
    await expect(form.locator('output')).toBeEmpty();

    const calculate = form.getByRole('button', { name: 'Рассчитать' });
    const originalGradient = await calculate.evaluate(button => getComputedStyle(button).backgroundImage);
    assert.match(originalGradient, /linear-gradient/);
    await page.locator('#open-prefs').click();
    await page.getByRole('button', { name: 'Оформление', exact: true }).click();
    await page.locator('#look-markets [data-ml="grad"][data-v="emerald"]').click();
    await expect(page.locator('body')).toHaveAttribute('data-mk', 'emerald');
    await page.getByRole('button', { name: 'Закрыть', exact: true }).click();
    const emeraldGradient = await calculate.evaluate(button => getComputedStyle(button).backgroundImage);
    assert.match(emeraldGradient, /linear-gradient/);
    assert.notEqual(emeraldGradient, originalGradient);
    await expect(field('returns')).toHaveValue('70');
    await expect(form).toBeVisible();
    if (output) {
      await form.locator(".sh-unit-fields").scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(output, `unit-economics-${width}-${scheme}.png`) });
    }
    await field('cost').fill('450');
    await expect(source('cost')).toHaveText('Вручную');
    await form.getByRole('button', { name: 'Сохранить себестоимость в DVK' }).click();
    await expect.poll(() => page.evaluate(() => window.unitPendingCosts.at(-1)?.value)).toBe('450');
    assert.deepEqual(await page.evaluate(() => {
      const { id, article, value } = window.unitPendingCosts.at(-1);
      return { id, article, value };
    }), { id: 'test-store', article: 'test-11', value: '450' });
    await page.evaluate(() => window.unitPendingCosts.at(-1).finish());
    await expect(source('cost')).toHaveText('Локальная себестоимость DVK');
    await expect(field('cost')).toHaveValue('450');
    await page.getByRole('button', { name: 'Загрузить из Ozon', exact: true }).click();
    await expect(field('cost')).toHaveValue('450');
    await verifyOwnImage(page, width, scheme);
    await verifyPeriodBoundaries(page);
    console.log(`${width}px/${scheme}: период pending, откат, поздний ответ и выбранный SKU — OK`);
    assert.deepEqual(errors, []);
    console.log(`${width}px/${scheme}: источники, резерв, reload, расчет, сброс и палитра Ozon — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  for (const [width, scheme] of [[390, 'dark'], [1280, 'light']]) {
    for (const scenario of [verifyShopSnapshotsKeepSavedCost, verifyShopInputRaces, verifyCostSaveOrder, verifyUnitCostTransfer, verifyPriceSettingsFocusAfterRefresh, run, verifyOzonErrors]) {
      const browser = await chromium.launch({ executablePath: process.env.DVK_CHROMIUM_BIN,
        args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [] });
      try {
        await scenario(browser, width, scheme);
      } finally {
        await browser.close();
      }
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
