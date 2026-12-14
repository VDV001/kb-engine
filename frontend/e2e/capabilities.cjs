const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');
const root = path.resolve(process.env.DVK_DESKTOP_DIR || path.join(__dirname, '../../desktop/frontend'));
const screenshots = process.env.DVK_E2E_OUTPUT;

async function run(browser, width, theme) {
  const page = await browser.newPage({ viewport: {width, height: 844}, colorScheme: theme, reducedMotion: 'reduce' });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.addInitScript(() => {
    const localName = 'Материалы ' + 'длинноеназвание'.repeat(6);
    const operation = (id, name, action, network) => ({
      id, name, action, network, local_file: !network, version: 1, formats: ['application/pdf'],
      input: {properties: {path: {type: 'string', description: 'Путь к файлу'}}},
      output: {properties: {status: {type: 'string', description: 'Результат'}}},
      prerequisites: ['Выберите папку'],
    });
    const scope = (key, name, enabled, account = '') => ({
      name, source_id: key, connection_id: account,
      human: {status: 'available'}, agent: {status: enabled ? 'available' : 'denied'},
    });
    const policy = () => JSON.parse(sessionStorage.getItem('policy') || '{"read_pdf_page":true,"search_google_drive":false,"copy_local_file":false}');
    window.go = {main: {App: {
      Sources: async () => ({ sources: [
        {id: 'docs', name: sessionStorage.getItem('name') || localName, kind: 'folder', enabled: true, path: '/docs', count: 5, state: sessionStorage.getItem('missing') ? 'missing' : 'ok'},
        {id: 'catalog', kind: 'catalog', enabled: true, path: '/catalog.json', count: 7, state: 'ok'},
        {id: 'srv', kind: 'server', enabled: true, url: 'https://example.invalid', count: 0, state: 'ok'},
      ] }),
      SetSources: async sources => sessionStorage.setItem('name', sources[0].name),
      Modules: async () => [], Tabs: async () => [],
      Accents: async () => JSON.parse(sessionStorage.getItem('accents') || '{"off":[]}'),
      SetAccents: async accents => sessionStorage.setItem('accents', JSON.stringify(accents)),
      Connections: async () => [{id: 'srv', kind: 'kbserver', name: 'Server', section: 'sources', detail: 'https://example.invalid', status: 'OK', ok: true}], UpdateState: async () => ({}), ServerStates: async () => [{
        id: 'srv', enabled: true, url: 'https://example.invalid', count: 0,
        state: sessionStorage.getItem('online') ? 'ok' : 'missing', hasToken: true,
      }],
      IndexStatus: async () => ({indexed: 0, skipped: 0, building: false}),
      CapabilityCatalog: async () => {
        const p = policy();
        return [
          {operation: operation('read_pdf_page', 'Читать PDF по страницам', 'read', false), scopes: [scope('docs', localName, p.read_pdf_page)]},
          {
            operation: operation('search_google_drive', 'Искать файлы на Google Диске', 'read', true),
            scopes: [{
              ...scope('drive', 'Общая папка', p.search_google_drive, 'google'),
              ...(sessionStorage.getItem('futureDrivePolicy') ? { agent: { status: 'unsupported', next_action: 'Обновите DVK для этой версии разрешений' } } : {}),
            }],
          },
          {operation: operation('copy_local_file', 'Предложить копирование файла', 'plan', false), scopes: [scope('docs', localName, p.copy_local_file)]},
          {
            operation: { ...operation('future_action', 'Новая возможность', 'read', false), version: 99 },
            scopes: [scope('future', 'Папка из новой версии', true)],
          },
        ];
      },
      SetCapabilityAccess: async (id, scope, on) => {
        if (scope !== (id === 'search_google_drive' ? 'google' : 'docs')) throw Error('wrong scope');
        sessionStorage.setItem('policy', JSON.stringify({...policy(), [id]: on}));
      },
    }}};
  });
  await page.route('https://dvk.test/**', async route => {
    const url = new URL(route.request().url());
    const loc = url.pathname === '/' ? 'index.html' : url.pathname.slice(1);
    if (url.pathname === '/api/files/search') return route.fulfill({json: {indexed: 0, skipped: 0, hits: []}});
    if (url.pathname === '/api/sources/search') return route.fulfill({json: {hits: [], sources: []}});
    if (loc.startsWith('api/')) return route.fulfill({json: {}});
    try { return await route.fulfill({path: path.join(root, loc)}); }
    catch { return route.fulfill({status: 404, body: ''}); }
  });
  await page.goto('https://dvk.test/');
  await page.evaluate(() => openSettings('conn'));
  const pdf = page.locator('.capability-card').filter({has: page.getByRole('heading', {name: 'Читать PDF по страницам'})});
  const copy = page.locator('.capability-card').filter({has: page.getByRole('heading', {name: 'Предложить копирование файла'})});
  const drive = page.locator('.capability-card').filter({has: page.getByRole('heading', {name: 'Искать файлы на Google Диске'})});
  const future = page.locator('.capability-card').filter({has: page.getByRole('heading', {name: 'Новая возможность'})});
  const heading = page.getByRole('heading', {name: 'Встроенные возможности'});
  const help = page.getByRole('button', {name: 'Как настроить права'});
  await expect(help).toHaveCSS('text-decoration-line', 'none');
  if (width >= 1280) {
    const titleBox = await heading.boundingBox();
    const helpBox = await help.boundingBox();
    assert.ok(helpBox.x > titleBox.x, 'help button belongs on the heading row');
    assert.ok(Math.abs(titleBox.y + titleBox.height / 2 - helpBox.y - helpBox.height / 2) <= 1);
  }
  await expect(pdf).toHaveCount(0);
  await expect(copy).toHaveCount(0);
  await drive.locator('summary').click();
  await expect(drive.locator('details')).toHaveJSProperty('open', true);
  await expect(future.getByRole('status')).toContainText('Требуется обновление DVK');
  await expect(future.getByRole('button')).toHaveCount(0);
  await expect(future).not.toContainText('Папка из новой версии');
  await future.locator('summary').click();
  await expect(future).toContainText('future_action');
  await expect(future).toContainText('99');
  if (screenshots) await future.screenshot({path: path.join(screenshots, `capability-schema-${width}-${theme}.png`)});
  await drive.getByRole('button', {name: 'Разрешить агенту'}).click();
  await expect(drive.getByRole('button', {name: 'Запретить агенту'})).toBeFocused();
  await page.evaluate(() => openSettings('sources'));
  await expect(drive).toHaveCount(0);
  const folder = page.locator('#sources .src-row').first();
  await expect(page.locator('#sources .source-rights')).toHaveCount(3);
  const link = page.locator('#sources .source-connection');
  await expect(link).toHaveCSS('text-decoration-line', 'none');
  await link.click();
  await expect(page.locator('[data-conn-check="srv"]')).toBeFocused();
  const serverStatus = page.locator('[data-server-state="srv"]');
  await expect(serverStatus).toContainText('нет связи');
  await page.evaluate(() => sessionStorage.setItem('online', '1'));
  await page.locator('[data-conn-check="srv"]').click();
  await expect(serverStatus).toContainText('0 записей');
  await page.evaluate(() => openSettings('sources'));
  await expect(page.locator('#sources .src-row').last()).toContainText('0 записей');
  await folder.locator('[data-edit]').click();
  await page.locator('#sources input[id^=en-]').fill('Новая подпись');
  await link.click();
  await expect(folder.locator('input[id^=en-]')).toHaveValue('Новая подпись');
  await expect(folder.locator('[data-save] .confirm-icon')).toBeVisible();
  await folder.locator('input[id^=en-]').press('Enter');
  await expect(folder.locator('[data-edit]')).toBeFocused();
  await expect(page.locator('#save-settings')).toBeDisabled();
  await folder.locator('.source-rights > summary').click();
  await expect(pdf).toBeVisible();
  await expect(pdf).toHaveCSS('background-image', /linear-gradient/);
  await expect(pdf.locator('details')).toHaveJSProperty('open', false);
  await expect(page.locator('#sources')).toContainText('Новая подпись');
  await expect(page.locator('#sources')).not.toContainText('Материалы');
  await pdf.locator('summary').focus();
  await page.keyboard.press('Enter');
  await expect(pdf.getByText('application/pdf')).toBeVisible();
  const revoke = pdf.getByRole('button', {name: 'Запретить агенту'});
  await revoke.focus();
  await page.keyboard.press('Enter');
  await expect(pdf.getByRole('button', {name: 'Разрешить агенту'})).toBeFocused();
  await expect(pdf).toContainText('Агент · Без доступа');
  await expect(pdf).toContainText('Вы · Доступно');
  await expect(pdf.getByText('application/pdf')).toBeVisible();
  await copy.getByRole('button', {name: 'Разрешить предлагать'}).click();
  await expect(copy.getByRole('button', {name: 'Запретить предлагать'})).toBeFocused();
  assert.equal(await page.locator('.capability-card').evaluateAll(els => els.some(el => el.scrollWidth > el.clientWidth)), false);
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
  await pdf.scrollIntoViewIfNeeded();
  if (screenshots) await page.screenshot({path: path.join(screenshots, `capabilities-${width}-${theme}.png`)});
  const openFolder = async () => {
    await page.evaluate(() => openSettings('sources'));
    await folder.locator('.source-rights > summary').click();
  };
  await page.reload();
  await openFolder();
  await expect(pdf.getByRole('button', {name: 'Разрешить агенту'})).toBeVisible();
  await expect(copy.getByRole('button', {name: 'Запретить предлагать'})).toBeVisible();
  await page.evaluate(() => sessionStorage.setItem('missing', '1'));
  await page.reload();
  await openFolder();
  await expect(folder.locator('.source-rights')).toContainText('Папка недоступна');
  await expect(pdf.getByRole('button', {name: 'Разрешить агенту'})).toHaveCount(0);
  await expect(copy.getByRole('button', {name: 'Запретить предлагать'})).toBeVisible();
  await page.evaluate(() => sessionStorage.setItem('futureDrivePolicy', 'true'));
  await page.evaluate(() => openSettings('conn'));
  await expect(drive).toContainText('Агент · Не поддерживается');
  await expect(drive).toContainText('Обновите DVK для этой версии разрешений');
  await expect(drive.getByRole('button')).toHaveCount(0);
  await page.evaluate(() => openSettings('look'));
  await page.getByRole('switch', {name: 'Выключить: Подключения: линии возможностей'}).click();
  await expect(page.locator('body')).toHaveClass(/no-capability-edge/);
  await openFolder();
  await expect(pdf).toHaveCSS('background-image', 'none');
  await page.reload();
  await openFolder();
  await expect(pdf).toHaveCSS('background-image', 'none');
  assert.deepEqual(errors, []);
  await page.close();
  console.log(`${width}px ${theme}: permissions, version gates, details, keyboard, persistence, long names and overflow passed`);
}

(async () => {
  if (screenshots) await fs.mkdir(screenshots, {recursive: true});
  for (const [width, theme] of [[390, 'light'], [1280, 'dark']]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try { await run(browser, width, theme); } finally { await browser.close(); }
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
