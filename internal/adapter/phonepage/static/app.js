// Страница телефона DVK (#622): привязка по QR, чаты, поиск по базе и файлам
// компьютера, ответ с метками «взято». Вопрос и запрос поиска — в ящик
// kb-сервера, ответ окна — из ящика. Сервер видит только шифротексты: ключ
// приходит во фрагменте адреса QR и живет неизвлекаемым CryptoKey в IndexedDB.
// Логика без DOM и сети — state.js (проверяется тестом в node). Вид — макет
// outputs/2026-11-15_dvk-devices-mockup.html (решения владельца 15.11).
//
import { importKey, seal, open, sealFile, openFile } from "./crypto.js";
import { repair, historyGap, queueHistoryGap, take, mergeCounter, b64, unb64, searchChat, asleep, single, rebinds, pushView, sameKey, nextTheme, themeColor, waitView, executionText, expireDictation, ctxView, asked, posted, deciding, hideFact, deskChat, choiceView, setPick, pickToSend, wavOf, voiceLimit, hearNote, attachRefusal, forget } from "./state.js";
import { bindChoicePanel } from "./choicepanel.js";
import { stageUpload, refreshUpload, uploadNext, finishUpload } from "./outbound.js";

const POLL_MS = 10_000; // решение 15.11: короткий опрос раз в 10 с
const UNAUTH_MS = 60_000; // 401: реже, но не сдаемся — сервер мог ошибиться ненадолго
const ONLINE_MS = 10 * 60_000; // последний ответ окна моложе — «на связи»
const LINK_CHECK_MS = 30_000;
const LINK_CHECK_PREFIX = "desk-link-";
const MAX_QUEUED_MEDIA = 32 * (1 << 20);
const API = "../api/mail"; // относительно /m/: работает и под префиксом пути kb-сервера
const OZON_COMMAND_CHAT = "ozon-summary-command-v1";
const OZON_RESULT_CHAT = "ozon-summary-result-v1";
const OZON_COMMAND_TTL = 10 * 60_000;
const $ = (id) => document.getElementById(id);
const enc = new TextEncoder();
const hex = (b) => Array.from(b || [], (x) => x.toString(16).padStart(2, "0")).join("");
const hhmm = (t) => new Date(t).toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit" });
const wide = matchMedia("(min-width: 900px)");

// --- хранилище: IndexedDB, одна таблица ключ → значение (CryptoKey хранится как есть).
const db = new Promise((resolve, reject) => {
  const r = indexedDB.open("dvk-phone", 1);
  r.onupgradeneeded = () => r.result.createObjectStore("kv");
  r.onsuccess = () => resolve(r.result);
  r.onerror = () => reject(r.error);
});
async function kv(mode, fn, signal) {
  const d = await db;
  if (signal?.aborted) throw signal.reason;
  return new Promise((resolve, reject) => {
    const tx = d.transaction("kv", mode);
    const req = fn(tx.objectStore("kv"));
    const abort = () => { try { tx.abort(); } catch { /* уже завершена */ } };
    const cleanup = () => signal?.removeEventListener("abort", abort);
    signal?.addEventListener("abort", abort, { once: true });
    tx.oncomplete = () => { cleanup(); resolve(req?.result); };
    tx.onerror = tx.onabort = () => { cleanup(); reject(tx.error ?? signal?.reason); };
  });
}
const load = (k) => kv("readonly", (s) => s.get(k));
const save = (k, v) => kv("readwrite", (s) => s.put(v, k));
// locked runs fn alone across tabs: экран «Домой» и вкладка браузера делят
// одно состояние (ревью #636). Без Web Locks — как есть.
const locked = (fn) => (navigator.locks ? navigator.locks.request("dvk-phone-state", fn) : fn());
const sendLocked = (fn) => (navigator.locks ? navigator.locks.request("dvk-phone-outbox", fn) : fn());

let st = null; // { pair, sender, counter, after, seen, chats, outbox, lastDesk, search, doc }
const ui = { tab: "list", view: "", chat: "", kind: "", memEdit: "", memDraft: null }; // view: chat | doc | desk | ""
let timer = 0;
let linkCheck = null;
let pairingRejected = false;
let pairingAttempt = 0;

const currentPair = (state, stored) => stored?.pair?.token === state.pair.token && sameKey(stored.pair.keyId, state.pair.keyId);
const sameItem = (a, b) => a?.chat === b.chat && (b.counter ? a.counter === b.counter : a.sealed === b.sealed);
const storedQueue = (state, stored) => (stored.outbox || []).map((item) =>
  state.outbox?.some((old) => old.drop && sameItem(old, item)) ? { ...item, drop: true } : item);
const serialState = (state) => ({ ...state, counter: state.counter.toString() });
const PAIR_REJECTION = "pairing-rejected";

async function readPairing() {
  let state, revoked;
  await kv("readonly", (store) => {
    state = store.get("state");
    revoked = store.get(PAIR_REJECTION);
  });
  return { state: state.result, rejected: revoked.result === true };
}

function savePairRejection(state, rejected) {
  return kv("readwrite", (store) => {
    const stored = store.get("state");
    stored.onsuccess = () => {
      if (st !== state || !currentPair(state, stored.result)) return;
      if (rejected) store.put(true, PAIR_REJECTION);
      else store.delete(PAIR_REJECTION);
    };
  });
}

// Сохранение экрана не перезаписывает исходящие, которые уже обновила другая вкладка.
async function persist(pairing = false, state = st, attempt = pairingAttempt) {
  if (!state) return false;
  return locked(async () => {
    const stored = await load("state");
    if (pairing ? attempt !== pairingAttempt : st !== state || !currentPair(state, stored)) return false;
    if (stored?.pair && sameKey(stored.pair.keyId, state.pair.keyId)) {
      state.counter = mergeCounter(state.counter, stored.counter);
      state.outbox = storedQueue(state, stored);
      if (pairing && stored.pair.token !== state.pair.token) {
        // A new token is a new phone binding, even when the mailbox key stays.
        state.outbox = state.outbox.filter(item => item.chat !== OZON_COMMAND_CHAT);
      }
    }
    await kv("readwrite", (store) => {
      store.put(serialState(state), "state");
      if (pairing) store.delete(PAIR_REJECTION);
    });
    return true;
  });
}

// pairFromFragment takes «#pair=<токен>.<ключ>» and wipes it from the address and history.
async function pairFromFragment() {
  const hash = location.hash;
  if (!hash.startsWith("#pair=")) return false;
  const attempt = ++pairingAttempt;
  ++pairInputRevision;
  closePairConfirmation();
  history.replaceState(null, "", location.pathname); // очищаем и повреждённые ссылки
  const match = pairCode(hash);
  if (!match) {
    if (pairChoice.open) pairChoice.close();
    offeredPair = null;
    throw new Error("Ссылка привязки повреждена. Покажите новый QR-код на компьютере.");
  }
  if (isIOS && !standalone()) {
    offerPairChoice(match, attempt);
    return false;
  }
  return applyPairing(match, attempt);
}

function pairCode(hash) {
  return /^#pair=([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)$/.exec(hash);
}

// «Камера» открывает ссылку в Safari. До явного выбора QR не меняет привязку.
const pairChoice = $("pair-choice");
let offeredPair = null;
function offerPairChoice(match, attempt) {
  offeredPair = { match, attempt };
  $("pair-choice-status").textContent = "";
  if (!pairChoice.open) pairChoice.showModal();
}
pairChoice.addEventListener("close", () => { if (!pairChoice.open) offeredPair = null; });
$("pair-choice-copy").addEventListener("click", async () => {
  const choice = offeredPair;
  if (!choice) return;
  const status = $("pair-choice-status");
  try {
    await navigator.clipboard.writeText(location.origin + location.pathname + choice.match[0]);
    if (offeredPair === choice) status.textContent = "Ссылка скопирована. Откройте DVK с экрана «Домой» и нажмите «Вставить ссылку». Если DVK уже подключён, сначала откройте «Связь и уведомления» → «Обновить привязку».";
  } catch {
    if (offeredPair === choice) status.textContent = "Не удалось скопировать. Используйте кнопку копирования рядом с QR в окне DVK.";
  }
});
$("pair-choice-browser").addEventListener("click", async () => {
  const choice = offeredPair;
  if (!choice) return;
  offeredPair = null;
  pairChoice.close();
  try {
    if (await applyPairing(choice.match, choice.attempt)) { show(true); poll(); pushSync(); }
  } catch (error) {
    if (choice.attempt === pairingAttempt) note(error.message);
  }
});

const pairConfirm = $("pair-confirm");
let confirmResult = null;
function closePairConfirmation() {
  const resolve = confirmResult;
  confirmResult = null;
  if (pairConfirm.open) pairConfirm.close("cancel");
  resolve?.(false);
}
pairConfirm.addEventListener("close", () => {
  if (pairConfirm.open) return;
  const resolve = confirmResult;
  confirmResult = null;
  resolve?.(pairConfirm.returnValue === "pair");
});
function confirmPairing() {
  closePairConfirmation();
  pairConfirm.returnValue = "cancel";
  return new Promise(resolve => {
    confirmResult = resolve;
    pairConfirm.showModal();
  });
}

async function applyPairing(match, attempt) {
  const k = await importKey(match[2]);
  const prev = await load("state");
  if (attempt !== pairingAttempt) return false;
  // Ссылку с чужим ключом может прислать кто угодно: без «да» привязка прежняя.
  if (rebinds(prev, k.keyId) && !(await confirmPairing())) {
    if (attempt === pairingAttempt) note("Привязка не изменилась.", false);
    return false;
  }
  if (attempt !== pairingAttempt) return false;
  await validatePairToken(match[1]);
  if (attempt !== pairingAttempt) return false;
  const next = repair(prev && { ...prev, counter: BigInt(prev.counter || "0") }, { token: match[1], key: k.key, keyId: k.keyId }, crypto.getRandomValues(new Uint8Array(8)));
  if (!(await persist(true, next, attempt)) || attempt !== pairingAttempt) return false;
  st = next;
  pushKey = null;
  pairingRejected = false;
  return true;
}

let pendingPairInput = null;
let pairInputRevision = 0;
function parsePairLink(raw) {
  let url;
  try { url = new URL(raw.trim()); }
  catch { throw new Error("Вставьте полную ссылку из QR-кода."); }
  if (url.origin !== location.origin || url.pathname !== location.pathname || url.username || url.password) {
    throw new Error("Это ссылка другого kb-сервера. Откройте DVK на нужном сервере и попробуйте снова.");
  }
  const match = pairCode(url.hash);
  if (!match) throw new Error("В ссылке нет кода привязки. Скопируйте ссылку из нового QR-кода.");
  return match;
}
function stagePairLink(raw) {
  const field = $("pair-link"), status = $("pair-form-status");
  field.value = "";
  pendingPairInput = null;
  try {
    pendingPairInput = parsePairLink(raw);
    field.placeholder = "Ссылка готова";
    status.textContent = "";
  } catch (error) {
    field.placeholder = "";
    status.textContent = error.message;
  }
}
$("pair-link").addEventListener("paste", (event) => {
  if (!event.clipboardData) return;
  event.preventDefault();
  ++pairInputRevision;
  stagePairLink(event.clipboardData.getData("text"));
});
$("pair-link").addEventListener("input", () => {
  ++pairInputRevision;
  pendingPairInput = null;
  $("pair-link").placeholder = "";
});
$("pair-paste").addEventListener("click", async () => {
  const revision = ++pairInputRevision;
  try {
    const link = await navigator.clipboard.readText();
    if (revision === pairInputRevision) stagePairLink(link);
  } catch {
    if (revision !== pairInputRevision) return;
    $("pair-link").focus();
    $("pair-form-status").textContent = "Нажмите и удерживайте поле, затем выберите «Вставить».";
  }
});

$("pair-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const field = $("pair-link"), status = $("pair-form-status"), button = $("pair-submit");
  const attempt = ++pairingAttempt;
  ++pairInputRevision;
  const raw = field.value.trim(), pasted = pendingPairInput;
  field.value = "";
  field.placeholder = "";
  pendingPairInput = null;
  status.textContent = "";
  button.disabled = true;
  try {
    const match = raw ? parsePairLink(raw) : pasted;
    if (!match) throw new Error("Вставьте полную ссылку из QR-кода.");
    if (await applyPairing(match, attempt)) {
      $("pair-active").open = false;
      show(true);
      poll();
      pushSync();
    }
  } catch (error) {
    if (attempt === pairingAttempt) status.textContent = error.message;
  } finally {
    button.disabled = false;
  }
});

