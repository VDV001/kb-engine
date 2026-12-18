async (page) => {
  // Playwright fixture, run against the actual desktop HTML/JS with local routes.
  // Synthetic values and Wails methods only.
  const root = "desktop/frontend";
  const origin = "https://dvk.test/";
  const assert = (ok, message) => { if (!ok) throw new Error(message); };
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  await page.setViewportSize({ width: 1100, height: 900 });
  await page.addInitScript(() => {
    localStorage.clear();
    const rows = [];
    const calls = [];
    const result = (key) => ({ ok: key === "fixture-good", note: key === "fixture-good" ? "Ключ принят" : "Ключ отклонен" });
    function add(kind, name, key) {
      calls.push(["save", kind, key]);
      if (!result(key).ok) throw new Error("Ключ отклонен");
      const row = { id: kind + "-" + (rows.length + 1), kind, name: name || kind, detail: "fixture", status: "ключ принят", own: true, ok: true, enabled: true, usedBy: [] };
      rows.push(row);
      return row;
    }
    const check = kind => async key => {
      calls.push(["check", kind, key]);
      if (key === "fixture-pending") {
        await new Promise(resolve => { window.releaseCheck = resolve; });
        return { ok: true, note: "Устаревший ответ" };
      }
      return result(key);
    };
    window.fixture = { rows, calls };
    window.go = { main: { App: {
      Sources: async () => ({ sources: [], exclude: [] }),
      Tabs: async () => [{ name: "Документы", kind: "type", value: "doc" }],
      Modules: async () => [{ id: "markets", enabled: true }],
      MarketsYandex: async () => ({ orders: [], stocks: [] }),
      MarketsOzon: async () => null,
      MarketsMPStatsCategories: async () => { throw new Error("подключения MPStats нет"); },
      Accents: async () => ({ off: [] }),
      UpdateState: async () => ({}),
      ServerStates: async () => [],
      IndexStatus: async () => ({ indexed: 12, skipped: 0 }),
      Connections: async () => { if (window.failConnections) throw new Error("fixture list error"); return rows.slice(); },
      CheckOzonCredentials: async (_, key) => check("ozon")(key),
      CheckWildberriesCredentials: check("wildberries"),
      CheckYandexMarketCredentials: async (_, key) => check("yandex-market")(key),
      CheckMPStatsCredentials: check("mpstats"),
      CheckOzonAdsCredentials: async (_, __, key) => check("ozon-ads")(key),
      CheckSpeechCredentials: async (base, key) => base.includes("no-models")
        ? { ok: false, unavailable: true, note: "Сервер не поддерживает /models" }
        : check("speech")(key),
      AddOzonConnection: async (name, _, key) => add("ozon", name, key),
      AddWildberriesConnection: async (name, key) => add("wildberries", name, key),
      AddYandexMarketConnection: async (name, _, key) => add("yandex-market", name, key),
      AddMPStatsConnection: async (name, key) => add("mpstats", name, key),
      AddOzonAdsConnection: async (name, _, key) => add("ozon-ads", name, key),
      ReplaceOzonAdsSecret: async (id, key) => {
        calls.push(["replace", id, key]);
        return rows.find(row => row.id === id);
      },
      RemoveConnection: async id => { rows.splice(rows.findIndex(row => row.id === id), 1); },
      ConnectGoogle: async (_, key) => add("google", "fixture Google", key),
      AddSpeechConnection: async (name, _, __, key) => {
        calls.push(["save", "speech", key]);
        const row = { id: "speech-" + (rows.length + 1), kind: "speech", name: name || "speech", status: "сохранено · не проверено", detail: "fixture", own: true, ok: false, enabled: true, usedBy: [] };
        rows.push(row);
        return row;
      },
    } } };
  });
  await page.unrouteAll({ behavior: "ignoreErrors" });
  await page.route("**/*", route => route.abort());
  await page.route(origin + "**", async route => {
    const url = new URL(route.request().url());
    if (url.pathname === "/market-report/style.css") return route.fulfill({ contentType: "text/css", body: "" });
    if (url.pathname === "/api/files/search") return route.fulfill({ json: { indexed: 12, skipped: 0, hits: [] } });
    if (url.pathname === "/api/sources/search") return route.fulfill({ json: { hits: [], sources: [] } });
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: {} });
    return route.fulfill({ path: root + (url.pathname === "/" ? "/index.html" : url.pathname) });
  });
  await page.goto(origin);
  await page.locator("#open-prefs").click();
  await page.locator('[data-go="conn"]').click();
  const form = id => page.locator("#conn-" + id);
  const open = async id => {
    await page.locator("#conn-add-" + id).click();
    await form(id).waitFor({ state: "visible" });
  };
  const status = id => form(id).locator('[role=status]');
  const checkButton = id => form(id).getByRole("button", { name: "Проверить", exact: true });
  const saveButton = id => form(id).locator('[type=submit]');
  const checkStatus = async (id, word) => {
    await page.waitForFunction(({ id, word }) => document.querySelector("#conn-" + id + " [role=status]").textContent.includes(word), { id, word });
  };
  assert(await page.locator(".conn-service").count() === 7, "seven draft cards");
  assert(await page.locator(".conn-service form:visible").count() === 0, "all drafts closed");
  for (const [market, tab, entry, service] of [
    ["wb", "wb", "#wb-open-settings", "wb"],
    ["yandex", "yandex", "#ym-open-settings", "yandex"],
    ["ozon", "shop", "#sh-ozon", "ozon"],
    ["ozon", "niche", "#mk-mps", "mpstats"],
  ]) {
    await page.locator("#close-settings").click();
    await page.evaluate(() => { pickTab("module:markets"); if (settingsOpen()) closeSettings(); });
    await page.waitForFunction(() => !settingsOpen());
    await page.locator('[data-market-page="' + market + '"]').click();
    await page.locator('[data-mk-tab="' + tab + '"]').click();
    await page.locator(entry).click();
    await form(service).waitFor({ state: "visible" });
    assert(await form(service).evaluate(el => !!el.closest(".conn-service")), "Markets route " + service);
    await page.locator("#conn-add-" + service).click();
  }

  for (const [id, key, extra] of [
    ["ozon", "#conn-o-key", "#conn-o-id"],
    ["wb", "#conn-wb-key", null],
    ["yandex", "#conn-yandex-key", '[name=campaign]'],
    ["mpstats", "#conn-m-key", null],
  ]) {
    await open(id);
    if (extra) await form(id).locator(extra).fill("42");
    const field = form(id).locator(key);
    await field.fill("fixture-bad");
    await checkButton(id).click();
    await checkStatus(id, "отклонен");
    assert(await status(id).evaluate(el => el.classList.contains("bad")), id + " red failure");
    await field.fill("fixture-good");
    assert(await status(id).textContent() === "", id + " invalidates old check");
    const beforeCheck = await page.evaluate(() => window.fixture.rows.length);
    await checkButton(id).click();
    await checkStatus(id, "принят");
    assert(await page.evaluate(() => window.fixture.rows.length) === beforeCheck, id + " check without save");
    const [left, right] = await Promise.all([checkButton(id).boundingBox(), saveButton(id).boundingBox()]);
    assert(left.x < right.x && Math.abs(left.width - right.width) < 1 && Math.abs(left.height - right.height) < 1, id + " equal actions");
    await field.focus();
    await page.evaluate(() => renderConnections());
    assert(await field.inputValue() === "fixture-good" && await field.evaluate(el => document.activeElement === el), id + " draft and focus survive");
    await saveButton(id).click();
    await page.waitForFunction(kind => window.fixture.rows.some(r => r.kind === kind), ({ wb: "wildberries", yandex: "yandex-market" }[id] || id));
    await page.waitForFunction(id => document.querySelector("#conn-add-" + id).textContent === "Добавить", id);
    if (await form(id).isVisible()) await page.locator("#conn-add-" + id).click();
  }
  await open("wb");
  await form("wb").locator("#conn-wb-key").fill("fixture-pending");
  await checkButton("wb").click();
  await page.waitForFunction(() => !!window.releaseCheck);
  await form("wb").locator("#conn-wb-key").fill("fixture-good");
  await page.evaluate(() => window.releaseCheck());
  await page.waitForFunction(() => !document.querySelector("#conn-wb [data-draft-check]").disabled);
  assert(await status("wb").textContent() === "", "late reply ignored");
  await saveButton("wb").click();
  await page.waitForFunction(() => window.fixture.rows.filter(r => r.kind === "wildberries").length === 2);
  if (await form("wb").isVisible()) await page.locator("#conn-add-wb").click();
  await open("ozon-ads");
  await form("ozon-ads").locator("#conn-ads-id").fill("42");
  await form("ozon-ads").locator("#conn-ads-secret").fill("fixture-good");
  await saveButton("ozon-ads").click();
  await page.locator("[data-conn-ads-replace]").waitFor();
  await page.locator("[data-conn-ads-replace]").click();
  assert(await form("ozon-ads").evaluate(el => !!el.closest("[data-conn-id]")), "replacement inside saved card");
  await form("ozon-ads").locator("#conn-ads-secret").fill("fixture-good");
  await page.evaluate(() => renderConnections());
  assert(await form("ozon-ads").locator("#conn-ads-secret").inputValue() === "fixture-good", "replacement draft preserved");
  await page.evaluate(async () => { window.failConnections = true; await renderConnections(); });
  assert(await form("ozon-ads").locator("#conn-ads-secret").inputValue() === "fixture-good", "replacement draft preserved on list error");
  await page.evaluate(async () => { window.failConnections = false; await renderConnections(); });
  assert(await form("ozon-ads").evaluate(el => !!el.closest("[data-conn-id]")), "replacement restored to saved card");
  await saveButton("ozon-ads").click();
  await page.waitForFunction(() => window.fixture.calls.some(c => c[0] === "replace"));
  await form("ozon-ads").waitFor({ state: "hidden" });
  await open("google");
  assert(await form("google").getByRole("button", { name: /откроется браузер/ }).isVisible(), "OAuth uses normal action");
  await form("google").locator("#conn-g-id").fill("fixture-id");
  await form("google").locator("#conn-g-secret").fill("fixture-good");
  await saveButton("google").click();
  await form("google").waitFor({ state: "hidden" });
  await page.waitForFunction(() => window.fixture.rows.some(r => r.kind === "google"));
  await open("speech");
  await form("speech").locator("#conn-s-url").fill("https://speech.invalid/v1");
  await form("speech").locator("#conn-s-key").fill("fixture-bad");
  await checkButton("speech").click();
  await checkStatus("speech", "отклонен");
  assert(await page.evaluate(() => !window.fixture.rows.some(r => r.kind === "speech")), "speech check does not save");
  await form("speech").locator("#conn-s-key").fill("fixture-good");
  await checkButton("speech").click();
  await checkStatus("speech", "принят");
  await saveButton("speech").click();
  await form("speech").waitFor({ state: "hidden" });
  await page.waitForFunction(() => window.fixture.rows.some(r => r.kind === "speech"));
  await open("speech");
  await form("speech").locator("#conn-s-url").fill("https://no-models.invalid/v1");
  await form("speech").locator("#conn-s-key").fill("fixture-good");
  await checkButton("speech").click();
  await checkStatus("speech", "не поддерживает");
  await saveButton("speech").click();
  await form("speech").waitFor({ state: "hidden" });
  await page.waitForFunction(() => window.fixture.rows.filter(r => r.kind === "speech").length === 2);
  const before = await page.evaluate(() => window.fixture.rows.length);
  const oldWB = page.locator('[data-conn-id^="wildberries-"]').first();
  await oldWB.locator("[data-conn-del]").click();
  await oldWB.locator("[data-conn-del-yes]").click();
  await page.waitForFunction(n => window.fixture.rows.length === n - 1, before);
  await page.waitForFunction(() => document.querySelectorAll('[data-conn-id^="wildberries-"]').length === 1);
  await open("ozon");
  await form("ozon").locator("#conn-o-id").fill("99");
  await form("ozon").locator("#conn-o-key").fill("fixture-pending");
  await checkButton("ozon").click();
  await page.waitForFunction(() => document.querySelector("#conn-o-check").disabled);
  await page.locator("#close-settings").click();
  await page.evaluate(() => window.releaseCheck());
  await page.waitForFunction(() => !document.querySelector("#conn-o-check").disabled);
  assert(await status("ozon").textContent() === "", "Ozon late check ignored after close");
  await page.locator("#open-prefs").click();
  await page.locator('[data-go="conn"]').click();
  await form("ozon").locator("#conn-o-key").fill("fixture-bad");
  const saves = await page.evaluate(() => window.fixture.rows.filter(r => r.kind === "ozon").length);
  await saveButton("ozon").click();
  await checkStatus("ozon", "отклонен");
  assert(await page.evaluate(() => window.fixture.rows.filter(r => r.kind === "ozon").length) === saves, "Ozon rejects before persistence");
  await form("ozon").locator("#conn-o-key").fill("fixture-good");
  await saveButton("ozon").click();
  await page.waitForFunction(() => window.fixture.rows.filter(r => r.kind === "ozon").length === 2);
  assert(!await page.locator("#look-telegram").isVisible(), "Telegram palette hidden in Connections");
  await page.locator('[data-go="look"]').click();
  assert(await page.locator("#look-telegram").isVisible(), "Telegram palette visible only in Appearance");
  await page.locator('[data-go="conn"]').click();
  assert(!await page.locator("#look-telegram").isVisible(), "Telegram palette stays hidden after returning to Connections");
  await page.setViewportSize({ width: 600, height: 800 });
  await open("wb");
  assert(await status("wb").textContent() === "", "a fresh draft has no previous save status");
  const sizes = await form("wb").evaluate(el => ({
    form: el.getBoundingClientRect().width, scroll: el.scrollWidth,
    main: document.querySelector(".settings-main").clientWidth,
    mainScroll: document.querySelector(".settings-main").scrollWidth,
  }));
  assert(sizes.scroll <= sizes.form + 1 && sizes.mainScroll <= sizes.main + 1, "narrow layout fits");
  await page.setViewportSize({ width: 1100, height: 900 });
  await form("wb").locator("#conn-wb-key").focus();
  assert(errors.length === 0, errors.join("\n"));
  return { rows: await page.evaluate(() => window.fixture.rows.map(r => r.kind)), calls: await page.evaluate(() => window.fixture.calls.map(c => c.slice(0, 2))), errors };
}
