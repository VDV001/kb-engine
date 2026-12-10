const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { test } = require("node:test");
const vm = require("node:vm");

const extension = "frontend/ozon-analog-extension/";
const read = path => readFileSync(new URL(path, `file://${__dirname}/`), "utf8");
const run = (path, context) => vm.runInContext(read(path), context, { filename: path });
const direct = "https://ozon.ru/product/test-item-000123/?tracking=fixture#section";
const canonical = "https://www.ozon.ru/product/123/";
const transfer = url => JSON.stringify({ version: 1, url });

function control() {
  const handlers = new Map();
  return {
    value: "", hidden: true, textContent: "",
    dataset: {},
    append() {},
    replaceChildren() {},
    addEventListener(type, fn) { handlers.set(type, fn); },
    fire(type, target = this) { return handlers.get(type)?.({ target }); },
    removeAttribute(name) { delete this[name]; },
  };
}

test("direct HTTPS Ozon cards only, with a canonical URL and a versioned file", () => {
  const context = vm.createContext({ URL });
  run(extension + "handoff.js", context);
  const { ozonCardSKU, ozonAnalogFileURL } = context;
  for (const url of [direct, canonical, "https://ozon.ru/product/123", "https://ozon.ru/product/пример-123/"]) {
    assert.equal(ozonCardSKU(url), "123", url);
  }
  assert.equal(ozonCardSKU("https://ozon.ru/product/test-900719925474099312/"), "900719925474099312");
  for (const url of [
    "123", "http://ozon.ru/product/123/", "https://www.ozon.ru.evil.test/product/123/",
    "https://seller.ozon.ru/product/123/", "https://ozon.ru:443/product/123/",
    "https://x@ozon.ru/product/123/", "https://ozon.ru/t/123",
    "https://ozon.ru/search/?product=123", "https://ozon.ru/product/123/reviews/",
    "https://ozon.ru/category/../product/123/", "https://ozon.ru/product/000/",
    "https://ozon.ru/product/1234567890123456789/", "https://ozon.ru/product/name%2fsub-123/",
    "https://ozon.ru/product/123/\n",
  ]) assert.equal(ozonCardSKU(url), "", url);
  assert.equal(ozonAnalogFileURL(transfer(direct)), canonical);
  for (const data of ["null", "{", '{"version":2,"url":"' + canonical + '"}', transfer("123"),
    transfer("https://example.test/product/123/"), JSON.stringify({ version: 1, url: canonical, title: "extra" }),
  ]) assert.equal(ozonAnalogFileURL(data), "", data);
});

test("extension action offers a native preview and local download only for a direct product card", async () => {
  const manifest = JSON.parse(read(extension + "manifest.json"));
  assert.equal(manifest.manifest_version, 3);
  assert.deepEqual(manifest.permissions, ["activeTab"]);
  for (const key of ["background", "host_permissions", "optional_host_permissions", "optional_permissions",
    "content_scripts", "externally_connectable", "web_accessible_resources"]) {
    assert.equal(Object.hasOwn(manifest, key), false, key);
  }
  const html = read(extension + manifest.action.default_popup);
  const scripts = ["handoff.js", "popup.js"];
  let previous = -1;
  for (const path of scripts) {
    const index = html.indexOf(`<script src="${path}"></script>`);
    assert.ok(index > previous, `${path} must be loaded in order by the popup`);
    previous = index;
  }
  for (const [url, accepted] of [[direct, true], ["https://ozon.ru/t/fixture", false], [undefined, false]]) {
    const link = control(), open = control(), status = control(), next = control();
    const context = vm.createContext({
      URL, document: { querySelector: selector => ({ "#open": open, "#save": link, "#status": status, "#next": next })[selector] },
      chrome: { tabs: { query: async args => {
        assert.equal(args.active, true);
        assert.equal(args.currentWindow, true);
        return [{ url }];
      } } },
    });
    for (const path of scripts) run(extension + path, context);
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(link.hidden, !accepted);
    assert.equal(open.hidden, !accepted);
    assert.equal(open.href, accepted ? "dvk-ozon://preview/v1/123" : undefined);
    assert.equal(next.hidden, !accepted);
    if (accepted) {
      assert.match(link.download, /\.dvk-ozon\.json$/);
      const [type, encoded] = link.href.split(",");
      assert.equal(type, "data:application/json;charset=utf-8");
      assert.deepEqual(JSON.parse(decodeURIComponent(encoded)), { version: 1, url: canonical });
    } else assert.equal(link.href, undefined);
  }
});

