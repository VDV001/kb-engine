const assert = require('node:assert/strict');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const origin = 'https://dvk.test';
const root = resolve(__dirname, '../../desktop/frontend');

async function scenario(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 900 }, reducedMotion: 'reduce' });
  const errors = [];
  page.on('pageerror', error => errors.push(error.stack || error.message));
  try {
    await page.addInitScript(() => {
      const range = { from: '2026-12-01', to: '2026-12-06', loadedAt: '2026-12-07T07:00:00Z' };
      const saved = {
        ...range, campaign: '42', model: 'CPC',
        rows: [{ sku: '101', impressions: 100, clicks: 5, spend: '100.00', orders: 0 }],
      };
      const newer = { ...saved, campaign: '99', rows: [{ ...saved.rows[0], sku: '303' }] };
      const shopValues = { ordered: 12, orderedSum: 1200, stock: 0, buyout: 1, boughtOut: 12, boughtSum: 1200,
        delivered: 12, cancel: 0, cancelled: 0, refuse: 0, refused: 0, returned: 0, reviews: 0 };
      const shopSnapshot = {
        source: 'ozon', path: 'store', file: 'Тестовый магазин', period: '01.12–06.12', periodDays: 6,
        from: range.from, to: range.to, windowFrom: range.from, windowTo: range.to,
        loadedAt: '07.12.2026 10:00', snapshotAt: range.loadedAt, counts: {}, hints: {}, problems: [], total: shopValues,
        products: [{ ...shopValues, sku: '202', name: 'Товар из исходного снимка', issues: [] }],
      };
      const otherRange = { ...range, loadedAt: '2026-12-07T07:01:00Z' };
      const otherShopSnapshot = {
        ...shopSnapshot, path: 'other-store', file: 'Другой магазин', loadedAt: '07.12.2026 10:01',
        snapshotAt: otherRange.loadedAt, total: { ...shopValues, stock: 7 },
        products: [
          { ...shopSnapshot.products[0], name: 'Товар другого магазина', stock: 7 },
          { ...shopSnapshot.products[0], sku: '303', name: 'Товар вне сигнала' },
        ],
      };
      const reference = '0123456789abcdef0123456789abcdef';
      const nextReference = 'ffffffffffffffffffffffffffffffff';
      const events = new Map();
      window.runtime = { EventsOn: (name, callback) => events.set(name, callback) };
      let pendingLink;
      window.openFixtureSummary = () => {
        pendingLink = { summaryId: reference };
        events.get('ozon:handoff')?.();
      };
      window.openPhoneSummaries = () => {
        pendingLink = { summaryId: reference, phone: true };
        events.get('ozon:handoff')?.();
      };
      window.offerSecondPhoneSummary = () => {
        pendingLink = { summaryId: nextReference, phone: true };
        events.get('ozon:handoff')?.();
      };
      const linkServers = [{ id: 'kb-fixture', name: 'Тестовый kb-сервер' }];
      let telegram = { enabled: false, shopId: '', adsId: '', chatId: '', dailyTime: '', timeZone: '', linkServerId: '' };
      let common = { chatId: '', hasToken: false, status: '', lastError: '' };
      let failTelegramRead = true;
      window.telegramTests = 0;
      window.attentionCalls = [];
      window.go = { main: { App: {
        Sources: async () => ({ sources: [], exclude: [] }),
        Tabs: async () => [],
        Modules: async () => [{ id: 'markets', enabled: true }],
        Accents: async () => ({ off: [] }),
        UpdateState: async () => ({}),
        IndexStatus: async () => ({ indexed: 0, skipped: 0 }),
        ServerStates: async () => [],
        Connections: async () => {
          if (window.failAttentionConnections) {
            window.failAttentionConnections = false;
            throw new Error('Тестовый сбой чтения кабинетов');
          }
          return [
            { kind: 'ozon', enabled: true, own: true, ok: true, status: 'подключен', detail: 'Тестовый кабинет', name: 'Тестовый магазин', id: 'store' },
            ...(window.addOtherStore ? [{ kind: 'ozon', enabled: true, own: true, ok: true, status: 'подключен', detail: 'Тестовый кабинет', name: 'Другой магазин', id: 'other-store' }] : []),
            { kind: 'ozon-ads', enabled: true, own: true, ok: true, status: 'подключен', detail: 'Тестовый кабинет', name: 'Тестовая реклама', id: 'ads' },
          ];
        },
        MarketsOzonAttention: async (store, ads) => {
          window.attentionCalls.push([store, ads]);
          const otherStore = store === 'other-store';
          return {
            shop: store ? 'ready' : 'missing', ads: ads ? 'ready' : 'missing',
            adsIncomplete: ads ? 1 : 0, shopIncomplete: 0,
            items: [
              ...(ads ? [{ kind: 'cpc_no_orders', sku: '101', campaign: '42', spend: '100.00', window: range }] : []),
              ...(store ? [{
                kind: 'low_stock', sku: '202', stock: otherStore ? 7 : 0,
                ordersPerDay: 2, window: otherStore ? otherRange : range,
              }] : []),
            ],
          };
        },
        MarketsOzonAdsCampaigns: async () => {
          if (window.failCampaignList) {
            window.failCampaignList = false;
            throw new Error('Тестовый сбой списка кампаний');
          }
          return window.missingOriginalCampaign ? [{ id: '99', title: 'Новая кампания' }] : [{ id: '42', title: 'Тестовая кампания' }, { id: '99', title: 'Новая кампания' }];
        },
        MarketsOzonAdsLast: async () => window.overwriteAdsSnapshot ? newer : saved,
        MarketsOzonLast: async (id) => {
          if (id === 'other-store') return otherShopSnapshot;
          if (window.deferShopRead) {
            return new Promise(resolve => {
              window.finishShopRead = (found) => {
                window.finishShopRead = undefined;
                resolve(found ? shopSnapshot : null);
              };
            });
          }
          return window.overwriteShopSnapshot ? {
            ...shopSnapshot, snapshotAt: '2026-12-07T07:00:30Z',
            products: [{ ...shopSnapshot.products[0], name: 'Товар из новой загрузки', stock: 9 }],
          } : shopSnapshot;
        },
        MarketsOzonAdsReport: async () => new Promise(resolve => {
          window.finishNewReport = () => resolve(newer);
        }),
        MarketsOzonTelegram: async () => {
          if (failTelegramRead) {
            failTelegramRead = false;
            throw new Error('Тестовый сбой чтения Telegram');
          }
          return { ...telegram, chatId: common.chatId, linkServers };
        },
        MarketsOzonSubscriptionSave: async (settings) => {
          window.savedTelegram = settings;
          telegram = settings;
        },
        TelegramConnection: async () => ({ ...common }),
        TelegramConnectionProbe: async () => {},
        TelegramConnectionSave: async ({ chatId, token }) => { common = { ...common, chatId, hasToken: !!token }; },
        TelegramConnectionTest: async () => { window.telegramTests++; common.status = 'Telegram принял тестовое сообщение.'; },
        TakeOzonHandoff: async () => {
          const link = pendingLink;
          pendingLink = undefined;
          return link;
        },
        MarketsOzonTelegramSummary: async (id) => {
          if (window.deferSummary) await new Promise(resolve => { window.finishSummaryRead = resolve; });
          if (id === nextReference) return { shopId: 'store', items: [
            { kind: 'low_stock', sku: '202', stock: 0, ordersPerDay: 2, window: range },
          ] };
          if (id !== reference) throw new Error('Сводка недоступна');
          return { shopId: 'other-store', items: [
            { kind: 'low_stock', sku: '202', stock: 7, ordersPerDay: 2, window: otherRange },
          ] };
        },
      } } };
    });
    await page.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [], sources: [] } });
      return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
    });
    await page.goto(origin);
    const markets = page.getByRole('button', { name: 'Маркеты', exact: true }).first();
    if (!await markets.isVisible()) await page.locator('.hdr-more-btn').click();
    await markets.click();
    await page.evaluate(() => {
      localStorage.setItem('dvk.markets.shop', 'ozon:store');
      window.deferShopRead = true;
    });
    const shopTab = page.getByRole('tab', { name: 'Магазин', exact: true });
    await shopTab.click();
    await expect.poll(() => page.evaluate(() => typeof window.finishShopRead)).toBe('function');
    await shopTab.click();
    await page.evaluate(() => {
      window.deferShopRead = false;
      window.finishShopRead(true);
    });
    const shopGrid = page.locator('#sh-grid');
    await expect(shopGrid).toBeVisible();
    await expect(shopGrid).toContainText('Товар из исходного снимка');

    const tab = page.getByRole('tab', { name: 'Что проверить сегодня' });
    await tab.click();
    const panel = page.locator('#mk-attention');
    const adsChoice = panel.getByLabel('Кабинет рекламы');
    const items = panel.getByRole('listitem');
    await expect(items).toHaveCount(2);
    await expect(items.nth(0)).toContainText('Расход CPC без заказов');
    await expect(items.nth(1)).toContainText('Остаток 0 шт.');
    const status = panel.locator('#attention-status');
    await expect(status).toContainText('Строк с неполными данными: 1');

    const notifications = panel.locator('#attention-telegram');
    await expect(notifications).toBeVisible();
    await notifications.getByText('Уведомления в Telegram').click();
    const telegramStatus = notifications.getByRole('status');
    const save = notifications.getByRole('button', { name: 'Сохранить' });
    const reloadStatus = notifications.getByRole('button', { name: 'Обновить статус' });
    await expect(telegramStatus).toContainText('Тестовый сбой чтения Telegram');
    await expect(save).toBeDisabled();
    await reloadStatus.click();
    await expect(telegramStatus).toContainText('Автоотправка выключена');
    await notifications.getByRole('button', { name: 'Настройки Telegram' }).click();
    const commonCard = page.locator('#conn-telegram-card');
    const token = commonCard.getByLabel('Токен бота');
    await commonCard.getByLabel('ID чата').fill('42');
    await token.fill('123:fixture');
    await expect(commonCard.getByRole('button', { name: 'Сохранить' })).toBeDisabled();
    await commonCard.getByRole('button', { name: 'Отправить тест' }).click();
    await expect(commonCard.getByRole('status')).toContainText('Теперь сохраните');
    await commonCard.getByRole('button', { name: 'Сохранить' }).click();
    await expect(token).toHaveValue('');
    await commonCard.getByRole('button', { name: 'Отправить тест' }).click();
    await expect(commonCard.getByRole('status')).toContainText('Telegram принял тестовое сообщение');
    await page.locator('#close-settings').click();
    await notifications.getByLabel('Магазин для уведомлений').selectOption('store');
    await notifications.getByLabel('Режим доставки').selectOption('daily');
    await notifications.getByLabel('Время сводки').fill('08:30');
    await notifications.getByLabel('Часовой пояс').fill('Asia/Yekaterinburg');
    const linkServer = notifications.getByLabel('Сервер для ссылки');
    await expect(linkServer).toBeVisible();
    await linkServer.selectOption('kb-fixture');
    await notifications.getByLabel('Включить автоотправку').check();
    await reloadStatus.click();
    await expect(notifications.getByLabel('Время сводки')).toHaveValue('08:30');
    await save.click();
    await expect(telegramStatus).toContainText('Настройки сохранены');
    assert.deepEqual(await page.evaluate(() => window.savedTelegram), {
      enabled: true, shopId: 'store', adsId: '',
      dailyTime: '08:30', timeZone: 'Asia/Yekaterinburg', linkServerId: 'kb-fixture',
    });
    assert.equal(await page.evaluate(() => window.telegramTests), 1);
    await adsChoice.selectOption('');
    await expect(items).toHaveCount(1);
    await expect(items.first()).toContainText('SKU 202');
    await adsChoice.selectOption('ads');
    await panel.getByRole('button', { name: 'Открыть отчёт CPC' }).click();
    await expect(page.locator('#ads-cab')).toHaveValue('ads');
    await expect(page.locator('#ads-campaign')).toHaveValue('42');
    await expect(page.locator('#ads-q')).toHaveValue('101');
    assert.deepEqual(await page.evaluate(() => window.attentionCalls), [['store', 'ads'], ['store', ''], ['store', 'ads']]);

    await page.evaluate(() => { window.failAttentionConnections = true; });
    await tab.click();
    await expect(status).toContainText('Кабинеты не удалось прочитать');
    await expect(items).toHaveCount(0);
    const retry = panel.getByRole('button', { name: 'Проверить отчёты' });
    await expect(retry).toBeEnabled();
    await retry.click();
    await expect(adsChoice).toHaveValue('ads');
    await expect(items).toHaveCount(2);
    assert.deepEqual(await page.evaluate(() => window.attentionCalls), [['store', 'ads'], ['store', ''], ['store', 'ads'], ['store', 'ads']]);

    const openReport = panel.getByRole('button', { name: 'Открыть отчёт CPC' });
    await openReport.click();
    await page.locator('#ads-campaign').selectOption('99');
    await page.locator('#ads-load').click();
    await expect.poll(() => page.evaluate(() => typeof window.finishNewReport)).toBe('function');
    await tab.click();
    await openReport.click();
    await expect(page.locator('#ads-campaign')).toHaveValue('42');
    await expect(page.locator('#ads-q')).toHaveValue('101');
    await page.evaluate(() => window.finishNewReport());
    await expect(page.locator('#ads-campaign')).toHaveValue('42');

    await page.evaluate(() => { window.missingOriginalCampaign = true; });
    await tab.click();
    await openReport.click();
    await expect(page.locator('#ads-campaign')).toHaveValue('42');
    await expect(page.locator('#ads-summary')).toBeVisible();
    await expect(page.locator('#ads-load')).toBeDisabled();
    await page.evaluate(() => { window.missingOriginalCampaign = false; });

    await page.evaluate(() => { window.failCampaignList = true; });
    await tab.click();
    await openReport.click();
    await expect(page.locator('#ads-note')).toContainText('Тестовый сбой списка кампаний');
    await expect(page.locator('#ads-q')).toHaveValue('101');
    const reportTable = page.locator('#ads-result');
    const reportRows = page.locator('#ads-rows th');
    await expect(reportTable).toBeVisible();
    await expect(reportRows).toHaveText([/101/]);
    await page.evaluate(() => { window.overwriteAdsSnapshot = true; });
    await page.locator('#ads-retry').click();
    await expect(page.locator('#ads-campaign')).toHaveValue('42');
    await expect(page.locator('#ads-q')).toHaveValue('101');
    await expect(reportTable).toBeVisible();
    await expect(reportRows).toHaveText([/101/]);

    await tab.click();
    await openReport.click();
    await expect(page.locator('#ads-note')).toContainText('Исходный отчёт CPC уже заменён');
    await expect(page.locator('#ads-q')).toHaveValue('');
    await expect(page.locator('#ads-summary')).toBeHidden();
    await expect(reportTable).toBeHidden();

    await tab.click();
    const openStock = panel.getByRole('button', { name: 'Открыть товар' });
    await openStock.click();
    await expect(shopGrid).toBeVisible();
    await expect(page.locator('#sh-q')).toHaveValue('202');
    await expect(shopGrid).toContainText('Товар из исходного снимка');

    await page.evaluate(() => { window.overwriteShopSnapshot = true; });
    await tab.click();
    await openStock.click();
    await expect(page.locator('#mk-err')).toContainText('Исходный снимок магазина уже заменён или недоступен');
    await expect(shopGrid).toBeHidden();
    await expect(page.locator('#sh-q')).toHaveValue('');

    await page.evaluate(() => { window.addOtherStore = window.deferShopRead = true; });
    await tab.click();
    await openStock.click();
    await expect.poll(() => page.evaluate(() => typeof window.finishShopRead)).toBe('function');
    const shopChoice = page.locator('#sh-cab');
    await shopChoice.selectOption('other-store');
    await page.evaluate(async () => {
      window.finishShopRead(true);
      await new Promise(requestAnimationFrame);
    });
    await expect(shopChoice).toHaveValue('other-store');
    await expect(shopGrid).toBeHidden();

    await tab.click();
    await openStock.click();
    await expect.poll(() => page.evaluate(() => typeof window.finishShopRead)).toBe('function');
    await tab.click();
    await expect(items).toHaveCount(2);
    await page.evaluate(async () => {
      window.finishShopRead(false);
      await new Promise(requestAnimationFrame);
    });
    await expect(page.locator('#mk-err')).toBeHidden();

    await page.evaluate(() => { window.deferShopRead = window.overwriteShopSnapshot = false; });
    const attentionShopChoice = panel.getByLabel('Кабинет магазина');
    await attentionShopChoice.selectOption('other-store');
    const stockSignal = items.filter({ hasText: 'SKU 202' });
    const openSelectedStock = stockSignal.getByRole('button', { name: 'Открыть товар' });
    await expect(stockSignal).toContainText('Остаток 7 шт.');
    await openSelectedStock.click();
    await expect(shopChoice).toHaveValue('other-store');
    await expect(page.locator('#sh-q')).toHaveValue('202');
    await expect(page.locator('#sh-table tbody tr')).toHaveCount(1);
    await expect(page.locator('#sh-card').getByRole('heading', { name: 'Товар другого магазина', exact: true })).toBeVisible();
    await tab.click();
    await attentionShopChoice.selectOption('store');
    await expect(stockSignal).toContainText('Остаток 0 шт.');
    await openSelectedStock.click();
    await expect(shopChoice).toHaveValue('store');
    await expect(shopGrid).toContainText('Товар из исходного снимка');
    await page.evaluate(() => window.openFixtureSummary());
    await expect(tab).toHaveAttribute('aria-selected', 'true');
    await expect(status).toContainText('Сигналы из сводки Telegram');
    await expect(attentionShopChoice).toHaveValue('other-store');
    await expect(items).toHaveCount(1);
    await expect(stockSignal).toContainText('Остаток 7 шт.');
    await openSelectedStock.click();
    await expect(shopChoice).toHaveValue('other-store');
    await expect(shopGrid).toContainText('Товар другого магазина');
    await tab.click();
    await expect(attentionShopChoice).toHaveValue('store');
    await expect(stockSignal).toContainText('Остаток 0 шт.');
    await page.evaluate(() => {
      window.deferSummary = true;
      window.openPhoneSummaries();
    });
    await expect.poll(() => page.evaluate(() => typeof window.finishSummaryRead)).toBe('function');
    await tab.click();
    await expect(stockSignal).toContainText('Остаток 0 шт.');
    await page.evaluate(async () => {
      window.deferSummary = false;
      window.finishSummaryRead();
      await new Promise(requestAnimationFrame);
    });
    await expect(attentionShopChoice).toHaveValue('store');
    await expect(stockSignal).toContainText('Остаток 0 шт.');
    const nextSummary = page.getByRole('button', { name: 'Следующая сводка из Telegram' });
    await expect(nextSummary).toBeVisible();
    await nextSummary.click();
    await expect(stockSignal).toContainText('Остаток 7 шт.');
    await page.evaluate(() => window.offerSecondPhoneSummary());
    await expect(nextSummary).toBeVisible();
    await expect(stockSignal).toContainText('Остаток 7 шт.');
    await nextSummary.click();
    await expect(stockSignal).toContainText('Остаток 0 шт.');
    await expect(nextSummary).toBeHidden();

    await page.evaluate(() => {
      document.activeElement.blur();
      window.finishSummaryRead = undefined;
      window.deferSummary = true;
      window.openFixtureSummary();
    });
    await expect.poll(() => page.evaluate(() => typeof window.finishSummaryRead)).toBe('function');
    await page.keyboard.press('Shift+Tab');
    await expect(tab).toBeHidden();
    await page.keyboard.press('Tab');
    await expect(tab).toBeVisible();
    await page.evaluate(async () => {
      window.deferSummary = false;
      window.finishSummaryRead();
      await new Promise(requestAnimationFrame);
    });
    await expect(attentionShopChoice).toHaveValue('store');
    await expect(stockSignal).toContainText('Остаток 0 шт.');

    await attentionShopChoice.selectOption('other-store');
    await adsChoice.selectOption('');
    await expect(stockSignal).toContainText('Остаток 7 шт.');
    await page.reload();
    await page.evaluate(() => { window.addOtherStore = true; });
    if (!await markets.isVisible()) await page.locator('.hdr-more-btn').click();
    await markets.click();
    await tab.click();
    await expect(attentionShopChoice).toHaveValue('other-store');
    await expect(adsChoice).toHaveValue('');
    await expect(stockSignal).toContainText('Остаток 7 шт.');

    await page.evaluate(() => { window.addOtherStore = false; window.attentionCalls = []; });
    await tab.click();
    await expect(attentionShopChoice).toHaveValue('');
    await expect(adsChoice).toHaveValue('');
    await expect(status).toContainText('Выберите подключённый кабинет');
    assert.deepEqual(await page.evaluate(() => window.attentionCalls), []);
    assert.deepEqual(errors, []);
  } finally {
    await page.close();
  }
}

(async () => {
  for (const width of [390, 1280]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      headless: process.env.DVK_E2E_VISIBLE !== "1",
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try {
      await scenario(browser, width);
      console.log(`Ozon attention ${width}px: source selection, unknown values and CPC navigation — OK`);
    } finally {
      await browser.close();
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
