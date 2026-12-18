const assert = require('node:assert/strict');
const { mkdir, readFile } = require('node:fs/promises');
const { join, resolve, sep } = require('node:path');
const { chromium } = require('playwright');
const { expect } = require('playwright/test');

const origin = 'https://phone.dvk.test';
const home = origin + '/m/';
const staticRoot = resolve(__dirname, '../../internal/adapter/phonepage/static');
const screenshots = process.env.DVK_PHONE_SCREENSHOTS;
const token = 'synthetic-phone-token';
const question = 'Где лежит тестовая инструкция?';
const progress = 'Проверяю тестовую базу';
const answer = 'Инструкция в разделе «Начало работы».';
const forgedAnswer = 'Поддельный ответ';
const keyText = Buffer.alloc(32, 17).toString('base64url');
const enc = new TextEncoder();
const dec = new TextDecoder();

async function scenario(browser, width, wire) {
  const context = await browser.newContext({ viewport: { width, height: 860 }, serviceWorkers: 'block', colorScheme: 'light', reducedMotion: 'reduce' });
  const diagnostics = process.env.DVK_HOME_ARTIFACTS;
  if (diagnostics) {
    await mkdir(diagnostics, { recursive: true });
    await context.tracing.start({ screenshots: true, snapshots: true });
  }
  try {
    const page = await context.newPage();
    await page.addInitScript(() => {
      let permission = 'default', subscription = null;
      Object.defineProperty(navigator, 'userAgent', { value: 'Synthetic iPhone' });
      Object.defineProperty(navigator, 'onLine', { get: () => localStorage.getItem('test-offline') !== 'yes' });
      Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => { window.copiedPairChoice = text; } }, configurable: true });
      const stuckWorker = localStorage.getItem('test-stuck-worker') === 'yes';
      Object.defineProperty(navigator, 'standalone', { value: stuckWorker, writable: true });
      Object.defineProperty(window, 'Notification', { value: {
        get permission() { return permission; },
        async requestPermission() { return (permission = 'granted'); },
      } });
      const registration = Object.assign(new EventTarget(), { active: {}, pushManager: {
        async getSubscription() { return subscription; },
        async subscribe(options) {
          subscription = {
            options,
            toJSON: () => ({ endpoint: 'https://web.push.apple.com/synthetic', keys: { p256dh: 'test', auth: 'test' } }),
            async unsubscribe() { subscription = null; return true; },
          };
          return subscription;
        },
      } });
      const workerContainer = Object.assign(new EventTarget(), {
        async register() {
          if (localStorage.getItem('test-no-worker')) throw new Error('offline at launch');
          return registration;
        },
        async getRegistration() { return undefined; },
        ready: stuckWorker ? new Promise(() => {}) : Promise.resolve(registration),
        controller: {},
      });
      window.updateChecks = 0;
      registration.update = async () => {
        window.updateChecks++;
        if (window.testUpdate === "pending") await new Promise(resolve => { window.releaseCheck = resolve; });
        if (window.testUpdate === "offline") throw new Error("offline");
        if (window.testUpdate !== "available") return registration;
        const installer = new EventTarget();
        registration.installing = installer;
        registration.dispatchEvent(new Event("updatefound"));
        window.finishPhoneDownload = () => {
          registration.waiting = { postMessage(message) {
            if (message !== "dvk-apply-update") return;
            window.finishPhoneActivation = () => {
              localStorage.setItem("test-update-applied", "yes");
              workerContainer.controller = {};
              workerContainer.dispatchEvent(new Event("controllerchange"));
            };
          } };
          registration.installing = null;
          installer.state = "installed";
          installer.dispatchEvent(new Event("statechange"));
        };
        return registration;
      };
      Object.defineProperty(navigator, 'serviceWorker', { value: workerContainer });
    });
    const key = await wire.importKey(keyText);
    const wrongKeyText = Buffer.alloc(32, 21).toString('base64url');
    const wrongKey = await wire.importKey(wrongKeyText);
    const deskSender = new Uint8Array(8).fill(3);
    const rows = [];
    const errors = [];
    const questions = [];
    const linkChecks = [];
    let allowedPhoneToken = token;
    let finishOlderPair;
    let pollsWithOldToken = 0;
    let pushSubscribed = false, pushTests = 0, pushWrites = 0;
    let finishPush, finishPushTest;
    let deferPushTest = false;
    let deferPush = false, pushDeletes = 0;
    page.on('pageerror', err => errors.push(err.message));

    async function deskMessage(chat, payload, sealWith = key) {
      const seq = rows.length + 1;
      const encrypted = await wire.seal(sealWith, { chat, from: 'desk', sender: deskSender, counter: BigInt(seq) }, enc.encode(JSON.stringify(payload)));
      rows.push({ seq, chat, from: 'desk', at: new Date().toISOString(), sealed: Buffer.from(encrypted).toString('base64') });
    }

    await context.route('**/*', async route => {
      const req = route.request();
      const url = new URL(req.url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname.startsWith('/m/')) {
        assert.equal(await req.headerValue('X-KB-Token'), null);
        const asset = resolve(staticRoot, url.pathname.slice(3) || 'index.html');
        if (!asset.startsWith(staticRoot + sep)) return route.abort();
        if (url.pathname === "/m/") {
          const html = await readFile(asset, 'utf8');
          return route.fulfill({ contentType: 'text/html; charset=utf-8', body: html.replace('__DVK_SHELL_VERSION__', 'a11c0de8275f') });
        }
        return route.fulfill({ path: asset });
      }
      if (!url.pathname.startsWith('/api/mail')) return route.fulfill({ status: 404 });
      const phoneToken = await req.headerValue('X-KB-Token');
      if (phoneToken === 'synthetic-race-old') {
        if (req.method() === 'HEAD') {
          await new Promise(resolve => { finishOlderPair = resolve; });
          return route.fulfill({ status: 204 });
        }
        pollsWithOldToken++;
        return route.fulfill({ status: 401 });
      }
      assert.ok([token, 'synthetic-replacement-token', 'synthetic-rejected-token'].includes(phoneToken));
      if (phoneToken !== allowedPhoneToken) return route.fulfill({ status: 401 });
      if (url.pathname === '/api/mail/push/key') return route.fulfill({ json: { key: 'BAECAw' } });
      if (url.pathname === '/api/mail/push' && req.method() === 'PUT') {
        pushWrites++;
        if (deferPush) await new Promise(resolve => { finishPush = resolve; });
        pushSubscribed = req.postDataJSON().endpoint === 'https://web.push.apple.com/synthetic';
        return route.fulfill({ status: 204 });
      }
      if (url.pathname === '/api/mail/push' && req.method() === 'DELETE') {
        pushDeletes++;
        pushSubscribed = false;
        return route.fulfill({ status: 204 });
      }
      if (url.pathname === '/api/mail/push/test') {
        assert.equal(req.method(), 'POST');
        pushTests++;
        const sent = pushSubscribed;
        if (deferPushTest) await new Promise(resolve => { finishPushTest = resolve; });
        return route.fulfill({ json: { sent } });
      }
      if (req.method() === 'HEAD' && url.pathname === '/api/mail') return route.fulfill({ status: 204 });
      if (req.method() === 'GET' && url.pathname === '/api/mail') {
        return route.fulfill({ json: { first: rows[0]?.seq ?? 0, more: false, messages: rows.filter(row => row.seq > Number(url.searchParams.get('after'))) } });
      }
      const chat = /^\/api\/mail\/([a-z0-9-]{1,64})$/.exec(url.pathname)?.[1];
      if (req.method() === 'POST' && chat) {
        const body = req.postDataJSON();
        assert.deepEqual(Object.keys(body), ['sealed']);
        assert.ok(!req.postData().includes(question));
        const decoded = await wire.open(key, chat, 'phone', Uint8Array.from(Buffer.from(body.sealed, 'base64')));
        const payload = JSON.parse(dec.decode(decoded.plain));
        if (chat.startsWith('desk-link-')) {
          assert.deepEqual(payload, { kind: 'desk', text: 'state' });
          linkChecks.push(chat);
        }
        if (payload.kind === 'question-v2') {
          assert.equal(payload.text, question);
          const seq = rows.length + 1;
          rows.push({ seq, chat, from: 'phone', at: new Date().toISOString(), sealed: body.sealed });
          const binding = { request: String(decoded.counter), requestSender: Buffer.from(decoded.sender).toString('hex'), executor: 'Компьютер' };
          questions.push({ chat, binding });
          await deskMessage(chat, { ...binding, kind: 'step', text: progress });
        }
        return route.fulfill({ status: 201, json: { seq: rows.length } });
      }
      return route.fulfill({ status: 404 });
    });

    await page.goto(home);
    await expect(page.getByRole('heading', { name: 'Подключите телефон к DVK' })).toBeVisible();
    const firstPairLink = home + '#pair=' + token + '.' + keyText;
    await page.goto(firstPairLink);
    const pairChoice = page.getByRole('dialog', { name: 'Где открыть DVK?' });
    await expect(pairChoice).toBeVisible();
    if (screenshots) await pairChoice.screenshot({ path: join(screenshots, `phone-qr-choice-${width}.png`) });
    await expect(page.locator('#shell')).toBeHidden();
    await expect(page).toHaveURL(home);
    await pairChoice.getByRole('button', { name: 'Скопировать ссылку для DVK' }).click();
    await expect(pairChoice.getByRole('status')).toContainText('Ссылка скопирована');
    assert.equal(await page.evaluate(() => window.copiedPairChoice), firstPairLink);
    await expect(page.locator('#shell')).toBeHidden();
    await pairChoice.getByRole('button', { name: 'Закрыть', exact: true }).click();
    await expect(pairChoice).toBeHidden();
    await page.goto(firstPairLink);
    await pairChoice.getByRole('button', { name: 'Открыть в Safari' }).click();
    const recent = page.getByRole('button', { name: /Новый чат/ });
    await expect(recent).toBeVisible();
    await expect(page).toHaveURL(home);
    await page.evaluate(key => { location.hash = '#pair=synthetic-race-old.' + key; }, keyText);
    await pairChoice.getByRole('button', { name: 'Открыть в Safari' }).click();
    await expect.poll(() => !!finishOlderPair).toBe(true);
    await page.evaluate(key => { location.hash = '#pair=synthetic-phone-token.' + key; }, keyText);
    const newerPairResponse = page.waitForResponse(response => response.request().method() === 'HEAD' && response.request().headers()['x-kb-token'] === token);
    await pairChoice.getByRole('button', { name: 'Открыть в Safari' }).click();
    await newerPairResponse;
    const oldPairResponse = page.waitForResponse(response => response.request().method() === 'HEAD' && response.request().headers()['x-kb-token'] === 'synthetic-race-old');
    finishOlderPair();
    await oldPairResponse;
    await page.evaluate(key => { location.hash = '#pair=synthetic-race-old.' + key + '!'; }, keyText);
    await expect(page).toHaveURL(home);
    await expect(page.locator('#note')).toContainText('Ссылка привязки повреждена');
    await expect(recent).toBeVisible();
    assert.equal(pollsWithOldToken, 0);
    const tools = page.locator('.top-tools');
    const headerIcons = tools.locator('svg:visible');
    for (const item of [tools, tools.locator('[data-theme-btn]'), tools.locator('#show-appearance')]) {
      await expect(item).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
      await expect(item).toHaveCSS('border-width', '0px');
      await expect(item).toHaveCSS('height', '44px');
    }
    await expect(headerIcons).toHaveCount(2);
    for (const icon of await headerIcons.all()) {
      await expect(icon).toHaveCSS('width', '16px');
      await expect(icon).toHaveCSS('stroke', /#icon-spec/);
    }
    await page.locator('#side [data-theme-btn]').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    await recent.click();
    const messages = page.locator('#msgs');
    await page.getByRole('textbox', { name: 'Вопрос' }).fill(question);
    await page.getByRole('button', { name: 'Отправить' }).click();
    await expect(messages.getByText(question)).toBeVisible();
    await expect(messages.getByText(progress, { exact: true })).toBeVisible();
    assert.equal(questions.length, 1);
    const { chat, binding } = questions[0];
    if (screenshots) await page.screenshot({ path: join(screenshots, `phone-progress-${width}.png`) });
    await deskMessage(chat, { ...binding, kind: 'answer', text: forgedAnswer }, wrongKey);
    await deskMessage(chat, { ...binding, kind: 'answer', text: answer });
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await expect(messages.getByText(answer, { exact: true })).toBeVisible();
    await expect(messages.getByText(forgedAnswer, { exact: true })).toHaveCount(0);
    const outgoing = messages.locator('.me').filter({ hasText: question });
    const author = messages.locator('.executor-chip');
    await expect(outgoing).toHaveCSS('background-image', /linear-gradient.*rgb\(94, 143, 208\).*rgb\(143, 199, 154\)/);
    await expect(author).toHaveText('Компьютер');
    await expect(author).toHaveCSS('border-top-width', '1px');
    if (screenshots) await page.screenshot({ path: join(screenshots, `phone-answer-${width}.png`) });

    await page.reload();
    await page.locator('#chat-list').getByRole('button', { name: new RegExp(question.slice(0, -1)) }).click();
    await expect(messages.getByText(answer, { exact: true })).toBeVisible();

    const chatRow = page.locator('#chat-list').getByRole('button', { name: new RegExp(question.slice(0, -1)) });
    const showChatList = async () => {
      if (width < 900 && await page.locator('#chat').isVisible()) {
        await page.getByRole('button', { name: 'Назад', exact: true }).click();
      }
    };
    const openAppearance = async () => {
      await showChatList();
      await page.getByRole('button', { name: 'Настройки', exact: true }).click();
      await page.getByRole('button', { name: 'Оформление', exact: true }).click();
    };
    assert.equal(await page.locator('.top-tools #show-appearance svg circle').count(), 1);
    const appearance = page.getByRole('dialog', { name: 'Настройки' });
    const frame = appearance.getByLabel('Мои сообщения', { exact: true });
    const marker = appearance.getByLabel('Активный чат', { exact: true });
    const chip = appearance.getByLabel('Автор ответа', { exact: true });
    const palette = appearance.getByLabel('Палитра градиента', { exact: true });
    const appearanceTheme = appearance.getByLabel('Тема', { exact: true });
    const closeAppearance = appearance.getByRole('button', { name: 'Закрыть настройки', exact: true });
    if (width === 390) {
      await page.evaluate(() => {
        document.documentElement.style.setProperty('--phone-safe-top', '59px');
        document.documentElement.style.setProperty('--phone-safe-bottom', '34px');
        document.documentElement.style.setProperty('--phone-safe-right', '47px');
      });
    }
    await openAppearance();
    await expect(frame).toBeChecked();
    await expect(marker).not.toBeChecked();
    await expect(chip).toBeChecked();
    const panel = await appearance.boundingBox();
    assert.ok(panel && (width === 390 ? panel.x === 0 && panel.width === width : panel.x > width / 2));
    if (width === 390) {
      assert.ok((await closeAppearance.boundingBox()).y >= 71);
      const reset = appearance.getByRole('button', { name: 'Сбросить оформление' });
      const scrollBody = appearance.locator('#phone-appearance-pane');
      await scrollBody.evaluate(body => { body.scrollTop = body.scrollHeight; });
      const resetBox = await reset.boundingBox();
      const bodyBox = await scrollBody.boundingBox();
      assert.ok(resetBox && bodyBox && resetBox.y + resetBox.height <= bodyBox.y + bodyBox.height + 1);
      await page.setViewportSize({ width: 844, height: 390 });
      assert.ok((await closeAppearance.boundingBox()).x + 44 <= 844 - 47);
      assert.ok((await appearance.boundingBox()).height <= 390 - 59 - 34);
      await page.setViewportSize({ width, height: 860 });
      await appearance.locator('#phone-appearance-pane').evaluate(body => { body.scrollTop = 0; });
    }
    const presets = appearance.getByRole('group', { name: 'Наборы акцентов' });
    const own = presets.getByRole('button', { name: /^Твой выбор \(\d+\)$/ });
    const all = presets.getByRole('button', { name: 'Все 7', exact: true });
    const none = presets.getByRole('button', { name: 'Ничего', exact: true });
    await expect(own).toHaveText('Твой выбор (4)');
    await all.click();
    await expect(marker).toBeChecked();
    await expect(own).toHaveText('Твой выбор (4)');
    await none.click();
    await expect(own).toHaveText('Твой выбор (4)');
    await expect(frame).not.toBeChecked();
    await expect(chip).not.toBeChecked();
    await own.click();
    await expect(frame).toBeChecked();
    await expect(marker).not.toBeChecked();
    await expect(chip).toBeChecked();
    await palette.selectOption('warm');
    await expect(appearance.locator('.appearance-swatch')).toHaveCSS('background-image', /linear-gradient.*rgb\(232, 184, 74\)/);
    const headerAccent = appearance.getByRole('switch', { name: 'Цветные иконки' });
    const density = appearance.getByLabel('Плотность');
    await headerAccent.uncheck();
    await expect(page.locator('html')).not.toHaveAttribute('data-phone-header-accent', '');
    await expect(tools.locator('#show-appearance svg')).not.toHaveCSS('stroke', /#icon-spec/);
    await headerAccent.check();
    await expect(tools.locator('#show-appearance svg')).toHaveCSS('stroke', /#icon-spec/);
    await density.selectOption('compact');
    await expect(page.locator('html')).toHaveAttribute('data-phone-density', 'compact');
    await marker.check();
    await expect(own).toHaveText('Твой выбор (5)');
    await appearanceTheme.selectOption('dark');
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    if (screenshots) await page.screenshot({ path: join(screenshots, `phone-appearance-${width}.png`) });
    if (width < 900) {
      await closeAppearance.click();
      await chatRow.click();
    } else {
      await page.mouse.click(panel.x + 8, panel.y + 8);
      await expect(appearance).toBeVisible();
      await page.mouse.click(panel.x - 12, panel.y + 24);
      await expect(appearance).toBeHidden();
      await expect(page.getByRole('button', { name: 'Настройки', exact: true })).toBeFocused();
    }
    await expect(outgoing).toHaveCSS('background-image', /linear-gradient.*rgb\(232, 184, 74\)/);
    if (screenshots) await page.screenshot({ path: join(screenshots, `phone-answer-dark-${width}.png`) });
    const selectedMarker = () => chatRow.evaluate(row => getComputedStyle(row, '::before').backgroundImage);
    await showChatList();
    await expect.poll(selectedMarker).toMatch(/linear-gradient.*rgb\(232, 184, 74\)/);
    await page.emulateMedia({ forcedColors: 'active' });
    await expect.poll(() => chatRow.evaluate(row => getComputedStyle(row, '::before').borderInlineStartStyle)).toBe('solid');
    await openAppearance();
    await expect(own).toHaveAttribute('aria-pressed', 'true');
    await expect(own).toHaveCSS('border-top-width', '2px');
    await expect(all).toHaveCSS('border-top-width', '1px');
    await all.click();
    await closeAppearance.focus();
    await expect(all).toHaveCSS('border-top-width', '2px');
    await expect(own).toHaveCSS('border-top-width', '1px');
    await own.click();
    await closeAppearance.click();
    await page.emulateMedia({ forcedColors: null });
    await page.emulateMedia({ contrast: 'more' });
    await openAppearance();
    await expect(appearance.getByRole('heading', { name: 'Настройки' })).toHaveCSS('background-image', 'none');
    await closeAppearance.click();
    await page.emulateMedia({ contrast: null });

    await openAppearance();
    await frame.uncheck();
    await chip.uncheck();
    await closeAppearance.click();
    await page.reload();
    await chatRow.click();
    await expect(outgoing).toHaveCSS('background-image', 'none');
    await expect(author).toHaveCSS('border-top-width', '0px');
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await showChatList();
    await expect.poll(selectedMarker).toMatch(/linear-gradient.*rgb\(232, 184, 74\)/);
    await openAppearance();
    await expect(palette).toHaveValue('warm');
    await expect(density).toHaveValue('compact');
    await all.click();
    await expect(frame).toBeChecked();
    await expect(chip).toBeChecked();
    await none.click();
    await expect(marker).not.toBeChecked();
    await own.click();
    await expect(frame).not.toBeChecked();
    await expect(marker).toBeChecked();
    await expect(chip).not.toBeChecked();
    await appearance.getByRole('button', { name: 'Сбросить оформление' }).click();
    await expect(frame).toBeChecked();
    await expect(marker).not.toBeChecked();
    await expect(chip).toBeChecked();
    await expect(palette).toHaveValue('cool');
    await expect(appearanceTheme).toHaveValue('system');
    await expect(density).toHaveValue('normal');
    await closeAppearance.click();
    assert.equal(questions.length, 1);
    if (width < 900) await chatRow.click();
    await page.getByRole('textbox', { name: 'Вопрос' }).fill(question);
    await page.getByRole('button', { name: 'Отправить' }).click();
    await expect.poll(() => questions.length).toBe(2);
    const next = questions[1];
    const longExecutor = '機'.repeat(39) + '1';
    await deskMessage(next.chat, { ...next.binding, executor: longExecutor, kind: 'answer', text: answer });
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    const longChip = messages.locator('.executor-chip').getByText(longExecutor, { exact: true });
    await expect(longChip).toBeVisible();
    await expect.poll(() => longChip.evaluate(node => node.scrollWidth - node.clientWidth)).toBe(0);
    await page.locator(width < 900 ? '#desk-main' : '#desk').click();
    const desk = page.locator('#desk-view');
    await expect(desk.locator('.card').first()).toHaveCSS('background-image', 'none');
    await expect(desk.getByText('Привязан', { exact: true })).toHaveCSS('border-top-style', 'solid');
    if (screenshots) await desk.screenshot({ path: join(screenshots, `phone-desk-default-${width}.png`) });
    await expect(desk.getByRole('button', { name: 'Настройки', exact: true })).toHaveCount(0);
    if (width < 900) await page.getByRole('button', { name: 'Назад', exact: true }).click();
    await openAppearance();
    const deskAppearance = page.getByRole('dialog', { name: 'Настройки' });
    const deskFrame = deskAppearance.getByLabel('Рамки карточек');
    const deskAccent = deskAppearance.getByLabel('Статусы и кнопки');
    await expect(deskFrame).not.toBeChecked();
    await expect(deskAccent).not.toBeChecked();
    await deskFrame.check();
    await deskAccent.check();
    await expect(page.locator('html')).toHaveAttribute('data-phone-desk-frame', '');
    await deskFrame.uncheck();
    await deskAppearance.getByLabel('Яркость акцентов').selectOption('bold');
    await deskAppearance.getByLabel('Палитра градиента').selectOption('warm');
    await expect(page.locator('html')).not.toHaveAttribute('data-phone-desk-frame', '');
    await expect(page.locator('html')).toHaveAttribute('data-phone-desk-accent', '');
    await expect(page.locator('html')).toHaveAttribute('data-phone-desk-tone', 'bold');
    await expect(page.locator('html')).toHaveAttribute('data-phone-palette', 'warm');
    await deskAppearance.getByRole('button', { name: 'Закрыть настройки' }).click();
    if (width < 900) await page.locator('#desk').click();
    await expect(desk.locator('.card').first()).toHaveCSS('background-image', 'none');
    await expect(desk.locator('#check-link')).toHaveCSS('background-image', /linear-gradient.*linear-gradient/);
    if (screenshots) await desk.screenshot({ path: join(screenshots, `phone-desk-appearance-${width}.png`) });
    const checkLink = page.getByRole('button', { name: 'Проверить связь' });
    const linkStatus = page.locator('#check-link-status');
    await page.clock.install();
    await checkLink.click();
    await expect(linkStatus).toHaveText('Ждём ответ от компьютера…');
    await expect(checkLink).toBeDisabled();
    await expect.poll(() => linkChecks.length).toBe(1);
    await deskMessage(linkChecks[0], { kind: 'desk' }, wrongKey);
    await deskMessage('desk-link-unrelated', { kind: 'desk' });
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await expect(linkStatus).toHaveText('Ждём ответ от компьютера…');
    await deskMessage(linkChecks[0], { kind: 'desk' });
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await expect(linkStatus).toHaveText('Компьютер ответил. Связь работает.');
    await expect(checkLink).toBeEnabled();

    await checkLink.click();
    await expect.poll(() => linkChecks.length).toBe(2);
    assert.notEqual(linkChecks[1], linkChecks[0]);
    await deskMessage(linkChecks[0], { kind: 'desk' });
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await expect(linkStatus).toHaveText('Ждём ответ от компьютера…');
    await page.clock.fastForward(30_000);
    await expect(linkStatus).toHaveText('Компьютер не ответил за 30 секунд. Проверьте, открыт ли DVK.');
    await expect(checkLink).toBeEnabled();
    const push = page.getByRole('region', { name: 'Уведомления' });
    const pushStatus = push.locator('#push-status');
    await expect(pushStatus).toHaveText('DVK открыт в Safari');
    await expect(push.getByText('Как открыть DVK с экрана «Домой»')).toBeVisible();
    await expect(push.getByRole('button', { name: 'Отправить тест' })).toBeHidden();
    await page.evaluate(() => { navigator.standalone = true; });
    await push.getByRole('button', { name: 'Обновить статус' }).click();
    await expect(pushStatus).toHaveText('Выключены');
    await expect(push.getByRole('status')).toContainText('Уведомления выключены');
    deferPush = true;
    const enable = push.getByRole('button', { name: 'Включить уведомления' });
    await enable.click();
    await expect(pushStatus).toHaveText('Подключаем…');
    await expect(enable).toBeDisabled();
    await expect(push.getByRole('button', { name: 'Отправить тест' })).toBeHidden();
    await expect.poll(() => pushWrites).toBe(1);
    await page.evaluate(() => {
      document.dispatchEvent(new Event('visibilitychange'));
      window.dispatchEvent(new Event('online'));
    });
    deferPush = false;
    finishPush();
    await expect(pushStatus).toHaveText('Включены');
    await expect(push.getByRole('status')).toContainText('Уведомления включены');
    assert.equal(pushWrites, 1);
    deferPush = true;
    const refresh = push.locator('#push-refresh');
    await refresh.click();
    await expect(refresh).toBeDisabled();
    await expect(push.getByRole('status')).toContainText('Проверяем');
    await expect.poll(() => pushWrites).toBe(2);
    deferPush = false;
    finishPush();
    await expect(refresh).toBeEnabled();
    await expect(push.getByRole('status')).toContainText('Подписка подтверждена');
    assert.equal(pushTests, 0);
    assert.equal(await push.evaluate(node => node.scrollWidth - node.clientWidth), 0);
    const pairedBadge = desk.getByText('Привязан', { exact: true });
    for (const w of width === 390 ? [320, 393, 390] : [width]) {
      await page.setViewportSize({ width: w, height: 860 });
      await expect(page.locator('#title')).toHaveText('Связь и уведомления');
      await expect(desk.getByRole('heading', { name: 'Компьютер' })).toBeVisible();
      assert.equal(await page.locator('#title').evaluate(node => node.scrollWidth - node.clientWidth), 0);
      const pairBox = await pairedBadge.boundingBox(), pushBox = await pushStatus.boundingBox();
      assert.equal(pairBox.x + pairBox.width, pushBox.x + pushBox.width, 'align status badges on the right');
      assert.equal(pairBox.height, pushBox.height);
      assert.equal(await desk.evaluate(node => node.scrollWidth - node.clientWidth), 0);
      if (screenshots && w === 393) {
        await desk.evaluate(node => { node.scrollTop = 0; });
        await page.screenshot({ path: join(screenshots, 'desk-393.png') });
      }
    }
    if (screenshots) await push.screenshot({ path: join(screenshots, `phone-notifications-${width}.png`) });
    await push.getByRole('button', { name: 'Отправить тест' }).click();
    await expect(push.getByRole('status')).toContainText('«Тест уведомлений»');
    assert.equal(pushTests, 1);
    deferPushTest = true;
    await push.getByRole('button', { name: 'Отправить тест' }).click();
    await expect.poll(() => pushTests).toBe(2);
    deferPush = true;
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await expect.poll(() => pushWrites).toBe(3);
    await push.getByRole('button', { name: 'Выключить', exact: true }).click();
    await expect(pushStatus).toHaveText('Отключаем…');
    assert.equal(pushDeletes, 0);
    deferPush = false;
    finishPush();
    await expect(pushStatus).toHaveText('Выключены');
    assert.equal(pushDeletes, 1);
    const lateTest = page.waitForResponse(`${origin}/api/mail/push/test`);
    finishPushTest();
    await (await lateTest).finished();
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await expect(push.getByRole('status')).toHaveText('Уведомления выключены.');
    assert.equal(pushSubscribed, false);

    await page.getByText('Обновить привязку', { exact: true }).click();
    await page.getByLabel('Ссылка привязки').fill(home + '#pair=synthetic-replacement-token.' + wrongKeyText);
    await page.getByRole('button', { name: 'Подключить по ссылке' }).click();
    const activeRebind = page.getByRole('dialog', { name: 'Обновить привязку?' });
    await expect(activeRebind).toBeVisible();
    await page.evaluate(key => { navigator.standalone = false; location.hash = '#pair=synthetic-replacement-token.' + key; }, wrongKeyText);
    await expect(activeRebind).toBeHidden();
    await pairChoice.getByRole('button', { name: 'Открыть в Safari' }).click();
    await expect(activeRebind).toBeVisible();
    if (screenshots) await activeRebind.screenshot({ path: join(screenshots, `phone-rebind-${width}.png`) });
    await activeRebind.getByRole('button', { name: 'Оставить текущую' }).click();
    await expect(activeRebind).toBeHidden();
    await expect(page.locator('#shell')).toBeVisible();

    const pairing = page.getByRole('heading', { name: 'Подключите телефон к DVK' });
    const linkField = page.getByLabel('Ссылка привязки');
    const submitPairLink = page.getByRole('button', { name: 'Подключить по ссылке' });
    allowedPhoneToken = '';
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await expect(pairing).toBeVisible();
    await expect(page.locator('#shell')).toBeHidden();
    await expect(page.locator('#pair-state')).toContainText('kb-сервер отклонил доступ');
    const readPhoneStore = (key) => page.evaluate(key => new Promise((resolve, reject) => {
      const open = indexedDB.open('dvk-phone', 1);
      open.onerror = () => reject(open.error);
      open.onsuccess = () => {
        const db = open.result, tx = db.transaction('kv');
        const value = tx.objectStore('kv').get(key);
        tx.oncomplete = () => { db.close(); resolve(value.result); };
      };
    }), key);
    await expect.poll(() => readPhoneStore('pairing-rejected')).toBe(true);
    await page.evaluate(() => localStorage.setItem('test-offline', 'yes'));
    await page.reload();
    await expect(pairing).toBeVisible();
    await expect(page.locator('#shell')).toBeHidden();
    await expect(page.locator('#pair-state')).toBeVisible();
    await page.evaluate(() => localStorage.removeItem('test-offline'));
    allowedPhoneToken = token;
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await expect(pairing).toBeHidden();
    await expect(chatRow).toBeVisible();

    allowedPhoneToken = 'synthetic-replacement-token';
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await expect(pairing).toBeVisible();
    await linkField.fill('https://other.dvk.test/m/#pair=' + allowedPhoneToken + '.' + keyText);
    await submitPairLink.click();
    await expect(page.locator('#pair-form-status')).toContainText('другого kb-сервера');
    await expect(pairing).toBeVisible();
    const editPhoneState = patch => page.evaluate(({ item, pairToken }) => new Promise((resolve, reject) => {
      const open = indexedDB.open('dvk-phone', 1);
      open.onerror = () => reject(open.error);
      open.onsuccess = () => {
        const db = open.result, tx = db.transaction('kv', 'readwrite'), store = tx.objectStore('kv');
        const value = store.get('state');
        value.onsuccess = () => {
          const state = value.result;
          if (item) state.outbox.push(item);
          if (pairToken) state.pair.token = pairToken;
          store.put(state, 'state');
        };
        tx.oncomplete = () => { db.close(); resolve(); };
      };
    }), patch);
    const addOutboxItem = item => editPhoneState({ item });
    await addOutboxItem({ chat: 'pending', counter: '1', sealed: 'pending', drop: true });
    const previousPair = await readPhoneStore('state');
    assert.ok(previousPair.outbox.some(item => item.chat === 'pending'));
    const rebind = page.getByRole('dialog', { name: 'Обновить привязку?' });
    await linkField.fill(home + '#pair=synthetic-rejected-token.' + wrongKeyText);
    await submitPairLink.click();
    await expect(rebind.getByRole('button', { name: 'Оставить текущую' })).toBeFocused();
    await rebind.getByRole('button', { name: 'Оставить текущую' }).click();
    await expect(rebind).toBeHidden();
    assert.equal((await readPhoneStore('state')).pair.token, previousPair.pair.token);
    await linkField.fill(home + '#pair=synthetic-rejected-token.' + wrongKeyText);
    await submitPairLink.click();
    await rebind.getByRole('button', { name: 'Подключить', exact: true }).click();
    await expect(page.locator('#pair-form-status')).toContainText('Ссылка привязки больше не действует');
    assert.equal((await readPhoneStore('state')).pair.token, previousPair.pair.token);
    assert.deepEqual((await readPhoneStore('state')).outbox, previousPair.outbox);
    const copiedLink = home + '#pair=' + allowedPhoneToken + '.' + keyText;
    const delayedClipboard = home + '#pair=synthetic-rejected-token.' + keyText;
    await page.evaluate(value => Object.defineProperty(navigator, 'clipboard', {
      value: { readText: () => new Promise(resolve => { window.finishPairClipboard = () => resolve(value); }) }, configurable: true,
    }), delayedClipboard);
    await page.getByRole('button', { name: 'Вставить ссылку' }).click();
    await expect.poll(() => page.evaluate(() => !!window.finishPairClipboard)).toBe(true);
    await linkField.evaluate((field, value) => {
      const data = new DataTransfer();
      data.setData('text/plain', value);
      field.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, cancelable: true }));
      window.finishPairClipboard();
    }, copiedLink);
    await expect(linkField).toHaveValue('');
    await expect(linkField).toHaveAttribute('placeholder', 'Ссылка готова');
    await submitPairLink.click();
    await expect(pairing).toBeHidden();
    await expect(linkField).toHaveValue('');
    await expect(page).toHaveURL(home);
    assert.equal(questions.length, 2);
    await addOutboxItem({ chat: 'desk-link-expired', counter: '1', expiresAt: Date.now() - 10_000, sealed: 'expired' });
    await page.evaluate(() => localStorage.setItem('test-stuck-worker', 'yes'));
    await page.reload();
    await expect(page.locator('html')).not.toHaveAttribute('data-phone-desk-frame', '');
    await expect(page.locator('html')).toHaveAttribute('data-phone-desk-tone', 'bold');
    await expect(page.locator('html')).toHaveAttribute('data-phone-palette', 'warm');
    await expect.poll(async () => (await readPhoneStore('state')).outbox.length).toBe(0);
    await expect(page.locator('#note')).not.toContainText('Срок передачи сводки');
    await page.locator('#desk').click();
    const refreshPush = push.getByRole('button', { name: 'Обновить статус' });
    await Promise.all([page.waitForResponse(`${origin}/api/mail/push/key`), refreshPush.click()]);
    await page.clock.runFor(6_000);
    await expect(pushStatus).toHaveText('Уведомления не готовы');
    await expect(refreshPush).toBeEnabled();
    const checks = () => page.evaluate(() => window.updateChecks);
    const visibility = hidden => page.evaluate(value => {
      Object.defineProperty(document, 'hidden', { configurable: true, value });
      document.dispatchEvent(new Event('visibilitychange'));
    }, hidden);
    const online = () => page.evaluate(() => window.dispatchEvent(new Event('online')));
    const before = await checks();
    await visibility(true);
    await online();
    await page.clock.fastForward(301_000);
    assert.equal(await checks(), before);
    await visibility(false);
    await expect.poll(checks).toBe(before + 1);
    await page.clock.fastForward(300_000);
    await expect.poll(checks).toBe(before + 2);
    await page.evaluate(() => { window.testUpdate = 'pending'; });
    await online();
    await online();
    await expect.poll(checks).toBe(before + 3);
    await page.evaluate(() => { window.testUpdate = ''; window.releaseCheck(); });
    await page.evaluate(() => localStorage.setItem('test-offline', 'yes'));
    await page.clock.fastForward(300_000);
    assert.equal(await checks(), before + 3);
    await page.evaluate(() => localStorage.removeItem('test-offline'));
    if (width < 900) await page.getByRole('button', { name: 'Назад', exact: true }).click();
    await openAppearance();
    await appearance.getByRole('button', { name: 'Обновления', exact: true }).click();
    if (width === 390) {
      await page.setViewportSize({ width: 320, height: 640 });
      await expect(appearance.locator('.phone-settings-nav')).toHaveCSS('grid-template-columns', /px .*px/);
      const layout = appearance.locator('.phone-settings-layout');
      assert.equal(await layout.evaluate(node => node.scrollWidth - node.clientWidth), 0);
      await page.setViewportSize({ width, height: 860 });
    } else {
      await expect(appearance.locator('.phone-settings-layout')).toHaveCSS('display', 'grid');
    }
    await expect(appearance.locator('#phone-release')).toHaveText(/^v[0-9]+[.][0-9]+[.][0-9]+$/);
    const details = appearance.getByText('Подробности', { exact: true });
    await expect(appearance.locator('#phone-version')).toBeHidden();
    await details.click();
    await expect(appearance.locator('#phone-version')).toBeVisible();
    await expect(appearance.locator('#phone-version')).toHaveText('a11c0de8275f');
    await details.click();
    if (screenshots) await page.screenshot({ path: join(screenshots, `phone-settings-${width}.png`) });
    const checkUpdate = appearance.getByRole('button', { name: 'Проверить обновления' });
    const applyUpdate = appearance.getByRole('button', { name: 'Обновить', exact: true });
    const updateResult = appearance.locator('#phone-update-result');
    assert.ok((await checkUpdate.boundingBox()).y < 300, 'check action is visible on opening settings');
    await checkUpdate.click();
    await expect(updateResult).toHaveText('Установлена актуальная версия.');
    await expect(applyUpdate).toBeHidden();
    await page.evaluate(() => { window.testUpdate = 'offline'; });
    await checkUpdate.click();
    await expect(updateResult).toContainText('Не удалось проверить');
    await page.evaluate(() => { window.testUpdate = 'available'; });
    await checkUpdate.click();
    await expect(updateResult).toHaveText('Скачиваем обновление…');
    await expect(applyUpdate).toBeHidden();
    await page.evaluate(() => window.finishPhoneDownload());
    await expect(applyUpdate).toBeVisible();
    await applyUpdate.click();
    await expect(updateResult).toHaveText('Обновляем…');
    await expect(closeAppearance).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(appearance).toBeVisible();
    await expect.poll(() => page.evaluate(() => typeof window.finishPhoneActivation)).toBe('function');
    await Promise.all([page.waitForEvent('load'), page.evaluate(() => window.finishPhoneActivation())]);
    await expect(page.locator('#show-appearance')).toBeVisible();
    assert.equal(await page.evaluate(() => localStorage.getItem('test-update-applied')), 'yes');
    assert.equal((await readPhoneStore('state')).pair.token, allowedPhoneToken);
    await page.evaluate(() => localStorage.setItem('test-no-worker', 'yes'));
    await page.reload();
    await expect(page.locator('#new-chat')).toBeVisible();
    // Deleting a chat must discard its unsent attachment as well.
    await page.locator('#new-chat').click();
    await page.locator('#file').setInputFiles({ name: 'removed.txt', mimeType: 'text/plain', buffer: Buffer.from('test') });
    await expect(page.locator('#att')).toBeVisible();
    page.once('dialog', dialog => dialog.accept());
    await page.locator('#chat-delete').click();
    await expect(page.locator('#new-chat')).toBeVisible();
    await expect.poll(async () => (await readPhoneStore('state')).outbox.length).toBe(0);
    // Background install never reloads an active conversation.
    await page.locator('#new-chat').click();
    const draft = page.locator('#q');
    await draft.fill('Черновик перед обновлением');
    await page.evaluate(() => localStorage.removeItem('test-no-worker'));
    await page.evaluate(() => { window.testUpdate = 'available'; });
    await online();
    const banner = page.locator('#update-notice');
    const now = banner.getByRole('button', { name: 'Обновить сейчас' });
    await expect.poll(() => page.evaluate(() => typeof window.finishPhoneDownload)).toBe('function');
    await expect(banner).toBeHidden();
    await page.evaluate(() => window.finishPhoneDownload());
    await expect(now).toBeVisible();
    await expect(draft).toHaveValue('Черновик перед обновлением');
    await expect(draft).toBeFocused();
    if (width === 390) await page.setViewportSize({ width: 320, height: 640 });
    assert.equal(await banner.evaluate(b => b.scrollWidth - b.clientWidth), 0);
    if (screenshots) await page.screenshot({ path: join(screenshots, `update-ready-${width}.png`) });
    // Another tab has replaced the pairing. A skipped write must not count as saved.
    const changeStoredPair = pairToken => editPhoneState({ pairToken });
    await changeStoredPair('synthetic-reissued');
    await draft.fill('Текст из прежней привязки');
    await now.click();
    await expect(page.locator('#note')).toContainText('Черновик не сохранён');
    await expect(draft).toHaveValue('Текст из прежней привязки');
    assert.equal(await page.evaluate(() => typeof window.finishPhoneActivation), 'undefined');
    await changeStoredPair(allowedPhoneToken);
    await page.locator('#file').setInputFiles({ name: 'sample.txt', mimeType: 'text/plain', buffer: Buffer.from('sample') });
    await now.click();
    await expect(page.locator('#att')).toBeVisible();
    await expect(page.locator('#note')).toContainText('файл');
    assert.equal(await page.evaluate(() => typeof window.finishPhoneActivation), 'undefined');
    await page.locator('#att').click();
    // Fail a draft write, then verify the user can retry without losing the text.
    await page.evaluate(() => {
      const put = IDBObjectStore.prototype.put;
      IDBObjectStore.prototype.put = function (value, key) {
        if (String(key).startsWith('draft:')) throw new Error('test storage full');
        return put.call(this, value, key);
      };
      window.restoreDraftStore = () => { IDBObjectStore.prototype.put = put; };
    });
    await draft.fill('Изменённый черновик');
    await expect(page.locator('#note')).toContainText('Не удалось сохранить черновик');
    await now.click();
    await expect(page.locator('#note')).toContainText('Черновик не сохранён');
    await expect(draft).toHaveValue('Изменённый черновик');
    await page.evaluate(() => window.restoreDraftStore());
    await draft.fill('Черновик перед обновлением');
    const firstChat = '#chat-list [data-chat]';
    const chatId = await page.locator(firstChat).first().getAttribute('data-chat');
    const storedDraft = async () => {
      const bytes = await readPhoneStore('draft:' + Buffer.from(key.keyId).toString('hex') + ':' + chatId);
      return bytes && dec.decode(await wire.openFile(key, bytes));
    };
    await expect.poll(storedDraft).toBe('Черновик перед обновлением');
    if (width === 390) {
      const other = await context.newPage();
      await other.goto(home);
      await other.locator(firstChat).first().click();
      await expect(other.locator('#q')).toHaveValue('Черновик перед обновлением');
      await other.locator('#q').fill('Новый текст из другой вкладки');
      await expect.poll(storedDraft).toBe('Новый текст из другой вкладки');
      await other.close();
    }
    // Simulate the permission prompt, without asking for a real microphone.
    await page.evaluate(() => {
      Object.defineProperty(navigator, 'mediaDevices', { configurable: true,
        value: { getUserMedia: () => new Promise(() => {}) } });
      window.AudioContext = class {
        async resume() {}
        async close() {}
      };
      document.querySelector('#mic').click();
    });
    await now.click();
    await expect(page.locator('#note')).toContainText('записи');
    await page.evaluate(() => document.querySelector('#mic').click());
    assert.equal(await page.evaluate(() => typeof window.finishPhoneActivation), 'undefined');
    if (width === 1280) {
      await banner.getByRole('button', { name: 'Позже' }).click();
      await online();
      await expect(banner).toBeHidden();
      await page.locator('#show-appearance').click();
      await expect(applyUpdate).toBeVisible();
      await applyUpdate.click();
    } else {
      await now.click();
    }
    await expect.poll(() => page.evaluate(() => typeof window.finishPhoneActivation)).toBe('function');
    await Promise.all([page.waitForEvent('load'), page.evaluate(() => window.finishPhoneActivation())]);
    await page.locator(firstChat).first().click();
    await expect(draft).toHaveValue(width === 390 ? 'Новый текст из другой вкладки' : 'Черновик перед обновлением');
    await expect(banner).toBeHidden();
    assert.deepEqual(errors, []);
    console.log(`DVK phone ${width}px: chat, connection check, push settings, denied access and in-app pairing — OK`);
  } catch (error) {
    if (diagnostics) {
      await context.pages()[0]?.screenshot({ path: join(diagnostics, 'model-' + width + '.png'), timeout: 3000 }).catch(() => {});
      await context.tracing.stop({ path: join(diagnostics, 'model-' + width + '.zip') });
    }
    throw error;
  } finally {
    await context.close();
  }
}

(async () => {
  const moduleSource = await readFile(join(staticRoot, 'crypto.js'));
  const wire = await import('data:text/javascript;base64,' + moduleSource.toString('base64'));
  if (screenshots) await mkdir(screenshots, { recursive: true });
  for (const width of [390, 1280]) {
    const browser = await chromium.launch({
      executablePath: process.env.DVK_CHROMIUM_BIN,
      args: process.env.DVK_CHROMIUM_SINGLE_PROCESS === '1' ? ['--single-process', '--disable-gpu'] : [],
    });
    try {
      await scenario(browser, width, wire);
    } finally {
      await browser.close();
    }
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