function draft(saved) {
  const key = "ozon-card-draft-v1";
  let stored = JSON.stringify(saved);
  let writes = 0;
  function form() {
    const fields = new Map();
    const elem = control();
    elem.elements = new Proxy({ namedItem(name) { return elem.elements[name]; } }, {
      get(target, name) {
        if (name in target) return target[name];
        if (!fields.has(name)) fields.set(name, { ...control(), maxLength: 5000 });
        return fields.get(name);
      },
    });
    return elem;
  }
  const nodes = new Map();
  for (const name of ["own", "research", "editor"]) nodes.set("#mk-draft-" + name, form());
  const root = { querySelector(selector) {
    if (!nodes.has(selector)) nodes.set(selector, control());
    return nodes.get(selector);
  } };
  nodes.set("#mk-draft-import-preview", {
    ...control(), open: false,
    showModal() { this.open = true; },
    close() { this.open = false; },
  });
  root.ownerDocument = root;
  root.createElement = control;
  root.querySelector("#mk-draft-saved-analogs").querySelector = root.querySelector;
  root.querySelector("#mk-draft-import-preview").querySelector = root.querySelector;
  const context = vm.createContext({
    URL, localStorage: {
      getItem(name) { assert.equal(name, key); return stored; },
      setItem(name, value) { assert.equal(name, key); stored = value; writes++; },
    },
  });
  run(extension + "handoff.js", context);
  run("frontend/marketdraft.js", context);
  const editor = context.initMarketDraft(root, () => { throw Error("Import must work offline"); });
  const ui = name => root.querySelector("#mk-draft-" + name);
  return {
    ui,
    preview: editor.previewAnalog,
    watch: context.watchOzonHandoff,
    persisted: () => JSON.parse(stored),
    writes: () => writes,
    refs: () => ui("editor").elements.references.value,
    async choose(text) {
      ui("import-file").files = [{ size: Buffer.byteLength(text), text: async () => text }];
      ui("editor").fire("input", ui("import-file")); // The native file input event bubbles.
      await ui("import-file").fire("change");
    },
  };
}

test("selecting, rejecting and cancelling a file never mutates the draft", async () => {
  const app = draft({ title: "Заготовка", references: "Личная заметка (фикстура)" });
  const before = app.persisted();
  await app.choose(transfer(direct));
  assert.equal(app.ui("import-preview").open, true);
  assert.match(app.ui("import-preview-status").textContent, /123/);
  assert.equal(app.refs(), before.references);
  assert.equal(app.writes(), 0);
  app.ui("import-cancel").fire("click");
  app.ui("import-confirm").fire("click");
  assert.equal(app.ui("import-preview").open, false);
  await app.choose(transfer(direct));
  await app.choose(transfer("https://example.test/product/123/"));
  app.ui("import-confirm").fire("click");
  assert.equal(app.ui("import-preview").open, false);
  await app.choose(" ".repeat(1025));
  assert.match(app.ui("import-status").textContent, /файл/i);
  assert.equal(app.writes(), 0);
  assert.deepEqual(app.persisted(), before);
});

test("confirm upserts and preserves the richer MPStats source and other fields after reload", async () => {
  const app = draft({ article: "draft-fixture", references: "Заметка" });
  await app.choose(transfer(direct));
  app.ui("import-confirm").fire("click");
  assert.match(app.refs(), /Аналог Ozon.*123/);
  const saved = app.persisted();
  assert.equal(saved.article, "draft-fixture");
  assert.equal(saved.sources.length, 2);
  assert.equal(saved.sources[1].analog.sku, "123");
  for (const analog of [saved.sources[1].analog, { sku: "123", title: "Фикстура", brand: "Бренд", price: 101 }]) {
    const reopened = draft({ ...saved, sources: [saved.sources[0], { analog }] });
    const before = reopened.refs();
    await reopened.choose(transfer(canonical));
    reopened.ui("import-confirm").fire("click");
    assert.equal(reopened.persisted().sources.length, 2);
    assert.equal(reopened.refs(), before);
    assert.equal(reopened.writes(), 0);
  }
  const legacy = "Аналог MPStats — Фикстура · SKU: 123 · Цена: 101 ₽ · " + canonical;
  const older = draft({ references: legacy });
  await older.choose(transfer(canonical));
  older.ui("import-confirm").fire("click");
  assert.equal(older.refs(), legacy);
});

