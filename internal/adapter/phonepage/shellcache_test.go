package phonepage_test

import (
	"encoding/hex"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/phonepage"
)

func TestOfflineShellVersion(t *testing.T) {
	h := phonepage.Handler()
	worker := get(h, "/m/sw.js")
	version := worker.Header().Get("X-DVK-Shell-Version")
	if _, err := hex.DecodeString(version); len(version) != 64 || err != nil {
		t.Fatalf("shell version %q is not a SHA-256 digest", version)
	}
	if !strings.Contains(worker.Body.String(), "const shellVersion = "+strconv.Quote(version)+";") {
		t.Fatal("the service worker and its response have different shell versions")
	}
	for _, path := range []string{"/m/", "/m/app.js", "/m/style.css", "/m/fonts/JetBrainsMono-Regular.woff2"} {
		rec := get(h, path)
		if got := rec.Header().Get("X-DVK-Shell-Version"); rec.Code != http.StatusOK || got != version {
			t.Errorf("%s: status=%d version=%q, want %q", path, rec.Code, got, version)
		}
	}
}

const shellCacheCheck = `
import assert from "node:assert/strict";
import fs from "node:fs";
import vm from "node:vm";

const version = process.argv[1];
const scope = "https://dvk.example/prefix/m/";
const cached = new Map([
  ["dvk-phone-shell:" + scope + ":old", new Map()],
  ["dvk-phone-shell:https://dvk.example/other/m/:old", new Map()],
  ["unrelated", new Map()],
]);
const listeners = new Map();
let skipped = false;
let claimed = false;
let online = true;
let assetVersion = "earlier-deployment";
const fetched = [];
const notifications = [];
const self = {
  registration: { scope, showNotification: async (title, options) => notifications.push({ title, ...options }) },
  clients: { claim() { claimed = true; } },
  addEventListener(name, fn) { listeners.set(name, fn); },
  skipWaiting() { skipped = true; },
};
const caches = {
  keys: async () => [...cached.keys()],
  delete: async (name) => cached.delete(name),
  open: async (name) => {
    if (!cached.has(name)) cached.set(name, new Map());
    return { put: async (key, response) => cached.get(name).set(key, response) };
  },
  match: async (key, { cacheName }) => cached.get(cacheName)?.get(key)?.clone(),
};
const fetch = async (input, init) => {
  const request = new Request(input, init);
  fetched.push(request.url);
  assert.equal(request.credentials, "omit");
  assert.equal(request.redirect, "error");
  if (!online) throw new Error("offline");
  return new Response("asset " + request.url, { headers: { "X-DVK-Shell-Version": assetVersion } });
};
vm.runInNewContext(fs.readFileSync(0, "utf8"), { self, caches, fetch, URL });
async function lifecycle(name) {
  let task;
  listeners.get(name)({ waitUntil(promise) { task = promise; } });
  await task;
}
function route(url, { method = "GET", headers = {}, mode = "same-origin" } = {}) {
  let response;
  listeners.get("fetch")({
    request: { url, method, headers: new Headers(headers), mode },
    respondWith(result) { response = result; },
  });
  return response;
}

await assert.rejects(() => lifecycle("install"));
assert.equal(skipped, false, "an older backend cannot mix assets into a new worker");
assert.equal(cached.size, 3, "a rejected install keeps the previous shell");
assetVersion = version;
fetched.length = 0;
await lifecycle("install");
await lifecycle("activate");
assert.equal(skipped, false, "open pages retain their previous version until closed or explicitly updated");
listeners.get("message")({ data: "dvk-apply-update", source: { url: "https://dvk.example/other/" }, waitUntil() {} });
assert.equal(skipped, false, "a page outside the app scope cannot activate an update");
let applying;
listeners.get("message")({ data: "dvk-apply-update", source: { url: scope }, waitUntil(result) { applying = result; } });
await applying;
assert.equal(skipped, true, "explicit update activates the fully downloaded worker");
assert.equal(claimed, true);
assert.equal(cached.size, 3, "the current shell and unrelated scopes are preserved");
assert.equal(cached.has("dvk-phone-shell:" + scope + ":old"), false);
assert.ok(fetched.every(url => url.startsWith(scope)));
const probed = new Set(process.argv.slice(2).map(path => new URL(path.slice(3), scope).href));
for (const url of fetched) assert.ok(probed.has(url), "deployment probe misses " + url);
for (const path of ["", "app.js", "state.js", "crypto.js", "outbound.js", "choicepanel.js", "style.css", "theme.js",
  "manifest.webmanifest", "fonts/JetBrainsMono-Regular.woff2", "fonts/JetBrainsMono-Bold.woff2"]) {
  assert.ok(fetched.includes(scope + path), "missing asset " + path);
}

const count = fetched.length;
online = false;
assert.equal(await (await route(scope + "?reopen=1", { mode: "navigate" })).text(), "asset " + scope);
assert.equal(await (await route(scope + "app.js")).text(), "asset " + scope + "app.js");
assert.equal(fetched.length, count, "a cold launch uses the existing shell with no network");
assert.equal(route("https://dvk.example/prefix/api/mail"), undefined);
assert.equal(route(scope + "../api/mail/files", { method: "POST" }), undefined);
assert.equal(route(scope + "app.js", { headers: { "X-KB-Token": "synthetic-token" } }), undefined);
assert.equal(route(scope + "app.js?other=1"), undefined);
assert.equal(route("https://other.example/prefix/m/app.js"), undefined);
for (const kind of ["test", "answer"]) {
  let task;
  listeners.get("push")({ data: { text: () => JSON.stringify({ kind }) }, waitUntil(result) { task = result; } });
  await task;
}
assert.deepEqual(notifications.map(({ title, body, tag }) => [title, body, tag]), [
  ["Тест уведомлений", "Уведомления на этом телефоне работают.", "dvk-test"],
  ["Ответ готов", "Откройте чат, чтобы прочитать ответ.", "dvk-answer"],
]);
`

func TestOfflineShellWorker(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("нет node: service worker не проверен")
	}
	worker := get(phonepage.Handler(), "/m/sw.js")
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", shellCacheCheck, worker.Header().Get("X-DVK-Shell-Version"))
	cmd.Args = append(cmd.Args, phonepage.ShellPaths()...)
	cmd.Stdin = strings.NewReader(worker.Body.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