async function boot() {
  try {
    await pairFromFragment();
  } catch (e) {
    note("Код не подошел: " + e.message + ". Покажите новый код в окне DVK."); // прежняя привязка ниже — цела
  }
  if (!st) {
    try {
      const { state, rejected } = await readPairing();
      if (state?.pair) st = { outbox: [], ...state, counter: BigInt(state.counter || "0") };
      pairingRejected = rejected;
    } catch (e) {
      note("Хранилище браузера недоступно: " + e.message);
    }
  }
  show(true);
  if (st) { poll(); pushSync(); }
}

// --- уведомления (#622) ------------------------------------------------------

const isIOS = /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
const standalone = () => matchMedia("(display-mode: standalone)").matches || navigator.standalone === true;
const phoneWorkers = navigator.serviceWorker;
let registrationRequest;
function registerPhoneWorker() {
  if (!phoneWorkers) return Promise.resolve(null);
  if (!registrationRequest) {
    registrationRequest = phoneWorkers.register("sw.js", { updateViaCache: "none" })
      .catch(() => phoneWorkers.getRegistration())
      .catch(() => null)
      .then(registration => {
        if (!registration) {
          registrationRequest = null; // retry after an offline first launch
          return null;
        }
        updateRegistration = registration;
        registration.addEventListener("updatefound", () => watchPhoneInstaller(registration));
        watchPhoneInstaller(registration);
        showPhoneUpdate();
        return registration;
      });
  }
  return registrationRequest;
}
let pushKey = null; // открытый ключ VAPID сервера; "" — на сервере push выключен
let pushStatusRequest = 0;
let pushActionPending = false;
let pushTestRequest = 0;
const pushResends = new Set();
const PHONE_REQUEST_TIMEOUT_MS = 12_000;

// --- обновление DVK HOME -----------------------------------------------------

let pageWorker = phoneWorkers?.controller;
const phoneUpdateCheck = $("phone-update-check");
const phoneUpdateApply = $("phone-update-apply");
const phoneUpdateResult = $("phone-update-result");
let updateRegistration;
let checkingPhoneUpdate = false;
let applyingPhoneUpdate = false;
let reloadingPhoneUpdate = false;
let applyUpdateTimer;
const updateNotice = $("update-notice");
let dismissedUpdate;
const UPDATE_INTERVAL_MS = 5 * 60_000;

const phoneWorkerChanged = () => !!pageWorker && !!phoneWorkers.controller && phoneWorkers.controller !== pageWorker;
const phoneUpdateAvailable = () => !!updateRegistration?.waiting || phoneWorkerChanged();

function showPhoneUpdate() {
  const available = phoneUpdateAvailable();
  const candidate = updateRegistration?.waiting || phoneWorkers?.controller;
  updateNotice.hidden = !available || candidate === dismissedUpdate;
  $("update-caption").textContent = applyingPhoneUpdate ? "Обновляем…" : "Обновление готово";
  $("update-now").disabled = $("update-later").disabled = applyingPhoneUpdate;
  phoneUpdateCheck.disabled = checkingPhoneUpdate || applyingPhoneUpdate || !phoneWorkers;
  phoneUpdateApply.hidden = !available && !applyingPhoneUpdate;
  phoneUpdateApply.disabled = checkingPhoneUpdate || applyingPhoneUpdate;
  $("phone-settings-close").disabled = applyingPhoneUpdate;
  if (available && !applyingPhoneUpdate) phoneUpdateResult.textContent = "Готова новая версия.";
  return available;
}

function watchPhoneInstaller(registration) {
  const worker = registration.installing;
  if (!worker) return;
  worker.addEventListener("statechange", () => {
    if (showPhoneUpdate()) return;
    if (worker.state === "redundant") phoneUpdateResult.textContent = "Не удалось скачать обновление. Попробуйте снова.";
    if (worker.state === "activated" && !pageWorker) phoneUpdateResult.textContent = "Установлена актуальная версия.";
  });
}

registerPhoneWorker();

phoneWorkers?.addEventListener?.("controllerchange", () => {
  if (reloadingPhoneUpdate) {
    finishPhoneUpdate();
  } else {
    pageWorker ||= phoneWorkers.controller;
    showPhoneUpdate();
  }
});

async function checkPhoneUpdate(manual = false) {
  if (!phoneWorkers || checkingPhoneUpdate || applyingPhoneUpdate) return;
  if (phoneUpdateAvailable()) {
    if (manual) showPhoneUpdate();
    return;
  }
  if (updateRegistration?.installing) {
    if (manual) phoneUpdateResult.textContent = "Скачиваем обновление…";
    return;
  }
  checkingPhoneUpdate = true;
  showPhoneUpdate();
  if (manual) phoneUpdateResult.textContent = "Проверяем…";
  let timeout;
  try {
    const check = async () => {
      const registration = await registerPhoneWorker();
      if (!registration) throw new Error();
      await registration.update();
    };
    await Promise.race([check(), new Promise((_, reject) => {
      timeout = setTimeout(reject, PHONE_REQUEST_TIMEOUT_MS);
    })]);
    if (!showPhoneUpdate() && manual) phoneUpdateResult.textContent = updateRegistration?.installing
      ? "Скачиваем обновление…" : "Установлена актуальная версия.";
  } catch {
    if (manual && !phoneUpdateAvailable()) phoneUpdateResult.textContent = "Не удалось проверить обновления. Проверьте интернет и попробуйте снова.";
  } finally {
    clearTimeout(timeout);
    checkingPhoneUpdate = false;
    showPhoneUpdate();
  }
}

phoneUpdateCheck.addEventListener("click", () => checkPhoneUpdate(true));
// Registration already checks on initial navigation. Restart one timer on resume.
function checkWhileActive() {
  if (!document.hidden && navigator.onLine) checkPhoneUpdate();
}
if (phoneWorkers) {
  let timer;
  function scheduleCheck() {
    clearTimeout(timer);
    if (document.hidden) return;
    timer = setTimeout(() => { checkWhileActive(); scheduleCheck(); }, UPDATE_INTERVAL_MS);
  }
  scheduleCheck();
  document.addEventListener("visibilitychange", () => { scheduleCheck(); checkWhileActive(); });
  addEventListener("online", checkWhileActive);
}

$("update-later").addEventListener("click", () => {
  dismissedUpdate = updateRegistration?.waiting || phoneWorkers.controller;
  showPhoneUpdate();
});

function updateBlocker() {
  if (rec || finishingVoice) return "Дождитесь завершения записи.";
  if (voiceConversation) return "Завершите голосовой разговор.";
  if (ui.attach) return "Сначала отправьте или уберите файл.";
  if ($("send").disabled || st?.outbox?.some(item => item.upload || (navigator.onLine && !item.drop))) return "Дождитесь окончания отправки.";
  if (ui.memEdit) return "Завершите редактирование заметки.";
  return "";
}

function stopPhoneUpdate(message) {
  clearTimeout(applyUpdateTimer);
  applyingPhoneUpdate = reloadingPhoneUpdate = false;
  $("shell").inert = false;
  showPhoneUpdate();
  phoneUpdateResult.textContent = message;
  if (!appearanceDialog.open) note(message, false);
}

let savedDraftRevision;
function finishPhoneUpdate() {
  clearTimeout(applyUpdateTimer);
  const blocked = updateBlocker();
  if (blocked) return stopPhoneUpdate(blocked);
  if (draftRevision !== savedDraftRevision || draftWriteFailures.size) {
    return stopPhoneUpdate("Черновик изменился. Проверьте текст и повторите обновление.");
  }
  location.reload();
}

async function applyPhoneUpdate() {
  if (applyingPhoneUpdate || !phoneUpdateAvailable()) return;
  const blocked = updateBlocker();
  if (blocked) return stopPhoneUpdate(blocked);
  applyingPhoneUpdate = true;
  $("shell").inert = true;
  showPhoneUpdate();
  phoneUpdateResult.textContent = "Обновляем…";
  // Every input is queued already. Rewriting here can overwrite another tab’s newer draft.
  savedDraftRevision = draftRevision;
  let draftTimer;
  const draftSaved = await Promise.race([draftWrites.then(() => draftWriteFailures.size === 0), new Promise((resolve) => {
    draftTimer = setTimeout(() => resolve(false), PHONE_REQUEST_TIMEOUT_MS);
  })]);
  clearTimeout(draftTimer);
  if (!draftSaved || draftRevision !== savedDraftRevision) {
    return stopPhoneUpdate("Черновик не сохранён. Скопируйте текст перед перезапуском или исправьте его и повторите попытку.");
  }
  if (phoneWorkerChanged() && !updateRegistration?.waiting) return finishPhoneUpdate();
  reloadingPhoneUpdate = true;
  const failed = () => stopPhoneUpdate("Не удалось применить обновление. Попробуйте снова.");
  applyUpdateTimer = setTimeout(failed, PHONE_REQUEST_TIMEOUT_MS);
  try {
    updateRegistration.waiting.postMessage("dvk-apply-update");
  } catch { failed(); }
}
phoneUpdateApply.addEventListener("click", applyPhoneUpdate);
$("update-now").addEventListener("click", applyPhoneUpdate);
showPhoneUpdate();
if (!phoneWorkers) phoneUpdateResult.textContent = "Проверка обновлений недоступна в этом браузере.";

async function readyPushWorker() {
  if (!phoneWorkers) return null;
  const swReady = registerPhoneWorker().then(registration => registration ? phoneWorkers.ready : null);
  let timeout;
  const deadline = new Promise((resolve) => { timeout = setTimeout(() => resolve(null), 5000); });
  try { return await Promise.race([swReady, deadline]); }
  finally { clearTimeout(timeout); }
}

async function phoneRequest(request) {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), PHONE_REQUEST_TIMEOUT_MS);
  try {
    return await request(controller.signal);
  } catch (error) {
    if (controller.signal.aborted) throw new Error("kb-сервер не ответил вовремя. Попробуйте снова.");
    throw error;
  } finally {
    clearTimeout(timeout);
  }
}

function pushAPI(path, init = {}) {
  return phoneRequest(async (signal) => {
    const response = await api(API + path, { ...init, signal });
    const data = response.ok && response.status !== 204 ? await response.json() : null;
    return { response, data };
  });
}

async function validatePairToken(token) {
  // HEAD проверяет токен, не отмечая визит до записи привязки на телефоне.
  const response = await phoneRequest((signal) => fetch(API, {
    method: "HEAD", cache: "no-store", signal, headers: { "X-KB-Token": token },
  }));
  if (response.status === 401) throw new Error("Ссылка привязки больше не действует. Покажите новый QR-код на компьютере.");
  if (!response.ok) throw new Error("Не удалось проверить ссылку: kb-сервер ответил " + response.status + ".");
}

async function serverPushKey() {
  if (pushKey !== null) return pushKey;
  const state = st;
  const { response, data } = await pushAPI("/push/key");
  if (!currentPair(state, st) || pairingRejected) throw new Error("Привязка телефона изменилась.");
  if (response.status === 404) return (pushKey = "");
  if (!response.ok) throw new Error("сервер ответил " + response.status);
  return (pushKey = data.key);
}

const unb64url = (t) => unb64(t.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (t.length % 4)) % 4));

async function putSubscription(sub) {
  const j = sub.toJSON();
  const { response } = await pushAPI("/push", { method: "PUT", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ endpoint: j.endpoint, keys: { p256dh: j.keys.p256dh, auth: j.keys.auth } }) });
  if (!response.ok) throw new Error("сервер не принял подписку: " + response.status);
}

