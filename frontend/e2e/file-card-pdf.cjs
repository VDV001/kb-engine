const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(__dirname, '../../desktop/frontend');
const output = process.env.DVK_E2E_OUTPUT;
if (output) mkdirSync(output, { recursive: true });

async function exercise(browser, width, windows, theme) {
  const page = await browser.newPage({
    viewport: { width, height: 850 }, colorScheme: theme, reducedMotion: 'reduce',
    userAgent: windows ? 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chromium' : undefined,
  });
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  const source = windows ? 'C:\\Documents\\Example' : '/Documents/Example';
  const separator = windows ? '\\' : '/';
  const ref = { path: source + separator + 'Отчет.pdf', revision: 'test-checksum' };
  const other = { path: source + separator + 'Архив' + separator + 'Отчет.pdf', revision: 'other-checksum' };
  try {
    await page.addInitScript(({ ref, other, source }) => {
      window.pdfCalls = [];
      window.go = { main: { App: {
        Sources: async () => ({ sources: [], exclude: [] }), Tabs: async () => [], Modules: async () => [],
        Accents: async () => JSON.parse(sessionStorage.getItem('pdf-look') || '{"off":[]}'),
        SetAccents: async value => sessionStorage.setItem('pdf-look', JSON.stringify(value)),
        IndexStatus: async () => ({ indexed: 2, skipped: 0 }),
        UpdateState: async () => ({}), ServerStates: async () => [],
        FileCard: async (path) => ({
          ref: path === ref.path ? ref : other,
          name: 'Отчет.pdf', size: 42, format: 'pdf', modified: '2026-12-05T10:00:00Z',
          source, index: 'stale', version: { family: 'Отчет', number: 2, current: true },
        }),
        FilePDFPage: async (selected, page, offset) => {
          window.pdfCalls.push([selected.revision, page, offset]);
          if (page === 3 && window.partialPDF) return { page, pages: 3, text: '', status: 'partial' };
          if (page === 3) throw new Error('Файл изменился. Выберите его снова.');
          const status = page === 2 ? 'ocr' : 'text';
          return { reference: { ...selected, page }, page, pages: 3, status,
            text: `Страница ${page}, часть ${offset ? 2 : 1}. `, next_offset: offset ? 0 : 12 };
        },
        OpenSelectedFile: async (selected, reveal) => window.pdfCalls.push(['open', selected.revision, reveal]),
      } } };
    }, { ref, other, source });
    await page.route('**/*', async (route) => {
      const url = new URL(route.request().url());
      if (!url.href.startsWith(site)) return route.abort();
      if (url.pathname === '/api/files/search') {
        const hits = [ref, other].map(({ path }) => ({ path, name: 'Отчет.pdf', kind: 'doc', size: 42, modified: '2026-12-05T10:00:00Z', snippet: '' }));
        return route.fulfill({ json: { indexed: 2, skipped: 0, hits } });
      }
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
      return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
    });
    await page.goto(site);
    await page.locator('#q').fill('отчет');
    const card = page.locator('.file-card');
    await expect(card).toContainText('Версия 2');
    await expect(card).toContainText('Поиск еще показывает прежнюю версию');
    await page.keyboard.press('F6');
    await expect(card.getByRole('button', { name: 'Открыть версию', exact: true })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect.poll(() => page.evaluate(() => window.pdfCalls[0])).toEqual(['open', 'test-checksum', false]);
    for (let i = 0; i < 4; i++) await page.keyboard.press('Tab');
    await expect(card.locator('summary')).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(card.locator('details')).toHaveAttribute('open', '');
    await expect(card).toContainText(ref.path);
    await page.keyboard.press('Shift+F6');
    await expect(page.locator('#q')).toBeFocused();
    await card.getByRole('button', { name: 'Читать по страницам' }).click();
    await expect(card.locator('.doc-text')).toHaveText('Страница 1, часть 1.');
    await card.getByRole('button', { name: 'Еще текст страницы' }).click();
    await expect(card.locator('.doc-text')).toHaveText('Страница 1, часть 1. Страница 1, часть 2.');
    await card.getByRole('button', { name: 'Следующая страница' }).click();
    await expect(card.locator('.doc-text')).toHaveText('Страница 2, часть 1.');
    await expect(card).toContainText('Текст распознан с изображения');
    const expand = card.getByRole('button', { name: 'Развернуть карточку' });
    if (width === 390) {
      await expand.click();
      await expect(page.locator('#results')).toBeHidden();
      await expect(card.getByRole('button', { name: 'Вернуть выдачу' })).toHaveAttribute('aria-pressed', 'true');
    }
    assert.ok(await card.evaluate((el) => el.scrollWidth <= el.clientWidth));
    if (output) await page.screenshot({ path: join(output, `file-card-pdf-${width}-${theme}.png`) });
    await card.getByRole('button', { name: 'Оформление текста' }).click();
    const sizes = page.getByRole('group', { name: 'Размер текста PDF' });
    await sizes.getByRole('button', { name: 'Крупный' }).click();
    await expect(sizes.getByRole('button', { name: 'Крупный' })).toHaveAttribute('aria-pressed', 'true');
    await expect(sizes.getByRole('button', { name: 'Крупный' })).toBeFocused();
    await page.locator('#close-settings').click();
    await expect(card.getByRole('button', { name: 'Оформление текста' })).toBeFocused();
    await expect(card.locator('.doc-text')).toHaveCSS('font-size', '17px');

    await card.getByRole('button', { name: 'Следующая страница' }).click();
    await expect(card).toContainText('Файл изменился. Выберите его снова.');
    await expect(card.locator('.doc-text')).toHaveText('Страница 2, часть 1.');
    await card.getByRole('button', { name: 'Открыть версию', exact: true }).click();
    if (width === 390) await card.getByRole('button', { name: 'Вернуть выдачу' }).click();
    await page.locator('#results .hit').nth(1).click();
    await card.locator('summary').click();
    await expect(card).toContainText(other.path);
    await card.getByRole('button', { name: windows ? 'Папка в Проводнике' : 'Папка в Finder' }).click();
    assert.deepEqual(await page.evaluate(() => window.pdfCalls),
      [['open', 'test-checksum', false], ['test-checksum', 1, 0], ['test-checksum', 1, 12], ['test-checksum', 2, 0], ['test-checksum', 3, 0],
       ['open', 'test-checksum', false], ['open', 'other-checksum', true]]);
    await page.evaluate(() => { window.partialPDF = true; });
    await card.getByRole('button', { name: 'Читать по страницам' }).click();
    await card.getByRole('spinbutton', { name: 'Страница' }).fill('3');
    await card.getByRole('button', { name: 'Перейти' }).click();
    await expect(card).toContainText('Не удалось извлечь текст страницы');
    await expect(card.locator('.doc-text')).toBeEmpty();
    await page.reload();
    await page.locator('#open-prefs').click();
    await page.getByRole('button', { name: 'Оформление', exact: true }).click();
    await expect(sizes.getByRole('button', { name: 'Крупный' })).toHaveAttribute('aria-pressed', 'true');
    assert.deepEqual(errors, []);
    console.log(`${width}px ${windows ? 'Windows' : 'macOS'} ${theme}: file details, PDF navigation and revision handling — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  for (const [width, windows, theme] of [[390, true, 'light'], [1280, false, 'dark']]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try { await exercise(browser, width, windows, theme); } finally { await browser.close(); }
  }
})().catch((error) => { console.error(error); process.exitCode = 1; });
