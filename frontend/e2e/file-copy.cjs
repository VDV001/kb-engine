const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const { join, resolve } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const site = 'https://dvk.test/';
const root = resolve(process.env.DVK_DESKTOP_DIR || join(__dirname, '../../desktop/frontend'));
const output = process.env.DVK_E2E_OUTPUT;

async function exercise(browser, width, windows) {
  const page = await browser.newPage({
    viewport: { width, height: 820 }, colorScheme: windows ? 'light' : 'dark', reducedMotion: 'reduce',
    userAgent: windows ? 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chromium' : undefined,
  });
  const errors = [];
  page.on('pageerror', err => errors.push(err.message));

  const sep = windows ? '\\' : '/';
  const home = windows ? 'C:\\Users\\Example' : '/Users/example';
  const origin = { id: 'library', name: 'Библиотека', enabled: true, kind: 'folder', state: 'ok', path: home + sep + 'Библиотека' };
  const target = { id: 'copies', name: 'Резервные копии', enabled: true, kind: 'folder', state: 'ok',
    path: home + sep + 'Резервные копии ' + 'материалы проекта '.repeat(5).trim() };
  const name = 'Условия поставки.md';
  const path = origin.path + sep + name;
  const destination = target.path + sep + name;
  const revision = 'test-version-a';
  const ref = { path, revision };
  const modified = '2026-12-03T12:00:00Z';
  const file = { kind: 'doc', name, path, modified };
  const card = { ref, name, format: 'md', source: origin.path, size: 100, modified, index: 'current' };
  const searchSources = [origin, target].map(source => ({ ...source, root: source.path, found: source === origin ? 1 : 0 }));
  const records = new Map();
  const decisions = [];
  const opened = [];
  const historyRequests = [];
  let staleHistoryCursor = false;

  try {
    // The fixture lives outside the page so a reload creates fresh bindings and reads saved operations.
    await page.exposeFunction('copyFixture', (method, ...args) => {
      switch (method) {
        case 'plan': {
          assert.deepEqual(args, [ref, target.id]);
          const id = `operation-${records.size + 1}`;
          const op = { id, source: ref, folder: target.id, destination, initiator: 'human',
            state: 'pending', at: modified, confirmed: false };
          records.set(id, op);
          return op;
        }
        case 'decide': {
          const [id, decision] = args;
          const op = records.get(id);
          assert.equal(op.state, 'pending');
          assert.ok(['cancel', 'confirm'].includes(decision));
          decisions.push([id, decision]);
          const confirmed = decision === 'confirm';
          const updated = { ...op, confirmed, state: confirmed ? 'completed' : 'cancelled', canOpen: confirmed };
          records.set(id, updated);
          return updated;
        }
        case 'open':
          assert.equal(args[0], destination);
          assert.ok([...records.values()].some(op => op.state === 'completed'));
          opened.push(args[0]);
          break;
        case 'history':
          historyRequests.push(args[0]);
          if (historyRequests.length === 1 || historyRequests.length === 3 || (args[0] && staleHistoryCursor)) {
            throw new Error('История временно недоступна');
          }
          if (args[0] === 'operation-1') return {
            items: [{ ...records.get('operation-1'), id: 'older-operation', state: 'expired' }],
          };
          assert.equal(args[0], '');
          return { items: [...records.values()].reverse(), next: 'operation-1' };
        default:
          throw new Error(`Unexpected native call: ${method}`);
      }
    });
    await page.addInitScript(({ origin, target, card }) => {
      window.go = { main: { App: {
        Tabs: async () => [], Modules: async () => [],
        Accents: async () => JSON.parse(localStorage.getItem('fixture.accents') || '{"off":[]}'),
        SetAccents: async (value) => localStorage.setItem('fixture.accents', JSON.stringify(value)),
        Sources: async () => ({ sources: [origin, target], exclude: [] }), ServerStates: async () => [], StorageItems: async () => [],
        IndexStatus: async () => ({ indexed: 1, skipped: 0, building: false }), UpdateState: async () => ({}),
        FileCard: async path => {
          if (path !== card.ref.path) throw new Error('Unexpected file path');
          return card;
        },
        ChatNoteFolders: async () => [target],
        CopyFilePlan: (...args) => window.copyFixture('plan', ...args),
        CopyFileDecision: (...args) => window.copyFixture('decide', ...args),
        CopyFileHistory: (...args) => window.copyFixture('history', ...args),
        Open: (...args) => window.copyFixture('open', ...args),
      } } };
    }, { origin, target, card });
    await page.route('**/*', async route => {
      const url = new URL(route.request().url());
      if (!url.href.startsWith(site)) return route.abort();
      if (url.pathname === '/api/sources/search') return route.fulfill({ json: { hits: [], sources: searchSources } });
      if (url.pathname === '/api/files/search') {
        const hits = url.searchParams.get('q') === 'поставка' ? [file] : [];
        return route.fulfill({ json: { indexed: 1, skipped: 0, hits } });
      }
      if (url.pathname === '/api/files/read') return route.fulfill({ json: { text: 'Согласованные условия поставки' } });
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
      return route.fulfill({ path: join(root, url.pathname === '/' ? 'index.html' : url.pathname) });
    });
    await page.goto(site);
    await page.getByRole('searchbox').fill('поставка');
    const hit = page.locator('#results .hit').filter({ hasText: name });
    await hit.click();
    const copyButton = page.locator('#preview').getByRole('button', { name: 'Копировать файл…', exact: true });
    const plan = page.getByRole('dialog', { name: 'Копировать файл', exact: true });
    const confirm = plan.getByRole('button', { name: 'Подтвердить копирование' });

    async function prepare() {
      await copyButton.click();
      await plan.getByRole('combobox', { name: 'Папка для копии' }).selectOption(target.id);
      await plan.getByRole('button', { name: 'Проверить назначение' }).click();
      await expect(confirm).toBeVisible();
      await expect(plan.locator('dd').nth(0)).toHaveText(path);
      await expect(plan.locator('dd').nth(1)).toHaveText(destination);
    }
    await prepare();
    assert.deepEqual(decisions, []);
    await plan.getByText('Подробнее об операции', { exact: true }).click();
    await expect(plan.getByText(revision, { exact: true })).toBeVisible();
    assert.ok(await plan.evaluate(el => el.scrollWidth <= el.clientWidth));
    if (output) await page.screenshot({ path: join(output, `file-copy-plan-${width}.png`) });

    await page.keyboard.press('Escape');
    await expect(plan).toBeHidden();
    await expect(copyButton).toBeFocused();
    assert.deepEqual(decisions, [['operation-1', 'cancel']]);
    assert.equal(records.get('operation-1').state, 'cancelled');
    assert.deepEqual(opened, []);

    await prepare();
    await confirm.click();
    await expect(plan.getByRole('status')).toHaveText('Файл скопирован');
    await plan.getByRole('button', { name: 'Открыть копию' }).click();
    await expect.poll(() => opened.slice()).toEqual([destination]);
    assert.deepEqual(decisions, [['operation-1', 'cancel'], ['operation-2', 'confirm']]);

    await page.reload();
    await page.locator('#open-prefs').click();
    await page.getByRole('navigation', { name: 'Разделы настроек' }).getByRole('button', { name: 'Хранилище', exact: true }).click();
    await page.getByRole('button', { name: 'История действий с файлами' }).click();
    const history = page.getByRole('dialog', { name: 'История действий с файлами' });
    const retryHistory = history.getByRole('button', { name: 'Повторить загрузку истории' });
    await expect(history.getByRole('status')).toContainText('История временно недоступна');
    await expect(retryHistory).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(history.getByRole('heading', { name: 'Файл скопирован' })).toBeVisible();
    await expect(history.getByRole('heading', { name: 'Отменено' })).toBeVisible();
    await expect(history.getByText(destination, { exact: true })).toHaveCount(2);
    await expect(history.getByText(path, { exact: true })).toHaveCount(2);
    const openFromHistory = history.getByRole('button', { name: 'Открыть копию' });
    await expect(openFromHistory).toHaveCount(1);
    assert.deepEqual(historyRequests, ['', '']);
    await openFromHistory.click();
    await expect.poll(() => opened.slice()).toEqual([destination, destination]);
    assert.ok(await history.evaluate(el => el.scrollWidth <= el.clientWidth));
    if (output) await page.screenshot({ path: join(output, `file-copy-history-${width}.png`) });
    await history.getByRole('button', { name: 'Следующие действия' }).click();
    await expect(history.getByRole('status')).toContainText('История временно недоступна');
    await expect(history.getByRole('heading', { name: 'Файл скопирован' })).toBeVisible();
    await expect(retryHistory).toBeFocused();
    await retryHistory.click();
    await expect(retryHistory).toHaveCount(0);
    await expect(history.getByRole('heading', { name: 'Срок плана истек' })).toBeVisible();
    await expect(history.getByRole('heading', { name: 'Файл скопирован' })).toHaveCount(0);
    await history.getByRole('button', { name: 'В начало истории' }).click();
    await expect(history.getByRole('heading', { name: 'Файл скопирован' })).toBeVisible();
    assert.deepEqual(historyRequests, ['', '', 'operation-1', 'operation-1', '']);
    staleHistoryCursor = true;
    await history.getByRole('button', { name: 'Следующие действия' }).click();
    await expect(retryHistory).toBeFocused();
    await history.getByRole('button', { name: 'В начало истории' }).click();
    await expect(retryHistory).toHaveCount(0);
    await expect(history.getByRole('heading', { name: 'Файл скопирован' })).toBeVisible();
    assert.deepEqual(historyRequests.slice(-2), ['operation-1', '']);
    const firstDetails = () => history.locator('details').first();
    await expect(firstDetails()).toHaveJSProperty('open', false);
    await page.keyboard.press('Escape');
    await expect(history).toBeHidden();
    await page.getByRole('button', { name: 'Оформление', exact: true }).click();
    const appearance = page.getByLabel('Подробности операции', { exact: true });
    await expect(appearance).toHaveValue('collapsed');
    await appearance.selectOption('expanded');
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('fixture.accents'))?.look?.['file-action-details'])).toBe('expanded');

    await page.reload();
    await page.locator('#open-prefs').click();
    await page.getByRole('button', { name: 'Оформление', exact: true }).click();
    await expect(appearance).toHaveValue('expanded');
    await page.getByRole('navigation', { name: 'Разделы настроек' }).getByRole('button', { name: 'Хранилище', exact: true }).click();
    await page.getByRole('button', { name: 'История действий с файлами' }).click();
    await expect(firstDetails()).toHaveJSProperty('open', true);
    await expect(firstDetails().getByText('operation-2', { exact: true })).toBeVisible();
    assert.ok(await history.evaluate(el => el.scrollWidth <= el.clientWidth));
    if (output) await page.screenshot({ path: join(output, `file-copy-appearance-${width}.png`) });
    await firstDetails().locator('summary').click();
    await expect(firstDetails()).toHaveJSProperty('open', false);

    assert.deepEqual(errors, []);
    console.log(`${width}px ${windows ? 'Windows' : 'macOS'}: plan, Escape, confirmed copy, history after reload — OK`);
  } finally {
    await page.close();
  }
}

(async () => {
  if (output) mkdirSync(output, { recursive: true });
  for (const [width, windows] of [[390, true], [1280, false]]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try { await exercise(browser, width, windows); } finally { await browser.close(); }
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