// pushSync paints the card and resends a live subscription: адрес подписки
// браузер может сменить, а сервер узнает новый только от телефона.
async function pushSync() {
  const state = st;
  if (!state || pairingRejected || pushActionPending) return;
  const request = ++pushStatusRequest;
  const current = () => currentPair(state, st) && !pairingRejected && request === pushStatusRequest;
  let view;
  try {
    const key = await serverPushKey(), serverOn = key !== "";
    const appMode = standalone();
    const canStart = serverOn && (!isIOS || appMode) && "Notification" in window && phoneWorkers;
    const reg = canStart ? await readyPushWorker() : null;
    const supported = !!reg?.pushManager && "Notification" in window;
    let sub = supported && reg.active ? await reg.pushManager.getSubscription() : null;
    if (!current()) return;
    if (sub && !sameKey(sub.options.applicationServerKey, unb64url(key))) {
      await sub.unsubscribe();
      sub = null;
    }
    if (!current()) return;
    if (sub && Notification.permission === "granted") {
      const resend = putSubscription(sub);
      pushResends.add(resend);
      try { await resend; }
      finally { pushResends.delete(resend); }
    }
    view = canStart && !reg?.active
      ? { status: "Уведомления не готовы", text: "Браузер ещё не запустил модуль уведомлений. Обновите статус и попробуйте снова." }
      : pushView({ serverOn, supported, ios: isIOS, standalone: appMode, permission: supported ? Notification.permission : "default", subscribed: !!sub });
  } catch {
    view = { status: "Статус недоступен", text: "Проверьте связь с kb-сервером и обновите статус." };
  }
  if (!current()) return;
  paintPushView(view);
  return view;
}

function paintPushView(view) {
  const btn = $("push-btn"), enabled = view.action === "off";
  $("push-status").textContent = view.status;
  $("push-status").dataset.state = enabled ? "on" : "";
  $("push-text").textContent = view.text;
  $("push-guide").hidden = !view.guide;
  btn.hidden = !view.action;
  btn.dataset.action = view.action || "";
  btn.textContent = enabled ? "Выключить" : "Включить уведомления";
  btn.className = enabled ? "btn" : "btn primary";
  $("push-test").hidden = !enabled;
}

function pushResult(text, error = false) {
  const result = $("push-result");
  result.textContent = text;
  result.toggleAttribute("data-error", error);
}

$("push-btn").addEventListener("click", async () => {
  const state = st;
  if (!state || pairingRejected || pushActionPending) return;
  const btn = $("push-btn"), refresh = $("push-refresh"), test = $("push-test");
  const enabling = btn.dataset.action === "on";
  const stillPaired = () => currentPair(state, st) && !pairingRejected;
  const viewFor = (subscribed) => pushView({
    serverOn: true, supported: true, ios: isIOS, standalone: standalone(),
    permission: Notification.permission, subscribed,
  });
  pushActionPending = true;
  ++pushStatusRequest;
  ++pushTestRequest;
  btn.disabled = refresh.disabled = test.disabled = true;
  $("push-status").dataset.state = "";
  $("push-status").textContent = enabling ? "Подключаем…" : "Отключаем…";
  pushResult(enabling ? "Если телефон спросит разрешение, нажмите «Разрешить»." : "Отключаем уведомления на этом телефоне…");
  let needsSync = false;
  try {
    // На iOS запрос разрешения должен начаться до первого ожидания в обработчике.
    if (enabling && (await Notification.requestPermission()) !== "granted") {
      throw new Error("Разрешите уведомления DVK в настройках телефона.");
    }
    if (!stillPaired()) return;
    if (enabling) pushResult("Подключаем этот телефон к уведомлениям…");
    const reg = await readyPushWorker();
    if (!reg?.active) throw new Error("Уведомления ещё запускаются. Попробуйте снова.");
    if (enabling) {
      const key = await serverPushKey();
      if (!stillPaired()) return;
      if (!key) throw new Error("На kb-сервере уведомления выключены.");
      const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: unb64url(key) });
      if (!stillPaired()) return;
      await putSubscription(sub);
    } else {
      if (!stillPaired()) return;
      const sub = await reg.pushManager.getSubscription();
      if (!stillPaired()) return;
      await sub?.unsubscribe();
      // Отключение должно прийти после уже отправленных фоновых обновлений.
      await Promise.allSettled(pushResends);
      if (!stillPaired()) return;
      const { response } = await pushAPI("/push", { method: "DELETE" });
      if (!response.ok) throw new Error("Сервер не подтвердил отключение. Обновите статус и попробуйте снова.");
    }
    if (!stillPaired()) return;
    paintPushView(viewFor(enabling));
    pushResult(enabling ? "Уведомления включены. Можете отправить тест." : "Уведомления выключены.");
  } catch (error) {
    if (stillPaired()) {
      if (enabling) paintPushView(viewFor(false));
      else needsSync = true;
      pushResult(error.message, true);
    }
  } finally {
    pushActionPending = false;
    btn.disabled = refresh.disabled = test.disabled = false;
    if (!stillPaired()) pushResult("");
    if (needsSync || !stillPaired()) void pushSync();
  }
});

$("push-refresh").addEventListener("click", async () => {
  const request = ++pushTestRequest;
  const btn = $("push-refresh");
  btn.disabled = true;
  $("push-test").disabled = false;
  pushResult("Проверяем уведомления…");
  pushKey = null;
  try {
    const view = await pushSync();
    if (request !== pushTestRequest) return;
    if (!view) return pushResult("");
    const time = new Date().toLocaleTimeString("ru-RU");
    if (view.action === "off") pushResult("Подписка подтверждена · " + time);
    else if (view.action === "on") pushResult("Уведомления выключены · " + time);
    else pushResult(view.status + " · " + time, true);
  } finally {
    if (!pushActionPending) btn.disabled = false;
  }
});

$("push-test").addEventListener("click", async () => {
  const state = st;
  if (!state || pairingRejected || pushActionPending) return;
  const request = ++pushTestRequest;
  const current = () => request === pushTestRequest && currentPair(state, st) && !pairingRejected;
  const btn = $("push-test");
  btn.disabled = true;
  pushResult("Отправляем тест на этот телефон…");
  try {
    const { response, data } = await pushAPI("/push/test", { method: "POST" });
    if (!current()) return;
    if (response.status === 429) throw new Error("Подождите несколько секунд перед повторным тестом.");
    if (response.status === 404) throw new Error("Этот kb-сервер ещё не поддерживает проверку уведомлений.");
    if (!response.ok) throw new Error("Сервер не смог отправить тест. Попробуйте ещё раз.");
    if (!data.sent) throw new Error("Подписка устарела или отсутствует. Выключите уведомления и включите снова.");
    pushResult("Тест отправлен. На телефоне появится «Тест уведомлений», если доставка работает.");
  } catch (error) {
    if (current()) pushResult(error.message, true);
  } finally {
    if (request === pushTestRequest && !pushActionPending) btn.disabled = false;
  }
});

// --- экраны -----------------------------------------------------------------

// show paints everything from st and ui; follow — прокрутить чат вниз.
function show(follow) {
  if (voiceConversation && !isCurrentVoiceConversation(voiceConversation)) stopVoiceConversation();
  if (ui.view === "chat" && !st?.chats[ui.chat]) ui.view = ""; // чат удалили в окне (#649)
  $("chat-rename").hidden = $("chat-delete").hidden = ui.view !== "chat";
  const paired = !!st && !pairingRejected;
  $("unpaired").hidden = paired;
  $("pair-state").hidden = !pairingRejected;
  $("shell").hidden = !paired;
  const pairForm = $("pair-form"), pairSlot = $(paired ? "pair-active-slot" : "pair-start-slot");
  if (pairForm.parentElement !== pairSlot) pairSlot.append(pairForm);
  if (!paired) return;
  // A chat can disappear locally or in a message from the computer.
  if (ui.attach && !st.chats[ui.attach.chat]) ui.attach = null;
  if (ui.memEdit && !Object.values(st.chats).some(c => c.remember?.some(f => f.id === ui.memEdit))) {
    Object.assign(ui, { memEdit: "", memDraft: null });
  }
  const chat = ui.view === "chat" ? st.chats[ui.chat] : null;
  if (ui.view === "chat" && !chat) ui.view = "";
  // Телефон — один экран: список или содержимое; планшет — оба (style.css).
  $("shell").dataset.screen = ui.view ? "main" : "side";
  const pane = $(ui.view && !wide.matches ? "main" : "side");
  if (updateNotice.parentElement !== pane) pane.querySelector(".top").after(updateNotice);
  document.body.dataset.view = ui.view; // плашка ошибки над полем ввода чата (style.css)
  $("list-pane").hidden = ui.tab !== "list";
  $("search-pane").hidden = ui.tab !== "search";
  for (const b of document.querySelectorAll(".tabs [data-tab]")) {
    if (b.dataset.tab === ui.tab) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current");
  }
  for (const id of ["chat", "doc", "desk-view"]) $(id).hidden = true;
  $("empty-main").hidden = !!ui.view;
  $("title").textContent = "DVK";
  paintDesk();
  if (ui.tab === "list") paintList(); else paintSearch();
  if (ui.view === "chat") { $("chat").hidden = false; $("title").textContent = chat.title; paintChat(chat, follow); }
  if (ui.view === "doc") { $("doc").hidden = false; paintDoc(); }
  if (ui.view === "desk") { $("desk-view").hidden = false; $("title").textContent = "Связь и уведомления"; }
}

function row(cls, parts) {
  const li = document.createElement("li"), b = document.createElement("button");
  b.type = "button";
  for (const [k, v] of Object.entries(cls)) b.dataset[k] = v;
  for (const [c, text] of parts) {
    const s = document.createElement("span");
    s.className = c;
    s.textContent = text;
    b.append(s);
  }
  li.append(b);
  return li;
}

function paintList() {
  const ids = Object.keys(st.chats).sort((a, b) => st.chats[b].updated - st.chats[a].updated);
  $("chats-empty").hidden = ids.length > 0;
  $("chat-list").replaceChildren(...ids.map((id) => {
    const c = st.chats[id], last = c.msgs[c.msgs.length - 1];
    const li = row({ chat: id }, [["t", c.title], ["tm", last ? when(last.at) : ""], [c.pending ? "s wait" : "s", c.pending ? waitView(c).text : last ? last.text : ""]]);
    if (ui.chat === id) {
      if (ui.view === "chat") li.firstChild.setAttribute("aria-current", "true");
      else if (!ui.view && !wide.matches) li.firstChild.setAttribute("data-last-chat", "");
    }
    return li;
  }));
}

function when(t, withTime = false) {
  if (!t) return "";
  const d = new Date(t), now = new Date();
  if (d.toDateString() === now.toDateString()) return hhmm(t);
  const date = d.toLocaleDateString("ru-RU", { day: "2-digit", month: "2-digit" });
  return withTime ? date + " " + hhmm(t) : date;
}

// kindOf — группа строки выдачи для чипов: записи базы и файлы.
const kindOf = (h) => (h.kind === "запись" ? "kb" : "file");
const KINDS = [["", "Все"], ["kb", "База"], ["file", "Файлы"]];

function paintSearch() {
  const s = st.search || { q: "", hits: [] };
  if (document.activeElement !== $("fq")) $("fq").value = s.q || "";
  const hits = s.hits || [];
  const counts = { "": hits.length, kb: 0, file: 0 };
  for (const h of hits) counts[kindOf(h)]++;
  $("kinds").hidden = !hits.length;
  $("kinds").replaceChildren(...KINDS.filter(([k]) => !k || counts[k]).map(([k, name]) => {
    const b = document.createElement("button");
    b.type = "button";
    b.dataset.kind = k;
    b.setAttribute("aria-pressed", String(ui.kind === k));
    b.textContent = name + " " + counts[k];
    return b;
  }));
  const shown = hits.filter((h) => !ui.kind || kindOf(h) === ui.kind);
  $("hits").replaceChildren(...shown.map((h) => {
    const li = row({ ref: h.ref }, [[kindOf(h) === "kb" ? "ty kb" : "ty", h.kind || ""], ["t", h.title], ["s", [h.snippet, h.where].filter(Boolean).join(" · ")]]);
    if (ui.view === "doc" && st.doc?.ref === h.ref) li.firstChild.setAttribute("aria-current", "true");
    return li;
  }));
  $("find-note").textContent = s.error ? "Компьютер не нашел: " + s.error
    : s.pending ? "Ищет компьютер…"
    : s.q && !hits.length ? "Ничего не нашлось по «" + s.q + "»."
    : s.q ? "Нашел компьютер · файл открывается текстом с компьютера, пароли «Доступов» сюда не попадают."
    : "Ищет компьютер: база знаний, kb-серверы и папки окна DVK. Пароли «Доступов» сюда не попадают.";
}

