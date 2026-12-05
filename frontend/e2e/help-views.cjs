const { join, resolve } = require('node:path');
const { mkdirSync } = require('node:fs');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test';
const root = resolve(__dirname, '../../desktop/frontend');
const out = process.env.DVK_E2E_OUTPUT;
if (out) mkdirSync(out, { recursive: true });

(async () => {
  for (const width of [320, 390, 1280]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try {
      const page = await browser.newPage({ viewport: { width, height: 900 }, reducedMotion: 'reduce' });
      const errors = [];
      page.on('pageerror', e => errors.push(e.stack || e.message));
      await page.addInitScript(() => {
        window.open = url => { window.helpOpenedURL = url; return null; };
        window.go = { main: { App: {
          Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [],
          Modules: async () => [{ id: 'help', enabled: true }],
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
      if (width < 720) {
        await expect.poll(() => page.locator('#hp-chips').evaluate(el => el.scrollWidth > el.clientWidth)).toBe(true);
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
      await page.getByRole('button', { name: 'Закрыть', exact: true }).click();
      await expect(results.getByRole('button', { name: 'Настроить текст справки' })).toBeFocused();
      await expect.poll(() => results.locator('.d').first().evaluate(el => parseFloat(getComputedStyle(el).fontSize))).toBeGreaterThan(initialSize);
      await query.fill('первый документ');
      await expect(results.getByRole('heading', { name: 'Первый документ' })).toBeVisible();
      await expect.poll(() => results.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0);
      if (out) await page.screenshot({ path: join(out, `help-first-document-${width}.png`) });
      await query.fill('записать доход');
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
      const chips = page.locator('#hp-chips');
      const sidebar = page.locator('.hp-nav');
      const compact = width < 720;
      await expect(compact ? sidebar : chips).toBeHidden();
      const sections = compact ? chips : sidebar;
      await expect(sections).toBeVisible();
      await expect(sections.getByRole('button', { name: /С чего начать/ })).toHaveCount(0);
      const finances = sections.getByRole('button', { name: /^Финансы/ });
      await finances.focus();
      await page.keyboard.press('Enter');
      await expect(finances).toBeFocused();
      await expect(finances).toHaveAttribute(compact ? 'aria-pressed' : 'aria-current', 'true');

      await page.reload();
      await openHelp();
      await expect(commands).toHaveAttribute('aria-pressed', 'true');
      await expect(page.locator('body')).toHaveAttribute('data-help-text', 'large');
      await query.fill('записать доход');
      await expect(results).toContainText('kbengine fin add');
      if (out) await page.screenshot({ path: join(out, `help-views-${width}.png`) });
      if (errors.length) throw new Error(errors.join('\n'));
      console.log(`${width}px: first steps, keyboard, commands, retained query and restored preference — OK`);
    } finally {
      await browser.close();
    }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
