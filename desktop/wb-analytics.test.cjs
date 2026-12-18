const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { test } = require("node:test");
const vm = require("node:vm");

const appSource = readFileSync(__dirname + "/frontend/app.js", "utf8");
const block = appSource.slice(appSource.indexOf('try {\n  const saved = Number(localStorage.getItem("wb-forecast-horizon"))'), appSource.indexOf("let ymCabinet ="));
function setup(app) {
  const elements = new Map();
  function element() {
    return {
      value: "", hidden: true, textContent: "", innerHTML: "", options: [], children: [],
      append(...children) { this.children.push(...children); },
      replaceChildren() { this.children = []; this.innerHTML = ""; },
      insertAdjacentHTML(_, text) { this.innerHTML += text; },
      querySelectorAll() { return []; },
      reportValidity() { return true; },
      addEventListener() {},
      get tBodies() { return [this]; },
    };
  }
  const $ = id => {
    if (!elements.has(id)) elements.set(id, element());
    return elements.get(id);
  };
  $("#wb-cabinet").value = "test-cabinet";
  $("#wb-from").value = "2026-12-01";
  $("#wb-to").value = "2026-12-07";
  $("#wb-horizon").value = "30";
  const ctx = vm.createContext({ $, native: () => app, document: { createElement: element }, localStorage: { getItem: () => null }, esc: v => v, fmt: String, toast() {}, errText: String });
  vm.runInContext(block, ctx);
  return { $, ctx };
}

test("stock view keeps separate sources and reports a missing seller source", async () => {
  const { $, ctx } = setup({
    async MarketsWBStocks(id) {
      assert.equal(id, "test-cabinet");
      return { account: id, fbw: { report: { loadedAt: "snapshot-date", rows: [{ nmId: 10, warehouseId: -999999, quantity: 0 }] } }, fbs: { warning: "token required" } };
    },
  });
  await ctx.wbLoad("stocks");
  assert.match($("#wb-stocks-note").textContent, /Источники неполны/);
  const result = $("#wb-stocks-results");
  assert.equal(result.hidden, false);
  assert.match(result.children[0].textContent, /snapshot-date/);
  assert.match(result.children[2].textContent, /token required/);
  assert.match(result.children[1].children[0].children[0].innerHTML, /-999999.*<td>0<\/td>/);
});

test("forecast calls the selected cabinet and horizon, renders unavailable values as a dash", async () => {
  const { $, ctx } = setup({
    async MarketsWBForecast(...args) {
      assert.deepEqual(args, ["test-cabinet", "2026-12-01", "2026-12-07", 30]);
      return { account: args[0], loadedAt: "snapshot-date", days: 7, horizon: 30, rows: [{ nmId: 3, orders: 0, forecastOrders: 0, forecastBuyouts: null }] };
    },
  });
  await ctx.wbLoad("forecast");
  assert.equal($("#wb-forecast-results").hidden, false);
  const table = $("#wb-forecast-results").children[0].children[0].children[0];
  assert.match(table.innerHTML, /<td>0\.00<\/td><td>—<\/td>/);
});

test("horizon and date changes invalidate only dependent reports", async () => {
  const { $, ctx } = setup({});
  vm.runInContext('wbSyncReports(); for (const kind of ["orders", "finance", "stocks", "forecast"]) wbState[kind] = { loaded: true };', ctx);
  $("#wb-horizon").value = "60";
  ctx.wbSyncReports();
  assert.equal(vm.runInContext('wbState.forecast', ctx), null);
  for (const kind of ["orders", "finance", "stocks"]) assert.equal(vm.runInContext('wbState.' + kind + '.loaded', ctx), true);
  $("#wb-from").value = "2026-12-02";
  ctx.wbSyncReports();
  assert.equal(vm.runInContext('wbState.orders', ctx), null);
  assert.equal(vm.runInContext('wbState.finance', ctx), null);
  assert.equal(vm.runInContext('wbState.stocks.loaded', ctx), true);
  $("#wb-cabinet").value = "other";
  ctx.wbSyncReports();
  assert.equal(vm.runInContext('wbState.stocks', ctx), null);
});

test("stock IDs remain exact in the rendered table", async () => {
  const { $, ctx } = setup({
    async MarketsWBStocks() {
      return {fbw: {report: {rows: [{nmId: "9007199254740993", chrtId: "18446744073709551615", warehouseId: "-9007199254740993"}]}}, fbs: {report: {rows: []}}};
    },
  });
  await ctx.wbLoad("stocks");
  const table = $("#wb-stocks-results").children[1].children[0].children[0];
  assert.match(table.innerHTML, /9007199254740993.*18446744073709551615.*-9007199254740993/);
});

test("empty horizon prevents forecast requests without blocking stocks", async () => {
  let calls = 0;
  const { $, ctx } = setup({
    async MarketsWBForecast() { calls++; },
    async MarketsWBStocks() { calls++; return {fbw: {report: {rows: []}}, fbs: {report: {rows: []}}}; }
  });
  $("#wb-horizon").value = "";
  $("#wb-horizon").reportValidity = () => false;
  await ctx.wbLoad("forecast");
  assert.equal(calls, 0);
  await ctx.wbLoad("stocks");
  assert.equal(calls, 1);
});