// paintText draws an answer: строки «- …» — список, **…** — жирное; только
// textContent, без разметки из ответа.
function paintText(el, text) {
  let list = null;
  for (const line of text.split("\n")) {
    const item = /^\s*[-•]\s+(.*)$/.exec(line);
    if (item) {
      if (!list) { list = document.createElement("ul"); el.append(list); }
      const li = document.createElement("li");
      inline(li, item[1]);
      list.append(li);
      continue;
    }
    list = null;
    if (!line.trim()) continue;
    const p = document.createElement("p");
    inline(p, line);
    el.append(p);
  }
}

function inline(el, text) {
  text.split(/(\*\*[^*]+\*\*)/).forEach((part) => {
    if (/^\*\*[^*]+\*\*$/.test(part)) {
      const b = document.createElement("b");
      b.textContent = part.slice(2, -2);
      el.append(b);
    } else if (part) {
      el.append(document.createTextNode(part));
    }
  });
}

const CHIP = { connection: "", docs: "docs", web: "web", doc: "doc" };

function chips(sources) {
  const d = document.createElement("div");
  d.className = "chips";
  const k = document.createElement("span");
  k.className = "k";
  k.textContent = "взято";
  d.append(k);
  for (const s of sources) {
    const c = document.createElement("span");
    c.className = "chip " + (CHIP[s.kind] ?? "");
    c.textContent = s.name;
    d.append(c);
  }
  return d;
}

// MEM_ERR words the window's refusal codes (слова — здесь, ящик шлет коды).
const MEM_ERR = {
  stale: "Это предложение устарело — решите его в окне DVK или скройте карточку.",
  failed: "Окно не смогло изменить портрет — попробуйте позже или решите в окне DVK.",
  bad: "Окно не разобрало решение — решите в окне DVK или скройте карточку.",
  unsupported: "Окно DVK на компьютере старой версии — решите там или обновите его.",
};

// memCard is «Запомнить о Вас?» of fact f (#647): Да / Нет / Изменить, как в
// окне; правка — в поле, «Сохранить и запомнить». Решает окно, телефон ждет итог.
function memCard(f) {
  const li = document.createElement("li"), head = document.createElement("span"), acts = document.createElement("div");
  li.className = "mem";
  head.className = "meta";
  head.textContent = "Запомнить о Вас?" + (f.title ? " Раздел «" + f.title + "»" : "");
  let text;
  if (ui.memEdit === f.id) {
    text = document.createElement("textarea");
    text.value = ui.memDraft ?? f.text;
    text.rows = 2;
    text.dataset.memText = f.id;
    text.setAttribute("aria-label", "Что запомнить");
  } else {
    text = document.createElement("span");
    text.textContent = f.text;
  }
  const btn = (label, act, primary) => {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn" + (primary ? " primary" : "");
    b.textContent = label;
    b.dataset.mem = act;
    b.dataset.fact = f.id;
    b.disabled = !!f.busy;
    return b;
  };
  acts.className = "mem-acts";
  acts.append(...(ui.memEdit === f.id
    ? [btn("Сохранить и запомнить", "yes", true), btn("Отмена", "cancel")]
    : [btn("Да", "yes", true), btn("Нет", "no"), btn("Изменить", "edit")]));
  // Скрыть можно всегда: ответ окна может не прийти вовсе (старая сборка), а
  // занятая карточка иначе висела бы вечно (повторное ревью #655).
  const hide = btn("Скрыть", "hide");
  hide.disabled = false;
  acts.append(hide);
  li.append(head, text, acts);
  if (f.busy || f.err) {
    const n = document.createElement("span");
    n.className = "meta" + (f.err ? " bad" : "");
    n.textContent = f.err ? MEM_ERR[f.err] || f.err : "отправлено окну…";
    li.append(n);
  }
  return li;
}

// paintChoice shows chat c's model and sources (#647) и выбор телефона (#657):
// нажатие открывает ряд выбора; выбор ждет окна, пока ответ его не подтвердит.
function paintChoice(c) {
  const v = c && choiceView(c, st.desk), m = $("model"), s = $("srcs");
  m.hidden = s.hidden = !v;
  if (!v) { closeChoicePanel(); return; }
  const wait = v.pending ? " · ждет окна" : "";
  m.textContent = (v.model || "модель") + wait;
  s.textContent = "Источники · " + v.on + (v.on === v.total ? "" : " из " + v.total) + (v.pending ? " · ждет окна" : "");
  s.hidden = !v.total;
  paintPick(c, v);
}

// paintPick draws the choice row (#657): модели — окна и разрешенные телефону,
// источники — те, что окно дает чату. Выбирать можно в чате, который окно уже
// знает: в новом — из настроек окна.
function paintPick(c, v) {
  const box = $("pick");
  if (box.hidden) return;
  if (!c.msgs.some((x) => x.who === "desk")) {
    box.innerHTML = '<p class="meta">Модель и источники выбираются после первого ответа: новый чат начинается с настроек окна.</p>';
    return;
  }
  const opt = (attr, id, label, on) => `<button type="button" class="opt" ${attr}="${esc(id)}" aria-pressed="${on}">${esc(label)}</button>`;
  box.innerHTML = `<p class="meta">Модель для вопросов с телефона</p><div class="opts">${v.models.map((id, i) => opt("data-pick-model", i ? id : "", id + (i ? "" : " · как в окне") + (id === v.second ? " · вторая" : ""), (i ? id : "") === (v.model === v.models[0] ? "" : v.model))).join("")}</div>` +
    (v.choices.length ? `<p class="meta">Где искать</p><div class="opts">${v.choices.map((x) => opt("data-pick-src", x.id, x.name, x.on)).join("")}</div>` : "") +
    (v.pending ? '<p class="meta">Выбор уйдет окну со следующим вопросом.</p>' : "");
}

