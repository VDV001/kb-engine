const { join, resolve } = require('node:path');
const { mkdirSync } = require('node:fs');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test';
const root = resolve(__dirname, '../../desktop/frontend');
const out = process.env.DVK_E2E_OUTPUT;
if (out) mkdirSync(out, { recursive: true });

(async () => {
  for (const [width, win] of [[320, false], [390, false], [1280, false], [860, true]]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try {
      const page = await browser.newPage({
        viewport: { width, height: 900 }, reducedMotion: 'reduce',
        ...(win ? { userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)' } : {}),
      });
      const errors = [];
      page.on('pageerror', e => errors.push(e.stack || e.message));
      await page.addInitScript(() => {
        window.open = url => { window.helpOpenedURL = url; return null; };
        window.go = { main: { App: {
          Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [],
          Modules: async () => [{ id: 'help', enabled: true }, { id: 'markets', enabled: true }],
          Connections: async () => [],
          MarketsOzonAttention: async () => ({ items: [] }),
          MarketsOzonTelegram: async () => ({ enabled: false, linkServers: [], chatId: '' }),
          Accents: async () => JSON.parse(localStorage.getItem('fixture.accents') || '{"off":[]}'),
          SetAccents: async (value) => localStorage.setItem('fixture.accents', JSON.stringify(value)),
          UpdateState: async () => ({}), IndexStatus: async () => ({ indexed: 0, skipped: 0 }), ServerStates: async () => [],
        } } };
      });
      await page.route('**/*', route => {
        const url = new URL(route.request().url());
        if (url.origin !== site) return route.abort();
        if (url.pathname.startsWith('/api/')) return route.fulfill({ json: { indexed: 0, skipped: 0, hits: [], sources: [] } });
        return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
      });
      await page.goto(site);
      const openHelp = async () => {
        const button = page.getByRole('button', { name: 'Справка', exact: true });
        if (!await button.isVisible()) await page.locator('.hdr-more-btn').click();
        await button.click();
      };
      await openHelp();
      const group = page.getByRole('group', { name: 'Показывать в справке' });
      const steps = group.getByRole('button', { name: 'В приложении' });
      const commands = group.getByRole('button', { name: 'Команды и пути' });
      const query = page.getByRole('searchbox', { name: 'Найти подсказку по задаче' });
      const results = page.locator('#hp-main');

      await expect(results).toContainText('С чего начать');
      const compact = width <= 720;
      const topic = page.getByRole('combobox', { name: 'Разделы справки' });
      const sidebar = page.locator('.hp-nav');
      if (compact) {
        await expect(topic).toBeVisible();
        await expect(topic).toHaveValue('start');
        await expect(sidebar).toBeHidden();
      } else {
        await expect(topic).toBeHidden();
        await expect(sidebar).toBeVisible();
      }
      await results.getByRole('button', { name: 'Открыть справочник KB' }).click();
      await expect.poll(() => page.evaluate(() => window.helpOpenedURL)).toBe(
        'https://github.com/VDV001/kb-engine/blob/main/docs/kb-surface-guide.md',
      );
      const initialSize = await results.locator('.d').first().evaluate(el => parseFloat(getComputedStyle(el).fontSize));
      await query.fill('крупный текст справки');
      await results.getByRole('button', { name: 'Настроить текст справки' }).click();
      const size = page.getByLabel('Размер текста справки');
      await expect(size).toBeFocused();
      await size.selectOption('large');
      await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('fixture.accents'))?.look?.['help-text-size'])).toBe('large');
      await page.locator('#close-settings').click();
      await expect(results.getByRole('button', { name: 'Настроить текст справки' })).toBeFocused();
      await expect.poll(() => results.locator('.d').first().evaluate(el => parseFloat(getComputedStyle(el).fontSize))).toBeGreaterThan(initialSize);
      await query.fill('горячие клавиши');
      await expect(results).toContainText(win ? 'Ctrl+Alt+Space' : '⌥Space');
      await expect(results).toContainText(win ? 'Ctrl+,' : '⌘,');
      if (win) {
        await query.fill('Ctrl+Alt+Space');
        await expect(results.getByRole('heading', { name: 'Окно DVK', exact: true })).toBeVisible();
        await expect(results).toContainText('в трее');
      }
      await query.fill('первый документ');
      await expect(results.getByRole('heading', { name: 'Первый документ' })).toBeVisible();
      await expect.poll(() => results.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0);
      if (out) await page.screenshot({ path: join(out, `help-first-document-${width}.png`) });

      await steps.click();
      for (const [search, heading, text] of [
        ['заменить ключ', 'Отчет по рекламе Ozon', 'Заменить ключ'],
        ['тире заказы', 'Отчет по рекламе Ozon', 'Тире'],
        ['сравнение ставок', 'Отчет по рекламе Ozon', 'Целевой ДРР'],
        ['ориентир по ставке', 'Отчет по рекламе Ozon', '100 кликов'],
        ['затраты на проданные модели', 'Отчет по рекламе Ozon', 'Рассчитать окупаемость'],
        ['взять затраты из юнит-экономики', 'Отчет по рекламе Ozon', 'тот же SKU'],
        ['дрр excel', 'Юнит-экономика Ozon', 'Основание'],
        ['если цена ozon не обновилась', 'Юнит-экономика Ozon', 'Открыть подключение Ozon'],
        ['списание nano banana', 'Инфографика с Nano Banana', 'Статистика'],
        ['предпочтительный формат инфографики', 'Инфографика с Nano Banana', 'Предпочтительный формат инфографики'],
        ['iphone уведомления', 'Телефон', 'iOS 16.4'],
        ['оформление телефона', 'Телефон', 'Выбор сохраняется в этом браузере'],
        ['привязать телефон windows', 'Телефон', 'Диспетчере учётных данных'],
        ['проверить обновления', 'Окно DVK', 'Версия актуальна'],
        ['окно не перезапустилось', 'Окно DVK', 'папки «Программы»'],
        ['как поменять цвета', 'Окно DVK', 'Найти акцент'],
        ['горячие клавиши', 'Окно DVK', win ? 'Ctrl+Alt+Space' : '⌥Space'],
        ['проверить обновления dvk home', 'Телефон', 'Когда загрузка завершится'],
      ]) {
        await query.fill(search);
        const section = results.locator('.hp-sec').filter({ has: page.getByRole('heading', { name: heading, exact: true }) });
        await expect(section).toContainText(text);
        await expect.poll(() => results.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0);
      }
      if (out) await page.screenshot({ path: join(out, `help-devices-${width}.png`) });
      await query.fill('');
      if (compact) {
        await topic.focus();
        await topic.selectOption('first-document');
        await expect(topic).toBeFocused();
      } else {
        await sidebar.getByRole('button', { name: /Первый документ/ }).click();
      }
      await expect(results.getByRole('heading', { name: 'Первый документ' })).toBeVisible();
      await query.fill('записать доход');
      if (compact) await expect(topic).toHaveValue('');
      await steps.focus();
      await page.keyboard.press('Enter');
      await expect(steps).toHaveAttribute('aria-pressed', 'true');
      await expect(query).toHaveValue('записать доход');
      await expect(results).toContainText('Операция');
      await expect(results.locator('.hp-cmd')).toHaveCount(0);

      await commands.click();
      await expect(results).toContainText('kbengine fin add');
      await expect(results.locator('.hp-destination')).toHaveCount(0);
      await expect(results.getByRole('button', { name: 'копировать' }).first()).toBeVisible();
      if (compact) {
        await expect(topic).toHaveValue('');
        await expect(topic.getByRole('option', { name: 'Все разделы' })).toHaveCount(1);
        await expect(topic.getByRole('option', { name: /С чего начать/ })).toHaveCount(0);
        await topic.focus();
        await topic.selectOption('fin');
        await expect(topic).toBeFocused();
        await expect(topic).toHaveValue('fin');
        await expect(results).toContainText('kbengine fin add');
        await topic.selectOption('');
        await expect(topic).toHaveValue('');
        await expect(topic).toBeFocused();
        await topic.selectOption('fin');
      } else {
        await expect(sidebar.getByRole('button', { name: /С чего начать/ })).toHaveCount(0);
        const finances = sidebar.getByRole('button', { name: /^Финансы/ });
        await finances.focus();
        await page.keyboard.press('Enter');
        await expect(finances).toBeFocused();
        await expect(finances).toHaveAttribute('aria-current', 'true');
      }

      await query.fill('поиск');
      if (compact) await expect(topic).toHaveValue('');
      await expect(results).toContainText('kbengine search');

      await query.fill('неизвестныйраздел987');
      await expect(results).toContainText('Ничего не нашлось');
      if (compact) await expect(topic).toBeDisabled();

      await query.fill('');
      await steps.click();
      await query.fill('крупный текст справки');
      await results.getByRole('button', { name: 'Настроить текст справки' }).click();
      const navigation = page.getByLabel('Навигация справки');
      await expect(navigation).toHaveValue('auto');
      await navigation.selectOption('compact');
      await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('fixture.accents'))?.look?.['help-navigation'])).toBe('compact');
      await page.locator('#close-settings').click();
      await expect(topic).toBeVisible();
      await expect(sidebar).toBeHidden();
      await commands.click();
      await page.reload();
      await openHelp();
      await expect(commands).toHaveAttribute('aria-pressed', 'true');
      await expect(page.locator('body')).toHaveAttribute('data-help-text', 'large');
      await expect(page.locator('body')).toHaveAttribute('data-help-nav', 'compact');
      await expect(topic).toBeVisible();
      await query.fill('записать доход');
      await expect(results).toContainText('kbengine fin add');
      await steps.click();
      await query.fill('что проверить сегодня');
      await expect(results.getByRole('heading', { name: 'Отклонения Ozon' })).toBeVisible();
      await results.getByRole('button', { name: 'Открыть «Что проверить сегодня»' }).click();
      await expect(page.getByRole('tab', { name: 'Что проверить сегодня' })).toBeFocused();
      await expect(page.locator('#mk-attention')).toBeVisible();
      await openHelp();
      await query.fill('сохранить аналог');
      await expect(results.getByRole('heading', { name: 'Новая карточка Ozon' })).toBeVisible();
      await expect(results).toContainText('Скачать файл для DVK');
      const saveAnalogLabel = await page.locator('#mk-draft-import-confirm').textContent();
      await expect(results).toContainText(saveAnalogLabel.trim());
      await results.getByRole('button', { name: 'Открыть новую карточку Ozon' }).click();
      await expect(page.locator('#mk-draft')).toBeVisible();
      await openHelp();
      await query.fill('передать в привязанный dvk');
      await expect(results.getByRole('heading', { name: 'Сводки Ozon в Telegram' })).toBeVisible();
      await expect(results).toContainText('Передать в DVK');
      await results.getByRole('button', { name: 'Открыть настройки сводок Ozon' }).click();
      await expect(page.getByRole('button', { name: 'Отправить тест' })).toBeVisible();
      const telegramHelp = page.getByRole('button', { name: 'Как настроить сводки' });
      await telegramHelp.click();
      const guide = page.getByRole('dialog', { name: 'Сводки Ozon в Telegram' });
      await expect(guide).toContainText('Открыть в DVK на этом компьютере');
      await expect(guide).toContainText('Передать в привязанный DVK');
      await expect(guide.getByRole('heading', { name: 'Тест не пришёл', exact: true })).toBeVisible();
      const missingDigest = guide.getByRole('listitem').filter({
        has: page.getByRole('heading', { name: 'Тест пришёл, а сводки нет', exact: true }),
      });
      await expect(missingDigest).toContainText('свежий завершённый отчёт');
      await expect(missingDigest).toContainText('до следующего дня');
      await expect(guide).toContainText('Доставка не подтверждена');
      await expect.poll(() => guide.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0);
      await page.keyboard.press('Escape');
      await expect(guide).toBeHidden();
      await expect(telegramHelp).toBeFocused();
      if (out) await page.screenshot({ path: join(out, `help-views-${width}.png`) });
      await page.keyboard.press(win ? 'Control+Comma' : 'Meta+Comma');
      await expect(page.locator('#settings')).toHaveClass(/open/);
      await page.locator('#settings [data-go=look]').click();
      const accentList = page.locator('#accent-list');
      const filter = page.getByRole('searchbox', { name: 'Найти акцент' });
      await expect.poll(() => accentList.locator('li').count()).toBeGreaterThan(40);
      if (width <= 520) await expect(accentList).toHaveCSS('grid-template-columns', /^[\d.]+px$/);
      await filter.fill('справка');
      await expect.poll(() => accentList.locator('li').count()).toBeGreaterThan(0);
      await expect.poll(() => accentList.locator('li').count()).toBeLessThan(40);
      await expect(filter).toBeFocused();
      const accent = accentList.getByRole('switch').first();
      const checked = await accent.getAttribute('aria-checked');
      await accent.focus();
      await page.keyboard.press('Space');
      await expect(accent).toHaveAttribute('aria-checked', checked === 'true' ? 'false' : 'true');
      await expect(accent).toBeFocused();
      await filter.fill('нет такого акцента');
      await expect(accentList.locator('li')).toHaveCount(0);
      await expect(page.getByText('Акцент по этому запросу не найден.')).toBeVisible();
      await filter.fill('');
      await expect.poll(() => accentList.locator('li').count()).toBeGreaterThan(40);
      if (errors.length) throw new Error(errors.join('\n'));
      console.log(`${width}px: first steps, keyboard, commands, retained query and restored preference — OK`);
    } finally {
      await browser.close();
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