test("link-only import preserves a labelled manual Ozon source exactly", () => {
  const context = vm.createContext({ URL });
  run(extension + "handoff.js", context);
  run("frontend/marketdraft.js", context);
  const entries = [{ text: "Мой поставщик · " + canonical }];
  assert.equal(context.draftUpsertAnalog(entries, { sku: "123", source: "ozon" }), entries);
  const upperScheme = [{ text: "Мой поставщик · " + canonical.replace("https", "HTTPS") }];
  assert.equal(context.draftUpsertAnalog(upperScheme, { sku: "123", source: "ozon" }), upperScheme);
  const several = [{ text: canonical + " · https://ozon.ru/product/second-456/?offer=7#details" }];
  assert.equal(context.draftUpsertAnalog(several, { sku: "123", source: "ozon" }), several);
  assert.equal(context.draftUpsertAnalog(several, { sku: "456", source: "ozon" }), several);
  const adjacent = [{ text: canonical + ",https://ozon.ru/product/second-456/" }];
  assert.equal(context.draftUpsertAnalog(adjacent, { sku: "123", source: "ozon" }), adjacent);
  assert.equal(context.draftUpsertAnalog(adjacent, { sku: "456", source: "ozon" }), adjacent);
  const unrelated = [{ text: "Чужой домен · https://ozon.ru.example/product/123/" }];
  assert.equal(context.draftUpsertAnalog(unrelated, { sku: "123", source: "ozon" }).length, 2);
});

test("partial enrichment preserves existing facts when a manual link precedes the same analog", () => {
  const context = vm.createContext({ URL });
  run(extension + "handoff.js", context);
  run("frontend/marketdraft.js", context);
  const sources = [
    { text: "Мой поставщик · https://ozon.ru/product/example-123/?offer=456#details" },
    { analog: { sku: "123", title: "Первое название", brand: "Тестовый бренд", price: 101 } },
    { text: "Моя заметка" },
  ];
  const updated = context.draftUpsertAnalog(sources, { sku: "123", title: "Обновлённое название" });
  assert.equal(updated.length, 3);
  assert.equal(updated[0].text, sources[0].text);
  assert.equal(updated[1].analog.title, "Обновлённое название");
  assert.equal(updated[1].analog.brand, "Тестовый бренд");
  assert.equal(updated[1].analog.price, 101);
  assert.equal(updated[2].text, "Моя заметка");
  assert.equal(context.draftUpsertAnalog(updated, { sku: "123", source: "ozon" }), updated);

  const compound = [{ text: "Аналог MPStats — Сравнение · SKU: 123 · " + canonical +
    " · https://www.ozon.ru/product/456/" }];
  const compoundEnriched = context.draftUpsertAnalog(compound, { sku: "123", title: "Обогащённый аналог" });
  assert.equal(compoundEnriched[0].text, compound[0].text);
  assert.equal(compoundEnriched[1].analog.sku, "123");
  assert.equal(context.draftUpsertAnalog(compoundEnriched, { sku: "456", source: "ozon" }), compoundEnriched);

  const oldSource = [{ text: "Аналог MPStats — Историческая · SKU: 123 · " + canonical }];
  const migrated = context.draftUpsertAnalog(oldSource, { sku: "123", title: "Обновлённый аналог" });
  assert.equal(migrated.length, 1);
  assert.equal(migrated[0].analog.sku, "123");

  const repeated = [{ text: "Аналог MPStats — Историческая · SKU: 123 · Проверить " + canonical +
    " и фото · " + canonical }];
  const repeatedEnriched = context.draftUpsertAnalog(repeated, { sku: "123", title: "Обновлённый аналог" });
  assert.equal(repeatedEnriched.length, 1);
  assert.equal(repeatedEnriched[0].analog.note, "Историческая · Проверить " + canonical + " и фото");
});

test("native handoff previews early and running launches without mutating the draft", async () => {
  const app = draft({ title: "Заготовка", references: "Заметка" });
  let sku = "900719925474099312", signal;
  app.watch({ async TakeOzonAnalogPreview() {
    const pending = sku;
    sku = "";
    return pending;
  } }, { EventsOn(event, callback) {
    assert.equal(event, "ozon-analog:preview");
    signal = callback;
  } }, app.preview);
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(app.ui("import-preview").open, true);
  assert.match(app.ui("import-preview-status").textContent, /900719925474099312/);
  const before = app.persisted();
  app.ui("import-cancel").fire("click");
  assert.deepEqual(app.persisted(), before);
  assert.equal(app.writes(), 0);
  sku = "123";
  signal();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(app.ui("import-preview").open, true);
  assert.equal(app.writes(), 0);
  app.ui("import-confirm").fire("click");
  assert.equal(app.ui("import-preview").open, false);
  assert.equal(app.writes(), 1);
  assert.equal(app.persisted().sources[1].analog.sku, "123");
});

test("latest preview supersedes a file read in flight", async () => {
  const app = draft({ references: "" });
  let finish;
  app.ui("import-file").files = [{ size: 100, text: () => new Promise(resolve => { finish = resolve; }) }];
  const reading = app.ui("import-file").fire("change");
  app.preview("456");
  app.preview("file:///fixture");
  finish(transfer(direct));
  await reading;
  assert.match(app.ui("import-preview-status").textContent, /456/);
  assert.equal(app.writes(), 0);
  app.ui("import-confirm").fire("click");
  assert.equal(app.persisted().sources[0].analog.sku, "456");
});