function esc(t) { return String(t).replace(/[&<>"]/g, (ch) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[ch]); }

// paintCtx draws the context ring of the open chat (#647); числа — только из ctxView.
function paintCtx(c) {
  const v = ctxView(c?.context, !!c?.msgs.some((m) => m.who === "desk")), b = $("ctx");
  b.hidden = !v;
  if (!v) return;
  const R = 8, C = 2 * Math.PI * R;
  b.dataset.tone = v.tone;
  b.setAttribute("aria-label", v.unknown ? "Контекст чата: счета провайдера пока нет" : v.text === "?" ? "Контекст чата: размер окна модели не указан" : "Контекст чата заполнен на " + v.text);
  b.innerHTML = `<svg viewBox="0 0 20 20" aria-hidden="true"><circle class="bg" cx="10" cy="10" r="${R}"/><circle class="fg" cx="10" cy="10" r="${R}" stroke-dasharray="${C * v.fill} ${C}" transform="rotate(-90 10 10)"/></svg><span>${v.text}</span>`;
}

// ctxNote is the words under the field after a tap on the ring: как подсказка окна.
function ctxNote(v) {
  if (v.unknown) return "Счета провайдера для этого чата пока нет — заполнение неизвестно. Он придет с ближайшим ответом.";
  if (v.text === "?") return "Размер контекста модели не указан в окне DVK — заполнение неизвестно.";
  if (v.over) return "Контекст переполнен: запрос не помещается в окно модели — часть разговора она не видит или провайдер откажет. Начните новый чат.";
  if (v.tone === "ok") return "Контекст чата: " + v.text + " — места хватает.";
  return (v.tone === "bad" ? "Контекст почти полон" : "Контекст наполовину полон") + ": дальше ответы дороже и хуже — начните новый чат.";
}

function paintChat(c, follow) {
  paintCtx(c);
  paintChoice(c);
  paintVoice(c);
  // Человек правит факт: опрос раз в 10 с не перестраивает чат под пальцами —
  // поле, фокус и клавиатура остаются (ревью #655).
  if (document.activeElement?.dataset?.memText) return;
  const box = $("chat");
  const atBottom = box.scrollTop + box.clientHeight >= box.scrollHeight - 40;
  const items = c.msgs.map((m) => {
    const li = document.createElement("li");
    if (m.who === "desk") {
      li.className = "desk";
      paintText(li, m.text);
      if (m.sources?.length) li.append(chips(m.sources));
    } else {
      li.className = m.who + (m.who === "me" && m.sent === false ? " unsent" : "");
      li.textContent = m.text;
      const status = executionText(m.execution);
      if (m.who === "me" && (status || m.sent === false)) {
        const meta = document.createElement("span");
        meta.className = "meta";
        meta.textContent = status || m.refusal || "в очереди · уйдет при связи";
        li.append(meta);
      }
      if (m.window) { // вопрос задан в окне DVK на компьютере (#669)
        const meta = document.createElement("span");
        meta.className = "meta";
        meta.textContent = "в окне";
        li.append(meta);
      }
    }
    if (m.model || m.executor) {
      const meta = document.createElement("span");
      meta.className = "meta answer-meta";
      if (m.executor) {
        const author = document.createElement("span");
        author.className = "chip executor-chip";
        author.textContent = m.executor;
        meta.append(author);
      }
      if (m.model) {
        const model = document.createElement("span");
        model.textContent = m.model.split("/").pop();
        meta.append(model);
      }
      li.append(meta);
    }
    return li;
  });
  for (const f of c.remember || []) items.push(memCard(f)); // «Запомнить о Вас?» — как в окне (#647)
  const dictationStatus = executionText(c.listeningRequest?.execution);
  if (dictationStatus) {
    const li = document.createElement("li");
    li.className = "error dictation-outcome";
    li.textContent = "Диктовка · " + dictationStatus;
    items.push(li);
  }
  if (c.pending) {
    const li = document.createElement("li"), sp = document.createElement("span"), detail = document.createElement("div");
    li.className = "wait";
    sp.className = "spin";
    const v = waitView(c, navigator.onLine && !!asleep(st, Date.now())); // отправлено → принял → шаг (#646)
    detail.textContent = v.text;
    li.append(sp, detail);
    if (v.step) { // ход модели подписью окна
      const step = document.createElement("div");
      step.className = "step";
      step.textContent = v.step;
      detail.append(step);
    }
    items.push(li);
  }
  $("msgs").replaceChildren(...items);
  const since = navigator.onLine && c.pending && asleep(st, Date.now());
  $("asleep").hidden = !since;
  if (since) {
    const b = document.createElement("b");
    b.textContent = (c.executor || "Компьютер") + " не отвечает с " + hhmm(since);
    const s = document.createElement("span");
    s.textContent = c.accepted // принятый вопрос окно не переспросит (ревью #653)
      ? "Окно DVK перестало отвечать. Проверьте компьютер перед повтором запроса."
      : "Вопрос ждет в ящике и уйдет в работу, когда окно DVK на компьютере откроется. Страницу можно закрыть.";
    $("asleep").replaceChildren(b, s);
  }
  if (follow || atBottom) box.scrollTop = box.scrollHeight; // читающего выше не дергаем
}

function paintDoc() {
  const d = st.doc, opening = st.search?.opening;
  $("title").textContent = opening ? "Открывает…" : d?.title || "Документ";
  $("doc-where").textContent = opening ? "Компьютер читает документ…" : d?.where ? "лежит в «" + d.where + "» на компьютере" : "";
  const err = !opening && d?.error;
  $("doc-text").textContent = opening ? "" : err ? "Компьютер не открыл документ: " + err : d?.text || "";
  $("doc-ask").hidden = !!opening || !d || !!err;
}

function paintDesk() {
  const offline = !navigator.onLine, last = st.lastDesk || 0;
  const since = !offline && asleep(st, Date.now());
  const connected = !offline && last && Date.now() - last < ONLINE_MS;
  for (const pc of [$("desk"), $("desk-main")]) {
    pc.className = "pc" + (offline || since ? " off" : connected ? " on" : "");
    pc.textContent = offline ? "нет сети" : since ? "спит с " + hhmm(since) : connected ? "на связи" : last ? "ответ в " + when(last) : "компьютер";
    pc.setAttribute("aria-label", offline ? "Связь и уведомления, телефон без сети" : "Связь и уведомления");
  }
  $("desk-main").hidden = ui.view === "desk";
  $("kv-link").textContent = offline ? "телефон без сети" : since ? "не отвечает с " + hhmm(since) : last ? "последний ответ " + when(last, true) : "ответов еще не было";
  $("kv-link").className = offline || since ? "off" : connected ? "ok" : "";
  $("kv-server").textContent = location.host;
  $("kv-key").textContent = "id " + hex(st.pair.keyId).slice(0, 8) + " · только здесь и на компьютере";
}

let toastTimer = 0;
function note(text, bad = true, network = false) {
  clearTimeout(toastTimer);
  $("note").hidden = !text;
  $("note").toggleAttribute("data-network", network);
  $("note").textContent = text || "";
  $("note").className = "toast" + (bad ? "" : " ok");
  if (text && !bad) toastTimer = setTimeout(() => { $("note").hidden = true; }, 4000);
}

async function api(path, init = {}) {
  return fetch(path, { ...init, cache: "no-store", headers: { ...(init.headers || {}), "X-KB-Token": st.pair.token } });
}

// Все изменения очереди сразу записываются вместе с номером и состоянием чата.
async function updateQueue(change, clearDraft, signal) {
  const state = st;
  return locked(async () => {
    const stored = await load("state");
    if (!state || st !== state || !currentPair(state, stored)) throw new Error("Привязка телефона изменилась.");
    const next = { ...state, counter: mergeCounter(state.counter, stored.counter), outbox: storedQueue(state, stored) };
    const changed = await change(next);
    if (!changed) {
      state.outbox = next.outbox;
      return false;
    }
    await kv("readwrite", (s) => {
      s.put(serialState(next), "state");
      if (clearDraft) s.delete(clearDraft);
    }, signal);
    if (clearDraft) draftWriteFailures.delete(clearDraft);
    if (st === state) Object.assign(state, next);
    return true;
  });
}

function copyChat(state, chat) {
  const c = state.chats[chat];
  if (!c) return null;
  const copy = { ...c, msgs: c.msgs.map((message) => ({ ...message })) };
  state.chats = { ...state.chats, [chat]: copy };
  return copy;
}

// Повтор доставки использует тот же номер и тот же шифротекст.
async function enqueue(chat, payload, mark, { upload, clearDraft, expiresAt, signal } = {}) {
  await updateQueue(async (next) => {
    const counter = (next.counter += 1n).toString();
    let data;
    if (upload) {
      // ponytail: квота зашифрованных медиа — 32 МиБ на телефон. Для больших
      // очередей нужен отдельный стор с кусочной записью и управлением квотой.
      const bytes = [...next.outbox.map((item) => item.upload), upload].reduce((sum, item) =>
        sum + (item?.parts.reduce((n, part) => n + part.byteLength, 0) || 0), 0);
      if (bytes > MAX_QUEUED_MEDIA) throw new Error("В офлайн-очереди уже 32 МБ вложений. Дождитесь отправки части файлов.");
      data = { upload };
    } else {
      const sealed = await seal(next.pair, { chat, from: "phone", sender: next.sender, counter }, enc.encode(JSON.stringify(payload)));
      data = { sealed: b64(sealed) };
    }
    if (mark) mark(copyChat(next, chat), counter, hex(next.sender));
    next.outbox.push({ chat, counter, ...data, ...(expiresAt ? { expiresAt } : {}) });
    return true;
  }, clearDraft, signal);
}

async function send(chat, payload) {
  await enqueue(chat, payload);
  await flush();
}

async function ask(chat, text, clearDraft) {
  const state = st, c = state.chats[chat], p = { kind: "question-v2", text };
  const pk = c && c.msgs.some((x) => x.who === "desk") ? pickToSend(c) : null; // выбор (#657) — только измененный и в чате, который окно знает
  if (pk) p.pick = { model: pk.model, only: pk.only };
  const att = ui.attach?.chat === chat ? ui.attach : null; // файл — того чата, где его приложили (ревью #661)
  let upload;
  if (att) {
    p.attach = { name: att.file.name, type: att.file.type, size: att.file.size };
    upload = await stageUpload(state.pair, p, new Uint8Array(await att.file.arrayBuffer()));
  }
  if (st !== state) throw new Error("Привязка телефона изменилась.");
  await enqueue(chat, p, (saved, counter, sender) => {
    if (!saved) throw new Error("Чат удалён.");
    if (!saved.msgs.length) saved.title = Array.from(text || att?.file.name || "Новый чат").slice(0, 60).join("");
    const shown = att ? "📎 " + att.file.name + (text ? "\n" + text : "") : text;
    asked(saved, shown, counter, Date.now(), sender);
    if (att) saved.msgs.at(-1).attach = true;
  }, { upload, clearDraft });
  if (ui.attach === att) ui.attach = null;
}

async function updateHead(item, { patch, delivered, refusal } = {}) {
  return updateQueue((next) => {
    const head = next.outbox[0];
    if (!sameItem(head, item) || (patch && head.drop)) return false;
    if (patch) next.outbox[0] = { ...head, ...patch };
    else {
      next.outbox.shift();
      if (!head.drop && (delivered || refusal)) {
        copyChat(next, item.chat);
        posted(next, item, refusal);
      }
    }
    return true;
  });
}

// ponytail: повтор после потери ответа на загрузку куска может оставить на
// сервере лишний шифротекст до штатного TTL. Сообщение остаётся идемпотентным.
// При заметной нагрузке файлам нужен серверный ключ идемпотентности.
const flush = single(() => sendLocked(async () => {
  const state = st;
  if (!state || !navigator.onLine) return;
  await updateQueue(() => false); // исходящие могли обновиться в другой вкладке
  while (st === state && state.outbox.length) {
    const item = state.outbox[0];
    if (item.drop) { await updateHead(item); continue; }
    if (item.expiresAt && Date.now() >= item.expiresAt) {
      const refusal = item.chat === OZON_COMMAND_CHAT
        ? "Срок передачи сводки истёк. Откройте ссылку из Telegram снова."
        : "";
      await updateHead(item, { refusal });
      if (refusal) note(refusal);
      continue;
    }
    if (item.upload) {
      try {
        const upload = refreshUpload(item.upload);
        const patch = upload.parts.length
          ? { upload: await uploadNext(upload, (part) => putPiece(part, state)) }
          : { upload: null, sealed: await finishUpload(state.pair, state.sender, { ...item, upload }, hasPiece) };
        if (st === state) await updateHead(item, { patch });
      } catch (err) {
        if (!err.permanent || st !== state) throw err;
        await updateHead(item, { refusal: err.message });
        note(err.message);
      }
      continue;
    }
    // ponytail: после сборки конверта повторяем те же байты, даже если ответ
    // POST потерялся. Если части успеют истечь уже после этой точки, для
    // восстановления нужен серверный идентификатор запроса независимо от шифротекста.
    const r = await api(API + "/" + item.chat, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ sealed: item.sealed }) });
    if (st !== state) return;
    if (r.status === 401) throw unauth();
    if (r.status === 400 || r.status === 413 ||
        (item.chat === OZON_COMMAND_CHAT && (r.status === 403 || r.status === 404))) {
      const refusal = "Сервер не принял запрос: " + (await r.text());
      await updateHead(item, { refusal });
      note(refusal);
      continue;
    }
    if (!r.ok) throw new Error("kb-сервер ответил " + r.status);
    await updateHead(item, { delivered: true });
    if (ui.view === "chat" && ui.chat === item.chat) show();
  }
}));

async function confirmHistoryGap(state, first) {
  let result;
  try {
    await kv("readwrite", (store) => {
      result = queueHistoryGap(store, first, state.pair.keyId, (stored) => {
        if (st !== state || !currentPair(state, stored)) return null;
        return Math.max(state.after, stored.after);
      });
    });
  } catch {
    // Failure to store a warning must not stop processing the received page.
    return null;
  }
  return st === state ? result() : null;
}

function unauth() {
  const e = new Error("unauth");
  e.unauth = true;
  return e;
}

// --- опрос: исходящие, потом новое из ящика по всем чатам
// По одному: опрос во время опроса (вернулись на вкладку) — еще круг после, а
// не вторая цепочка таймеров.
const poll = single(async () => {
  clearTimeout(timer);
  const state = st;
  if (!state || !navigator.onLine) { show(false); return; }
  let wait = POLL_MS, changed = false;
  try {
    if (!pairingRejected) await flush();
    for (let more = true; more && st === state;) {
      const r = await api(API + "?after=" + state.after);
      if (st !== state) return;
      if (r.status === 401) throw unauth();
      if (r.status === 429) { wait = 1000 * (Number(r.headers.get("Retry-After")) || 10); break; }
      if (r.status === 404) { note("На kb-сервере нет ящика для телефона: сервер старше чата с телефона."); break; }
      if (!r.ok) throw new Error("kb-сервер ответил " + r.status);
      const page = await r.json();
      if (st !== state) return;
      if (pairingRejected) {
        pairingRejected = false;
        await savePairRejection(state, false).catch(() => {});
        if (st !== state) return;
        pushSync();
      }
      if ($("note").hasAttribute("data-network")) note("");
      if (historyGap(state.after, page.first)) {
        const gap = await confirmHistoryGap(state, page.first);
        if (st !== state) return;
        if (gap) note(`Часть истории ящика недоступна: сообщения ${gap.from}–${gap.to}.`);
      }
      const before = state.after;
      for (const m of page.messages) {
        let o = null;
        try { o = await open(state.pair, m.chat, m.from, unb64(m.sealed)); } catch { /* чужое или поддельное */ }
        if (st !== state) return;
        if (m.chat.startsWith(LINK_CHECK_PREFIX)) {
          state.after = Math.max(state.after, m.seq);
          if (o && m.from === "desk" && m.chat === linkCheck?.chat) {
            state.lastDesk = Math.max(state.lastDesk || 0, Date.parse(m.at) || Date.now());
            finishLinkCheck("Компьютер ответил. Связь работает.");
          }
          continue;
        }
        if (m.chat === OZON_RESULT_CHAT) showOzonReceipt(state, m, o);
        if (take(state, m, o)) changed = true;
      }
      if (state.after !== before) await persist();
      more = page.more && page.messages.length > 0;
    }
  } catch (e) {
    if (st !== state) return;
    if (e.unauth) {
      wait = UNAUTH_MS;
      // 401 может быть временным. Скрываем переписку, сохраняя локальную историю до восстановления доступа.
      pairingRejected = true;
      finishLinkCheck("");
      note("");
      show(false);
      await savePairRejection(state, true).catch(() => {});
    } else {
      note("Нет связи с kb-сервером: " + e.message + ". Повторим через 10 с.", true, true);
    }
  }
  if (st !== state) return;
  show(false); // и без новостей: «спит» и «на связи» зависят от часов
  if (changed && ui.view === "chat") show(true);
  // Скрытая вкладка не опрашивает и не пишет: с ней делит состояние вкладка на
  // экране (экран «Домой» и браузер), вернувшись, она перечитает его.
  if (st && !document.hidden) timer = setTimeout(poll, wait);
});

// --- события
function openChat(id) {
  ui.chat = id;
  ui.view = "chat";
  restoreDraft(id);
  show(true);
  askDesk();
}

const draftKey = (state, chat) => "draft:" + hex(state.pair.keyId) + ":" + chat;
let draftWrites = Promise.resolve();
const draftWriteFailures = new Set();
let draftRevision = 0;
let restoringDraft = 0;
const fitDraft = () => {
  const q = $("q");
  q.style.height = "";
  if (q.value) q.style.height = Math.min(q.scrollHeight, innerHeight * 0.4) + "px";
};

function saveDraft() {
  const state = st, chat = ui.chat, value = $("q").value;
  ++draftRevision;
  if (!state?.chats[chat]) return;
  const key = draftKey(state, chat);
  draftWrites = draftWrites.then(async () => {
    const sealed = value ? await sealFile(state.pair, enc.encode(value)) : null;
    await locked(async () => {
      if (!currentPair(state, st) || !currentPair(state, await load("state"))) {
        throw new Error("Привязка изменилась. Скопируйте текст перед перезапуском.");
      }
      if (sealed) await save(key, sealed);
      else await kv("readwrite", (s) => s.delete(key));
      draftWriteFailures.delete(key);
    });
  }).catch((err) => {
    draftWriteFailures.add(key);
    note("Не удалось сохранить черновик: " + err.message);
  });
}

