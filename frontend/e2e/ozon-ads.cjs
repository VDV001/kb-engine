const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });

const report = {
  campaign: '42', model: 'CPC', from: '2026-11-02', to: '2026-11-03',
  loadedAt: '2026-11-04T07:00:00Z', bidsAt: '2026-11-04T07:00:02Z',
  bidsWarnings: ['Конкурентные ставки не удалось загрузить полностью.'],
  historyWarning: 'Последнее наблюдение не удалось сохранить.',
  rows: [
    { sku: '101', impressions: 100, clicks: 20, ctr: 20, carts: 0, orders: 2,
      soldUnits: 3, spend: '60.00', sales: '500.00', actualDrr: 12, overallDrr: 5,
      averageCpc: 3, currentBid: '10', competitiveBid: '11' },
    { sku: '102', impressions: 100, clicks: 0, ctr: 0, spend: '0.00' },
  ],
};

async function scenario(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 920 }, reducedMotion: 'reduce' });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    await page.addInitScript(savedReport => {
      const readAccents = () => JSON.parse(sessionStorage.getItem('accents') || '{"off":[]}');
      window.adsCalls = [];
      window.historyCalls = [];
      window.adsProfitabilityCalls = [];
      Object.defineProperty(navigator, "clipboard", { value: {
        writeText: async (text) => { window.profitabilityPrompt = text; },
      } });
      let delayed = false;
      const reportWithModelUnits = () => ({ ...savedReport, rows: [
        { ...savedReport.rows[0], soldUnits: 20, modelSoldUnits: 12, sales: '2600.00', spend: '600.00', modelAttributed: true },
        { ...savedReport.rows[1], soldUnits: 5, sales: '900.00', spend: '200.00' },
      ] });
      window.go = { main: { App: {
        Sources: async () => ({ sources: [], exclude: [] }),
        Tabs: async () => [],
        Modules: async () => [{ id: 'markets', enabled: true }],
        Accents: async () => readAccents(),
        SetAccents: async value => {
          if (window.failNextAccentSave) {
            window.failNextAccentSave = false;
            await new Promise((_, reject) => { window.rejectAccentSave = () => reject(new Error('устаревший отказ')); });
          }
          sessionStorage.setItem('accents', JSON.stringify(value));
        },
        UpdateState: async () => ({}),
        IndexStatus: async () => ({ indexed: 0, skipped: 0, building: false }),
        ServerStates: async () => [],
        Connections: async () => [{ kind: 'ozon-ads', enabled: true, name: 'Тестовый кабинет', id: 'fixture' }, { kind: 'ozon-ads', enabled: true, name: 'Другой кабинет', id: 'second' }],
        MarketsOzonAdsCampaigns: async () => [{ id: '42', title: 'Кампания CPC' }, { id: '43', title: 'Другая кампания CPC' }],
        MarketsOzonAdsLast: async () => window.useKnownModelUnits ? reportWithModelUnits() : null,
        MarketsOzonAdsReport: async (...args) => {
          window.adsCalls.push(args);
          if (args[1] === '43') throw new Error('Ozon Реклама: строка рекламного отчёта Ozon 4: неверный SKU');
          if (window.deferAdsReport) return new Promise(resolve => { window.resumeAdsReport = () => resolve(savedReport); });
          if (window.useKnownModelUnits) return reportWithModelUnits();
          if (window.useModelAttribution) return { ...savedReport, rows: [
            { ...savedReport.rows[0], soldUnits: 1, sales: '64.00', actualDrr: 62.5, modelAttributed: true },
          ] };
          if (window.useConflictingSales) return { ...savedReport, rows: [
            { ...savedReport.rows[0], sales: undefined, salesConflict: true, actualDrr: 62.5 },
          ] };
          if (window.useLargerBidSample) return { ...savedReport, rows: [
            { ...savedReport.rows[0], clicks: 101, soldUnits: 20, sales: '6000.11', spend: '1500', currentBid: '20.000123' },
            savedReport.rows[1],
          ] };
          return savedReport;
        },
        MarketsOzonAdsHistory: async (cabinet, campaign, sku) => {
          window.historyCalls.push([cabinet, campaign, sku]);
          if (window.failNextHistory) { window.failNextHistory = false; throw new Error('История недоступна'); }
          if (sku === '101') return {
            bidSnapshots: [{ at: '2026-11-04T07:00:02Z', currentBid: '10' }],
            dailyResults: [{ date: '2026-11-03', loadedAt: '2026-11-04T07:00:00Z', impressions: 120, clicks: 0, orders: 0, spend: '0.00', ctr: 0 }],
          };
          if (!delayed) {
            delayed = true;
            return new Promise(resolve => { window.finishOldHistory = () => resolve({
              bidSnapshots: [{ at: '2026-11-04T06:00:00Z', currentBid: '999' }], dailyResults: [],
            }); });
          }
          return { bidSnapshots: [], dailyResults: [] };
        },
        // The Go unit tests cover the calculations. This stub checks routing
        // from the native report row and renders the values returned by Wails.
        MarketsOzonAdsScenario: async (bid, clicks, sales) => {
          window.adsCalls.push([bid, clicks, sales]);
          const expense = Number(bid.replace(',', '.')) * clicks;
          return { expenseCap: expense.toFixed(2), drr: Number(sales) ? expense / Number(sales) * 100 : null };
        },
        MarketsOzonAdsProfitability: async (rows, sku) => {
          window.adsProfitabilityCalls.push([rows, sku]);
          const selected = rows.find((row) => row.sku === sku);
          const product = { outcome: 'insufficient', spend: selected.spend, sales: selected.sales };
          if (window.useKnownModelUnits) {
            const campaign = { outcome: 'insufficient', spend: '800.00', sales: '3500.00' };
            if (selected.costPerUnit !== '100' || selected.modelCosts !== '900') {
              product.missing = selected.costPerUnit ? 'model_cost' : 'cost';
              return { product, campaign: { ...campaign, missing: product.missing } };
            }
            const complete = rows[1].costPerUnit === '50';
            return {
              product: { ...product, outcome: 'recoups', contributionBeforeAds: '900.00', profitAfterAds: '300.00' },
              campaign: complete
                ? { ...campaign, outcome: 'recoups', contributionBeforeAds: '1550.00', profitAfterAds: '750.00' }
                : { ...campaign, missing: 'cost' },
            };
          }
          if (selected.soldUnits == null) product.missing = 'attribution';
          else if (!selected.costPerUnit) product.missing = 'cost';
          else {
            const contribution = Number(selected.sales) - Number(selected.costPerUnit.replace(',', '.')) * selected.soldUnits;
            const net = contribution - Number(selected.spend);
            Object.assign(product, {
              outcome: net >= 0 ? 'recoups' : 'loss', contributionBeforeAds: contribution.toFixed(2),
              profitAfterAds: net.toFixed(2), drr: 12, limited: true,
            });
          }
          const bid = { action: 'missing_economics', current: selected.currentBid || '', minClicks: 100, minUnits: 10, lowerPct: 70, upperPct: 85 };
          if (product.contributionBeforeAds !== undefined) {
            if (selected.clicks < 100) bid.action = 'low_sample';
            else Object.assign(bid, { action: 'lower', breakEven: '19.80', lower: '13.86', upper: '16.83' });
          }
          return { product, campaign: { outcome: 'insufficient', missing: 'attribution', spend: '60.00' }, bid };
        },
        MarketsOzonAdsTarget: async (target, clicks, sales) => {
          window.adsCalls.push([target, clicks, sales]);
          return clicks && Number(sales)
            ? (Math.floor(Number(target.replace(',', '.')) * Number(sales) / clicks) / 100).toFixed(2)
            : '';
        },
      } } };
    }, report);
    await page.route(site + '**', route => {
      const { pathname } = new URL(route.request().url());
      if (pathname.startsWith('/api/')) {
        return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [], sources: [] } });
      }
      return route.fulfill({ path: join(root, pathname === '/' ? 'index.html' : pathname) });
    });

    await page.goto(site);
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Реклама', exact: true }).click();
    const helpButton = page.getByRole('button', { name: 'Как читать отчет' });
    await helpButton.click();
    const guide = page.getByRole('dialog', { name: 'Отчет по рекламе Ozon' });
    await expect(guide).toContainText('Сверьте один SKU с кабинетом');
    await expect(guide).toContainText('подтвержденные интервалы действия каждой ставки');
    await page.keyboard.press('Escape');
    await expect(helpButton).toBeFocused();
    await expect(page.locator('#ads-cab')).toHaveValue('fixture');
    await page.keyboard.press('Tab');
    await expect(page.locator('#ads-cab')).toBeFocused();

    await page.locator('#ads-from').fill(report.from);
    await page.locator('#ads-to').fill(report.to);
    await page.locator('#ads-load').click();
    const rows = page.locator('#ads-rows tr');
    await expect(rows).toHaveCount(2);
    await expect(rows.first().locator('td')).toHaveText([
      '10', '11', '3', '100', '20', '20 %', '0', '2', '3', '60,00', '500,00', '12 %', '5 %',
    ]);
    await expect(rows.last().locator('td')).toHaveText([
      '—', '—', '—', '100', '0', '0 %', '—', '—', '—', '0,00', '—', '—', '—',
    ]);
    await expect(page.locator('#ads-bid-note')).toContainText('Конкурентные ставки не удалось загрузить полностью.');
    await expect(page.locator('#ads-bid-note')).toContainText('Последнее наблюдение не удалось сохранить.');

    const profitability = page.getByRole('region', { name: 'Окупаемость рекламы' });
    const cost = profitability.getByLabel('Затраты без рекламы, ₽ за шт.');
    const calculateProfit = profitability.getByRole('button', { name: 'Рассчитать окупаемость' });
    await calculateProfit.click();
    await expect(profitability).toContainText('Задайте затраты на одну проданную единицу');
    await page.locator('#ads-q').fill('101');
    await cost.fill('100,00');
    await calculateProfit.click();
    const productProfit = profitability.locator('[data-profit-product]');
    const campaignProfit = profitability.locator('[data-profit-campaign]');
    await expect(productProfit).toContainText('Окупается');
    await expect(productProfit).toContainText('140,00 ₽');
    await expect(productProfit).toContainText('Менее 10 проданных единиц');
    const bidAdvice = profitability.getByRole('region', { name: 'Ориентир по ставке' });
    await expect(bidAdvice).toContainText('Нужно больше наблюдений');
    await expect(bidAdvice).toContainText('100 кликов');
    await expect(bidAdvice).not.toContainText('Диапазон для теста');
    await expect(campaignProfit).toContainText('Недостаточно данных');
    const submitted = await page.evaluate(() => window.adsProfitabilityCalls.at(-1));
    assert.deepEqual(submitted[0].map((row) => row.sku), ['101', '102']);
    assert.equal(submitted[0][0].costPerUnit, '100,00');
    assert.equal(submitted[0][0].clicks, 20);
    assert.equal(submitted[0][0].currentBid, '10');
    const copyProfit = profitability.getByRole('button', { name: 'Скопировать вопрос для чата' });
    await copyProfit.click();
    assert.match(await page.evaluate(() => window.profitabilityPrompt), /2026-11-02.*2026-11-03/);
    assert.match(await page.evaluate(() => window.profitabilityPrompt), /140,00 ₽/);
    const copyToast = page.locator('#toast.show');
    await expect(copyToast).toContainText('Вопрос скопирован · вставьте его в выбранный чат');
    const toastBox = await copyToast.boundingBox();
    assert.ok(toastBox && toastBox.x >= 0 && toastBox.x + toastBox.width <= width - 24,
      'the copy toast must fit with its right gutter');
    await expect.poll(() => copyToast.locator('.toast-text').evaluate(node =>
      node.scrollWidth - node.clientWidth)).toBe(0);
    if (output) await copyToast.screenshot({ path: join(output, `ozon-ads-copy-toast-${width}.png`) });
    if (output) await profitability.screenshot({ path: join(output, `ozon-ads-profitability-${width}.png`) });
    await cost.fill('200');
    await expect(productProfit).toBeEmpty();
    await calculateProfit.click();
    await expect(productProfit).toContainText('Не окупается');
    await expect(productProfit).toContainText('−160,00 ₽');
    await page.locator('#ads-q').fill('');

    const card = page.locator('#ads-scenario');
    const choice = card.getByLabel('SKU');
    const target = card.getByLabel('Целевой ДРР, %');
    await expect(card.getByLabel('Ставка А, ₽/клик')).toHaveValue('5');
    await expect(card.getByLabel('Ставка Б, ₽/клик')).toHaveValue('10,00');
    await expect(card.getByLabel('Ставка В, ₽/клик')).toHaveValue('11,00');
    await target.fill('12,5');
    const calculate = card.getByRole('button', { name: 'Рассчитать' });
    await calculate.click();
    await expect(card.locator('#ads-scenario-answer p')).toHaveText([
      'Ставка А (5 ₽) · потолок расхода 100,00 ₽ · сценарный ДРР 20 %',
      'Ставка Б (10,00 ₽) · потолок расхода 200,00 ₽ · сценарный ДРР 40 %',
      'Ставка В (11,00 ₽) · потолок расхода 220,00 ₽ · сценарный ДРР 44 %',
      'Для ДРР 12,5% при том же объеме · до 3,12 ₽ за клик',
    ]);
    await expect(card).toContainText('Для прогноза показов, CTR и заказов нужно накопить дневную историю');
    assert.deepEqual(await page.evaluate(() => window.adsCalls), [
      ['fixture', '42', report.from, report.to], ['5', 20, '500.00'],
      ['10,00', 20, '500.00'], ['11,00', 20, '500.00'], ['12,5', 20, '500.00'],
    ]);
    await expect(card).toHaveCSS('background-image', /linear-gradient.*linear-gradient/);
    assert.ok(await page.locator('#ads-details').evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    if (output) {
      await page.locator('#ads-summary').scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(output, `ozon-ads-${width}.png`) });
      await card.locator('#ads-scenario-answer p').last().scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(output, `ozon-ads-scenario-${width}.png`) });
    }

    const history = page.locator('#ads-history');
    const historySKU = history.getByLabel('SKU в истории');
    const bids = history.getByRole('region', { name: 'Таблица снимков ставок' });
    const days = history.getByRole('region', { name: 'Таблица результатов по дням' });
    await history.getByText('История наблюдений', { exact: true }).click();
    await expect(historySKU).toHaveValue('101');
    await expect(bids.locator('tbody td')).toHaveText(['10 ₽', '—']);
    await expect(days.locator('tbody th')).toHaveText('2026-11-03');
    await expect(days.locator('tbody td').first()).toHaveText('120');
    await expect(days.locator('tbody td').nth(3)).toHaveText('0');
    await expect(days.locator('tbody td').nth(5)).toHaveText('—');
    await expect(history).toHaveCSS('background-image', /linear-gradient.*linear-gradient/);
    assert.ok(await history.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    assert.ok(await bids.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    if (output) {
      await days.scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(output, `ozon-ads-history-${width}.png`) });
    }

    await historySKU.selectOption('102');
    await expect(history.getByRole('status')).toContainText('Читаю историю');
    await historySKU.selectOption('101');
    await expect(bids.locator('tbody td').first()).toHaveText('10 ₽');
    await page.evaluate(() => window.finishOldHistory());
    await expect(bids.locator('tbody td').first()).toHaveText('10 ₽');
    await expect(history).not.toContainText('999');
    await expect(choice).toHaveValue('101');
    await expect(target).toHaveValue('12,5');

    await historySKU.selectOption('102');
    await expect(history).toContainText('Снимков ставок пока нет');
    await expect(history).toContainText('Выберите один день');
    await page.evaluate(() => { window.failNextHistory = true; });
    const refresh = history.getByRole('button', { name: 'Обновить историю' });
    await refresh.click();
    await expect(history.getByRole('status')).toContainText('История недоступна');
    await refresh.click();
    await expect(history).toContainText('Дневных результатов пока нет');
    assert.deepEqual(await page.evaluate(() => window.historyCalls), [
      ['fixture', '42', '101'], ['fixture', '42', '102'], ['fixture', '42', '101'],
      ['fixture', '42', '102'], ['fixture', '42', '102'], ['fixture', '42', '102'],
    ]);

    await choice.selectOption('102');
    await calculate.click();
    await expect(card.locator('#ads-scenario-answer p').first()).toContainText('потолок расхода 0,00 ₽ · сценарный ДРР —');
    await expect(card).toContainText('Предел ставки для заданного ДРР недоступен без кликов и суммы продаж.');
    await page.locator('#ads-q').fill('не существует');
    await expect(card).toBeHidden();
    await expect(history).toBeHidden();
    await expect(page.locator('#ads-count')).toContainText('не найдены');

    await page.locator('#open-prefs').click();
    await page.getByRole('button', { name: 'Оформление', exact: true }).click();
    const columns = page.getByRole('group', { name: 'Колонки рекламы Ozon' });
    await columns.getByRole('button', { name: 'Основные' }).click();
    await expect(columns.getByRole('button', { name: 'Основные' })).toHaveAttribute('aria-pressed', 'true');
    const accent = page.locator('[data-accent="mk-ads"]');
    await accent.click();
    await expect(accent).toHaveAttribute('aria-checked', 'false');
    await page.locator('#close-settings').click();
    await page.locator('#ads-q').fill('');
    await expect(card).toHaveCSS('background-image', 'none');
    await expect(history).toHaveCSS('background-image', 'none');
    await page.locator('#theme-btn').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    await page.locator('#theme-btn').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await page.reload();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await page.getByRole('button', { name: 'Маркеты', exact: true }).click();
    await page.getByRole('tab', { name: 'Реклама', exact: true }).click();
    await page.locator('#ads-from').fill(report.from);
    await page.locator('#ads-to').fill(report.to);
    await page.locator('#ads-load').click();
    await expect(card).toHaveCSS('background-image', 'none');
    await expect(history).toHaveCSS('background-image', 'none');
    await expect(page.locator('#ads-result').getByRole('columnheader', { name: 'Показы' })).toHaveCount(0);
    await expect(page.locator('#ads-result').getByRole('columnheader', { name: 'Клики' })).toBeVisible();
    await page.locator('#open-prefs').click();
    await page.getByRole('button', { name: 'Оформление', exact: true }).click();
    await expect(page.locator('[data-accent="mk-ads"]')).toHaveAttribute('aria-checked', 'false');
    await expect(columns.getByRole('button', { name: 'Основные' })).toHaveAttribute('aria-pressed', 'true');
    await page.evaluate(() => { window.failNextAccentSave = true; });
    await columns.getByRole('button', { name: 'Все показатели' }).click();
    await expect.poll(() => page.evaluate(() => typeof window.rejectAccentSave)).toBe('function');
    await accent.click();
    await page.evaluate(() => window.rejectAccentSave());
    await expect.poll(() => page.evaluate(() => JSON.parse(sessionStorage.getItem('accents')).off.includes('mk-ads'))).toBe(false);
    await expect(accent).toHaveAttribute('aria-checked', 'true');
    await expect(columns.getByRole('button', { name: 'Все показатели' })).toHaveAttribute('aria-pressed', 'true');
    await page.locator('#close-settings').click();
    await expect(page.locator('#ads-result').getByRole('columnheader', { name: 'Показы' })).toBeVisible();
    await page.evaluate(() => { window.useLargerBidSample = true; });
    await page.locator('#ads-load').click();
    await expect(profitability.locator('#ads-profit-basis')).toContainText('Продано 20 шт.');
    await cost.fill('200');
    await calculateProfit.click();
    await expect(bidAdvice).toContainText('Проверьте более низкую ставку');
    await expect(bidAdvice).toContainText('20,000123 ₽ за клик');
    await expect(bidAdvice).toContainText('13,86 ₽ — 16,83 ₽');
    await expect(bidAdvice).toContainText('19,80 ₽');
    await bidAdvice.getByText('Как рассчитан ориентир', { exact: true }).click();
    await expect(bidAdvice.locator('#ads-bid-advice-method')).toContainText('70–85%');
    if (output) await bidAdvice.screenshot({ path: join(output, `ozon-ads-bid-advice-${width}.png`) });
    await cost.fill('201');
    await expect(bidAdvice).toBeHidden();
    await page.locator('#ads-q').fill('');
    await page.evaluate(() => { window.useKnownModelUnits = true; });
    await page.locator('#ads-load').click();
    await expect(profitability.locator('#ads-profit-basis')).toContainText('моделей 12 шт.');
    const modelCost = profitability.getByLabel('Затраты на проданные модели, ₽ всего');
    await expect(modelCost).toBeVisible();
    await cost.fill('100');
    await calculateProfit.click();
    await expect(productProfit).toContainText('Укажите сумму затрат на проданные модели');
    await modelCost.fill('900');
    await calculateProfit.click();
    await expect(productProfit).toContainText('300,00 ₽');
    await expect(campaignProfit).toContainText('Недостаточно данных');
    const profitSKU = profitability.getByRole('combobox', { name: 'SKU для расчета' });
    await profitSKU.selectOption('102');
    await expect(modelCost).toBeHidden();
    await cost.fill('50');
    await profitSKU.selectOption('101');
    await expect(modelCost).toHaveValue('900');
    await expect(cost).toHaveValue('100');
    await calculateProfit.click();
    await expect(campaignProfit).toContainText('750,00 ₽');
    const [modelInput, secondInput] = await page.evaluate(() => window.adsProfitabilityCalls.at(-1)[0]);
    assert.equal(modelInput.soldUnits, 20);
    assert.equal(modelInput.modelSoldUnits, 12);
    assert.equal(modelInput.modelAttributed, true);
    assert.equal(modelInput.modelCosts, '900');
    assert.equal(secondInput.costPerUnit, '50');
    await copyProfit.click();
    assert.match(await page.evaluate(() => window.profitabilityPrompt), /Кампания 42.*2026-11-02.*2026-11-03/);
    assert.match(await page.evaluate(() => window.profitabilityPrompt), /750,00 ₽/);
    assert.ok(await profitability.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    if (output) await profitability.screenshot({ path: join(output, `ozon-ads-model-profit-${width}.png`) });
    await page.getByRole('tab', { name: 'Магазин', exact: true }).click();
    await page.getByRole('tab', { name: 'Реклама', exact: true }).click();
    await expect(modelCost).toHaveValue('900');
    await expect(cost).toHaveValue('100');
    await profitSKU.selectOption('102');
    await expect(cost).toHaveValue('50');
    await page.evaluate(() => { window.useKnownModelUnits = false; });
    await page.evaluate(() => { window.useModelAttribution = true; });
    await page.locator('#ads-load').click();
    await expect(page.locator('#ads-bid-note')).toContainText('включают продажи моделей товара');
    await expect(page.locator('#ads-rows tr')).toHaveCount(1);
    await expect(page.locator('#ads-rows tr td').nth(8)).toHaveText('1');
    await expect(page.locator('#ads-rows tr td').nth(10)).toHaveText('64,00');
    await expect(modelCost).toBeHidden();
    await expect(cost).toBeHidden();
    await calculateProfit.click();
    await expect.poll(() => page.evaluate(() => window.adsProfitabilityCalls.at(-1)?.[0]?.[0]?.soldUnits)).toBeNull();
    await page.evaluate(() => { window.useModelAttribution = false; });
    await page.evaluate(() => { window.useConflictingSales = true; });
    await page.locator('#ads-load').click();
    await expect(page.locator('#ads-bid-note')).toContainText('нулевые продажи в продвижении расходятся с ДРР Ozon');
    await expect(page.locator('#ads-rows tr')).toHaveCount(1);
    await expect(page.locator('#ads-rows tr td').nth(10)).toHaveText('—');
    await expect(page.locator('#ads-rows tr td').nth(11)).toHaveText('62,5 %');
    const campaign = page.locator('#ads-campaign');
    await expect(page.locator('#ads-summary')).toContainText('Кампания CPC');
    await campaign.selectOption('43');
    await expect(page.locator('#ads-summary')).toBeHidden();
    await expect(page.locator('#ads-result')).toBeHidden();
    await page.locator('#ads-load').click();
    await expect(page.locator('#ads-note')).toContainText('строка рекламного отчёта Ozon 4: неверный SKU');
    await expect(page.locator('#ads-summary')).toBeHidden();
    await expect(page.locator('#ads-result')).toBeHidden();
    await campaign.selectOption('42');
    await page.evaluate(() => { window.deferAdsReport = true; });
    await page.locator('#ads-load').click();
    await expect.poll(() => page.evaluate(() => !!window.resumeAdsReport)).toBe(true);
    await campaign.selectOption('43');
    await page.locator('#ads-cab').selectOption('second');
    await page.locator('#ads-cab').selectOption('fixture');
    await expect(campaign).toHaveValue('43');
    await page.evaluate(() => window.resumeAdsReport());
    await expect(page.locator('#ads-load')).toBeEnabled();
    await expect(campaign).toHaveValue('43');
    await expect(page.locator('#ads-summary')).toBeHidden();
    assert.deepEqual(errors, []);
    console.log(`Chromium desktop ${width}px: report loading, failure and late response under another selection — OK`);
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
    } finally {
      await browser.close();
    }
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
