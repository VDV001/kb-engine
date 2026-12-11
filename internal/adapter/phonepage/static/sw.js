// Версия подставляется при выдаче sw.js из отпечатка встроенной статики.
const shellVersion = "__DVK_SHELL_VERSION__";
const scope = new URL(self.registration.scope);
const shellPrefix = "dvk-phone-shell:" + scope.href + ":";
const cacheName = shellPrefix + shellVersion;
const shell = new Set([
  "", "app.js", "state.js", "crypto.js", "outbound.js", "choicepanel.js", "theme.js", "style.css",
  "manifest.webmanifest", "icon.svg", "icon-180.png", "icon-192.png", "icon-512.png",
  "fonts/JetBrainsMono-Regular.woff2", "fonts/JetBrainsMono-Bold.woff2",
].map(path => new URL(path, scope).href));

async function fetchShell(url) {
  const res = await fetch(url, { cache: "reload", credentials: "omit", redirect: "error" });
  if (!res.ok || res.headers.get("X-DVK-Shell-Version") !== shellVersion) {
    throw new Error("DVK shell asset version changed: " + url);
  }
  return res;
}

self.addEventListener("install", (e) => {
  e.waitUntil((async () => {
    const assets = await Promise.all([...shell].map(async url => [url, await fetchShell(url)]));
    const cache = await caches.open(cacheName);
    await Promise.all(assets.map(([url, asset]) => cache.put(url, asset)));
    // Действующие вкладки остаются на прежней версии до их закрытия.
  })());
});
self.addEventListener("message", (event) => {
  if (event.data !== "dvk-apply-update" || !event.source?.url?.startsWith(scope.href)) return;
  event.waitUntil(self.skipWaiting());
});

self.addEventListener("activate", (e) => {
  e.waitUntil((async () => {
    const older = (await caches.keys()).filter(key => key.startsWith(shellPrefix) && key !== cacheName);
    await Promise.all(older.map(key => caches.delete(key)));
    await self.clients.claim();
  })());
});
self.addEventListener("fetch", (e) => {
  const { request } = e;
  if (request.method !== "GET" || request.headers.has("X-KB-Token") || request.headers.has("Authorization")) return;
  const url = new URL(request.url);
  const key = request.mode === "navigate" && url.origin === scope.origin && url.pathname === scope.pathname
    ? scope.href : url.href;
  if (shell.has(key)) {
    e.respondWith(caches.match(key, { cacheName }).then(asset => asset || fetchShell(key)));
  }
});

// Сервер шлет только вид события ({"kind":"answer"}), подпись рисует телефон:
// переписку сервер не видит. Уведомление показывается на каждый push — Safari
// отзывает подписку у страницы, которая получает push молча.
self.addEventListener("push", (e) => {
  const test = e.data?.text() === '{"kind":"test"}';
  e.waitUntil(self.registration.showNotification(test ? "Тест уведомлений" : "Ответ готов", {
    body: test ? "Уведомления на этом телефоне работают." : "Откройте чат, чтобы прочитать ответ.",
    tag: test ? "dvk-test" : "dvk-answer", // новое заменяет прежнее, а не копится стопкой
    renotify: true,
    icon: "icon-192.png",
  }));
});

// Нажатие открывает уже открытую страницу, а если ее нет — новую.
self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  e.waitUntil((async () => {
    const scope = new URL(self.registration.scope).pathname;
    for (const c of await self.clients.matchAll({ type: "window", includeUncontrolled: true })) {
      if (new URL(c.url).pathname.startsWith(scope)) return c.focus();
    }
    return self.clients.openWindow(self.registration.scope);
  })());
});