async function restoreDraft(chat) {
  const state = st, revision = ++draftRevision;
  restoringDraft = revision;
  $("q").value = "";
  fitDraft();
  try {
    await draftWrites;
    const sealed = await load(draftKey(state, chat));
    if (!sealed) return;
    const value = new TextDecoder().decode(await openFile(state.pair, sealed));
    if (st === state && ui.chat === chat && revision === draftRevision) {
      $("q").value = value;
      fitDraft();
    }
  } catch (err) {
    note("Не удалось открыть черновик: " + err.message);
  } finally {
    if (restoringDraft === revision) {
      restoringDraft = 0;
      if (st === state && ui.chat === chat && ui.view === "chat") show(false);
    }
  }
}

// askDesk asks the window for its model and sources (#647) — не чаще раза в
// минуту: каждый запрос — круг ящика, а снятое «Чату: разрешить» должно уйти
// с телефона скоро (ревью #656). deskAsked — когда спросили: старое окно desk
// не знает, и вопрос повторяется через тот же срок, а не на каждое открытие.
const DESK_EVERY = 60_000;
async function askDesk() {
  const now = Date.now();
  if (now - (st.deskAsked || 0) < DESK_EVERY || (st.desk && now - (st.deskAt || 0) < DESK_EVERY)) return;
  st.deskAsked = now;
  try { await send(deskChat(st), { kind: "desk", text: "state" }); } catch { /* в исходящих: уйдет со следующим опросом */ }
}

$("new-chat").addEventListener("click", () => {
  const id = hex(crypto.getRandomValues(new Uint8Array(8)));
  st.chats[id] = { title: "Новый чат", msgs: [], updated: Date.now() };
  persist();
  openChat(id);
  $("q").focus();
});
$("chat-list").addEventListener("click", (e) => {
  const b = e.target.closest("[data-chat]");
  if (b) openChat(b.dataset.chat);
});
document.querySelector(".tabs").addEventListener("click", (e) => {
  const b = e.target.closest("[data-tab]");
  if (!b) return;
  ui.tab = b.dataset.tab;
  show(false);
  if (ui.tab === "search" && !st.search?.q) $("fq").focus();
});
// Один чат в двух местах (#649): правка — сразу на телефоне и уходит в окно.
$("chat-rename").addEventListener("click", async () => {
  const id = ui.chat, c = st.chats[id];
  const name = c && Array.from(prompt("Новое название чата — и на телефоне, и в окне DVK на компьютере", c.title)?.trim() || "").slice(0, 60).join(""); // 60 — как в окне; по знакам, не по половинкам эмодзи
  if (!name) return;
  c.title = name;
  await persist();
  show();
  try { await send(id, { kind: "rename", text: name }); } catch (err) { note(err.unauth ? "kb-сервер не пускает телефон: название уйдет, когда пустит." : "Пока не отправлено: " + err.message + ". Уйдет со следующим опросом."); }
});
$("chat-delete").addEventListener("click", async () => {
  const id = ui.chat, c = st.chats[id];
  if (!c || !confirm("Удалить чат «" + c.title + "»? Он исчезнет и на телефоне, и в окне DVK на компьютере. В окне его можно вернуть из корзины в течение недели.")) return;
  await draftWrites;
  await updateQueue((next) => {
    next.chats = { ...next.chats };
    next.gone = { ...next.gone };
    next.outbox = next.outbox.map((item) => item.chat === id ? { ...item } : item);
    forget(next, id);
    return true;
  }, draftKey(st, id));
  ui.view = "";
  show(false);
  try { await send(id, { kind: "delete", text: "chat" }); } catch (err) { note(err.unauth ? "kb-сервер не пускает телефон: удаление уйдет, когда пустит." : "Пока не отправлено: " + err.message + ". Уйдет со следующим опросом."); }
});
$("back").addEventListener("click", () => {
  ui.view = "";
  show(false);
});
for (const id of ["desk", "desk-main"]) {
  $(id).addEventListener("click", () => {
    ui.view = "desk";
    show(false);
  });
}
function finishLinkCheck(message) {
  clearTimeout(linkCheck?.timer);
  linkCheck = null;
  $("check-link").disabled = false;
  $("check-link-status").textContent = message;
}

$("check-link").addEventListener("click", async () => {
  if (!navigator.onLine) {
    finishLinkCheck("Телефон без сети. Подключитесь к интернету и повторите проверку.");
    return;
  }
  $("check-link").disabled = true;
  $("check-link-status").textContent = "Ждём ответ от компьютера…";
  // Свой чат проверки связывает ответ с этим нажатием, даже если старый ответ пришёл поздно.
  const chat = LINK_CHECK_PREFIX + hex(crypto.getRandomValues(new Uint8Array(16)));
  const expiresAt = Date.now() + LINK_CHECK_MS;
  const check = linkCheck = { chat, timer: setTimeout(() => {
    finishLinkCheck("Компьютер не ответил за 30 секунд. Проверьте, открыт ли DVK.");
  }, LINK_CHECK_MS) };
  try {
    await enqueue(chat, { kind: "desk", text: "state" }, null, { expiresAt });
    if (linkCheck === check) await poll();
  } catch {
    if (linkCheck === check) finishLinkCheck("Не удалось отправить проверку. Попробуйте ещё раз.");
  }
});

// --- голос (#648) -----------------------------------------------------------
// Телефон записывает, окно распознает (решение 16.11): звук — WAV 16 кГц одним
// куском до 90 с, зашифрован ключом чата, лежит в файлах ящика, сообщение
// называет его хешем. Ответ на вопрос голосом читает голос телефона.

const QUIET_MS = 1500; // вопрос голосом кончается тишиной
const QUIET_LEVEL = 0.012; // как у kb-listen на Маке
const SAY_FRESH_MS = 60_000; // ответ старше минуты вслух не читается: человек мог уйти к людям
const SAY_TIMEOUT_MS = 120_000;
let finishingVoice = 0;
let rec = null; // идущая запись: { mode, stop }; ставится до разрешения микрофона (ревью #660)
let voiceConversation = null; // Только на этом экране, без сохранения и автовключения после перезапуска.

const hexOf = (b) => [...b].map((x) => x.toString(16).padStart(2, "0")).join("");

function isCurrentVoiceConversation(turn) {
  return voiceConversation === turn && !document.hidden && !pairingRejected &&
    ui.view === "chat" && ui.chat === turn.chat && !!st?.chats[turn.chat] && currentPair(turn.state, st);
}

function stopVoiceConversation() {
  const turn = voiceConversation;
  if (!turn) return;
  voiceConversation = null; // До остановки: события close, end и error уже не могут запустить микрофон.
  turn.queue.abort();
  if (rec?.mode === "ask") rec.stop(false);
  turn.speech?.abort();
  turn.audio.close().catch(() => {});
}

async function startVoice(mode, turn = null) {
  if (turn && !isCurrentVoiceConversation(turn)) return;
  if (rec) { if (!turn) rec.stop(); return; } // повторное нажатие останавливает обычную диктовку
  const chat = ui.chat; // запись — этого чата, даже если человек ушел в другой (ревью #660)
  if (!st.chats[chat]) return;
  // Звук — в самом нажатии: созданный после await контекст iOS держит спящим.
  const ac = turn?.audio ?? new AudioContext();
  ac.resume().catch(() => {});
  const chunks = [];
  const began = Date.now();
  let spoke = false, quietAt = began, done = false, stream = null, src = null, proc = null, timer = 0;
  const stop = async (send = true) => {
    if (done) return;
    done = true;
    if (rec?.stop === stop) rec = null;
    clearTimeout(timer);
    removeEventListener("pagehide", away);
    document.removeEventListener("visibilitychange", away);
    proc?.disconnect();
    src?.disconnect();
    stream?.getTracks().forEach((t) => t.stop());
    const rate = ac.sampleRate;
    finishingVoice++;
    try {
      if (!turn) await ac.close().catch(() => {});
      if (!send || (turn && !isCurrentVoiceConversation(turn))) return;
      if (!spoke) {
        if (turn) stopVoiceConversation();
        note("Не слышно речи: запись не ушла.", false);
        return;
      }
      if (turn) turn.phase = "sending";
      show();
      const all = new Float32Array(chunks.reduce((n, a) => n + a.length, 0));
      let at = 0;
      for (const a of chunks) { all.set(a, at); at += a.length; }
      try { await sendVoice(chat, mode, wavOf(all, rate), turn); } catch (err) {
        if (!turn || isCurrentVoiceConversation(turn)) {
          if (turn) stopVoiceConversation();
          note("Запись не сохранилась на телефоне: " + err.message);
        }
      }
    } finally { finishingVoice--; show(); }
  };
  const away = () => { if (document.hidden) stop(false); }; // ушел со страницы — микрофон закрывается, запись не уходит
  rec = { mode, stop };
  addEventListener("pagehide", away);
  document.addEventListener("visibilitychange", away);
  timer = setTimeout(() => stop(), voiceLimit(st.desk)); // и без звука в обработчике (ревью #660)
  show();
  try {
    stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true } });
    if (done) { stream.getTracks().forEach((t) => t.stop()); return; }
    src = ac.createMediaStreamSource(stream);
    // ponytail: ScriptProcessorNode устарел, но есть и в Safari iOS, и в Chrome
    // Android без отдельного файла ворклета. Потолок — его уберут из браузеров;
    // путь — AudioWorklet.
    proc = ac.createScriptProcessor(4096, 1, 1);
  } catch (e) {
    if (!done) {
      if (turn) stopVoiceConversation();
      note("Нет доступа к микрофону: " + e.message);
      stop(false);
    }
    return;
  }
  proc.onaudioprocess = (e) => {
    const x = e.inputBuffer.getChannelData(0);
    chunks.push(new Float32Array(x));
    let sum = 0;
    for (const v of x) sum += v * v;
    if (Math.sqrt(sum / x.length) > QUIET_LEVEL) { spoke = true; quietAt = Date.now(); }
    if (mode === "ask" && spoke && Date.now() - quietAt > QUIET_MS) stop();
  };
  src.connect(proc);
  proc.connect(ac.destination);
}

async function hasPiece(id) {
  const response = await api(API + "/files/" + encodeURIComponent(id), { method: "HEAD" });
  if (response.status === 401) throw unauth();
  if (response.status === 404) return false;
  if (!response.ok) throw new Error("kb-сервер ответил " + response.status);
  return true;
}

// putPiece puts a sealed piece into the mailbox files and names it: три
// попытки — запись и файл не пропадают от одного сбоя сети.
async function putPiece(sealed, state) {
  let r = null;
  for (const wait of [0, 2000, 5000]) {
    if (wait) await new Promise((ok) => setTimeout(ok, wait));
    if (st !== state || !navigator.onLine) throw new Error("Нет связи с kb-сервером");
    try { r = await api(API + "/files", { method: "POST", headers: { "Content-Type": "application/octet-stream" }, body: sealed }); } catch { r = null; continue; }
    if (r.status < 500 && r.status !== 429) break;
  }
  if (!r) throw new Error("нет связи с kb-сервером");
  if (r.status === 401) throw unauth();
  if (r.status === 501 || r.status === 404) throw new Error("На kb-сервере ещё нет поддержки файлов с телефона");
  if (r.status === 429) throw new Error("много файлов подряд — подождите немного");
  if ([400, 413, 415].includes(r.status)) throw Object.assign(new Error("kb-сервер отказался принять вложение"), { permanent: true });
  if (!r.ok) throw new Error("kb-сервер ответил " + r.status);
  const { id } = await r.json();
  if (typeof id !== "string" || !/^[0-9a-f]{32}$/.test(id)) throw new Error("kb-сервер вернул неверный номер файла");
  return { id, sha256: hexOf(new Uint8Array(await crypto.subtle.digest("SHA-256", sealed))), size: sealed.length };
}

async function sendVoice(chat, mode, wav, turn) {
  const state = st, c = state?.chats[chat];
  if (!c) throw new Error("Чат удалён.");
  const pk = mode === "ask" && c && c.msgs.some((x) => x.who === "desk") ? pickToSend(c) : null; // выбор (#657) — как у текстового вопроса
  const payload = { kind: "voice-v2", text: mode, ...(pk && { pick: { model: pk.model, only: pk.only } }) };
  const upload = await stageUpload(state.pair, payload, wav);
  if (st !== state) throw new Error("Привязка телефона изменилась.");
  await enqueue(chat, payload, (saved, counter, sender) => {
    if (turn && !isCurrentVoiceConversation(turn)) throw new Error("Голосовой разговор остановлен.");
    if (!saved) throw new Error("Чат удалён.");
    if (mode === "ask") {
      if (!saved.msgs.length) saved.title = "Голосовой вопрос";
      asked(saved, "🎤 вопрос голосом", counter, Date.now(), sender);
      saved.msgs.at(-1).voice = true;
      if (turn) turn.request = { counter, sender };
    } else {
      delete saved.listening;
      saved.listeningRequest = { counter, sender };
    }
  }, { upload, signal: turn?.queue.signal });
  if (turn && isCurrentVoiceConversation(turn)) turn.phase = "waiting";
  note("Запись сохранена на телефоне.", false);
  poll();
}

// localRussianVoice is a Russian voice of the device itself: сетевой голос
// отправил бы текст ответа в Google или Apple (ревью #660).
function localRussianVoice() {
  return speechSynthesis.getVoices().find((v) => v.lang.toLowerCase().startsWith("ru") && v.localService);
}

// paintVoice shows the voice state and takes what the window heard.
function paintVoice(c) {
  const att = ui.attach?.chat === ui.chat ? ui.attach : null;
  $("att").hidden = !att;
  if (att) $("att").textContent = "📎 " + att.file.name + " · убрать";
  const hear = st.desk?.hear || "";
  const canRecord = !!navigator.mediaDevices?.getUserMedia && typeof AudioContext === "function";
  $("mic").hidden = !canRecord || (!!st.desk && !hear);
  $("talk").hidden = $("mic").hidden && !voiceConversation;
  $("mic").setAttribute("aria-pressed", String(rec?.mode === "dictate"));
  $("talk").setAttribute("aria-pressed", String(!!voiceConversation));
  $("talk").setAttribute("aria-label", voiceConversation ? "Стоп: завершить голосовой разговор" : "Начать голосовой разговор");
  // Окно одно на все телефоны и серверы: распознавание ждет очереди — 5 минут.
  // Старое true без времени — не повод для тревоги.
  if (expireDictation(c, Date.now())) {
    note("Компьютер не ответил на голос: окно закрыто или старше голоса с телефона.", false);
    persist();
  }
  $("ask-note").textContent = rec ? (rec.mode === "ask" ? "слушаю вопрос · пауза — конец" : "слушаю · нажмите еще раз, чтобы закончить") + (hear ? " · " + hearNote(hear) : "")
    : voiceConversation ? (voiceConversation.phase === "speaking" ? "озвучиваю ответ · микрофон выключен" : "жду ответ · микрофон выключен")
    : c?.listening ? "компьютер распознает…"
      : c?.listeningRequest && !c.listeningRequest.execution && !c.listeningRequest.timedOut ? "запись сохранена · ждёт отправки"
      : hear && hear !== "device" ? "переписка зашифрована · голос " + hearNote(hear) // до нажатия, а не после (повторное ревью #660)
        : "ответ считает компьютер · переписка зашифрована";
  if (!c) return;
  if (c.listenError) {
    note(c.listenError);
    delete c.listenError;
    persist();
  }
  if (c.heard !== undefined && !restoringDraft) { // после черновика, чтобы не затереть его диктовкой
    const q = $("q");
    if (c.heard) {
      q.value = (q.value.trim() ? q.value.trimEnd() + " " : "") + c.heard;
      fitDraft();
      saveDraft();
    }
    else note("Компьютер не расслышал слов.", false);
    delete c.heard;
    persist();
  }
  const turn = voiceConversation;
  if (turn?.phase === "sending") return; // Give enqueue time to register the exact request before consuming its answer.
  const say = c.say;
  if (say) { delete c.say; persist(); }
  if (turn?.phase !== "waiting" || !turn.request) return;
  const { counter, sender } = turn.request;
  if (say?.counter === counter && say.sender === sender && Date.now() - say.at <= SAY_FRESH_MS) {
    turn.phase = "speaking";
    $("ask-note").textContent = "озвучиваю ответ · микрофон выключен";
    speakVoiceAnswer(say.text, turn);
  } else if (c.msgs.some(m => m.who === "me" && m.counter === counter && m.sender === sender && (m.answered || m.refusal || m.execution))) {
    stopVoiceConversation();
    $("talk").setAttribute("aria-pressed", "false");
    $("talk").setAttribute("aria-label", "Начать голосовой разговор");
    $("ask-note").textContent = "Голосовой разговор завершен.";
  }
}

// sayAloud reads text with a local Russian voice; голоса в Chrome приходят не
// сразу (voiceschanged) — ждать их до 2 с (повторное ревью #660).
async function speakVoiceAnswer(text, turn) {
  let voice = localRussianVoice();
  if (!voice) {
    await new Promise((ok) => { speechSynthesis.addEventListener("voiceschanged", ok, { once: true }); setTimeout(ok, 2000); });
    voice = localRussianVoice();
  }
  if (!isCurrentVoiceConversation(turn)) return;
  if (!voice) {
    stopVoiceConversation();
    note("На телефоне нет русского голоса без сети. Ответ доступен в чате.", false);
    show();
    return;
  }
  const u = new SpeechSynthesisUtterance(text);
  u.voice = voice;
  u.lang = voice.lang;
  speechSynthesis.cancel();
  const controller = new AbortController();
  turn.speech = controller;
  const spoken = await new Promise((resolve) => {
    // ponytail: если браузер не сообщил о завершении, через две минуты
    // прекращаем разговор. Для длинных ответов нужен вывод речи по частям.
    const timer = setTimeout(() => finish(false), SAY_TIMEOUT_MS);
    const finish = (ok) => { clearTimeout(timer); resolve(ok); };
    controller.signal.addEventListener("abort", () => { speechSynthesis.cancel(); finish(false); }, { once: true });
    u.onend = () => finish(true);
    u.onerror = () => finish(false);
    try { speechSynthesis.speak(u); } catch { finish(false); }
  });
  if (!isCurrentVoiceConversation(turn)) return;
  if (!spoken) {
    stopVoiceConversation();
    note("Не удалось озвучить ответ. Разговор остановлен, ответ доступен в чате.", false);
    show();
    return;
  }
  turn.speech = null;
  turn.phase = "listening";
  startVoice("ask", turn);
}

$("mic").addEventListener("click", () => { stopVoiceConversation(); askDesk(); startVoice("dictate"); });
$("talk").addEventListener("click", () => {
  if (voiceConversation) { stopVoiceConversation(); show(); return; }
  const chat = ui.chat;
  if (rec || finishingVoice || !st?.chats[chat] || document.hidden) return;
  if (st.chats[chat].pending) { note("Дождитесь ответа на предыдущий вопрос.", false); return; }
  if (!("speechSynthesis" in window)) { note("В этом браузере нет озвучивания ответов.", false); return; }
  // iOS: доступ к воспроизведению и AudioContext поднимаем в самом нажатии.
  speechSynthesis.speak(new SpeechSynthesisUtterance(""));
  const turn = { state: st, chat, phase: "listening", audio: new AudioContext(), queue: new AbortController() };
  voiceConversation = turn;
  askDesk();
  startVoice("ask", turn);
});
addEventListener("pagehide", stopVoiceConversation);
document.addEventListener("visibilitychange", () => { if (document.hidden) stopVoiceConversation(); });
if ("speechSynthesis" in window) speechSynthesis.getVoices(); // Chrome грузит голоса по первому вопросу
// «+» (#650): одно поле файла — iPhone и Android сами предлагают камеру,
// галерею и файлы. Файл живет в памяти до отправки, в хранилище не пишется.
$("plus").addEventListener("click", () => $("file").click());
$("file").addEventListener("change", () => {
  const f = $("file").files[0];
  $("file").value = "";
  if (!f) return;
  const why = attachRefusal(f.size);
  if (why) { note(why); return; }
  ui.attach = { file: f, chat: ui.chat };
  show();
});
$("att").addEventListener("click", () => { ui.attach = null; show(); }); // нажатие на плашку — убрать файл

$("q").addEventListener("input", () => {
  fitDraft();
  saveDraft();
});
$("msgs").addEventListener("input", (e) => { if (e.target.dataset?.memText) ui.memDraft = e.target.value; });
$("msgs").addEventListener("click", async (e) => { // «Запомнить о Вас?» (#647)
  const b = e.target.closest("[data-mem]");
  const c = b && st.chats[ui.chat];
  if (!c) return;
  const id = b.dataset.fact, act = b.dataset.mem, f = c.remember?.find((x) => x.id === id);
  if (!f) return;
  if (act === "edit" || act === "cancel") { document.activeElement?.blur?.(); Object.assign(ui, { memEdit: act === "edit" ? id : "", memDraft: null }); return show(); }
  if (act === "hide") { hideFact(c, id); await persist(); return show(); }
  const edited = act === "yes" && ui.memEdit === id ? document.querySelector(`[data-mem-text="${CSS.escape(id)}"]`)?.value.trim() : "";
  document.activeElement?.blur?.(); // WebKit не уводит фокус с поля по нажатию кнопки: иначе перерисовка пропустится
  Object.assign(ui, { memEdit: "", memDraft: null });
  deciding(c, id);
  show();
  try {
    await send(ui.chat, { kind: "memory", text: act, facts: [{ id, text: edited || "" }] });
  } catch (err) { // решение в исходящих: уйдет со следующим опросом, как вопрос
    note(err.unauth ? "kb-сервер не пускает телефон: решение сохранено и уйдет, когда пустит." : "Пока не отправлено: " + err.message + ". Уйдет со следующим опросом.");
  }
});
const closeChoicePanel = bindChoicePanel(document, $("pick"), [$("model"), $("srcs")], () => {
  paintChoice(st?.chats[ui.chat]);
});
$("pick").addEventListener("click", async (e) => {
  const b = e.target.closest("[data-pick-model], [data-pick-src]"), c = st.chats[ui.chat];
  if (!b || !c) return;
  const v = choiceView(c, st.desk);
  if (!v) return;
  const cur = { model: v.model === v.models[0] ? "" : v.model, only: v.choices.filter((x) => x.on).map((x) => x.id) };
  if (b.dataset.pickModel !== undefined) cur.model = b.dataset.pickModel;
  else {
    const id = b.dataset.pickSrc, on = cur.only.includes(id);
    if (on && cur.only.length === 1) return note("Хотя бы один источник остается: без источников чату негде искать.", false);
    cur.only = on ? cur.only.filter((x) => x !== id) : [...cur.only, id];
  }
  if (cur.only.length === v.choices.length) cur.only = []; // все, что дает окно, — «как в окне»
  setPick(c, cur);
  await persist();
  paintChoice(c);
});
$("ctx").addEventListener("click", () => { // нажатие на круг — что значит заполнение
  const c = st.chats[ui.chat], v = ctxView(c?.context, !!c?.msgs.some((m) => m.who === "desk"));
  if (v) note(ctxNote(v), false);
});
$("ask").addEventListener("submit", async (e) => {
  e.preventDefault();
  const chat = ui.chat, field = $("q");
  const text = field.value.trim() || (ui.attach?.chat === chat ? "Что в этом файле?" : "");
  if (!text || !st?.chats[chat] || $("send").disabled) return;
  stopVoiceConversation();
  const clearDraft = draftKey(st, chat);
  $("send").disabled = true;
  field.disabled = true;
  try {
    await draftWrites;
    await ask(chat, text, clearDraft);
    if (ui.chat === chat) {
      field.value = "";
      fitDraft();
    }
    note(navigator.onLine ? "" : "Сохранено на телефоне. Отправим, когда появится сеть.", false);
    poll();
  } catch (err) {
    note("Не удалось поставить вопрос в очередь: " + err.message);
  } finally {
    field.disabled = false;
    $("send").disabled = false;
    show(true);
  }
});
$("q").addEventListener("keydown", (e) => { // Enter на компьютерной клавиатуре планшета — отправить, Shift+Enter — строка
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing && wide.matches) { e.preventDefault(); $("ask").requestSubmit(); }
});
$("find").addEventListener("submit", async (e) => {
  e.preventDefault();
  const q = $("fq").value.trim();
  if (!q) return;
  $("fq").blur();
  st.search = { q, hits: [], pending: true };
  ui.kind = "";
  show(false);
  try {
    await send(searchChat(st), { kind: "search", text: q });
  } catch (err) {
    note(err.unauth ? "kb-сервер не пускает телефон: поиск уйдет, когда пустит." : "Поиск уйдет со следующим опросом: " + err.message);
  }
});
$("kinds").addEventListener("click", (e) => {
  const b = e.target.closest("[data-kind]");
  if (b) { ui.kind = b.dataset.kind; show(false); }
});
$("hits").addEventListener("click", async (e) => {
  const b = e.target.closest("[data-ref]");
  if (!b) return;
  const h = st.search.hits.find((x) => x.ref === b.dataset.ref);
  st.search.opening = b.dataset.ref;
  st.doc = { title: h?.title || "", text: "", ref: b.dataset.ref, where: h?.where || "" };
  ui.view = "doc";
  show(false);
  try {
    await send(searchChat(st), { kind: "open", text: b.dataset.ref });
  } catch (err) {
    note("Документ запросится со следующим опросом: " + err.message);
  }
});
$("doc-ask").addEventListener("click", () => {
  const id = hex(crypto.getRandomValues(new Uint8Array(8)));
  st.chats[id] = { title: st.doc.title, msgs: [], updated: Date.now() };
  persist();
  ui.tab = "list";
  openChat(id);
  $("q").value = "По документу «" + st.doc.title + "»: ";
  fitDraft();
  saveDraft();
  $("q").focus();
});
let unpairArmed = 0;
$("unpair").addEventListener("click", async () => {
  if (Date.now() - unpairArmed > 4000) { // второе касание за 4 с — подтверждение
    unpairArmed = Date.now();
    $("unpair").textContent = "Нажмите еще раз: ключ и чаты сотрутся с телефона";
    return;
  }
  clearTimeout(timer);
  const token = st?.pair.token;
  ++pairingAttempt;
  pendingPairInput = null;
  finishLinkCheck("");
  st = null;
  await locked(() => kv("readwrite", (s) => s.clear()));
  // Отвязка локальна. Подписку сбрасываем по возможности, не оставляя ключ
  // на телефоне из-за отсутствия сети или неработающего service worker.
  if (token) fetch(API + "/push", { method: "DELETE", keepalive: true, headers: { "X-KB-Token": token } }).catch(() => {});
  navigator.serviceWorker?.getRegistration().then((r) => r?.pushManager?.getSubscription()).then((s) => s?.unsubscribe()).catch(() => {});
  location.reload();
});
wide.addEventListener("change", () => show(false));
addEventListener("online", () => { if (st) { poll(); pushSync(); } });
addEventListener("offline", () => {
  if (st) {
    show(false);
    note("Нет сети. Вопросы, записи и файлы можно сохранить на телефоне.", false, true);
  }
});

// --- тема: как в системе → светлая → темная, как кнопка окна на Маке. Выбор —
// удобство этого телефона (localStorage); theme.js применяет его до отрисовки.
const THEMES = { system: "как в системе", light: "светлая", dark: "темная" };
const systemDark = matchMedia("(prefers-color-scheme: dark)");
const currentTheme = () => document.documentElement.dataset.theme || "system";
function paintTheme() {
  const t = currentTheme();
  document.querySelectorAll("[data-theme-icon]").forEach((svg) => svg.toggleAttribute("hidden", svg.dataset.themeIcon !== t));
  document.querySelectorAll("[data-theme-btn]").forEach((b) => b.setAttribute("aria-label", "Тема: " + THEMES[t]));
  $("appearance-theme").value = t;
  // Полоса состояния и строка адреса — цветом выбранной темы, а не системы.
  document.querySelectorAll('meta[name="theme-color"]').forEach((m) => {
    m.content = themeColor(t, m.media.includes("dark")); // явная тема media не смотрит
  });
}
// Ключ kbengine-theme — витрины kb-сервера на том же адресе, как rememberTheme
// окна: в одном браузере не живут две темы (ревью #644).
const FRAME_THEME_KEY = "kbengine-theme";
function setTheme(t) {
  if (t === "light" || t === "dark") document.documentElement.dataset.theme = t;
  else delete document.documentElement.dataset.theme;
  try {
    for (const k of ["theme", FRAME_THEME_KEY]) {
      if (t === "light" || t === "dark") localStorage.setItem(k, t);
      else localStorage.removeItem(k);
    }
  } catch { /* только на сеанс */ }
  paintTheme();
}
// Без всплывающей подписи, как в окне: она затерла бы ошибку отправки.
document.querySelectorAll("[data-theme-btn]").forEach((b) => b.addEventListener("click", () => setTheme(nextTheme(currentTheme()))));
// Тему сменили в другой вкладке /m/ — эта берет ее же.
addEventListener("storage", (e) => {
  if (e.key !== "theme") return;
  if (e.newValue === "light" || e.newValue === "dark") document.documentElement.dataset.theme = e.newValue;
  else delete document.documentElement.dataset.theme;
  paintTheme();
});
systemDark.addEventListener("change", paintTheme);
paintTheme();

const appearance = globalThis.dvkPhoneAppearance;
const appearanceDialog = $("appearance");
const paletteInput = $("appearance-palette");
const densityInput = $("appearance-density");
const appearanceToggles = Object.entries({
  frame: $("appearance-frame"),
  selection: $("appearance-selection"),
  author: $("appearance-author"),
  deskFrame: $("appearance-desk-frame"),
  deskAccent: $("appearance-desk-accent"),
  header: $("appearance-header"),
  updateAccent: $("appearance-update-accent"),
});
const deskToneInput = $("appearance-desk-tone");

function paintAppearance() {
  const options = appearance.get();
  paletteInput.value = options.palette;
  densityInput.value = options.density;
  const active = appearance.accents();
  for (const [key, input] of appearanceToggles) input.checked = active[key];
  deskToneInput.value = options.deskTone;
  const savedCount = appearanceToggles.filter(([key]) => options[key]).length;
  const labels = { mine: `Твой выбор (${savedCount})`, all: `Все ${appearanceToggles.length}`, none: "Ничего" };
  for (const button of $("appearance-presets").querySelectorAll("[data-appearance-preset]")) {
    const preset = button.dataset.appearancePreset;
    button.textContent = labels[preset];
    button.setAttribute("aria-pressed", String(preset === options.mode));
  }
}
function saveAppearance() {
  const selected = Object.fromEntries(appearanceToggles.map(([key, input]) => [key, input.checked]));
  appearance.set({ ...appearance.get(), ...selected, mode: "mine" });
  paintAppearance();
}
function clickedAppearanceBackdrop(event) {
  if (event.target !== appearanceDialog) return false;
  const { left, right, top, bottom } = appearanceDialog.getBoundingClientRect();
  return event.clientX < left || event.clientX >= right || event.clientY < top || event.clientY >= bottom;
}
let appearanceBackdropPressed = false;
appearanceDialog.addEventListener("pointerdown", (event) => {
  appearanceBackdropPressed = event.isPrimary && event.button === 0 && clickedAppearanceBackdrop(event);
});
appearanceDialog.addEventListener("cancel", (event) => {
  if (applyingPhoneUpdate) event.preventDefault();
});
appearanceDialog.addEventListener("pointercancel", () => { appearanceBackdropPressed = false; });
appearanceDialog.addEventListener("click", (event) => {
  if (!applyingPhoneUpdate && appearanceBackdropPressed && clickedAppearanceBackdrop(event)) appearanceDialog.close();
  appearanceBackdropPressed = false;
});
function showAppearance() {
  appearanceBackdropPressed = false;
  paintAppearance();
  appearanceDialog.showModal();
}
$("show-appearance").addEventListener("click", showAppearance);
const phoneSettingsTabs = appearanceDialog.querySelectorAll("[data-phone-settings]");
for (const button of phoneSettingsTabs) {
  button.addEventListener("click", () => {
    for (const tab of phoneSettingsTabs) {
      const current = tab === button;
      if (current) tab.setAttribute("aria-current", "true");
      else tab.removeAttribute("aria-current");
      $(tab.dataset.phoneSettings).hidden = !current;
    }
  });
}
$("appearance-theme").addEventListener("change", (event) => setTheme(event.target.value));
$("appearance-presets").addEventListener("click", (event) => {
  const button = event.target.closest("[data-appearance-preset]");
  if (!button) return;
  appearance.set({ ...appearance.get(), mode: button.dataset.appearancePreset });
  paintAppearance();
});
paletteInput.addEventListener("change", () => appearance.set({ ...appearance.get(), palette: paletteInput.value }));
densityInput.addEventListener("change", () => appearance.set({ ...appearance.get(), density: densityInput.value }));
deskToneInput.addEventListener("change", () => appearance.set({ ...appearance.get(), deskTone: deskToneInput.value }));
for (const [, input] of appearanceToggles) {
  input.addEventListener("change", saveAppearance);
}
$("appearance-reset").addEventListener("click", () => {
  appearance.set(appearance.defaults);
  setTheme("system");
  paintAppearance();
});
addEventListener("storage", (event) => {
  if (event.key === appearance.storageKey || event.key === null) paintAppearance();
});
// ponytail: «пишет только вкладка на экране» — две вкладки рядом (планшет,
// два окна) все еще затирают друг другу чаты. Путь: слияние чатов и
// исходящих при persist, как счетчика.
document.addEventListener("visibilitychange", async () => {
  if (document.hidden || !st) return;
  try {
    const { state, rejected } = await readPairing(); // в другой вкладке могла измениться привязка
    if (state?.pair) {
      st = { outbox: [], ...state, counter: mergeCounter(st.counter, state.counter) };
      pairingRejected = rejected;
    }
  } catch (e) {
    note("Хранилище браузера недоступно: " + e.message);
  }
  show(false);
  poll();
});
const ozonHandoff = $("ozon-handoff");
const ozonSend = $("ozon-handoff-send");
const ozonCancel = $("ozon-handoff-cancel");
const ozonError = $("ozon-handoff-error");
let ozonOffer = null;

function showOzonReceipt(state, message, opened) {
  if (!opened || message.seq <= state.after || message.from !== "desk" ||
      !(Date.parse(message.at) > Date.now() - OZON_COMMAND_TTL)) return;
  let receipt;
  try { receipt = JSON.parse(new TextDecoder().decode(opened.plain)); } catch { return; }
  if (receipt?.kind === "ozon-summary-accepted-v1" && receipt.requestSender === hex(state.sender)) {
    note("DVK принял команду открыть сводку Ozon.", false);
  }
}

function offerOzonHandoff() {
  if (!location.hash.startsWith("#ozon-summary=")) return;
  const match = /^#ozon-summary=([a-f0-9]{32})$/.exec(location.hash);
  history.replaceState(history.state, "", location.pathname + location.search);
  if (!match || ozonHandoff.open) return;
  if (!st) {
    note("Сначала привяжите этот телефон к DVK, затем откройте ссылку из Telegram снова.");
    return;
  }
  ozonOffer = { reference: match[1], pair: st.pair };
  ozonError.hidden = true;
  ozonHandoff.showModal();
}

ozonCancel.addEventListener("click", () => ozonHandoff.close());
ozonHandoff.addEventListener("cancel", (event) => {
  if (ozonSend.disabled) event.preventDefault();
});
ozonSend.addEventListener("click", async () => {
  if (ozonSend.disabled) return;
  ozonSend.disabled = ozonCancel.disabled = true;
  ozonError.hidden = true;
  try {
    if (!currentPair(ozonOffer, st)) throw new Error("Привязка телефона изменилась. Откройте ссылку из Telegram снова.");
    const expiresAt = Date.now() + OZON_COMMAND_TTL;
    await enqueue(OZON_COMMAND_CHAT, {
      kind: "open-ozon-summary-v1",
      text: ozonOffer.reference,
      requestId: crypto.randomUUID(),
      expiresAt: new Date(expiresAt).toISOString(),
    }, null, { expiresAt });
    ozonHandoff.close();
    note("Сводка поставлена в очередь на передачу в DVK.", false);
    poll();
  } catch (error) {
    ozonError.textContent = error.message;
    ozonError.hidden = false;
  } finally {
    ozonSend.disabled = ozonCancel.disabled = false;
  }
});

// Уже открытая PWA может получить фрагмент без перезагрузки.
addEventListener("hashchange", async () => {
  await phoneReady;
  offerOzonHandoff();
  try {
    if (await pairFromFragment()) { show(true); poll(); pushSync(); }
  } catch (e) {
    note("Код не подошел: " + e.message + ". Покажите новый код в окне DVK.");
  }
});

const phoneReady = boot().then(offerOzonHandoff);
