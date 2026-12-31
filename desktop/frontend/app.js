// Интерфейс kb-desktop. Чистый JS без сборки: ходит только в HTTP API движка
// (/api/search — база знаний, /api/files/* — файлы), поэтому одинаково работает
// в окне, в браузере и против удаленного сервера.
"use strict";

const $ = (s) => document.querySelector(s);
const api = (path, signal) => fetch(path, { signal }).then(async (r) => ({ status: r.status, body: r.ok ? await r.json() : null }));

// kb — записи общей выдачи источников (у каждой _src — id источника), sources —
// строка «N из M» над выдачей, filter — источник, выбранный в ней кликом, known —
// весь список источников из настроек: по нему цвет совпадает с панелью.
const firstFolder = { phase: "loading", path: "", detail: "", previous: null };
const state = { q: "", tab: "all", kb: [], files: [], items: [], sel: 0, seq: 0, sources: [], filter: null, known: [] };

// --- Окно (Wails) или браузер -------------------------------------------------
// Привязки Go — через обертку (bindings.js, #505): о сохранении, которое ждет
// ответа дольше 10 с, окно говорит, а не молчит.
const SLOW_SAVE_TEXT = "ответа нет дольше 10 с. Если macOS спрашивает доступ к Связке ключей — ответьте. Если ответа так и нет — перезапустите окно (⌘Q)";
const native = () => window.go && window.go.main && window.go.main.App &&
  withSlowNotice(window.go.main.App, () => toast("Сохранение ждет", " · " + SLOW_SAVE_TEXT, null, "bad"));
// errText is the words of a refused call: Wails отдает отказ Go объектом
// Error, и String(err) показал бы человеку «Error: …».
// Длинное сообщение (решение владельца 09.11) не растягивает экран: одна строка с «…»
// и кнопка «Подробнее», полный текст — окошком поверх, его можно скопировать.
const CLAMP_AT = 90;
function moreDialog(title, text) {
  const previousFocus = document.activeElement;
  const ov = document.createElement("div");
  ov.className = "more-ov";
  ov.setAttribute("data-esc-own", "");
  ov.innerHTML = `<div class="more-card" role="dialog" aria-modal="true" aria-label="${esc(title)}"><div class="more-head"><b>${esc(title)}</b><button class="more-x" type="button" aria-label="Закрыть">✕</button></div><pre class="more-text"></pre><div class="more-acts"><button class="btn" type="button" data-more="copy">Копировать</button><button class="btn primary" type="button" data-more="close">Закрыть</button></div></div>`;
  ov.querySelector(".more-text").textContent = text;
  const close = () => {
    ov.remove();
    document.removeEventListener("keydown", onKey, true);
    if (previousFocus instanceof HTMLElement && previousFocus.isConnected) previousFocus.focus();
  };
  const onKey = (e) => { if (e.key === "Escape") { e.stopPropagation(); close(); } };
  ov.addEventListener("click", (e) => {
    if (e.target === ov || e.target.closest(".more-x, [data-more=close]")) close();
    else if (e.target.closest("[data-more=copy]")) {
      const b = e.target.closest("button");
      (navigator.clipboard ? navigator.clipboard.writeText(text) : Promise.reject()).then(() => { b.textContent = "Скопировано"; }, () => { b.textContent = "Не вышло: выделите и скопируйте"; });
    }
  });
  document.addEventListener("keydown", onKey, true);
  document.body.append(ov);
  ov.querySelector("[data-more=close]").focus();
}
// setClamped puts text into el: короткий как есть, длинный — строкой с «…» и кнопкой.
function setClamped(el, text, title) {
  el.replaceChildren();
  if (text.length <= CLAMP_AT) { el.textContent = text; el.classList.remove("clamped"); return; }
  const line = document.createElement("span");
  line.className = "clamp-line";
  line.textContent = text;
  const b = document.createElement("button");
  b.type = "button"; b.className = "clamp-more"; b.textContent = "Подробнее";
  b.addEventListener("click", () => {
    // «Нет ответа: …» — начало до двоеточия становится заголовком окошка, остальное телом.
    const m = text.match(/^([^:\n]{3,40}):\s+([\s\S]+)$/);
    moreDialog(m ? m[1] : title || "Сообщение", m ? m[2] : text);
  });
  el.classList.add("clamped");
  el.append(line, b);
}
const errText = (e) => (e instanceof Error ? e.message : String(e));
const openFile = (p) => native() && native().Open(p);
const revealFile = (p) => native() && native().Reveal(p);
const openURL = (u) => (window.runtime ? window.runtime.BrowserOpenURL(u) : window.open(u, "_blank"));

// --- Подсветка форм слова ------------------------------------------------------
// Те же окончания, что срезает движок (internal/usecase/filesearch): подсветка
// обязана находить «договора» по запросу «договор», как и поиск.
const ENDINGS = ["иями","ями","ами","ого","его","ому","ему","ыми","ими","ией","ием","иях","ях","ах","ов","ев","ей","ой","ий","ый","ая","яя","ое","ее","ые","ие","ую","юю","ом","ем","ам","ям","ия","ию","ии","ых","их","а","я","о","е","ы","и","у","ю","ь"];
function stem(w) {
  if (!/[а-яе]/i.test(w)) return w;
  for (const e of ENDINGS) if (w.endsWith(e) && [...w].length - [...e].length >= 3) return w.slice(0, -e.length);
  return w;
}
const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
// --- Подсказки -----------------------------------------------------------------
// Вместо title: системная подсказка WebKit не берет шрифт и цвета окна и ждет
// около секунды. Одна подсказка на окно и делегирование на document: строку
// источников и список в панели перерисовывает каждый ввод, подписка на каждый
// элемент терялась бы. Текст — из data-tip (имя), data-tip-b (пояснение),
// data-tip-k (клавиша), data-tip-bad (беда, красным). В настройках
// при фокусе поля учитываем и подсказку на оборачивающей подписи. Блок стоит до
// отрисовки, которая зовет dropStaleTip.
const mkTip = (title, body) => ` data-tip="${esc(title)}" data-tip-b="${esc(body)}"`;
const tip = Object.assign(document.createElement("div"), { id: "tip", className: "tip", hidden: true });
tip.setAttribute("role", "tooltip");
document.body.append(tip);
let tipFor = null, tipFocusFor = null, tipDescriptionFor = null, tipTimer = 0;
function showTip(el, control = el) {
  const d = el.dataset;
  // Native dialogs are above the document layer, including its fixed tooltip.
  const layer = el.closest("dialog[open]") || document.body;
  if (tip.parentElement !== layer) layer.append(tip);
  // --c у чипа и строки источника — его цвет; computed отдает уже готовый цвет.
  const c = "tipBad" in d ? "var(--z-bad)" : getComputedStyle(el).getPropertyValue("--c").trim() || "var(--z-accent)";
  tip.style.setProperty("--c", c);
  tip.innerHTML = `<span class="tip-t">${esc(d.tip)}${d.tipK ? `<kbd>${esc(d.tipK)}</kbd>` : ""}</span>${d.tipB ? `<span class="tip-b">${esc(d.tipB)}</span>` : ""}`;
  // Мерить в левом верхнем углу: с прежним left у правого края ширина
  // сжалась бы, и высота вышла бы больше настоящей.
  tip.style.left = tip.style.top = "0px";
  tip.hidden = false;
  // Под элементом, а у нижнего края окна — над ним; по ширине не за край.
  const r = el.getBoundingClientRect(), t = tip.getBoundingClientRect();
  tip.style.left = Math.max(8, Math.min(r.left, innerWidth - t.width - 8)) + "px";
  tip.style.top = (r.bottom + 8 + t.height <= innerHeight - 8 ? r.bottom + 8 : Math.max(8, r.top - 8 - t.height)) + "px";
  // Скрытый от VoiceOver элемент (ручка перетаскивания) описанием не снабжаем.
  if (!control.closest('[aria-hidden="true"]')) {
    const existing = control.getAttribute("aria-describedby");
    control.setAttribute("aria-describedby", existing ? `${existing} tip` : "tip");
    tipDescriptionFor = control;
  }
  tip.classList.remove("enter");
  void tip.offsetWidth; // перезапуск появления при переходе с одной подсказки на другую
  tip.classList.add("enter");
}
function hideTip() {
  clearTimeout(tipTimer);
  if (tipDescriptionFor) {
    const remaining = (tipDescriptionFor.getAttribute("aria-describedby") || "").split(/\s+/).filter(id => id && id !== "tip").join(" ");
    if (remaining) tipDescriptionFor.setAttribute("aria-describedby", remaining);
    else tipDescriptionFor.removeAttribute("aria-describedby");
    tipDescriptionFor = null;
  }
  tipFor = null;
  tipFocusFor = null;
  tip.hidden = true;
}
// Перерисовка строки источников или панели заменила элемент под подсказкой:
// числа в ней устарели, а якоря больше нет.
const dropStaleTip = () => { if (tipFor && !tipFor.isConnected) hideTip(); };
document.addEventListener("mouseover", (e) => {
  const el = e.target.closest("[data-tip]");
  if (el === tipFor) return; // движение по детям того же элемента не сбрасывает задержку
  hideTip();
  if (!el) return;
  tipFor = el;
  tipTimer = setTimeout(() => el.isConnected && showTip(el), 400);
});
document.documentElement.addEventListener("mouseleave", hideTip);
// Touch browsers can synthesize mousedown after focus, hiding the first hint.
function showAdsTip(event) {
  const el = event.target.closest("#ads-scenario [data-tip], #ads-result th[data-tip]");
  if (!el || (tipFor === el && !tip.hidden)) return;
  hideTip();
  tipFor = el;
  showTip(el);
}
document.addEventListener("focusin", showAdsTip);
document.addEventListener("click", showAdsTip);
const settingsTipScope = ":is(#settings, #update-dlg, #ci-profiles, #model-confirm, #task-guide, #file-actions)";
document.addEventListener("focusin", e => {
  const control = e.target;
  const anchor = control.matches(`${settingsTipScope} :focus-visible`) ? control.closest(`${settingsTipScope} [data-tip]`) : null;
  if (!anchor && !control.matches('#chat-model [data-tip]:focus-visible, #chat-ask [data-tip]:focus-visible, #chat-log .msg-reasoning [data-tip]:focus-visible, #chat-log .chat-cost summary:focus-visible, #chat-modes [data-tip]:focus-visible, #ci-form [data-tip]:focus-visible, .st-spend-summary:focus-visible, [data-sh-crop]:focus-visible, #stats-view [data-tip]:focus-visible, #help-view [data-tip]:focus-visible, #mk-mps-crumbs [data-tip]:focus-visible')) return;
  hideTip();
  const el = anchor || control;
  tipFor = el;
  tipFocusFor = control;
  tipTimer = setTimeout(() => { if (el.isConnected && document.activeElement === control) showTip(el, control); }, 400);
});
document.addEventListener("focusout", e => { if (e.target === tipFocusFor || e.target === tipDescriptionFor) hideTip(); });
document.addEventListener("close", e => { if (e.target === tip.parentElement) hideTip(); }, true);
// Клик, клавиша, прокрутка и смена размера прячут: после них строка могла
// перерисоваться или уехать, а место подсказки считается один раз.
for (const ev of ["mousedown", "keydown", "wheel"]) document.addEventListener(ev, hideTip, true);
document.addEventListener("scroll", () => {
  // Tab scrolls the focused control into view before its delayed tip appears.
  if (tip.hidden && tipFocusFor === document.activeElement) return;
  hideTip();
}, true);
addEventListener("resize", hideTip);

const reEsc = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
// hits — слова записи, что нашел движок (match): подсвечиваются целиком, по
// границе слова. Граница проверяется кодом, а не lookbehind в регулярке: его
// WebKit понимает только с Safari 16.4, а на первых версиях macOS 13 был Safari 16.0.
// Сопоставление идет по сырому тексту, экранируются куски: по уже
// экранированному тексту короткое слово находилось бы внутри «&lt;».
const isWordChar = (c) => !!c && /[\p{L}\p{N}]/u.test(c);
function highlighter(q, hits = []) {
  const stems = q.toLowerCase().replace(/ё/g, "е").split(/[^\p{L}\p{N}]+/u).filter((w) => [...w].length >= 2).map(stem);
  const stemRe = stems.length ? new RegExp(`(?:${stems.map((w) => `${reEsc(w)}[\\p{L}\\p{N}]*`).join("|")})`, "giu") : null;
  const words = [...new Set(hits.filter(Boolean).map((h) => h.toLowerCase()))];
  if (!stemRe && !words.length) return esc;
  return (text) => {
    const spans = [];
    if (stemRe) for (const m of text.matchAll(stemRe)) if (m[0]) spans.push([m.index, m.index + m[0].length]);
    const low = text.toLowerCase();
    if (low.length === text.length) {
      for (const w of words) {
        for (let at = low.indexOf(w); at >= 0; at = low.indexOf(w, at + 1)) {
          const end = at + w.length;
          if (!isWordChar(text[at - 1]) && !isWordChar(text[end])) spans.push([at, end]);
        }
      }
    }
    spans.sort((a, b) => a[0] - b[0] || b[1] - a[1]);
    let out = "", last = 0;
    for (const [from, to] of spans) {
      if (to <= last) continue; // вложено в уже подсвеченное
      const start = Math.max(from, last);
      out += esc(text.slice(last, start)) + `<mark>${esc(text.slice(start, to))}</mark>`;
      last = to;
    }
    return out + esc(text.slice(last));
  };
}
// Подсветка по набору слов движка — одна на запрос: у строк выдачи наборы
// повторяются, и разбор не собирается заново на каждую строку.
const hlCache = new Map();
function hlFor(hits) {
  const key = state.q + "\u0000" + hits.join("\u0000");
  if (!hlCache.has(key)) hlCache.set(key, highlighter(state.q, hits));
  return hlCache.get(key);
}

// --- Признак находки -----------------------------------------------------------
// Движок говорит, где и как совпало каждое слово (match). Буквальное совпадение
// в заголовке или описании видно подсветкой; все остальное — поле не на виду
// (автор, тег, категория, номер) или способ не буквальный — называется словами.
const FIELD = { title: "заголовок", description: "описание", category: "категория", tag: "тег", author: "автор", id: "номер" };
const FIELD_WITH = { title: "с заголовком", description: "с описанием", category: "с категорией", tag: "с тегом", author: "с автором", id: "с номером" };
const HOW = { exact: "", synonym: "синоним", translit: "транслит", typo: "опечатка" };
const HOW_LONG = { exact: "", synonym: "по синониму", translit: "через транслитерацию", typo: "несмотря на опечатку" };
const VISIBLE = new Set(["title", "description"]);
const worth = (m) => FIELD[m.field] && HOW[m.how] !== undefined && !(VISIBLE.has(m.field) && m.how === "exact");
// Подсветка по признаку — только там, где совпало: в заголовке и описании —
// небуквальные совпадения этих же полей (буквальные и так ловит подсветка
// запроса), в мета-строке превью — автор и категория. Номер и тег не
// подсвечиваются нигде: их называет строка «совпало».
const hitsWhere = (e, fields, how) => (e.match || []).filter((m) => fields.has(m.field) && how(m.how)).map((m) => m.hit).filter(Boolean);
// В заголовке и описании подсвечиваются все совпадения этих полей, и
// буквальные тоже: разбор запроса в окне не повторяет нормы движка (е и е,
// запрос из одной буквы), и «Ежик» по «еж» иначе остался бы без подсветки.
const rowHits = (e) => hitsWhere(e, VISIBLE, (h) => HOW[h] !== undefined);
const metaHits = (e) => hitsWhere(e, new Set(["author", "category"]), (h) => HOW[h] !== undefined);
function whyLine(e) {
  const items = (e.match || []).filter(worth);
  if (!items.length) return "";
  const mk = (t) => `<mark>${esc(t)}</mark>`;
  return `<div class="hit-why"><span class="why-lbl">совпало:</span> ${items.map((m) => [
    FIELD[m.field],
    m.how === "exact" ? mk(m.hit) : `${esc(m.word)} → ${mk(m.hit)}`,
    HOW[m.how],
  ].filter(Boolean).join(" · ")).join("; ")}</div>`;
}
function whySentence(e) {
  const items = (e.match || []).filter(worth);
  return items.map((m) => `<div class="doc-why">«${esc(m.word)}» совпало ${FIELD_WITH[m.field]}${HOW_LONG[m.how] ? " " + HOW_LONG[m.how] : ""}: <mark>${esc(m.hit)}</mark></div>`).join("");
}

// --- Индексация при запуске ----------------------------------------------------
async function waitForIndex() {
  const screen = $("#indexing");
  let shown = false;
  for (;;) {
    const r = await fileSearchResponse("/api/files/search?q=kb&limit=1");
    if (r.status === 200) {
      if (shown) await countUp($("#indexing-count"), r.body.indexed);
      if (shown) { screen.classList.add("leave"); setTimeout(() => (screen.hidden = true), 500); }
      setIndexed(r.body.indexed, r.body.skipped);
      return;
    }
    if (r.status === 500) {
      // Сбой файлового индекса не закрывает поиск по каталогу и серверам.
      setIndexed(0, 0, null, r.message || "причина неизвестна");
    }
    if (!r.building) { screen.hidden = true; return; }
    if (!shown) { screen.hidden = false; shown = true; }
    await sleep(350);
  }
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
function countUp(el, to) {
  // Число известно только по окончании сборки — его и показываем, а не
  // выдуманный прогресс по ходу.
  return new Promise((done) => {
    const t0 = performance.now(), dur = 700;
    const tick = (t) => {
      const k = Math.min(1, (t - t0) / dur), e = 1 - Math.pow(1 - k, 4);
      el.textContent = Math.round(to * e).toLocaleString("ru-RU");
      k < 1 ? requestAnimationFrame(tick) : setTimeout(done, 350);
    };
    requestAnimationFrame(tick);
  });
}
// skipped — сколько файлов не прочитано: в браузере (без окна) это весь счет
// проблем, в окне счет берется из Problems — там и серверы, и каталог.
// err — пересборка не удалась: строка называет причину, а кнопка проблем
// остается (ревью #457: прежде ошибка стирала ее вместе с красной точкой).
function setIndexed(n, skipped, rec, err) {
  state.indexed = { n, skipped, rec, err };
  const el = $("#indexed");
  el.textContent = "";
  // Счет файлов — своим элементом: в тесной шапке он прячется первым (fitBar), проблемы — никогда.
  el.append(Object.assign(document.createElement("span"), { className: "idx-n", textContent: err ? `пересборка не удалась: ${err}` : `${n.toLocaleString("ru-RU")} ${plural(n, "файл", "файла", "файлов")}` +
    (rec ? ` · распознавание ${rec.done.toLocaleString("ru-RU")} из ${rec.total.toLocaleString("ru-RU")}` : "") }));
  // «N проблем» — кнопка «подробнее»: что не так у источников, почему и что
  // сделать (панель справа, #456).
  const total = state.problems ? state.problems.total : skipped;
  // Уровень — цвет точки статуса при наведении (CSS): красная — ошибка,
  // оранжевая — предупреждение, синяя — уведомление.
  el.parentElement.dataset.level = state.problems ? state.problems.level || "" : skipped ? "error" : "";
  const dot = $("#settings-dot"); // точка у раздела «Проблемы» в настройках
  dot.hidden = !total;
  dot.dataset.level = el.parentElement.dataset.level;
  if (!$("#chat-view").hidden) renderChatSources(); // точка ошибки у плашки источника
  if (total) {
    const b = document.createElement("button");
    b.className = "problems-link";
    b.textContent = `${fmt(total)} ${plural(total, "проблема", "проблемы", "проблем")}`;
    b.dataset.tip = "Проблемы";
    b.dataset.tipB = "Что не так у источников: серверы, каталог, папки и файлы. Нажмите — почему и что сделать";
    b.onclick = () => openSettings("problems");
    el.append(Object.assign(document.createElement("span"), { className: "idx-sep", textContent: " · " }), b);
  }
  fitBar();
  el.parentElement.dataset.tip = "Индекс файлов";
  el.parentElement.dataset.tipB = "Файлы ваших папок, по которым идет поиск" + (skipped ? `; ${skipped} прочитать не удалось` : "");
}

// Счет растет и после первой сборки: окно пересобирается по таймеру и
// распознает PDF и картинки в фоне. Опрос часто, пока что-то идет, и раз в
// 30 с в покое; спрятанное окно не опрашивается (ревью #381: 28 тыс. вызовов
// в сутки у приложения, которое весь день в меню-баре). Ошибка пересборки
// показывается, а не замораживает строку.
let indexPollTimer = null;
let pendingSourceSearch = null;
function scheduleIndexPoll(delay) {
  clearTimeout(indexPollTimer);
  indexPollTimer = setTimeout(pollIndex, delay);
}
async function pollIndex() {
  indexPollTimer = null;
  let next = 30000;
  const pending = pendingSourceSearch;
  if (native() && !document.hidden && (!settingsOpen() || pending)) {
    const st = await native().IndexStatus().catch(() => null);
    if (st && (st.error || !st.building)) {
      await refreshProblems();
      setIndexed(st.indexed, st.skipped, st.recognizing, st.error);
      if (firstFolder.phase === "recognizing") await updateFirstFolderAfterExtraction(st);
      if (pending && pending === pendingSourceSearch && (st.error || !st.extracting)) {
        pendingSourceSearch = null;
        if (!st.error && state.q && $("#q").value.trim() === state.q) search(state.q);
      }
    }
    if (pendingSourceSearch || firstFolder.phase === "recognizing" ||
        st && (st.building || st.extracting || st.recognizing)) next = 3000;
  }
  scheduleIndexPoll(next);
}
if (native()) scheduleIndexPoll(3000);
let confirmedTabs = [];
let tabLoad = native() ? "loading" : "unavailable";
if (native()) Promise.resolve().then(() => native().Tabs()).then(t => {
  state.tabs = confirmedTabs = t || [];
  tabLoad = "ready";
  refreshTabs();
}, () => { tabLoad = "failed"; }).then(() => {
  if (settingsOpen()) renderTabSettings();
});

// --- Поиск ---------------------------------------------------------------------
let timer;
let inflight; // запросы прошлой буквы: отменяются, и Go перестает ждать серверы
$("#q").addEventListener("input", (e) => {
  clearTimeout(timer);
  const q = e.target.value.trim();
  // Ответ прежнего запроса может прийти до истечения задержки ввода.
  if (q !== state.q) {
    inflight?.abort();
    state.seq++;
  }
  timer = setTimeout(() => search(q), 110);
});
$("#search-retry").addEventListener("click", () => search($("#q").value.trim()));
$("#search-everywhere").addEventListener("click", () => { state.filter = null; pickTab("all"); });

async function search(q) {
  clearTimeout(timer);
  const changed = q !== state.q;
  if (changed) {
    state.filter = null;
    state.kb = [];
    state.files = [];
    state.sources = [];
    state.dupes = 0;
    state.searchOutcome = null;
    state.sel = 0;
    hlCache.clear();
    previewSeq++;
    showEmpty();
  }
  state.q = q;
  inflight?.abort();
  inflight = new AbortController();
  const signal = inflight.signal;
  const seq = ++state.seq;
  $("#branch-label").textContent = q ? `find «${q.length > 40 ? q.slice(0, 40) + "…" : q}»` : "поиск";
  $("#app").classList.toggle("busy", Boolean(q));
  render();
  if (!q) return;

  const enc = encodeURIComponent(q);
  const [kb, files] = await Promise.all([searchSources(enc, signal), searchFiles(enc, signal)]);
  if (seq !== state.seq) return; // пришел ответ на устаревший запрос
  $("#app").classList.remove("busy");
  state.searchOutcome = { catalog: kb.status, files: files.status };
  // Записей от источника не больше 40: Go склеивает дубли по всему найденному
  // и только потом режет, поэтому фильтр по нижнему источнику показывает его записи.
  state.kb = kb.hits.map((h) => ({ ...h.entry, _src: h.source }));
  state.sources = kb.sources;
  state.dupes = kb.dupes;
  if (state.filter && !kb.sources.some((s) => s.id === state.filter && !s.error)) state.filter = null;
  // Вложенных папок нет (checkNested), поэтому папка у файла одна.
  const roots = kb.sources.filter((x) => x.kind === "folder" && x.root);
  state.files = files.hits.map((f) => ({ ...f, _src: folderOf(f.path, roots) }));
  state.sel = 0;
  render();
}

async function fileSearchResponse(path, signal) {
  try {
    const r = await fetch(path, { signal });
    if (r.ok) return { status: r.status, body: await r.json() };
    const message = (r.status === 500 || r.status === 503) ? (await r.text()).trim() : "";
    // ponytail: HTTP-маршрут отдаёт текст ErrNotBuilt. Если формат ответа
    // изменится, состояние надо передавать стабильным кодом в API.
    return { status: r.status, message, building: r.status === 503 && message === "file index is still building" };
  } catch {
    return { status: 0 };
  }
}

async function searchFiles(enc, signal) {
  const r = await fileSearchResponse(`/api/files/search?q=${enc}&limit=60`, signal);
  if (Array.isArray(r.body?.hits)) return { status: "ok", hits: r.body.hits };
  if (r.building) return { status: "building", hits: [] };
  return { status: r.status === 404 && !native() ? "unsupported" : "unavailable", hits: [] };
}

// folderOf returns the id of the folder source that holds path, "" if none.
// ponytail: граница папки повторяет countUnder из Go. Потолок: правка одной
// стороны разведет «показано» и «найдено». Путь: id источника в ответе окна.
function folderOf(path, roots) {
  const normalize = IS_WIN ? (value) => value.replaceAll("\\", "/") : (value) => value;
  const file = normalize(path);
  const r = roots.find((x) => {
    const root = normalize(x.root);
    return file === root || file.startsWith(root.replace(/\/$/, "") + "/");
  });
  return r ? r.id : "";
}

// Общая выдача источников живет в окне (/api/sources/search). Простой kbengine
// serve в браузере ее не знает — тогда поиск по его каталогу, без строки источников.
async function searchSources(enc, signal) {
  const r = await api(`/api/sources/search?q=${enc}`, signal).catch(() => ({ status: 0 }));
  if (Array.isArray(r.body?.hits) && Array.isArray(r.body.sources)) {
    return { status: "ok", hits: r.body.hits, sources: r.body.sources, dupes: r.body.dupes || 0 };
  }
  if (r.status === 404 && !native()) {
    const old = await api(`/api/search?q=${enc}`, signal).catch(() => ({ body: null }));
    if (Array.isArray(old.body)) {
      return { status: "ok", hits: old.body.map((entry) => ({ source: "", entry })), sources: [], dupes: 0 };
    }
  }
  return { status: "unavailable", hits: [], sources: [], dupes: 0 };
}

// --- Вкладки -------------------------------------------------------------------
// «Все» всегда первая; остальные — из настроек окна (config.json, tabs):
// вкладка по типу (kb — записи базы, doc/code/image — файлы) или по источнику
// (его записи и файлы). Без настройки — DEFAULT_TABS, тот же набор, что
// desktopconfig.DefaultTabs.
const DEFAULT_TABS = [
  { name: "База знаний", kind: "type", value: "kb" },
  { name: "Документы", kind: "type", value: "doc" },
  { name: "Код", kind: "type", value: "code" },
  { name: "Картинки", kind: "type", value: "image" },
  { name: "Артефакты", kind: "view", value: "artifacts" },
];
const TYPE_TIP = {
  kb: "Записи каталога и kb-серверов",
  doc: "Найденные файлы папок с текстом: заметки, PDF, Word, HTML, таблицы",
  code: "Найденные файлы папок с исходным кодом и настройками",
  image: "Найденные картинки папок: текст на них распознается",
};
const TYPE_NAME = { kb: "база", doc: "док", code: "код", image: "картинки" };
// Экраны окна среди вкладок поиска (desktopconfig.TabView): двигаются и убираются,
// как вкладки по типу (решение владельца 13.11). Одно описание на экран (ревью #596).
const SCREEN_TABS = {
  artifacts: { short: "артефакты", tip: "Документы из папок и их версии: у каждой написано, что в нее добавили", title: "#art-title" },
};
state.tabs = DEFAULT_TABS;
// Ключ вкладки — вид и значение (desktopconfig.Tab.Key), а не номер: после
// удаления или перестановки активной иначе стала бы соседняя. Вкладку
// неизвестного вида (ее записала новая сборка) окно хранит, но не показывает.
// Исключение — экран: его ключ голое имя («artifacts»), как до 13.11, на нем
// держится весь код экрана; Go пишет view:artifacts только в config.json.
// Имена экранов не совпадают с all, search и module:* — их набор закрыт (tabViews).
const tabKey = (t) => (t.kind === "view" ? t.value : t.kind + ":" + t.value);
const visibleTab = (t) => (t.kind === "type" && TYPE_NAME[t.value] !== undefined) || (t.kind === "view" && SCREEN_TABS[t.value] !== undefined) || t.kind === "source";
const kbItem = (e) => ({ type: "kb", e });
const fileItem = (f) => ({ type: "file", f });
const tabItems = (t, kb, files) =>
  t.kind === "view" ? [] // экран, а не выдача
  : t.kind === "type"
    ? t.value === "kb" ? kb.map(kbItem) : files.filter((f) => f.kind === t.value).map(fileItem)
    : [...kb.filter((e) => e._src === t.value).map(kbItem), ...files.filter((f) => f._src === t.value).map(fileItem)];
// Модули окна (#435): вкладка модуля — после вкладок поиска, ключ module:<id>.
// Сборка знает только эти; модуль новой сборки в config.json вкладки не дает.
const MODULES = {
  chat: { name: "Чат", what: "вопросы к своим документам — ответ со ссылками на записи и файлы", view: "chat",
    icon: '<path d="M4 6.5A2.5 2.5 0 0 1 6.5 4h11A2.5 2.5 0 0 1 20 6.5v7a2.5 2.5 0 0 1-2.5 2.5H10l-4.5 4v-4H6.5A2.5 2.5 0 0 1 4 13.5z"/>' },
  finances: { name: "Финансы", what: "расходы, доходы и отчеты", src: "/app/?tab=finances", // сразу раздел финансов, а не главная витрины
    icon: '<circle cx="12" cy="12" r="8"/><path d="M10 16.5V7.5h3a2.5 2.5 0 0 1 0 5H8.5M8.5 14.5h5"/>' },
  stats: { name: "Статистика", what: "токены на вход и на выход, вызовы модели, ошибки — по дням, назначениям и моделям", view: "stats",
    icon: '<path d="M4 20h16M7 16.5V12M12 16.5V6.5M17 16.5V9.5"/>' },
  access: { name: "Доступы", what: "доступы к продуктам: карточки видны, пароль — только по Touch ID", view: "access",
    icon: '<rect x="5" y="10.5" width="14" height="9.5" rx="1.5"/><path d="M8 10.5V7.5a4 4 0 0 1 8 0v3"/>' },
  memory: { name: "Память", what: "правила и факты для агентов: горячий слой с потолком, холодный, журнал и очередь на одобрение", view: "memory",
    icon: '<path d="M12 5a3 3 0 1 0-5.997.125 4 4 0 0 0-2.526 5.77 4 4 0 0 0 .556 6.588A4 4 0 1 0 12 18Z"/><path d="M12 5a3 3 0 1 1 5.997.125 4 4 0 0 1 2.526 5.77 4 4 0 0 1-.556 6.588A4 4 0 1 1 12 18Z"/><path d="M15 13a4.5 4.5 0 0 1-3-4 4.5 4.5 0 0 1-3 4M17.6 6.5a3 3 0 0 0 .4-1.4M6 5.1a3 3 0 0 0 .4 1.4M3.5 10.9a4 4 0 0 1 .6-.4M19.9 10.5a4 4 0 0 1 .6.4M6 18a4 4 0 0 1-2-.5M20 17.5a4 4 0 0 1-2 .5"/>' },
  browser: { name: "Браузер", what: "обычный браузер этого Mac во вкладке: страницу смотрите и кликаете вы; включается кнопкой над страницей (из терминала — kbengine browser serve)", src: "/browser/",
    icon: '<circle cx="12" cy="12" r="8"/><path d="M4 12h16M12 4c2.5 2.3 3.7 5 3.7 8s-1.2 5.7-3.7 8c-2.5-2.3-3.7-5-3.7-8S9.5 6.3 12 4Z"/>' },
  markets: { name: "Маркеты", what: "ниши Wildberries и Ozon из выгрузки сервиса аналитики: продажи, выручка, продавцы, рост", view: "markets",
    // Тележка, а не сумка: сумка в 16 px читалась как мусорная корзина (замечание владельца 13.11).
    icon: '<path d="M3.5 4.5h2.2l2.1 10.3a1.5 1.5 0 0 0 1.5 1.2h8.1a1.5 1.5 0 0 0 1.5-1.1l1.6-6.4H6.6"/><circle cx="9.8" cy="19.6" r="1.3"/><circle cx="16.6" cy="19.6" r="1.3"/>' },
  help: { name: "Справка", what: "команды движка и клавиши окна — поиск по задаче, копирование в один клик", view: "help",
    icon: '<circle cx="12" cy="12" r="8"/><path d="M9.6 9.6a2.5 2.5 0 1 1 3.4 2.3c-.6.3-1 .8-1 1.5v.6M12 16.8v.2"/>' },
};
// Значок модуля без своего (новая сборка добавила модуль, а значок забыли) — квадрат, а не пустое место.
const MODULE_ICON = '<rect x="5" y="5" width="14" height="14" rx="2"/>';
const SEARCH_ICON = '<circle cx="10.5" cy="10.5" r="6"/><path d="m15 15 5 5"/>';
state.modules = [];
state.mm = { data: null, alert: "", sel: "health", busy: false, confirm: "", hv: { view: "pulse", day: null, rule: null, jf: "all" } }; // экран «Память»
const moduleKeys = () => state.modules.filter((m) => m.enabled && MODULES[m.id]).map((m) => "module:" + m.id);
const moduleOf = (key) => (key.startsWith("module:") ? key.slice("module:".length) : null);
const tabKeys = () => ["all", ...state.tabs.filter(visibleTab).map(tabKey), ...moduleKeys()];
function itemsOf(key, kb, files) {
  // «Все» — объединение вкладок: все записи базы и все файлы, число равно сумме
  // (решение владельца 06.11; до того база резалась до 5 и «Все» показывало
  // меньше «Базы знаний»).
  if (key === "all") return [...kb.map(kbItem), ...files.map(fileItem)];
  const t = state.tabs.find((x) => tabKey(x) === key);
  return t ? tabItems(t, kb, files) : [];
}
const sourceOf = (t) => state.known.find((x) => x.id === t.value);
function tabTip(t) {
  if (t.kind === "type") return TYPE_TIP[t.value] || "";
  if (t.kind === "view") return SCREEN_TABS[t.value]?.tip || "";
  const s = sourceOf(t);
  return s ? `Записи и файлы источника ${label(s)}` : "Источника больше нет в списке — вкладка пуста";
}
// Полоса вкладок строится заново при смене набора; подчеркивание остается.
// Полоса и выдача заново: набор вкладок или список источников сменился.
let navigationVersion = 0;
function setCurrentTab(key) {
  ++navigationVersion;
  state.tab = key;
}
function refreshTabs() { renderTabs(); render(); }
// Шапка (решение владельца 07.11, прототип outputs/2026-11-07_dvk-header-variants.html):
// по умолчанию вариант 1 — наверху Поиск и модули со значками, вкладки поиска
// чипами под строкой поиска. Остальные четыре варианта, вид подписей и градиент
// подчеркивания выбираются в «Оформление → Шапка» (accents.look). Кнопка «Поиск»
// ведет на последнюю вкладку поиска, а не на «Все».
const HDR_MODES = [
  ["rows", "Два ряда", "модули сверху, вкладки поиска чипами под строкой"],
  ["icons", "Модули значками справа", "вкладки поиска текстом, модули значками у правого края"],
  ["more", "Меню «еще»", "все в одну строку, что не влезло — в «еще ▾»"],
  ["side", "Боковая панель", "модули в полосе слева, шапка — поиску"],
  ["switch", "Переключатель в начале", "кнопка раздела открывает сетку модулей, ⌘1…⌘9"],
];
const HDR_LABELS = [["both", "текст и значок"], ["icon", "только значок"], ["text", "только текст"]];
const HDR_INKS = [["cool", "Холодный"], ["spectrum", "Спектр DVK"], ["gold", "Золото"], ["ice", "Лед"], ["dusk", "Закат"], ["mono", "Без цвета"]];
const hdrLook = () => {
  const l = (state.accents && state.accents.look) || {};
  const pick = (list, k, d) => (list.some(([v]) => v === l[k]) ? l[k] : d);
  return { mode: pick(HDR_MODES, "header-mode", "rows"), labels: pick(HDR_LABELS, "header-labels", "both"), ink: pick(HDR_INKS, "header-ink", "cool") };
};
// navOrder — то, что ⌘1…⌘9 выбирают в любом виде шапки: Поиск, потом модули.
const navOrder = () => ["search", ...moduleKeys()];
state.searchTab = "all";
const closeHdrPop = () => {
  document.querySelectorAll(".hdr-pop").forEach((p) => (p.hidden = true));
  document.querySelectorAll(".hdr-more-btn, .hdr-switch-btn").forEach((b) => b.setAttribute("aria-expanded", "false"));
};
function renderTabs() {
  // Переименованный экран — тем же именем и в заголовке экрана (ревью #596).
  for (const [v, d] of Object.entries(SCREEN_TABS)) {
    const t = state.tabs.find((x) => x.kind === "view" && x.value === v), h = $(d.title);
    if (h) h.textContent = t ? t.name : DEFAULT_TABS.find((x) => x.kind === "view" && x.value === v).name;
  }
  const nav = $("#tabs"), ink = nav.querySelector(".tab-ink"), chips = $("#chips"), bar = $(".bar"), L = hdrLook();
  nav.querySelectorAll(":scope > :not(.tab-ink)").forEach((x) => x.remove());
  bar.querySelectorAll(".hdr-more").forEach((x) => x.remove());
  chips.textContent = "";
  $("#app").dataset.hdr = L.mode;
  bar.dataset.lbl = L.labels;
  document.body.dataset.ink = L.ink;
  if (!tabKeys().includes(state.tab)) setCurrentTab("all");
  if (!tabKeys().includes(state.searchTab) || moduleOf(state.searchTab)) state.searchTab = "all";
  const btn = (key, name, tip, icon) => {
    const b = document.createElement("button");
    b.dataset.tab = key;
    b.dataset.tip = name;
    b.dataset.tipB = tip;
    const n = navOrder().indexOf(key) + 1;
    if (n > 0 && n <= 9) b.dataset.tipK = "⌘ " + n;
    if (icon) b.setAttribute("aria-label", name); // у вкладки поиска имя — подпись с числом найденного
    b.innerHTML = `${icon ? `<svg viewBox="0 0 24 24" aria-hidden="true">${icon}</svg>` : ""}<span class="lbl">${esc(name)}</span>`;
    if (key === "module:memory") b.insertAdjacentHTML("beforeend", mmDot());
    return b;
  };
  // Вкладка поиска: с числом найденного (его пишет render()).
  const stab = (key, name, tip) => {
    const b = btn(key, name, tip);
    b.dataset.stab = "";
    b.append(" ", document.createElement("i"));
    return b;
  };
  const searchTabs = () => [stab("all", "Все", "Записи базы и найденные файлы папок — все вкладки вместе"),
    // Экран («Артефакты») — без числа найденного: он ищет сам.
    ...state.tabs.filter(visibleTab).map((t) => (t.kind === "view" ? btn : stab)(tabKey(t), t.name, tabTip(t)))];
  const searchBtn = () => btn("search", "Поиск", "Записи базы и файлы ваших папок; вкладки — под строкой поиска", SEARCH_ICON);
  const mods = () => moduleKeys().map((k) => { const m = MODULES[moduleOf(k)]; return btn(k, m.name, m.what, m.icon || MODULE_ICON); });
  const put = (...xs) => xs.forEach((x) => nav.insertBefore(x, ink));
  if (L.mode === "icons") {
    put(...searchTabs());
    const group = Object.assign(document.createElement("span"), { className: "hdr-mods" });
    group.append(...mods());
    put(group);
  } else if (L.mode === "more") {
    put(...searchTabs(), ...mods());
  } else if (L.mode === "switch") {
    const cur = moduleOf(state.tab) ? MODULES[moduleOf(state.tab)] : null;
    const sw = document.createElement("span");
    sw.className = "hdr-switch";
    sw.innerHTML = `<button type="button" class="hdr-switch-btn" aria-haspopup="true" aria-expanded="false" data-tip="Разделы" data-tip-b="Поиск и модули · ⌘1…⌘9"><svg viewBox="0 0 24 24" aria-hidden="true">${cur ? cur.icon || MODULE_ICON : SEARCH_ICON}</svg><span class="nm">${esc(cur ? cur.name : "Поиск")}</span><span class="car">▾</span>${mmDot()}</button><div class="hdr-pop hdr-grid" hidden></div>`;
    sw.querySelector(".hdr-grid").append(...[searchBtn(), ...mods()].map((b, i) => {
      if (i < 9) b.append(Object.assign(document.createElement("kbd"), { textContent: "⌘" + (i + 1) }));
      return b;
    }));
    put(sw);
    if (!cur) put(...searchTabs());
    nav.dataset.sec = moduleOf(state.tab) || "search";
  } else {
    // rows и side: Поиск и модули — кнопками, вкладки поиска — чипами.
    put(searchBtn(), ...mods());
    chips.append(...searchTabs());
  }
  // «еще ▾» есть в любом виде: в «Меню еще» туда уходит все, что не влезло, в
  // остальных — текстовые вкладки, когда даже значки не помогли (прокрутки нет).
  const more = Object.assign(document.createElement("div"), { className: "cell hdr-more", hidden: true });
  more.innerHTML = `<button type="button" class="hdr-more-btn" aria-expanded="false" aria-haspopup="true"></button><div class="hdr-pop" hidden></div>`;
  nav.after(more);
  fitBar();
}
const pickTab = (key) => {
  closeHdrPop();
  setCurrentTab(key === "search" ? state.searchTab : key);
  state.sel = 0;
  render();
};
$(".bar").addEventListener("click", (e) => {
  const opener = e.target.closest(".hdr-more-btn, .hdr-switch-btn");
  if (opener) {
    const pop = opener.nextElementSibling, open = pop.hidden, r = opener.getBoundingClientRect();
    closeHdrPop();
    pop.hidden = !open;
    // Окошко фиксированное (полоса вкладок обрезает свое содержимое) — место ему задается от кнопки.
    pop.style.top = r.bottom + 6 + "px";
    pop.style.left = Math.max(8, Math.min(r.left, innerWidth - pop.offsetWidth - 8)) + "px";
    opener.setAttribute("aria-expanded", String(open));
    return;
  }
  const b = e.target.closest("button[data-tab]");
  if (b) pickTab(b.dataset.tab);
});
$("#chips").addEventListener("click", (e) => { const b = e.target.closest("button"); if (b) pickTab(b.dataset.tab); });
document.addEventListener("click", (e) => { if (!e.target.closest(".hdr-more, .hdr-switch")) closeHdrPop(); });
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && document.querySelector(".hdr-pop:not([hidden])")) { e.stopPropagation(); closeHdrPop(); } }, true);
// ⌘1 — Поиск, ⌘2… — модули по порядку (подсказка каждой кнопки их называет).
document.addEventListener("keydown", (e) => {
  if (!modKey(e) || e.altKey || otherMod(e) || !/^[1-9]$/.test(e.key) || settingsOpen()) return; // под открытыми настройками модуль не сменится незаметно
  const key = navOrder()[+e.key - 1];
  if (!key) return;
  e.preventDefault();
  pickTab(key);
});
function moveInk() {
  if (!moduleOf(state.tab)) state.searchTab = state.tab;
  const nav = $("#tabs"), ink = $(".tab-ink");
  // Раздел сменился не через pickTab (Tab по вкладкам, выключенный модуль) — у
  // «Переключателя» другое название и другой ряд вкладок.
  if (hdrLook().mode === "switch" && nav.dataset.sec !== (moduleOf(state.tab) || "search")) return renderTabs();
  const row = [...nav.querySelectorAll(":scope > button, .hdr-mods > button")];
  // Выбранная ушла в «еще» — строка пересчитывается, выбранная остается снаружи.
  if (row.some((x) => x.hidden && x.dataset.tab === state.tab)) return fitBar();
  // Подчеркнута кнопка строки (не копия в окошке): вкладка поиска, если она в строке, иначе Поиск или модуль.
  const sel = (k) => row.find((x) => x.dataset.tab === k && !x.hidden);
  const b = sel(state.tab) || (!moduleOf(state.tab) && sel("search"));
  document.querySelectorAll(".bar button[data-tab]").forEach((x) => x.classList.toggle("active", x.dataset.tab === state.tab || (x.dataset.tab === "search" && !moduleOf(state.tab))));
  document.querySelectorAll("#chips button").forEach((x) => x.classList.toggle("active", x.dataset.tab === state.tab));
  const more = $(".hdr-more-btn");
  if (more) more.classList.toggle("has", !!document.querySelector(`.hdr-more .hdr-pop button[data-tab="${state.tab}"]`));
  ink.hidden = !b || hdrLook().mode === "side";
  if (ink.hidden) return;
  ink.style.left = b.offsetLeft + "px";
  ink.style.width = b.offsetWidth + "px";
}
// Шапка не прокручивается никогда (решение владельца 07.11). Порядок сжатия: в
// «Двух рядах» — как только место справа от последней кнопки меньше отступа слева
// от первой, подписи у кнопок со значком прячутся; тесно и так — короче счет
// файлов, потом «источники» значком; «N проблем» видно всегда. «Только текст»
// уступает тому же правилу: тесно — значки возвращаются. Что не влезло и так —
// с конца уходит в «еще ▾»; выбранная кнопка остается в строке. В «Меню еще»
// подписи не прячутся: туда сразу уходит лишнее.
// ponytail: в «еще» уходят кнопки строки, но не кнопка «Переключателя» и не «Все»
// (первая кнопка). Замер 07.11 на 4 модулях: от MinWidth окна 760 px и шире
// прокрутки нет ни в одном виде; на 480 px «Модули справа» и «Переключатель»
// вылезают. Модулей станет больше — поднять MinWidth по замеру или уводить в
// «еще» и первую вкладку.
function fitBar() {
  const BAR_STEPS = ["compact", "tight", "tighter"]; // внутри: setIndexed зовет fitBar раньше, чем дойдет до этой строки
  const bar = $(".bar"), nav = $("#tabs"), mode = hdrLook().mode, more = $(".hdr-more");
  // Открытое окошко «еще» не перестраивается под курсором (опрос индексации — каждые 3 с).
  if (document.querySelector(".hdr-more .hdr-pop:not([hidden])")) return moveInk();
  bar.classList.remove(...BAR_STEPS);
  const row = [...nav.querySelectorAll(":scope > button, .hdr-mods > button")];
  row.forEach((b) => (b.hidden = false));
  const group = nav.querySelector(".hdr-mods");
  const syncGroup = () => group && (group.hidden = !row.some((b) => b.parentElement === group && !b.hidden)); // пустая группа не держит разделитель
  syncGroup();
  if (more) more.hidden = true;
  if (mode !== "side" && row.length) {
    const box = () => nav.getBoundingClientRect();
    const scrolls = () => nav.scrollWidth > nav.clientWidth + 1;
    const spare = () => {
      const all = [...nav.querySelectorAll("button")].filter((b) => !b.closest(".hdr-pop") && !b.hidden);
      return box().right - Math.max(...all.map((b) => b.getBoundingClientRect().right)) >= all[0].getBoundingClientRect().left - box().left;
    };
    const fits = () => !scrolls() && (mode !== "rows" || spare());
    for (const step of mode === "more" ? BAR_STEPS.slice(1) : BAR_STEPS) {
      if (fits()) break;
      bar.classList.add(step);
    }
    if (more && scrolls()) {
      // Кнопка «еще» сама занимает место — мерить с ней и с самой длинной надписью.
      more.hidden = false;
      more.querySelector(".hdr-more-btn").textContent = `еще ${row.length} ▾`;
      const gone = [];
      for (let i = row.length - 1; i > 0 && scrolls(); i--) {
        if (row[i].dataset.tab === state.tab) continue;
        row[i].hidden = true;
        gone.unshift(row[i]);
        syncGroup();
      }
      more.querySelector(".hdr-more-btn").textContent = `еще ${gone.length} ▾`;
      const pop = more.querySelector(".hdr-pop");
      pop.innerHTML = `<small>не поместились</small>`;
      pop.append(...gone.map((b) => Object.assign(b.cloneNode(true), { hidden: false })));
      more.hidden = !gone.length;
    }
  }
  moveInk();
}
new ResizeObserver(() => fitBar()).observe($(".bar"));

// --- Отрисовка -----------------------------------------------------------------
// Отметки и сравнение «Артефактов» (#547, шаг 2): что выбрано на экране; сами
// заметки и значки хранит Go (version-marks.json рядом с config.json).
const verUI = { fams: [], pick: [], cmp: null, noteFor: "", noteDraft: null, painting: false, describe: "", busy: new Set(), drafts: {} }; // busy — версии, по которым модель пишет описание; drafts — ее готовые ответы, не открытые в поле // noteDraft — набранное в поле заметки, пока список перерисовывается
let verSeq = 0, verTimer = 0, verSeen = false, verFresh = false; // «Артефакты»: verSeen — вкладка уже была открыта в прошлой отрисовке; verFresh — вход ждет свежего обхода
function render() {
  // Фильтр источника оставляет только его записи: у базы знаний — записи,
  // у папки — ее файлы.
  const only = state.filter;
  const kb = only ? state.kb.filter((e) => e._src === only) : state.kb;
  const files = only ? state.files.filter((f) => f._src === only) : state.files;
  // Счетчик — длина того же списка, что покажет вкладка.
  document.querySelectorAll("[data-stab]").forEach((b) => (b.querySelector("i").textContent = state.q ? itemsOf(b.dataset.tab, kb, files).length : ""));
  moveInk();
  // «Артефакты» занимают место выдачи: строка поиска и вкладки остаются, запрос идет в них.
  const art = state.tab === "artifacts";
  $("#app").classList.toggle("art-open", art);
  $("#artifacts-view").hidden = !art;
  // Вне «Артефактов» (в том числе на вкладке-модуле) вход сюда снова будет первым,
  // а отложенная загрузка уже никому не нужна.
  if (!art) { verSeen = false; verFresh = false; clearTimeout(verTimer); }
  if (showModule(moduleOf(state.tab))) return;
  // Скрытый список выдачи не должен отвечать на стрелки и Enter.
  if (art) { state.items = []; renderArtifacts(); return; }

  // «Показано» у источника — сколько его записей в текущей вкладке до фильтра:
  // клик по одному источнику не обнуляет счет остальных.
  state.items = itemsOf(state.tab, kb, files);
  const shown = {};
  const unfiltered = state.filter ? itemsOf(state.tab, state.kb, state.files) : state.items;
  for (const it of unfiltered) {
    const src = it.type === "kb" ? it.e._src : it.f._src;
    if (src) shown[src] = (shown[src] || 0) + 1;
  }
  // Под фильтром у выбранного источника показано столько, сколько в списке.
  if (state.filter) shown[state.filter] = state.items.length;
  const hue = stripHues(); // один раз на отрисовку, а не на каждую строку
  renderStrip(shown, hue);
  $("#count").textContent = state.q ? `${state.items.length}` : "";
  const hiddenMatches = state.items.length < state.kb.length + state.files.length;
  const statusShown = renderSearchStatus(hiddenMatches);
  renderFirstFolder();
  const hl = highlighter(state.q);
  const list = $("#results");
  // Вкладка источника, убранного из списка, пуста всегда: «Ничего не нашлось»
  // звало бы менять запрос, а дело во вкладке (#433).
  const cur = state.tabs.find((t) => tabKey(t) === state.tab);
  if (cur && cur.kind === "source" && !sourceOf(cur)) {
    list.innerHTML = `<li class="nothing">Источника этой вкладки больше нет в списке.<br>Убрать вкладку — в настройках окна (шестеренка).</li>`;
    showEmpty();
    return;
  }
  if (state.q && !state.items.length) {
    list.innerHTML = statusShown ? "" : `<li class="nothing">Ничего не нашлось</li>`;
    previewSeq++;
    showEmpty();
    return;
  }
  list.innerHTML = state.items.map((it, i) => (it.type === "kb" ? kbRow(it.e, i, hl, hue) : fileRow(it.f, i, hl))).join("");
  if (state.items.length) select(state.sel);
}

// Строка статуса остаётся рядом с выдачей при смене вкладки или фильтра.
function renderSearchStatus(hiddenMatches) {
  const outcome = state.searchOutcome;
  const busy = $("#app").classList.contains("busy");
  const failures = [];
  let building = false;
  let title = "";
  let tone = "";
  if (outcome) {
    building = outcome.files === "building";
    for (const source of state.sources) {
      if (!source.error) continue;
      // ponytail: Sources[].Error пока содержит только текст. Для новых
      // состояний папок нужен код причины в ответе поиска.
      if (source.kind === "folder" && /^индекс файлов (пере)?собирается$/.test(source.error)) building = true;
      else failures.push(label(source));
    }
    if (outcome.catalog === "unavailable") failures.push("поиск по базе знаний");
    if (outcome.files === "unavailable") failures.push("поиск по файлам");
    if (failures.length) {
      const found = state.kb.length || state.files.length;
      const catalogChecked = outcome.catalog === "ok" && (
        state.sources.length === 0 || state.sources.some((s) => !s.error && (s.kind !== "folder" || outcome.files === "ok"))
      );
      const filesChecked = outcome.files === "ok" && outcome.catalog === "unavailable";
      const partial = found || catalogChecked || filesChecked;
      title = partial ? "Проверены не все источники" : "Не удалось выполнить поиск";
      tone = partial ? "warn" : "bad";
    }
  }
  const retry = Boolean(failures.length || building);
  const extracting = firstFolder.phase === "recognizing";
  const message = [
    busy ? "Идет поиск…" : title && title + ".",
    !busy && failures.length ? `Недоступно — ${[...new Set(failures)].join(", ")}.` : "",
    !busy && building ? "Индекс файлов собирается." : "",
    !busy && extracting ? "Обработка PDF и изображений продолжается в фоне." : "",
    hiddenMatches ? "Совпадения есть за пределами текущей вкладки или фильтра." : "",
  ].filter(Boolean).join(" ");
  const status = $("#search-status");
  status.dataset.tone = busy ? "progress" : tone || (building || extracting ? "progress" : "");
  const focused = document.activeElement;
  const text = $("#search-status-text");
  // Повторная отрисовка того же результата не повторяет объявление скринридера.
  if (text.textContent !== message) text.textContent = message;
  $("#search-retry").hidden = busy || !retry;
  $("#search-everywhere").hidden = !hiddenMatches;
  if (status.contains(focused) && focused.hidden) $("#q").focus();
  return Boolean(message);
}

// Строка журнала, как таблица на сайте: тип своим цветом (как роли «Я» и
// «Агент») · имя · когда, ниже строка совпадения.
// Подпись по настоящему типу: картинка не выдается за документ — вкладка
// «Документы» ее и не покажет.
const TYPE_LABEL = { kb: "база", doc: "док", code: "код", image: "img", other: "файл" };
function kbRow(e, i, hl, hue) {
  const hits = rowHits(e);
  // Свой разбор у строки с признаком: цена — микросекунды на строку выдачи,
  // зато подсвечено то, что нашел движок, а не догадка окна.
  if (hits.length) hl = hlFor(hits);
  const verdict = e.verdict ? `<span class="verdict ${e.verdict === "keep" ? "keep" : ""}">${esc(e.verdict)}</span>` : "";
  // Метка источника — только когда их больше одного: одна и та же подпись у
  // каждой строки ничего не говорит.
  const s = kbSourceCount() > 1 && state.sources.find((x) => x.id === e._src);
  const from = s ? `<span class="hit-src" style="--c:var(${hue.get(s.id)})">${esc(label(s))}</span>` : "";
  return `<li class="hit" data-i="${i}" style="--i:${Math.min(i, 14)}">
    <div class="hit-head"><span class="type kb">${TYPE_LABEL.kb}</span><span class="hit-name">${hl(e.title)}</span><span class="hit-tail">${from}${verdict}</span></div>
    ${whyLine(e)}
    ${e.description ? `<div class="hit-snip">${hl(e.description)}</div>` : ""}
  </li>`;
}
function fileRow(f, i, hl) {
  const t = TYPE_LABEL[f.kind] ? f.kind : "other";
  return `<li class="hit" data-i="${i}" style="--i:${Math.min(i, 14)}">
    <div class="hit-head"><span class="type ${t}">${TYPE_LABEL[t]}</span><span class="hit-name">${hl(f.name)}</span></div>
    <div class="hit-path">${esc(shortPath(f.path))}</div>
    <div class="hit-dates">
      <span class="gs feedback-accent ink-${searchFeedbackLook().grad}" aria-hidden="true"></span>
      ${fileDate("Создан", f.created)}${fileDate("Изменен", f.modified)}
    </div>
    ${f.snippet ? `<div class="hit-snip">${hl(f.snippet)}</div>` : ""}
  </li>`;
}
const shortPath = (p) => {
  // Домашняя папка — «~», длинный путь — последние три части: имя файла и
  // ближние папки говорят больше, чем начало пути.
  const parts = p.replaceAll("\\", "/").replace(/^\/Users\/[^/]+/, "~").split("/");
  return parts.length > 4 ? "…/" + parts.slice(-4, -1).join("/") : parts.slice(0, -1).join("/");
};
const exactFileDate = new Intl.DateTimeFormat("ru-RU", { dateStyle: "long" });
const calendarStamp = (year, month, day) => {
  const stamp = new Date(0);
  return stamp.setUTCFullYear(year, month, day);
};
function fileAge(date, now) {
  const year = date.getFullYear(), month = date.getMonth(), day = date.getDate();
  const today = calendarStamp(now.getFullYear(), now.getMonth(), now.getDate());
  if (calendarStamp(year, month, day) > today) return exactFileDate.format(date);
  let years = now.getFullYear() - year;
  const anniversary = (y) => {
    const lastDay = new Date(calendarStamp(y, month + 1, 0)).getUTCDate();
    return calendarStamp(y, month, Math.min(day, lastDay));
  };
  if (anniversary(year + years) > today) years--;
  const days = (today - anniversary(year + years)) / 86400000;
  if (!years && !days) return "сегодня";
  const parts = [];
  if (years) parts.push(`${years} ${plural(years, "год", "года", "лет")}`);
  if (days) parts.push(`${days} ${plural(days, "день", "дня", "дней")}`);
  return parts.join(" и ") + " назад";
}
function fileDate(label, iso) {
  if (!iso) return "";
  const date = new Date(iso);
  if (!Number.isFinite(date.getTime()) || date.getFullYear() <= 1) return "";
  return `<time datetime="${esc(iso)}" title="${esc(exactFileDate.format(date))}">${label} ${esc(fileAge(date, new Date(Date.now())))}</time>`;
}

$("#results").addEventListener("click", (e) => {
  const li = e.target.closest(".hit");
  if (li) select(+li.dataset.i);
});
$("#results").addEventListener("dblclick", (e) => {
  const li = e.target.closest(".hit");
  if (li) activate(state.items[+li.dataset.i]);
});

let previewSeq = 0;
function select(i) {
  state.sel = Math.max(0, Math.min(i, state.items.length - 1));
  document.querySelectorAll(".hit").forEach((el) => el.classList.toggle("sel", +el.dataset.i === state.sel));
  const el = $(`.hit[data-i="${state.sel}"]`);
  if (el) el.scrollIntoView({ block: "nearest" });
  preview(state.items[state.sel]);
}

async function preview(it) {
  if (!it) return;
  const seq = ++previewSeq, hlq = highlighter(state.q), box = $("#preview");
  if (it.type === "kb") {
    box.closest(".body").classList.remove("file-preview-expanded");
    const e = it.e;
    const hits = rowHits(e), hl = hits.length ? hlFor(hits) : hlq;
    // Мета-строка: подсвечиваются только автор и категория и только по
    // признаку — источник, вердикт и дату поиск не смотрит.
    const hlMeta = highlighter("", metaHits(e));
    const meta = [[sourceName(e._src), false], [e.category, true], [e.verdict, false], [e.author, true], [e.date_added, false]]
      .filter(([t]) => t).map(([t, searched]) => (searched ? hlMeta(t) : esc(t))).join(" · ");
    box.innerHTML = `<div class="doc">
      <div class="doc-head"><div class="prompt"><span class="dollar">$</span> kb show ${esc(String(e.id))}</div><div class="doc-title">${hl(e.title)}</div>
        <div class="doc-path">${meta}</div>
        ${whySentence(e)}
        <div class="doc-actions">${e.url ? `<button class="btn primary" data-act="url">Открыть источник</button>` : ""}</div></div>
      <div class="doc-desc">${hl(e.description || "Описания нет.")}</div></div>`;
    const b = box.querySelector('[data-act="url"]');
    if (b) b.onclick = () => openURL(e.url);
    return;
  }
  const f = it.f, app = native();
  if (app?.FileCard) {
    box.innerHTML = `<p class="doc-card-status" role="status">Загружается карточка файла…</p>`;
    try {
      const card = await app.FileCard(f.path);
      if (seq !== previewSeq) return;
      it.card = card;
      showFileCard(box, card);
      if (card.format === "pdf" && app.FilePDFPage) {
        attachPDFReader(box, card, hlq);
        return;
      }
    } catch (e) {
      if (seq !== previewSeq) return;
      box.innerHTML = `<p class="doc-card-status" role="status">${esc(errText(e))}</p><button type="button" class="btn" data-act="retry-card">Повторить</button>`;
      box.querySelector("[data-act=retry-card]").onclick = () => preview(it);
      return;
    }
  }
  const r = await api(`/api/files/read?path=${encodeURIComponent(f.path)}`).catch(() => ({ body: null }));
  if (seq !== previewSeq) return;
  const text = r.body?.text || (r.body ? "В файле нет текста." : "Не удалось прочитать текст файла.");
  if (!app?.FileCard) {
    box.innerHTML = `<div class="doc"><div class="doc-head"><div class="doc-title">${esc(f.name)}</div>
      <div class="doc-path">${esc(f.path)}</div></div><pre class="doc-text"></pre></div>`;
  }
  box.querySelector(".doc-text").innerHTML = hlq(text.slice(0, 200000));
  box.scrollTop = 0;
}

const fileIndexStatus = {
  current: "В поиске",
  stale: "Поиск еще показывает прежнюю версию",
  not_indexed: "Файла пока нет в поиске",
  unknown: "Поиск еще не проверен",
};

function showFileCard(box, card) {
  const v = card.version;
  const versionLabel = v ? `Версия ${v.number}${v.current ? " · актуальная" : ""}` : "";
  const revealLabel = IS_WIN ? "Папка в Проводнике" : "Папка в Finder";
  box.innerHTML = `<div class="doc file-card">
    <div class="doc-head">
      <div class="doc-title">${esc(card.name)}</div>
      <p class="file-card-summary">${esc([card.format.toUpperCase(), versionLabel, fileIndexStatus[card.index]].filter(Boolean).join(" · "))}</p>
      <div class="doc-actions">
        <button type="button" class="btn primary" data-act="open" aria-keyshortcuts="F6">Открыть версию</button>
        ${v ? '<button type="button" class="btn" data-act="versions">Артефакты</button>' : ""}
        <button type="button" class="btn" data-act="reveal">${revealLabel}</button>
        ${native()?.CopyFilePlan ? '<button type="button" class="btn" data-act="copy-file">Копировать файл…</button>' : ""}
        <button type="button" class="btn" data-act="expand" aria-controls="results"></button>
      </div>
      <details class="file-card-details">
        <summary>Подробнее</summary>
        <dl>
          <dt>Папка источника</dt><dd>${esc(card.source)}</dd>
          <dt>Путь файла</dt><dd>${esc(card.ref.path)}</dd>
          <dt>Размер</dt><dd>${sizeText(card.size)}</dd>
          <dt>Изменен</dt><dd>${esc(exactFileDate.format(new Date(card.modified)))}</dd>
        </dl>
        <button class="btn task-help" type="button" data-task-help="files">Как работать с файлом</button>
      </details>
    </div>
    <pre class="doc-text"></pre>
  </div>`;
  box.querySelector("[data-act=open]").onclick = () => openFileCard(card);
  box.querySelector("[data-act=reveal]").onclick = () => openFileCard(card, true);
  const copyButton = box.querySelector("[data-act=copy-file]");
  if (copyButton) copyButton.onclick = () => openCopyFile(card, copyButton);
  const body = box.closest(".body");
  const expand = box.querySelector("[data-act=expand]");
  const updateExpand = () => {
    const expanded = body.classList.contains("file-preview-expanded");
    expand.textContent = expanded ? "Вернуть выдачу" : "Развернуть карточку";
    expand.setAttribute("aria-pressed", String(expanded));
  };
  expand.onclick = () => {
    body.classList.toggle("file-preview-expanded");
    updateExpand();
  };
  updateExpand();
  box.scrollTop = 0;
  const versionsButton = box.querySelector("[data-act=versions]");
  if (versionsButton) versionsButton.onclick = () => {
    pickTab("artifacts");
    $("#q").value = v.family;
    search(v.family);
  };
}

const pdfStatus = {
  text: "Текст из PDF",
  ocr: "Текст распознан с изображения. Сверяйте цитаты с оригиналом.",
  empty: "На этой странице текст не найден.",
  partial: "Страница обработана частично. Сверьте результат с оригиналом.",
};

function attachPDFReader(box, card, hlq) {
  const text = box.querySelector(".doc-text");
  text.hidden = true;
  text.classList.add("pdf-page-text");
  const nav = document.createElement("section");
  nav.className = "pdf-reader";
  nav.setAttribute("aria-label", "Текст PDF по страницам");
  nav.innerHTML = `<div class="pdf-actions">
    <button type="button" class="btn" data-pdf="start">Читать по страницам</button>
    <button type="button" class="btn" data-pdf="appearance">Оформление текста</button>
    </div><form hidden>
      <button type="button" class="btn" data-pdf="prev" aria-label="Предыдущая страница">Назад</button>
      <label>Страница <input type="number" min="1" max="1" value="1" required></label><span data-pdf="total"></span>
      <button type="submit" class="btn">Перейти</button>
      <button type="button" class="btn" data-pdf="next" aria-label="Следующая страница">Далее</button>
    </form>
    <p class="file-card-summary" role="status"></p>
    <button type="button" class="btn" data-pdf="more" hidden>Еще текст страницы</button>`;
  text.before(nav);
  const find = (name) => nav.querySelector(`[data-pdf=${name}]`);
  const status = nav.querySelector("[role=status]"), form = nav.querySelector("form");
  const number = nav.querySelector("input"), more = find("more");
  const buttons = Array.from(nav.querySelectorAll("button"));
  let current = null, reading = false;
  async function loadPage(page, offset = 0) {
    if (reading || !Number.isSafeInteger(page) || page < 1) return;
    reading = true;
    buttons.forEach((button) => { button.disabled = true; });
    status.textContent = `Читается страница ${page}…`;
    try {
      const result = await native().FilePDFPage(card.ref, page, offset);
      if (!nav.isConnected) return;
      current = result;
      find("start").hidden = true;
      form.hidden = false;
      number.value = String(result.page);
      number.max = String(result.pages);
      find("total").textContent = `из ${result.pages}`;
      status.textContent = result.status === "partial" && !result.text
        ? "Не удалось извлечь текст страницы. Используйте «Открыть версию», чтобы увидеть страницу."
        : pdfStatus[result.status] || "Страница обработана.";
      text.hidden = false;
      if (!offset) text.innerHTML = "";
      text.insertAdjacentHTML("beforeend", hlq(result.text));
    } catch (e) {
      if (!nav.isConnected) return;
      status.textContent = errText(e);
    } finally {
      reading = false;
      buttons.forEach((button) => { button.disabled = false; });
      find("prev").disabled = !current || current.page <= 1;
      find("next").disabled = !current || current.page >= current.pages;
      more.hidden = !current?.next_offset;
    }
  }
  find("start").onclick = () => loadPage(1);
  find("appearance").onclick = async () => {
    await openSettings("look", find("appearance"));
    $("#look-artifacts [data-al='pdf-text-size'][aria-pressed='true']")?.focus();
  };
  find("prev").onclick = () => loadPage(current.page - 1);
  find("next").onclick = () => loadPage(current.page + 1);
  more.onclick = () => loadPage(current.page, current.next_offset);
  form.onsubmit = (e) => { e.preventDefault(); loadPage(number.valueAsNumber); };
}

function openFileCard(card, reveal = false) {
  return native().OpenSelectedFile(card.ref, reveal)
    .catch((e) => toast("Файл недоступен", " · " + errText(e), null, "bad"));
}

function activate(it, reveal) {
  if (!it) return;
  if (it.type === "kb") return it.e.url && openURL(it.e.url);
  if (it.card && native()?.OpenSelectedFile) return openFileCard(it.card, reveal);
  reveal ? revealFile(it.f.path) : openFile(it.f.path);
}

// Windows: окно из любой программы — Ctrl+Alt+Space (menubar_windows.go), а не
// ⌥Space: Alt+Space в Windows — системное меню окна.
if (IS_WIN) {
  const w = HELP.find((s) => s.id === "window");
  w.lead = "Клавиши работают в окне; Ctrl+Alt+Space — из любой программы.";
  for (const i of w.items) {
    if (i.cmd?.startsWith("~/Library/Application Support/kb-desktop/")) i.cmd = i.cmd.replace("~/Library/Application Support/kb-desktop/", "%APPDATA%\\kb-desktop\\"); // appdir.Dir
    if (i.k?.includes("⌥Space")) i.d = "открыть или спрятать окно из любой программы; окно живет в трее у часов";
  }
  // Переводим именно клавиши до поиска по справке. Пояснения о других ОС сохраняем.
  const helpKeys = (s) => s.replace(/⌥\s*space\b/gi, "Ctrl+Alt+Space").replace(/[⌘⌥⇧]\s?/g, winKeys);
  for (const section of HELP) {
    for (const item of section.items) {
      if (item.k) item.k = item.k.map(helpKeys);
      item.d = helpKeys(item.d);
    }
  }
}

function showEmpty() {
  $("#preview").closest(".body").classList.remove("file-preview-expanded");
  $("#preview").innerHTML = `<div class="empty"><div class="prompt"><span class="dollar">$</span> cat README</div>
    <p>Поиск по базе знаний и файлам на этом компьютере.</p>
    <p class="muted">Слова ищутся во всех формах: договор, договора, договорами.</p>
    <p class="muted keys-line"><b>↑↓</b> выбор <b>↵</b> открыть <b>⌘↵</b> в Finder <b>⌘,</b> папки <b>esc</b> очистить, еще раз — спрятать <b>${IS_WIN ? "Ctrl+Alt+Space" : "⌥space"}</b> открыть</p></div>`;
}

// --- Клавиатура ----------------------------------------------------------------
document.addEventListener("keydown", (e) => {
  if (settingsOpen() || document.querySelector("dialog[data-esc-own][open]")) return; // клавиши поиска не трогают панель источников
  // В модуле выдача поиска скрыта: стрелки и Enter открывали бы ее старую строку,
  // буквы уводили бы фокус в скрытое поле (ревью #509). Tab листает вкладки, как
  // везде; Esc прячет окно — скрытый запрос он не трогает.
  if ($("#app").classList.contains("module-open") && e.key !== "Tab") {
    if (e.key === "Escape" && !e.defaultPrevented) hideWindow();
    return;
  }
  const active = document.activeElement;
  const firstCardAction = $("#preview .file-card [data-act=open]");
  if (e.key === "F6" && firstCardAction && state.tab !== "artifacts") {
    e.preventDefault();
    (e.shiftKey ? $("#q") : firstCardAction).focus();
    return;
  }
  if (active.closest("#preview :is(button, summary, input)")) return;
  const statusAction = active.closest(":is(#search-status, #first-folder) button");
  // Keep standard focus order once the user enters a control. The search
  // field still supports switching tabs and reaching its status actions.
  if (e.key === "Tab" && active !== $("#q") && active !== document.body && !statusAction) return;
  if (statusAction && (e.key === "Enter" || e.key === " ")) return;
  if (e.key === "Tab" && (active === $("#q") || statusAction) && !moduleOf(state.tab) && state.tab !== "artifacts") {
    const actions = [...document.querySelectorAll(":is(#search-status, #first-folder:not([hidden])) button:not([hidden])")];
    const target = statusAction
      ? (actions[actions.indexOf(active) + (e.shiftKey ? -1 : 1)] || (e.shiftKey ? $("#q") : null))
      : (!e.shiftKey && actions[0]);
    if (target) { e.preventDefault(); target.focus(); return; }
    if (statusAction) $("#q").focus();
  }
  if (e.key === "ArrowDown") { e.preventDefault(); select(state.sel + 1); }
  else if (e.key === "ArrowUp") { e.preventDefault(); select(state.sel - 1); }
  else if (e.key === "Enter") { e.preventDefault(); activate(state.items[state.sel], modKey(e)); }
  else if (e.key === "Escape") {
    // Первый Esc очищает запрос, второй прячет окно: kb живет в меню-баре.
    if ($("#q").value) { $("#q").value = ""; search(""); }
    else hideWindow(); // как красная кнопка: фокус уходит туда, откуда звали
  }
  else if (e.key === "Tab") {
    e.preventDefault();
    const order = tabKeys(), k = order.indexOf(state.tab);
    setCurrentTab(order[(k + (e.shiftKey ? order.length - 1 : 1)) % order.length]);
    state.sel = 0;
    render();
  }
  else if (e.key.length === 1 && document.activeElement !== $("#q") && !modKey(e)) $("#q").focus();
});

window.addEventListener("resize", moveInk);

// ⌥Space и «Открыть поиск» в меню-баре: окно появляется с курсором в поиске.
// Знак «просыпается» вместе с окном и при наведении: полушария расходятся,
// D, V, K перерисовываются по очереди (style.css). wake снимается, когда
// дорисована K, а не по таймеру: таймер расходился с CSS и обрывал цикл при
// повторном ⌥Space.
const brand = $(".brand");
// Идущий цикл не перезапускается ни наведением, ни повторным ⌥Space: рывок
// букв назад и есть моргание.
const wakeMark = () => {
  if (matchMedia("(prefers-reduced-motion: reduce)").matches || brand.classList.contains("wake")) return;
  brand.classList.add("wake");
};
// У K две анимации: конец стирания (0.35 с) — не конец цикла. Отмена (снятый
// класс, скрытое окно) тоже снимает wake, иначе знак застрял бы раскрытым.
const markDone = (e) => { if (e.animationName === "mark-draw") brand.classList.remove("wake"); };
$(".mark-k").addEventListener("animationend", markDone);
$(".mark-k").addEventListener("animationcancel", markDone);
brand.addEventListener("mouseenter", wakeMark);
if (window.runtime) window.runtime.EventsOn("kb:show", () => { $("#q").focus(); $("#q").select(); wakeMark(); });
renderTabs();
moveInk();
// Шрифт вшит и грузится после первого замера: подчеркивание мерить заново.
document.fonts.ready.then(moveInk);
showEmpty(); // одна копия пустого экрана — в showEmpty, в разметке его нет
waitForIndex();

// --- Источники -----------------------------------------------------------------
// Один список: папки, каталог базы, kb-серверы. Порядок — приоритет. Правки идут
// в черновик, «Сохранить» отдает его Go: проверка там, а не здесь (папка обязана
// существовать, вложенность, файл каталога, адрес сервера).
const panel = $("#settings"), scrim = $("#scrim");
const KIND = { folder: "папка", catalog: "каталог KB", server: "kb-сервер", gdrive: "папка Google Диска" };
// Подключения Google для формы папки Диска: обновляются при открытии «Источников».
let googleConns = [];
// Ни один цвет источника не совпадает с цветами состояний (--z-bad, --z-ok):
// красный и зеленый спектра заменены своими (style.css).
const HUES = ["--z-sp4", "--z-sp2", "--z-src-teal", "--z-sp1", "--z-sp5", "--z-src-violet"];
// tokens — токены серверов, введенные в формах, до сохранения: id → {url,
// token}. Токен привязан к адресу, для которого его ввели: на другой адрес он
// не уходит ни при «Проверить», ни при сохранении.
// Уходят в Go один раз при сохранении (в Связку ключей) и стираются; обратно
// Go отдает только признак hasToken.
const draft = { sources: [], exclude: [], tokens: {}, saved: "" };
const ui = { editing: null, replacing: null, confirmDel: null, addKind: null, drag: null, verdict: null, checkSeq: 0, adding: false, statesSeq: 0 };
let keySeq = 0;

const target = (s) => (s.kind === "server" || s.kind === "gdrive" ? s.url : s.path) || "";
const tilde = (p) => p.replace(/^\/Users\/[^/]+/, "~");
const label = (s) => s.name || (s.kind === "gdrive" ? "Google Диск" : s.kind === "server" ? hostOf(s.url) : target(s).split("/").filter(Boolean).pop()) || target(s);
const hostOf = (u) => { try { return new URL(u).host; } catch { return u; } };
const fmt = (n) => n.toLocaleString("ru-RU");
function plural(n, one, few, many) {
  const m10 = n % 10, m100 = n % 100;
  return m10 === 1 && m100 !== 11 ? one : m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14) ? few : many;
}
// Цвет держится за путь или адрес, а не за место и не за id: не меняется ни
// при перестановке, ни после первого сохранения нового источника (id выдает
// Go). Совпадения разводятся по кругу, пока цветов хватает; порядок разведения —
// по пути, а не по приоритету, чтобы перестановка их не перетасовывала.
// Панель и строка источников зовут одну функцию над одним списком, поэтому
// источник одного цвета и там, и там.
function hues(list = draft.sources, keyOf = (s) => s._key) {
  const hash = (t) => { let h = 0; for (const c of t) h = (h * 31 + c.charCodeAt(0)) >>> 0; return h; };
  const out = new Map(), used = new Set();
  for (const s of [...list].sort((a, b) => (target(a) + keyOf(a) < target(b) + keyOf(b) ? -1 : 1))) {
    let i = hash(s.kind + target(s)) % HUES.length;
    for (let k = 0; k < HUES.length && used.has(i) && used.size < HUES.length; k++) i = (i + 1) % HUES.length;
    used.add(i);
    out.set(keyOf(s), HUES[i]);
  }
  return out;
}
// Цвета строки источников — по всему списку настроек, если он известен (окно);
// в браузере списка нет, и цвет считается по тем, кто ответил.
const stripHues = () => hues(state.known.length ? state.known : state.sources, (s) => s.id);
// Метка источника у записи — когда баз знаний больше одной; папки не в счет.
const kbSourceCount = () => state.sources.filter((x) => x.kind !== "folder").length;
const sourceName = (id) => { const s = state.sources.find((x) => x.id === id); return s && kbSourceCount() > 1 ? label(s) : ""; };

// Строка источников над выдачей: «имя N из M» — показано из найденного; клик
// оставляет в выдаче только этот источник, повторный — снимает фильтр.
// Источник с бедой назван, а не пропущен: короткое слово в строке, причина целиком
// в подсказке.
function renderStrip(shown, hue) {
  const strip = $("#strip");
  strip.hidden = !state.q || !state.sources.length;
  if (strip.hidden) return;
  // «все» первым: сброс фильтра виден и нажимается, а не прячется в повторном
  // клике по выбранному источнику (просьба владельца 05.11).
  // У «все» тот же счет, что у источников, — их сумма; источник с ошибкой чисел не дает.
  const ok = state.sources.filter((s) => !s.error);
  const sumShown = ok.reduce((n, s) => n + (shown[s.id] || 0), 0), sumFound = ok.reduce((n, s) => n + (s.found || 0), 0);
  const all = `<button class="chip all" data-src="" aria-pressed="${!state.filter}" data-tip="Все источники" data-tip-b="Выдача сразу по всем источникам · показано ${fmt(sumShown)} из ${fmt(sumFound)}">все<span class="cnt"><b>${fmt(sumShown)}</b> из ${fmt(sumFound)}</span></button>`;
  strip.innerHTML = `<span class="strip-lbl">источники</span>` + all + state.sources.map((s) => {
    const name = esc(label(s)), c = `style="--c:var(${hue.get(s.id)})"`;
    if (s.error) return `<span class="chip off" ${c} data-tip="${name}" data-tip-b="${esc(s.error)}" data-tip-bad><span class="chip-dot"></span>${name}<span class="cnt">${esc(s.error.split(":")[0])}</span></span>`;
    return `<button class="chip" ${c} data-src="${esc(s.id)}" aria-pressed="${state.filter === s.id}" data-tip="${name}" data-tip-b="${esc(tilde(target(s)))} · показано ${fmt(shown[s.id] || 0)} из ${fmt(s.found)}"><span class="chip-dot"></span>${name}<span class="cnt"><b>${fmt(shown[s.id] || 0)}</b> из ${fmt(s.found)}</span></button>`;
  }).join("") + (state.dupes > 0 ? `<span class="strip-sum">склеено дублей: ${fmt(state.dupes)}</span>` : "");
  dropStaleTip();
}
$("#strip").addEventListener("click", (e) => {
  const b = e.target.closest("button.chip");
  if (!b) return;
  // «все» (data-src="") снимает фильтр; повторный клик по источнику — тоже.
  state.filter = !b.dataset.src || state.filter === b.dataset.src ? null : b.dataset.src;
  state.sel = 0;
  render();
});
const sourcePayload = ({ id, kind, name, path, url, conn, enabled }) =>
  ({ id, kind, name: name || "", path: path || "", url: url || "", conn: conn || "", enabled });
const payload = () => ({ sources: draft.sources.map(sourcePayload), exclude: draft.exclude });
// Токены только для серверов, которые еще в списке: убранный или отмененный
// «Вернуть» сервер не должен нести токен в сохранение (Go отклонил бы весь список).
const liveTokens = () => {
  const out = {};
  for (const s of draft.sources) {
    const t = s.kind === "server" && draft.tokens[s.id];
    if (t && t.url === s.url) out[s.id] = t.token;
  }
  return out;
};
// tokenFor — введенный в черновике токен сервера, но только для этого адреса.
const tokenFor = (s, url) => { const t = s && draft.tokens[s.id]; return t && t.url === url ? t.token : ""; };
// Черновик, который еще не загружали (saved пуст), не изменен: вид «Настройки
// окна» источники не читает, и закрытие его звало «Не сохранено» впустую.
const dirty = () => draft.saved !== "" && (JSON.stringify(payload()) !== draft.saved || Object.keys(liveTokens()).length > 0);
const byKey = (k) => draft.sources.find((s) => s._key === k);

const hasSearchSources = (sources) => sources.some((s) =>
  s.enabled && ["folder", "catalog", "server", "gdrive"].includes(s.kind));
function load(v) {
  state.known = v.sources || [];
  if (["loading", "start", "inactive", "read-error"].includes(firstFolder.phase)) {
    firstFolder.phase = hasSearchSources(state.known) ? "inactive" : "start";
  }
  refreshTabs(); // подписи вкладок по источникам зависят от списка
  renderFinServer(); // серверы в выборе «Финансы берут данные из»
  draft.sources = (v.sources || []).map((s) => ({ ...s, _key: "k" + ++keySeq, _orig: target(s), _was: s.enabled }));
  draft.exclude = [...(v.exclude || [])];
  draft.tokens = {};
  draft.saved = JSON.stringify(payload());
}

// Одна панель, два вида: «источники» (кнопка рядом и ⌘,) и настройки окна
// (шестеренка, #438). Вид только прячет чужие разделы: черновик источников
// переживает переход в настройки и обратно.
const VIEWS = {
  sources: { title: "Источники", cmd: "config sources" },
  prefs: { title: "Окно", cmd: "config window" },
  problems: { title: "Проблемы", cmd: "problems" },
  storage: { title: "Хранилище", cmd: "storage" },
  chat: { title: "Чат и модель", cmd: "config chat" },
  look: { title: "Оформление", cmd: "config look" },
  conn: { title: "Подключения", cmd: "config connections" },
  memory: { title: "Что DVK помнит обо мне", cmd: "memory" },
};
let settingsReturnFocus;
let settingsOpening = 0;
async function openSettings(view = "sources", returnFocus, connectionId) {
  if (["saving", "indexing"].includes(firstFolder.phase)) return;
  if (panel.inert) return;
  if (settingsOpen() && panel.dataset.view === "sources" &&
      (ui.editing || ui.replacing || (ui.addKind && Array.from(panel.querySelectorAll("#add input")).some(input => input.value)))) {
    showError("Сначала завершите редактирование или закройте форму источника.");
    return;
  }
  const opening = ++settingsOpening;
  if (!settingsOpen()) settingsReturnFocus = returnFocus;
  hideTip(); // ⌘, перехватывается раньше общего keydown подсказки
  if (panel.dataset.view === "chat" && view !== "chat") {
    invalidateRouting();
    clearModelResult("chat");
    clearModelResult("img");
  }
  if (panel.dataset.view === "conn" && view !== "conn") invalidateOzonCheck();
  panel.dataset.view = view;
  const heading = $("#settings-title");
  heading.textContent = VIEWS[view].title;
  heading.dataset.tip = VIEWS[view].title;
  heading.dataset.tipB = panel.querySelector(`[data-go="${view}"]`)?.dataset.tipB || "Здесь можно проверить, исправить и удалить факты, которые чат использует в ответах.";
  $("#settings-cmd").textContent = VIEWS[view].cmd;
  scrim.hidden = false;
  panel.classList.add("open");
  panel.setAttribute("aria-hidden", "false");
  panel.querySelectorAll("[data-go]").forEach((b) => b.setAttribute("aria-current", String(b.dataset.go === view)));
  showError("");
  if (view === "chat") {
    await Promise.all([native()?.ChatSettings ? loadChatSettings() : null, loadImageSettings()]);
    await renderVoiceSettings();
    await loadPortrait();
    $("#chat-model-note").textContent = native() && native().ChatSettings ? "" : "Модель чата настраивается в окне приложения.";
    $("#chat-name").focus();
    return;
  }
  if (view === "memory") {
    await loadPortrait();
    renderPortrait();
    $("#mem-back").focus();
    return;
  }
  if (view === "problems") {
    renderProblems(); // сразу прежний список, следом свежий: серверы отвечают до 3 с
    $("#close-settings").focus();
    refreshProblems(true).then(() => {
      if (panel.dataset.view === "problems") renderProblems();
      const i = state.indexed;
      if (i) setIndexed(i.n, i.skipped, i.rec, i.err);
    });
    return;
  }
  if (view === "storage") {
    $("#open-file-actions").hidden = !native()?.CopyFileHistory;
    await renderStorage();
    $("#close-settings").focus();
    return;
  }
  if (view === "conn") {
    ++folderRequest;
    $("#sources").replaceChildren();
    const close = $("#close-settings");
    close.focus();
    await renderConnections(true);
    if (connectionId && opening === settingsOpening && document.activeElement === close) {
      $(`#conn-list [data-conn-check="${CSS.escape(connectionId)}"]`)?.focus();
    }
    return;
  }
  if (view === "look") {
    renderAccents();
    $("#close-settings").focus();
    return;
  }
  if (view === "prefs") {
    renderTabSettings();
    renderModules();
    $("#close-settings").focus();
    return;
  }
  ++connSeq;
  if (adsCredentialEdit) adsCredentialAdd.closest(".conn-service").append(adsCredentialForm);
  $("#conn-saved").replaceChildren();
  $("#sources").replaceChildren();
  $("#add").replaceChildren();
  $("#save-settings").disabled = true;
  const editable = !!native();
  for (const id of ["#add-exclude", "#exclude-input"]) $(id).disabled = !editable;
  if (!editable) {
    load({});
    renderSources();
    $("#settings-note").textContent = "Источники меняются в окне приложения, не в браузере.";
    return;
  }
  // Несохраненный черновик переживает закрытие панели: случайный Esc не стирает
  // полчаса перестановок.
  if (!dirty()) {
    try {
      const sources = await native().Sources();
      if (opening !== settingsOpening) return;
      load(sources);
    } catch (e) {
      showError("Не удалось прочитать настройки: " + errText(e));
      return;
    }
  }
  const connections = await native().Connections?.().catch(() => []);
  if (opening !== settingsOpening) return;
  googleConns = (connections || []).filter(c => c.kind === "google" && c.enabled);
  await readFolderRights();
  if (opening !== settingsOpening) return;
  const list = $("#sources");
  list.classList.add("enter");
  renderSources();
  setTimeout(() => list.classList.remove("enter"), 500);
  $("#close-settings").focus();
  loadServerStates();
}
// renderConnections lists the window's accesses; «Изменить» открывает сам доступ
// там, где он живет: kb-сервер — его строку «Источников» в правке, модель — поле
// ключа в «Чат и модель» (#496).
// «Хранилище» (#543): размер того, что окно копит, и очистка по пункту. Подтверждение
// стоит в самой строке и называет, что пропадет; общей кнопки «очистить все» нет.
function sizeText(b) {
  if (b < 1024) return `${b} Б`;
  if (b < 1048576) return `${fmt(Math.round(b / 1024))} КБ`;
  if (b < 1073741824) return `${(b / 1048576).toLocaleString("ru-RU", { maximumFractionDigits: b < 10485760 ? 1 : 0 })} МБ`;
  return `${(b / 1073741824).toLocaleString("ru-RU", { maximumFractionDigits: 1 })} ГБ`;
}
// Вкладка «Артефакты» (#547): список приходит из Go целиком, запрос фильтрует там же;
// запрос — строка поиска окна. Обход папок читает и хеширует документы, поэтому
// свежим он идет только по устаревшему минутному кэшу.
function renderArtifacts() {
  // Вход на вкладку собирает документы заново, набор запроса — из минутного кэша
  // и после паузы в наборе: обход папок читает и хеширует файлы.
  if (!verSeen) verFresh = true; // не теряется, если до таймера случится еще одна отрисовка
  verSeen = true;
  clearTimeout(verTimer);
  verTimer = setTimeout(() => { const fresh = verFresh; verFresh = false; loadArtifacts(fresh); }, verFresh ? 0 : 200);
}
// A single refresh while the tab is visible. Reuse the version book's minute
// cache, and leave an active edit, comparison or keyboard action in place.
let verChecking = false, verLoading = 0;
function canCheckVersions() {
  return state.tab === "artifacts" && !document.hidden && verSeen &&
    !verUI.noteFor && !verUI.describe && !verUI.busy.size && !verUI.cmp &&
    !document.querySelector("dialog[open]") && !$("#ver-list").contains(document.activeElement);
}
async function checkVersions() {
  if (verChecking || verLoading || !canCheckVersions()) return;
  verChecking = true;
  try { await loadArtifacts(false, true); } finally { verChecking = false; }
}
setInterval(checkVersions, 60_000);
window.addEventListener("focus", checkVersions);

function reviewIteration(f, j) {
  const v = f.versions[j], parent = f.versions[j - 1];
  if (!v?.review || !parent || document.querySelector("#ver-review")) return;
  const dialog = document.createElement("dialog");
  dialog.id = "ver-review";
  dialog.className = "more-card chat-note-dialog";
  dialog.dataset.escOwn = "";
  dialog.setAttribute("aria-labelledby", "ver-review-title");
  dialog.innerHTML = `<form>
    <h2 id="ver-review-title">Новая версия документа</h2>
    <p>${esc(v.path)}</p>
    <p class="muted">Сравнение с файлом «${esc(parent.path.split(/[\\/]/).pop())}» от ${esc(parent.date)}</p>
    <fieldset>
      <label for="ver-about">Описание документа</label>
      <input id="ver-about" name="about" maxlength="160" required>
      <label for="ver-changes">Что изменилось</label>
      <textarea id="ver-changes" name="changes" maxlength="337" required></textarea>
      <small>DVK сравнил файлы на компьютере. Подтверждение сохранит только заметку к версии. Файлы останутся без изменений.</small>
      <div role="alert" style="color:var(--z-bad)" hidden></div>
      <div class="chat-note-actions">
        <button type="button" class="btn">Позже</button>
        <button type="submit" class="btn primary">Подтвердить</button>
      </div>
    </fieldset></form>`;
  const form = dialog.querySelector("form"), fields = form.querySelector("fieldset");
  const about = form.elements.about, changes = form.elements.changes, error = form.querySelector('[role="alert"]');
  about.value = f.name.slice(0, 160);
  changes.value = v.note.slice(0, 337);
  dialog.oncancel = e => { if (fields.disabled) e.preventDefault(); };
  dialog.onclose = () => dialog.remove();
  form.querySelector('[type="button"]').onclick = () => dialog.close();
  form.onsubmit = async e => {
    e.preventDefault();
    if (fields.disabled) return;
    if (!about.value.trim() || !changes.value.trim()) {
      error.hidden = false;
      error.textContent = "Заполните описание документа и укажите, что изменилось.";
      return;
    }
    error.hidden = true;
    fields.disabled = true;
    try {
      await native().VersionConfirmExternal(v.path, v.review, about.value, changes.value);
    } catch {
      fields.disabled = false;
      error.hidden = false;
      error.textContent = "Не удалось сохранить заметку. Проверьте, что файл доступен и не изменился. Если он изменился, скопируйте текст и откройте «Артефакты» заново.";
      return;
    }
    dialog.close();
    toast("Заметка к версии сохранена", "");
    await loadArtifacts(false);
  };
  document.body.append(dialog);
  dialog.showModal();
}
async function loadArtifacts(fresh, background = false) {
  if (state.tab !== "artifacts") return; // таймер дожил до ухода с вкладки
  const box = $("#ver-list"), q = state.q || "";
  if (!native() || !native().Versions) { box.innerHTML = `<p class="muted">Артефакты видны в окне приложения.</p>`; return; }
  const seq = background ? verSeq : ++verSeq;
  if (!background) verLoading = seq;
  if (!background && !box.firstChild) box.innerHTML = `<p class="muted">Собираю документы…</p>`;
  let fams = [];
  const live = () => seq === verSeq && state.tab === "artifacts"; // ответ не перетирает ни новый запрос, ни другой экран
  try { fams = (await native().Versions(q, fresh)) || []; } catch (e) { if (live() && !background) { $("#count").textContent = ""; box.innerHTML = `<p class="muted">${esc(errText(e))}</p>`; } return; }
  finally { if (!background && verLoading === seq) verLoading = 0; }
  if (background && (!canCheckVersions() || JSON.stringify(fams) === JSON.stringify(verUI.fams))) return;
  if (!live()) return;
  $("#count").textContent = fams.length ? `${fams.length} ${plural(fams.length, "документ", "документа", "документов")}` : "";
  if (!fams.length) { verUI.fams = []; box.innerHTML = `<p class="muted">${q ? "Ничего не нашлось." : "Документов с несколькими версиями нет. Одинокий файл находится по имени в строке поиска."}</p>`; return; }
  verUI.fams = fams;
  if (fresh) verUI.cmp = null; // свежий обход: показанное сравнение могло устареть
  const known = new Set(fams.flatMap((f) => f.versions.map((v) => v.path)));
  verUI.pick = verUI.pick.filter((p) => known.has(p));
  if (verUI.cmp && !(known.has(verUI.cmp.oldPath) && known.has(verUI.cmp.newPath))) verUI.cmp = null;
  verPaint();
}

const verBtn = (act, path, label, title, extra = "") => `<button class="ver-act" data-act="${act}" data-path="${esc(path)}" title="${esc(title)}" ${extra}>${label}</button>`;
// prevOf — с чем сравнивать версию j для описания: ближайшая прежняя в том же формате, иначе просто прежняя.
function prevOf(f, j) {
  const ext = (p) => p.split(".").pop().toLowerCase();
  for (let k = j - 1; k >= 0; k--) if (ext(f.versions[k].path) === ext(f.versions[j].path)) return f.versions[k];
  return j > 0 ? f.versions[j - 1] : null;
}
function verDescribeBtn(f, j, v) {
  if (!prevOf(f, j)) return "";
  if (verUI.busy.has(v.path)) return `<button class="ver-act" disabled>Модель пишет…</button>`;
  if (verUI.describe !== v.path) return verBtn("describe", v.path, "Описать", "Модель предложит заметку о том, что изменилось");
  return `<span class="ver-consent">Строки, которых нет в другой версии, уйдут провайдеру модели чата. Файлы целиком не уходят. ${
    verBtn("describe-go", v.path, "Отправить", "Спросить модель")}${verBtn("describe-no", v.path, "Отмена", "Не отправлять")}</span>`;
}
function verRow(v, fi, j, f) {
  const mark = verUI.noteFor === v.path
    ? `<input class="ver-note-in" data-note-in="${esc(v.path)}" maxlength="500" value="${esc(verUI.noteDraft ?? v.mark ?? "")}" placeholder="Заметка, например: отправлено Алексею" aria-label="Заметка к версии">`
    : v.mark ? `<span class="ver-mark">${esc(v.mark)}</span>` : "";
  return `<div class="ver-row${v.current ? " cur" : ""}"><span class="ver-date">${esc(v.date)}</span><span class="ver-note">${v.current ? `<b class="ver-badge">актуальная</b> ` : ""}${esc(v.note)} · ${sizeText(v.size)}</span><span class="ver-path">${esc(v.path)}</span>${
    (v.dups || []).map((d) => `<span class="ver-dup">${esc(d)}</span>`).join("")}${mark}<span class="ver-acts">${
    v.review && native()?.VersionConfirmExternal ? verBtn("review", v.path, "Новая версия · Проверить", "Сравнить с предыдущей версией и подтвердить заметку", `data-fam="${fi}" data-index="${j}"`) : ""}${
    verBtn("open", v.path, "Открыть", "Открыть файл")}${verBtn("preview", v.path, "Просмотр", "Быстрый просмотр (Quick Look)")}${verBtn("reveal", v.path, "В Finder", "Показать в Finder")}${
    verBtn("current", v.path, v.current ? "Снять «актуальная»" : "Актуальная", "Один значок на документ", `data-on="${v.current ? 1 : 0}"`)}${verBtn("note", v.path, "Заметка", "Заметка к версии")}${verDescribeBtn(f, j, v)}<label class="ver-pick"><input type="checkbox" data-act="pick" data-path="${esc(v.path)}" data-fam="${fi}" ${verUI.pick.includes(v.path) ? "checked" : ""}> сравнить</label></span></div>`;
}
function verCmpHTML(c) {
  const col = (title, lines, cls) => `<div class="ver-col"><h5>${esc(title)}</h5>${lines.map((l) => `<div class="ver-line${l.c ? " " + cls : ""}">${esc(l.t)}</div>`).join("") || `<p class="muted">Текста нет.</p>`}</div>`;
  return `<div class="ver-cmp"><div class="ver-cmp-bar"><b>Сравнение версий</b>${verBtn("cmp-close", "", "Закрыть", "Закрыть сравнение")}</div>${
    c.view.truncated ? `<p class="muted">Показаны первые строки каждой версии, остальное не влезло.</p>` : ""}<div class="ver-cols">${
    col(c.oldTitle, c.view.old, "del")}${col(c.newTitle, c.view.new, "add")}</div><p class="muted">Подсвечены строки, которых нет в другой версии. Перестановка абзацев не видна.</p></div>`;
}
function verPaint() {
  // Перерисовка не должна отнимать у человека поле, в котором он печатает.
  const was = document.activeElement?.matches?.("[data-note-in]") ? document.activeElement : null;
  const caret = was ? [was.selectionStart, was.selectionEnd] : null;
  verUI.painting = true; // снятие фокуса с удаляемого поля — не «сохранить»
  $("#ver-list").innerHTML = verUI.fams.map((f, fi) => {
    const picked = f.versions.filter((v) => verUI.pick.includes(v.path));
    const cmp = verUI.cmp && f.versions.some((v) => v.path === verUI.cmp.oldPath) ? verCmpHTML(verUI.cmp) : "";
    return `<section class="ver-fam"><h4>${esc(f.name)} · ${f.versions.length} ${plural(f.versions.length, "версия", "версии", "версий")}${
      picked.length === 2 ? ` ${verBtn("compare", "", "Сравнить выбранные", "Две отмеченные версии рядом", `data-fam="${fi}"`)}` : ""}</h4>${f.versions.map((v, j) => verRow(v, fi, j, f)).join("")}${cmp}</section>`;
  }).join("");
  const now = was && $("#ver-list [data-note-in]");
  if (now) { now.focus(); now.setSelectionRange(caret[0], caret[1]); }
  verUI.painting = false;
}
const baseName = (p) => p.split("/").pop();
async function verCompare(fi) {
  const vs = verUI.fams[fi].versions.filter((v) => verUI.pick.includes(v.path)); // в порядке ленты: старая первой
  if (vs.length !== 2) return;
  const view = await native().VersionCompare(vs[0].path, vs[1].path);
  verUI.cmp = { oldPath: vs[0].path, newPath: vs[1].path, oldTitle: `${vs[0].date} · ${baseName(vs[0].path)}`, newTitle: `${vs[1].date} · ${baseName(vs[1].path)}`, view };
  verPaint();
}
function verPick(path, fi, on) {
  const inFam = new Set(verUI.fams[fi].versions.map((v) => v.path));
  verUI.pick = verUI.pick.filter((p) => inFam.has(p) && p !== path); // выбор живет в одном семействе
  if (on) verUI.pick.push(path);
  if (verUI.pick.length > 2) verUI.pick.shift(); // третья вытесняет самую раннюю отметку
  verPaint();
}
// verDescribe asks the model for a note about what changed; ответ идет в поле
// заметки на правку и сам не сохраняется. Согласие человека уже получено кнопкой.
async function verDescribe(path) {
  const f = verUI.fams.find((x) => x.versions.some((v) => v.path === path));
  const j = f.versions.findIndex((v) => v.path === path), prev = prevOf(f, j);
  verUI.describe = ""; verUI.busy.add(path); verPaint();
  let text = "";
  try { text = await native().VersionDescribe(prev.path, path, true); } catch (e) { toast("Описание не получено", errText(e), null, "bad"); }
  verUI.busy.delete(path);
  if (text) {
    // Ответ не затирает то, что человек набирает в другой заметке: он ждет в черновиках до «Заметка».
    if (verUI.noteFor && verUI.noteFor !== path) { verUI.drafts[path] = text; toast("Описание готово", "Откройте «Заметка» у этой версии"); } else { verUI.noteFor = path; verUI.noteDraft = text; }
  }
  verPaint();
  $("#ver-list [data-note-in]")?.focus();
}
async function verSaveNote(input) {
  const path = input.dataset.noteIn;
  if (verUI.noteFor !== path) return; // Esc или повторный вызов
  verUI.noteFor = "";
  verUI.noteDraft = null;
  try { await native().VersionMark(path, input.value); } catch (e) { toast("Заметка не сохранена", errText(e), null, "bad"); }
  loadArtifacts(false);
}
$("#ver-list").addEventListener("click", async (e) => {
  const b = e.target.closest("[data-act]");
  if (!b) return;
  const act = b.dataset.act, path = b.dataset.path;
  try {
    if (act === "open") await openFile(path);
    else if (act === "reveal") await revealFile(path);
    else if (act === "preview") await native().Preview(path);
    else if (act === "current") { await native().VersionCurrent(path, b.dataset.on !== "1"); await loadArtifacts(false); }
    else if (act === "note") { verUI.noteFor = path; verUI.noteDraft = verUI.drafts[path] ?? null; delete verUI.drafts[path]; verPaint(); $("#ver-list [data-note-in]")?.focus(); }
    else if (act === "review") reviewIteration(verUI.fams[+b.dataset.fam], +b.dataset.index);
    else if (act === "pick") verPick(path, +b.dataset.fam, b.checked);
    else if (act === "compare") await verCompare(+b.dataset.fam);
    else if (act === "cmp-close") { verUI.cmp = null; verPaint(); }
    else if (act === "describe") { verUI.describe = path; verPaint(); }
    else if (act === "describe-no") { verUI.describe = ""; verPaint(); }
    else if (act === "describe-go") await verDescribe(path);
  } catch (err) { toast("Артефакты", errText(err), null, "bad"); }
});
$("#ver-list").addEventListener("keydown", (e) => {
  const input = e.target.closest("[data-note-in]");
  if (!input) return;
  if (e.key === "Enter") { e.preventDefault(); verSaveNote(input); }
  else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); verUI.noteFor = ""; verUI.noteDraft = null; verPaint(); }
});
$("#ver-list").addEventListener("input", (e) => { if (e.target.matches("[data-note-in]")) verUI.noteDraft = e.target.value; });
$("#ver-list").addEventListener("focusout", (e) => { const input = e.target.closest("[data-note-in]"); if (input && !verUI.painting) verSaveNote(input); });

let storageConfirm = null;
async function renderStorage() {
  const list = $("#storage-list");
  if (!native() || !native().StorageItems) { list.innerHTML = `<li class="muted">Хранилище видно в окне приложения.</li>`; return; }
  let rows = [];
  try { rows = (await native().StorageItems()) || []; } catch (e) { list.innerHTML = `<li class="muted">${esc(errText(e))}</li>`; return; }
  const total = rows.reduce((n, r) => n + r.bytes, 0);
  list.innerHTML = rows.map((r) => {
    const ask = storageConfirm === r.id ? `<span class="conn-confirm">${esc(r.loses)}
      <button class="btn" data-st-yes="${esc(r.id)}"${mkTip("Подтвердить удаление", r.loses)}>${r.danger ? "Стереть" : "Очистить"}</button><button class="btn" data-st-no data-tip="Отмена" data-tip-b="Закрыть подтверждение и оставить данные на диске.">Отмена</button></span>` : "";
    const missingPriceCache = r.id === "prices" && r.openMode === "parent";
    const openLabel = r.openMode === "file" ? "Показать файл" : missingPriceCache ? "Открыть папку кэша" : "Открыть папку";
    const pending = r.path && (missingPriceCache
      ? "Кэш цен еще не создан. Файл появится после успешной загрузки цен моделей."
      : r.openMode === "parent" ? "Данных по этому пути пока нет" : !r.openMode ? "Расположение пока недоступно" : "");
    const location = r.path ? `<code class="storage-path">${esc(r.path).replace(/[/\\]/g, "$&<wbr>")}</code>` : "";
    return `<li data-danger="${r.danger}">
    <span class="n"${mkTip(r.name, r.loses)}>${esc(r.name)}</span>
    <span class="st">${sizeText(r.bytes)}</span>
    <span class="d">${fmt(r.files)} ${plural(r.files, "файл", "файла", "файлов")}</span>
    ${location}
    ${pending ? `<span class="storage-location-note">${pending}</span>` : ""}
    <span class="conn-acts">
      <button class="btn primary" data-st-open="${esc(r.id)}"${mkTip(openLabel, pending || "Показать расположение данных на этом компьютере.")} aria-label="${openLabel} — ${esc(r.name)}" ${r.openMode && native().StorageOpen ? "" : "disabled"}>${openLabel}</button>
      <button class="btn" data-st-ask="${esc(r.id)}"${mkTip(r.danger ? "Стереть данные" : "Очистить хранилище", r.bytes ? r.loses + " Потребуется подтверждение." : "Здесь пока нет данных для удаления.")} ${r.bytes ? "" : "disabled"}>${r.danger ? "Стереть…" : "Очистить…"}</button>
    </span>${ask}</li>`;
  }).join("") + `<li class="storage-total" data-tip="Занято на диске" data-tip-b="Суммарный размер данных из этого списка.">Всего: ${sizeText(total)}</li>`;
}
$("#storage-list").addEventListener("click", async (e) => {
  const open = e.target.closest("[data-st-open]");
  if (open) {
    open.disabled = true;
    showError("");
    try { await native().StorageOpen(open.dataset.stOpen); }
    catch (err) { showError(`Не удалось открыть расположение. ${errText(err)}`); }
    finally { open.disabled = false; }
    return;
  }
  const ask = e.target.closest("[data-st-ask]"), yes = e.target.closest("[data-st-yes]");
  try {
    if (ask) storageConfirm = ask.dataset.stAsk;
    else if (e.target.closest("[data-st-no]")) storageConfirm = null;
    else if (yes) {
      const name = yes.closest("li").querySelector(".n").textContent;
      if (yes.dataset.stYes === "chats" && chatState.busy) throw new Error("Модель отвечает: дождитесь конца ответа, иначе чат запишется заново.");
      if (yes.dataset.stYes === "chats") {
        if (chatDraft.clearing) return;
        clearTimeout(chatDraft.timer);
        chatDraft.timer = 0;
        chatDraft.clearing = true;
        chatDraft.navigation++;
        closeAttachMenu();
        try {
          await flushChatDraft();
          await native().StorageClear("chats");
        } catch (err) {
          chatDraft.clearing = false;
          scheduleChatDraft(true);
          throw err;
        }
        chatDraft.clearing = false;
      } else await native().StorageClear(yes.dataset.stYes);
      storageConfirm = null;
      if (yes.dataset.stYes === "chats") { // открытый чат и список остались бы в окне призраками
        chatState.id = ""; chatState.chat = null;
        resetChatDraft();
        await renderChatList();
        renderChat();
      }
      toast("Очищено", ` · «${name}»`, null, "del");
    } else return;
  } catch (err) { storageConfirm = null; showError(errText(err)); }
  renderStorage();
});
const CONN_KIND = { wildberries: "кабинет Wildberries", "yandex-market": "Яндекс Маркет", model: "модель", kbserver: "kb-сервер", google: "Google Диск", speech: "распознавание речи", ozon: "кабинет Ozon", "ozon-ads": "Ozon Реклама", mpstats: "MPStats" };
// CHAT_CONN — подключения, которые чат спрашивает (кабинет Ozon, MPStats): у них
// кнопка «Чату» и плашка в ряду «ищет в».
const CHAT_CONN = { ozon: "Ozon", mpstats: "MPStats", "yandex-market": "Яндекс Маркет" };
function connLabel(c) { return `${CHAT_CONN[c.kind] || c.kind} · ${c.name || c.kind}`; }
// Что случится после удаления — у каждого вида свое (ревью #605).
const CONN_DEL_NOTE = {
  wildberries: "Токен удалится из Связки ключей. Отчеты кабинета больше не будут загружаться.",
  "yandex-market": "Ключ удалится из системного хранилища. Данные магазина больше не будут загружаться.",
  ozon: "Ключ сотрется из Связки ключей, «Магазин» перестанет загружать этот кабинет.",
  "ozon-ads": "Секрет и последний рекламный отчет удалятся.",
  mpstats: "Ключ сотрется из Связки ключей, «Прогноз → Из MPStats» перестанет работать.",
  speech: "Ключ сотрется из Связки ключей, диктовка вернется к Apple Speech.",
  google: "Вход сотрется из Связки ключей, закрытые ссылки перестанут читаться.",
};
// Итоги «Проверить» по id подключения: строка под подключением до перерисовки окна.
const connChecks = {};
// connPhones: раскрытая панель «Телефоны» у kb-сервера (#622) — id → { busy, err, list, qr }.
const connPhones = {};
let connConfirm = null;
// Подключения — одна страница на все окно (отзыв 15.11): карточки по макету
// «Маркетов» — что дает ключ (плашки), последний обмен, проверка, разрешение чату;
// вкладка «Подключения» в «Маркетах» ведет сюда же.
const CONN_HEAD = { wildberries: "Wildberries", "yandex-market": "Яндекс Маркет", ozon: "Ozon", "ozon-ads": "Ozon", mpstats: "MPStats" };
const CONN_ABOUT = { wildberries: "Магазин и прогноз Wildberries. Для полной ленты заказов нужен персональный токен с категорией «Аналитика».", ozon: "Client-Id и API-ключ с ролью «Только чтение»: окно ничего не меняет в кабинете", mpstats: "Аналитика рынка Ozon по ключу API: каждый запрос тратит лимит тарифа" };
const CONN_CHECK_HINT = {
  ozon: "Проверить доступ к остаткам Ozon по сохраненному ключу.",
  wildberries: "Проверить доступ к ленте заказов по сохраненному токену. WB учитывает запрос в лимите кабинета.",
  "yandex-market": "Проверить чтение данных выбранной кампании Яндекс Маркета.",
  mpstats: "Проверить ключ через запрос сведений об остатке лимита API.",
  "ozon-ads": "Проверить рекламный секрет и доступ к списку кампаний Ozon.",
  speech: "Проверить, отвечает ли сервер распознавания на запрос списка моделей.",
  google: "Проверить доступ к документам по сохраненному разрешению Google.",
  kbserver: "Проверить, отвечает ли kb-сервер и доступен ли поиск.",
};
const CONN_GIVES = { wildberries: ["заказы", "выкупы", "отмены", "возвраты", "финансовый отчет"], "yandex-market": ["заказы", "остатки"], "ozon-ads": ["кампании", "показы", "клики", "расходы", "заказы"], ozon: ["продажи", "заказы", "остатки", "начисления", "возвраты"], mpstats: ["ниши", "продажи по дням", "сезон по месяцам", "продавцы и топ-10", "карточки товаров"] };
// connLast — последний обмен кабинетов: читается при открытии страницы, перерисовки после кнопок его не перечитывают (ревью #628).
let connLast = {}, connSeq = 0;
const capabilityStatus = {
  available: "Доступно",
  disabled: "Выключено",
  denied: "Без доступа",
  missing: "Не настроено",
  unavailable: "Временно недоступно",
  unsupported: "Не поддерживается",
};
function capabilityScope(op, row) {
  const allowed = row.agent.status === "available";
  const editable = allowed || (!row.offline && row.agent.status === "denied");
  const id = row.connection_id || row.source_id;
  const name = row.name && !folderOperation(op) ? `<strong>${esc(row.name)}</strong>` : "";
  const locate = row.agent.status !== "unsupported" && row.source_id && op.id === "search_google_drive"
    ? `<button class="btn" type="button" data-go-sec="sources" data-go-id="${esc(row.source_id)}" data-tip="К папке" data-tip-b="Открыть права этой папки в источниках.">К папке</button>` : "";
  const human = row.offline ? "Папка недоступна" : capabilityStatus[row.human.status] || capabilityStatus.unsupported;
  const agent = row.offline && allowed ? "Разрешено, папка недоступна" : capabilityStatus[row.agent.status] || capabilityStatus.unsupported;
  const chat = row.chat ? ` <span class="capability-divider">|</span> Автопоиск чата · ${capabilityStatus[row.chat.status] || capabilityStatus.unsupported}` : "";
  const allow = op.action === "plan" ? ["Разрешить предлагать", "Запретить предлагать"] : ["Разрешить агенту", "Запретить агенту"];
  const access = editable && id ? `<button class="btn" type="button" data-capability-access="${esc(op.id)}" data-scope="${esc(id)}" data-source="${esc(row.source_id || "")}" data-on="${!allowed}"${mkTip(allow[Number(allowed)], (allowed ? "Запретить агенту операцию «" : "Разрешить агенту операцию «") + op.name + "» для этого источника.")}>${allow[Number(allowed)]}</button>` : "";
  const revokeChat = row.chat?.status === "available" && id ? `<button class="btn" type="button" data-capability-access="${esc(op.id)}" data-scope="${esc(id)}" data-source="${esc(row.source_id || "")}" data-on="false" data-tip="Отключить автопоиск" data-tip-b="Чат перестанет автоматически искать здесь материалы для ответа.">Запретить автопоиск чату</button>` : "";
  const note = row.agent.next_action && !editable ? `<p class="d">${esc(row.agent.next_action)}</p>` : "";
  return `<li class="capability-scope"><div>${name}<p class="d">Вы · ${human} <span class="capability-divider">|</span> Агент${row.chat ? " MCP" : ""} · ${agent}${chat}</p>${note}</div>${access || revokeChat || locate ? `<div class="mk-cn-acts">${access}${revokeChat}${locate}</div>` : ""}</li>`;
}
function capabilityProperties(schema) {
  return Object.entries(schema?.properties || {}).map(([name, p]) =>
    `<li><code>${esc(name)}</code> (${esc(p.type)}) — ${esc(p.description)}</li>`).join("");
}
function unsupportedCapabilityCard(operation) {
  const version = Number.isSafeInteger(operation?.version) ? fmt(operation.version) : "не указана";
  return `<section class="mk-cn-card capability-card">
    <h4 data-tip="Версия операции" data-tip-b="Для управления доступом потребуется обновление DVK.">${esc(operation?.name || "Возможность")}</h4>
    <p class="d" role="status"><strong>Требуется обновление DVK</strong>. Описание и управление доступом станут доступны в совместимой версии.</p>
    <details class="capability-details">
      <summary data-tip="Технические сведения" data-tip-b="Показать идентификатор и версию операции.">Технические сведения</summary>
      <p class="d">Операция <code>${esc(operation?.id || "—")}</code> · версия ${version}</p>
    </details>
  </section>`;
}
let folderCatalog = {};
let folderRequest = 0;

async function readFolderRights() {
  const app = native();
  const request = ++folderRequest;
  if (!app?.CapabilityCatalog) { folderCatalog = {}; return; }
  try {
    const rows = await app.CapabilityCatalog();
    if (request === folderRequest) folderCatalog = { rows };
  } catch (error) {
    if (request === folderRequest) folderCatalog = { error: errText(error) };
  }
}

const folderOperation = op => op.version === 1 && ["read_pdf_page", "copy_local_file"].includes(op.id);

function sourceRights(source, open = new Set()) {
  if (!native()?.CapabilityCatalog) return "";
  if (source.kind === "server" || source.kind === "catalog") {
    const text = source.kind === "server"
      ? "При поиске агент передает запрос на включенный сервер. Доступ к результатам определяет сервер."
      : "Агент может искать и читать записи. Если у него есть прямой доступ к каталогу, он сохранится и после выключения источника.";
    const searchStatus = source.enabled !== source._was || source._orig !== target(source)
      ? "изменится после сохранения" : source.enabled ? "включен" : "выключен";
    return `<details class="source-rights"><summary data-tip="Права агента" data-tip-b="Разверните список, чтобы узнать, что агенту доступно в этом источнике.">Права агента</summary>
      <p>Поиск в DVK · ${searchStatus}</p><p class="muted">${text}</p></details>`;
  }
  if (source.kind === "gdrive") {
    const drive = folderCatalog.rows?.find(entry => entry.operation.id === "search_google_drive");
    const scope = drive?.scopes.find(row => row.source_id === source.id && row.connection_id === source.conn);
    const status = scope && drive.operation.version === 1 ? capabilityStatus[scope.agent.status] : "";
    return `<details class="source-rights"><summary data-tip="Права агента" data-tip-b="Разверните список, чтобы узнать, что агенту доступно в этом источнике.">Права агента</summary><p class="muted">${status ? "Поиск · " + status + ". " : ""}Право поиска действует на все подключенные папки аккаунта Google.</p></details>`;
  }
  if (source.kind !== "folder") return "";
  if (!source.id || source._orig !== target(source) || source.enabled !== source._was) {
    return '<p class="source-rights muted">Права можно настроить после сохранения источника.</p>';
  }
  const rows = [];
  for (const {operation, scopes} of folderCatalog.rows || []) {
    if (!folderOperation(operation)) continue;
    const scope = scopes.find(row => row.source_id === source.id);
    if (scope) rows.push({operation, scopes: [{...scope, name: label(source), offline: source.state === "missing"}]});
  }
  const cards = capabilityCards({rows, error: folderCatalog.error}, open, true);
  return cards ? `<details class="source-rights"><summary data-tip="Права агента" data-tip-b="Разверните список, чтобы узнать, что агенту доступно в этом источнике.">Права агента</summary>${cards}</details>` : "";
}

function capabilityCards(state, open, local = false) {
  if (state.error) return `<section class="mk-cn-card capability-panel"><h4 data-tip="Права доступа" data-tip-b="Повторите загрузку, чтобы увидеть доступные агенту действия.">Встроенные возможности</h4><p class="d" role="status">${esc(state.error)}</p><button class="btn" type="button" data-capability-retry data-tip="Повторить" data-tip-b="Заново запросить список операций и прав доступа.">Повторить</button></section>`;
  if (!state.rows?.length) return "";
  const heading = local ? "" : '<div class="storage-actions capability-heading"><h4 id="capability-head" data-tip="Встроенные возможности" data-tip-b="Сравните свои права с правами агента и чата для каждого источника.">Встроенные возможности</h4><button class="btn task-help" type="button" data-task-help="capabilities" data-tip="Как настроить права" data-tip-b="Открыть инструкцию по доступу агента и чата к данным.">Как настроить права</button></div>';
  return `<section class="capability-panel">${heading}<div class="capability-grid">${state.rows.map(({ operation: op, scopes }) => {
    if (op?.version !== 1) return unsupportedCapabilityCard(op);
    const network = op.action === "plan" ? "Агент может подготовить план для этой папки. Копирование запускаете вы в DVK." : op.network ? "В Google передается запрос. Разрешение действует для всех подключенных папок этого аккаунта." : "DVK читает файл на устройстве. Разрешение действует на эту папку.";
    const prerequisites = (op.prerequisites || []).map((step) => `<li>${esc(step)}</li>`).join("");
    const sourceButton = scopes.some((row) => row.human.status === "missing" && (row.connection_id || op.local_file)) ?
      `<button class="btn" type="button" data-capability-sources data-tip="Источники" data-tip-b="Перейти к папкам и серверам, чтобы настроить доступ.">Открыть источники</button>` : "";
    const googleButton = scopes.some((row) => row.human.status === "missing" && !row.connection_id) && op.network ?
      `<button class="btn" type="button" data-capability-google data-tip="Google Диск" data-tip-b="Открыть форму входа в Google для поиска в папках Диска.">Подключить Google Диск</button>` : "";
    return `<section class="mk-cn-card capability-card"><h4${mkTip(op.name, network)}>${esc(op.name)}</h4><p class="d">${network}</p>
      <ul class="capability-scopes">${scopes.map((row) => capabilityScope(op, row)).join("")}</ul>
      <div class="mk-cn-acts">${sourceButton}${googleButton}</div>
      <details class="capability-details" data-capability-details="${esc(op.id)}"${open.has(op.id) ? " open" : ""}>
        <summary data-tip="Форматы и технические сведения" data-tip-b="Показать форматы файлов, входные данные и требования к операции.">Форматы и технические сведения</summary>
        <p class="d">Операция <code>${esc(op.id)}</code> · версия ${fmt(op.version)} · ${op.action === "plan" ? "план с подтверждением" : "только чтение"}</p>
        ${op.tools?.length ? `<p class="d">Команды ${esc(op.tools.join(", "))}</p>` : ""}
        <p class="d">Форматы ${esc((op.formats || []).join(", "))}</p>
        <h5 data-tip="Условия доступа" data-tip-b="Проверьте эти условия, если операция недоступна.">Что потребуется</h5><ul>${prerequisites}</ul>
        <h5 data-tip="Входные данные" data-tip-b="Поля, которые агент передает при вызове операции.">Вход</h5><ul>${capabilityProperties(op.input)}</ul>
        <h5 data-tip="Результат операции" data-tip-b="Данные, которые операция может вернуть агенту.">Результат</h5><ul>${capabilityProperties(op.output)}</ul>
        <h5 data-tip="Область доступа агента" data-tip-b="Сверьте, для каких папок и подключений действует разрешение.">Область доступа агента</h5><ul>${scopes.map((row) => `<li>${esc(row.name || "Без источника")} <code>${esc([row.source_id, row.connection_id, row.agent.status].filter(Boolean).join(" · "))}</code></li>`).join("")}</ul>
      </details></section>`;
  }).join("")}</div></section>`;
}
async function refreshFolderRights(button) {
  const row = button.closest(".src-row");
  const previous = row.querySelector(".source-rights");
  const open = new Set(Array.from(previous.querySelectorAll("[data-capability-details][open]"), el => el.dataset.capabilityDetails));
  await readFolderRights();
  if (!previous.isConnected) return;
  previous.outerHTML = sourceRights(byKey(row.dataset.key), open);
  const details = row.querySelector("details.source-rights");
  if (details) details.open = true;
}

async function setCapabilityAccess(button) {
  setBusy(true);
  try {
    await updateCapabilityAccess(button);
  } finally {
    setBusy(false);
  }
  const { capabilityAccess: key, scope: id, source: sourceID } = button.dataset;
  const controls = panel.querySelectorAll("[data-capability-access]");
  Array.from(controls).find(x => x.dataset.capabilityAccess === key && x.dataset.scope === id && x.dataset.source === sourceID)?.focus();
}
async function updateCapabilityAccess(button) {
  const view = panel.dataset.view;
  const { capabilityAccess: operation, scope, on } = button.dataset;
  button.disabled = true;
  try {
    await native().SetCapabilityAccess(operation, scope, on === "true");
    const enabled = operation === "copy_local_file" ? "Агенту разрешено предлагать копирование" : "Агенту разрешено чтение";
    toast(on === "true" ? enabled : "Доступ агента отключен", "");
  } catch (error) {
    toast("Доступ не изменен", errText(error), null, "bad");
  }
  if (view === "sources") {
    if (button.isConnected) await refreshFolderRights(button);
  } else {
    await renderConnections();
  }
}
const openTelegramConnection = initTelegramConnection($("#conn-telegram-grid"), native,
  (message, bad) => toast("Telegram", " · " + message, null, bad ? "bad" : "info", "settings"),
  () => marketAttention.refreshTelegram(),
  () => { closeSettings(); openHelpMarket("attention"); $("#attention-telegram").open = true; });
async function renderConnections(fresh) {
  void openTelegramConnection();
  const list = $("#conn-saved"), seq = ++connSeq;
  if (!native() || !native().Connections) {
    if (adsCredentialEdit) adsCredentialAdd.closest(".conn-service").append(adsCredentialForm);
    list.innerHTML = `<p class="muted">Подключения видны в окне приложения.</p>`; return; }
  let rows = [];
  const catalog = native().CapabilityCatalog ?
    native().CapabilityCatalog().then(rows => ({ rows }), error => ({ error: errText(error) })) : {};
  try { rows = (await native().Connections()) || []; } catch (e) {
    if (seq === connSeq) {
      if (adsCredentialEdit) adsCredentialAdd.closest(".conn-service").append(adsCredentialForm);
      list.innerHTML = `<p class="muted">${esc(errText(e))}</p>`;
    }
    return;
  }
  const capabilities = await catalog;
  if (capabilities.rows) capabilities.rows = capabilities.rows.filter(entry => !folderOperation(entry.operation));
  if (fresh && native().MarketsOzonLoadInfo) {
    const next = {};
    await Promise.all(rows.filter((r) => r.kind === "ozon").map(async (r) => { next[r.id] = await native().MarketsOzonLoadInfo(r.id).catch(() => null); }));
    connLast = next;
  }
  if (seq !== connSeq) return; // пока ждали, началась перерисовка новее: старый снимок ее не затирает
  setChatConns(rows); // ряд «ищет в» чата видит разрешение сразу
  const last = connLast;
  const shop = tabKeys().includes("module:markets");
  const chips = (xs, off) => (xs.length ? `<div class="mk-cn-chips">${xs.map((x) => `<span class="mk-cn-chip${off ? " off" : ""}">${esc(x)}</span>`).join("")}</div>` : "");
  const pill = (t, cls) => `<span class="mk-cn-st ${cls}">${esc(t)}</span>`;
  const card = (r) => {
    const server = r.kind === "kbserver";
    const ck = server ? null : connChecks[r.id];
    const on = !server && (r.ok || ck?.ok) && (!r.own || r.enabled);
    const checkFailed = ck?.ok === false || Boolean(ck?.busy && ck.note);
    const what = r.kind === "mpstats" ? "цифры ниш и рынка из MPStats"
      : r.kind === "yandex-market" ? "сводку заказов и остатки по SKU" : "цифры магазина";
    const share = CHAT_CONN[r.kind] ? `<button class="btn" data-conn-share="${esc(r.id)}" data-on="${!r.share}"${mkTip(r.share ? "Чату разрешено" : "Чату запрещено", r.share ? `модель чата видит ${what}, они уходят ее провайдеру; нажмите — запретить` : `модель чата не видит ${what}; нажмите — разрешить: ${r.kind === "mpstats" ? "категории и продажи рынка" : r.kind === "yandex-market" ? "сводка заказов и остатки по SKU" : "названия товаров, заказы и продажи"} уйдут провайдеру модели`)}>${r.share ? "Чату: запретить" : "Чату: разрешить"}</button>` : "";
    const chk = `<button class="btn" data-conn-check="${esc(r.id)}"${ck?.busy ? " disabled" : ""}${mkTip("Проверить", CONN_CHECK_HINT[r.kind] || "Проверить, отвечает ли сервис и принимает ли сохраненный доступ.")}>Проверить</button>`;
    const go = r.kind === "yandex-market" && shop && r.enabled
      ? `<button class="btn" data-conn-yandex-shop="${esc(r.id)}" data-tip="Открыть магазин" data-tip-b="Перейти в «Маркеты» с этим магазином Яндекс Маркета.">Открыть магазин</button>`
      : r.kind === "ozon" && shop && r.enabled ? `<button class="btn" data-conn-shop="${esc(r.id)}"${mkTip("Открыть «Магазин»", "«Маркеты» → «Магазин» с этим кабинетом")}>Открыть «Магазин»</button>` : "";
    const phones = r.kind === "kbserver" && r.ok ? `<button class="btn"${connPhones[r.id]?.busy ? " disabled" : ""} data-conn-phones="${esc(r.id)}"${mkTip("Телефоны", "чат DVK с телефона через ящик этого kb-сервера: привязать QR-кодом, посмотреть, отвязать")}>Телефоны</button>` : "";
    const sellerReplace = r.kind === "ozon" && native()?.ReplaceOzonSellerKey
      ? `<button class="btn" type="button" data-conn-ozon-replace="${esc(r.id)}" aria-haspopup="dialog" aria-controls="conn-ozon-key-dialog"${mkTip("Заменить ключ", "Проверим новый ключ того же кабинета. Если Ozon его примет, сохраним ключ, а история и настройки кабинета останутся на месте.")}>Заменить ключ</button>` : "";
    const adsReplace = r.kind === "ozon-ads" ? `<button class="btn" type="button" data-conn-ads-replace="${esc(r.id)}" data-tip="Заменить ключ" data-tip-b="Открыть форму замены ключа Ozon Рекламы. После сохранения кабинет будет использовать новый ключ." aria-expanded="${adsCredentialEdit?.id === r.id}" aria-controls="conn-ozon-ads">Заменить ключ</button>` : "";
    const acts = r.own
      ? `${chk}${share}${go}${sellerReplace}${adsReplace}`
      : `${chk}${phones}<button class="btn" data-go-sec="${esc(r.section)}" data-go-id="${esc(r.id)}"${mkTip("Изменить", "открыть раздел, где подключение правится")}>Изменить</button>`;
    const status = server
      ? `<span class="mk-cn-st" data-tip="Проверка сервера" data-tip-b="DVK запрашивает состояние сервера и число записей для поиска." data-server-state="${esc(r.id)}" data-address="${esc(r.detail)}" role="status">проверяется</span>`
      : checkFailed
      ? '<span class="mk-cn-st bad" data-tip="Проверка не прошла" data-tip-b="Посмотрите причину под карточкой и проверьте доступ еще раз.">ошибка проверки</span>'
      : `<span class="mk-cn-st ${on ? "ok" : ""}"${mkTip(r.status, r.detail)}>${esc(on ? "подключен" : r.status)}</span>`;
    const access = server ? `<p class="d">Авторизация · ${esc(r.status)}</p>` : "";
    const ckLine = (ck?.busy ? '<p class="mk-cn-last" role="status">Проверяю…</p>' : "") +
      (ck?.note ? (ck.ok
        ? `<p class="mk-cn-last conn-check ok" role="status">✓ ${esc(ck.note)}</p>`
        : `<div class="dvk-inline-error"><div class="dvk-inline-error-copy" role="status"><span class="dvk-inline-error-icon" aria-hidden="true">!</span><div><strong>Не удалось проверить подключение</strong><p>${esc(ck.note)}</p></div></div><button class="btn dvk-inline-error-dismiss" type="button" data-conn-dismiss-check="${esc(r.id)}" data-tip="Скрыть ошибку" data-tip-b="Убрать сообщение. Для повторного запроса нажмите «Проверить».">Скрыть ошибку</button></div>`) : "");
    const l = last[r.id];
    const ex = r.kind !== "ozon" || !l ? "" : `<p class="mk-cn-last">${l.loadedAt ? `Последний обмен: ${esc(l.loadedAt)} · ${fmt(l.products)} ${plural(l.products, "товар", "товара", "товаров")}${l.windowFrom ? " с " + esc(l.windowFrom.split("-").reverse().join(".")) : ""}` : "Еще не загружался: «Маркеты» → «Магазин» → «Загрузить из Ozon»"}</p>`;
    const confirm = connConfirm === r.id ? `<p class="conn-confirm">Удалить «${esc(r.name)}»? ${CONN_DEL_NOTE[r.kind] || CONN_DEL_NOTE.google}
      <button class="btn" ${mkTip("Удалить подключение", CONN_DEL_NOTE[r.kind] || CONN_DEL_NOTE.google)} data-conn-del-yes="${esc(r.id)}">Удалить</button><button class="btn" data-conn-del-no data-tip="Отмена" data-tip-b="Оставить подключение и сохраненный ключ.">Отмена</button></p>` : "";
    return `<div class="mk-cn-card${on && !checkFailed ? " on" : ""}${r.own && !r.enabled ? " off" : ""}" tabindex="0"${mkTip(r.name, CONN_ABOUT[r.kind] || r.detail)} data-conn-name="${esc(r.name)}" data-conn-id="${esc(r.id)}">
    <h4><i class="dot ${checkFailed ? "bad" : on ? "ok" : ""}"></i>${CONN_HEAD[r.kind] ? `${CONN_HEAD[r.kind]} · ` : ""}${esc(r.name)}${CONN_HEAD[r.kind] ? "" : ` <small>${esc(CONN_KIND[r.kind] || r.kind)}</small>`} ${status}</h4>${access}
    <p class="d${CONN_ABOUT[r.kind] ? "" : " clip"}">${esc(CONN_ABOUT[r.kind] || r.detail)}</p>${chips(CONN_GIVES[r.kind] || [])}
    <p class="d conn-uses clip">${CONN_ABOUT[r.kind] && /Client-Id \S+/.test(r.detail) ? esc(r.detail.match(/Client-Id \S+/)[0]) + " · " : ""}использует: ${esc((r.usedBy || []).join(", ") || "—")}</p>${ex}${ckLine}
    <div class="mk-cn-acts">${acts}</div>${phonesPanel(r.id)}${!r.own ? "" : `<div class="conn-quiet"><button class="lnk" data-conn-toggle="${esc(r.id)}" data-on="${!r.enabled}"${mkTip(r.enabled ? "Выключить" : "Включить", r.enabled ? "окно перестанет ходить сюда; ключ останется в Связке ключей" : "окно снова будет пользоваться подключением")}>${r.enabled ? "Выключить" : "Включить"}</button><button class="lnk bad" data-conn-del="${esc(r.id)}"${mkTip("Удалить", "подключение и его ключ сотрутся из Связки ключей; спросим еще раз")}>Удалить</button></div>`}${confirm}</div>`;
  };
  const stub = (h, st, cls, d, xs, add) => `<div class="mk-cn-card" tabindex="0"${mkTip(h, d)}><h4><i class="dot ${cls === "file" ? "file" : ""}"></i>${h} ${pill(st, cls)}</h4><p class="d">${d}</p>${chips(xs, true)}<div class="mk-cn-acts">${add}</div></div>`;
  const openCaps = new Set(Array.from(list.querySelectorAll("details[open][data-capability-details]"), (el) => el.dataset.capabilityDetails));
  const pending = dirty() ? '<p class="capability-panel muted" role="status">Изменения источников еще не применены. Здесь показаны сохраненные подключения. <button class="btn" data-capability-sources data-tip="Источники" data-tip-b="Перейти к папкам и серверам, чтобы настроить доступ.">К изменениям</button></p>' : "";
  for (const card of $("#conn-list").querySelectorAll("[data-conn-service]")) {
    const kind = { wb: "wildberries", yandex: "yandex-market" }[card.dataset.connService] || card.dataset.connService;
    const count = rows.filter(r => r.kind === kind && r.own).length;
    card.querySelector("[data-draft-status]").textContent = count ? "добавлено: " + count : "не подключен";
    const trigger = card.querySelector("[aria-controls]");
    trigger.textContent = count ? "Добавить" : "Подключить";
    trigger.dataset.tip = trigger.textContent + " · " + (card.dataset.tip || CONN_KIND[kind] || kind);
  }
  const adsFocus = adsCredentialForm.contains(document.activeElement) ? document.activeElement : null;
  const selection = adsFocus instanceof HTMLInputElement && adsFocus.selectionStart !== null
    ? [adsFocus.selectionStart, adsFocus.selectionEnd, adsFocus.selectionDirection] : null;
  if (adsCredentialEdit) adsCredentialAdd.closest(".conn-service").append(adsCredentialForm);
  list.innerHTML = pending + capabilityCards(capabilities, openCaps) + rows.map(card).join("") +
    (shop ? stub("Файлы аналитики", "вручную", "file", "Выгрузки MPStats и похожих сервисов (xlsx, csv): продажи ниши и конкурентов. Окно узнает колонки само и спросит, если не узнало.", [], `<button class="btn" type="button" data-conn-file data-tip="Открыть выгрузку" data-tip-b="Выбрать файл XLSX или CSV с продажами для анализа в «Маркетах».">Открыть выгрузку…</button>`) : "");
  if (adsCredentialEdit && !rows.some(r => r.id === adsCredentialEdit.id)) showOzonAdsForm(false);
  if (adsCredentialEdit) {
    placeAdsForm();
    if (adsFocus) {
      adsFocus.focus({ preventScroll: true });
      if (selection) adsFocus.setSelectionRange(...selection);
    }
  }
  if (list.querySelector("[data-server-state]")) loadServerStates();
  connClipTips();
  dropStaleTip();
}
// phonesPanel: телефоны kb-сервера (#622). QR — картинка от Go: токен телефона и
// ключ чата в окно текстом не приходят.
function phonesPanel(id) {
  const p = connPhones[id];
  if (!p) return "";
  const off = p.busy ? " disabled" : ""; // пока идет запрос, панель не трогают: второй щелчок — второй запрос (ревью #633)
  const rows = (p.list || []).map((x) => {
    const dev = `data-device="${esc(x.device)}"`;
    // «Переименовать»: Safari iPhone модель не сообщает — имя дает человек (владелец 16.11).
    const editing = p.renaming === x.device;
    const name = editing
      ? `<input class="conn-phone-name" data-phone-name-in="${esc(id)}" data-esc-own ${dev}${off} maxlength="40" value="${esc(p.nameDraft ?? x.name ?? "")}" placeholder="Например: iPhone Анастасии" aria-label="Имя телефона"${mkTip("Имя телефона", "до 40 знаков; хранится на kb-сервере и видно в окнах с этим токеном. Enter — сохранить, Esc — отмена")}>`
      : `<span${mkTip(x.name || "Телефон без имени", x.name ? "имя по браузеру телефона или данное вами; поменять — «Переименовать»" : "телефон еще не входил, и браузер его не назвал; дайте имя — «Переименовать»")}>${esc(x.name || "Телефон")}</span>`;
    const acts = editing
      ? `<button class="btn primary conn-phone-btn" type="button"${off} data-phone-rename-save="${esc(id)}" ${dev}${mkTip("Сохранить", "имя запишется на kb-сервер; следующие входы телефона его не перепишут")}>Сохранить</button><button class="btn conn-phone-btn" type="button"${off} data-phone-rename-cancel="${esc(id)}"${mkTip("Отмена", "оставить прежнее имя")}>Отмена</button>`
      : `${x.seenUnknown ? "" : `<button class="btn conn-phone-btn" type="button"${off} data-phone-rename="${esc(id)}" ${dev}${mkTip("Переименовать", "имя хранится на kb-сервере и видно в окнах с этим токеном; входы телефона его не перепишут")}>Переименовать</button>`}<button class="btn conn-phone-off" type="button"${off} data-phone-revoke="${esc(id)}" ${dev}${mkTip("Отвязать", "токен телефона перестанет открывать ящик сразу; отвязан последний — ключ чата сотрется, следующий телефон получит новый")}>Отвязать</button>`;
    // Части строки не рвутся внутри («16.11.2026 12:01» целиком), перенос — между ними.
    const seen = x.seen ? "заходил " + x.seen : x.seenUnknown ? "вход неизвестен" : "ожидает первого входа";
    const meta = [seen, "код создан " + x.at].map((t) => `<span>${esc(t)}</span>`).join(" · ");
    const metaTip = x.seen ? mkTip("Последний вход", "когда телефон в последний раз открывал чат; сервер отмечает вход не чаще раза в 5 минут")
      : x.seenUnknown ? mkTip("Вход неизвестен", "kb-сервер старой версии или не прочитал записи о входах: телефон может работать — проверьте чат на нем. Имя и вход появятся после обновления сервера")
      : mkTip("Ждет первого входа", "QR-код показан, но телефон по нему еще не открыл чат. Не пригодился — «Отвязать»");
    return `<li><div class="conn-phone-who">${name}<small${metaTip}>${meta}</small></div><div class="conn-phone-acts">${acts}</div></li>`;
  }).join("");
  return `<div class="conn-phones">
    <p class="d">Телефон отправляет вопросы, а компьютер отвечает. Переписка зашифрована.</p>
    <details class="conn-phone-help"><summary data-tip="Какие чаты видны на телефоне" data-tip-b="Разверните, чтобы узнать, какая часть истории доступна на телефоне.">Какие чаты видны на телефоне</summary><p class="d">На телефоне доступны 50 последних чатов окна. Старые чаты остаются на компьютере, в том числе начатые до появления синхронизации.</p></details>
    ${p.err ? `<p class="conn-check bad" role="status">✕ ${esc(p.err)}</p>` : ""}${p.done ? `<p class="conn-check${p.confirmed ? " ok" : ""}" role="status">${esc(p.done)}</p>` : ""}${p.busy ? `<p class="conn-check" role="status">${esc(p.busy)}</p>` : ""}
    ${p.list ? (rows ? `<ul class="conn-phone-list">${rows}</ul>` : `<p class="d">Привязанных телефонов нет.</p>`) : ""}
    ${p.qr ? `<div class="conn-qr"><img src="${esc(p.qr)}" alt="QR-код привязки телефона"><p class="d">Отсканируйте QR. Для уведомлений на iPhone скопируйте ссылку и вставьте ее в DVK с экрана «Домой».</p><div class="conn-phone-acts">${native()?.MailCopyPhoneLink && p.qrDevice ? `<button class="btn" type="button"${off} data-phone-link-copy="${esc(id)}" data-tip="Скопировать ссылку" data-tip-b="Вставьте ссылку в DVK на телефоне, чтобы привязать его для уведомлений.">Скопировать ссылку привязки</button>` : ""}<button class="btn" type="button"${off} data-phone-qr-hide="${esc(id)}" data-tip="Скрыть код" data-tip-b="Убрать QR-код с экрана. Уже подключенные телефоны сохранят доступ.">Скрыть код</button></div></div>` : ""}
    <div class="mk-cn-acts"><button class="btn primary" type="button"${off} data-phone-pair="${esc(id)}" data-tip="Подключить телефон" data-tip-b="Создать QR-код для доступа к чату с телефона.">Подключить телефон</button><button class="btn" type="button"${off} data-phones-close="${esc(id)}" data-tip="Свернуть" data-tip-b="Закрыть список телефонов и сохранить их доступ к чату.">Свернуть</button></div>
  </div>`;
}
// watchPairing: пока виден QR, раз в 3 с спрашивает список телефонов; новый
// телефон вошел — QR убирается (в нем ключ чата) и окно говорит, какой телефон
// привязан. Перерисовка — только на исходе: опрос не дергает панель под курсором.
// Молча окно не бросает: за 10 минут входа нет — код скрывается; сервер не
// прочитал входы — окно говорит, что скрыть код надо самому (ревью #652).
const PAIR_WATCH_MS = 3000, PAIR_WATCH_MAX_MS = 10 * 60_000;
function hidePhoneCode(id) {
  const panel = connPhones[id];
  if (!panel?.qrDevice) return;
  native()?.MailDiscardPhoneLink?.(id, panel.qrDevice)?.catch(() => {});
  Object.assign(panel, { qr: "", qrDevice: "", waitFor: "" });
}
function watchPairing(id, device, started) {
  setTimeout(async () => {
    const still = () => connPhones[id]?.qr && connPhones[id].waitFor === device;
    if (!still()) return;
    if (Date.now() - started > PAIR_WATCH_MAX_MS) {
      hidePhoneCode(id);
      connPhones[id].done = "Код скрыт: за 10 минут телефон не вошёл. Запись ожидает входа в списке.";
      return renderConnections();
    }
    let list = null;
    try { list = (await native().MailPhones(id)) || []; } catch { /* сеть мигнула — следующий круг */ }
    if (!still()) return;
    const row = list?.find((x) => x.device === device);
    if (list && !row) { // отвязали в другом окне или users revoke: ждать нечего, код не нужен (ревью #652)
      hidePhoneCode(id);
      Object.assign(connPhones[id], { list, done: "Код скрыт: доступ по нему отозван." });
      return renderConnections();
    }
    if (row?.seenUnknown) {
      const panel = connPhones[id];
      if (!panel.seenUnknown) {
        Object.assign(panel, { list, seenUnknown: true, done: "Первый вход пока не подтверждён. Скрыть код можно вручную." });
        renderConnections();
      }
      return watchPairing(id, device, started);
    }
    if (!row?.seen) return watchPairing(id, device, started);
    hidePhoneCode(id);
    Object.assign(connPhones[id], { list, confirmed: true, done: "✓ Телефон подключился: " + (row.name || row.device) });
    renderConnections();
  }, PAIR_WATCH_MS);
}

// loadPhones reads the list; ошибку действия, которое его вызвало (привязка,
// отвязка), не стирает: ее сбрасывает только следующее действие (ревью #633).
async function loadPhones(id) {
  let list = null, err = "";
  try { list = (await native().MailPhones(id)) || []; } catch (e) { err = errText(e); }
  const p = connPhones[id];
  if (!p) return; // панель свернули, пока ждали
  p.list = list ?? p.list;
  p.err = p.err || err;
  p.busy = "";
  return renderConnections();
}
// savePhoneName sends the typed name; отказ (длинное, пустое) оставляет поле
// открытым с набранным — человек правит, а не набирает заново.
async function savePhoneName(id, device) {
  const p = connPhones[id];
  if (!p) return;
  // Поле своей панели: открыты могут быть «Телефоны» нескольких серверов (ревью #652).
  const field = () => [...document.querySelectorAll("#conn-list [data-phone-name-in]")].find((el) => el.dataset.phoneNameIn === id);
  const name = p.nameDraft ?? field()?.value ?? "";
  Object.assign(p, { busy: "сохраняю имя…", err: "", nameDraft: name });
  renderConnections();
  try {
    await native().MailRenamePhone(id, device, name);
    Object.assign(p, { renaming: "", nameDraft: null });
  } catch (err) { p.err = errText(err); }
  await loadPhones(id);
  if (p.renaming) field()?.focus();
}
$("#conn-list").addEventListener("input", (e) => {
  const input = e.target.closest("[data-phone-name-in]");
  if (input && connPhones[input.dataset.phoneNameIn]) connPhones[input.dataset.phoneNameIn].nameDraft = input.value;
});
$("#conn-list").addEventListener("keydown", (e) => {
  const input = e.target.closest("[data-phone-name-in]");
  if (!input || input.disabled) return;
  const id = input.dataset.phoneNameIn;
  if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); savePhoneName(id, input.dataset.device); } // isComposing: Enter подтверждает слово IME, а не имя
  else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); Object.assign(connPhones[id], { renaming: "", nameDraft: null }); renderConnections(); }
});
// connClipTips: длинный адрес или список — одна строка с «…», целиком в подсказке (отзыв 15.11);
// меряется при показе и при смене размера окна: скрытая страница ширины не имеет (ревью #628).
function connClipTips() {
  for (const el of document.querySelectorAll("#conn-list .clip")) {
    if (el.scrollWidth > el.clientWidth) Object.assign(el.dataset, { tip: el.classList.contains("conn-uses") ? "Использует" : "Адрес", tipB: el.textContent.trim() });
    else { delete el.dataset.tip; delete el.dataset.tipB; }
  }
}
addEventListener("resize", () => { if (panel.dataset.view === "conn") connClipTips(); });
// connMarkets closes the settings and opens «Маркеты» on tab.
function connMarkets(tab) {
  closeSettings();
  pickTab("module:markets");
  mkTab(tab);
}
// connShop opens «Магазин» with cabinet id: «Магазин» открывается заново с этим кабинетом (ревью #628).
function connShop(id) {
  try { localStorage.setItem(SH_KEY, "ozon:" + id); } catch { /* без хранилища откроется прежний */ }
  sh.first = true;
  connMarkets("shop");
}
async function openConnection(sec, id) {
  await openSettings(sec);
  if (sec === "chat") {
    $("#chat-key").closest("details").open = true; // раздел «Модель» мог быть свернут
    return focusSoon("#chat-key");
  }
  if (sec !== "sources") return;
  const s = draft.sources.find((x) => x.id === id);
  if (s) return startEdit(s._key);
  showError("Этого источника нет в несохраненном списке — сохраните или отмените правки, и строка найдется.");
}
$("#conn-list").addEventListener("click", async (e) => {
  const access = e.target.closest("[data-capability-access]");
  if (access) return setCapabilityAccess(access);
  if (e.target.closest("[data-capability-retry]")) return renderConnections();
  if (e.target.closest("[data-capability-sources]")) return openSettings("sources");
  if (e.target.closest("[data-capability-google]")) {
    if ($("#conn-google").hidden) $("#conn-add-google").click();
    else $("#conn-g-id").focus();
    return;
  }
  const b = e.target.closest("[data-go-sec]");
  if (b) return openConnection(b.dataset.goSec, b.dataset.goId);
  const t = e.target.closest("[data-conn-toggle]");
  const name = e.target.closest("[data-conn-name]")?.dataset.connName || "подключение";
  const cab = e.target.closest("[data-conn-shop]");
  if (cab) { hideTip(); return connShop(cab.dataset.connShop); }
  if (e.target.closest("[data-conn-file]")) { hideTip(); connMarkets("niche"); return void $("#mk-open").click(); }
  const sellerReplace = e.target.closest("[data-conn-ozon-replace]");
  if (sellerReplace) {
    hideTip();
    return openOzonSellerKey(sellerReplace.dataset.connOzonReplace, name);
  }
  const adsReplace = e.target.closest("[data-conn-ads-replace]");
  if (adsReplace) {
    hideTip();
    if (!$("#conn-ozon-ads button[type=submit]").disabled) showOzonAdsForm(true, { id: adsReplace.dataset.connAdsReplace, name });
    return;
  }
  const ph = e.target.closest("[data-conn-phones]");
  if (ph) {
    const id = ph.dataset.connPhones;
    hideTip();
    if (connPhones[id]) { hidePhoneCode(id); delete connPhones[id]; return renderConnections(); }
    connPhones[id] = { busy: "читаю список телефонов…" };
    renderConnections();
    return loadPhones(id);
  }
  const close = e.target.closest("[data-phones-close]");
  if (close) {
    const id = close.dataset.phonesClose;
    hidePhoneCode(id);
    delete connPhones[id];
    return renderConnections();
  }
  const ren = e.target.closest("[data-phone-rename]");
  if (ren) {
    hideTip();
    Object.assign(connPhones[ren.dataset.phoneRename], { renaming: ren.dataset.device, nameDraft: null, err: "" });
    await renderConnections(); // перерисовка асинхронная: поле появится только после нее
    return [...document.querySelectorAll("#conn-list [data-phone-name-in]")].find((el) => el.dataset.phoneNameIn === ren.dataset.phoneRename)?.select();
  }
  const save = e.target.closest("[data-phone-rename-save]");
  if (save) return savePhoneName(save.dataset.phoneRenameSave, save.dataset.device);
  const cancel = e.target.closest("[data-phone-rename-cancel]");
  if (cancel) { Object.assign(connPhones[cancel.dataset.phoneRenameCancel], { renaming: "", nameDraft: null }); return renderConnections(); }
  const copy = e.target.closest("[data-phone-link-copy]");
  if (copy) {
    const id = copy.dataset.phoneLinkCopy, device = connPhones[id]?.qrDevice;
    if (!device) return;
    copy.disabled = true;
    try {
      await native().MailCopyPhoneLink(id, device);
      toast("Ссылка привязки скопирована", " · вставьте её в DVK на телефоне");
    } catch (error) {
      toast("Ссылка не скопирована", " · " + errText(error), null, "bad");
    } finally {
      copy.disabled = false;
    }
    return;
  }
  const hide = e.target.closest("[data-phone-qr-hide]");
  if (hide) { hidePhoneCode(hide.dataset.phoneQrHide); return renderConnections(); }
  const pair = e.target.closest("[data-phone-pair]");
  if (pair) {
    const id = pair.dataset.phonePair;
    hidePhoneCode(id);
    connPhones[id] = { ...connPhones[id], busy: "создаю код подключения…", err: "", done: "", confirmed: false, seenUnknown: false };
    renderConnections();
    let qr = "", device = "", fail = "";
    try { ({ qr, device } = await native().MailPairPhone(id)); } catch (err) { fail = errText(err); }
    if (connPhones[id]) Object.assign(connPhones[id], { qr, qrDevice: device, err: fail, waitFor: device });
    if (qr && device) watchPairing(id, device, Date.now());
    return loadPhones(id);
  }
  const rv = e.target.closest("[data-phone-revoke]");
  if (rv) {
    const id = rv.dataset.phoneRevoke;
    hideTip();
    // «✓ Телефон привязан» над пустым списком после отвязки — неправда (ревью #652).
    const was = connPhones[id]?.list?.find((x) => x.device === rv.dataset.device);
    connPhones[id] = { ...connPhones[id], busy: "отвязываю…", err: "", done: "" };
    renderConnections();
    try { await native().MailRevokePhone(id, rv.dataset.device); toast("Телефон отвязан", ` · «${was?.name || rv.dataset.device}»`, null, "info"); } catch (err) { if (connPhones[id]) connPhones[id].err = errText(err); }
    return loadPhones(id);
  }
  const dismissCheck = e.target.closest("[data-conn-dismiss-check]");
  if (dismissCheck) {
    const last = connChecks[dismissCheck.dataset.connDismissCheck];
    if (last) last.note = "";
    return renderConnections();
  }
  const ck = e.target.closest("[data-conn-check]");
  if (ck) {
    const id = ck.dataset.connCheck;
    hideTip();
    if (ck.closest(".mk-cn-card").querySelector("[data-server-state]")) {
      ck.disabled = true;
      try { await loadServerStates(true); } finally { ck.disabled = false; }
      return;
    }
    if (connChecks[id]?.busy) return;
    const previous = connChecks[id];
    const pending = { busy: true, note: previous?.ok === false ? previous.note : "" };
    connChecks[id] = pending;
    renderConnections();
    let r;
    try { r = await native().CheckConnection(id); } catch (err) { r = { ok: false, note: errText(err) }; }
    if (connChecks[id] !== pending) return;
    connChecks[id] = r;
    toast(r.ok ? "Проверено" : "Не прошла проверка", ` · «${name}»: ${r.note}`, null, r.ok ? "info" : "bad", "settings");
    return renderConnections();
  }
  try {
    const sh = e.target.closest("[data-conn-share]");
    if (sh) {
      const on = sh.dataset.on === "true";
      await native().SetOzonShare(sh.dataset.connShare, on);
      toast(name, on ? " · чату разрешено" : " · чату запрещено", null, on ? "info" : "off");
    } else if (t) {
      const on = t.dataset.on === "true";
      await native().SetConnectionEnabled(t.dataset.connToggle, on);
      toast(name, on ? " · включено" : " · выключено", null, on ? "info" : "off");
    }
    else if (e.target.closest("[data-conn-del]")) connConfirm = e.target.closest("[data-conn-del]").dataset.connDel;
    else if (e.target.closest("[data-conn-del-no]")) connConfirm = null;
    else if (e.target.closest("[data-conn-del-yes]")) { await native().RemoveConnection(e.target.closest("[data-conn-del-yes]").dataset.connDelYes); connConfirm = null; toast("Удалено", ` · «${name}» и его ключ`, null, "del"); }
    else return;
  } catch (err) { showError(errText(err)); toast("Не получилось", ` · «${name}»: ${errText(err)}`, null, "bad"); }
  renderConnections();
});
function closeDraft(id) {
  const form = $("#conn-" + id), trigger = $("#conn-add-" + id);
  draftStatus(form, "");
  form.hidden = true;
  trigger.setAttribute("aria-expanded", "false");
  if (settingsOpen() && panel.dataset.view === "conn") trigger.focus({ preventScroll: true });
}
function lockDraftFields(form, locked) {
  for (const input of form.querySelectorAll("input")) {
    if (input.type === "checkbox") input.disabled = locked;
    else input.readOnly = locked;
  }
}
function connectDraftCheck(form, probe) {
  initConnectionDraftCheck(form, probe, native, maskConnKeys, (note, bad) => toast(bad ? "Не прошла проверка" : "Подключение проверено", " · " + note, null, bad ? "bad" : "info", "settings"));
}
connectDraftCheck($("#conn-wb"), app => app.CheckWildberriesCredentials($("#conn-wb-key").value));
connectDraftCheck($("#conn-yandex"), app => {
  const fields = new FormData($("#conn-yandex"));
  return app.CheckYandexMarketCredentials(fields.get("campaign"), fields.get("key"));
});
connectDraftCheck($("#conn-mpstats"), app => app.CheckMPStatsCredentials($("#conn-m-key").value));
connectDraftCheck($("#conn-speech"), app => app.CheckSpeechCredentials($("#conn-s-url").value, $("#conn-s-key").value));
connectDraftCheck($("#conn-ozon-ads"), app => app.CheckOzonAdsCredentials(
  adsCredentialEdit?.id || "", $("#conn-ads-id").value, $("#conn-ads-secret").value));
$("#conn-google").addEventListener("input", () => draftStatus($("#conn-google"), ""));
// Маскируем введенные ключи при проверке, сохранении и закрытии настроек.
function maskConnKeys() { for (const id of ["conn-s-key", "conn-o-key", "conn-g-secret", "conn-m-key", "conn-ads-secret"]) maskKey(id); }
function showWBConnection() {
  $("#conn-wb").hidden = false;
  $("#conn-add-wb").setAttribute("aria-expanded", "true");
  focusSoon("#conn-wb-key");
}
$("#conn-add-wb").addEventListener("click", () => {
  const form = $("#conn-wb");
  if (form.hidden) return showWBConnection();
  form.hidden = true;
  $("#conn-add-wb").setAttribute("aria-expanded", "false");
});
$("#conn-wb").addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = event.currentTarget, button = form.querySelector("button[type=submit]");
  const note = $("#conn-wb-note"), app = native();
  if (button.disabled) return;
  if (!app?.AddWildberriesConnection) {
    note.textContent = "Подключения доступны в окне приложения DVK.";
    return;
  }
  const key = $("#conn-wb-key"), name = $("#conn-wb-name");
  button.disabled = key.disabled = name.disabled = true;
  draftStatus(form, "Проверяем категорию «Аналитика» в Wildberries…");
  try {
    const row = await app.AddWildberriesConnection(name.value, key.value);
    draftStatus(form, "Добавлено: " + row.name, "ok");
    name.value = key.value = "";
    closeDraft("wb");
    toast("Подключено", " · " + row.name);
    await renderConnections();
  } catch (error) {
    draftStatus(form, errText(error), "bad");
    toast("Wildberries: не добавлено", " · " + note.textContent, null, "bad", "settings");
  } finally {
    button.disabled = key.disabled = name.disabled = false;
  }
});
// showMPStatsForm opens the MPStats form (не переключает: кнопка карточки только открывает, ревью #628).
function showMPStatsForm() {
  $("#conn-mpstats").hidden = false;
  $("#conn-add-mpstats").setAttribute("aria-expanded", "true");
  focusSoon("#conn-m-key");
}
$("#conn-add-mpstats").addEventListener("click", () => {
  maskConnKeys();
  const f = $("#conn-mpstats");
  f.hidden = !f.hidden;
  $("#conn-add-mpstats").setAttribute("aria-expanded", String(!f.hidden));
  if (!f.hidden) $("#conn-m-key").focus();
});
$("#conn-mpstats").addEventListener("submit", async (e) => {
  e.preventDefault();
  maskConnKeys();
  if (!native() || !native().AddMPStatsConnection) return void ($("#conn-m-note").textContent = "Подключения меняются в окне приложения.");
  const go = $("#conn-m-go");
  if (go.disabled) return;
  go.disabled = true;
  lockDraftFields(e.currentTarget, true);
  draftStatus($("#conn-mpstats"), "Проверяю ключ в MPStats…");
  try {
    const r = await native().AddMPStatsConnection($("#conn-m-name").value, $("#conn-m-key").value, $("#conn-m-share").checked);
    $("#conn-m-note").textContent = "Ключ принят и сохранен: " + r.name + ". «Маркеты → Прогноз» и «Ниша» возьмут данные из MPStats" + (r.share ? ", чат — тоже." : ".");
    toast("Добавлено", ` · «${r.name}»: ключ MPStats принят`);
    for (const id of ["#conn-m-name", "#conn-m-key"]) $(id).value = "";
    $("#conn-m-share").checked = false;
    closeDraft("mpstats");
  } catch (err) {
    draftStatus($("#conn-mpstats"), errText(err), "bad");
    toast("Не добавлено", " · " + errText(err), null, "bad", "settings");
  } finally { go.disabled = false; lockDraftFields($("#conn-mpstats"), false); }
  renderConnections();
});
$("#conn-add-speech").addEventListener("click", () => {
  maskConnKeys();
  const f = $("#conn-speech");
  f.hidden = !f.hidden;
  $("#conn-add-speech").setAttribute("aria-expanded", String(!f.hidden));
  if (!f.hidden) $("#conn-s-url").focus();
});
$("#conn-speech").addEventListener("submit", async (e) => {
  e.preventDefault();
  const go = e.currentTarget.querySelector("[type=submit]");
  if (go.disabled) return;
  if (!native() || !native().AddSpeechConnection) return void ($("#conn-s-note").textContent = "Подключения меняются в окне приложения.");
  go.disabled = true;
  lockDraftFields(e.currentTarget, true);
  maskConnKeys();
  draftStatus(e.currentTarget, "Сохраняю подключение…");
  try {
    const app = native();
    const r = await app.AddSpeechConnection($("#conn-s-name").value, $("#conn-s-url").value, $("#conn-s-model").value, $("#conn-s-key").value);
    $("#conn-s-note").textContent = "Добавлено: " + r.name + ". Выберите его в «Чат и модель → Распознавание».";
    toast("Добавлено", ` · «${r.name}»: ${r.status}`, null, "info", "settings");
    for (const id of ["#conn-s-name", "#conn-s-url", "#conn-s-model", "#conn-s-key"]) $(id).value = "";
    closeDraft("speech");
  } catch (err) { draftStatus($("#conn-speech"), errText(err), "bad"); toast("Не добавлено", ` · Сервер распознавания: ${errText(err)}`, null, "bad", "settings"); } finally { go.disabled = false; lockDraftFields($("#conn-speech"), false); }
  maskConnKeys();
  renderConnections();
});
const ozonForm = $("#conn-ozon"), ozonCheck = $("#conn-o-check"), ozonAdd = $("#conn-o-add"), ozonNote = $("#conn-o-note");
let ozonRevision = 0, ozonBusy = false;
function invalidateOzonCheck() {
  ++ozonRevision;
  ozonNote.textContent = "";
  ozonNote.classList.remove("ok", "bad");
}
function setOzonBusy(busy) {
  ozonBusy = ozonCheck.disabled = ozonAdd.disabled = busy;
}
function showOzonForm() {
  ozonForm.hidden = false;
  $("#conn-add-ozon").setAttribute("aria-expanded", "true");
  focusSoon("#conn-o-id");
}
$("#conn-add-ozon").addEventListener("click", () => {
  if (ozonBusy) return;
  maskConnKeys();
  if (!ozonForm.hidden) {
    invalidateOzonCheck();
    ozonForm.hidden = true;
    $("#conn-add-ozon").setAttribute("aria-expanded", "false");
    return;
  }
  showOzonForm();
});
ozonForm.addEventListener("input", invalidateOzonCheck);
ozonCheck.addEventListener("click", async () => {
  if (ozonBusy) return;
  invalidateOzonCheck();
  const app = native();
  if (!app?.CheckOzonCredentials) return void (ozonNote.textContent = "Подключения проверяются в окне приложения.");
  const revision = ozonRevision;
  maskConnKeys();
  setOzonBusy(true);
  ozonNote.textContent = "Проверяю доступ к Ozon…";
  try {
    let r;
    try { r = await app.CheckOzonCredentials($("#conn-o-id").value, $("#conn-o-key").value); }
    catch { r = { ok: false, note: "Не удалось проверить подключение Ozon — попробуйте еще раз" }; }
    if (revision !== ozonRevision) return;
    ozonNote.textContent = r.note;
    ozonNote.classList.add(r.ok ? "ok" : "bad");
    toast(r.ok ? "Проверено" : "Не прошла проверка", " · " + r.note, null, r.ok ? "info" : "bad", "settings");
  } finally { setOzonBusy(false); }
});
ozonForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  if (ozonBusy) return;
  ozonNote.classList.remove("ok", "bad");
  if (!native()?.AddOzonConnection) return void (ozonNote.textContent = "Подключения меняются в окне приложения.");
  const key = $("#conn-o-key").value;
  setOzonBusy(true);
  lockDraftFields(ozonForm, true);
  maskConnKeys();
  try {
    ozonNote.textContent = "Проверяю доступ к Ozon…";
    const app = native();
    const r = await app.AddOzonConnection($("#conn-o-name").value, $("#conn-o-id").value, key, $("#conn-o-share").checked);
    ++ozonRevision;
    ozonNote.textContent = "Добавлено: " + r.name + ". Загрузите его в «Маркеты → Магазин».";
    toast("Добавлено", ` · «${r.name}»`);
    for (const id of ["#conn-o-name", "#conn-o-id", "#conn-o-key"]) $(id).value = "";
    $("#conn-o-share").checked = false;
    closeDraft("ozon");
  } catch (err) {
    const note = key.trim() ? errText(err).replaceAll(key.trim(), "[скрыто]") : errText(err);
    ozonNote.textContent = note;
    ozonNote.classList.add("bad");
    toast("Не добавлено", ` · Кабинет Ozon: ${note}`, null, "bad", "settings");
  } finally {
    lockDraftFields(ozonForm, false);
    setOzonBusy(false);
    maskConnKeys();
    renderConnections();
  }
});
const sellerKeyDialog = $("#conn-ozon-key-dialog"), sellerKeyForm = $("#conn-ozon-key-form");
const sellerKeyInput = $("#conn-ozon-new-key"), sellerKeyCancel = $("#conn-ozon-key-cancel");
const sellerKeySubmit = sellerKeyForm.querySelector("[type=submit]");
let sellerKeyTarget = null;
function openOzonSellerKey(id, name) {
  if (!id || sellerKeyDialog.open || !native()?.ReplaceOzonSellerKey) return;
  sellerKeyTarget = id;
  sellerKeyForm.reset();
  draftStatus(sellerKeyForm, "");
  $("#conn-ozon-key-intro").textContent = `Ключ для кабинета «${name}». DVK сначала проверит доступ к остаткам. История и настройки кабинета сохранятся.`;
  sellerKeyDialog.showModal();
}
sellerKeyCancel.addEventListener("click", () => sellerKeyDialog.close());
sellerKeyDialog.addEventListener("cancel", e => {
  if (sellerKeySubmit.disabled) e.preventDefault();
});
sellerKeyDialog.addEventListener("close", () => {
  const id = sellerKeyTarget;
  sellerKeyTarget = null;
  sellerKeyForm.reset();
  draftStatus(sellerKeyForm, "");
  if (id && settingsOpen() && panel.dataset.view === "conn") {
    ($(`[data-conn-ozon-replace="${CSS.escape(id)}"]`) || $("#conn-add-ozon"))?.focus({ preventScroll: true });
  }
});
sellerKeyForm.addEventListener("submit", async e => {
  e.preventDefault();
  const id = sellerKeyTarget, key = sellerKeyInput.value.trim(), app = native();
  if (!id || sellerKeySubmit.disabled || !app?.ReplaceOzonSellerKey) return;
  if (!key) return draftStatus(sellerKeyForm, "Введите новый API-ключ.", "bad");
  sellerKeyInput.readOnly = sellerKeySubmit.disabled = sellerKeyCancel.disabled = true;
  draftStatus(sellerKeyForm, "Проверяю доступ к Ozon…");
  sellerKeyForm.setAttribute("aria-busy", "true");
  try {
    let row;
    try { row = await app.ReplaceOzonSellerKey(id, key); }
    catch (err) { return draftStatus(sellerKeyForm, errText(err).replaceAll(key, "[скрыто]"), "bad"); }

    delete connChecks[id];
    sellerKeyInput.value = "";
    try { await renderConnections(); }
    finally {
      sellerKeyDialog.close();
      toast("Ключ заменен", ` · «${row.name}»`, null, "info", "settings");
    }
  } finally {
    sellerKeyForm.removeAttribute("aria-busy");
    sellerKeyInput.readOnly = sellerKeySubmit.disabled = sellerKeyCancel.disabled = false;
  }
});
let adsCredentialEdit = null;
const adsCredentialForm = $("#conn-ozon-ads"), adsCredentialAdd = $("#conn-add-ozon-ads");
const adsCredentialSubmit = adsCredentialForm.querySelector("[type=submit]"), adsCredentialCancel = $("#conn-ads-cancel");
function placeAdsForm() {
  const target = adsCredentialEdit && $(`[data-conn-id="${CSS.escape(adsCredentialEdit.id)}"]`);
  (target || adsCredentialAdd.closest(".conn-service")).append(adsCredentialForm);
}
function showOzonAdsForm(open, replacement = null) {
  if (adsCredentialSubmit.disabled && open) return;
  const previous = adsCredentialEdit;
  adsCredentialEdit = replacement;
  for (const trigger of $("#conn-list").querySelectorAll("[data-conn-ads-replace]")) {
    trigger.setAttribute("aria-expanded", String(open && trigger.dataset.connAdsReplace === replacement?.id));
  }
  placeAdsForm();
  const replacing = !!replacement;
  maskConnKeys();
  adsCredentialForm.reset();
  adsCredentialForm.hidden = !open;
  adsCredentialAdd.setAttribute("aria-expanded", String(open && !replacing));
  for (const input of adsCredentialForm.querySelectorAll("[data-conn-ads-add]")) input.hidden = replacing;
  $("#conn-ads-id").required = !replacing;
  const intro = $("#conn-ads-replace-note");
  intro.hidden = !replacing;
  intro.textContent = replacing ? `Новый секрет для «${replacement.name}». Выберите тот же аккаунт Performance в Ozon. История и отчёты останутся в этом кабинете.` : "";
  adsCredentialSubmit.textContent = replacing ? "Сохранить" : "Добавить";
  adsCredentialSubmit.dataset.tip = replacing ? "Заменить секрет Ozon" : "Добавить Ozon Рекламу";
  adsCredentialSubmit.dataset.tipB = replacing
    ? "Проверить новый секрет для того же кабинета и заменить сохраненный. История и отчеты сохранятся."
    : "Проверить доступ к рекламному кабинету и сохранить подключение для загрузки отчетов.";
  draftStatus(adsCredentialForm, "");
  if (open) {
    focusSoon(replacing ? "#conn-ads-secret" : "#conn-ads-id");
  } else if (settingsOpen() && panel.dataset.view === "conn") {
    const trigger = previous && $(`[data-conn-ads-replace="${CSS.escape(previous.id)}"]`);
    (trigger || adsCredentialAdd).focus();
  }
}
adsCredentialAdd.addEventListener("click", () => showOzonAdsForm(adsCredentialForm.hidden || !!adsCredentialEdit));
adsCredentialCancel.addEventListener("click", () => showOzonAdsForm(false));
adsCredentialForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  if (adsCredentialSubmit.disabled) return;
  const fields = new FormData(adsCredentialForm), note = $("#conn-ads-note"), replacement = adsCredentialEdit;
  const app = native();
  if (!(replacement ? app?.ReplaceOzonAdsSecret : app?.AddOzonAdsConnection)) {
    note.textContent = "Подключения меняются в окне приложения.";
    return;
  }
  const secretEye = adsCredentialForm.querySelector('[data-eye="conn-ads-secret"]');
  lockDraftFields(adsCredentialForm, true);
  secretEye.disabled = adsCredentialSubmit.disabled = adsCredentialCancel.disabled = adsCredentialAdd.disabled = true;
  maskConnKeys();
  draftStatus(adsCredentialForm, "Проверяю доступ к Ozon…");
  try {
    const row = replacement
      ? await app.ReplaceOzonAdsSecret(replacement.id, fields.get("secret"))
      : await app.AddOzonAdsConnection(fields.get("name"), fields.get("clientID"), fields.get("secret"));
    if (replacement) delete connChecks[replacement.id];
    adsCredentialForm.reset();
    toast(replacement ? "Ключ заменён" : "Добавлено", ` · «${row.name}»`);
    await renderConnections();
    if (replacement) showOzonAdsForm(false);
    else {
      adsCredentialAdd.disabled = false;
      closeDraft("ozon-ads");
    }
  } catch (err) {
    draftStatus(adsCredentialForm, errText(err), "bad");
    toast("Не удалось сохранить", " · " + errText(err), null, "bad", "settings");
  } finally {
    lockDraftFields(adsCredentialForm, false);
    secretEye.disabled = adsCredentialSubmit.disabled = adsCredentialCancel.disabled = adsCredentialAdd.disabled = false;
  }
});
$("#conn-add-google").addEventListener("click", () => {
  maskConnKeys();
  const f = $("#conn-google");
  f.hidden = !f.hidden;
  $("#conn-add-google").setAttribute("aria-expanded", String(!f.hidden));
  if (!f.hidden) $("#conn-g-id").focus();
});
$("#conn-google").addEventListener("submit", async (e) => {
  e.preventDefault();
  if (!native() || !native().ConnectGoogle) return void ($("#conn-g-note").textContent = "Подключение Google — в окне приложения.");
  maskConnKeys(); // ожидание согласия — до 5 минут: секрет не висит открытым
  const go = $("#conn-g-go");
  if (go.disabled) return;
  go.disabled = true;
  lockDraftFields(e.currentTarget, true);
  draftStatus($("#conn-google"), "Жду согласия в браузере (до 5 минут)…");
  try {
    const r = await native().ConnectGoogle($("#conn-g-id").value, $("#conn-g-secret").value);
    $("#conn-g-note").textContent = "Подключено: " + r.name;
    toast("Подключено", ` · «${r.name}»`);
    $("#conn-g-secret").value = "";
    closeDraft("google");
  } catch (err) {
    draftStatus($("#conn-google"), errText(err), "bad");
    toast("Не подключено", ` · Google: ${errText(err)}`, null, "bad", "settings");
  } finally {
    go.disabled = false;
    lockDraftFields($("#conn-google"), false);
    renderConnections();
  }
});
// Both settings views share the same probe. Refresh on focus once the snapshot expires.
let serverSnapshot = null;
let serverProbe = null;
function invalidateServers() {
  ++ui.statesSeq;
  serverSnapshot = serverProbe = null;
}
async function loadServerStates(force = false) {
  const app = native();
  if (!app?.ServerStates) return;
  if (force || !serverSnapshot || Date.now() - serverSnapshot.at >= 30000) {
    if (!serverProbe) {
      const revision = ui.statesSeq;
      serverProbe = app.ServerStates().then(rows => ({rows: rows || [], at: Date.now()}),
        () => ({rows: [], at: Date.now()})).then(snapshot => {
          if (revision !== ui.statesSeq) return;
          serverSnapshot = snapshot;
          serverProbe = null;
        });
    }
    await serverProbe;
    if (!serverSnapshot) return;
  }
  const {rows, at} = serverSnapshot;
  for (const badge of document.querySelectorAll("#conn-list [data-server-state]")) {
    const row = rows.find(r => r.id === badge.dataset.serverState && r.url === badge.dataset.address);
    const online = row?.state === "ok";
    const card = badge.closest(".mk-cn-card");
    card.classList.toggle("on", online);
    card.querySelector(".dot").classList.toggle("ok", online);
    badge.classList.toggle("ok", online);
    badge.textContent = online ? `на связи · ${fmt(row.count ?? 0)} ${plural(row.count ?? 0, "запись", "записи", "записей")}`
      : row?.state === "off" ? "выключен" : row ? "нет связи" : "статус неизвестен";
    badge.dataset.tip = "Состояние сервера";
    badge.dataset.tipB = [row?.note, "Проверено " + new Date(at).toLocaleTimeString("ru-RU")].filter(Boolean).join(" · ");
  }
  for (const s of draft.sources) {
    if (s.kind !== "server") continue;
    const r = rows.find(x => x.id === s.id);
    // Состояние относится к сохраненному адресу: строке с уже другим адресом
    // в черновике оно не подходит.
    if (r && r.url === s.url) Object.assign(s, { state: r.state, count: r.count ?? 0, note: r.note, hasToken: r.hasToken });
    else if (s._orig === s.url) Object.assign(s, { state: "pending", note: "Состояние сервера не получено" });
  }
  if (settingsOpen() && panel.dataset.view === "sources") patchStates();
}
window.addEventListener("focus", () => {
  if (settingsOpen() && ["sources", "conn"].includes(panel.dataset.view)) loadServerStates();
});

function closeSettings() {
  invalidateRouting();
  clearModelResult("chat");
  clearModelResult("img");
  invalidateOzonCheck();
  ++settingsOpening;
  hideTip();
  maskConnKeys();
  if (!$("#conn-wb-key").disabled) {
    $("#conn-wb-key").value = "";
    $("#conn-wb-key").dispatchEvent(new Event("input", { bubbles: true }));
  }
  panel.classList.remove("open");
  panel.setAttribute("aria-hidden", "true");
  scrim.hidden = true;
  ui.editing = ui.replacing = ui.confirmDel = null;
  // Про черновик источников — только при закрытии «Источников»: настройки окна
  // сохраняются сразу, им напоминание о сохранении не к месту.
  if (panel.dataset.view === "sources" && dirty()) toast("Не сохранено", " · черновик ждет в панели, ⌘,", null, "off");
  const returnFocus = settingsReturnFocus;
  settingsReturnFocus = undefined;
  const target = typeof returnFocus === "function" ? returnFocus() : returnFocus;
  if (target?.isConnected && !target.closest("[hidden]")) target.focus();
  else $("#q").focus();
  chatNoteDialog.resume();
  if (panel.dataset.view === "chat") chatImages.refresh();
  if (state.tab === "module:markets" && mkPlatform() === "wb") openWildberries();
}
const settingsOpen = () => panel.classList.contains("open");

function stateOf(s) {
  if (!s.enabled) return `<span class="state off" data-tip="Источник выключен" data-tip-b="Включите источник и сохраните список, чтобы искать в нем.">выключен</span>`;
  // Новый, перенацеленный или только что включенный: состояние узнается после сохранения.
  if (!s._orig || s._orig !== target(s) || !s._was) return `<span class="state new" data-tip="Ожидает сохранения" data-tip-b="Сохраните список, чтобы проверить источник и обновить данные для поиска.">после сохранения</span>`;
  const statusHelp = {
    ok: s.kind === "server" ? "Сервер отвечает. Счетчик показывает, сколько записей в базе." : "Столько объектов из этого источника попало в индекс.",
    indexing: "DVK обновляет индекс. После завершения новые файлы появятся в поиске.",
    missing: "Проверьте адрес или доступ к папке, затем обновите состояние источников.",
  };
  const note = mkTip(label(s), s.note || statusHelp[s.state] || "Дождитесь проверки источника, чтобы узнать, доступен ли он для поиска.");
  switch (s.state) {
    case "ok":
      if (s.kind === "server")
        return `<span class="state ok"${note}><span class="sdot"></span>${fmt(s.count)} ${plural(s.count, "запись", "записи", "записей")}</span>`;
      return s.kind === "folder"
        ? `<span class="state ok"${note}><span class="sdot"></span>${fmt(s.count)} ${plural(s.count, "файл", "файла", "файлов")}</span>`
        : `<span class="state ok"${note}><span class="sdot"></span>${fmt(s.count)} ${plural(s.count, "запись", "записи", "записей")}</span>`;
    case "indexing":
      return `<span class="state pending"${note}><span class="sdot"></span>индексируется</span>`;
    case "pending":
      if (s.kind === "server") return `<span class="state pending"${note}><span class="sdot"></span>статус неизвестен</span>`;
      return `<span class="state pending"${note}><span class="sdot"></span>ждет</span>`;
    case "checking":
      return `<span class="state pending" data-tip="Проверка источника" data-tip-b="DVK проверяет доступ. Когда проверка завершится, здесь появится результат."><span class="sdot"></span>проверяется</span>`;
    case "missing":
      return `<span class="state missing"${note}><span class="sdot"></span>нет связи</span>`;
    default:
      return `<span class="state pending"${note}><span class="sdot"></span>ждет</span>`;
  }
}

const confirmIcon = '<svg class="confirm-icon" aria-hidden="true" viewBox="0 0 16 16"><path d="M2 3v6h12M10 5l4 4-4 4"/></svg>';

function formOf(s, i) {
  const what = s.kind === "server" ? "адрес" : s.kind === "gdrive" ? "ссылка на папку" : "путь";
  // Подключение папки Диска меняется здесь же: удаленное подключение иначе
  // не заменить без удаления папки (ревью #467).
  const conns = googleConns.some((c) => c.id === s.conn) ? googleConns : [{ id: s.conn || "", name: "нет подключения — выберите" }, ...googleConns];
  const connField = s.kind === "gdrive"
    ? `<div class="field"><label for="ec-${s._key}">подключение</label><select id="ec-${s._key}" data-tip="Подключение Google" data-tip-b="Выберите аккаунт, у которого есть доступ к папке.">${conns.map((c) => `<option value="${esc(c.id)}"${c.id === s.conn ? " selected" : ""}>${esc(c.name)}</option>`).join("")}</select></div>` : "";
  const pick = s.kind === "folder" && native() ? `<button class="btn" data-pick="${s._key}" data-tip="Выбрать папку" data-tip-b="Указать другую папку в системном окне выбора.">Выбрать…</button>` : "";
  if (ui.editing === s._key)
    return `<div class="form">
      <div class="field"><label for="en-${s._key}">имя</label><input id="en-${s._key}" data-tip="Имя источника" data-tip-b="Меняет подпись в DVK. Имя папки на диске сохранится." value="${esc(s.name || "")}" placeholder="${esc(label(s))}"></div>
      <div class="field"><label for="ea-${s._key}">${what}</label><input id="ea-${s._key}" data-tip="Адрес источника" data-tip-b="Укажите, где искать данные. После сохранения DVK будет обращаться по этому пути или адресу." value="${esc(target(s))}" spellcheck="false">${pick}</div>
      ${connField}${s.kind === "server" ? tokenField(`et-${s._key}`, s.hasToken || draft.tokens[s.id]) + checkBar(s._key) : ""}
      <div class="formbar"><button class="btn primary" data-save="${s._key}" data-tip="Готово" data-tip-b="Если вы изменили только имя и список уже сохранен, новое имя сохранится сразу. Для остальных правок нажмите «Сохранить и переиндексировать»." aria-keyshortcuts="Enter">Готово ${confirmIcon}</button><button class="btn" data-cancel data-tip="Отмена" data-tip-b="Закрыть форму и отменить правки этой строки.">Отмена</button></div></div>`;
  if (ui.replacing === s._key)
    return `<div class="form">
      <div class="field"><label for="ra-${s._key}">новый ${what}</label><input id="ra-${s._key}"${mkTip("Новое расположение", s.kind === "server" ? "Если новый сервер требует вход, задайте его адрес и токен через «изменить» перед сохранением списка." : "Введите новый путь. Поиск будет использовать его после сохранения списка.")} placeholder="${s.kind === "server" ? "https://…" : "/Volumes/…"}" spellcheck="false">${pick}</div>
      <div class="formbar"><button class="btn primary" data-doreplace="${s._key}" data-tip="Заменить источник" data-tip-b="Подставить новое расположение на то же место в списке. Файлы останутся на месте." aria-keyshortcuts="Enter">Заменить ${confirmIcon}</button><button class="btn" data-cancel data-tip="Отмена" data-tip-b="Закрыть форму и отменить правки этой строки.">Отмена</button>
      <span class="muted">место ${i + 1}, имя и включенность сохранятся · было <s>${esc(tilde(target(s)))}</s></span></div></div>`;
  if (ui.confirmDel === s._key)
    return `<div class="form"><div class="formbar"><span>Убрать «${esc(label(s))}» из источников? Файлы на диске не трогаются.</span>
      <button class="btn danger" data-dodel="${s._key}" data-tip="Убрать из списка" data-tip-b="После сохранения DVK перестанет искать здесь. Файлы останутся на диске.">Убрать</button><button class="btn" data-cancel data-tip="Оставить источник" data-tip-b="Отменить удаление и сохранить источник в списке.">Оставить</button></div></div>`;
  return "";
}

// Поле токена: сам токен сюда не возвращается никогда — только «сохранен».
// Глаз показывает только то, что набрано в поле, — чтобы человек убедился,
// что вставил тот токен. Сохраненный токен окно из Связки на страницу не
// достает: токен и данные подключений не текут из приложения.
const EYE = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M2 12s3.6-6.5 10-6.5S22 12 22 12s-3.6 6.5-10 6.5S2 12 2 12z"/><circle cx="12" cy="12" r="3"/><path class="eye-slash" d="M4 4l16 16"/></svg>`;
// глаз ключей модели и подключений — та же иконка, что у токенов
for (const b of document.querySelectorAll("button[data-eye]")) b.innerHTML = EYE;
const tokenField = (id, saved) =>
  `<div class="field"><label for="${id}">токен</label><input id="${id}"${mkTip("Токен сервера", saved ? "При прежнем адресе пустое поле оставит сохраненный токен. При смене адреса введите токен нового сервера. Без него DVK удалит старый токен при сохранении." : "Для доступа к серверу DVK сохранит токен в Связке ключей.")} type="password" autocomplete="off" spellcheck="false"
    placeholder="${saved ? "оставьте пустым, если адрес прежний" : "токен kbengine serve --token-file"}">
    <button type="button" class="reveal" data-eye="${id}" aria-pressed="false" aria-label="Показать набранный токен" data-tip="Показать токен" data-tip-b="Только то, что набрано в поле; сохраненный остается в Связке">${EYE}</button></div>`;
const checkBar = (key) => {
  const v = ui.verdict && ui.verdict.key === key ? ui.verdict : null;
  return `<div class="formbar"><button class="btn" data-check="${key}" data-tip="Проверить сервер" data-tip-b="Отправить пробный запрос на указанный адрес с токеном до сохранения.">Проверить</button>
    <span class="check-verdict ${v ? v.state : ""}" role="status">${v ? esc(v.text) : "адрес и токен проверяются до сохранения"}</span></div>`;
};

function renderSources() {
  const n = draft.sources.length, hue = hues();
  $("#sources").innerHTML = n
    ? draft.sources.map((s, i) => {
        const open = [ui.editing, ui.replacing, ui.confirmDel].includes(s._key);
        return `<li class="src-row${s.enabled ? "" : " off"}${open ? " editing" : ""}" style="--c:var(${hue.get(s._key)})" data-key="${s._key}">
          <span class="handle" draggable="true" aria-hidden="true" data-tip="Перетащите" data-tip-b="чтобы сменить приоритет источника">⠿</span>
          <span class="prio" data-tip="Приоритет" data-tip-b="Чем выше источник в списке, тем выше его приоритет в поиске.">${i + 1}</span>
          <div class="who"><div class="name"${mkTip(label(s), "Источник поиска. Приоритет в списке — " + (i + 1) + ".")}><i class="swatch"></i><strong>${esc(label(s))}</strong><span class="kind">${esc(KIND[s.kind] || s.kind)}</span></div>
            <div class="addr" data-tip="${esc(label(s))}" data-tip-b="${esc(target(s))}">${esc(tilde(target(s)))}</div></div>
          <div class="right">${stateOf(s)}
            <button class="sw" role="switch" aria-checked="${s.enabled}" aria-label="${s.enabled ? "Выключить" : "Включить"} ${esc(label(s))}" data-toggle="${s._key}"${mkTip(s.enabled ? "Выключить источник" : "Включить источник", s.enabled ? "После сохранения поиск пропустит этот источник. Он останется в списке." : "После сохранения поиск снова будет использовать этот источник.")}></button></div>
          <div class="acts">
            <button data-up="${s._key}" data-tip="Повысить приоритет" data-tip-b="Поднять источник на одну строку. Для поиска важен порядок сохраненного списка." aria-label="Выше по приоритету" ${i ? "" : "disabled"}>↑</button>
            <button data-down="${s._key}" data-tip="Понизить приоритет" data-tip-b="Опустить источник на одну строку. Для поиска важен порядок сохраненного списка." aria-label="Ниже по приоритету" ${i < n - 1 ? "" : "disabled"}>↓</button>
            <button data-edit="${s._key}" data-tip="Изменить источник" data-tip-b="Открыть поля имени, расположения и доступа для этого источника.">изменить</button><button data-replace="${s._key}" data-tip="Заменить источник" data-tip-b="Указать другое расположение с тем же именем и приоритетом.">заменить</button>
            <button class="danger" data-del="${s._key}" data-tip="Убрать источник" data-tip-b="Показать подтверждение удаления из поиска. Файлы останутся на диске.">убрать</button></div>
          ${formOf(s, i)}
          ${open ? "" : sourceRights(s)}
          ${!open && s.id && s._orig === target(s) && ["server", "gdrive"].includes(s.kind) ? `<button type="button" class="source-connection" data-tip="Подключение" data-tip-b="Перейти к сохраненному подключению этого источника и проверить доступ." data-source-connection="${esc(s.kind === "server" ? s.id : s.conn)}"><svg aria-hidden="true" viewBox="0 0 16 16"><path d="M1 8h13M10 4l4 4-4 4"/></svg>Подключение</button>` : ""}</li>`;
      }).join("")
    : `<li class="src-row"><span></span><span></span><span class="muted">Ни одного источника — добавьте папку ниже</span></li>`;

  const kindTips = {
    folder: "Искать файлы в папке компьютера или на сетевом диске.",
    catalog: "Читать записи из первого включенного каталога в списке.",
    server: "Искать на сервере по его адресу и токену.",
    gdrive: "Искать через Google Диск только в выбранной папке.",
  };
  const kinds = Object.entries(KIND).map(([k, v]) => `<button data-kind="${k}"${mkTip(v, kindTips[k])} aria-pressed="${ui.addKind === k}">${v}</button>`).join("");
  let form = "";
  if (ui.addKind === "folder")
    form = `<div class="row">${native() ? `<button class="btn primary" data-pick="new" data-tip="Выбрать папку" data-tip-b="Добавить выбранную папку в список источников для индексации.">Выбрать папку…</button>` : ""}
      <input id="na" placeholder="или путь: ~/Documents, /Volumes/team" data-tip="Путь к папке" data-tip-b="Введите путь на компьютере или подключенном диске, чтобы включить папку в поиск." spellcheck="false"><button class="btn" data-addok${mkTip("Добавить источник", kindTips[ui.addKind] + " Сохраните список, чтобы применить изменения.")} aria-keyshortcuts="Enter">Добавить ${confirmIcon}</button></div>
      <div class="row"><input id="ns" data-tip="Сетевая папка" data-tip-b="Укажите адрес SMB или WebDAV. Система запросит пароль и запомнит его для повторного подключения." placeholder="или сетевая: smb://сервер/папка · Яндекс Диск: https://webdav.yandex.ru" spellcheck="false"><button class="btn" data-addshare data-tip="Подключить сетевую папку" data-tip-b="Подключить диск и добавить папку в список источников." aria-keyshortcuts="Enter">Подключить ${confirmIcon}</button></div>
      <span class="hint">сетевая папка подключается сама после сна и перезагрузки; пароль спросит macOS и запомнит в Связке ключей (для Яндекс Диска — пароль приложения из Яндекс ID)</span>`;
  else if (ui.addKind === "catalog")
    form = `<div class="row"><input id="na" placeholder="~/…/knowledge-base/_data/catalog.json" data-tip="Файл каталога" data-tip-b="Укажите путь к catalog.json. DVK читает первый включенный каталог в списке." spellcheck="false"><button class="btn" data-addok${mkTip("Добавить источник", kindTips[ui.addKind] + " Сохраните список, чтобы применить изменения.")} aria-keyshortcuts="Enter">Добавить ${confirmIcon}</button></div>
      <span class="hint">читается первый включенный каталог списка</span>`;
  else if (ui.addKind === "server")
    form = `<div class="field"><label for="na">адрес</label><input id="na" placeholder="https://kb.example.ru" data-tip="Адрес сервера" data-tip-b="На этот сервер уйдут запросы поиска. Для удаленного сервера укажите HTTPS." spellcheck="false"></div>
      ${tokenField("nt", false)}${checkBar("new")}
      <div class="row"><button class="btn primary" data-addok${mkTip("Добавить источник", kindTips[ui.addKind] + " Сохраните список, чтобы применить изменения.")} aria-keyshortcuts="Enter">Подключить ${confirmIcon}</button>
      <span class="hint">http — только для этого Mac; токен уйдет в Связку ключей macOS, не в config.json</span></div>`;
  else if (ui.addKind === "gdrive")
    form = googleConns.length
      ? `<div class="field"><label for="na">ссылка на папку</label><input id="na" placeholder="https://drive.google.com/drive/folders/…" data-tip="Папка Google Диска" data-tip-b="Вставьте ссылку на папку. Google будет искать в ней без загрузки файлов на компьютер." spellcheck="false"></div>
        <div class="row"><select id="nc" data-tip="Подключение Google" data-tip-b="Выберите аккаунт с доступом к этой папке." aria-label="Подключение Google">${googleConns.map((c) => `<option value="${esc(c.id)}">${esc(c.name)}</option>`).join("")}</select>
        <input id="nn" data-tip="Название папки" data-tip-b="Эту подпись вы увидите в DVK. Имя папки в Google Диске сохранится." placeholder="название, например Тендеры" spellcheck="false"><button class="btn primary" data-addok${mkTip("Добавить источник", kindTips[ui.addKind] + " Сохраните список, чтобы применить изменения.")} aria-keyshortcuts="Enter">Добавить ${confirmIcon}</button></div>
        <span class="hint">ищет сам Google Диск, файлы на Мак не скачиваются; только файлы прямо в этой папке</span>`
      : `<div class="row"><span class="muted">Сначала подключите Google — вход один на все папки Диска.</span><button class="btn" data-go-sec="conn" data-tip="Подключения" data-tip-b="Перейти к входу в Google, чтобы добавить папку Диска.">Подключения</button></div>`;
  dropStaleTip();
  $("#add").innerHTML = `<div class="row"><span class="muted" data-tip="Добавить источник" data-tip-b="Выберите вид источника, заполните поля и сохраните список для обновления поиска.">+ источник</span><span class="seg" role="group" aria-label="Вид источника">${kinds}</span></div>${form}`;

  renderTabSettings();
  $("#excludes").innerHTML = draft.exclude.map((r, i) =>
    `<li><span class="path"${mkTip(r, "Файлы, которые подходят под это правило, пропускаются при индексации.")}>${esc(r)}</span><button data-unex="${i}" data-tip="Убрать исключение" data-tip-b="После сохранения файлы по этому правилу снова смогут попасть в индекс." aria-label="Убрать ${esc(r)}">✕</button></li>`).join("");

  renderFooter();
}

function renderFooter() {
  const on = draft.sources.filter((s) => s.enabled);
  const lost = on.filter((s) => s.state === "missing" && s._orig === target(s)).length;
  $("#settings-note").innerHTML = dirty()
    ? `<span class="dirty">есть несохраненные изменения</span>`
    : esc(`включено ${on.length} из ${draft.sources.length}` + (lost ? ` · без связи: ${lost}` : ""));
  $("#save-settings").disabled = !native() || !dirty();
}

// patchStates обновляет только плашки состояния и подвал: полная перерисовка
// стерла бы то, что человек набирает в формах, пока серверы отвечали.
function patchStates() {
  for (const s of draft.sources) {
    const el = $(`.src-row[data-key="${s._key}"] .right .state`);
    if (el) el.outerHTML = stateOf(s);
  }
  renderFooter();
}

function showError(msg) {
  // Пока открыты «Доступы», панель настроек скрыта: ошибка в ее строке никому не видна
  // («поменял прод на стенд, сохранить — и ничего не происходит»).
  const el = $(!$("#access-view").hidden ? "#ac-error" : "#settings-error");
  setClamped(el, msg || "", "Сообщение");
  el.hidden = !msg;
}

// --- Подсказка с «Вернуть» -------------------------------------------------------
let toastT, undoFn = null;
function toast(head, rest, undo, tone = "info", placement = "") {
  const t = $("#toast");
  undoFn = undo;
  t.dataset.tone = tone;
  t.dataset.placement = placement;
  t.classList.remove("show"); void t.offsetWidth; // перезапуск полоски
  const long = head.length + rest.length > CLAMP_AT + 20;
  t.innerHTML = `<span class="glow"></span><span class="toast-text${long ? " clamp-line" : ""}"><b>${esc(head)}</b>${esc(rest)}</span>` +
    (long ? `<button id="toast-more">Подробнее</button>` : "") +
    (undo ? `<button id="undo">Вернуть</button>` : "") + `<span class="life"></span>`;
  if (long) t.querySelector("#toast-more").onclick = () => moreDialog(head, rest.replace(/^ · /, ""));
  t.classList.add("show");
  clearTimeout(toastT);
  // Беда с советом читается дольше, чем «Сохранено».
  toastT = setTimeout(() => t.classList.remove("show"), tone === "bad" ? 12000 : 4000);
  t.onmouseenter = () => clearTimeout(toastT);
  t.onmouseleave = () => { toastT = setTimeout(() => t.classList.remove("show"), 1200); };
}
// Ошибки окна из bindings.js — подсказкой; накопленные до этой строки — тоже.
// Причину видно в отладочной сборке just desktop-inspect (Inspect Element).
windowErrors.show = (head, text) => toast(head, " · " + text + " — причина: just desktop-inspect, правый клик в поле ввода → Inspect Element", null, "bad");
windowErrors.queue.splice(0).forEach(([h, t]) => windowErrors.show(h, t));
$("#toast").addEventListener("click", (e) => {
  if (e.target.id !== "undo" || !undoFn) return;
  undoFn(); undoFn = null;
  $("#toast").classList.remove("show");
  renderSources();
});

// change снимает черновик до правки и отдает отмену для подсказки: и список,
// и введенные токены — «Отменить» не оставляет токен от отмененной правки.
function change(fn) {
  const before = draft.sources.map((s) => ({ ...s })), tokensBefore = { ...draft.tokens };
  fn();
  ui.editing = ui.replacing = ui.confirmDel = null;
  renderSources();
  return () => { draft.sources = before; draft.tokens = tokensBefore; };
}
function move(key, d) {
  const i = draft.sources.findIndex((s) => s._key === key), j = i + d;
  if (i < 0 || j < 0 || j >= draft.sources.length) return;
  const undo = change(() => { [draft.sources[i], draft.sources[j]] = [draft.sources[j], draft.sources[i]]; });
  toast(`${j + 1}-й по приоритету`, ` · «${label(draft.sources[j])}»`, undo);
  $(`[data-${d < 0 ? "up" : "down"}="${key}"]`)?.focus();
}
function setTarget(s, v) {
  if (s.kind === "server" || s.kind === "gdrive") s.url = v; else s.path = v;
}
function localSourcePathValid(kind, input) {
  if (kind !== "folder" && kind !== "catalog") return true;
  if (!/^[a-z][a-z0-9+.-]+:\/\//i.test(input.value.trim())) return true;
  const errorID = `${input.id}-path-error`;
  if (!document.getElementById(errorID)) {
    const path = kind === "folder" ? "путь к папке" : "путь к файлу catalog.json";
    const error = document.createElement("p");
    error.id = errorID;
    error.className = "settings-error";
    error.setAttribute("role", "alert");
    error.textContent = `Введите ${path} на этом компьютере. Для адреса kb-сервера выберите «kb-сервер».`;
    input.parentElement.after(error);
    input.setAttribute("aria-invalid", "true");
    input.setAttribute("aria-describedby", errorID);
    input.addEventListener("input", () => {
      error.remove();
      input.removeAttribute("aria-invalid");
      input.removeAttribute("aria-describedby");
    }, { once: true });
  }
  input.focus();
  return false;
}
const focusSoon = (sel) => requestAnimationFrame(() => $(sel)?.focus());
// startEdit opens a source row for editing — и из строки, и из «Подключения → Изменить».
function startEdit(key) {
  ui.editing = key;
  ui.replacing = ui.confirmDel = null;
  renderSources();
  requestAnimationFrame(() => $(`[data-key="${key}"]`)?.scrollIntoView({ block: "nearest" }));
  focusSoon(`#en-${key}`);
}

panel.addEventListener("click", async (e) => {
  // data-eye, а не data-reveal: тот же атрибут у «В Finder» в «Проблемах»
  // нес путь файла, и этот обработчик искал элемент с id-путем и падал.
  const eye = e.target.closest("[data-eye]");
  if (eye) {
    setEye(eye.dataset.eye, $("#" + eye.dataset.eye).type === "password");
    return;
  }
  const b = e.target.closest("button");
  if (!b || !panel.contains(b)) return;
  const d = b.dataset;
  if (b.closest("#sources")) {
    if (d.capabilityAccess) return setCapabilityAccess(b);
    if ("capabilityRetry" in d) return refreshFolderRights(b);
    if (d.sourceConnection) return openSettings("conn", undefined, d.sourceConnection);
  }
  if (d.toggle) {
    const s = byKey(d.toggle);
    const undo = change(() => { s.enabled = !s.enabled; });
    return toast(label(s), s.enabled ? " включен · ищется после сохранения" : " выключен · место и настройки сохранены", undo, s.enabled ? "info" : "off");
  }
  if (d.up) return move(d.up, -1);
  if (d.down) return move(d.down, 1);
  if (d.edit) return startEdit(d.edit);
  if (d.replace) { ui.replacing = d.replace; ui.editing = ui.confirmDel = null; renderSources(); return focusSoon(`#ra-${d.replace}`); }
  if (d.del) { ui.confirmDel = d.del; ui.editing = ui.replacing = null; renderSources(); return focusSoon(`[data-dodel="${d.del}"]`); }
  if ("cancel" in d) { ui.editing = ui.replacing = ui.confirmDel = ui.verdict = null; return renderSources(); }
  if (d.check) {
    const isNew = d.check === "new", s = isNew ? null : byKey(d.check);
    const url = (isNew ? $("#na") : $(`#ea-${s._key}`)).value.trim();
    const tok = (isNew ? $("#nt") : $(`#et-${s._key}`)).value.trim() || tokenFor(s, url);
    const typed = { url, tok, na: isNew ? $("#na").value : null, nt: isNew ? $("#nt").value : null,
      name: isNew ? null : $(`#en-${s._key}`).value };
    const seq = ++ui.checkSeq;
    ui.verdict = { key: d.check, state: "wait", text: "проверяю…" };
    renderAndKeep(d.check, typed);
    let verdict;
    try {
      const info = await native().CheckServer(s ? s.id : "", url, tok);
      verdict = { key: d.check, state: "ok", text: `● kbengine ${info.version} · ${fmt(info.entries)} ${plural(info.entries, "запись", "записи", "записей")}` };
    } catch (err) {
      verdict = { key: d.check, state: "bad", text: errText(err) };
    }
    // Поздний ответ не пишет в закрытую или уже другую форму.
    const open = isNew ? ui.addKind === "server" : ui.editing === d.check;
    if (seq !== ui.checkSeq || !open) return;
    ui.verdict = verdict;
    return renderAndKeep(d.check, typed);
  }
  if (d.save) {
    const s = byKey(d.save), name = $(`#en-${s._key}`).value.trim(), input = $(`#ea-${s._key}`), v = input.value.trim();
    if (!v) return focusSoon(`#ea-${s._key}`);
    if (v !== target(s) && !localSourcePathValid(s.kind, input)) return;
    const tok = s.kind === "server" ? $(`#et-${s._key}`).value.trim() : "";
    const conn = s.kind === "gdrive" ? $(`#ec-${s._key}`).value : s.conn;
    ui.verdict = null;
    if (s.id && !dirty() && name !== (s.name || "") && v === target(s) && !tok && conn === s.conn) {
      const next = payload();
      next.sources.find(row => row.id === s.id).name = name;
      showError("");
      setBusy(true);
      try {
        await native().SetSources(next.sources, next.exclude, {});
        s.name = name;
        draft.saved = JSON.stringify(next);
        state.known = state.known.map(row => row.id === s.id ? {...row, name} : row);
        ui.editing = null;
        renderSources();
        refreshTabs();
        renderFinServer();
        if (!$("#chat-view").hidden) renderChatSources();
        if (state.q) search(state.q);
        toast("Название сохранено", " · " + label(s));
      } catch (error) {
        showError(errText(error));
      } finally {
        setBusy(false);
        focusSoon(ui.editing ? `#en-${s._key}` : `[data-edit="${s._key}"]`);
      }
      return;
    }
    const undo = change(() => { s.name = name; setTarget(s, v); if (s.kind === "gdrive") s.conn = conn; if (tok) draft.tokens[s.id] = { url: v, token: tok }; });
    return toast("Изменено", ` · «${label(s)}»`, undo);
  }
  if (d.doreplace) {
    const s = byKey(d.doreplace), input = $(`#ra-${s._key}`), v = input.value.trim();
    if (!v) return focusSoon(`#ra-${s._key}`);
    if (!localSourcePathValid(s.kind, input)) return;
    const old = target(s);
    const undo = change(() => setTarget(s, v));
    return toast("Заменено", ` · ${tilde(old)} → ${tilde(v)}`, undo);
  }
  if (d.dodel) {
    const i = draft.sources.findIndex((s) => s._key === d.dodel), s = draft.sources[i];
    const undo = change(() => draft.sources.splice(i, 1));
    return toast("Убран", ` · «${label(s)}», файлы на диске не тронуты`, undo, "del");
  }
  if (d.pick) {
    let p = "";
    try { p = await native().PickFolder(); } catch (err) { return showError(errText(err)); }
    if (!p) return;
    const input = d.pick === "new" ? $("#na") : $(`#ea-${d.pick}`) || $(`#ra-${d.pick}`);
    if (input) {
      input.value = p;
      input.dispatchEvent(new Event("input", { bubbles: true }));
    }
    if (d.pick === "new") $("[data-addok]").click();
    return;
  }
  if (d.goSec && !b.closest("#conn-list")) return openSettings(d.goSec);
  if ("addshare" in d) {
    const addr = $("#ns").value.trim();
    if (!addr) return focusSoon("#ns");
    if (!native() || !native().MountShare) return showError("Сетевые папки подключаются в окне приложения.");
    if (ui.adding) return;
    ui.adding = true;
    toast("Подключаю", " · " + addr + " — macOS может спросить пароль", null, "off");
    let vol;
    try { vol = await native().MountShare(addr); }
    catch (err) { ui.adding = false; return showError(errText(err)); }
    ui.adding = false;
    const s = { id: "", kind: "folder", name: "", path: vol, url: addr, enabled: true, _key: "k" + ++keySeq };
    const undo = change(() => draft.sources.push(s));
    ui.addKind = null;
    renderSources();
    return toast("Добавлена сетевая папка", ` · «${label(s)}», ${draft.sources.length}-я по приоритету`, undo);
  }
  if (d.kind) { ui.addKind = ui.addKind === d.kind ? null : d.kind; renderSources(); return focusSoon("#na"); }
  if ("addok" in d) {
    const input = $("#na"), v = input.value.trim();
    if (!v) return focusSoon("#na");
    if (ui.adding) return; // двойной клик через await добавил бы сервер дважды
    const kind = ui.addKind;
    if (!localSourcePathValid(kind, input)) return;
    // Поля читаются до ожидания: за время await форма может перерисоваться.
    const tok = kind === "server" ? $("#nt").value.trim() : "";
    const s = { id: "", kind, name: "", path: "", url: "", enabled: true, _key: "k" + ++keySeq };
    if (kind === "gdrive") { s.conn = $("#nc").value; s.name = $("#nn").value.trim(); }
    setTarget(s, v);
    if (kind === "server") {
      ui.adding = true;
      // id выдает Go сразу: к нему привязан токен в Связке ключей.
      try { s.id = await native().NewSourceID("server"); }
      catch (err) { ui.adding = false; return showError("Не удалось добавить сервер: " + errText(err)); }
      ui.adding = false;
      if (ui.addKind !== "server") return; // форму сменили, пока ждали
      ui.verdict = null;
    }
    const undo = change(() => { draft.sources.push(s); if (tok) draft.tokens[s.id] = { url: v, token: tok }; });
    ui.addKind = null;
    renderSources();
    return toast("Добавлен", ` · «${label(s)}», ${draft.sources.length}-й по приоритету`, undo);
  }
  if (d.unex !== undefined) {
    const before = draft.exclude.slice(), [gone] = draft.exclude.splice(+d.unex, 1);
    toast("Снова заходит", ` · в папки «${gone}» после сохранения`, () => { draft.exclude = before; }, "off");
    return renderSources();
  }
});

// Перерисовка во время проверки сохраняет то, что человек уже набрал в форме.
function renderAndKeep(key, typed) {
  renderSources();
  if (key === "new") {
    if ($("#na")) $("#na").value = typed.na;
    if ($("#nt")) $("#nt").value = typed.nt;
  } else {
    const s = byKey(key);
    if (s && $(`#en-${key}`) && typed.name != null) $(`#en-${key}`).value = typed.name;
    if (s && $(`#ea-${key}`)) $(`#ea-${key}`).value = typed.url;
    if (s && $(`#et-${key}`) && typed.tok !== tokenFor(s, typed.url)) $(`#et-${key}`).value = typed.tok;
  }
}

// Адрес в форме правки сервера изменили — сохраненный токен ему не достанется
// (при сохранении он удалится), подсказка поля токена говорит это сразу.
panel.addEventListener("input", (e) => {
  const m = e.target.id && e.target.id.match(/^ea-(.+)$/);
  const s = m && byKey(m[1]);
  const et = s && s.kind === "server" && $(`#et-${s._key}`);
  if (!et) return;
  et.placeholder = e.target.value.trim() !== s._orig
    ? "новый адрес — введите токен для него (сохраненный удалится)"
    : s.hasToken ? "сохранен в Связке ключей — пусто, чтобы оставить" : "токен kbengine serve --token-file";
});

// Enter в поле формы — главная кнопка этой формы.
panel.addEventListener("keydown", (e) => {
  if (e.key !== "Enter" || e.isComposing || e.target.tagName !== "INPUT") return;
  const btn = e.target.id === "ns" ? $("[data-addshare]") : e.target.closest(".form, .add, .add-row")?.querySelector(".btn.primary:not([data-pick]), [data-addok], #add-exclude");
  if (btn) { e.preventDefault(); btn.click(); }
});

// Перетаскивание ⠿: линия над или под строкой показывает, куда встанет.
const sourcesList = $("#sources");
sourcesList.addEventListener("dragstart", (e) => {
  // Тянется только ⠿: иначе выделение текста в поле формы сдвигало строку.
  const row = e.target.closest?.(".handle") && e.target.closest(".src-row[data-key]");
  if (!row) return;
  ui.drag = row.dataset.key;
  row.classList.add("dragging");
  e.dataTransfer.effectAllowed = "move";
  e.dataTransfer.setData("text/plain", ui.drag);
});
sourcesList.addEventListener("dragover", (e) => {
  const row = e.target.closest(".src-row[data-key]");
  if (!ui.drag || !row) return;
  e.preventDefault();
  const below = e.clientY > row.getBoundingClientRect().top + row.offsetHeight / 2;
  for (const r of sourcesList.children) r.classList.remove("drop-above", "drop-below");
  row.classList.add(below ? "drop-below" : "drop-above");
  row.dataset.below = below;
});
sourcesList.addEventListener("dragend", () => {
  ui.drag = null;
  for (const r of sourcesList.children) r.classList.remove("dragging", "drop-above", "drop-below");
});
sourcesList.addEventListener("drop", (e) => {
  const row = e.target.closest(".src-row[data-key]");
  if (!ui.drag || !row) return;
  e.preventDefault();
  const key = ui.drag, below = row.dataset.below === "true";
  if (key === row.dataset.key) return;
  const undo = change(() => {
    const from = draft.sources.findIndex((s) => s._key === key);
    const [moved] = draft.sources.splice(from, 1);
    let to = draft.sources.findIndex((s) => s._key === row.dataset.key);
    if (below) to++;
    draft.sources.splice(to, 0, moved);
  });
  const at = draft.sources.findIndex((s) => s._key === key);
  toast(`${at + 1}-й по приоритету`, ` · «${label(draft.sources[at])}»`, undo);
});

$("#open-settings").onclick = () => openSettings("sources");
$("#open-prefs").onclick = () => openSettings("prefs");
$("#close-settings").onclick = closeSettings;
scrim.onclick = closeSettings;
$("#add-exclude").onclick = () => {
  const v = $("#exclude-input").value.trim();
  if (v && !draft.exclude.includes(v)) {
    const before = draft.exclude.slice();
    draft.exclude.push(v);
    toast("Не заходить", ` · в папки «${v}» после сохранения`, () => { draft.exclude = before; });
  }
  $("#exclude-input").value = "";
  renderSources();
};

// Пока идут сохранение и переиндексация, панель заперта: правка посреди нее
// пропала бы при перечитывании, а вторая кнопка запустила бы второе сохранение.
const setBusy = (on) => { panel.classList.toggle("busy", on); panel.inert = on; };
// SetSources запускает переиндексацию до возврата. Поэтому после его
// завершения ждём IndexStatus, а не проверяем старую выдачу /api/files/search.
async function waitForSourceIndex(app) {
  for (;;) {
    const st = await app.IndexStatus();
    if (!st.building) return st;
    await sleep(400);
  }
}

function renderFirstFolder(focus = false) {
  const box = $("#first-folder");
  const status = $("#first-folder-status");
  const name = firstFolder.path.split(/[\\/]/).filter(Boolean).at(-1) || firstFolder.path;
  const views = {
    loading: ["Читаем настройки источников…"],
    start: ["Добавьте папку, чтобы найти первый документ.", "add", "help"],
    choosing: ["Выберите папку в системном диалоге."],
    confirm: [`Подключить папку «${name}»?`, "connect", "cancel"],
    saving: [`Подключаем папку «${name}»…`],
    indexing: [`Ищем документы в папке «${name}»…`],
    recognizing: [`Папка «${name}» подключена. Обработка PDF и изображений продолжается в фоне. Можно искать.`],
    empty: [`В папке «${name}» нет документов, доступных для поиска.`, "another", "retry", "sources"],
    blocked: [firstFolder.detail, "another", "sources", "help"],
    failed: [firstFolder.detail, "retry", "another", "sources", "help"],
    ready: ["Папка подключена. Введите слово из имени или фразу из документа."],
    "read-error": [firstFolder.detail, "retry", "sources"],
  };
  const view = views[firstFolder.phase];
  const wasFocused = box.contains(document.activeElement);
  box.hidden = !native() || Boolean(state.q) || !view;
  if (!box.hidden) {
    box.dataset.tone = ["loading", "choosing", "saving", "indexing", "recognizing"].includes(firstFolder.phase) ? "progress"
      : ["read-error", "blocked", "failed"].includes(firstFolder.phase) ? "bad" : "";
    if (status.textContent !== view[0]) status.textContent = view[0];
    for (const button of box.querySelectorAll("button")) button.hidden = !view.includes(button.dataset.firstFolder);
  }
  if ((focus || wasFocused && (box.hidden || !box.contains(document.activeElement))) && !settingsOpen() && !moduleOf(state.tab) && state.tab !== "artifacts") {
    const button = !box.hidden && box.querySelector("button:not([hidden])");
    (button || $("#q")).focus();
  }
}

function showFirstFolder(phase, detail = "", focus = true) {
  const leftExtraction = firstFolder.phase === "recognizing" && phase !== "recognizing";
  Object.assign(firstFolder, { phase, detail });
  renderFirstFolder(focus);
  if (leftExtraction && state.q) render();
}

async function readFirstSources() {
  showFirstFolder("loading", "", false);
  try {
    const v = await native().Sources();
    if (!Array.isArray(v?.sources)) throw new Error("Настройки источников не получены.");
    // Если человек уже редактирует настройки, обновляем только приглашение.
    if (settingsOpen() || dirty()) {
      firstFolder.phase = hasSearchSources(v.sources) ? "inactive" : "start";
      return renderFirstFolder();
    }
    load(v);
    renderChatSources();
    renderFirstFolder();
  } catch (error) {
    showFirstFolder("read-error", `Не удалось прочитать источники. ${errText(error)}`, false);
  }
}

async function chooseFirstFolder() {
  if (dirty() || settingsOpen()) return openSettings("sources");
  const { phase, detail, path: previousPath } = firstFolder;
  showFirstFolder("choosing");
  try {
    const path = await native().PickFolder();
    if (!path) return showFirstFolder(phase, detail);
    firstFolder.previous = { phase, detail, path: previousPath };
    firstFolder.path = path;
    showFirstFolder("confirm");
  } catch (error) {
    showFirstFolder("blocked", `Не удалось выбрать папку. ${errText(error)}`);
  }
}

function reportFirstFolderIndex(st, sources, focus = true) {
  if (st.error) return showFirstFolder("failed", `Индекс не собрался. ${st.error}`, focus);
  const saved = sources.find((s) => s.kind === "folder" && s.path === firstFolder.path && s.enabled);
  if (saved?.state !== "ok") {
    return showFirstFolder("failed", saved?.note || "Не удалось проверить доступ к выбранной папке.", focus);
  }
  if (st.extracting) {
    showFirstFolder("recognizing", "", focus);
    if (state.q) render();
    return;
  }
  if (!saved.count) return showFirstFolder("empty", "", focus);
  showFirstFolder("ready", "", focus);
  if (state.q) search(state.q);
}

async function updateFirstFolderAfterExtraction(st) {
  const path = firstFolder.path;
  try {
    const v = await native().Sources();
    if (firstFolder.phase !== "recognizing" || firstFolder.path !== path) return;
    // Sources может вернуть папку в индекс. Проверяем состояние после её запроса.
    const current = await native().IndexStatus();
    if (firstFolder.phase === "recognizing" && firstFolder.path === path && !current.building &&
        current.extracting === st.extracting && current.indexed === st.indexed) {
      reportFirstFolderIndex(current, v.sources, false);
    }
  } catch (error) {
    if (firstFolder.phase === "recognizing" && firstFolder.path === path) {
      showFirstFolder("failed", `Не удалось проверить индекс папки. ${errText(error)}`, false);
    }
  }
}

async function connectFirstFolder(retry) {
  if (dirty() || settingsOpen()) return openSettings("sources");
  const app = native();
  const path = firstFolder.path;
  showFirstFolder("saving");
  let committed = false;
  try {
    // Перечитываем конфиг перед записью, чтобы сохранить существующие
    // источники и исключения, в том числе выключенные.
    const { sources, exclude } = await app.Sources();
    const existing = sources.find((s) => s.kind === "folder" && s.path === path);
    if (existing?.enabled && !retry) {
      return showFirstFolder("blocked", "Эта папка уже подключена. Выберите другую или откройте источники.");
    }
    const next = sources.map((s) => sourcePayload(s === existing ? { ...s, enabled: true } : s));
    if (!existing) next.push(sourcePayload({ id: "", kind: "folder", path, enabled: true }));
    await app.SetSources(next, exclude || [], {});
    invalidateServers();
    committed = true;
    showFirstFolder("indexing");
    const st = await waitForSourceIndex(app);
    load(await app.Sources());
    setIndexed(st.indexed, st.skipped, st.recognizing, st.error);
    reportFirstFolderIndex(st, state.known);
  } catch (error) {
    const message = committed ? "Не удалось проверить индекс папки." : "Не удалось подключить папку.";
    showFirstFolder("failed", `${message} ${errText(error)}`);
  }
}

$("#first-folder").addEventListener("click", (event) => {
  const button = event.target.closest("button[data-first-folder]");
  if (!button || button.hidden || ["choosing", "saving", "indexing"].includes(firstFolder.phase)) return;
  switch (button.dataset.firstFolder) {
    case "add":
    case "another": chooseFirstFolder(); break;
    case "connect": connectFirstFolder(false); break;
    case "retry":
      if (firstFolder.phase === "read-error") readFirstSources();
      else connectFirstFolder(true);
      break;
    case "sources": openSettings("sources"); break;
    case "cancel":
      firstFolder.path = firstFolder.previous.path;
      showFirstFolder(firstFolder.previous.phase, firstFolder.previous.detail);
      break;
  }
});
if (native()) readFirstSources();

$("#save-settings").onclick = async () => {
  showError("");
  const btn = $("#save-settings");
  btn.disabled = true;
  setBusy(true);
  const p = payload();
  try {
    // Проверку делает Go: новая папка обязана существовать, иначе отказ с ее
    // именем и без изменений — ни конфига, ни индекса.
    await native().SetSources(p.sources, p.exclude, liveTokens());
    invalidateServers();
  } catch (e) {
    setBusy(false);
    showError(errText(e));
    btn.disabled = false;
    return;
  }
  $("#settings-note").innerHTML = `<span class="building"></span>Переиндексация…`;
  $("#indexed").innerHTML = `<span class="building"></span>переиндексация`;
  try {
    const st = await waitForSourceIndex(native());
    if (st.error) showError("Индекс не собрался: " + st.error);
    else hideIndexingScreen(); // экран первой сборки больше не нужен
    await refreshProblems(true);
    setIndexed(st.indexed, st.skipped, st.recognizing, st.error);
    load(await native().Sources()); // id новых источников и свежий счет
    await readFolderRights();
    // PDF появляются после фонового распознавания и повторной сборки.
    pendingSourceSearch = !st.error && st.extracting ? st : null;
    if (pendingSourceSearch && indexPollTimer !== null) scheduleIndexPoll(0);
    // Поиск — после обновления списка: у нового источника уже есть цвет.
    if (state.q) search(state.q);
    renderSources();
    loadServerStates();
    toast("Сохранено", " · " + $("#settings-note").textContent);
  } catch (e) {
    showError("Не удалось узнать статус индекса: " + errText(e));
    if (state.q) search(state.q); // сохранение прошло — выдача по новым источникам
    renderSources();
  } finally {
    setBusy(false); // панель не остается запертой ни при каком исходе
  }
};

// Esc в поле правки отменяет правку — и только ее: второй Esc закроет панель
// или спрячет окно. Иначе закрытие сняло бы фокус, и сохранение по уходу из
// поля записало бы ровно то, от чего человек отказался. Стоит раньше Esc
// панели: слушатели перехвата одного узла идут в порядке добавления.
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape" || e.isComposing || !(e.target instanceof Element)) return;
  const tab = e.target.closest("[data-tab-name]"), fact = e.target.closest("[data-mem-edit]");
  const queued = memState.qedit && e.target.closest("[data-mem-qtext]"), sugg = chatState.memNew?.edit && e.target.closest("[data-sugg-text]");
  if (!tab && !fact && !queued && !sugg) return;
  e.preventDefault(); e.stopImmediatePropagation();
  if (tab) { tab.value = state.tabs[Number(tab.dataset.tabName)].name; tab.blur(); }
  if (fact) { const f = factById(fact.dataset.memEdit); if (f) fact.textContent = f.text; fact.blur(); }
  if (queued) { memState.qedit = ""; renderPortrait(); }
  if (sugg) { chatState.memNew.edit = ""; renderChat(); }
}, true);
// Esc закрывает панель раньше, чем очищает поиск; ⌘, открывает ее, как в любом приложении macOS.
document.addEventListener("keydown", (e) => {
  // Поле со своим Esc (имя телефона) отменяет правку, а не закрывает всю панель.
  if (settingsOpen() && e.key === "Escape" && !e.target.closest?.("[data-esc-own]") && $("#update-dlg").hidden) { e.stopImmediatePropagation(); closeSettings(); } // окно обновления закрывается первым (#651)
  else if (modKey(e) && e.key === ",") { e.preventDefault(); e.stopImmediatePropagation(); openSettings("sources"); }
}, true);

// --- Вкладки поиска в панели ----------------------------------------------------
// Правка сохраняется сразу (SetTabs, без переиндексации) и сразу видна в
// полосе. В браузере (dev-режим) раздел только показывает набор.
function canEditTabs() {
  return tabLoad === "ready" && typeof native()?.SetTabs === "function";
}
// The native validator can retain a stale source or future tab, but
// cannot recreate it once removed. Preserve these during a reset.
function standardTabs() {
  return [...DEFAULT_TABS, ...state.tabs.filter(t => !visibleTab(t) || (t.kind === "source" && !sourceOf(t)))];
}
function renderTabSettings(force = false) {
  // Имя печатается в поле — не перерисовывать список под рукой: ввод пропал бы.
  if (!force && $("#tab-list").contains(document.activeElement) && document.activeElement.matches("input")) return;
  const editable = canEditTabs(), n = state.tabs.length;
  const what = (t) => {
    if (!visibleTab(t)) return `<span class="what gone">из новой версии окна</span>`;
    if (t.kind === "type") return `<span class="what">тип · ${esc(TYPE_NAME[t.value])}</span>`;
    if (t.kind === "view") return `<span class="what">экран · ${esc(SCREEN_TABS[t.value].short)}</span>`;
    const src = sourceOf(t);
    return src ? `<span class="what">источник · ${esc(label(src))}</span>` : `<span class="what gone">источник убран</span>`;
  };
  $("#tab-list").innerHTML = `<li class="fixed" data-tip="Все" data-tip-b="Эта вкладка всегда идет первой и показывает результаты из всех включенных источников."><span></span><span>Все</span><span class="what">всегда первая</span><span></span></li>` +
    state.tabs.map((t, i) => `<li data-tab-i="${i}">
      <span class="handle" draggable="${editable}" aria-hidden="true" data-tip="Перетащите" data-tip-b="чтобы сменить порядок вкладок">⠿</span>
      <input value="${esc(t.name)}" data-tab-name="${i}" data-tip="Имя вкладки" data-tip-b="Введите подпись и нажмите Enter. Содержимое вкладки сохранится." aria-label="Имя вкладки" ${editable && visibleTab(t) ? "" : "disabled"}>
      ${what(t)}
      <span class="tab-acts">
        <button data-tab-up="${i}" data-tip="Поднять вкладку" data-tip-b="Переместить вкладку на одну позицию ближе к началу строки." aria-label="Выше" ${editable && i ? "" : "disabled"}>↑</button>
        <button data-tab-down="${i}" data-tip="Опустить вкладку" data-tip-b="Переместить вкладку на одну позицию ближе к концу строки." aria-label="Ниже" ${editable && i < n - 1 ? "" : "disabled"}>↓</button>
        <button class="del" data-tab-del="${i}" data-tip="Убрать вкладку" data-tip-b="Скрыть вкладку из строки поиска. Файлы и источник сохранятся." aria-label="Убрать вкладку ${esc(t.name)}" ${editable ? "" : "disabled"}>✕</button>
      </span></li>`).join("");
  // «По типу…» — и типы выдачи, и экраны («Артефакты» — экраном, ревью #596), которых нет в наборе.
  const types = [...Object.keys(TYPE_NAME).map((v) => ["type", v, TYPE_NAME[v]]), ...Object.keys(SCREEN_TABS).map((v) => ["view", v, "экран «" + DEFAULT_TABS.find((t) => t.kind === "view" && t.value === v).name + "»"])]
    .filter(([k, v]) => !state.tabs.some((t) => t.kind === k && t.value === v));
  $("#tab-add-type").innerHTML = `<option value="">по типу…</option>` + types.map(([k, v, n]) => `<option value="${k}:${v}">${esc(n)}</option>`).join("");
  const srcs = state.known.filter((x) => !state.tabs.some((t) => t.kind === "source" && t.value === x.id));
  $("#tab-add-source").innerHTML = `<option value="">по источнику…</option>` + srcs.map((x) => `<option value="${esc(x.id)}">${esc(label(x))}</option>`).join("");
  $("#tab-add-type").disabled = !editable || !types.length;
  $("#tab-add-source").disabled = !editable || !srcs.length;
  const defaults = standardTabs();
  const standard = n === defaults.length && state.tabs.every((tab, i) =>
    ["kind", "value", "name"].every(key => tab[key] === defaults[i][key]));
  $("#tab-reset").disabled = !editable || standard;
  $("#tab-status").textContent = tabLoad === "loading" ? "Загружаем вкладки…" :
    tabLoad === "failed" ? "Не удалось загрузить вкладки. Перезапустите DVK Desktop, чтобы изменить их." :
    !editable ? "Здесь доступен только просмотр. Чтобы менять вкладки, откройте DVK Desktop." :
    tabNotice || (standard ? "Стандартные вкладки уже включены." : n ? "" :
      "Сейчас открыта только «Все». Кнопка «Вернуть стандартные» добавит ещё пять вкладок. Файлы останутся на месте.");
  dropStaleTip();
}
// Сохранения идут строго по очереди: Wails зовет привязки параллельно, и
// быстрые ↓↓ могли бы прийти в Go в обратном порядке. При отказе набор
// перечитывается из окна — откат к «прежнему» стер бы уже сохраненную правку.
let tabSaves = Promise.resolve();
let tabNotice = "";
let tabUndo;
function restoreTabEditor(next) {
  const field = $("#tab-list").querySelector("input:focus");
  const previous = field && next[Number(field.dataset.tabName)];
  const index = previous ? state.tabs.findIndex(t => tabKey(t) === tabKey(previous)) : -1;
  // Chromium can fire change synchronously when replacing a focused editor.
  // Detach it from delegated saves before the old row disappears.
  field?.removeAttribute("data-tab-name");
  renderTabSettings(true);
  if (!field) return;
  const replacement = $("#tab-list").querySelector('[data-tab-name="' + index + '"]');
  if (!replacement) { $("#tab-status").focus(); return; }
  if (field.value !== previous.name) replacement.value = field.value;
  replacement.focus();
  replacement.setSelectionRange(field.selectionStart, field.selectionEnd);
}
function saveTabs(next, head, rest = "", tone = "info") {
  if (!canEditTabs()) { renderTabSettings(); return; }
  if (tabUndo && undoFn === tabUndo) {
    undoFn = null;
    $("#toast").classList.remove("show");
  }
  tabNotice = "Сохраняем вкладки…";
  state.tabs = next;
  refreshTabs();
  renderTabSettings();
  tabSaves = tabSaves.then(async () => {
    const before = confirmedTabs;
    try {
      await native().SetTabs(next);
    } catch {
      if (state.tabs !== next) return;
      let saved;
      try { saved = (await native().Tabs()) || []; } catch { /* keep the last known selection */ }
      if (state.tabs !== next) return;
      if (saved) confirmedTabs = saved;
      state.tabs = confirmedTabs;
      tabNotice = saved ? "Не удалось сохранить вкладки. Показан последний сохранённый набор. Попробуйте ещё раз." :
        "Не удалось сохранить вкладки и проверить настройки. Откройте DVK Desktop заново.";
      refreshTabs();
      restoreTabEditor(next);
      return;
    }
    confirmedTabs = next;
    if (state.tabs !== next) return;
    tabNotice = head === "Стандартные вкладки восстановлены" ? head + "." : "";
    renderTabSettings();
    if (head) {
      tabUndo = () => saveTabs(before);
      toast(head, rest, tabUndo, tone, "settings");
    }
  });
}
// Имена «+ по типу» — из набора по умолчанию: одна копия, а не вторая.
const TYPE_TITLE = Object.fromEntries(DEFAULT_TABS.map((t) => [t.kind + ":" + t.value, t.name]));
$("#tab-list").addEventListener("click", (e) => {
  const b = e.target.closest("button");
  if (!b) return;
  const next = state.tabs.slice();
  let head, rest, tone;
  if (b.dataset.tabDel !== undefined) { const [gone] = next.splice(Number(b.dataset.tabDel), 1); head = "Вкладка убрана"; rest = ` · «${gone.name}»`; tone = "del"; }
  else if (b.dataset.tabUp !== undefined) { const i = Number(b.dataset.tabUp); [next[i - 1], next[i]] = [next[i], next[i - 1]]; head = `${i + 1}-я вкладка`; rest = ` · «${next[i - 1].name}»`; }
  else if (b.dataset.tabDown !== undefined) { const i = Number(b.dataset.tabDown); [next[i], next[i + 1]] = [next[i + 1], next[i]]; head = `${i + 3}-я вкладка`; rest = ` · «${next[i + 1].name}»`; }
  else return;
  saveTabs(next, head, rest, tone);
});
// Имя — по уходу из поля или Enter; пустое имя не сохраняется, поле
// возвращает прежнее.
$("#tab-list").addEventListener("change", (e) => {
  const inp = e.target.closest("[data-tab-name]");
  if (!inp) return;
  const i = Number(inp.dataset.tabName), name = inp.value.trim();
  if (!state.tabs[i]) return;
  if (!name) { inp.value = state.tabs[i].name; return; }
  if (name === state.tabs[i].name) return;
  const old = state.tabs[i].name;
  saveTabs(state.tabs.map((t, k) => (k === i ? { ...t, name } : t)), "Переименовано", ` · «${old}» → «${name}»`);
});
$("#tab-list").addEventListener("keydown", (e) => { if (e.key === "Enter" && e.target.matches("[data-tab-name]")) e.target.blur(); });
// «По умолчанию» — набор DEFAULT_TABS; прежний возвращается из подсказки.
$("#tab-reset").addEventListener("click", () => {
  const defaults = standardTabs();
  saveTabs(defaults.map(t => ({ ...t })), "Стандартные вкладки восстановлены",
    defaults.length > DEFAULT_TABS.length ? " · недоступные вкладки сохранены" : " · можно вернуть прежний набор");
});
// Перетаскивание ⠿, как у источников: линия над или под строкой показывает,
// куда встанет вкладка; «Вернуть» в подсказке — прежний порядок.
const tabList = $("#tab-list");
let tabDrag = null;
tabList.addEventListener("dragstart", (e) => {
  const row = e.target.closest?.(".handle") && e.target.closest("li[data-tab-i]");
  if (!row || !canEditTabs()) return;
  tabDrag = Number(row.dataset.tabI);
  row.classList.add("dragging");
  e.dataTransfer.effectAllowed = "move";
  e.dataTransfer.setData("text/plain", String(tabDrag));
});
tabList.addEventListener("dragover", (e) => {
  const row = e.target.closest("li[data-tab-i]");
  if (tabDrag === null || !row) return;
  e.preventDefault();
  const below = e.clientY > row.getBoundingClientRect().top + row.offsetHeight / 2;
  for (const r of tabList.children) r.classList.remove("drop-above", "drop-below");
  row.classList.add(below ? "drop-below" : "drop-above");
  row.dataset.below = below;
});
tabList.addEventListener("dragend", () => {
  tabDrag = null;
  for (const r of tabList.children) r.classList.remove("dragging", "drop-above", "drop-below");
});
tabList.addEventListener("drop", (e) => {
  const row = e.target.closest("li[data-tab-i]");
  if (tabDrag === null || !row) return;
  e.preventDefault();
  const from = tabDrag, over = Number(row.dataset.tabI), below = row.dataset.below === "true";
  if (from === over) return;
  const before = state.tabs, next = before.slice();
  const [moved] = next.splice(from, 1);
  let to = next.indexOf(before[over]);
  if (below) to++;
  next.splice(to, 0, moved);
  saveTabs(next, `${to + 2}-я вкладка`, ` · «${moved.name}»`);
});
$("#tab-add-type").addEventListener("change", (e) => {
  const [kind, v] = e.target.value.split(":");
  if (!v) return;
  const name = TYPE_TITLE[kind + ":" + v];
  saveTabs([...state.tabs, { name, kind, value: v }], "Вкладка добавлена", ` · «${name}»`);
});
$("#tab-add-source").addEventListener("change", (e) => {
  const s = state.known.find((x) => x.id === e.target.value);
  if (!s) return;
  saveTabs([...state.tabs, { name: label(s), kind: "source", value: s.id }], "Вкладка добавлена", ` · «${label(s)}»`);
});

function hideIndexingScreen() {
  const screen = $("#indexing");
  if (screen.hidden) return;
  screen.classList.add("leave");
  setTimeout(() => { screen.hidden = true; screen.classList.remove("leave"); }, 500);
}

// --- Оформление: акценты спектра ----------------------------------------------
// Порядок и id — те же, что в прототипе (outputs/2026-11-06_dvk-gradients.html)
// и в блоке «Спектр акцентами» style.css: выключенный акцент — класс no-<id> на
// body. Go хранит режим и свой набор (desktopconfig.Accents), списка не знает.
const ACCENTS = [
  ["vault-edge", "Сейф: кант", "кант двери и корпуса хранилища градиентом"],
  ["vault-dial", "Сейф: диск", "кольцо кодового диска градиентом"],
  ["vault-plate", "Сейф: табличка", "название на табличке градиентом"],
  ["vault-glow", "Сейф: свет", "свет внутри, когда дверь открывается"],
  ["tab-ink", "Черта вкладки", "линия под активной кнопкой шапки и рамка активной вкладки поиска"],
  ["search", "Поле поиска в фокусе", "рамка строки dvk find и курсор"],
  ["search-feedback", "Статусы поиска", "линия у подсказок, ошибок и подключения папки"],
  ["file-dates", "Даты файлов", "линия у возраста создания и изменения, использует палитру поиска"],
  ["row", "Выбранная строка", "рамка по контуру вместо полосы слева"],
  ["head", "Слово HEAD", "метка над поиском"],
  ["buttons", "Главные кнопки", "Открыть источник, Подключить, Сохранить"],
  ["chip", "Нажатый чип источника", "рамка от цвета источника"],
  ["indexing", "Индексация", "бегущая полоса и большое число"],
  ["panel-title", "Заголовок панели", "слово и верхний край панели"],
  ["marks", "Найденные слова", "подчеркивание совпадений"],
  ["tab-name", "Имя активной вкладки", "текст активной кнопки шапки и вкладки поиска"],
  ["dollar", "Знак $", "в строке поиска и командах"],
  ["bar-edge", "Нижний край шапки", "тонкая линия под шапкой"],
  ["branch", "Линия ветки", "от готового узла к HEAD"],
  ["pulse", "Точка статуса", "вращается у счета файлов"],
  ["count", "Счет в поиске", "число найденного в поле"],
  ["preview-line", "Черта шапки превью", "под заголовком документа"],
  ["icons", "Иконки в шапке", "папка и шестеренка"],
  ["scrollbar", "Ползунок прокрутки", "в выдаче и превью"],
  ["switch", "Переключатель", "включенный тумблер"],
  ["tip", "Подсказка", "рамка всплывающей подсказки"],
  ["hover", "Наведение на строку", "мягкий перелив слева"],
  ["model-head", "Чат и модель · разделы", "Номера раскрытых разделов настроек"],
  ["model-choice", "Чат и модель · выбор", "Рамки выбранных голосов, способов записи и поиска"],
  ["model-voice", "Чат и модель · озвучка", "Карточка активного голоса и модели"],
  ["model-crop", "Маркеты · кадрирование", "Рамка предпросмотра 3:4 без полей"],
  ["chat-send", "Кнопка «Спросить»", "главная кнопка чата"],
  ["chat-mode", "Чат · режим", "выбор текста или изображения"],
  ["chat-provider", "Чат · провайдер", "активное подключение для следующего запроса"],
  ["chat-result", "Чат · изображение", "рамка готового кадра"],
  ["chat-field", "Поле вопроса в фокусе", "рамка поля чата"],
  ["chat-active", "Открытый чат", "перелив в колонке чатов"],
  ["chat-grip", "Край колонки чата", "линия, за которую тянут ширину"],
  ["chat-user", "Ваш вопрос", "рамка сообщения в чате"],
  ["chat-pane", "Значки колонок", "нажатые значки чатов и документов"],
  ["chat-new", "Новый чат", "плюс в колонке чатов"],
  ["chat-docs", "Счет документов", "число документов чата"],
  ["chat-thinking", "Ожидание ответа", "бегущая полоса, пока модель думает"],
  ["chat-title", "Заголовок чата", "название в шапке разговора"],
  ["st-money", "Шкала расхода", "полоса «потрачено» в Деньгах статистики"],
  ["help-title", "Справка: заголовок", "слово «Справка» спектром"],
  ["help-search", "Справка: поиск", "рамка поиска в фокусе"],
  ["help-nav", "Справка: раздел", "переливающаяся черта у открытого раздела"],
  ["help-anim", "Справка: появление", "строки раздела выезжают по очереди"],
  ["lesson-edge", "Справка: учебные задания", "градиентная линия в шапке учебного окна"],
  ["update-accent", "Обновление DVK", "спектр доступного обновления, номера версии и шкалы загрузки"],
  ["capability-edge", "Подключения: линии возможностей", "градиентные линии слева у карточек встроенных возможностей"],
  ["connection-cards", "Подключения: карточки сервисов", "контур активных подключений градиентом"],
  ["connection-fields", "Подключения: поля форм", "цветная рамка поля при вводе данных"],
  ["source-rights", "Источники: права агента", "градиентное подчеркивание открытого раздела прав"],
  ["telegram-connection", "Telegram: карточка подключения", "градиентная рамка подключения и контура полей в фокусе"],
  ["telegram-dialog", "Telegram: окно подписок", "градиентный кант отдельной панели подписок"],
  ["telegram-subscriptions", "Telegram: активные подписки", "холодный спектр рамки включенной подписки"],
  ["telegram-actions", "Telegram: кнопка настройки", "градиентная рамка кнопки открытия подписок"],
  ["fin-src", "Финансы: источник", "имя источника данных над витриной"],
  ["mm-title", "Память: заголовок", "слово «Память» спектром"],
  ["mm-meter", "Память: шкала", "заполнение горячего слоя спектром; у потолка оранжевая, выше красная"],
  ["mm-nav", "Память: раздел", "переливающаяся черта у открытого раздела"],
  ["mh-signal", "Здоровье: сигнал", "рамка с переливом, когда памяти нужно внимание"],
  ["mh-score", "Здоровье: счет", "число и шкала здоровья переливом"],
  ["mh-heat", "Здоровье: ритм", "клетки ритма градиентом"],
  ["ac-buttons", "Машины: главные кнопки", "«Сканировать машину», «Запустить скан» и «Сохранить» в форме машины"],
  ["scan-run", "Машины: ход скана", "бегущая полоса, пока идет скан по ssh"],
  ["art-buttons", "Артефакты: кнопки версии", "Открыть, Просмотр, В Finder, Актуальная, Заметка, Описать, Новая версия — рамкой градиента; палитра в «Артефакты» ниже"],
  ["art-pick", "Артефакты: «сравнить»", "отметка и подпись цветом палитры"],
  ["mk-title", "Маркеты: заголовок", "слово «Маркеты» градиентом; палитра в «Маркеты» ниже"],
  ["mk-tab", "Маркеты: вкладка", "рамка раздела и черта под шапкой"],
  ["mk-market-nav", "Маркеты: выбор площадки", "рамка открытой страницы"],
  ["mk-ym-cards", "Яндекс Маркет: карточки", "рамки заказов и остатков"],
  ["mk-ym-controls", "Яндекс Маркет: поля", "рамка поля в фокусе"],
  ["mk-ym-load", "Яндекс Маркет: загрузка", "рамка основной кнопки"],
  ["mk-score", "Маркеты: оценка", "значок оценки градиентом; без него — цвет по уровню: зеленый, желтый, красный"],
  ["mk-spark", "Маркеты: график сезона", "линия продаж по месяцам градиентом"],
  ["mk-row", "Маркеты: выбранная ниша", "черта градиентом у выбранной строки"],
  ["mk-buttons", "Маркеты: главные кнопки", "«Открыть выгрузку» и «Сравнить» рамкой градиента"],
  ["mk-advice", "Маркеты: советы", "плашка совета цветом его вида: рамка градиентом, заливка и заголовок; без нее — тонкая рамка, цвет остается у значка"],
  ["mk-ads", "Маркеты: реклама", "рамка последнего рекламного отчета градиентом"],
  ["mk-load", "Маркеты: загрузка кабинета", "заливка полосы «Загрузить из Ozon» градиентом и блик по ней"],
  ["mk-unit", "Маркеты: юнит-экономика", "рамка результата расчета по товару градиентом"],
  ["mk-draft-panels", "Маркеты: новая карточка", "градиентные линии заголовков редактора карточки"],
  ["mk-draft-fields", "Маркеты: поля карточки", "градиентная рамка поля при фокусе"],
  ["mk-draft-analogs", "Маркеты: аналоги товара", "тонкая цветная линия под заголовком сохраненных аналогов"],
  ["mk-attention", "Маркеты: проверка отклонений", "градиентная линия в шапке проверки отчетов и настроек сводки"],
  ["mk-attention-actions", "Маркеты: переход к отклонениям", "цветные рамки кнопок перехода к исходным отчетам"],
  ["mk-ledger-totals", "Маркеты: итоги управленческого отчета", "спектр в верхней линии карточек показателей"],
  ["mk-ledger-sections", "Маркеты: разделы отчета", "градиентная рамка открытого раздела и кнопок перехода"],
  ["mk-ledger-panels", "Маркеты: сводные таблицы", "градиентные рамки таблиц по товарам и площадкам"],
  ["mk-wb-reports", "Wildberries: отчеты", "цветовые акценты карточек финансового отчета и итогов"],
];
const ACCENT_IDS = ACCENTS.map((a) => a[0]);
state.accents = { mode: "", off: [] }; // режим "" — твой выбор: все, кроме off
// offNow — какие акценты выключены сейчас, с учетом режима.
const offNow = (a) => (a.mode === "all" ? [] : a.mode === "none" ? ACCENT_IDS : (a.off || []));
function applyAccents() {
  const off = offNow(state.accents);
  for (const id of ACCENT_IDS) document.body.classList.toggle("no-" + id, off.includes(id));
  acLoginApply(); // цвет плашки логина в «Доступах»
  mhApply(); // палитра, скорость, ползунки и громкость сигнала здоровья памяти
  agApply(); // палитра и поведение кнопок «Артефактов»
  searchFeedbackApply();
  document.body.dataset.helpText = helpTextSize();
  document.body.dataset.helpNav = helpNavigation();
  mkApply(); // палитра, анимация, график и плотность «Маркетов»
  telegramLookApply();
  refreshTabs(); // вид шапки — тоже в оформлении; render возвращает числа у вкладок
}
function renderAccentList() {
  const off = offNow(state.accents), editable = !!native();
  const words = $("#accent-filter").value.toLowerCase().replace(/ё/g, "е").trim().split(/\s+/).filter(Boolean);
  const matches = ACCENTS.filter(([, title, detail]) => {
    const text = (title + " " + detail).toLowerCase().replace(/ё/g, "е");
    return words.every((word) => text.includes(word));
  });
  const list = $("#accent-list");
  const focus = list.contains(document.activeElement) ? document.activeElement.dataset.accent : null;
  list.innerHTML = matches.map(([id, t, w]) => {
    const on = !off.includes(id);
    return `<li${mkTip(t, w)}><span class="t">${esc(t)}</span><span class="w">${esc(w)}</span>
      <button class="sw" role="switch" aria-checked="${on}" aria-label="${on ? "Выключить" : "Включить"}: ${esc(t)}" data-accent="${id}"${mkTip(t, (on ? "Убрать акцент. " : "Показать акцент. ") + w)} ${editable ? "" : "disabled"}></button></li>`;
  }).join("");
  if (focus) list.querySelector(`[data-accent="${CSS.escape(focus)}"]`)?.focus({ preventScroll: true });
  $("#accent-filter-status").textContent = words.length
    ? matches.length ? `Найдено ${matches.length} из ${ACCENTS.length}` : "Акцент по этому запросу не найден."
    : "";
}
$("#accent-filter").addEventListener("input", renderAccentList);

function renderAccents() {
  const a = state.accents, editable = !!native();
  $("#accent-mine-n").textContent = ACCENT_IDS.filter((id) => !(a.off || []).includes(id)).length;
  $("#accent-all-n").textContent = ACCENT_IDS.length;
  for (const b of document.querySelectorAll("#accent-presets [data-preset]")) {
    b.setAttribute("aria-pressed", (b.dataset.preset === "mine" ? "" : b.dataset.preset) === (a.mode || ""));
    b.disabled = !editable;
  }
  renderAccentList();
  renderLookAccess();
  renderLookHeader();
  renderLookSearch();
  $("#help-text-size").value = helpTextSize();
  $("#help-text-size").disabled = !editable;
  $("#help-navigation").value = helpNavigation();
  $("#help-navigation").disabled = !editable;
  $("#file-action-details").value = fileActionDetailsMode();
  $("#file-action-details").disabled = !editable;
  renderLookHealth();
  renderLookArtifacts();
  renderLookMarkets();
  renderLookTelegram();
}
function telegramLook() {
  const look = state.accents.look || {}, allowed = ["cool","spectrum","emerald","gold","mono","custom"];
  const palette = allowed.includes(look["telegram-grad"]) ? look["telegram-grad"] : "cool";
  return {palette, c1:/^#[0-9a-f]{6}$/i.test(look["telegram-c1"]||"")?look["telegram-c1"]:"#5e8fd0",c2:/^#[0-9a-f]{6}$/i.test(look["telegram-c2"]||"")?look["telegram-c2"]:"#8fc79a"};
}
function telegramLookApply() {
  const {palette,c1,c2}=telegramLook();
  document.body.dataset.telegramPalette=palette;
  if(palette==="custom")document.body.style.setProperty("--tg-grad",`linear-gradient(100deg,${c1},${c2})`);
  else document.body.style.removeProperty("--tg-grad");
}
function renderLookTelegram() {
  const {palette,c1,c2}=telegramLook();
  $("#telegram-palette").value=palette;
  $("#telegram-palette-colors").hidden=palette!=="custom";
  $("#telegram-c1").value=c1;$("#telegram-c2").value=c2;
  for(const el of $("#look-telegram").querySelectorAll("input,select"))el.disabled=!native();
}
$("#look-telegram").addEventListener("change",event=>{
  const key={"telegram-palette":"telegram-grad","telegram-c1":"telegram-c1","telegram-c2":"telegram-c2"}[event.target.id];
  if(key)saveAccents({...state.accents,look:{...state.accents.look,[key]:event.target.value}});
});
// «Оформление → Здоровье памяти»: палитра, перелив и громкость сигнала (accents.look).
// По умолчанию перелив включен: сигнал должен бросаться в глаза.
const MH_GRADS = { spectrum: "Спектр DVK", gold: "Золото", ice: "Лед", dusk: "Закат", mono: "Без цвета", custom: "Свои цвета" };
const MH_ANIMS = [["full", "перелив"], ["none", "без анимации"]];
const MH_SIGNALS = [["loud", "заметный: карточка над экраном"], ["calm", "спокойный: одна строка"]];
// Ползунки: ключ в accents.look, пределы, шаг, единица, подпись, значение по умолчанию.
const MH_RANGES = [
  ["health-speed", 2, 30, 1, " с", "Скорость перелива", 6, "меньше секунд — быстрее; без анимации не действует"],
  ["health-edge", 1, 4, 1, " px", "Толщина рамки сигнала", 2, "у «спокойного» сигнала рамка всегда 1 px"],
  ["health-tint", 0, 20, 1, " %", "Тонировка карточки", 7, "насколько карточка сигнала подкрашена цветом состояния"],
];
const MH_HEX = /^#[0-9a-fA-F]{6}$/;
const SEARCH_FEEDBACK_COLORS = ["search-c1", "search-c2"];
function searchFeedbackLook() {
  const look = state.accents.look || {};
  const grad = Object.hasOwn(MH_GRADS, look["search-grad"]) ? look["search-grad"] : "ice";
  const colors = SEARCH_FEEDBACK_COLORS.map((key, i) =>
    MH_HEX.test(look[key] || "") ? look[key] : ["#5e8fd0", "#8fc79a"][i]);
  return { grad, colors };
}

function searchFeedbackApply({ grad, colors } = searchFeedbackLook()) {
  const { style } = document.body;
  if (grad === "custom") style.setProperty("--search-feedback-gradient", `linear-gradient(180deg, ${colors[0]}, ${colors[1]})`);
  else style.removeProperty("--search-feedback-gradient");
  for (const el of document.querySelectorAll(".feedback-accent, .search-feedback-swatch")) {
    el.className = `gs ${el.matches(".feedback-accent") ? "feedback-accent" : "search-feedback-swatch"} ink-${grad}`;
  }
}

function renderLookSearch() {
  const { grad, colors } = searchFeedbackLook();
  const palette = $("#search-feedback-palette");
  if (!palette.options.length) {
    for (const [id, name] of Object.entries(MH_GRADS)) palette.add(new Option(name, id));
  }
  palette.value = grad;
  palette.disabled = !native();
  $("#search-feedback-colors").hidden = grad !== "custom";
  document.querySelectorAll("[data-search-color]").forEach((input, i) => {
    input.value = colors[i];
    input.disabled = !native();
  });
}

$("#look-search").addEventListener("input", (event) => {
  if (!event.target.matches("[data-search-color]")) return;
  const colors = [...document.querySelectorAll("[data-search-color]")].map((input) => input.value);
  searchFeedbackApply({ grad: "custom", colors });
});
$("#look-search").addEventListener("change", (event) => {
  if (!native()) return;
  const key = event.target.id === "search-feedback-palette" ? "search-grad" : event.target.dataset.searchColor;
  if (key) saveAccents({ ...state.accents, look: { ...state.accents.look, [key]: event.target.value } });
});
function mhLook() {
  const l = state.accents.look || {};
  const pick = (v, list, d) => (list.includes(v) ? v : d);
  const num = (k, lo, hi, d) => { const n = Math.round(+l[k]); return Number.isFinite(n) && n >= lo && n <= hi ? n : d; };
  return {
    grad: pick(l["health-grad"], Object.keys(MH_GRADS), "spectrum"), anim: pick(l["health-anim"], MH_ANIMS.map((x) => x[0]), "full"), signal: pick(l["health-signal"], MH_SIGNALS.map((x) => x[0]), "loud"),
    speed: num("health-speed", 2, 30, 6), edge: num("health-edge", 1, 4, 2), tint: num("health-tint", 0, 20, 7),
    c1: MH_HEX.test(l["health-c1"] || "") ? l["health-c1"] : "#f0953e", c2: MH_HEX.test(l["health-c2"] || "") ? l["health-c2"] : "#5aa9e6",
  };
}
// mhApply кладет вид на body: палитру и числа ползунков. Свои цвета — в переменные, остальное — в CSS.
function mhApply(L = mhLook()) {
  const st = document.body.style, b = document.body.dataset;
  b.mhg = L.grad; b.mha = L.anim; b.mhs = L.signal;
  st.setProperty("--mh-speed", L.speed + "s"); st.setProperty("--mh-edge", L.edge + "px"); st.setProperty("--mh-tint", L.tint + "%");
  for (const [i, v] of [[1, L.c1], [2, L.c2], [3, L.c1], [4, L.c2]]) {
    if (L.grad === "custom") st.setProperty("--mh" + i, v); else st.removeProperty("--mh" + i);
  }
}
function renderLookHealth() {
  const host = $("#look-health"); if (!host) return;
  const L = mhLook(), dis = native() ? "" : " disabled";
  const tips = {
    "health-grad": "Изменить цвета счета, шкалы и ритма. При проблемах сигнал станет красным.",
    "health-anim": "Включить или остановить перелив цветов на экране здоровья.",
    "health-signal": "Выбрать, как показывать проблемы. Точка у кнопки «Память» останется видна.",
  };
  const chip = (k, v, label, on, extra = "") => `<button class="look-chip" data-hl="${k}" data-v="${v}" aria-pressed="${on}"${mkTip(label, tips[k])}${dis}>${extra}${esc(label)}</button>`;
  const grads = Object.entries(MH_GRADS).map(([g, n]) => chip("health-grad", g, n, L.grad === g, g === "custom" ? `<i class="gs" style="background:linear-gradient(90deg,${L.c1},${L.c2})"></i>` : `<i class="gs ink-${g}"></i>`)).join("");
  const colors = L.grad === "custom" ? `<label class="muted" data-tip="Начало градиента" data-tip-b="Изменить первый цвет шкалы и счета здоровья.">от <input type="color" data-hc="health-c1" value="${L.c1}"${dis}></label> <label class="muted" data-tip="Конец градиента" data-tip-b="Изменить второй цвет шкалы и счета здоровья.">до <input type="color" data-hc="health-c2" value="${L.c2}"${dis}></label>` : "";
  const ranges = MH_RANGES.map(([k, lo, hi, step, unit, name, , tip]) => `<div class="row"><span${mkTip(name, tip)}>${name}</span><div class="opts look-range"><input type="range" data-hr="${k}"${mkTip(name, tip)} min="${lo}" max="${hi}" step="${step}" value="${L[k.slice(7)]}" aria-label="${name}"${dis}><output>${L[k.slice(7)]}${unit}</output><span class="muted">${tip}</span></div></div>`).join("");
  host.innerHTML = `
    <div class="row"><span data-tip="Градиент" data-tip-b="Выберите готовую палитру или задайте начальный и конечный цвета вручную.">Градиент</span><div class="opts">${grads}${colors}
      <span class="muted">цвета счета, шкалы, ритма и черты раздела; при проблемах сигнал краснеет сам</span></div></div>
    <div class="row"><span${mkTip("Анимация", tips["health-anim"])}>Анимация</span><div class="opts">${MH_ANIMS.map(([v, n]) => chip("health-anim", v, n, L.anim === v)).join("")}</div></div>
    ${ranges}
    <div class="row"><span${mkTip("Сигнал о проблемах", tips["health-signal"])}>Сигнал о проблемах</span><div class="opts">${MH_SIGNALS.map(([v, n]) => chip("health-signal", v, n, L.signal === v)).join("")}
      <span class="muted">точка у кнопки «Память» в шапке остается в любом случае</span></div></div>
    <div class="row"><span></span><div class="opts"><button class="look-chip" data-hl-reset${dis} data-tip="Сбросить вид здоровья" data-tip-b="Вернуть исходные цвета, анимацию, размеры и вид сигнала о проблемах.">Сбросить вид здоровья</button>
      <span class="muted">отдельные элементы включаются выше, в списке «Здоровье: …»</span></div></div>`;
}
const MH_KEYS = ["health-grad", "health-anim", "health-signal", "health-speed", "health-edge", "health-tint", "health-c1", "health-c2"];
const mhSave = (patch, repaint) => saveAccents({ ...state.accents, look: { ...(state.accents.look || {}), ...patch } }, repaint);
$("#look-health").addEventListener("click", (e) => {
  if (!native()) return;
  if (e.target.closest("[data-hl-reset]")) {
    const look = { ...(state.accents.look || {}) };
    for (const k of MH_KEYS) delete look[k];
    saveAccents({ ...state.accents, look });
    toast("Сброшено", " · вид здоровья памяти по умолчанию");
    return;
  }
  const b = e.target.closest("[data-hl]"); if (!b) return;
  mhSave({ [b.dataset.hl]: b.dataset.v });
});
// Ползунок двигается вживую (виден результат), сохраняется при отпускании.
$("#look-health").addEventListener("input", (e) => {
  const r = e.target.closest("[data-hr]");
  if (r) {
    const def = MH_RANGES.find((x) => x[0] === r.dataset.hr);
    r.nextElementSibling.textContent = r.value + def[4];
    mhApply({ ...mhLook(), [r.dataset.hr.slice(7)]: +r.value });
    return;
  }
  const c = e.target.closest("[data-hc]");
  if (c) mhApply({ ...mhLook(), [c.dataset.hc.slice(7)]: c.value });
});
$("#look-health").addEventListener("change", (e) => {
  if (!native()) return;
  const r = e.target.closest("[data-hr]"), c = e.target.closest("[data-hc]");
  if (r) mhSave({ [r.dataset.hr]: r.value });
  else if (c) mhSave({ [c.dataset.hc]: c.value });
});
// «Оформление → Артефакты» (accents.look art-*): палитра кнопок версии, когда
// видна рамка и перелив. Владелец 12.11: в темной теме кнопок не видно, нужна
// гибкость под человека — палитры как у здоровья памяти, свои цвета, тихий режим.
const AG_MODES = [["fill", "рамка и заливка"], ["always", "только рамка"], ["hover", "рамка при наведении"]];
const AG_ANIMS = [["full", "перелив при наведении"], ["none", "без анимации"]];
const AG_PDF_TEXT = [["normal", "Обычный"], ["large", "Крупный"]];
const AG_KEYS = ["art-grad", "art-mode", "art-anim", "art-c1", "art-c2", "pdf-text-size"];
function agLook() {
  const l = state.accents.look || {};
  const pick = (v, list, d) => (list.includes(v) ? v : d);
  return {
    grad: pick(l["art-grad"], Object.keys(MH_GRADS), "ice"), mode: pick(l["art-mode"], AG_MODES.map((x) => x[0]), "fill"), anim: pick(l["art-anim"], AG_ANIMS.map((x) => x[0]), "full"),
    pdfText: pick(l["pdf-text-size"], AG_PDF_TEXT.map(([value]) => value), "normal"),
    c1: MH_HEX.test(l["art-c1"] || "") ? l["art-c1"] : "#5e8fd0", c2: MH_HEX.test(l["art-c2"] || "") ? l["art-c2"] : "#8fc79a",
  };
}
function agApply(L = agLook()) {
  const st = document.body.style, b = document.body.dataset;
  b.ag = L.grad; b.agm = L.mode; b.aga = L.anim;
  b.pdfText = L.pdfText;
  for (const [i, v] of [[1, L.c1], [2, L.c2], [3, L.c2]]) {
    if (L.grad === "custom") st.setProperty("--ag" + i, v); else st.removeProperty("--ag" + i);
  }
}
function renderLookArtifacts() {
  const host = $("#look-artifacts"); if (!host) return;
  const L = agLook(), dis = native() ? "" : " disabled";
  const active = document.activeElement;
  const focus = !host.contains(active) ? "" :
    active.dataset.al ? `[data-al="${active.dataset.al}"][data-v="${active.dataset.v}"]` :
    active.dataset.ac ? `[data-ac="${active.dataset.ac}"]` :
    active.hasAttribute("data-al-reset") ? "[data-al-reset]" : "";
  const tips = {
    "art-grad": "Изменить цвета рамки версии и отметки сравнения.",
    "art-mode": "Выбрать, когда показывать рамку и заливку кнопки версии.",
    "art-anim": "Включить или остановить перелив цвета при наведении на версию.",
    "pdf-text-size": "Изменить размер встроенного и распознанного текста в карточке PDF.",
  };
  const chip = (k, v, label, on, extra = "") => `<button class="look-chip" data-al="${k}" data-v="${v}" aria-pressed="${on}"${mkTip(label, tips[k])}${dis}>${extra}${esc(label)}</button>`;
  const grads = Object.entries(MH_GRADS).map(([g, n]) => chip("art-grad", g, n, L.grad === g, g === "custom" ? `<i class="gs" style="background:linear-gradient(90deg,${L.c1},${L.c2})"></i>` : `<i class="gs ink-${g}"></i>`)).join("");
  const colors = L.grad === "custom" ? `<label class="muted" data-tip="Начало градиента" data-tip-b="Изменить первый цвет рамки версии и отметки сравнения.">от <input type="color" data-ac="art-c1" value="${L.c1}"${dis}></label> <label class="muted" data-tip="Конец градиента" data-tip-b="Изменить второй цвет рамки версии и отметки сравнения.">до <input type="color" data-ac="art-c2" value="${L.c2}"${dis}></label>` : "";
  host.innerHTML = `
    <div class="row"><span data-tip="Градиент" data-tip-b="Выберите готовую палитру или задайте начальный и конечный цвета вручную.">Градиент</span><div class="opts">${grads}${colors}
      <span class="muted">рамка кнопок версии и отметка «сравнить»</span></div></div>
    <div class="row"><span${mkTip("Рамка", tips["art-mode"])}>Рамка</span><div class="opts">${AG_MODES.map(([v, n]) => chip("art-mode", v, n, L.mode === v)).join("")}
      <span class="muted">при наведении — спокойнее, когда версий много</span></div></div>
    <div class="row"><span${mkTip("Анимация", tips["art-anim"])}>Анимация</span><div class="opts">${AG_ANIMS.map(([v, n]) => chip("art-anim", v, n, L.anim === v)).join("")}</div></div>
    <div class="row"><span${mkTip("Текст PDF", tips["pdf-text-size"])}>Текст PDF</span><div class="opts" role="group" aria-label="Размер текста PDF">${AG_PDF_TEXT.map(([value, label]) => chip("pdf-text-size", value, label, L.pdfText === value)).join("")}
      <span class="muted">размер распознанного и встроенного текста в карточке</span></div></div>
    <div class="row"><span></span><div class="opts"><button class="look-chip" data-al-reset${dis} data-tip="Сбросить вид Артефактов" data-tip-b="Вернуть исходную рамку, анимацию и размер текста PDF.">Сбросить вид Артефактов</button>
      <span class="muted">кнопки и «сравнить» выключаются выше, в списке «Артефакты: …»</span></div></div>`;
  if (focus) host.querySelector(focus)?.focus();
}

$("#look-artifacts").addEventListener("click", (e) => {
  if (!native()) return;
  if (e.target.closest("[data-al-reset]")) {
    const look = { ...(state.accents.look || {}) };
    for (const k of AG_KEYS) delete look[k];
    saveAccents({ ...state.accents, look });
    toast("Сброшено", " · вид Артефактов по умолчанию");
    return;
  }
  const b = e.target.closest("[data-al]"); if (!b) return;
  mhSave({ [b.dataset.al]: b.dataset.v }, b.dataset.al === "pdf-text-size" ? agApply : undefined);
});
// Цвет меняется вживую, сохраняется при отпускании.
$("#look-artifacts").addEventListener("input", (e) => {
  const c = e.target.closest("[data-ac]"); if (!c) return;
  const L = { ...agLook(), [c.dataset.ac.slice(4)]: c.value };
  agApply(L);
  const sw = $('#look-artifacts [data-v="custom"] .gs'); if (sw) sw.style.background = `linear-gradient(90deg,${L.c1},${L.c2})`; // образец не ждет отпускания
});
$("#look-artifacts").addEventListener("change", (e) => { const c = e.target.closest("[data-ac]"); if (c && native()) mhSave({ [c.dataset.ac]: c.value }); });
// «Оформление → Шапка»: вид, подписи и градиент подчеркивания; порядок модулей —
// в «Модули», порядок вкладок поиска — перетаскиванием в «Вкладки».
function renderLookHeader() {
  const host = $("#look-header"); if (!host) return;
  const L = hdrLook(), dis = native() ? "" : " disabled";
  const chip = (k, v, label, tip = "", pre = "") => `<button class="look-chip" data-hlook="${k}" data-v="${v}" aria-pressed="${L[k.slice(7)] === v}"${mkTip(label, tip)}${dis}>${pre}${esc(label)}</button>`;
  host.innerHTML = `
    <div class="row"><span data-tip="Вид шапки" data-tip-b="Выберите, где будут кнопки модулей и вкладки поиска.">Вид</span><div class="opts">${HDR_MODES.map(([v, n, w]) => chip("header-mode", v, n, w)).join("")}</div></div>
    <div class="row"><span data-tip="Подписи кнопок" data-tip-b="Показывать текст, значки или оба элемента, пока хватает места.">Подписи</span><div class="opts">${HDR_LABELS.map(([v, n]) => chip("header-labels", v, n, "Задать вид кнопок в шапке. Если места мало, останутся значки.")).join("")}
      <span class="muted">тесно — остаются значки: шапка не прокручивается</span></div></div>
    <div class="row"><span data-tip="Активная вкладка" data-tip-b="Цвет линии помогает найти выбранную вкладку в шапке.">Подчеркивание</span><div class="opts">${HDR_INKS.map(([v, n]) => chip("header-ink", v, n, "Выбрать цвет линии под активной вкладкой.", `<i class="gs ink-${v}"></i>`)).join("")}</div></div>`;
}
$("#look-header").addEventListener("click", (e) => {
  const b = e.target.closest("[data-hlook]"); if (!b || !native()) return;
  saveAccents({ ...state.accents, look: { ...(state.accents.look || {}), [b.dataset.hlook]: b.dataset.v } });
});
// Сохранения по очереди, как у вкладок; при отказе — перечитать из окна.
let accentSaves = Promise.resolve(), latestAccentSave = 0;
function saveAccents(next, repaint = applyAccents) {
  const request = ++latestAccentSave;
  state.accents = next;
  repaint();
  renderAccents();
  accentSaves = accentSaves.then(() => native().SetAccents(next)).then(() => {
    if (request === latestAccentSave) showError("");
  }).catch(async (e) => {
    if (request !== latestAccentSave) return;
    showError("Оформление не сохранено: " + errText(e));
    try {
      const saved = await native().Accents();
      if (request !== latestAccentSave) return;
      state.accents = saved;
      repaint();
      renderAccents();
    } catch { /* остается то, что на экране */ }
  });
}
$("#accent-presets").addEventListener("click", (e) => {
  const b = e.target.closest("[data-preset]");
  if (!b || !native()) return;
  const mode = b.dataset.preset === "mine" ? "" : b.dataset.preset;
  saveAccents({ ...state.accents, mode, off: state.accents.off || [] }); // look (выбор значений) не теряется
  // Кнопки «Сохранить» у оформления нет: правка сохраняется сразу — об этом и плашка.
  toast("Сохранено", " · оформление: " + b.textContent.trim());
});
// Щелчок по переключателю правит твой выбор от того, что видно сейчас, и
// включает его: человек меняет то, что видит.
$("#accent-list").addEventListener("click", (e) => {
  const b = e.target.closest("[data-accent]");
  if (!b || !native()) return;
  const id = b.dataset.accent, off = offNow(state.accents), before = { ...state.accents };
  const on = off.includes(id), what = (ACCENTS.find(([x]) => x === id) || [, id])[1];
  saveAccents({ ...state.accents, mode: "", off: on ? off.filter((x) => x !== id) : [...off, id] });
  // Отмена возвращает только переключатели: выбор значений (look) мог поменяться после.
  toast(on ? "Включено" : "Выключено", ` · ${what}`, () => saveAccents({ ...state.accents, mode: before.mode, off: before.off }), on ? "info" : "off");
});
if (native()) native().Accents().then((a) => { state.accents = a || { mode: "", off: [] }; applyAccents(); }).catch(() => {});

// --- Модули окна (#435, G4) -----------------------------------------------------
// showModule opens a module in place of the search (id) or returns to the search
// (null), and reports whether a module is open. Фрейм грузится при первом
// открытии и дальше живет: вкладка туда-обратно не перезагружает витрину.
function showModule(id) {
  const mod = id && MODULES[id];
  if (!mod || mod.view) {
    const f = $("#module-frame");
    // Ушли с «Браузера» на другой экран: скрытая страница иначе продолжала бы опрашивать кадры и рисовать.
    if (f.dataset.shown === "browser") { f.src = "about:blank"; f.dataset.src = ""; }
    f.dataset.shown = "";
  }
  // Подсказка графика не переживает уход с вкладки; stTipHide объявлен ниже и при первом вызове еще недоступен.
  const stTipNow = document.querySelector(".st-tip"); if (stTipNow) stTipNow.hidden = true;
  $("#app").classList.toggle("module-open", !!mod);
  $("#module-view").hidden = !mod || !!mod.view;
  const chatWasOpen = !$("#chat-view").hidden;
  $("#chat-view").hidden = !mod || mod.view !== "chat";
  if (chatWasOpen && $("#chat-view").hidden) refreshChatCost();
  const statsWasOpen = !$("#stats-view").hidden;
  $("#stats-view").hidden = !mod || mod.view !== "stats";
  if (statsWasOpen && $("#stats-view").hidden) comparison?.hide();
  $("#access-view").hidden = !mod || mod.view !== "access";
  const mmWasOpen = !$("#memory-view").hidden; // render() зовет showModule часто: не перечитывать память зря
  $("#memory-view").hidden = !mod || mod.view !== "memory";
  const helpWasOpen = !$("#help-view").hidden; // render() зовет showModule часто: не сбивать фокус и выбор
  $("#help-view").hidden = !mod || mod.view !== "help";
  $("#markets-view").hidden = !mod || mod.view !== "markets";
  if (!mod || mod.view !== "access") acLeave();
  if (mod && mod.view === "chat") openChatView();
  else if (mod && mod.view === "stats") openStats();
  else if (mod && mod.view === "access") openAccess();
  else if (mod && mod.view === "memory") { if (!mmWasOpen) openMemory(); }
  else if (mod && mod.view === "help") { if (!helpWasOpen) openHelp(); }
  else if (mod && mod.view === "markets") openMarkets();
  else if (mod) {
    const finance = id === "finances";
    $("#fin-src").hidden = !finance;
    $("#fin-local-setup").hidden = true;
    const frame = $("#module-frame");
    brOpen(id === "browser");
    frame.hidden = finance && !showFinancesContent();
    if (frame.hidden) {
      $("#fin-src").hidden = true;
      if (frame.dataset.src) frame.src = "about:blank";
      frame.dataset.src = "";
      frame.dataset.shown = "finances";
      return true;
    }
    if (finance) renderFinSrc();
    // Браузер открывается заново каждый раз, когда вкладку выбрали: если serve запустили
    // после первой попытки, пояснение «не запущен» не должно висеть до перезапуска окна.
    const reopen = id === "browser" && frame.dataset.shown !== id;
    frame.dataset.shown = id;
    const src = finance && financeChoice() === MANAGED_FINANCES ? mod.src + "#local-journal" : mod.src;
    if (frame.dataset.src !== src || reopen) { frame.src = src; frame.dataset.src = src; frame.title = mod.name; }
  }
  return !!mod;
}
function renderModules() {
  const editable = !!native();
  $("#module-list").innerHTML = Object.entries(MODULES).map(([id, m]) => {
    const on = state.modules.some((x) => x.id === id && x.enabled);
    return `<li${mkTip(m.name, m.what)}><span class="t">${esc(m.name)}</span><span class="w">${esc(m.what)}</span>
      <button class="sw" role="switch" aria-checked="${on}" aria-label="${on ? "Выключить" : "Включить"}: ${esc(m.name)}" data-module="${id}"${mkTip(m.name, (on ? "Выключить модуль и скрыть его в окне. " : "Включить модуль в окне. ") + m.what)} ${editable ? "" : "disabled"}></button></li>`;
  }).join("");
  renderFinServer();
}
// Откуда «Финансы» берут данные (решение владельца 07.11): первый kb-сервер,
// сервер из «Источников» или свой kbengine serve на этом Mac — адрес вписывают.
const FIN_LOCAL = "http://127.0.0.1:8097";
const MANAGED_FINANCES = "@local-finances";
const financeChoice = () => state.modules.find((x) => x.id === "finances")?.server || "";
const financeSource = () => finSource(financeChoice(), state.known.filter((x) => x.kind === "server"), label);
let localFinanceState = "idle";
let localFinanceStatus = "";

function renderLocalFinanceControls() {
  const supported = !!native()?.UseLocalFinances;
  const managed = financeChoice() === MANAGED_FINANCES;
  const busy = localFinanceState === "loading";
  $("#fin-local-settings").hidden = !supported;
  const start = $("#fin-local-start");
  const settingsStart = $("#fin-local-settings-start");
  start.hidden = !supported;
  start.disabled = settingsStart.disabled = busy;
  $("#fin-local-options").disabled = busy;
  start.textContent = managed ? "Повторить" : "Начать учет на этом компьютере";
  settingsStart.textContent = managed ? "Открыть локальные финансы" : "Начать учет на этом компьютере";
  settingsStart.dataset.tip = settingsStart.textContent;
  settingsStart.dataset.tipB = managed ? "Перейти к журналу на этом компьютере." : "Создать локальный журнал и выбрать его источником данных для финансов.";
  $("#fin-local-status").textContent = localFinanceStatus;
  $("#fin-local-settings-status").textContent = localFinanceStatus;
}

function showFinancesContent() {
  const managed = financeChoice() === MANAGED_FINANCES;
  if (managed && localFinanceState === "idle") startLocalFinances(false);
  const showSetup = native()?.UseLocalFinances && (managed ? localFinanceState !== "ready" : financeSource().kind === "none");
  $("#fin-local-setup").hidden = !showSetup;
  renderLocalFinanceControls();
  return !showSetup;
}

async function startLocalFinances(choose) {
  if (!native()?.UseLocalFinances || localFinanceState === "loading") return;
  localFinanceState = "loading";
  localFinanceStatus = "Открываем журнал…";
  renderLocalFinanceControls();
  try {
    if (choose) {
      await native().UseLocalFinances();
      state.modules = withModule("finances", { enabled: true, server: MANAGED_FINANCES });
      setCurrentTab("module:finances");
      closeSettings();
    } else {
      await native().EnsureLocalFinances();
    }
    finAlive = null;
    localFinanceState = "ready";
    localFinanceStatus = "";
  } catch {
    localFinanceState = "error";
    localFinanceStatus = "Не удалось открыть журнал. Попробуйте еще раз.";
  }
  renderLocalFinanceControls();
  refreshTabs();
}
$("#fin-local-settings-start").addEventListener("click", () => startLocalFinances(true));
$("#fin-local-start").addEventListener("click", () => startLocalFinances(financeChoice() !== MANAGED_FINANCES));
async function openFinanceSettings() {
  $("#fin-advanced").open = true;
  await openSettings("prefs");
  $("#fin-server-pick").focus();
}
$("#fin-local-options").addEventListener("click", openFinanceSettings);
let readingFinanceFolder = false;
async function renderFinFolder(managed) {
  const app = native();
  const panel = $("#fin-server-folder");
  const path = $("#fin-server-folder-path");
  const button = $("#fin-server-folder-open");
  const status = $("#fin-server-folder-status");
  panel.hidden = !managed || !app?.LocalFinancesFolder || !app?.OpenLocalFinancesFolder;
  if (panel.hidden || path.textContent || readingFinanceFolder) return;
  readingFinanceFolder = true;
  status.textContent = "Определяем расположение…";
  try {
    path.textContent = await app.LocalFinancesFolder();
    button.disabled = !path.textContent;
    status.textContent = path.textContent ? "" : "Расположение локального журнала недоступно.";
  } catch (error) {
    status.textContent = "Не удалось определить расположение: " + errText(error);
  } finally {
    readingFinanceFolder = false;
  }
}
$("#fin-server-folder-open").addEventListener("click", async () => {
  const status = $("#fin-server-folder-status");
  status.textContent = "";
  try {
    await native().OpenLocalFinancesFolder();
  } catch (error) {
    status.textContent = "Не удалось открыть папку: " + errText(error);
  }
});
const isLocalServer = finIsLocal; // правило — в finsource.js
function renderFinServer() {
  const cur = (state.modules.find((x) => x.id === "finances") || {}).server || "";
  const servers = state.known.filter((x) => x.kind === "server");
  const pick = $("#fin-server-pick"), url = $("#fin-server-url");
  const local = isLocalServer(cur);
  const managed = cur === MANAGED_FINANCES;
  const gone = !managed && finSource(cur, servers, label).kind === "gone";
  pick.innerHTML = `<option value="">первого kb-сервера из «Источников»</option>` +
    servers.map((x) => `<option value="${esc(x.id)}">сервера «${esc(label(x))}»${x.enabled ? "" : " — выключен"}</option>`).join("") +
    (gone ? `<option value="${esc(cur)}">сервера, которого нет в «Источниках»</option>` : "") +
    (managed ? `<option value="${MANAGED_FINANCES}" disabled>локальный журнал DVK</option>` : "") +
    `<option value="local">свой локальный сервер по адресу</option>`;
  pick.value = local ? "local" : cur;
  pick.disabled = !native();
  if (document.activeElement !== url) url.value = local ? cur : FIN_LOCAL;
  url.hidden = $("#fin-server-save").hidden = !local;
  void renderFinFolder(managed);
  renderLocalFinanceControls();
  renderFinSrc();
}
// renderFinSrc — строка над витриной «Финансов»: откуда данные и как сменить.
// Сменить можно только в окне: в браузере выбор в настройках неактивен.
function renderFinSrc() {
  const cur = (state.modules.find((x) => x.id === "finances") || {}).server || "";
  const src = finSource(cur, state.known.filter((x) => x.kind === "server"), label);
  const editable = !!native();
  $("#fin-src-name").textContent = cur === MANAGED_FINANCES ? "Локальный журнал" : src.text;
  $("#fin-src-hint").textContent = cur === MANAGED_FINANCES ? "· данные на этом компьютере" : "";
  $("#fin-src-change").hidden = !editable;
}
// Состояние serve над витриной: зеленая точка «на связи» или красная «нет связи».
// null — еще не мерили (точки нет). Перемена в любую сторону перечитывает iframe.
let finAlive = null;
function renderFinLive() {
  const el = $("#fin-live");
  el.hidden = finAlive === null || !native();
  el.classList.toggle("off", finAlive === false);
  const text = finAlive ? "на связи" : "нет связи";
  $("#fin-live-t").textContent = text;
  el.setAttribute("aria-label", "Источник данных: " + text + ". Нажмите, чтобы проверить и перечитать");
  el.title = (finAlive ? "Источник отвечает" : "Источник не отвечает: запустите его, окно заметит само") + " · нажмите, чтобы перечитать сейчас";
}
async function probeFin() {
  if (!native() || document.hidden || $("#module-view").hidden || $("#fin-src").hidden) return;
  let code = 0;
  try { code = (await fetch("/app/api/capabilities", { cache: "no-store" })).status; } catch { /* нет ответа — как 0 */ }
  const now = finServeAlive(code);
  if (!now && financeChoice() === MANAGED_FINANCES && localFinanceState === "ready") {
    localFinanceState = "error";
    localFinanceStatus = "Локальный журнал не отвечает. Нажмите «Повторить».";
    refreshTabs();
    return;
  }
  const flipped = finServeFlipped(finAlive, now);
  finAlive = now;
  renderFinLive();
  const f = $("#module-frame");
  if (flipped && f.dataset.src) f.src = f.dataset.src;
}
// ponytail: опрос раз в 4 с пока открыты «Финансы» — потолок: лишний запрос к своему serve; апгрейд — событие от Go-процесса (фоновая проверка в окне).
setInterval(probeFin, 4000);
window.addEventListener("focus", probeFin);
$("#fin-live").addEventListener("click", () => { // руками: перечитать витрину, не дожидаясь опроса
  const f = $("#module-frame");
  if (f.dataset.src) f.src = f.dataset.src; // load-обработчик замерит заново
});
$("#module-frame").addEventListener("load", () => { finAlive = null; probeFin(); });
$("#fin-src-change").addEventListener("click", async () => {
  $("#fin-advanced").open = true;
  await openSettings("prefs");
  const row = $("#fin-server"), pick = $("#fin-server-pick");
  row.scrollIntoView({ block: "center", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
  row.classList.remove("flash"); void row.offsetWidth; row.classList.add("flash"); // повторный клик снова подсвечивает
  clearTimeout(row._flash);
  row._flash = setTimeout(() => row.classList.remove("flash"), 1700); // и без анимации подсветка не остается
  pick.focus();
});
// Управление браузером (вкладка «Браузер»): выбрать, включить, выключить. Окно само
// запускает kbengine browser serve; состояние — из Go раз в 2 с, пока вкладка открыта.
let br = null, brBusy = false, brErr = "", brWasRunning = null;
function brOpen(on) {
  $("#br-bar").hidden = !on || !native();
  if (on) pollBrowser(); else { $("#br-hint").hidden = $("#br-err").hidden = true; brWasRunning = null; }
}
async function pollBrowser() {
  if (!native() || document.hidden || $("#br-bar").hidden) return;
  try { br = await native().BrowserState(); } catch { return; }
  const running = br.State.Running;
  const f = $("#module-frame");
  if (brWasRunning !== null && running !== brWasRunning && f.dataset.src) f.src = f.dataset.src; // включили или выключили: страница перечитывается
  brWasRunning = running;
  renderBrowser();
}
function renderBrowser() {
  if (!br) return;
  const { Installed: list = [], Chosen: chosen, Auto: auto, State: st } = br;
  const locked = st.Running || brBusy;
  const chips = [{ Name: "Автоматически", Path: "" }, ...list];
  $("#br-chips").innerHTML = chips.map((b) => `<button class="chip" type="button" data-br-path="${esc(b.Path)}" aria-pressed="${b.Path === chosen}" ${locked ? "disabled" : ""}>${esc(b.Name)}</button>`).join("");
  const sw = $("#br-sw");
  const foreign = st.Running && !st.Own;
  sw.setAttribute("aria-checked", String(st.Running || brBusy));
  sw.setAttribute("aria-label", st.Running || brBusy ? "Браузер включен: выключить" : "Браузер выключен: включить");
  sw.disabled = !list.length || foreign;
  const [cls, text] = brBusy ? ["wait", "запускается…"]
    : st.Running ? ["on", foreign ? "включен из терминала" : "включен"]
    : brErr || st.Why ? ["bad", "не запустился"] : ["", "выключен"];
  $("#br-st").className = "br-st " + cls;
  $("#br-st").innerHTML = `<i></i>${esc(text)}`;
  const names = list.map((b) => b.Name).join(", ");
  const hint = $("#br-hint");
  hint.hidden = false;
  const name = (list.find((b) => b.Path === chosen) || {}).Name;
  hint.innerHTML = !list.length ? "Не нашла браузер на движке Chromium (Chrome, Brave, Edge, Chromium, Vivaldi): поставьте любой, он появится здесь."
    : foreign ? "Браузер запущен в терминале: остановите его там (Ctrl+C), окно чужой процесс не выключает."
    : (chosen ? `Выбран <b class="fin-src-name">${esc(name)}</b>: запустится он, а не первый найденный.`
      : `<b>Автоматически</b> значит: окно само берет первый найденный на этом Mac браузер, сейчас это <b class="fin-src-name">${esc(auto)}</b>.`) + ` Найдено: ${esc(names)}.`;
  hint.innerHTML = `<span>${hint.innerHTML}</span>`; // одним куском: у .fin-src между детьми промежуток
  const why = brErr || (!st.Running ? st.Why : "");
  $("#br-err").hidden = !why;
  if (why) setClamped($("#br-err"), why, "Не удалось запустить браузер");
}
$("#br-chips").addEventListener("click", async (e) => {
  const b = e.target.closest("[data-br-path]");
  if (!b || b.disabled) return;
  try { await native().BrowserChoose(b.dataset.brPath); brErr = ""; } catch (err) { brErr = errText(err); }
  pollBrowser();
});
$("#br-sw").addEventListener("click", async () => {
  if (!br || brBusy || $("#br-sw").disabled) return;
  const stop = br.State.Running;
  brBusy = !stop; brErr = "";
  renderBrowser();
  try { await (stop ? native().BrowserStop() : native().BrowserStart()); } catch (err) { brErr = errText(err); }
  brBusy = false;
  pollBrowser();
});
setInterval(pollBrowser, 2000);
window.addEventListener("focus", pollBrowser);
// withModule меняет запись модуля на месте: порядок state.modules — порядок вкладок.
function withModule(id, patch) {
  return state.modules.some((x) => x.id === id)
    ? state.modules.map((x) => (x.id === id ? { ...x, ...patch } : x))
    : [...state.modules, { id, enabled: false, ...patch }];
}
let finSaves = Promise.resolve();
function saveFinAddress() {
  const v = $("#fin-server-url").value.trim();
  if (!v) { showError("Впишите адрес kbengine serve на этом Mac, например " + FIN_LOCAL); $("#fin-server-url").focus(); return; }
  saveFinServer(v);
}
function saveFinServer(value) {
  const prev = state.modules;
  state.modules = withModule("finances", { server: value });
  renderFinServer();
  finSaves = finSaves.then(() => native().SetModuleServer("finances", value)).then(async () => {
    showError("");
    try { state.modules = (await native().Modules()) || state.modules; } catch { /* остается то, что на экране */ }
    renderFinServer(); // окно приводит адрес (пробелы, «/» в конце) — показать сохраненный
    const saved = (state.modules.find((x) => x.id === "finances") || {}).server || "";
    if (isLocalServer(saved)) $("#fin-server-url").value = saved; // поле в фокусе renderFinServer не трогает
    toast("Финансы", saved ? (isLocalServer(saved) ? ` · данные из ${saved}` : " · данные с выбранного сервера") : " · данные с первого kb-сервера", null, "info");
    const f = $("#module-frame");
    refreshTabs();
    if (f.dataset.src) f.src = f.dataset.src; // открытая витрина перечитывает данные с нового места
  }).catch(async (err) => {
    showError("Сервер финансов не сохранен: " + errText(err));
    state.modules = prev;
    try { state.modules = (await native().Modules()) || prev; } catch { /* остается прежнее */ }
    renderFinServer();
    refreshTabs();
  });
}
$("#fin-server-pick").addEventListener("change", (e) => {
  if (!native()) return;
  if (e.target.value !== "local") { saveFinServer(e.target.value); return; }
  const url = $("#fin-server-url");
  url.hidden = $("#fin-server-save").hidden = false;
  url.focus();
  url.select();
});
$("#fin-server-save").addEventListener("click", saveFinAddress);
$("#fin-server-url").addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); saveFinAddress(); } });
// Сохранения по очереди, как у вкладок; при отказе — перечитать из окна.
let moduleSaves = Promise.resolve();
$("#module-list").addEventListener("click", (e) => {
  const b = e.target.closest("[data-module]");
  if (!b || !native()) return;
  const id = b.dataset.module, on = !state.modules.some((x) => x.id === id && x.enabled);
  state.modules = withModule(id, { enabled: on }); // выбор сервера и порядок вкладок остаются
  if (!on && moduleOf(state.tab) === id) setCurrentTab("all"); // выключенный модуль не остается открытым
  renderModules();
  refreshTabs();
  toast(MODULES[id].name, on ? " · вкладка рядом с поиском" : " · выключен, данные на сервере не тронуты", null, on ? "info" : "off");
  moduleSaves = moduleSaves.then(() => native().SetModules([{ id, enabled: on }])).then(() => showError("")).catch(async (err) => {
    showError("Модуль не сохранен: " + errText(err));
    try { state.modules = (await native().Modules()) || []; } catch { /* остается то, что на экране */ }
    renderModules();
    refreshTabs();
  });
});
const initialModules = native()?.Modules().then((m) => { state.modules = m || []; refreshTabs(); }).catch(() => {});

// --- Проблемы (кнопка «подробнее» в строке статуса, #456) --------------------
state.problems = null; // null — окно еще не ответило (или это браузер без окна)
let problemsAt = 0, problemsSeq = 0;
// refreshProblems updates state.problems; строку рисует вызывающий. Без force
// — не чаще раза в 30 с и без опроса серверов: окно берет их последний ответ,
// в сеть и Связку ключей не ходит. force (открытие панели, сохранение)
// опрашивает серверы. Поздний ответ прежнего вызова не затирает новый.
async function refreshProblems(force) {
  if (!native() || !native().Problems || (!force && Date.now() - problemsAt < 30000)) return;
  problemsAt = Date.now();
  const seq = ++problemsSeq;
  try {
    const v = await native().Problems(!!force);
    if (seq === problemsSeq) state.problems = v;
  } catch { /* прежний список остается */ }
}
// midTrim обрезает длинное имя посередине: видны начало и расширение, полное
// имя — в подсказке.
const midTrim = (s, max = 44) => (s.length <= max ? s : s.slice(0, Math.ceil((max - 1) * 0.6)) + "…" + s.slice(-Math.floor((max - 1) * 0.4)));
// renderProblems groups by source, then by reason: у шести одинаковых файлов
// одна причина и один совет, а не шесть.
function renderProblems() {
  const view = $("#problems-view");
  if (!state.problems) {
    view.innerHTML = `<p class="muted">${native() ? "Проверяю источники…" : "Проблемы источников видны в окне приложения."}</p>`;
    return;
  }
  const { total, problems } = state.problems;
  if (!total) {
    view.innerHTML = `<p class="muted">Проблем нет: все включенные источники читаются.</p>`;
    return;
  }
  if (!problems.length) {
    view.innerHTML = `<p class="muted">${fmt(total)} ${plural(total, "файл не прочитан", "файла не прочитаны", "файлов не прочитаны")}. Их имена появятся после следующей сборки индекса.</p>`;
    return;
  }
  const bySource = new Map();
  for (const p of problems) {
    const key = p.source + "\0" + p.name;
    if (!bySource.has(key)) bySource.set(key, { name: p.name, reasons: new Map() });
    const reasons = bySource.get(key).reasons;
    reasons.set(p.what, [...(reasons.get(p.what) || []), p]);
  }
  const files = problems.filter((p) => p.path).length;
  const unnamed = total - problems.length; // файлы сверх первых 100
  view.innerHTML = `<p class="muted" data-tip="Проблемы с источниками" data-tip-b="Сначала найдите источник и причину. Раскройте строку файла, чтобы увидеть текст ошибки.">${fmt(total)} ${plural(total, "проблема", "проблемы", "проблем")}${unnamed > 0 ? ` · в списке ${fmt(files)} ${plural(files, "файл", "файла", "файлов")} из ${fmt(files + unnamed)}` : ""}${files ? ". Нажмите файл — исходная ошибка" : ""}.</p>` +
    [...bySource.values()].map(({ name, reasons }) => `<section class="problem-source"><h3 class="problem-source-name"${mkTip(name, "Ниже перечислены ошибки чтения этого источника и способы их исправить.")}>${esc(name)}</h3>` +
      [...reasons].map(([what, list]) => {
        const todo = list[0].todo;
        const head = `<h4${mkTip(what, todo || "Откройте подробности ошибки чтения, чтобы узнать причину.")}><span class="lvl" data-level="${esc(list[0].level)}"></span>${esc(what.charAt(0).toUpperCase() + what.slice(1))}${list[0].path ? ` · ${list.length}` : ""}</h4>${todo ? `<p class="problem-todo">Что сделать: ${esc(todo)}</p>` : ""}`;
        // Беда источника целиком (сервер, каталог, папка, индекс): под советом
        // сразу исходная ошибка, без списка.
        if (!list[0].path) return `<div class="skip-group">${head}${list.map((p) => (p.detail ? `<code class="problem-detail">${esc(p.detail)}</code>` : "")).join("")}</div>`;
        return `<div class="skip-group">${head}<ul class="skip-list">${list.map((f) => {
          const fname = f.path.split("/").pop(), dir = f.path.slice(0, -fname.length - 1);
          return `<li><details><summary${mkTip(fname, "Нажмите, чтобы показать или скрыть исходную ошибку чтения.")}><span class="skip-name" data-tip="${esc(fname)}" data-tip-b="${esc(tilde(f.path))}">${esc(midTrim(fname))}</span>
            <span class="skip-dir">${esc(tilde(dir))}</span>
            <button class="btn" data-reveal="${esc(f.path)}"${mkTip("Показать в Finder", "Открыть папку с этим файлом. Список ошибок останется на месте.")} ${native() ? "" : "disabled"}>В Finder</button></summary>
            <code class="skip-detail">${esc(f.detail)}</code></details></li>`;
        }).join("")}</ul></div>`;
      }).join("") + `</section>`).join("");
  dropStaleTip();
}
$("#problems-view").addEventListener("click", (e) => {
  const b = e.target.closest("[data-reveal]");
  if (!b) return;
  e.preventDefault(); // кнопка внутри <summary> не раскрывает строку
  revealFile(b.dataset.reveal);
});

// --- Чат над документами (#436) -------------------------------------------------
// Как в Claude Desktop (решение владельца 06.11): значок панели в шапке
// показывает и прячет колонку чатов и колонку документов целиком; край
// колонки тянется и прилипает к удобным ширинам. Ответ ждется до 3 минут —
// режим «модель ищет» делает несколько запросов к модели подряд.
const chatState = { id: "", chat: null, busy: false, partial: "", settings: null, opened: false, list: [], attached: [], only: null, moreOpen: false, voices: [], portraitMode: {}, over: null, memNew: null, verOffers: [], offerCost: false, openCost: "", conns: [], steps: [], phone: {}, role: "", hint: null, hintTimer: 0 }; // role: ответ второй моделью (#678); phone: чат окна → ход по вопросу с телефона (#646)
// memState — портрет «Что DVK помнит обо мне» (#479), как его отдало окно.
const memState = { p: null, qedit: "", where: "", err: "" };
const chatImages = initChatImages({
  native, toast, preview: shOwnPreview, exportFrame: shOwnOzonFile,
  textHost: () => imageGatewayHost(chatState.settings?.url),
  canSwitch: () => !dict.on && !micLoop.on && !voice.on,
  openSettings: async (button, images) => {
    await openSettings("chat", button);
    if (images && settingsOpen() && panel.dataset.view === "chat") {
      $("#img-model").open = true;
      $("#img-preset").focus();
    }
  },
  settingsOpen: () => settingsOpen(),
  closePopups: () => { closeAttachMenu(); closeModelPick(); closeChatCtx(); setVoiceGuide(false); },
  restoreText: () => { fitChatQ(); renderChatSources(); },
});
async function openChatView() {
  if (!native() || !native().Ask) {
    $("#chat-log").innerHTML = `<p class="muted">Чат работает в окне приложения, не в браузере.</p>`;
    return;
  }
  if (!chatState.opened) {
    chatState.opened = true;
    await loadChatSettings();
  }
  await loadPortrait(); // размер портрета — для предупреждения в начале нового чата
  await loadChatConns();
  await renderChatList();
  renderChat();
  renderChatSources();
  await loadChatDraft();
  // Чат из «Денег» (#541); человек успел выбрать другой — его выбор главнее (клик в колонке снимает openCost).
  const want = chatState.openCost;
  chatState.openCost = "";
  if (want && (chatState.busy || chatState.compressing)) showChatNote("Модель сейчас отвечает: откройте дорогой чат после ответа.");
  else if (want && await selectChat(want)) {
    if (canCompress()) { chatState.offerCost = true; renderChat(); }
    else showChatNote("Сжимать пока нечего: старой части разговора мало.");
  }
  $("#chat-q").focus();
}
// openCostlyChat opens chat id from «Деньги» with the offer to compress it (#541).
function openCostlyChat(id) {
  if (!tabKeys().includes("module:chat")) { showError("Чат выключен в «Модулях»: включите его, чтобы открыть этот разговор."); return; }
  chatState.openCost = id;
  pickTab("module:chat");
}

// --- Ряд источников над полем (решение владельца 06.11) ---------------------------
// В чем ищет этот чат: включенные источники окна плашками их цвета. Щелчок
// убирает источник из этого чата или возвращает; общие настройки не меняются.
// Плашка пунктиром с красной точкой — у источника ошибка (сервер не отвечает,
// нет токена, папка пропала): видно, что подключено, а что нет.
// chatOnly null — все; список хранится в чате и уходит с вопросом.
// Функции, а не const: строка статуса зовет renderChatSources раньше, чем
// исполнится этот кусок файла.
function chatHues() { return hues(state.known, (s) => s.id); }
function chatSources() { return [...state.known.filter((s) => s.enabled), ...chatState.conns.filter((c) => c.share).map((c) => ({ id: c.id, conn: c }))]; }
// Подключения в ряду «ищет в» (отзыв 14.11): кабинеты Ozon и MPStats, что
// включены в «Подключениях»; без разрешения чату — плашкой «запрещено».
function setChatConns(rows) {
  chatState.conns = (rows || []).filter((c) => CHAT_CONN[c.kind] && c.enabled);
  if (!$("#chat-view").hidden) renderChatSources();
}
async function loadChatConns() {
  if (native() && native().Connections) setChatConns(await native().Connections().catch(() => []));
}
function chatSrcOn(id) { return !chatState.only || chatState.only.includes(id); }
function chatSrcBad(id) {
  const p = state.problems && (state.problems.problems || []).find((x) => x.source === id && !x.path && x.level === "error");
  return p ? p.what + (p.todo ? " · " + p.todo : "") : "";
}
function renderChatSources() {
  refreshChatCost();
  const row = $("#chat-srcs");
  const all = chatSources(), list = all.filter((s) => !s.conn);
  // «Окно ищет» (локальная модель): инструментов нет — подключения чат не спрашивает вовсе.
  const tools = !chatState.settings || chatState.settings.effectiveMode === "tools";
  const conns = tools ? all.filter((s) => s.conn) : [], locked = tools ? chatState.conns.filter((c) => !c.share) : chatState.conns;
  row.hidden = !all.length && !locked.length;
  if (row.hidden) return;
  const hue = chatHues();
  const chip = (s) => {
    const bad = chatSrcBad(s.id), on = chatSrcOn(s.id);
    return `<button type="button" class="chat-src${bad ? " bad" : ""}" style="--c:var(${hue.get(s.id)})" data-chat-src="${esc(s.id)}" aria-pressed="${on}"
      data-tip="${esc(label(s))}" data-tip-b="${esc(bad || (on ? "этот чат ищет здесь · щелчок — убрать" : "этот чат здесь не ищет · щелчок — вернуть"))}"${bad ? " data-tip-bad" : ""}><i></i><span class="t">${esc(label(s))}</span></button>`;
  };
  const connChip = (s) => {
    const on = chatSrcOn(s.id);
    return `<button type="button" class="chat-src conn" style="--c:var(--z-accent)" data-chat-src="${esc(s.id)}" aria-pressed="${on}"
      data-tip="${esc(connLabel(s.conn))}" data-tip-b="${esc((on ? "подключение: внешний сервис по Вашему ключу, чат спрашивает его, его данные уходят провайдеру модели · щелчок — убрать из этого чата" : "этот чат его не спрашивает · щелчок — вернуть"))}"><i></i><span class="t">${esc(connLabel(s.conn))}</span></button>`;
  };
  const lockChip = (c) => tools
    ? `<button type="button" class="chat-src conn locked" data-chat-conn-off="${esc(c.id)}" aria-disabled="true"
      data-tip="${esc(connLabel(c))}: чату запрещено" data-tip-b="модель не видит его данных · щелчок — «Подключения», там «Чату: разрешить»"><i></i><span class="t">${esc(connLabel(c))}</span></button>`
    : `<button type="button" class="chat-src conn locked" data-chat-mode-off aria-disabled="true"
      data-tip="${esc(connLabel(c))}: чат не спрашивает" data-tip-b="окно само ищет документы и отдает их модели, подключения так не спрашиваются · щелчок — «Чат и модель», режим «модель ищет»"><i></i><span class="t">${esc(connLabel(c))}</span></button>`;
  // Один ряд всегда (отзыв 14.11: перенос дал бы «этажи» при многих
  // подключениях): что не показано, уходит за кнопку «еще N»; окошко по ней —
  // все источники и подключения разделами, с переключателями.
  const items = [...list.map((s) => ({ s, html: chip(s), conn: false })), ...conns.map((s) => ({ s, html: connChip(s), conn: true })), ...locked.map((c) => ({ lock: c, html: lockChip(c), conn: true }))];
  const popRow = (it) => it.lock
    ? `<label class="off"><input type="checkbox" disabled><i></i>${esc(connLabel(it.lock))} <button type="button" class="chat-srcs-reset" ${tools ? `data-chat-conn-off="${esc(it.lock.id)}">чату запрещено` : `data-chat-mode-off>не спрашивается`}</button></label>`
    : `<label style="--c:var(${it.conn ? "--z-accent" : hue.get(it.s.id)})"><input type="checkbox" data-chat-src-cb="${esc(it.s.id)}"${chatSrcOn(it.s.id) ? " checked" : ""}><i></i>${esc(it.conn ? connLabel(it.s.conn) : label(it.s))}${chatSrcBad(it.s.id) ? ' <span class="muted">· ошибка</span>' : ""}</label>`;
  // В ряду не больше двух источников и двух подключений (решение владельца
  // 14.11); не влезает — по одному; остальное — за «еще N».
  const docIdx = items.map((it, i) => (it.conn ? -1 : i)).filter((i) => i >= 0);
  const connIdx = items.map((it, i) => (it.conn ? i : -1)).filter((i) => i >= 0);
  // Два состояния, оба симметричны: по два — или по одному.
  const levels = [[...docIdx.slice(2), ...connIdx.slice(2)], [...docIdx.slice(1), ...connIdx.slice(1)]];
  const paint = (lv) => {
    const hidden = new Set(levels[lv]);
    const shown = items.filter((_, i) => !hidden.has(i)), rest = items.filter((_, i) => hidden.has(i));
    const restOn = rest.filter((it) => !it.lock && chatSrcOn(it.s.id)).length;
    const firstConn = shown.findIndex((it) => it.conn);
    row.innerHTML = (list.length ? `<span class="lbl">ищет в</span>` : "") +
      shown.map((it, i) => (i === firstConn ? `<span class="lbl">спрашивает</span>` : "") + it.html).join("") +
      (rest.length ? `<button type="button" class="chat-src more" data-chat-more aria-expanded="${chatState.moreOpen}" data-tip="Все источники и подключения" data-tip-b="в ряд не влезли еще ${rest.length}${chatState.only ? `, из них включено ${restOn}` : ""} · щелчок — окошко со всеми, там включить или выключить">еще ${rest.length}</button>` : "") +
      (chatState.only ? `<button type="button" class="chat-srcs-reset" data-chat-src-all data-tip="Включить все" data-tip-b="для этого чата часть источников и подключений выключена · щелчок — включить все обратно">включить все</button>` : "") +
      (chatState.moreOpen && rest.length ? `<div class="chat-srcs-more" role="group" aria-label="Где ищет этот чат">` +
        (list.length ? `<div class="hd">Источники</div>` + items.filter((it) => !it.conn).map(popRow).join("") : "") +
        (items.some((it) => it.conn) ? `<div class="hd">Подключения</div>` + items.filter((it) => it.conn).map(popRow).join("") : "") + `</div>` : "");
  };
  // Ширину знает только раскладка: убирать по плашке, пока последний элемент ряда выходит за край.
  const over = () => {
    const edge = row.getBoundingClientRect().right + 1;
    return [...row.children].some((el) => !el.classList.contains("chat-srcs-more") && el.getBoundingClientRect().right > edge);
  };
  row.classList.remove("squeeze");
  paint(0);
  if (row.clientWidth > 0 && over()) paint(1);
  // По одному и все равно узко — плашки сжимаются многоточием, ряд не пустеет.
  if (row.clientWidth > 0 && over()) row.classList.add("squeeze");
  dropStaleTip();
}
// Окно сузили или расширили — пересчитать, сколько плашек влезает.
if (window.ResizeObserver) {
  let lastW = 0;
  new ResizeObserver(([e]) => {
    const w = Math.round(e.contentRect.width);
    if (w !== lastW) { lastW = w; requestAnimationFrame(renderChatSources); }
  }).observe($("#chat-srcs"));
}
function toggleChatSrc(id) {
  const all = chatSources().map((s) => s.id);
  let only = chatState.only ? [...chatState.only] : [...all];
  only = only.includes(id) ? only.filter((x) => x !== id) : [...only, id];
  if (!only.length) return showChatNote("Хотя бы один источник: иначе чату негде искать.");
  chatState.only = all.every((x) => only.includes(x)) ? null : only;
  renderChatSources();
}
$("#chat-srcs").addEventListener("click", (e) => {
  const b = e.target.closest("[data-chat-src]");
  if (b) return toggleChatSrc(b.dataset.chatSrc);
  if (e.target.closest("[data-chat-conn-off]")) return openSettings("conn");
  if (e.target.closest("[data-chat-mode-off]")) return openSettings("chat");
  if (e.target.closest("[data-chat-src-all]")) { chatState.only = null; return renderChatSources(); }
  if (e.target.closest("[data-chat-more]")) { chatState.moreOpen = !chatState.moreOpen; renderChatSources(); }
});
$("#chat-srcs").addEventListener("change", (e) => {
  const cb = e.target.closest("[data-chat-src-cb]");
  if (cb) { chatState.moreOpen = true; toggleChatSrc(cb.dataset.chatSrcCb); }
});
document.addEventListener("click", (e) => {
  // isConnected: щелчок внутри ряда перерисовал его, цель уже вне документа.
  if (chatState.moreOpen && e.target.isConnected && !e.target.closest("#chat-srcs")) { chatState.moreOpen = false; renderChatSources(); }
});
// setEye показывает или прячет набранное в поле id и подписывает его глаз.
function setEye(id, show) {
  const eye = $(`[data-eye="${id}"]`), what = eye.dataset.what || "токен";
  $("#" + id).type = show ? "text" : "password";
  eye.setAttribute("aria-pressed", String(show));
  eye.setAttribute("aria-label", show ? "Скрыть " + what : "Показать набранный " + what);
  eye.dataset.tip = `${show ? "Скрыть" : "Показать"} ${what}`;
}
// maskKey прячет набранный ключ обратно: при каждой загрузке настроек чата.
const maskKey = (id) => setEye(id, false);
async function loadChatSettings() {
  invalidateRouting();
  const draftVersion = routingDraftVersion;
  const session = { loadingSettings: true };
  reasoningSession = session;
  reasoningBox.hidden = effortSelect.parentElement.hidden = true;
  effortSelect.replaceChildren();
  updateChatSend();
  maskKey("chat-key");
  $("#chat-key-saved").hidden = true;
  let s;
  try { s = await native().ChatSettings(); } catch (e) {
    if (session !== reasoningSession) return;
    chatState.settings = null;
    refreshChatCost();
    showChatNote("Настройки чата не прочитаны: " + errText(e));
    return;
  }
  if (session !== reasoningSession) return;
  session.loadingSettings = false;
  chatState.settings = s;
  invalidateChatCost();
  void loadReasoning(session);
  // Поля могли измениться, пока окно читало сохранённое подключение.
  if (draftVersion !== routingDraftVersion) {
    updateModelActions();
    routingDraft();
    return;
  }
  $("#chat-url").value = s.url || "";
  chatGateway = imageGatewayHost(s.url);
  $("#chat-name").value = s.model || "";
  $("#chat-mode").value = s.mode || "";
  $("#chat-ctx-win").value = s.contextWindow || "";
  $("#chat-max-output").value = s.maxOutputTokens || "";
  $("#chat-mic-mode").value = s.mic || "";
  renderMicChoices();
  setMic(dict.on);
  $("#chat-key").value = "";
  // Сохраненный ключ на страницу не возвращается; что он есть — говорит отметка (#496).
  clearModelResult("chat");
  updateModelActions();
  renderChatNote();
  $("#chat-model-chip").textContent = (s.model || "").replace(/^[^/]+\//, "");
  chatImages.refresh();
  renderMemSettings();
  renderAccValues();
  void loadRouting();
}
// --- Глубина рассуждения модели (#993) -------------------------------------
const effortNames = new Map([
  ["none", "Без рассуждения"], ["minimal", "Минимальная"], ["low", "Низкая"],
  ["medium", "Средняя"], ["high", "Высокая"], ["xhigh", "Очень высокая"], ["max", "Максимальная"],
]);
const reasoningBox = $("#chat-reasoning"), effortSelect = $("#chat-effort");
const effortStatus = $("#chat-effort-status"), retryEffort = reasoningBox.querySelector("button");
let reasoningSession;

function reasoningStatus(text, failed = false) {
  effortStatus.textContent = text;
  effortStatus.classList.toggle("bad", failed);
  retryEffort.hidden = !failed;
}
// Даже при возврате к тому же ID прежнее чтение уже не относится к этому выбору.
async function loadReasoning(session) {
  const { model } = chatState.settings;
  if (!model || !native()?.ChatReasoning || !native().SetChatReasoning) return;
  session.model = model;
  reasoningBox.hidden = false;
  reasoningStatus("Проверяю глубину…");
  try {
    const view = await native().ChatReasoning();
    if (session !== reasoningSession) return;
    if (typeof view?.scope !== "string" || !view.scope.trim() || view.model !== model || model !== chatState.settings?.model ||
        (session.scope && session.scope !== view.scope)) {
      reasoningBox.hidden = true;
      return;
    }
    const levels = [...new Set(Array.isArray(view.options) ? view.options : [])].filter(level => effortNames.has(level));
    const saved = view.effort || "";
    const stale = saved && !levels.includes(saved);
    session.scope = view.scope;
    session.options = new Set(["", ...levels]);
    session.saved = stale ? "unknown" : saved;
    refreshChatCost();
    effortSelect.replaceChildren(new Option("По умолчанию", ""));
    for (const level of levels) effortSelect.add(new Option(effortNames.get(level), level));
    if (stale) {
      const unknown = new Option("Не подтверждена", "unknown");
      unknown.disabled = true;
      effortSelect.add(unknown);
    }
    effortSelect.value = session.saved;
    effortSelect.dataset.tip = "Глубина рассуждения";
    effortSelect.dataset.tipB = "Чем глубже модель обдумывает вопрос, тем дольше и дороже может быть ответ. «По умолчанию» оставляет выбор провайдеру. Выбор сразу сохраняется для этой модели и подключения.";
    effortSelect.disabled = false;
    effortSelect.parentElement.hidden = !levels.length && !stale;
    reasoningStatus(view.note || (stale ? "Выберите доступную глубину или сбросьте настройку." : ""), !!view.note);
    reasoningBox.hidden = effortSelect.parentElement.hidden && !view.note;
  } catch {
    if (session === reasoningSession) reasoningStatus("Не удалось загрузить глубину.", true);
  }
}
retryEffort.addEventListener("click", () => {
  effortSelect.parentElement.hidden = true;
  reasoningSession = { scope: reasoningSession.scope };
  void loadReasoning(reasoningSession);
});
effortSelect.addEventListener("change", async () => {
  const session = reasoningSession, effort = effortSelect.value;
  if (!session || session.saving || !session.options?.has(effort) || session.model !== chatState.settings?.model) {
    effortSelect.value = session?.saved || "";
    return;
  }
  session.saving = true;
  effortSelect.disabled = true;
  reasoningStatus("Сохраняю глубину…");
  updateChatSend();
  try {
    await native().SetChatReasoning(session.scope, session.model, effort);
    if (session !== reasoningSession) return;
    session.saved = effort;
    effortSelect.querySelector("option:disabled")?.remove();
    reasoningBox.hidden = effortSelect.options.length === 1;
    reasoningStatus("");
  } catch {
    if (session !== reasoningSession) return;
    effortSelect.value = session.saved;
    reasoningStatus("Глубина не сохранена. Обновите список.", true);
  } finally {
    if (session === reasoningSession) {
      session.saving = effortSelect.disabled = false;
      updateChatSend();
    }
  }
});

// renderVoiceSettings: кто слушает (Apple Speech, без сети ли) и каким голосом
// читать ответ.
async function renderVoiceSettings() {
  if (!native() || !native().ListenStatus) { $("#chat-listen-note").textContent = "Голос настраивается в окне приложения."; return; }
  chatState.listenStatus = await native().ListenStatus().catch(() => ({}));
  chatState.speechConns = ((await native().Connections().catch(() => [])) || []).filter((c) => c.kind === "speech");
  $("#chat-listen").value = (chatState.settings && chatState.settings.listen) || "";
  renderListenChoices();
  chatState.voices = (await native().Voices().catch(() => [])) || [];
  chatState.cloudVoices = (native().CloudVoices && (await native().CloudVoices().catch(() => []))) || [];
  $("#chat-accent").value = (chatState.settings && chatState.settings.accent) || "";
  $("#chat-voice-name").value = (chatState.settings && chatState.settings.voice) || "";
  renderVoiceChoices();
  renderAccValues();
}
// voiceTag names the quality from the macOS voice name: Premium и Enhanced
// (и их русские подписи) звучат живее обычных.
const voiceTag = (v) => (/premium|преми/i.test(v) ? "премиум" : /enhanced|улучш/i.test(v) ? "улучшенный" : "");
// renderVoiceChoices: кто читает (Mac или облако) и голос плашками, как в
// english-hub (#478); выбранное — в скрытом поле формы, сохраняется сразу.
const voiceBrand = id => id.startsWith("openai:") ? "OpenAI" : "Google";
const ENGINE_NOTE = {
  mac: "Голоса macOS, без сети и без денег.",
  cloud: "Для озвучки текст ответа передается через Vercel AI Gateway. Используется ключ из раздела «Модель чата». Стоимость зависит от длины текста.",
};
const isCloud = (v) => /^(gemini|openai):/.test(v || "");
function renderVoiceChoices() {
  const cur = $("#chat-voice-name").value, cloud = isCloud(cur);
  $("#chat-engines").querySelectorAll("[data-engine]").forEach((b) => b.setAttribute("aria-pressed", String((b.dataset.engine === "cloud") === cloud)));
  let all;
  const provider = $("#voice-provider");
  provider.hidden = !cloud;
  if (cloud) {
    const voices = chatState.cloudVoices || [];
    const active = voices.find(v => v.id === cur);
    provider.textContent = active ? "Сейчас читает " + active.label + " · " + (active.model || voiceBrand(active.id)) : "Выберите голос";
    all = voices.map(v => [v.id, v.label, v.tag]);
  } else {
    const list = chatState.voices || [];
    all = [["", "голос системы", ""], ...list.map((v) => [v, v.replace(/\s*\(.*\)$/, ""), voiceTag(v)])];
    if (cur && !list.includes(cur)) all.push([cur, cur + " — нет на этом Маке", ""]);
  }
  const buttons = rows => rows.map(([v, name, tag]) =>
    `<button type="button" class="btn" data-voice="${esc(v)}" aria-pressed="${v === cur}" data-tip="${esc(name)}" data-tip-b="${cloud ? "Выбрать голос и оплатить пробную фразу через " + voiceBrand(v) : "Выбрать системный голос и прослушать пример бесплатно"}">${esc(name)}${tag ? `<small>${esc(tag)}</small>` : ""}</button>`).join("");
  $("#chat-voices").innerHTML = cloud ? ["Google","OpenAI"].map(brand => {
    const rows = all.filter(([v]) => voiceBrand(v) === brand);
    if (!rows.length) return "";
    const model = chatState.cloudVoices.find(v => v.id === rows[0][0]).model || "";
    return `<div class="voice-group" role="group" aria-label="${brand}"><div class="voice-group-title"${mkTip(brand, "Для озвучивания текст уйдет в облако. За пробную фразу и чтение ответа спишется плата.")}>${brand} <small>${esc(model.split("/").pop())}</small></div><div class="choices">${buttons(rows)}</div></div>`;
  }).join("") : buttons(all);
  $("#chat-voice-note").textContent = ENGINE_NOTE[cloud ? "cloud" : "mac"];
  if (cloud && (!chatState.settings?.hasKey || imageGatewayHost(chatState.settings.url) !== "ai-gateway.vercel.sh")) {
    $("#chat-voice-note").textContent = "Чтобы голос заработал, подключите Vercel AI Gateway и сохраните его ключ в разделе «Модель чата».";
  }
  $("#voice-add-row").hidden = cloud || IS_WIN;
  const acc = $("#chat-accent").value;
  $("#chat-accents").querySelectorAll("[data-accent-v]").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.accentV === acc)));
  $("#chat-accent-note").textContent = acc
    ? `Английский ответ читается с ${acc === "en-GB" ? "британским" : "американским"} произношением${cloud ? "" : " — английским голосом Mac"}; русский — как обычно.`
    : "Русский ответ читает выбранный голос, английский — тоже, без подсказки произношения.";
}
// renderListenChoices: распознавание плашками, как в english-hub (#478):
// Mac, облако через шлюз (быстрее и дешевле или точнее) и свои серверы.
const CLOUD_LISTEN = { "cloud:mini": ["Облако", "gpt-4o-mini-transcribe через Vercel AI Gateway: около 0,3 цента за минуту речи, лучше с терминами и английскими словами."], "cloud:best": ["Облако: gpt-4o (дороже)", "gpt-4o-transcribe через Vercel AI Gateway: около 0,6 цента за минуту, точнее на шуме и быстрой речи."] };
function renderListenChoices() {
  const cur = $("#chat-listen").value, st = chatState.listenStatus || {}, conns = chatState.speechConns || [];
  // На Windows своего распознавания нет (desktop/listenwin только пишет звук): Мак из списка уходит.
  const all = [...(IS_WIN ? [] : [["", "Mac (бесплатно)", true]]), ...Object.entries(CLOUD_LISTEN).map(([v, [n]]) => [v, n, true]), ...conns.map((c) => [c.id, c.name, c.enabled])];
  if (cur && !all.some(([v]) => v === cur)) all.push([cur, "удаленный сервер", false]);
  $("#chat-listens").innerHTML = all.map(([v, n, on]) => `<button type="button" class="btn" data-listen="${esc(v)}" aria-pressed="${v === cur}" ${on ? "" : "disabled"}>${esc(n)}${on ? "" : "<small>выключено</small>"}</button>`).join("");
  $("#chat-listens").querySelectorAll("[data-listen]").forEach(b => {
    b.dataset.tip = "Распознавание речи";
    b.dataset.tipB = CLOUD_LISTEN[b.dataset.listen]?.[1] || (b.dataset.listen ? "Аудио будет отправлено на выбранный сервер." : "Системное распознавание речи на этом компьютере.");
  });
  const AUTH = { denied: "macOS запретил распознавание речи: Системные настройки → Конфиденциальность → Распознавание речи → DVK", restricted: "распознавание речи закрыто политикой Мака", notDetermined: "macOS спросит разрешение на микрофон и распознавание при первой диктовке" };
  const conn = conns.find((c) => c.id === cur);
  $("#chat-listen-note").textContent = CLOUD_LISTEN[cur] ? CLOUD_LISTEN[cur][1]
    : conn ? conn.name + ": запись диктовки уходит этому серверу."
    : !st.helper ? "Диктовка работает в собранном окне: нет помощника kb-listen."
    : IS_WIN ? "На Windows речь распознает облако или свой сервер: выберите выше."
    : `Apple Speech на этом Маке${st.onDevice ? ", без сети: речь не уходит в Apple" : ", через сервер Apple"}.` + (AUTH[st.auth] ? " " + AUTH[st.auth] + "." : "");
}
const MIC_MODES = {
  hold: ["Удерживать", "Удерживайте микрофон, пока говорите. Отпустите, чтобы отправить вопрос. На клавиатуре удерживайте пробел или Enter на кнопке."],
  "": ["Два нажатия", "Нажмите микрофон, произнесите вопрос и нажмите еще раз, чтобы отправить его. Esc остановит запись без отправки."],
  auto: ["Слушает сам", "Нажмите микрофон один раз. После паузы в 1,2 секунды вопрос уйдет в чат. После ответа DVK снова начнет слушать. Остановите микрофон повторным нажатием или Esc."],
};
// renderMicChoices: режим микрофона плашками; хранится в скрытом поле формы.
function renderMicChoices() {
  const cur = $("#chat-mic-mode").value;
  $("#chat-mics").querySelectorAll("[data-mic]").forEach(b => {
    b.setAttribute("aria-pressed", String(b.dataset.mic === cur));
    [b.dataset.tip, b.dataset.tipB] = MIC_MODES[b.dataset.mic];
  });
  const [label, hint] = MIC_MODES[cur] || MIC_MODES[""];
  $("#chat-mic-note").textContent = hint;
  $("#dictation-mode").textContent = "Диктовка · " + label;
  $("#dictation-hint").textContent = "Микрофон справа в поле вопроса. " + hint;
}
// renderAccValues: в заголовке раздела — выбранное, чтобы видеть все, не раскрывая.
const factsLine = (n, wait) => `${n} ${plural(n, "факт", "факта", "фактов")}` + (wait ? ` · ${wait} ждут` : "");
function renderAccValues() {
  $("#acc-v-model").textContent = ($("#chat-name").value || $("#chat-name").placeholder).replace(/^[^/]+\//, "");
  if (chatState.settings && !chatState.settings.local && !chatState.settings.hasKey) $("#acc-v-model").textContent = "Нужен ключ";
  const v = $("#chat-voice-name").value;
  $("#acc-v-voice").textContent = isCloud(v) ? v.split(":")[1].replace(/^./, (c) => c.toUpperCase()) + " · " + voiceBrand(v) : (v ? v.replace(/\s*\(.*\)$/, "") : "голос системы") + " · Mac";
  $("#acc-v-mic").textContent = (MIC_MODES[$("#chat-mic-mode").value] || MIC_MODES[""])[0];
  const lb = $("#chat-listens").querySelector('[aria-pressed="true"]');
  $("#acc-v-listen").textContent = lb ? lb.firstChild.textContent : "Mac (бесплатно)";
  const p = memState.p;
  $("#acc-v-mem").textContent = !memOn(p) ? "не включено" : factsLine(approvedFacts().length, pendingFacts().length);
}
// renderChatNote says aloud where the documents go (ADR-0006).
function renderChatNote() {
  const s = chatState.settings;
  if (!s) return;
  const who = s.effectiveMode === "tools" ? "модель сама ищет и читает документы" : "окно находит документы и отдает их модели";
  // Портрет идет в каждый чат — человек видит, что он уходит туда же, куда документы.
  const what = memOn(memState.p) ? "документы и портрет" : "документы";
  // Пустое имя (настройки без модели) не должно попадать в строку словом «undefined».
  const model = (s.model || "").trim() || "Модель по умолчанию";
  showChatNote(s.local
    ? `${model} на этом Маке: ${what} никуда не уходят · ${who}`
    : `${model}: найденные ${what} уходят провайдеру модели · ${who}`);
}
const showChatNote = (t) => setClamped($("#chat-note"), t, "Сообщение чата");
// chatWhen is a short date for the tooltip: сегодня — время, иначе день.
function chatWhen(iso) {
  const d = new Date(iso);
  if (isNaN(d)) return "";
  return d.toDateString() === new Date().toDateString()
    ? d.toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit" })
    : d.toLocaleDateString("ru-RU", { day: "numeric", month: "short" });
}
async function renderChatList() {
  try { chatState.list = (await native().Chats()) || []; } catch { chatState.list = []; }
  try { chatState.trash = (await native().ChatTrash?.()) || []; } catch { chatState.trash = []; }
  paintChatList();
}
function paintChatList() {
  const q = ($("#chat-find").hidden ? "" : $("#chat-find").value).trim().toLowerCase();
  const list = chatState.list.filter((c) => !q || c.title.toLowerCase().includes(q));
  // Удаление — в корзину на неделю, но сначала вопрос в строке, как у
  // подключений: «×» рядом с названием легко задеть.
  $("#chat-list").innerHTML = list.map((c) => c.id === chatState.confirmDel
    ? `<li class="chat-confirm"><span>Удалить «${esc(c.title)}»? Неделю его можно вернуть из корзины.</span>
      <button class="btn danger" data-del-yes="${esc(c.id)}">Удалить</button><button class="btn" data-del-no>Отмена</button></li>`
    : c.id === chatState.renaming
    ? `<li class="chat-rename"><input class="chat-find" id="chat-rename-in" maxlength="60" value="${esc(c.title)}" aria-label="Название чата"></li>`
    : `<li><button class="chat-item${c.id === chatState.id ? " on" : ""}" data-chat="${esc(c.id)}" data-tip="${esc(c.title)}" data-tip-b="${esc(chatWhen(c.updated))}">${esc(c.title)}</button>
      <button class="chat-ren" data-ren="${esc(c.id)}" aria-label="Переименовать чат: ${esc(c.title)}" data-tip="Переименовать">✎</button>
      <button class="chat-del" data-del="${esc(c.id)}" aria-label="Удалить чат: ${esc(c.title)}" data-tip="Удалить чат">×</button></li>`).join("") ||
    `<li class="muted chat-empty" style="padding:7px 10px">${q ? "Чатов с таким названием нет" : "Чатов пока нет"}</li>`;
  // Корзина (ревью #662): удаленные здесь и с телефона — неделю, «Вернуть».
  const trash = chatState.trash || [];
  if (trash.length) $("#chat-list").insertAdjacentHTML("beforeend", `<li><button class="lnk chat-trash" data-trash-toggle aria-expanded="${!!chatState.trashOpen}" data-tip="Корзина" data-tip-b="удаленные чаты лежат неделю, потом стираются">Корзина · ${trash.length}</button></li>` +
    (chatState.trashOpen ? trash.map((c) => c.cleanupFailed
      ? `<li class="chat-confirm"><span>Не удалось удалить просроченный чат</span><button class="btn" data-trash-retry>Повторить удаление</button></li>`
      : `<li class="chat-confirm"><span>${esc(c.title)}</span><button class="btn" data-restore="${esc(c.id)}">Вернуть</button></li>`).join("") : ""));
  dropStaleTip();
  const inp = $("#chat-rename-in");
  if (inp && document.activeElement !== inp) { inp.focus(); inp.select(); }
}
// Переименование (двойной щелчок по названию или «✎»): Enter сохраняет, Esc и
// пустое поле оставляют прежнее название, уход из поля сохраняет как в Finder.
function startRename(id) {
  if (chatState.busy || !chatState.list.some((c) => c.id === id)) return;
  chatState.renaming = id;
  chatState.confirmDel = null;
  paintChatList();
}
async function finishRename(save) {
  const id = chatState.renaming, inp = $("#chat-rename-in");
  if (!id) return; // Esc уже закрыл поле: уход из него второй раз не сохраняет
  chatState.renaming = null;
  const name = inp ? inp.value.trim() : "", old = (chatState.list.find((c) => c.id === id) || {}).title;
  if (save && name && name !== old) {
    try {
      await native().RenameChat(id, name);
      if (id === chatState.id && chatState.chat) { chatState.chat.title = name; renderChat(); }
    } catch (e) { showChatNote("Название не сохранено: " + errText(e)); }
    return renderChatList();
  }
  paintChatList();
}
// answerHTML shows the model's text: абзацы, **жирный**, `код` — без HTML модели.
function answerHTML(t) {
  return esc(t)
    .replace(/\*\*(.+?)\*\*/g, "<b>$1</b>")
    .replace(/`([^`]+)`/g, "<code>$1</code>")
    .replace(/\n/g, "<br>");
}
// Заполнение контекста (решение владельца 09.11): около половины качество еще то
// же, дальше разговор пухнет, и пора записать handoff и начать новый чат. Счет
// токенов — от провайдера, размер контекста человек вносит в настройках.
const CTX_HINT_AT = 0.5, CTX_WARN_AT = 0.8;
const ctxNum = (v) => v.toLocaleString("ru-RU");
// Кольцо видно всегда: счета провайдера еще нет (новый чат) — пустое кольцо с
// размером окна из настроек, а если и его нет — со знаком вопроса.
const ctxNow = () => {
  const x = chatState.chat && chatState.chat.context;
  if (x && x.used) return x;
  // unknown: в чате уже есть разговор, а счета провайдера нет (чат из старой
  // сборки или провайдер счет не шлет) — «0%» было бы неправдой.
  const talked = !!(chatState.chat && (chatState.chat.messages || []).length);
  return { used: 0, unknown: talked, window: (chatState.settings && chatState.settings.contextWindow) || 0 };
};
function renderChatCtx() {
  const ring = $("#chat-ctx-ring"), x = ctxNow();
  const f = x.window ? x.used / x.window : 0, tone = !x.window ? "ok" : f >= CTX_WARN_AT ? "bad" : f >= CTX_HINT_AT ? "warn" : "ok";
  const R = 8, C = 2 * Math.PI * R;
  ring.hidden = false;
  ring.dataset.tone = tone;
  ring.setAttribute("aria-label", x.window ? `Контекст заполнен на ${Math.round(f * 100)}%: подробнее` : "Контекст: подробнее");
  // Подсказка при наведении (отзыв 16.11): что значит число и что делать; подробности — щелчком.
  Object.assign(ring.dataset, {
    tip: x.unknown ? "Контекст чата: счета пока нет" : x.window ? `Контекст чата заполнен на ${Math.round(f * 100)}%` : "Контекст чата: размер окна модели не указан",
    tipB: x.unknown ? "счет провайдера придет с ближайшим ответом · щелчок — подробнее"
      : !x.window ? "окно не знает, сколько осталось · щелчок — указать размер"
      : f >= 1 ? "запрос не помещается: часть разговора модель не видит · щелчок — сжать или новый чат"
      : f >= CTX_HINT_AT ? "дальше ответы дороже и хуже · щелчок — сжать или новый чат"
      : "сколько разговора модель видит в каждом ответе · щелчок — подробнее",
  });
  ring.innerHTML = `<svg viewBox="0 0 20 20" aria-hidden="true"><circle class="bg" cx="10" cy="10" r="${R}"/><circle class="fg" cx="10" cy="10" r="${R}" stroke-dasharray="${C * Math.min(1, f)} ${C}" transform="rotate(-90 10 10)"/></svg><span>${x.unknown ? "—" : x.window ? (x.est ? "~" : "") + Math.round(f * 100) + "%" : "?"}</span>`;
  if (!$("#chat-ctx-pop").hidden) fillChatCtx(x, f, tone);
}
// Подробности — окошком поверх по кнопке-кольцу: что насчитал провайдер, размер
// контекста и что делать дальше; в строке поля остается только кольцо.
function fillChatCtx(x, f, tone) {
  const pop = $("#chat-ctx-pop");
  pop.dataset.tone = tone;
  const advice = !x.window
    ? `<p class="muted">Размер контекста модели не указан, поэтому окно не знает, сколько осталось. Внесите его в настройках чата.</p><div class="cx-acts"><button class="btn" type="button" id="chat-ctx-set">Указать размер</button></div>`
    : x.unknown
      ? `<p class="muted">Счета провайдера для этого чата пока нет, поэтому заполнение неизвестно. Он придет с ближайшим ответом.</p>`
    : f >= CTX_HINT_AT
      ? `<p><b>${f >= 1 ? "Контекст переполнен." : f >= CTX_WARN_AT ? "Контекст почти полон." : "Контекст наполовину полон."}</b> ${f >= 1 ? "Запрос не помещается в окно модели: часть разговора она не видит или провайдер откажет. " : "Дальше разговор пухнет, ответы дороже и хуже. "}Запишите handoff (что сделано, что не сработало, следующий шаг) и начните новый чат.</p><div class="cx-acts">${canCompress() ? `<button class="btn primary" type="button" id="chat-ctx-compress">Сжать разговор</button><button class="btn" type="button" id="chat-ctx-new">Новый чат</button>` : `<button class="btn primary" type="button" id="chat-ctx-new">Новый чат</button>`}</div>`
      : `<p class="muted">Пока места хватает. Около половины окно подскажет записать handoff и начать новый чат.</p>`;
  pop.innerHTML = `<div class="cx-head"><b>Контекст чата</b><button class="cx-x" type="button" id="chat-ctx-close" aria-label="Закрыть">✕</button></div>
    ${x.window ? `<div class="chat-ctx-bar" role="meter" aria-valuemin="0" aria-valuemax="${x.window}" aria-valuenow="${x.used}"><i style="width:${Math.min(100, f * 100)}%"></i></div>` : ""}
    <dl class="cx-kv"><dt>В запросе</dt><dd>${!x.used ? `<span class="muted">${x.unknown ? "счета пока нет" : "счет придет с ближайшим ответом"}</span>` : `${x.est ? "≈ " : ""}${ctxNum(x.used)} токенов <span class="muted">${x.est ? "оценка после сжатия, точный счет придет с ответом" : "по счету провайдера"}</span>`}</dd>${x.window ? `<dt>Контекст модели</dt><dd>${ctxNum(x.window)} токенов${x.unknown ? "" : " · занято " + Math.round(f * 100) + "%"}</dd>` : ""}</dl>${advice}`;
}
function openChatCtx() {
  const x = ctxNow();
  const f = x.window ? x.used / x.window : 0;
  fillChatCtx(x, f, !x.window ? "ok" : f >= CTX_WARN_AT ? "bad" : f >= CTX_HINT_AT ? "warn" : "ok");
  $("#chat-ctx-pop").hidden = false;
  $("#chat-ctx-ring").setAttribute("aria-expanded", "true");
}
function closeChatCtx() {
  $("#chat-ctx-pop").hidden = true;
  $("#chat-ctx-ring").setAttribute("aria-expanded", "false");
}
$("#chat-ctx-ring").addEventListener("click", () => ($("#chat-ctx-pop").hidden ? openChatCtx() : closeChatCtx()));
$("#chat-ctx-pop").addEventListener("click", (e) => {
  if (e.target.closest("#chat-ctx-close")) closeChatCtx();
  else if (e.target.closest("#chat-ctx-new")) { closeChatCtx(); newChat(); }
  else if (e.target.closest("#chat-ctx-compress")) { if (!chatState.compressing) compressChat(false); }
  else if (e.target.closest("#chat-ctx-set")) { closeChatCtx(); openSettings("chat").then(() => $("#chat-ctx-win").focus()); }
});
document.addEventListener("click", (e) => { if (!$("#chat-ctx-pop").hidden && !e.target.closest("#chat-ctx-pop, #chat-ctx-ring")) closeChatCtx(); });
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !$("#chat-ctx-pop").hidden) { closeChatCtx(); e.stopPropagation(); } }, true);
const chatNoteDialog = createChatNoteDialog({
  dialog: $("#chat-note-dialog"),
  api: native,
  sources: () => openSettings("sources"),
  find: (query) => {
    state.filter = null;
    pickTab("all");
    $("#q").value = query;
    $("#q").focus();
    search(query);
  },
  fallbackFocus: () => $("#chat-q").focus(),
  explain: errText,
});
$("#chat-log").addEventListener("click", (event) => {
  const button = event.target.closest("[data-chat-note]");
  if (!button) return;
  const messages = chatState.chat?.messages || [];
  const index = Number(button.dataset.chatNote);
  const answer = messages[index];
  if (answer?.role !== "assistant" || !answer.text.trim()) return;
  const question = messages.slice(0, index).findLast((m) => m.role === "user")?.text || "";
  chatNoteDialog.open(button, question, answer.text);
});
function renderChat() {
  refreshChatCost();
  renderChatCtx();
  renderCompressOffer();
  const c = chatState.chat;
  const log = $("#chat-log");
  $("#chat-title").textContent = (c && c.title) || "Новый чат";
  if (!c) {
    // Портрет не помещается — сказать в начале нового чата, до вопроса
    // (прототип 06.11, вариант A): иначе первый ответ уйдет без портрета.
    const p = memState.p;
    if (!chatState.busy && memOn(p) && p.size > p.budget && !chatState.portraitMode[""] && !(chatState.over && chatState.over.chat === ""))
      chatState.over = { chat: "", size: p.size, budget: p.budget, props: null, start: true };
    log.innerHTML = memInChat() + verOffersInChat() + `<div class="chat-hello"><p>Спросите о своих записях и файлах.</p><p class="muted">Ответ — со ссылками на документы; к чату можно вернуться в колонке чатов.</p></div>`;
  } else {
    const folded = (c.compressed && c.compressed.folded) || 0;
    const saveNote = native()?.SaveChatNote;
    log.innerHTML = c.messages.map((m, i) => (m.role === "user"
      ? `<div class="msg user">${esc(m.text)}${m.from === "phone" ? phoneTag() : ""}</div>`
      : `<div class="msg bot">${answerHTML(m.text)}${usesHTML(m.uses)}${m.model ? modelTag(m.model) : ""}${reasoningTags(m)}${m.cost ? chatCostHTML(m.cost.estimate, m.cost) : ""}${saveNote && m.role === "assistant" && m.text.trim() ? `
        <div class="chat-note-entry"><button class="btn" type="button" data-chat-note="${i}" aria-haspopup="dialog">Сохранить как заметку</button></div>` : ""}</div>`)
      + (i === folded - 1 ? `<div class="chat-fold" role="separator">Выше сжато ${folded} сообщ.: модель видит конспект, а не их. Исходный разговор сохранен.</div>` : "")).join("");
  }
  // Вопрос с телефона в этом чате — сразу за сообщениями, до карточек памяти и
  // версий, и виден, даже когда идет свой вопрос окна (ревью #653).
  const ph = c && chatState.phone[chatState.id];
  if (ph) log.insertAdjacentHTML("beforeend", `<div class="msg user">${esc(ph.question)}${phoneTag()}</div><div class="msg bot thinking" id="phone-partial">${phoneWait(ph)}</div>`);
  if (c && !chatState.busy) log.insertAdjacentHTML("beforeend", memInChat() + verOffersInChat());
  if (chatState.busy) {
    log.insertAdjacentHTML("beforeend", `<div class="msg bot thinking" id="chat-partial"></div>`);
    paintPartial();
  }
  log.scrollTop = log.scrollHeight;
  const docs = (c && c.docs) || [];
  $("#chat-docs-n").textContent = docs.length || "";
  $("#chat-docs").innerHTML = docs.map((d) => {
    const file = d.ref.startsWith("file:") ? d.ref.slice(5) : "";
    const link = d.ref.startsWith("url:") ? d.ref.slice(4) : "";
    const hue = d.src && chatHues().get(d.src);
    return `<li><span class="chat-doc-title" data-tip="${esc(d.title)}" data-tip-b="${esc(file ? tilde(file) : d.source || "")}">${hue ? `<span class="chat-doc-dot" style="--c:var(${hue})"></span>` : ""}${esc(d.title)}</span>
      <span class="muted chat-doc-src">${esc(file ? tilde(d.source || "") : d.source || "")}</span>
      ${file ? `<span class="chat-doc-acts"><button class="btn" data-open="${esc(file)}">Открыть</button><button class="btn" data-reveal-file="${esc(file)}">В Finder</button></span>` : ""}
      ${link ? `<span class="chat-doc-acts"><button class="btn" data-open-url="${esc(link)}">Открыть</button></span>` : ""}</li>`;
  }).join("") || `<li class="muted">Документы появятся после первого ответа.</li>`;
  dropStaleTip();
}
// Ответ печатается по мере генерации: окно шлет текст, накопленный к куску
// (chat:delta), пустой — показанное оказалось не ответом («сейчас поищу»).
function paintPartial() {
  const el = $("#chat-partial");
  if (!el) return;
  const t = chatState.partial;
  // Внизу ли человек — до обновления: длинный кусок иначе сам «уводит» вверх.
  const log = $("#chat-log");
  const atBottom = log.scrollHeight - log.scrollTop - log.clientHeight < 80;
  el.classList.toggle("streaming", !!t);
  el.innerHTML = t ? answerHTML(t) : chatState.steps.length ? stepsHTML(chatState.steps) : `<span class="building"></span>думаю…`;
  if (atBottom) log.scrollTop = log.scrollHeight; // не уводить, если человек листает вверх
}
// Шаги хода (chat:step, отзыв 14.11): куда чат ходит прямо сейчас — документы,
// подключение или интернет; последний шаг — с полосой «идет».
const useName = (u) => u.kind === "docs" ? "Документы" : u.kind === "web" ? "Интернет · " + u.name : u.name;
function stepsHTML(steps) {
  const last = steps.slice(-6);
  return `<ul class="chat-steps">${last.map((u, i) => `<li class="k-${esc(u.kind)}">${i === last.length - 1 ? `<span class="building"></span>` : "✓ "}<b>${esc(useName(u))}</b>${u.what ? ": " + esc(u.what) : ""}${u.kind === "web" ? ` <span class="muted">· вне Ваших источников</span>` : ""}</li>`).join("")}</ul>`;
}
// usesHTML — откуда ответ, под ним: место один раз, что спрашивали — в подсказке.
function usesHTML(uses) {
  if (!uses || !uses.length) return "";
  const by = new Map();
  for (const u of uses) {
    const k = u.kind + "|" + (u.kind === "docs" ? "" : u.id || u.name);
    if (!by.has(k)) by.set(k, { u, what: [] });
    if (u.what) by.get(k).what.push(u.what);
  }
  return `<div class="chat-uses"><span class="lbl">взято</span>${[...by.values()].map(({ u, what }) =>
    `<span class="chat-use k-${esc(u.kind)}" data-tip="${esc(useName(u))}${u.kind === "web" ? " · вне Ваших источников" : u.kind === "connection" ? " · внешний сервис по Вашему ключу" : ""}" data-tip-b="${esc(what.join(" · "))}">${esc(useName(u))}</span>`).join("")}</div>`;
}
if (window.runtime) window.runtime.EventsOn("chat:step", (u) => {
  if (!chatState.busy || !u) return;
  chatState.steps.push(u);
  if (!chatState.partial) paintPartial();
});
// Вопрос с телефона (#646): окно показывает его сразу, с пометкой и тем же
// индикатором хода, что у своих вопросов; в другом чате — строкой внизу.
// modelTag signs an answer with the model that wrote it (#678).
const modelTag = (id) => `<span class="msg-from"${mkTip("Модель ответа", id)}>${esc(id.split("/").pop())}</span>`;
function reasoningTags({ role, reasoningEffort, reasoningTokens }) {
  if (role !== "assistant") return "";
  const depth = effortNames.get(reasoningEffort);
  const tokens = Number.isSafeInteger(reasoningTokens) && reasoningTokens >= 0;
  if (!depth && !tokens) return "";
  const requested = depth ? `<span tabindex="0"${mkTip("Запрошенная глубина", "Такую глубину DVK попросил у модели для этого ответа. Более глубокое рассуждение может занять больше времени и стоить дороже.")}>Запрошенная глубина · ${depth}</span>` : "";
  const used = tokens
    ? `<span tabindex="0"${mkTip("Токены рассуждения", "Сколько токенов модель потратила на обдумывание по данным провайдера за последний вызов. Они могут входить в стоимость ответа.")}>Токены рассуждения · ${reasoningTokens.toLocaleString("ru-RU")}</span>`
    : `<span tabindex="0"${mkTip("Токены рассуждения", "Провайдер не передал число токенов рассуждения за последний вызов.")}>Токены рассуждения · нет данных</span>`;
  return `<div class="msg-reasoning">${requested}${used}</div>`;
}
const phoneTag = () => `<span class="msg-from"${mkTip("С телефона", "вопрос задан на телефоне; ответ ушел и туда")}>с телефона</span>`;
const phoneWait = (t) => (t.steps.length ? stepsHTML(t.steps) : `<span class="building"></span>думаю…`);
if (window.runtime) window.runtime.EventsOn("phone:turn", async (t) => {
  if (!t || !t.chat) return;
  const open = t.chat === chatState.id, seen = open && !$("#chat-view").hidden;
  if (t.question) {
    chatState.phone[t.chat] = { question: t.question, steps: [] };
    // Строкой — если чат не на экране; «Вернуть» другого тоста не затираем (ревью #653).
    if (!seen && !undoFn) toast("Вопрос с телефона", ` · «${t.question}» — отвечаю`, null, "info");
  } else if (t.step && chatState.phone[t.chat]) {
    chatState.phone[t.chat].steps.push(t.step);
    const el = open && $("#phone-partial"); // только свой блок: лог не перестраивается и не прыгает вниз
    if (el) {
      const log = $("#chat-log"), atBottom = log.scrollHeight - log.scrollTop - log.clientHeight < 80;
      el.innerHTML = phoneWait(chatState.phone[t.chat]);
      if (atBottom) log.scrollTop = log.scrollHeight;
    }
    return;
  } else if (t.done) {
    // Сначала свежий чат с вопросом и ответом, потом снять ожидание: иначе
    // вопрос мигает (ревью #653). Идет свой вопрос окна — он остается последним.
    if (open) {
      try {
        const fresh = await native().Chat(t.chat), mine = chatState.busy ? chatState.chat?.messages.at(-1) : null;
        if (t.chat === chatState.id) chatState.chat = mine ? { ...fresh, messages: [...fresh.messages, mine] } : fresh;
      } catch { /* чат перечитается при выборе */ }
    }
    delete chatState.phone[t.chat];
  }
  if (open) renderChat();
});
// Работник ящика ответил телефону в чате окна (#622): список чатов — свежий,
// открытый чат с этим ходом — тоже. Пока человек переименовывает чат, список не
// трогаем: перерисовка затерла бы набранное имя (ревью #635).
// Обновление окна (#651): плашка в шапке бегущим спектром, пока есть выпуск новее;
// нажатие открывает окно с подтверждением, шагами и ходом скачивания (отзыв
// владельца 17.11: окно закрылось молча). Ставится только по кнопке «Обновить».
const upd = { st: null, open: false, checking: false };
const updMB = (n) => (n / 1048576).toFixed(1).replace(".", ",");
const UPD_STEPS = ["Скачиваю сборку", "Проверяю подпись автора и контрольную сумму", "Устанавливаю", "Перезапускаю окно"];
const updRunning = (st) => !!st && (st.busy || st.phase === "restart");
function paintUpdate(st) {
  if (!st) return;
  upd.st = st;
  const cell = $("#update-cell"), btn = $("#update-btn");
  const bad = st.alert && !st.available && !updRunning(st);
  if (cell) {
    cell.hidden = !(st.available || st.alert || updRunning(st));
    cell.classList.toggle("hot", !bad && (st.available || updRunning(st)));
    $("#update-label").textContent = updRunning(st) ? "обновляю…" : bad ? "проверка обновления не прошла" : "обновить до " + (st.version || "");
    btn.dataset.tipB = bad ? st.error || "" : "Скачать, проверить подпись и перезапустить окно";
  }
  paintVersion(st);
  if (upd.open) paintUpdateDlg();
}
// paintVersion shows the window's version in the settings; the bright button is only there when a newer one is out.
function paintVersion(st) {
  $("#ver-current").textContent = st.dev ? "без версии" : st.current || "—";
  // Сборка между тегами (v0.41.1-3-gc55ea9e3) — коротко: «после тега, c55ea9e3»; на точном теге строки нет.
  const m = /-(\d+)-g([0-9a-f]+)$/.exec(st.build || ""), build = $("#ver-build");
  build.hidden = !m && !st.dev;
  build.textContent = st.dev ? "сборка разработчика" : m ? "сборка " + m[2] : "";
  build.dataset.tip = "Сборка приложения";
  build.dataset.tipB = st.build || "Запущена версия для разработки.";
  const b = $("#settings-update");
  b.hidden = !st.available;
  $("#settings-update-v").textContent = st.version || "";
  b.disabled = updRunning(st);
  $("#settings-update-check").disabled = upd.checking || updRunning(st);
}
async function checkWindowUpdate() {
  if (upd.checking || updRunning(upd.st)) return;
  const button = $("#settings-update-check"), label = $("#settings-update-check-label");
  const notify = (head, detail = "", tone = "info") => toast(head, detail, null, tone, "settings");
  upd.checking = button.disabled = true;
  label.textContent = "Проверяем…";
  try {
    const state = await native().UpdateCheck();
    paintUpdate(state);
    if (state.dev) notify("Обновления доступны в выпущенной версии KB");
    else if (state.error) notify("Не удалось проверить обновления", " · " + state.error, "bad");
    else if (state.available) notify("Доступна версия " + state.version);
    else notify("Версия актуальна");
  } catch {
    notify("Не удалось проверить обновления", " · Попробуйте снова", "bad");
  } finally {
    upd.checking = false;
    button.disabled = updRunning(upd.st);
    label.textContent = "Проверить";
  }
}

function paintUpdateDlg() {
  const st = upd.st || {}, running = updRunning(st), bad = st.alert && !st.available && !running, failed = st.phase === "error";
  $("#upd-ver").innerHTML = st.version ? `Сейчас <b>${esc(st.current || "")}</b> → <b>${esc(st.version)}</b>` : `Сейчас <b>${esc(st.current || "")}</b>`;
  const intro = $("#upd-intro");
  intro.hidden = running;
  intro.textContent = bad ? "Проверка обновления не прошла: окно не станет ставить то, что не удалось проверить."
    : st.phase === "saved" ? "Сборка скачана и проверена, лежит в «Загрузки»: " + (st.saved || "") + ". Закройте окно и поставьте ее поверх."
    : "Окно скачает новую сборку, проверит подпись автора и контрольную сумму, заменит себя и перезапустится: это займет около минуты. Ответ, который сейчас пишется, прервется. Прежняя версия останется рядом (kb.app.old) на случай, если что-то пойдет не так.";
  const steps = $("#upd-steps"), idx = st.phase === "download" ? 0 : st.phase === "install" ? 2 : st.phase === "restart" ? 3 : -1;
  steps.hidden = !running;
  if (running) steps.innerHTML = UPD_STEPS.map((t, i) => `<li class="${i < idx ? "done" : i === idx ? "on" : ""}"><i></i>${esc(t)}</li>`).join("");
  const bar = $("#upd-bar");
  bar.hidden = !(running && st.phase === "download" && st.total > 0);
  $("#upd-fill").style.width = st.total > 0 ? Math.min(100, (st.done / st.total) * 100) + "%" : "0";
  const note = $("#upd-note");
  note.className = "upd-note" + (bad || failed ? " bad" : "");
  note.textContent = failed || bad ? st.error || "Не получилось: подробностей нет."
    : st.phase === "download" ? `Скачано ${updMB(st.done)} из ${updMB(st.total)} МБ`
    : st.phase === "install" ? "Подменяю окно новой сборкой…"
    : st.phase === "restart" ? "Готово. Окно перезапустится само через несколько секунд: не закрывайте его."
    : "";
  const go = $("#upd-go");
  go.hidden = running || bad || st.phase === "saved" || !st.available;
  go.textContent = failed ? "Повторить" : "Обновить";
  const later = $("#upd-later");
  later.hidden = running;
  later.textContent = failed || bad || st.phase === "saved" ? "Закрыть" : "Позже";
  $("#upd-news").hidden = !st.version;
}
function openUpdateDlg() {
  upd.open = true;
  $("#update-dlg").hidden = false;
  paintUpdateDlg();
  ($("#upd-go").hidden ? $("#upd-later") : $("#upd-go")).focus();
}
function closeUpdateDlg() {
  if (updRunning(upd.st)) return; // идет установка: закрыть нельзя, иначе человек не увидит конец
  upd.open = false;
  $("#update-dlg").hidden = true;
}
if (window.runtime) window.runtime.EventsOn("update:state", paintUpdate);
$("#update-btn")?.addEventListener("click", openUpdateDlg);
$("#settings-update")?.addEventListener("click", openUpdateDlg);
$("#settings-update-check")?.addEventListener("click", checkWindowUpdate);
$("#upd-later")?.addEventListener("click", closeUpdateDlg);
$("#upd-news")?.addEventListener("click", (e) => {
  e.preventDefault();
  if (upd.st && upd.st.version && window.runtime && window.runtime.BrowserOpenURL) window.runtime.BrowserOpenURL("https://github.com/VDV001/kb-engine/releases/tag/" + upd.st.version);
});
$("#upd-go")?.addEventListener("click", async () => {
  try { await native().UpdateInstall(); } catch { /* шаг error приходит событием; ниже — состояние */ }
  native().UpdateState().then(paintUpdate).catch(() => {});
});
// Esc закрывает окно обновления раньше, чем успеет спрятаться все окно DVK.
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && upd.open) { e.preventDefault(); e.stopImmediatePropagation(); closeUpdateDlg(); }
}, true);
native()?.UpdateState().then(paintUpdate).catch(() => {});
// После перезапуска на новой сборке — сказать, что обновилось (метка читается один раз).
native()?.UpdateDone?.().then((d) => { if (d && d.to) toast("Окно обновлено", ` · было ${d.from || "?"}, стало ${d.to}`, null, "info"); }).catch(() => {});

if (window.runtime) window.runtime.EventsOn("chats:changed", refreshChangedChat);
async function refreshChangedChat(id) {
  const seq = chatDraft.sequence;
  const current = () => id && id === chatState.id && seq === chatDraft.sequence && !chatState.busy && !chatDraft.clearing;
  if (!chatState.renaming) await renderChatList();
  if (!current()) return;
  try {
    const chat = await native().Chat(id);
    if (!current()) return;
    chatState.chat = chat;
    renderChat();
  } catch {
    if (!current()) return;
    if (chatState.list.some(c => c.id === id)) {
      showChatNote("Не удалось обновить беседу. Черновик оставлен в окне.");
      return;
    }
    await recoverDeletedChat();
    renderChat();
    fitChatQ();
  }
}
async function recoverDeletedChat() {
  const hasInput = !!($("#chat-q").value || chatState.attached.length);
  clearTimeout(chatDraft.timer);
  chatDraft.timer = 0;
  chatDraft.navigation++;
  const seq = ++chatDraft.sequence;
  chatState.id = chatDraft.id = "";
  chatState.chat = null;
  chatDraft.saved = "";
  chatDraft.failed = false;
  chatDraft.loading = true;
  $("#chat-q").readOnly = $("#chat-attach").disabled = true;
  closeAttachMenu();
  try {
    await chatDraft.writes;
    const other = await readComposer("");
    if (seq !== chatDraft.sequence) return;
    if (!hasInput) {
      restoreComposer(other);
      chatDraft.saved = JSON.stringify(composerSnapshot());
    } else {
      chatDraft.conflict = !!(other?.text || other?.attached?.length);
      showChatNote(chatDraft.conflict ? conflictNote : "Беседу удалили. Вопрос перенесён в новый чат.");
    }
  } catch {
    if (seq === chatDraft.sequence) {
      chatDraft.conflict = true;
      showChatNote(conflictNote);
    }
  } finally {
    if (seq === chatDraft.sequence) {
      chatDraft.loading = false;
      $("#chat-q").readOnly = $("#chat-attach").disabled = false;
      renderAttached();
    }
  }
}
// restoreChat returns a chat from the trash: «Вернуть» в подсказке и в корзине.
async function restoreChat(id) {
  try { await native().RestoreChat(id); } catch (err) { showChatNote("Чат не вернулся: " + errText(err)); }
  await renderChatList();
}
if (window.runtime) window.runtime.EventsOn("chat:delta", (t) => {
  if (!chatState.busy) return;
  chatState.partial = t || "";
  paintPartial();
});
// Сжатие длинного чата (#539). Предлагается, когда занятое не помещается в
// контекст модели (сменили модель на меньшую) или когда не поместится вопрос;
// без согласия ничего не меняется. Сжимает окно (CompressChat): сообщения в
// файле остаются, модель видит конспект и хвост последних сообщений; есть ли
// что сжимать, говорит окно (canCompress): число хвоста знает только оно.
const CHARS_PER_TOKEN = 3; // грубо для русского; счет провайдера придет с ответом
const askNeedsRoom = (q) => {
  const c = chatState.chat, x = c && c.context;
  return !!(x && x.window && x.used + Math.ceil([...q].length / CHARS_PER_TOKEN) > x.window);
};
const canCompress = () => {
  const c = chatState.chat;
  return !!(c && c.id && c.canCompress && !chatState.busy);
};
function renderCompressOffer() {
  const el = $("#chat-offer"), x = chatState.chat && chatState.chat.context;
  const over = !!(x && x.window && x.used > x.window);
  // offerCost — пришли из «Денег» по подсказке «дорогой чат» (#541).
  const show = canCompress() && !chatState.declined && (over || chatState.offerAsk || chatState.offerCost);
  el.hidden = !show;
  if (!show) return;
  el.innerHTML = `<span>${chatState.offerAsk ? "Вопрос не поместится в контекст модели." : over ? "Занято больше, чем помещается в контекст модели." : "Чат дорогой: каждый вопрос заново отправляет модели весь разговор."} Сжать старую часть разговора в конспект? Исходный разговор останется.</span>
    <button class="btn primary" type="button" data-offer="yes"${chatState.compressing ? " disabled" : ""}>${chatState.compressing ? "Сжимаю…" : "Сжать"}</button><button class="btn" type="button" data-offer="no"${chatState.compressing ? " disabled" : ""}>Не надо</button>`;
}
$("#chat-offer").addEventListener("click", (e) => {
  const b = e.target.closest("[data-offer]");
  if (!b || chatState.busy || chatState.compressing) return;
  // Вопрос ждет в поле: после ответа на предложение он уходит сам, иначе «Не надо»
  // выглядит как зависание.
  const pending = chatState.offerAsk && $("#chat-q").value.trim() !== "";
  if (b.dataset.offer === "no") {
    chatState.declined = true; chatState.offerAsk = chatState.offerCost = false;
    renderChat();
    if (pending) askChat();
    return;
  }
  compressChat(pending);
});
async function compressChat(pending) {
  // Своя отметка, а не busy: busy рисует «модель отвечает», а это не ответ.
  const id = chatState.id;
  chatState.compressing = true;
  closeChatCtx();
  renderChat();
  try {
    const prev = chatState.chat.context;
    const c = await native().CompressChat(id);
    if (chatState.id !== id) return; // чат успели сменить или удалить: чужую запись не подставлять
    // Счет провайдера придет с ответом; до него оценка: прежний счет минус то,
    // что сжатие сняло (свернутые знаки за вычетом конспекта). Системное
    // сообщение, портрет и документы остаются в счете.
    if (prev && prev.window) {
      const gone = c.messages.slice(0, c.compressed.folded).reduce((n, m) => n + Array.from(m.text).length, 0) - Array.from(c.compressed.text).length;
      c.context = { used: Math.max(0, prev.used - Math.ceil(Math.max(0, gone) / CHARS_PER_TOKEN)), window: prev.window, est: true };
    }
    chatState.chat = c;
    chatState.offerAsk = chatState.offerCost = false;
    toast("Чат сжат", " · свернуто " + c.compressed.folded + " сообщ.");
  } catch (err) {
    showChatNote("Не сжато: " + errText(err));
    return;
  } finally {
    chatState.compressing = false;
    renderChat();
  }
  if (pending) askChat();
}
async function askChat() {
  if (reasoningSession?.saving) return;
  if (chatImages.active() || chatDraftBlocked()) return;
  const q = $("#chat-q").value.trim();
  if (!q || chatState.busy || chatState.compressing) return;
  // Вопрос не помещается: предложить сжать до отправки; текст остается в поле.
  if (canCompress() && !chatState.declined && askNeedsRoom(q)) { chatState.offerAsk = true; renderChat(); return; }
  const quoteId = refreshChatCost.shownID();
  const pendingDraft = flushChatDraft();
  chatState.busy = true;
  chatState.partial = "";
  chatState.steps = [];
  $("#chat-send").disabled = true;
  // Вопрос виден сразу, до ответа.
  chatState.chat = chatState.chat ? { ...chatState.chat, messages: [...chatState.chat.messages, { role: "user", text: q }] } : { title: q, messages: [{ role: "user", text: q }], docs: [] };
  $("#chat-q").value = "";
  fitChatQ();
  renderChat();
  try {
    const sent = chatState.attached.map((a) => a.ref);
    const mode = chatState.portraitMode[chatState.id] || "";
    const role = chatState.role;
    resetHint(); // вопрос ушел: старая плашка не висит, пока модель думает; роль — только этому вопросу
    await pendingDraft;
    const c = await native().Ask({ id: chatState.id, question: q, refs: sent, ...(quoteId ? { quoteId } : {}), ...(chatDraft.conflict ? { recovered: true } : {}), sources: chatState.only || [], portrait: mode, role });
    if (mode) chatState.portraitMode[c.id] = mode; // новый чат получил id
    if (!chatState.id) delete chatState.portraitMode[""]; // выбор до вопроса — только для этого чата
    const pn = c.portrait;
    chatState.over = pn && pn.over && !pn.used ? { chat: c.id, size: pn.size, budget: pn.budget, props: null } : null;
    // Убрать только отправленное: приложенное, пока модель думала, — к следующему вопросу.
    chatState.attached = chatState.attached.filter((a) => !sent.includes(a.ref));
    renderAttached();
    const last = c.messages[c.messages.length - 1];
    if (voice.on && last) speakAnswer(last.text);
    if (c.notes && c.notes.length) setTimeout(() => showChatNote("Не прочитано: " + c.notes.join(" · ")), 0);
    chatState.id = c.id;
    chatDraft.id = c.id;
    chatDraft.conflict = chatDraft.failed = false;
    chatDraft.saved = JSON.stringify({ text: "", attached: [] });
    chatState.chat = c;
    chatState.offerAsk = chatState.offerCost = chatState.declined = false;
    await renderChatList();
  } catch (e) {
    chatState.chat.messages.pop();
    if (!chatState.chat.messages.length) chatState.chat = null;
    chatState.declined = false; // «Не надо» не глушит предложение после сбоя ответа
    $("#chat-q").value = q; // вопрос не теряется
    refreshHint(); // вопрос вернулся в поле — совет заново (роль сброшена: «ответить ей» решает человек)
    micLoop.on = false;
    stopVoice(); // до заметки: остановка возвращает обычную подпись под полем
    showChatNote("Нет ответа: " + errText(e));
    // Чат удалили, пока шел ход (с телефона): вид — на новый чат (ревью #665).
    await renderChatList();
    if (chatState.id && !chatState.list.some((c) => c.id === chatState.id)) {
      await recoverDeletedChat();
    }
  } finally {
    chatState.busy = false;
    fitChatQ();
    renderChat();
  }
  // «Слушает сам»: ответ пришел — снова слушать (с голосом это делает разговор голосом).
  if (micLoop.on && !voice.on) startMic(VOICE_PAUSE, true);
}
async function newChat() {
  if (chatDraft.clearing || chatDraft.loading) return;
  const turn = ++chatDraft.navigation;
  chatImages.text();
  if (chatState.busy || chatState.compressing) return;
  if (!await flushChatDraft()) return false;
  if (turn !== chatDraft.navigation || chatState.busy || chatState.compressing) return;
  chatState.offerAsk = chatState.offerCost = chatState.declined = false;
  chatState.id = "";
  chatState.chat = null;
  chatState.over = null;
  resetHint();
  loadPortrait().then(() => { if (!chatState.chat && !chatState.busy) renderChat(); });
  chatState.attached = [];
  chatState.only = null;
  renderAttached();
  renderChatSources();
  paintChatList();
  renderChat();
  renderChatNote();
  await loadChatDraft();
  $("#chat-q").focus();
}
$("#chat-ask").addEventListener("submit", (e) => { e.preventDefault(); askChat(); });
// Черновик (#540): набранное, но не отправленное, лежит в окне по чатам и
// переживает смену чата и перезапуск. Сохраняется с задержкой, пока человек
// печатает; смена чата сохраняет сразу. saved — что окно уже знает: повторно
// то же не пишем.
const conflictNote = "Беседу удалили. У нового чата уже есть черновик. Этот вопрос остался только в окне. Отправьте его или скопируйте и очистите поле и вложения.";
const chatDraft = { failed: false, conflict: false, timer: 0, id: "", saved: "", loading: false, clearing: false, navigation: 0, sequence: 0, writes: Promise.resolve() };
function composerSnapshot() {
  return {
    text: $("#chat-q").value,
    attached: chatState.attached.map(({ ref, title, via }) => ({ ref, title, via })),
  };
}
function scheduleChatDraft(immediate = false) {
  if (!native()?.SaveChatComposer && !native()?.SaveChatDraft) return;
  if (chatDraft.conflict || chatState.busy || chatDraft.loading || chatDraft.clearing || chatDraft.id !== chatState.id) return;
  clearTimeout(chatDraft.timer);
  chatDraft.timer = 0;
  const draft = composerSnapshot();
  if (JSON.stringify(draft) === chatDraft.saved) return;
  const id = chatState.id;
  if (immediate) writeChatDraft(id, draft);
  else chatDraft.timer = setTimeout(() => {
    chatDraft.timer = 0;
    if (id === chatState.id && !chatDraft.clearing) writeChatDraft(id, draft);
  }, 500);
}
function writeChatDraft(id, draft) {
  const saved = JSON.stringify(draft);
  chatDraft.failed = false;
  chatDraft.saved = saved;
  chatDraft.writes = chatDraft.writes.then(async () => {
    if (native().SaveChatComposer) await native().SaveChatComposer(id, draft);
    else await native().SaveChatDraft(id, draft.text);
  }).catch(() => {
    if (chatDraft.id === id && chatDraft.saved === saved) { chatDraft.failed = true; chatDraft.saved = ""; }
    showChatNote("Не удалось сохранить черновик. Проверьте место на диске и размер вложений.");
  });
}
async function flushChatDraft() {
  if (chatDraft.conflict && !chatDraft.clearing) {
    if ($("#chat-q").value || chatState.attached.length) { showChatNote(conflictNote); return false; }
    return true;
  }
  if (chatDraft.failed) scheduleChatDraft(true);
  // Drain edits made while a previous write was pending, before switching owners.
  for (;;) {
    if (chatDraft.timer && !chatDraft.clearing) scheduleChatDraft(true);
    const pending = chatDraft.writes;
    await pending;
    if (chatDraft.clearing || chatState.busy || chatDraft.loading || chatDraft.id !== chatState.id) return !chatDraft.failed;
    if (pending === chatDraft.writes && !chatDraft.timer) return !chatDraft.failed;
  }
}
function resetChatDraft() {
  clearTimeout(chatDraft.timer);
  chatDraft.timer = 0;
  chatDraft.sequence++;
  chatDraft.conflict = chatDraft.failed = false;
  chatDraft.id = chatState.id;
  chatDraft.saved = "";
  chatDraft.loading = false;
  $("#chat-q").readOnly = $("#chat-attach").disabled = false;
  $("#chat-q").value = "";
  $("#chat-send").disabled = true;
  chatState.attached = [];
  renderAttached();
}
async function readComposer(id) {
  return native()?.ChatComposer ? native().ChatComposer(id) : { text: await native()?.ChatDraft?.(id) };
}
function restoreComposer(draft) {
  $("#chat-q").value = draft?.text || "";
  chatState.attached = (draft?.attached || []).map(a => ({ ...a, hint: a.ref.startsWith("file:") ? tilde(a.ref.slice(5)) : a.ref }));
}
async function loadChatDraft() {
  if (chatState.busy || chatDraft.clearing) return;
  const id = chatState.id;
  if (chatDraft.id === id) {
    if (chatDraft.timer || chatDraft.loading || chatDraft.failed) return;
    const previous = chatDraft.sequence;
    await chatDraft.writes;
    if (previous !== chatDraft.sequence || chatState.id !== id || chatDraft.failed || chatDraft.timer || chatState.busy || chatDraft.clearing) return;
  }
  if (chatDraft.conflict && ($("#chat-q").value || chatState.attached.length)) return;
  resetChatDraft();
  const seq = chatDraft.sequence;
  chatDraft.loading = true;
  $("#chat-q").readOnly = $("#chat-attach").disabled = true;
  fitChatQ();
  try {
    await chatDraft.writes;
    const draft = await readComposer(id);
    if (chatState.id !== id || seq !== chatDraft.sequence) return;
    restoreComposer(draft);
  } catch {
    if (seq === chatDraft.sequence) showChatNote("Не удалось открыть черновик этой беседы.");
  } finally {
    if (seq === chatDraft.sequence) {
      chatDraft.loading = false;
      $("#chat-q").readOnly = $("#chat-attach").disabled = false;
      chatDraft.saved = JSON.stringify(composerSnapshot());
      renderAttached();
      fitChatQ();
    }
  }
}
function chatDraftBlocked() {
  return chatDraft.clearing || chatDraft.loading || chatDraft.id !== chatState.id || chatState.attached.some(a => a.missing);
}
let chatCostVersion = 0;
const refreshChatCost = createChatCost($("#chat-cost"), () => {
  const { id, role, settings, attached, chat, busy, compressing, portraitMode, only } = chatState;
  const draft = $("#chat-q").value, question = draft.trim();
  if (!native()?.ChatCostEstimate || !question || busy || compressing || $("#chat-view").hidden || chatImages.active() ||
      reasoningSession?.loadingSettings || reasoningSession?.saving || chatDraftBlocked() || !settings?.model) return null;
  const model = role === "second" ? settings.secondModel || chatState.hint?.model : settings.model;
  const request = { id, question, refs: attached.map(a => a.ref), sources: only || [], role, portrait: portraitMode[id] || "" };
  const key = JSON.stringify([request, draft, settings.url, settings.model, model, settings.mode,
    settings.maxOutputTokens, !!(settings.memoryDir || settings.memoryServer) && !settings.memoryOff,
    reasoningSession?.scope, reasoningSession?.saved, chatCostVersion]);
  return { request, key, model, history: chat };
});
function invalidateChatCost() {
  chatCostVersion++;
  refreshChatCost();
}
$("#chat-modes").addEventListener("click", refreshChatCost);
$("#chat-create-image").addEventListener("click", refreshChatCost);
function updateChatSend() {
  refreshChatCost();
  $("#chat-send").disabled = chatState.busy || reasoningSession?.saving || chatDraftBlocked() || !$("#chat-q").value.trim();
}
// Поле растет по тексту до 40% высоты; кнопка «Спросить» — только с вопросом.
function fitChatQ() {
  const q = $("#chat-q");
  q.style.height = "auto";
  q.style.height = q.scrollHeight + "px";
  updateChatSend();
  q.closest(".chat-box").classList.toggle("has-text", !!q.value.trim() || chatState.busy);
  scheduleChatDraft();
}
$("#chat-q").addEventListener("input", () => {
  fitChatQ(); renderAttached();
  // Вопрос подправили или стерли: «не поместится» считается заново, а не висит.
  if (chatState.offerAsk && !askNeedsRoom($("#chat-q").value.trim())) { chatState.offerAsk = false; renderChat(); }
});

// --- Диктовка (#436) ----------------------------------------------------------------
// Помощник kb-listen (Apple Speech, на этом Маке) шлет текст сказанного целиком
// на сейчас; он встает после того, что было в поле до начала диктовки.
const dict = { on: false, base: "", send: false };
// Режим микрофона из настроек (#478, как в english-hub): "" — нажал-нажал,
// второе нажатие отправляет; hold — держите кнопку, отпустили — ушло; auto —
// слушает сам: пауза отправляет, после ответа слушает снова.
const micMode = () => (chatState.settings && chatState.settings.mic) || "";
const micLoop = { on: false };
function setVoiceGuide(open) {
  const button = $("#voice-guide-toggle");
  $("#voice-guide-body").hidden = !open;
  button.setAttribute("aria-expanded", String(open));
  button.textContent = open ? "Свернуть" : "Как говорить?";
}
$("#voice-guide-toggle").onclick = () => setVoiceGuide($("#voice-guide-body").hidden);
$("#dictation-prefs").onclick = async () => {
  setVoiceGuide(false);
  await openSettings("chat");
  $("#chat-mics").closest("details").open = true;
  $('#chat-mics [aria-pressed="true"]')?.focus();
};
function setMic(on) {
  dict.on = on;
  $("#chat-mic").setAttribute("aria-pressed", String(on || micLoop.on));
  $("#chat-mic").dataset.tipB = on ? "слушаю · " + (MIC_MODES[micMode()] || MIC_MODES[""])[1] : (MIC_MODES[micMode()] || MIC_MODES[""])[1];
}
// startMic listens; send — договоренное уходит вопросом само.
async function startMic(pause, send) {
  if (!native() || !native().StartDictation) return showChatNote("Диктовка работает в окне приложения.");
  if (dict.on || chatState.busy) return;
  dict.base = $("#chat-q").value.replace(/\s+$/, "");
  dict.send = send;
  // pause 0 — без паузы: Wails требует ровно столько аргументов, сколько у метода Go (ревью #465).
  try { await native().StartDictation(pause); setMic(true); } catch (e) { micLoop.on = false; setMic(false); showChatNote("Диктовка: " + errText(e)); }
}
function stopMic(send) {
  if (!dict.on) return;
  dict.send = send;
  native().StopDictation();
}
$("#chat-mic").addEventListener("click", () => {
  hideTip();
  if (voice.on) stopVoice();
  const m = micMode();
  if (m === "hold") return; // держат — нажатие и отпускание ниже
  if (m === "auto") {
    if (micLoop.on || dict.on) { micLoop.on = false; stopMic(false); setMic(dict.on); return; }
    micLoop.on = true;
    startMic(VOICE_PAUSE, true);
    return;
  }
  dict.on ? stopMic(true) : startMic(0, false);
});
// Удерживать: мышью или пробелом/Enter на кнопке; отпустили — фраза ушла.
// holding: отпустили раньше, чем диктовка успела начаться, — остановить сразу.
let holding = false;
async function holdStart() {
  if (micMode() !== "hold" || holding) return;
  holding = true;
  if (voice.on) stopVoice();
  await startMic(0, false);
  if (!holding) stopMic(true);
}
function holdEnd() {
  if (micMode() !== "hold" || !holding) return;
  holding = false;
  stopMic(true);
}
$("#chat-mic").addEventListener("pointerdown", (e) => { if (e.button === 0) holdStart(); });
["pointerup", "pointerleave", "pointercancel"].forEach((t) => $("#chat-mic").addEventListener(t, holdEnd));
$("#chat-mic").addEventListener("keydown", (e) => { if ((e.key === " " || e.key === "Enter") && micMode() === "hold") { e.preventDefault(); if (!e.repeat) holdStart(); } });
$("#chat-mic").addEventListener("keyup", (e) => { if (e.key === " " || e.key === "Enter") holdEnd(); });
if (window.runtime) window.runtime.EventsOn("dictation", (ev) => {
  if (ev.error) { micLoop.on = false; if (voice.on) stopVoice(); showChatNote("Диктовка: " + ev.error); }
  if (ev.busy) showChatNote("Диктовка: распознаю запись…");
  if (ev.text !== undefined && ev.text !== "") {
    $("#chat-q").value = (dict.base ? dict.base + " " : "") + ev.text;
    fitChatQ();
    renderAttached();
  }
  if (ev.final) {
    const send = dict.send && !ev.error;
    dict.send = false;
    setMic(false);
    $("#chat-q").focus();
    // Разговор без рук: вопрос договорен — уходит сам; тишина без слов — слушать снова.
    if (voice.on && !ev.error) $("#chat-q").value.trim() ? askChat() : listenVoice();
    else if (send && $("#chat-q").value.trim()) askChat();
    else if (micLoop.on && !ev.error) startMic(VOICE_PAUSE, true);
  }
});

// --- Разговор голосом без рук (#436) ---------------------------------------------
// Слушает с паузой: тишина 1,2 с после речи — вопрос договорен и уходит сам;
// ответ читается вслух голосом из настроек; дочитал — снова слушает. Кнопка
// или Esc останавливают все сразу.
const voice = { on: false };
const VOICE_PAUSE = 1.2;
function setVoice(on) {
  voice.on = on;
  $("#chat-voice").setAttribute("aria-pressed", String(on));
  $("#chat-voice").closest(".chat-box").classList.toggle("voice-on", on);
}
async function listenVoice(keepDraft) {
  if (!voice.on || chatState.busy) return;
  // Первый запуск сохраняет набранное — голос его дописывает; дальше поле чистое.
  dict.base = keepDraft ? $("#chat-q").value.replace(/\s+$/, "") : "";
  if (!keepDraft) $("#chat-q").value = "";
  fitChatQ();
  try { await native().StartDictation(VOICE_PAUSE); setMic(true); showChatNote("Разговор голосом: говорите — после паузы вопрос уйдет сам · Esc — стоп"); }
  catch (e) { showChatNote("Разговор голосом: " + errText(e)); stopVoice(); }
}
function stopVoice() {
  if (!voice.on) return;
  setVoice(false);
  if (dict.on) native().StopDictation();
  native().StopSpeaking();
  renderChatNote();
}
$("#chat-voice").addEventListener("click", () => {
  hideTip();
  if (!native() || !native().StartDictation) return showChatNote("Разговор голосом работает в окне приложения.");
  if (voice.on) return stopVoice();
  micLoop.on = false;
  setVoice(true);
  listenVoice(true);
});
// Ответ готов — прочитать; дочитал — слушать снова.
function speakAnswer(text) {
  if (!voice.on) return;
  showChatNote("Разговор голосом: читаю ответ · Esc — стоп");
  native().Speak(text).catch((e) => { showChatNote("Голос: " + errText(e)); stopVoice(); });
}
if (window.runtime) window.runtime.EventsOn("speech", () => { if (voice.on) listenVoice(); });
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && voice.on) { e.preventDefault(); stopVoice(); } }, true);
document.addEventListener("keydown", e => {
  if (e.key !== "Escape" || e.defaultPrevented || e.isComposing || $("#chat-view").hidden ||
      $("#voice-guide-body").hidden || settingsOpen() || document.querySelector("dialog[open]") ||
      !$("#chat-attach-menu").hidden || !$("#chat-mdl-pop").hidden || !$("#chat-ctx-pop").hidden) return;
  e.preventDefault();
  if (dict.on || micLoop.on) {
    e.stopPropagation(); // Не останавливать ту же запись повторно в поле вопроса.
    micLoop.on = false;
    stopMic(false);
    setMic(dict.on);
    return;
  }
  const restore = $("#voice-guide-body").contains(document.activeElement);
  setVoiceGuide(false);
  if (restore) $("#voice-guide-toggle").focus();
}, true);

// --- Приложенное к вопросу (#436) -------------------------------------------------
// «+»: файл с диска, найденное, ссылка. Ссылки из текста вопроса окно читает
// само — их плашки пунктиром, убрать их можно только из текста.
const LINK_RE = /https?:\/\/[^\s<>"«»]+/g;
function questionLinks() {
  const out = [];
  for (const m of $("#chat-q").value.match(LINK_RE) || []) {
    const l = m.replace(/[.,;:!?)»'"]+$/, "");
    if (!out.includes(l) && !chatState.attached.some((a) => a.ref === "url:" + l)) out.push(l);
  }
  return out;
}
function linkTitle(l) {
  try { const u = new URL(l); return u.host + (u.pathname.length > 1 ? u.pathname.slice(0, 28) + (u.pathname.length > 28 ? "…" : "") : ""); } catch { return l; }
}
function renderAttached() {
  const box = $("#chat-attached");
  const auto = questionLinks().map((l) => `<span class="chat-att auto" data-tip="Окно прочтет ссылку из вопроса" data-tip-b="${esc(l)}"><span class="t">${esc(linkTitle(l))}</span><span class="w">ссылка из вопроса</span></span>`);
  const mine = chatState.attached.map((a, i) => `<span class="chat-att${a.missing ? " missing" : ""}" data-tip="${esc(a.title)}" data-tip-b="${esc(a.hint || "")}"><span class="t">${esc(a.title)}</span><span class="w">${a.missing ? "Недоступно" : esc(a.via)}</span><button type="button" data-unattach="${i}" aria-label="Убрать: ${esc(a.title)}">×</button></span>`);
  box.innerHTML = [...mine, ...auto].join("");
  box.hidden = !box.innerHTML;
  refreshHint(); // файлы меняют совет (приложены файлы — основная модель)
}
function addAttached(a) {
  if (chatDraft.loading || chatDraft.clearing) return;
  const index = chatState.attached.findIndex(x => x.ref === a.ref);
  if (index >= 0) chatState.attached[index] = a;
  else if (chatState.attached.length >= 5) { showChatNote("К вопросу можно приложить до пяти документов."); return; }
  else chatState.attached.push(a);
  fitChatQ();
  scheduleChatDraft(true);
  renderAttached();
  closeAttachMenu();
  $("#chat-q").focus();
}
function closeAttachMenu() {
  $("#chat-attach-menu").hidden = true;
  $("#chat-attach-pick").hidden = true;
  $("#chat-attach").setAttribute("aria-expanded", "false");
}
let attachMode = "";
$("#chat-attach").addEventListener("click", () => {
  const m = $("#chat-attach-menu");
  if (!m.hidden) return closeAttachMenu();
  m.hidden = false;
  $("#chat-attach-pick").hidden = true;
  $("#chat-attach").setAttribute("aria-expanded", "true");
  hideTip();
  m.querySelector("button").focus();
});
$("#chat-attach-menu").addEventListener("click", async (e) => {
  const b = e.target.closest("[data-attach]");
  if (b) {
    attachMode = b.dataset.attach;
    if (attachMode === "file") {
      closeAttachMenu();
      try {
        const seq = chatDraft.sequence;
        const p = await native().PickChatFile();
        if (p && seq === chatDraft.sequence) addAttached({ ref: "file:" + p, title: p.split(/[\\/]/).pop(), via: "с диска", hint: tilde(p) });
      } catch (err) { showChatNote("Файл не выбран: " + errText(err)); }
      return;
    }
    const inp = $("#chat-attach-input");
    $("#chat-attach-pick").hidden = false;
    $("#chat-attach-found").innerHTML = attachMode === "link" ? `<li class="muted" style="padding:4px 8px">Enter — приложить. Google-документ открыт по ссылке или приложите файл.</li>` : "";
    inp.value = "";
    inp.placeholder = attachMode === "link" ? "https://…" : "найти в своих источниках…";
    inp.focus();
    return;
  }
  const f = e.target.closest("[data-found]");
  if (f) addAttached(JSON.parse(f.dataset.found));
});
let findTimer = 0;
$("#chat-attach-input").addEventListener("input", (e) => {
  if (attachMode !== "found") return;
  clearTimeout(findTimer);
  const q = e.target.value.trim();
  findTimer = setTimeout(async () => {
    let docs = [];
    try { docs = (await native().ChatFind(q)) || []; } catch (err) { $("#chat-attach-found").innerHTML = `<li class="muted" style="padding:4px 8px">${esc(errText(err))}</li>`; return; }
    if (q !== $("#chat-attach-input").value.trim()) return; // пока искали, запрос сменился
    $("#chat-attach-found").innerHTML = docs.map((d) => {
      const a = { ref: d.ref, title: d.title, via: d.source || "найдено", hint: d.ref.startsWith("file:") ? tilde(d.ref.slice(5)) : d.source };
      return `<li><button type="button" data-found="${esc(JSON.stringify(a))}"><span>${esc(d.title)}</span><span class="s">${esc(d.source || "")}</span></button></li>`;
    }).join("") || (q ? `<li class="muted" style="padding:4px 8px">Ничего не нашлось</li>` : "");
  }, 200);
});
$("#chat-attach-input").addEventListener("keydown", (e) => {
  if (e.key === "Escape") { e.preventDefault(); closeAttachMenu(); $("#chat-attach").focus(); return; }
  if (e.key !== "Enter") return;
  e.preventDefault();
  if (attachMode === "found") { const first = $("#chat-attach-found [data-found]"); if (first) first.click(); return; }
  const v = e.target.value.trim();
  if (!/^https?:\/\/\S+$/.test(v)) { $("#chat-attach-found").innerHTML = `<li class="muted" style="padding:4px 8px">Нужна ссылка, начинающаяся с http:// или https://</li>`; return; }
  addAttached({ ref: "url:" + v, title: linkTitle(v), via: "ссылка", hint: v });
});
$("#chat-attached").addEventListener("click", (e) => {
  const b = e.target.closest("[data-unattach]");
  if (!b) return;
  chatState.attached.splice(+b.dataset.unattach, 1);
  fitChatQ();
  scheduleChatDraft(true);
  renderAttached();
});
document.addEventListener("click", (e) => {
  if (!$("#chat-attach-menu").hidden && !e.target.closest("#chat-attach-menu, #chat-attach")) closeAttachMenu();
  const u = e.target.closest("[data-open-url]");
  if (u) openURL(u.dataset.openUrl);
});
$("#chat-model-chip").addEventListener("click", () => { hideTip(); $("#chat-mdl-pop").hidden ? openModelPick() : closeModelPick(); });
// --- Быстрый выбор модели (#584) -----------------------------------------------------
// Чип под полем — список: последние модели сверху, все модели шлюза с ценой за
// миллион токенов, поиск; выбор меняет только модель. «Настройки чата» слева — все остальное.
const mdlFilters = [
  ["favorites", "★ Избранное", "Показать только избранные модели этого подключения"],
  ["tools", "Инструменты", "Модель умеет вызывать инструменты"],
  ["imageInput", "Картинки", "Модель принимает изображения на входе"],
  ["structuredOutput", "JSON", "Модель поддерживает структурированный ответ по схеме"],
  ["reasoning", "Рассуждение", "Модель поддерживает режим рассуждения"],
];
let mdl;
async function openModelPick() {
  if (!native()?.ChatModels) return openSettings("chat");
  closeChatCtx();
  const pop = $("#chat-mdl-pop");
  pop.hidden = false;
  $("#chat-model-chip").setAttribute("aria-expanded", "true");
  pop.innerHTML = '<p class="md-note">Загружаю список моделей…</p>';
  const session = { q: "", sel: -1, filters: new Set(), sort: "", pending: new Set(), reasoning: reasoningSession };
  mdl = session;
  try {
    session.v = await native().ChatModels();
    invalidateChatCost();
  } catch (e) {
    if (mdl === session) pop.innerHTML = `<p class="md-note">Список не прочитан: ${esc(errText(e))}</p>`;
    return;
  }
  if (mdl !== session) return;
  const v = mdl.v;
  if (reasoningSession && session.reasoning === reasoningSession && v.scope && reasoningSession.model) {
    if ((reasoningSession.scope && reasoningSession.scope !== v.scope) || v.current !== chatState.settings?.model) {
      reasoningSession = {};
      reasoningBox.hidden = true;
      updateChatSend();
    } else reasoningSession.scope = v.scope;
  }
  mdl.favorites = new Set(v.favorites || []);
  const models = new Map((v.all || []).map(m => [m.id, m]));
  const recent = new Set((v.recent || []).map(m => m.id));
  for (const m of v.recent || []) if (!models.has(m.id)) models.set(m.id, m);
  for (const id of mdl.favorites) if (!models.has(id)) models.set(id, { id, unavailable: true });
  mdl.models = [...models.values()];
  mdl.recent = recent;
  pop.innerHTML = `<div class="md-connection"${mkTip("Действующее подключение", "Избранное хранится отдельно для каждого подключения")}>Подключение · ${esc(v.connection || (v.gateway ? "Шлюз Vercel" : "Свой сервер"))}</div>
    <div class="md-search"><input id="md-q" type="search" placeholder="Название или ID модели" aria-label="Найти модель" autocomplete="off" spellcheck="false">
    <select id="md-sort" aria-label="Сортировка по цене"${mkTip("Цена за миллион токенов", "Вход — запрос, выход — ответ. Для диапазона используется начальная ставка. Неизвестные цены всегда в конце.")}>
      <option value="">По умолчанию</option><option value="in-asc">Вход ↑</option><option value="in-desc">Вход ↓</option>
      <option value="out-asc">Выход ↑</option><option value="out-desc">Выход ↓</option>
    </select></div>
    <div class="md-filters" role="group" aria-label="Фильтры моделей">${mdlFilters.map(([key, label, tip]) => `<button type="button" class="md-ph" data-md-filter="${key}" aria-pressed="false"${mkTip(label, tip)}>${label}</button>`).join("")}
    <button type="button" class="md-ph" id="md-reset"${mkTip("Сбросить", "Очистить поиск, фильтры и сортировку")}>Сбросить</button></div>
    <div class="md-scroll"><div class="md-saved" id="md-saved" role="group" aria-label="Сохранённые настройки моделей" hidden></div><div id="md-list" role="listbox" aria-label="Модели"></div>
    ${v.priceNote ? `<p class="md-note">${esc(v.priceNote)}</p>` : ""}
    ${v.gateway ? "" : '<p class="md-note">Для своего сервера сбросьте фильтры и сортировку, впишите ID и нажмите Enter.</p>'}</div>
    <button class="md-foot" type="button" id="md-set">Все настройки чата →</button>`;
  renderModelPick();
  $("#md-q").focus();
}
function closeModelPick() {
  mdl = null;
  $("#chat-mdl-pop").hidden = true;
  $("#chat-model-chip").setAttribute("aria-expanded", "false");
}
// The whole token sequence suggests a catalog entry. Only the row's ID is saved.
function mdlKey(text) {
  return text.toLowerCase().split(/[-_\p{White_Space}]+/u).filter(Boolean).join(" ");
}
function mdlSortRate(value) {
  if (typeof value !== "string" || !/^[0-9]+(?:\.[0-9]{1,6})?$/.test(value)) return null;
  const [whole, fraction = ""] = value.split(".");
  return BigInt(whole + fraction.padEnd(6, "0"));
}
function mdlItems() {
  const { models, filters, favorites, recent, sort, v } = mdl;
  const typed = mdl.q.trim(), q = typed.toLowerCase(), key = mdlKey(typed);
  const keys = (m) => [mdlKey(m.name || ""), mdlKey(m.id.replace(/^[^/]+\//, ""))];
  // Resolve identity before filtering: hiding a supplier must never disambiguate a name.
  const literal = models.find(m => m.id === typed);
  const aliases = !typed.includes("/") && key && !literal?.catalog && !literal?.unavailable ?
    models.filter(m => m.catalog && keys(m).includes(key)) : [];
  const matches = aliases.length ? aliases : literal ? [literal] : [];
  const exact = new Set(matches);
  const rows = models.filter(m => !exact.has(m) && (!q || m.id.toLowerCase().includes(q) ||
    (key && keys(m).some(k => k.includes(key)))));
  const visible = [...matches, ...rows].filter(m => {
    if (m.unavailable && !favorites.has(m.id)) return false;
    for (const f of filters) {
      if (f === "favorites" ? !favorites.has(m.id) : m.capabilities?.[f] !== true) return false;
    }
    return true;
  });
  if (sort) {
    const [field, dir] = sort.split("-");
    visible.sort((a, b) => {
      const x = mdlSortRate(a[field]), y = mdlSortRate(b[field]);
      if (x === null || y === null) return Number(x === null) - Number(y === null);
      if (x === y) return 0;
      return (x < y ? -1 : 1) * (dir === "asc" ? 1 : -1);
    });
  }
  const out = [];
  const group = (label, entries) => entries.forEach((m, i) => out.push({ cap: i ? "" : label, m }));
  if (!q && !sort) {
    const byID = new Map(visible.map(m => [m.id, m]));
    group("Последние", [...recent].map(id => byID.get(id)).filter(Boolean));
    group(v.gateway ? "Все модели шлюза" : "Модели", visible.filter(m => !recent.has(m.id)));
  } else {
    if (q && !matches.length && !filters.size && !sort) out.push({ cap: "", m: { id: typed, typed: true } });
    group("", visible);
  }
  return { out, ambiguous: aliases.length > 1, exact };
}
function renderModelPick() {
  const { out: items, ambiguous, exact } = mdlItems(), cur = mdl.v.current;
  mdl.items = items;
  if (mdl.sel < 0) {
    mdl.sel = ambiguous ? -1 : items.findIndex(({ m }) => !m.unavailable && (!exact.size || exact.has(m)));
  }
  const rate = (value) => value ? "$" + value : "—";
  const price = (m) => {
    if (m.unavailable) return "Недоступна";
    if (m.typed) return "Свой ID";
    const input = (m.tiered && m.inRange) || m.in;
    const output = (m.tiered && m.outRange) || m.out;
    return input || output ? rate(input) + " / " + rate(output) : "цена неизвестна";
  };
  const tip = (m) => {
    if (m.unavailable) return "Можно скопировать ID или убрать из избранного";
    if (m.typed) return "ID проверит сервер при первом ответе";
    const caps = mdlFilters.slice(1).filter(([key]) => m.capabilities?.[key] === true).map(([, label]) => label);
    return `За миллион токенов (вход / выход): ${price(m)}` +
      (m.tiered ? " · цена зависит от объёма" : "") + (m.own ? " · своя цена из «Статистики»" : "") +
      (caps.length ? " · " + caps.join(", ") : "");
  };
  // «телефону» (#657): модель, которую телефон может выбрать для своих ходов; модель окна телефон видит всегда.
  const ph = (m) => {
    if (m.typed || m.unavailable) return "";
    const on = (mdl.v.phone || []).includes(m.id);
    return `<button class="md-ph" type="button" data-mdl-phone="${esc(m.id)}" aria-pressed="${on}"${mkTip(on ? "Выбор с телефона разрешён" : "Разрешить выбор с телефона", on ? "Нажмите, чтобы убрать эту модель из списка выбора на телефоне. Основная модель чата всегда доступна с телефона." : "Телефон сможет выбирать эту модель для своих вопросов. Основная модель чата останется прежней.")}>Телефон</button>`;
  };
  // «второстепенная» (#678): вторая модель чата; подсказка при вводе советует, какой из двух отвечать.
  const sec = (m) => {
    if (m.typed || m.unavailable) return "";
    const on = mdl.v.second === m.id;
    return `<button class="md-ph" type="button" data-mdl-second="${esc(m.id)}" aria-pressed="${on}"${mkTip(on ? "Сбросить выбор второй модели" : "Назначить второй моделью", on ? "Чат предлагает эту модель для коротких и простых вопросов. Нажмите, чтобы убрать это назначение. Основная модель останется прежней." : "Чат сможет предложить эту модель для коротких и простых вопросов. Основная модель останется прежней.")}>Вторая модель</button>`;
  };
  // Legacy permissions remain revocable by their literal ID. Never transfer a grant to a catalog match.
  const missing = (id) => id && !mdl.models.some((m) => m.id === id && !m.unavailable);
  const saved = (mdl.v.phone || []).filter(missing).map((id) =>
    `<button type="button" class="md-ph" data-mdl-phone="${esc(id)}" aria-pressed="true"${mkTip("Убрать доступ с телефона", "У этой модели есть сохранённое разрешение для телефона. Нажмите, чтобы убрать её из списка, где телефон сам выбирает модель. Основная модель чата всегда доступна с телефона.")}><span>Убрать доступ с телефона</span><span class="md-saved-id">${esc(id)}</span></button>`);
  if (missing(mdl.v.second)) saved.push(`<button type="button" class="md-ph" data-mdl-second="${esc(mdl.v.second)}" aria-pressed="true"${mkTip("Сбросить выбор второй модели", "Чат предлагает эту модель для коротких и простых вопросов. После сброса чат перестанет её предлагать. Основная модель останется прежней.")}><span>Сбросить выбор второй модели</span><span class="md-saved-id">${esc(mdl.v.second)}</span></button>`);
  const savedActions = $("#md-saved");
  savedActions.hidden = !!mdl.q.trim() || !!mdl.filters.size || saved.length === 0;
  savedActions.innerHTML = savedActions.hidden ? "" : saved.join("");
  const actions = (m) => {
    const on = mdl.favorites.has(m.id);
    const label = on ? "Убрать из избранного" : "В избранное";
    const star = !m.typed && mdl.v.scope && native().SetChatFavorite ?
      `<button class="md-ph" type="button" data-mdl-favorite="${esc(m.id)}" aria-label="${label}" aria-pressed="${on}"${mdl.pending.has(m.id) ? " disabled" : ""}${mkTip(label, m.id)}>${on ? "★" : "☆"}</button>` : "";
    return star + `<button class="md-ph" type="button" data-mdl-copy="${esc(m.id)}" aria-label="Скопировать ID"${mkTip("Скопировать ID", m.id)}>ID ${COPY_ICON}</button>` + sec(m) + ph(m);
  };
  const empty = mdl.filters.has("favorites") && !mdl.favorites.size ? "В избранном пока пусто. Добавьте модель звёздочкой." :
    mdl.filters.size || mdl.q.trim() ? "Нет подходящих моделей. Измените поиск или сбросьте фильтры." : "Список пуст. Впишите ID модели.";
  $("#md-list").innerHTML = (ambiguous ? '<p class="md-note">У нескольких моделей это название. Выберите полный ID поставщика.</p>' : "") +
    (items.length ? "" : `<p class="md-note">${empty}</p>`) +
    items.map(({ cap, m }, i) => (cap ? `<div class="md-cap">${cap}</div>` : "") +
    `<div class="md-row"><button class="md-it" type="button" role="option" ${m.unavailable ? "disabled" : `data-mdl="${esc(m.id)}"`} aria-selected="${i === mdl.sel}"${mkTip(m.id, tip(m))}>` +
    `<span class="dot">${m.id === cur ? "●" : ""}</span><span class="id">${esc(m.name && m.name !== m.id ? m.id + " · " + m.name : m.id)}</span><span class="pr">${esc(price(m))}</span></button>${actions(m)}</div>`).join("");
  const selected = $("#md-list").querySelector('[aria-selected="true"]');
  if (selected) selected.scrollIntoView({ block: "nearest" });
  else $("#chat-mdl-pop .md-scroll").scrollTop = 0;
}
async function chooseModel(id) {
  if (!mdl) return;
  const { current, scope } = mdl.v;
  closeModelPick();
  if (!id || id === current) return;
  try {
    if (scope && native().ChooseChatModel) await native().ChooseChatModel(scope, id);
    else await native().SetChatModel(id);
  } catch (e) { return showChatNote("Модель не сменилась: " + errText(e)); }
  await loadChatSettings();
  refreshHint();
  toast("Модель", " · " + id);
}
function renderModelAction() {
  if (!$("#md-list")) return;
  const pop = $("#chat-mdl-pop");
  const focused = document.activeElement;
  const attribute = pop.contains(focused) && ["data-mdl-phone", "data-mdl-second", "data-mdl-favorite", "data-mdl-copy", "data-mdl"].find((name) => focused.hasAttribute(name));
  renderModelPick();
  dropStaleTip();
  if (!attribute) return;
  const id = focused.getAttribute(attribute);
  const same = [...pop.querySelectorAll(`[${attribute}]`)].find((b) => b.getAttribute(attribute) === id);
  (same || $("#md-saved button") || $("#md-q")).focus();
}
$("#chat-mdl-pop").addEventListener("input", (e) => { if (e.target.id === "md-q") { mdl.q = e.target.value; mdl.sel = -1; renderModelPick(); } });
$("#chat-mdl-pop").addEventListener("change", (e) => {
  if (e.target.id !== "md-sort") return;
  mdl.sort = e.target.value;
  mdl.sel = -1;
  renderModelPick();
});
$("#chat-mdl-pop").addEventListener("keydown", (e) => {
  if (e.target.id !== "md-q" || e.isComposing) return;
  const { items } = mdl;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    const step = e.key === "ArrowDown" ? 1 : -1;
    let i = Math.max(mdl.sel, step > 0 ? -1 : 0);
    for (let n = 0; n < items.length; n++) {
      i = (i + step + items.length) % items.length;
      if (items[i].m.unavailable) continue;
      const options = $("#md-list").querySelectorAll(".md-it");
      options[mdl.sel]?.setAttribute("aria-selected", "false");
      mdl.sel = i;
      options[i].setAttribute("aria-selected", "true");
      options[i].scrollIntoView({ block: "nearest" });
      break;
    }
  } else if (e.key === "Enter") {
    e.preventDefault();
    const m = items[mdl.sel]?.m;
    if (m && !m.unavailable) chooseModel(m.id);
  }
});
$("#chat-mdl-pop").addEventListener("click", async (e) => {
  if (!mdl?.v) return;
  const session = mdl;
  if (e.target.closest("#md-set")) { closeModelPick(); openSettings("chat"); return; }
  const filter = e.target.closest("[data-md-filter]");
  if (filter || e.target.closest("#md-reset")) {
    hideTip();
    if (filter) {
      const key = filter.dataset.mdFilter;
      if (mdl.filters.has(key)) mdl.filters.delete(key);
      else mdl.filters.add(key);
      filter.setAttribute("aria-pressed", mdl.filters.has(key));
    } else {
      mdl.filters.clear();
      $("#md-q").value = mdl.q = "";
      $("#md-sort").value = mdl.sort = "";
      for (const b of document.querySelectorAll("[data-md-filter]")) b.setAttribute("aria-pressed", "false");
    }
    mdl.sel = -1;
    renderModelPick();
    $("#md-q").focus();
    return;
  }
  const copy = e.target.closest("[data-mdl-copy]");
  if (copy) {
    hideTip();
    try { await copyText(copy.dataset.mdlCopy); toast("ID скопирован", " · " + copy.dataset.mdlCopy); }
    catch { toast("Не удалось скопировать ID", "", null, "off"); }
    return;
  }
  const star = e.target.closest("[data-mdl-favorite]");
  if (star) {
    hideTip();
    const id = star.dataset.mdlFavorite, on = !mdl.favorites.has(id);
    if (mdl.pending.has(id)) return;
    mdl.pending.add(id);
    star.setAttribute("aria-disabled", "true");
    try {
      await native().SetChatFavorite(session.v.scope, id, on);
      if (mdl !== session) return;
      if (on) mdl.favorites.add(id);
      else mdl.favorites.delete(id);
      mdl.sel = -1;
    } catch (err) {
      if (mdl === session) showChatNote("Избранное не сохранено: " + errText(err));
    } finally {
      session.pending.delete(id);
      if (mdl === session) renderModelAction();
    }
    return;
  }
  const sc = e.target.closest("[data-mdl-second]");
  if (sc) { // вторая модель чата (#678) — не выбор модели окна
    hideTip();
    const id = sc.dataset.mdlSecond, on = sc.getAttribute("aria-pressed") !== "true";
    native().SetChatSecondModel(on ? id : "").then(async () => {
      if (session === mdl) {
        mdl.v.second = on ? id : "";
        renderModelAction();
      }
      await loadChatSettings();
      refreshHint();
    })
      .catch((err) => showChatNote("Вторая модель не сохранена: " + errText(err)));
    return;
  }
  const p = e.target.closest("[data-mdl-phone]");
  if (p) { // разрешение телефону — не выбор модели окна
    hideTip();
    const id = p.dataset.mdlPhone, on = p.getAttribute("aria-pressed") !== "true";
    native().SetChatPhoneModel(id, on).then(() => {
      if (session !== mdl) return;
      mdl.v.phone = on ? [...(mdl.v.phone || []), id] : (mdl.v.phone || []).filter((x) => x !== id);
      renderModelAction();
    }).catch((err) => showChatNote("Разрешение телефону не сохранено: " + errText(err)));
    return;
  }
  const b = e.target.closest("[data-mdl]"); if (b) { hideTip(); chooseModel(b.dataset.mdl); }
});
document.addEventListener("click", (e) => {
  const pop = $("#chat-mdl-pop"), path = e.composedPath();
  if (!pop.hidden && !path.includes(pop) && !path.includes($("#chat-model-chip"))) closeModelPick();
});
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !$("#chat-mdl-pop").hidden) { closeModelPick(); $("#chat-q").focus(); e.stopPropagation(); } }, true);
// Подсказка модели при вводе (#678): правилами в Go, без вызова модели. Совет —
// строка над полем; «второй» отвечать нужно разрешить нажатием, главная — по умолчанию.
async function refreshHint() {
  const q = $("#chat-q").value.trim();
  if (!native() || !native().ChatHint || chatState.busy || !q) { chatState.hint = null; chatState.role = ""; return paintHint(); }
  let h = null;
  try { h = await native().ChatHint(q, chatState.attached.length); } catch { /* подсказка — не ошибка */ }
  if ($("#chat-q").value.trim() !== q) return; // пока ждали, текст сменился
  chatState.hint = h && h.role ? h : null;
  if (!chatState.hint || chatState.hint.role !== "second") chatState.role = ""; // совет сменился: прежнее «ответить ей» не действует
  paintHint();
}
// resetHint drops the hint and the chosen role: смена чата, отправка вопроса.
function resetHint() {
  clearTimeout(chatState.hintTimer);
  chatState.hint = null; chatState.role = "";
  paintHint();
}
function paintHint() {
  refreshChatCost();
  const box = $("#chat-hint"), h = chatState.hint;
  box.hidden = !h;
  if (!h) return;
  const second = h.role === "second", applied = chatState.role === "second";
  box.innerHTML = `<span>${applied ? "Отвечу" : "Подойдет"} <b>${esc(h.model)}</b>${applied ? "" : " · " + esc(h.reason)}</span>` +
    (second ? `<button class="lnk" type="button" data-hint-apply>${applied ? "вернуть основную" : "ответить ей"}</button>` : "");
}
$("#chat-hint").addEventListener("click", (e) => {
  if (!e.target.closest("[data-hint-apply]")) return;
  chatState.role = chatState.role === "second" ? "" : "second";
  paintHint();
});
$("#chat-q").addEventListener("input", () => { clearTimeout(chatState.hintTimer); chatState.hintTimer = setTimeout(refreshHint, 300); });
$("#chat-q").addEventListener("keydown", (e) => {
  if (e.key === "Escape" && (dict.on || micLoop.on)) { e.preventDefault(); micLoop.on = false; stopMic(false); setMic(dict.on); return; }
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); askChat(); }
});
$("#chat-new").addEventListener("click", newChat);
$("#chat-find-btn").addEventListener("click", () => {
  const f = $("#chat-find");
  f.hidden = !f.hidden;
  $("#chat-find-btn").setAttribute("aria-expanded", String(!f.hidden));
  if (!f.hidden) f.focus(); else { f.value = ""; paintChatList(); }
});
$("#chat-find").addEventListener("input", paintChatList);
document.addEventListener("keydown", (e) => {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "n" && !$("#chat-view").hidden) { e.preventDefault(); newChat(); }
});
$("#chat-list").addEventListener("dblclick", (e) => {
  const b = e.target.closest("[data-chat]");
  if (b) startRename(b.dataset.chat);
});
$("#chat-list").addEventListener("keydown", (e) => {
  if (!e.target.closest("#chat-rename-in")) return;
  if (e.key === "Enter") { e.preventDefault(); finishRename(true); }
  else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); finishRename(false); }
});
$("#chat-list").addEventListener("focusout", (e) => {
  if (e.target.closest("#chat-rename-in")) finishRename(true);
});
$("#chat-list").addEventListener("click", async (e) => {
  if (e.target.closest("[data-trash-toggle]")) { chatState.trashOpen = !chatState.trashOpen; return paintChatList(); }
  if (e.target.closest("[data-trash-retry]")) return renderChatList();
  const back = e.target.closest("[data-restore]");
  if (back) return restoreChat(back.dataset.restore);
  const ren = e.target.closest("[data-ren]");
  if (ren) return startRename(ren.dataset.ren);
  const ask = e.target.closest("[data-del]");
  if (ask && !chatState.busy) {
    chatState.confirmDel = ask.dataset.del;
    paintChatList();
    $("[data-del-no]")?.focus(); // случайный Enter не стирает историю
    return;
  }
  if (e.target.closest("[data-del-no]")) {
    chatState.confirmDel = null;
    return paintChatList();
  }
  const yes = e.target.closest("[data-del-yes]");
  if (yes && !chatState.busy) {
    chatDraft.navigation++;
    const id = yes.dataset.delYes;
    chatState.confirmDel = null;
    const title = (chatState.list.find((c) => c.id === id) || {}).title || "чат";
    if (id === chatState.id) await flushChatDraft();
    try { await native().DeleteChat(id); } catch (err) { paintChatList(); showChatNote("Чат не удален: " + errText(err)); return; }
    toast("Чат удален", ` · «${title}» в корзине неделю`, () => restoreChat(id), "del");
    if (id === chatState.id) { chatState.id = ""; chatState.chat = null; resetChatDraft(); }
    await renderChatList();
    renderChat();
    if (!chatState.id) await loadChatDraft(); // у «нового» чата свой черновик
    return;
  }
  const b = e.target.closest("[data-chat]");
  if (!b || chatState.busy || chatState.compressing) return;
  chatState.openCost = "";
  await selectChat(b.dataset.chat);
});
// selectChat opens chat id in the chat view: из колонки чатов и из «Денег» (#541).
async function selectChat(id) {
  if (chatDraft.clearing || chatDraft.loading) return false;
  const turn = ++chatDraft.navigation;
  chatImages.text();
  if (!await flushChatDraft()) return false;
  try {
    const chat = await native().Chat(id);
    if (chatState.busy) return false;
    if (!await flushChatDraft()) return false;
    if (turn !== chatDraft.navigation || chatState.busy) return false;
    chatState.chat = chat;
    chatState.id = id;
    closeAttachMenu();
    resetHint(); // совет и роль — про вопрос в том чате, где их показали
    chatState.offerAsk = chatState.offerCost = chatState.declined = false; // предложение сжать — про тот чат, где его показали
    // Источники чата — только те, что есть сейчас: удаленный или выключенный
    // оставил бы чат искать нигде (ревью #465).
    const alive = (chatState.chat.sources || []).filter((id) => chatSources().some((s) => s.id === id));
    chatState.only = alive.length ? alive : null;
    renderChatSources();
  } catch (err) { showChatNote("Чат не открылся: " + errText(err)); return false; }
  paintChatList();
  renderChat();
  renderChatNote();
  await loadChatDraft();
  return true;
}
$("#chat-docs").addEventListener("click", (e) => {
  const o = e.target.closest("[data-open]");
  if (o) return void openFile(o.dataset.open);
  const r = e.target.closest("[data-reveal-file]");
  if (r) revealFile(r.dataset.revealFile);
});
$("#chat-model-btn").addEventListener("click", () => openSettings("chat"));
$(".settings-nav").addEventListener("click", (e) => {
  const b = e.target.closest("[data-go]");
  if (b && b.dataset.go !== panel.dataset.view) openSettings(b.dataset.go);
});
// saveChatPart saves one choice right away (голос, микрофон, распознавание) —
// как в english-hub, без кнопки; правки модели и ключа в полях не трогает.
async function saveChatPart(patch, head, rest) {
  const s = chatState.settings;
  if (!s || !native() || !native().SetChatSettings) return;
  const { hasKey, local, effectiveMode, ...cfg } = s; // в сохранение — только настройки, без признаков
  const before = { ...cfg }, next = { ...cfg, ...patch };
  try {
    await native().SetChatSettings(next, "");
    chatState.settings = { ...s, ...patch };
    // Режим «кто ищет» считает окно: сменились режим или модель — спросить заново (ряд «ищет в»).
    if ("mode" in patch || "url" in patch || "model" in patch) {
      refreshChatCost();
      const changed = next.url !== s.url || next.model !== s.model;
      if (changed) invalidateRouting();
      chatState.settings = await native().ChatSettings().catch(() => chatState.settings);
      if (changed) void loadRouting();
    }
    renderChatSources();
    toast(head, rest, () => saveChatPart(before, "Вернул", " · как было"));
    // Где лежит портрет поменялось (и при «Вернуть» тоже) — портрет с нового места.
    if ("memoryDir" in patch || "memoryServer" in patch) await loadPortrait();
  } catch {
    $("#chat-model-note").textContent = "Не удалось применить выбор. Повторите попытку.";
    toast("Не сохранено", " · " + head, null, "bad");
  }
  $("#chat-voice-name").value = chatState.settings.voice || "";
  $("#chat-accent").value = chatState.settings.accent || "";
  $("#chat-mic-mode").value = chatState.settings.mic || "";
  $("#chat-listen").value = chatState.settings.listen || "";
  renderListenChoices();
  renderVoiceChoices();
  renderMicChoices();
  renderMemSettings();
  renderAccValues();
  setMic(dict.on);
}
$("#chat-voices").addEventListener("click", (e) => {
  const b = e.target.closest("[data-voice]");
  if (!b) return;
  const v = b.dataset.voice;
  if (native() && native().PreviewVoice) native().PreviewVoice(v).catch((err) => toast("Голос не прозвучал", " · " + errText(err), null, "del"));
  saveChatPart({ voice: v }, "Голос", " · " + (isCloud(v) ? v.split(":")[1] + ", облако" : v || "голос системы"));
});
$("#chat-engines").addEventListener("click", (e) => {
  const b = e.target.closest("[data-engine]");
  if (!b || (b.dataset.engine === "cloud") === isCloud($("#chat-voice-name").value)) return;
  const v = b.dataset.engine === "cloud" ? ((chatState.cloudVoices || [])[0] || {}).id || "" : "";
  if (native() && native().PreviewVoice) native().PreviewVoice(v).catch((err) => toast("Голос не прозвучал", " · " + errText(err), null, "del"));
  saveChatPart({ voice: v }, "Кто читает", b.dataset.engine === "cloud" ? " · облако, голос " + v.split(":")[1] : " · Mac, голос системы");
});
$("#chat-accents").addEventListener("click", (e) => {
  const b = e.target.closest("[data-accent-v]");
  if (!b) return;
  saveChatPart({ accent: b.dataset.accentV }, "Акцент", " · " + b.textContent);
});
$("#chat-mics").addEventListener("click", (e) => {
  const b = e.target.closest("[data-mic]");
  if (!b) return;
  saveChatPart({ mic: b.dataset.mic }, "Микрофон", " · " + MIC_MODES[b.dataset.mic][0]);
});
$("#voice-add").addEventListener("click", () => {
  if (native() && native().OpenVoiceSettings) native().OpenVoiceSettings().catch((err) => { $("#chat-model-note").textContent = errText(err); });
});
// Маршрут принадлежит сохранённой паре подключения и модели.
const routingBox = $("#chat-routing"), routeMode = $("#chat-route"), routeProvider = $("#routing-provider");
const routeSave = $("#routing-save"), routeReset = $("#routing-reset"), routeRetry = $("#routing-retry");
const routeStatus = $("#routing-status"), routeRates = $("#routing-rates");
let routingSession, routingDraftVersion = 0;
function invalidateRouting() {
  routingSession = null;
  routingBox.hidden = true;
}
function routingReady() {
  const s = chatState.settings;
  return settingsOpen() && panel.dataset.view === "chat" && s?.model &&
    $("#chat-name").value.trim() === s.model && $("#chat-url").value.trim() === (s.url || "") &&
    !$("#chat-key").value.trim() && native()?.ChatProviderRouting && native().SetChatProviderRouting;
}
function routingCurrent(session) {
  return session === routingSession && routingReady() && session.model === chatState.settings.model;
}
function routingDraft() {
  if (!routingReady()) invalidateRouting();
  else if (!routingSession) void loadRouting();
}
for (const field of [$("#chat-name"), $("#chat-url"), $("#chat-key")]) {
  field.addEventListener("input", () => {
    ++routingDraftVersion;
    routingDraft();
  });
  field.addEventListener("change", routingDraft);
}

async function loadRouting() {
  if (!routingReady()) return;
  const session = routingSession = { model: chatState.settings.model };
  routingBox.hidden = false;
  routingBox.querySelector(".routing-fields").hidden = routeRates.hidden = true;
  routeRates.open = false;
  routeSave.hidden = routeReset.hidden = routeRetry.hidden = true;
  $("#routing-hint").textContent = "";
  routeStatus.textContent = "Загружаю поставщиков…";
  try {
    const view = await native().ChatProviderRouting();
    invalidateChatCost();
    if (!routingCurrent(session)) return;
    if (!view?.supported) {
      routingBox.hidden = true;
      return;
    }
    if (!view.scope?.trim() || view.model !== session.model) throw new Error();
    session.scope = view.scope;
    session.mode = view.mode || "";
    session.provider = view.provider || "";
    session.providers = (Array.isArray(view.providers) ? view.providers : []).filter(p => p.provider);
    session.note = view.note || "";
    routeProvider.replaceChildren(new Option("Выберите поставщика", ""));
    for (const p of session.providers) {
      const suffix = p.availability === "unavailable" ? " · недоступен" :
        p.availability === "available" ? "" : " · доступность неизвестна";
      const option = new Option(p.provider + suffix, p.provider);
      option.disabled = p.availability !== "available";
      routeProvider.add(option);
    }
    if (session.provider && !session.providers.some(p => p.provider === session.provider)) {
      const missing = new Option(session.provider + " · нет в каталоге", session.provider);
      missing.disabled = true;
      routeProvider.add(missing);
    }
    routeProvider.value = session.provider;
    routeMode.value = session.mode;
    routingBox.querySelector(".routing-fields").hidden = false;
    routeReset.hidden = !session.mode && !session.provider;
    routeRetry.hidden = session.providers.some(p => p.availability === "available") && !session.note;
    renderRoutingRates(session.providers);
    renderRouting();
  } catch {
    if (!routingCurrent(session)) return;
    routeStatus.textContent = "Не удалось загрузить маршрут.";
    routeRetry.hidden = false;
  }
}

function renderRoutingRates(providers) {
  const fields = [
    ["Вход", "in", "Вопрос и контекст"],
    ["Выход", "out", "Ответ модели"],
    ["Чтение кеша", "cacheRead", "Повторное использование сохраненных токенов"],
    ["Запись кеша", "cacheWrite", "Сохранение токенов для следующих запросов"],
  ];
  routeRates.hidden = !providers.length;
  $("#routing-price-list").innerHTML = providers.map(p => {
    const availability = p.availability === "unavailable" ? "недоступен" :
      p.availability === "available" ? "" : "доступность неизвестна";
    const rates = fields.map(([label, field, hint]) => {
      const rate = p[field];
      return `<div><dt tabindex="0"${mkTip(label, hint + ". Ноль означает бесплатную ставку.")}>${label}</dt><dd>${rate == null || rate === "" ? '<span class="muted">нет данных</span>' : "$" + esc(String(rate))}</dd></div>`;
    }).join("");
    return `<div class="routing-price-row" data-provider-rate="${esc(p.provider)}"><b${mkTip(p.provider, availability || "Сравните ставки за запрос и ответ перед выбором поставщика.")}>${esc(p.provider)}</b>${availability ? ` <span class="muted">· ${availability}</span>` : ""}<dl>${rates}</dl></div>`;
  }).join("");
}

function renderRouting() {
  const session = routingSession;
  if (!session?.providers) return;
  const provider = session.providers.find(p => p.provider === routeProvider.value);
  const mode = routeMode.value;
  const explanations = {
    "": "Шлюз сам выберет поставщика.",
    prefer: "Шлюз попробует этого поставщика первым и может выбрать другого.",
    strict: "Запрос пойдет только выбранному поставщику. Если он недоступен, запрос завершится ошибкой.",
  };
  $("#routing-hint").textContent = explanations[mode];
  routeMode.dataset.tip = "Маршрут";
  routeMode.dataset.tipB = explanations[mode];
  routeProvider.dataset.tip = "Поставщик";
  routeProvider.dataset.tipB = "Кто выполнит запрос для сохраненной модели. Доступность и цены сообщает шлюз.";
  const unavailable = provider?.availability === "unavailable";
  routeSave.hidden = !mode && !session.mode;
  const valid = !mode || provider?.availability === "available";
  const changed = mode !== session.mode || (mode && provider?.provider !== session.provider);
  routeSave.disabled = session.saving || !valid || !changed;
  routeReset.hidden = !session.mode || !mode;
  routeReset.disabled = routeRetry.disabled = routeMode.disabled = routeProvider.disabled = !!session.saving;
  const saved = session.provider && !session.providers.some(p => p.provider === session.provider) ? "Сохранён поставщик " + session.provider + "." : "";
  const status = unavailable ? "Поставщик недоступен." : !session.providers.length && !session.note ? "Список поставщиков недоступен." :
    mode && !provider ? "Выберите поставщика." : provider?.availability === "unknown" ? "Доступность неизвестна." :
    changed ? "Изменение не сохранено." : "";
  routeStatus.textContent = [saved, status, session.note].filter(Boolean).join(" ");
}
routeProvider.onchange = () => {
  if (routeProvider.value && !routeMode.value) routeMode.value = "prefer";
  renderRouting();
};
routeMode.onchange = () => {
  if (!routeMode.value) routeProvider.value = "";
  renderRouting();
};
routeRetry.onclick = loadRouting;
async function saveRouting(reset) {
  const session = routingSession;
  if (!session?.scope || session.saving || !routingCurrent(session) || modelWriting) return;
  const mode = reset ? "" : routeMode.value, provider = mode ? routeProvider.value : "";
  if (mode && !session.providers.some(p => p.provider === provider && p.availability === "available")) return;
  session.saving = true;
  renderRouting();
  routeStatus.textContent = "Сохраняю маршрут…";
  try {
    const scope = await native().SetChatProviderRouting(session.scope, session.model, mode, provider);
    if (!routingCurrent(session)) return;
    session.scope = scope;
    if (!mode && session.providers.length) session.note = "";
    session.mode = routeMode.value = mode;
    session.provider = routeProvider.value = provider;
    routeReset.hidden = !mode;
    session.saving = false;
    renderRouting();
    routeStatus.textContent = mode ? "Маршрут сохранён." : "Шлюз выбирает автоматически.";
  } catch {
    if (!routingCurrent(session)) return;
    session.saving = false;
    renderRouting();
    routeStatus.textContent = "Не удалось сохранить маршрут. Проверьте подключение и обновите список.";
    routeRetry.hidden = false;
  } finally {
    invalidateChatCost();
  }
}
routeSave.onclick = () => saveRouting(false);
routeReset.onclick = () => saveRouting(true);

$("#chat-name").addEventListener("input", renderAccValues);
$("#chat-listens").addEventListener("click", (e) => {
  const b = e.target.closest("[data-listen]");
  if (!b || b.disabled) return;
  saveChatPart({ listen: b.dataset.listen }, "Распознавание", " · " + b.firstChild.textContent);
});
$("#chat-model").addEventListener("submit", async (e) => {
  e.preventDefault();
  if (modelWriting) return;
  const note = $("#chat-model-note");
  // Прочие настройки (акцент, портрет) — как сохранены: SetChatSettings
  // заменяет настройки чата целиком.
  const { hasKey, local, effectiveMode, ...saved } = chatState.settings || {};
  const chat = {
    url: $("#chat-url").value.trim(), model: $("#chat-name").value.trim(), mode: $("#chat-mode").value,
    voice: $("#chat-voice-name").value, listen: $("#chat-listen").value, mic: $("#chat-mic-mode").value,
    contextWindow: parseInt($("#chat-ctx-win").value, 10) || 0,
    maxOutputTokens: $("#chat-max-output").valueAsNumber || 0,
  };
  const chatKey = $("#chat-key").value.trim();
  const imageURL = $("#img-url").value.trim(), imageModel = $("#img-name").value.trim(), imageKey = $("#img-key").value.trim();
  const chatChanged = chatKey || Object.entries(chat).some(([field, value]) =>
    value !== (saved[field] ?? (typeof value === "number" ? 0 : "")));
  const imageChanged = !$("#img-model").hidden && (imageKey ||
    imageURL !== (savedImageSettings.url || "") || imageModel !== (savedImageSettings.model || ""));
  if (!chatChanged && !imageChanged) return;
  if (imageChanged && (!imageURL || !imageModel)) {
    showModelResult("img",false,"Укажите адрес и имя модели. Для отключения верните прежние значения и нажмите «Отключить».");
    return;
  }
  if (chatChanged && (!chat.url || !chat.model)) {
    showModelResult("chat",false,"Укажите адрес API и имя модели чата.");
    return;
  }
  if (chatChanged && hasKey && chat.url !== saved.url && !chatKey.trim()) {
    showModelResult("chat",false,"Для другого адреса введите его API-ключ или сначала отключите прежний ключ чата.");
    return;
  }
  if (imageChanged && imageURL && imageModel && !imageKey && !hasImageKeyFor(imageURL)) {
    $("#img-note").dataset.missingKey = "true";
    $("#img-note").textContent = missingImageKey(imageURL);
    toast("Нужен ключ", " · " + $("#img-note").textContent, null, "bad");
    $("#img-model").open = true;
    $("#img-key").focus();
    return;
  }
  if (chatChanged) clearModelResult("chat");
  if (imageChanged) clearModelResult("img");
  modelWriting = true;
  updateModelActions();
  note.textContent = "";
  let chatSaved = false;
  let scope = "Модель чата";
  try {
    if (chatChanged) {
      await native().SetChatSettings({ ...saved, ...chat }, chatKey);
      chatSaved = true;
      await loadChatSettings();
      // Размер контекста новой модели — к открытому чату: кольцо и предложение сжать.
      if (chatState.chat?.context) { chatState.chat.context.window = chat.contextWindow; chatState.declined = false; }
      renderChat();
    }
    if (imageChanged) {
      scope = "Модель изображений";
      await native().SetImageSettings(imageURL, imageModel, imageKey);
      $("#img-note").textContent = "";
      await loadImageSettings();
      refreshOwnImageCard();
    }
    toast("Сохранено", " · настройки моделей");
  } catch (err) {
    // ponytail: настройки сохраняются двумя вызовами. При сбое второго показываем
    // частичный результат и оставляем поля на месте. Для общей транзакции нужен один RPC.
    note.textContent = (chatSaved && scope === "Модель изображений" ? "Модель чата сохранена. " : "") +
      scope + " не сохранена. Проверьте адрес, имя модели и доступ к хранилищу ключей.";
    showModelResult(scope === "Модель чата" ? "chat" : "img",false,note.textContent);
  } finally {
    modelWriting = false;
    updateModelActions();
  }
});

// Модель изображений (#678): своя секция в «Чат и модель», свой ключ в Связке.
const shImg = { on: false, model: "", asked: false }; // подключена ли своя модель изображений; asked — форма уже читалась для карточки
let savedImageSettings = { url: "", hasKey: false };
let imageGateway = "", chatGateway = "";
let imageSettingsRequest = 0;
const imageExportPreferenceKey = "dvk-own-image-export-format";
const imageExportPreference = $("#img-export-format");
try {
  const preferred = localStorage.getItem(imageExportPreferenceKey);
  if (["ozon", "crop"].includes(preferred)) imageExportPreference.value = preferred;
} catch { /* без хранилища выбор действует до закрытия окна */ }
imageExportPreference.addEventListener("change", () => {
  try { localStorage.setItem(imageExportPreferenceKey, imageExportPreference.value); } catch { /* выбор на этот сеанс */ }
  const fileFormat = $("#sh-card [data-sh-own-export]");
  if (fileFormat && !fileFormat.hasAttribute("data-export-override")) {
    fileFormat.value = imageExportPreference.value;
    shOwnPreview(fileFormat.closest("figure"));
  }
});
function imageGatewayHost(address) {
  try { return new URL(address).host; } catch { return ""; }
}
function hasImageKeyFor(address) {
  const host = imageGatewayHost(address);
  return savedImageSettings.hasKey && !!host && host === imageGatewayHost(savedImageSettings.url);
}
function missingImageKey(address) {
  switch (imageGatewayHost(address)) {
    case "openrouter.ai": return "Введите API-ключ OpenRouter. Для генерации через MPStats используйте ИИ Студию MPStats.";
    case "ai-gateway.vercel.sh": return "Введите API-ключ Vercel AI Gateway. Для генерации через MPStats используйте ИИ Студию MPStats.";
    default: return "Введите API-ключ выбранного шлюза изображений.";
  }
}
function syncImagePreset() {
  const url = $("#img-url").value.trim().replace(/\/+$/, "");
  const host = imageGatewayHost(url);
  if (host !== imageGateway) {
    $("#img-key").value = "";
    maskKey("img-key");
    imageGateway = host;
  }
  const model = $("#img-name").value.trim();
  const preset = $("#img-preset");
  const option = Array.from(preset.options).find(({ dataset }) => dataset.url === url && dataset.model === model);
  preset.value = option?.value || "";
  $("#img-key-saved").hidden = !hasImageKeyFor(url);
  $("#img-key").placeholder = hasImageKeyFor(url) ? "Пусто - оставить прежний ключ" : "Введите ключ шлюза";
  const note = $("#img-note");
  if (note.dataset.missingKey === "true") note.textContent = url && model && !hasImageKeyFor(url)
    ? missingImageKey(url) : "";
}
$("#img-preset").addEventListener("change", ({ target }) => {
  const { url, model } = target.selectedOptions[0]?.dataset || {};
  if (!url) {
    $("#img-url").focus();
    return;
  }
  $("#img-url").value = url;
  $("#img-name").value = model;
  syncImagePreset();
});
$("#img-url").addEventListener("input", syncImagePreset);
$("#img-name").addEventListener("input", syncImagePreset);
async function loadImageSettings({ form = true } = {}) {
  if (!native()?.ImageSettings) { if (form) $("#img-model").hidden = true; return; }
  const request = ++imageSettingsRequest;
  shImg.asked = true;
  let v;
  try {
    v = await native().ImageSettings();
  } catch (err) {
    if (form && request === imageSettingsRequest) showModelResult("img",false,"Не удалось загрузить настройки изображений. Откройте раздел повторно.");
    return;
  }
  if (request !== imageSettingsRequest) return;
  shImg.on = !!(v.url && v.model && v.hasKey);
  shImg.model = v.model || "";
  if (!form) return;
  $("#img-url").value = v.url || ""; $("#img-name").value = v.model || ""; $("#img-key").value = "";
  const note = $("#img-note");
  note.dataset.missingKey = String(!!(v.url && v.model && !v.hasKey));
  note.textContent = note.dataset.missingKey === "true" ? missingImageKey(v.url) : "";
  maskKey("img-key");
  savedImageSettings = v;
  syncImagePreset();
  clearModelResult("img");
  updateModelActions();
  $("#acc-v-image").textContent = shImg.on ? shImg.model.replace(/^[^/]+\//, "") : "Не подключена";
}

function refreshOwnImageCard() {
  if (sh.v && !$("#mk-shop").hidden && !$("#markets-view").hidden) shCard();
}
let modelWriting = false;
const checkSerial = { chat: 0, img: 0 };
const modelField = (k, part) => $("#" + k + "-" + part);
function modelChanges() {
  const s = chatState.settings || {};
  const chat = $("#chat-key").value.trim() || ["url","name","mode","ctx-win","max-output"].some(part => {
    const value = modelField("chat",part).value.trim();
    if (part === "ctx-win") return Number(value) !== (s.contextWindow || 0);
    if (part === "max-output") return Number(value) !== (s.maxOutputTokens || 0);
    return value !== (s[part === "name" ? "model" : part] || "");
  });
  const img = !$("#img-model").hidden && ($("#img-key").value.trim() ||
    $("#img-url").value.trim() !== (savedImageSettings.url || "") || $("#img-name").value.trim() !== (savedImageSettings.model || ""));
  return { chat: !!chat, img: !!img };
}
function updateModelActions() {
  const dirty = modelChanges();
  for (const field of document.querySelectorAll("#chat-model .acc-b input:not([type=hidden]), #chat-model .acc-b select")) {
    if (/^(chat-(url|name|mode|ctx-win|max-output|key)|img-(preset|url|name|key))$/.test(field.id)) field.disabled = modelWriting;
  }
  const pending = [dirty.chat && "чат", dirty.img && "изображения"].filter(Boolean);
  $("#chat-settings-save").disabled = modelWriting || !pending.length;
  $("#model-changes").textContent = modelWriting ? "Сохраняю…" : pending.length ? "Есть изменения · " + pending.join(" и ") : "Нет изменений в моделях";
  $("#search-mode-note").textContent = ({
    context: "DVK найдет фрагменты и приложит их к вопросу. Подходит для моделей без инструментов.",
    tools: "Модель сама запросит нужные файлы. Используйте этот режим, если она поддерживает вызов инструментов.",
  })[$("#chat-mode").value] || "DVK выберет способ поиска по имени модели. Если не уверены, оставьте этот вариант.";
  const s = chatState.settings || {};
  $("#chat-key-saved").hidden = !s.hasKey || $("#chat-url").value.trim() !== s.url;
  $("#chat-key").placeholder = !$("#chat-key-saved").hidden ? "Пусто - оставить прежний ключ" : s.local ? "Для локальной модели ключ не обязателен" : "Введите ключ провайдера";
  $("#chat-off").hidden = !s.hasKey;
  $("#img-off").hidden = !savedImageSettings.url || !savedImageSettings.model;
  for (const k of ["chat","img"]) {
    modelField(k,"off").disabled = modelWriting || dirty[k];
    modelField(k,"check").disabled = modelWriting || modelField(k,"check").getAttribute("aria-busy") === "true";
  }
}
function clearModelResult(k) {
  ++checkSerial[k];
  modelField(k,"result").hidden = true;
  const b = modelField(k,"check");
  b.textContent = "Проверить подключение";
  b.removeAttribute("aria-busy");
  b.disabled = modelWriting;
}
function showModelResult(k, ok, text) {
  const box = modelField(k,"result");
  box.hidden = ok;
  box.querySelector("span").textContent = ok ? "" : text;
  box.dataset.state = ok ? "ok" : "error";
  toast(k === "chat" ? "Модель чата" : "Модель изображений", " · " + text, null, ok ? "info" : "bad");
}
async function checkModelDraft(k) {
  const b = modelField(k,"check");
  if (b.disabled) return;
  const ticket = ++checkSerial[k];
  b.disabled = true;
  b.setAttribute("aria-busy","true");
  b.textContent = "Проверяю…";
  modelField(k,"result").hidden = true;
  try {
    const result = await native().CheckModelConnection(k, ...["url","name","key"].map(part => modelField(k,part).value.trim()));
    if (ticket === checkSerial[k]) showModelResult(k,result.ok,result.note);
  } catch {
    if (ticket === checkSerial[k]) showModelResult(k,false,"Проверка недоступна. Откройте DVK Desktop и повторите попытку.");
  } finally {
    if (ticket === checkSerial[k]) {
      b.removeAttribute("aria-busy");
      b.textContent = "Проверить подключение";
      b.disabled = modelWriting;
    }
  }
}
function confirmModelOff(k) {
  if (modelWriting || modelChanges()[k] || $("#model-confirm")) return;
  const chat = k === "chat";
  const saved = chat ? chatState.settings : savedImageSettings;
  const dialog = document.createElement("dialog");
  dialog.className = "more-card chat-note-dialog";
  dialog.id = "model-confirm";
  dialog.dataset.escOwn = "";
  dialog.setAttribute("aria-labelledby","model-confirm-title");
  dialog.innerHTML = '<h2 id="model-confirm-title"></h2><b></b><p></p><div class="chat-note-actions"><button class="btn" type="button" autofocus data-tip="Отмена" data-tip-b="Вернуться к настройкам модели, не удаляя ключ.">Отмена</button><button type="button" class="btn danger" data-tip="Отключить модель" data-tip-b="Удалить ключ модели из системного хранилища этого компьютера. Для повторного подключения потребуется ключ провайдера.">Отключить</button></div>';
  dialog.querySelector("h2").textContent = chat ? "Отключить ключ чата?" : "Отключить модель изображений?";
  dialog.querySelector("b").textContent = saved.model;
  dialog.querySelector("p").textContent = (chat
    ? "История и настройки чата сохранятся. Облачный чат и голосовые функции, использующие этот ключ, перестанут работать до повторного подключения. "
    : "Ранее сохраненные изображения останутся на компьютере. Настройки чата не изменятся. ") +
    "DVK удалит ключ из хранилища этого компьютера. У провайдера он останется действующим.";
  dialog.onclose = () => dialog.remove();
  dialog.querySelector("button").onclick = () => dialog.close();
  dialog.querySelector(".danger").onclick = async () => {
    if (modelWriting) return;
    dialog.close();
    clearModelResult(k);
    modelWriting = true;
    updateModelActions();
    try {
      if (chat) {
        await native().DisconnectChatKey(saved.url,saved.model);
        await loadChatSettings();
      } else {
        await native().SetImageSettings("", "", "");
        await loadImageSettings();
        refreshOwnImageCard();
      }
      toast("Отключено", chat ? " · ключ чата" : " · модель изображений");
    } catch {
      showModelResult(k,false,"Не удалось отключить модель. Проверьте доступ к хранилищу ключей.");
    } finally {
      modelWriting = false;
      updateModelActions();
    }
  };
  document.body.append(dialog);
  dialog.showModal();
}
for (const k of ["chat","img"]) {
  modelField(k,"check").onclick = () => checkModelDraft(k);
  modelField(k,"off").onclick = () => confirmModelOff(k);
  modelField(k,"result").querySelector("button").onclick = () => {
    modelField(k,"result").hidden = true;
    modelField(k,"check").focus();
  };
}
function modelInput(e) {
  const match = /^(chat|img)-(url|name|key|mode|ctx-win|max-output|preset)$/.exec(e.target.id);
  if (!match) return;
  if (e.target.id === "chat-url") {
    const host = imageGatewayHost(e.target.value.trim());
    if (host !== chatGateway) {
      $("#chat-key").value = "";
      maskKey("chat-key");
      chatGateway = host;
    }
  }
  clearModelResult(match[1]);
  $("#chat-model-note").textContent = "";
  updateModelActions();
}
$("#chat-model").addEventListener("input",modelInput);
$("#chat-model").addEventListener("change",modelInput);
// --- Портрет «Что DVK помнит обо мне» (#479, прототип 06.11, везде A) -------------
// Окно хранит портрет в папке человека; новое из чатов ждет одобрения; каждое
// изменение — подсказкой, где можно — с «Вернуть».
const memOn = (p) => !!(p && (p.dir || p.server));
const memServers = () => state.known.filter((s) => s.kind === "server");
const approvedFacts = () => ((memState.p && memState.p.facts) || []).filter((f) => !f.pending);
const pendingFacts = () => ((memState.p && memState.p.facts) || []).filter((f) => f.pending);
async function loadPortrait() {
  try { return await loadPortraitOnly(); } finally { renderChatNote(); } // подпись под чатом знает, ведется ли портрет
}
async function loadPortraitOnly() {
  if (!native() || !native().Portrait) return;
  if (native().Sources) state.known = ((await native().Sources().catch(() => null)) || { sources: state.known }).sources || [];
  memState.err = "";
  try { memState.p = await native().Portrait(); } catch (e) { memState.p = null; memState.err = errText(e); }
  renderMemSettings();
  renderAccValues();
}
// renderMemSettings — где лежит портрет: папка на этом Маке или kb-сервер из
// «Источников» (тем же токеном); выбранный сервер главнее папки.
function renderMemSettings() {
  const s = chatState.settings || {};
  const dir = s.memoryDir || "", srv = s.memoryServer || "";
  const where = memState.where || (srv ? "server" : "local");
  $("#mem-where").querySelectorAll("[data-mem-where]").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.memWhere === where)));
  $("#mem-local").hidden = where !== "local";
  $("#mem-servers").hidden = where !== "server";
  $("#mem-dir").textContent = dir ? tilde(dir) + "/portrait.json" : "папка не выбрана";
  $("#mem-pick").textContent = dir ? "Другая папка…" : "Выбрать папку…";
  const servers = memServers();
  $("#mem-servers").innerHTML = servers.map((x) => `<button type="button" class="btn" data-mem-server="${esc(x.id)}" data-tip="Сервер портрета" data-tip-b="Сохранить выбор сервера. Портрет будет общим для устройств с этим подключением." aria-pressed="${x.id === srv}">${esc(label(x))}</button>`).join("");
  const gone = srv && !servers.some((x) => x.id === srv);
  $("#mem-dir-note").textContent = memState.err || (where === "server"
    ? !servers.length ? "kb-серверов в «Источниках» нет — добавьте свой, и портрет будет на нем."
      : gone ? "kb-сервера портрета больше нет в «Источниках» — выберите другой."
      : srv ? "Рядом с Вашей базой, вход Вашим токеном. На любом устройстве с этим подключением портрет один и тот же."
      : "Выберите kb-сервер — портрет переедет туда не сам: факты из папки останутся в ней."
    : dir ? "Файл с правами 0600: читать его может только Ваш пользователь macOS. Папка в iCloud Drive — и портрет будет на всех Ваших Маках."
      : "Выберите папку — и DVK начнет помнить о Вас. Пока папки нет, портрет не ведется.");
  $("#mem-privacy").textContent = s.local
    ? "Модель на этом Маке: портрет никуда не уходит."
    : "С облачной моделью одобренный портрет уходит ее провайдеру в каждом чате, вместе с вопросом. Разбор ответов отправляет туда же вопрос, ответ и портрет.";
  $("#mem-suggest").checked = !s.memoryQuiet;
  $("#mem-extract").checked = !s.memoryOff;
  for (const id of ["#mem-suggest", "#mem-extract"]) $(id).disabled = !(dir || srv);
  renderMemCard();
}
$("#mem-where").addEventListener("click", (e) => {
  const b = e.target.closest("[data-mem-where]");
  if (!b) return;
  memState.where = b.dataset.memWhere;
  const s = chatState.settings || {};
  if (memState.where === "local" && s.memoryServer) {
    memState.where = "";
    return void saveChatPart({ memoryServer: "" }, "Портрет", s.memoryDir ? " · в папке " + tilde(s.memoryDir) : " · на этом Маке, выберите папку").then(loadPortrait);
  }
  renderMemSettings();
});
$("#mem-servers").addEventListener("click", (e) => {
  const b = e.target.closest("[data-mem-server]");
  if (!b) return;
  memState.where = "";
  saveChatPart({ memoryServer: b.dataset.memServer }, "Портрет", " · на kb-сервере «" + b.textContent + "»").then(loadPortrait);
});
// renderMemCard — карточка как в english-hub: последний факт, разделы, новое.
function renderMemCard() {
  const el = $("#mem-card"), p = memState.p;
  el.hidden = !memOn(p);
  if (el.hidden) return;
  const facts = approvedFacts(), queue = pendingFacts(), last = facts[facts.length - 1];
  const bySec = p.sections.map((sec) => ({ ...sec, n: facts.filter((f) => f.section === sec.id).length })).filter((x) => x.n);
  el.innerHTML = `<p class="lbl" data-tip="Память чата" data-tip-b="Здесь видны одобренные факты. Откройте портрет, чтобы исправить или удалить их.">Что DVK помнит обо мне <b>${facts.length}</b></p>
    <p class="last">${last ? esc(last.text) : "Пока ничего"}</p>
    ${bySec.length ? `<div class="mem-acts">${bySec.map((x) => `<button type="button" class="mem-soft" data-mem-open${mkTip(x.title, "Открыть портрет со всеми разделами для просмотра и правки фактов.")}>${esc(x.title)} ${x.n}</button>`).join("")}</div>` : ""}
    ${queue.length ? `<p class="new"><b>новое:</b> ${esc(queue[0].text)}${queue.length > 1 ? ` и еще ${queue.length - 1}` : ""}</p>` : ""}
    <button type="button" class="mem-go" data-mem-open data-tip="Открыть портрет" data-tip-b="Проверить новые факты, изменить или удалить сохраненные.">◎ Погрузиться →</button>`;
}
// renderPortrait — экран портрета: «Ждут одобрения», ниже разделы с правкой в строке.
function renderPortrait() {
  const p = memState.p;
  if (!memOn(p)) {
    $("#mem-queue").innerHTML = `<p class="muted">Не выбрано, где лежит портрет: «Чат и модель → 05 Что DVK помнит обо мне».</p>`;
    $("#mem-facts").innerHTML = "";
    return;
  }
  const queue = pendingFacts(), facts = approvedFacts();
  $("#mem-queue").innerHTML = queue.length
    ? `<p class="label-sm mem-q-head" data-tip="Новые факты" data-tip-b="Проверьте предложения из чатов. В портрет попадут только одобренные факты.">Ждут одобрения · ${queue.length}</p>` + queue.map((f) => `<div class="mem-q">
        <div><span class="t" data-mem-qtext="${esc(f.id)}" data-tip="Предложенный факт" data-tip-b="Нажмите «Изменить», чтобы уточнить текст до сохранения в портрете."${memState.qedit === f.id ? ' contenteditable="true"' : ""} spellcheck="false">${esc(f.text)}</span><span class="mem-meta">${esc(f.title)} · ${esc(f.source)}</span></div>
        <div class="mem-acts"><button type="button" class="btn primary" data-mem-ok="${esc(f.id)}" data-tip="Запомнить" data-tip-b="Добавить этот факт в портрет, чтобы учитывать его в следующих беседах.">Запомнить</button><button type="button" class="btn" data-mem-qedit="${esc(f.id)}" data-tip="Изменить факт" data-tip-b="Исправьте текст и нажмите Enter, чтобы запомнить новую формулировку.">Изменить</button><button type="button" class="btn" data-mem-no="${esc(f.id)}" data-tip="Отклонить" data-tip-b="Убрать предложение из очереди без добавления в портрет.">Не запоминать</button></div></div>`).join("")
    : `<p class="muted">Новых фактов нет. Все, что DVK узнает из чатов, сначала появится здесь.</p>`;
  $("#mem-facts").innerHTML = p.sections.map((sec) => `<div class="mem-sec"><h4${mkTip(sec.title, "Факты из этого раздела помогают модели учитывать ваши предпочтения в ответах.")}>${esc(sec.title)}</h4>
    ${facts.filter((f) => f.section === sec.id).map((f) => `<div class="mem-fact"><div><span class="t" contenteditable="true" spellcheck="false" data-mem-edit="${esc(f.id)}" data-tip="Изменить факт" data-tip-b="Enter или выход из строки сохраняет правки. Если стереть весь текст, DVK забудет факт.">${esc(f.text)}</span><span class="mem-meta">${esc(f.source)}</span></div>
      <button type="button" class="mem-x" data-mem-del="${esc(f.id)}" aria-label="Забыть: ${esc(f.text)}" data-tip="Забыть" data-tip-b="Удалить факт из портрета. Его можно вернуть из уведомления.">✕</button></div>`).join("") || '<p class="muted">Пусто</p>'}
    <form class="mem-add add" data-mem-add="${esc(sec.id)}"><input aria-label="Добавить в «${esc(sec.title)}»" data-tip="Новый факт" data-tip-b="Напишите до 300 знаков и нажмите Enter, чтобы добавить факт в этот раздел портрета." placeholder="Добавить факт…" maxlength="300" autocomplete="off"><button class="btn"${mkTip("Добавить факт", "Сохранить введенный текст в разделе «" + sec.title + "».")}>+</button></form></div>`).join("");
  if (memState.qedit) {
    const t = document.querySelector(`[data-mem-qtext="${CSS.escape(memState.qedit)}"]`);
    if (t) { t.focus(); getSelection().selectAllChildren(t); getSelection().collapseToEnd(); }
  }
  dropStaleTip();
}
// factById ищет и в предложенном в чате: портрет страницы мог еще не перечитаться.
const factById = (id) => [...((memState.p && memState.p.facts) || []), ...((chatState.memNew && chatState.memNew.facts) || [])].find((f) => f.id === id);
// memDo runs one portrait change, then reloads the portrait everywhere it is shown.
async function memDo(fn, head, rest, undo, tone) {
  try { await fn(); } catch (e) { toast("Портрет не изменен", " · " + errText(e), null, "del"); await loadPortrait(); renderPortrait(); renderChat(); return false; }
  await loadPortrait();
  if (panel.dataset.view === "memory") renderPortrait();
  renderChat();
  if (head) toast(head, rest, undo, tone);
  return true;
}
function memForget(id) {
  const f = factById(id);
  if (!f) return;
  return memDo(() => native().PortraitRemove(id), "Забыто", ` · «${f.text}»`, () => memDo(() => native().PortraitRestore(f), "Вернул", " · «" + f.text + "»"), "del");
}
function memApprove(id, text) {
  const f = factById(id) || { title: "портрет" };
  memState.qedit = "";
  if (chatState.memNew) chatState.memNew.facts = chatState.memNew.facts.filter((x) => x.id !== id);
  // Decide, а не Approve: решенный уже телефоном факт окно не перепишет (повторное ревью #655).
  return memDo(() => native().PortraitDecide(id, true, text || ""), "Запомнено", ` · в «${f.title}»`, () => memDo(() => native().PortraitRemove(id), "Вернул", " · не запоминаю"));
}
function memReject(id) {
  if (chatState.memNew) chatState.memNew.facts = chatState.memNew.facts.filter((x) => x.id !== id);
  memState.qedit = "";
  return memDo(() => native().PortraitDecide(id, false, ""), "Не запоминаю", " · и в портрет не кладу", null, "off");
}
$("#mem-pick").addEventListener("click", async () => {
  if (!native() || !native().PickPortraitDir) return;
  let dir;
  try { dir = await native().PickPortraitDir(); } catch (e) { $("#mem-dir-note").textContent = errText(e); return; }
  if (!dir) return;
  await saveChatPart({ memoryDir: dir, memoryServer: "" }, "Папка портрета", " · " + tilde(dir));
  await loadPortrait();
});
$("#mem-suggest").addEventListener("change", (e) => saveChatPart({ memoryQuiet: !e.target.checked }, "Память", e.target.checked ? " · предлагаю запомнить в чате" : " · новое ждет только в портрете"));
$("#mem-extract").addEventListener("change", (e) => saveChatPart({ memoryOff: !e.target.checked }, "Память", e.target.checked ? " · разбираю ответы на новое о Вас" : " · ответы не разбираю"));
$("#mem-card").addEventListener("click", (e) => { if (e.target.closest("[data-mem-open]")) openSettings("memory"); });
$("#mem-back").addEventListener("click", () => openSettings("chat"));
$("#memory").addEventListener("click", (e) => {
  const d = e.target.closest("[data-mem-del]");
  if (d) return void memForget(d.dataset.memDel);
  const ok = e.target.closest("[data-mem-ok]");
  if (ok) {
    const t = document.querySelector(`[data-mem-qtext="${CSS.escape(ok.dataset.memOk)}"]`);
    return void memApprove(ok.dataset.memOk, t ? t.textContent.trim() : "");
  }
  const no = e.target.closest("[data-mem-no]");
  if (no) return void memReject(no.dataset.memNo);
  const qe = e.target.closest("[data-mem-qedit]");
  if (qe) { memState.qedit = qe.dataset.memQedit; renderPortrait(); }
});
$("#memory").addEventListener("submit", (e) => {
  const f = e.target.closest("[data-mem-add]");
  if (!f) return;
  e.preventDefault();
  const inp = f.querySelector("input"), text = inp.value.trim(), sec = f.dataset.memAdd;
  if (!text) return;
  memDo(() => native().PortraitAdd(sec, text), "Добавлено", ` · «${text}»`).then((ok) => {
    if (!ok) return;
    const again = document.querySelector(`[data-mem-add="${CSS.escape(sec)}"] input`);
    if (again) again.focus();
  });
});
// Правка в строке сохраняется, когда строка теряет фокус; пусто — забыть.
$("#memory").addEventListener("focusout", (e) => {
  const t = e.target.closest("[data-mem-edit]");
  if (!t) return;
  const f = factById(t.dataset.memEdit), text = t.textContent.trim();
  if (!f || text === f.text) return;
  if (!text) return void memForget(f.id);
  const old = f.text;
  memDo(() => native().PortraitEdit(f.id, text), "Исправлено", ` · «${text}»`, () => memDo(() => native().PortraitEdit(f.id, old), "Вернул", " · как было"));
});
$("#memory").addEventListener("keydown", (e) => {
  if (e.key === "Enter" && e.target.closest("[data-mem-edit]")) { e.preventDefault(); e.target.blur(); }
  const q = e.key === "Enter" && e.target.closest("[data-mem-qtext]");
  if (q) { e.preventDefault(); const b = document.querySelector(`[data-mem-ok="${CSS.escape(q.dataset.memQtext)}"]`); if (b) b.click(); }
});
// Новое из разбора ответа (portrait:new): в портрет уже легло «ждет
// одобрения»; если человек не выключил — спросить прямо в ленте этого чата.
// Новое на одобрение приходит со своим чатом (portrait:new {chat, facts}):
// карточка «Запомнить?» встает в тот чат, где факт найден, даже если человек
// уже открыл другой или чат был новым и id получил во время ответа.
function memOffer(chat, facts) {
  const n = chatState.memNew && chatState.memNew.chat === chat ? chatState.memNew : { chat, facts: [], edit: "" };
  n.facts = [...n.facts, ...facts.filter((f) => !n.facts.some((x) => x.id === f.id))];
  chatState.memNew = n;
}
// Решено на телефоне (#647): та же карточка в окне снимается, портрет — свежий.
if (window.runtime) window.runtime.EventsOn("portrait:decided", (ev) => {
  const n = chatState.memNew;
  if (n && ev) {
    n.facts = n.facts.filter((f) => f.id !== ev.id);
    if (!n.facts.length) chatState.memNew = null;
  }
  if (ev && !undoFn) toast(ev.yes ? "Запомнено" : "Не запоминаю", " · решено на телефоне", null, "info");
  loadPortrait().then(() => { if (!chatState.busy) renderChat(); });
});
if (window.runtime) window.runtime.EventsOn("portrait:new", (ev) => {
  if (!(chatState.settings || {}).memoryQuiet && ev && ev.facts && ev.facts.length) memOffer(ev.chat, ev.facts);
  loadPortrait().then(() => { if (!chatState.busy) renderChat(); });
});
// Новая итерация из чата (#548): модель только предлагает (versions:proposal), файл
// появляется после «Сохранить новой версией». Описание и «что нового» человек
// правит здесь же; прежние версии не меняются.
function verOffersInChat() {
  return chatState.verOffers.filter((o) => !o.chatId || o.chatId === chatState.id).map((o) => `<div class="ver-offer" data-vo="${esc(o.id)}">
    <span class="muted">Сохранить как новую версию «${esc(o.family)}»? Файл <b>${esc(o.file)}</b> ляжет в ${esc(o.folder)}; прежние версии не меняются.</span>
    <details class="ver-offer-text" open><summary class="muted">Текст новой версии, ${(o.size || 0).toLocaleString("ru-RU")} знаков: это будет записано в файл</summary><pre>${esc(o.preview || "")}</pre></details>
    <label class="muted">Описание файла<input data-vo-desc maxlength="300" value="${esc(o.description || "")}"></label>
    <label class="muted">Что нового<input data-vo-note maxlength="300" value="${esc(o.note || "")}"></label>
    <div class="mem-acts"><button type="button" class="btn primary" data-vo-save>Сохранить новой версией</button><button type="button" class="btn" data-vo-drop>Отклонить</button></div>
  </div>`).join("");
}
function verOfferGone(id) { chatState.verOffers = chatState.verOffers.filter((o) => o.id !== id); renderChat(); }
if (window.runtime) window.runtime.EventsOn("versions:proposal", (o) => {
  if (!o || chatState.verOffers.some((x) => x.id === o.id)) return;
  chatState.verOffers.push(o);
  if (!chatState.busy) renderChat();
});
native()?.VersionProposals?.().then((list) => { if (list && list.length) { chatState.verOffers = list; if (!chatState.busy) renderChat(); } }).catch(() => {});
$("#chat-log").addEventListener("input", (e) => {
  const card = e.target.closest("[data-vo]");
  const o = card && chatState.verOffers.find((x) => x.id === card.dataset.vo);
  if (!o) return;
  if (e.target.matches("[data-vo-desc]")) o.description = e.target.value;
  if (e.target.matches("[data-vo-note]")) o.note = e.target.value;
});
$("#chat-log").addEventListener("click", async (e) => {
  const card = e.target.closest("[data-vo]");
  if (!card) return;
  const id = card.dataset.vo, o = chatState.verOffers.find((x) => x.id === id);
  if (e.target.closest("[data-vo-drop]")) { try { await native().DropVersionProposal(id); } catch { /* предложение и так не сохранится */ } verOfferGone(id); return; }
  const save = e.target.closest("[data-vo-save]");
  if (!save || !o || save.disabled) return;
  save.disabled = true; // двойной щелчок не создает второй файл
  try {
    const res = await native().SaveVersionProposal(id, o.description || "", o.note || "");
    // Файл создан: карточка уходит, даже если после записи что-то не удалось (тогда это предупреждение).
    toast(res.warning ? "Версия сохранена, но…" : "Версия сохранена", res.warning ? `${res.path}\n${res.warning}` : res.path);
    verOfferGone(id);
    if (state.tab === "artifacts") loadArtifacts(true);
  } catch (err) { save.disabled = false; toast("Версия не сохранена", errText(err), null, "bad"); }
});
// memInChat — карточки после ответа: «запомнить?» и «портрет не поместился».
function memInChat() {
  let h = "";
  const n = chatState.memNew;
  if (n && n.chat === chatState.id) h += n.facts.map((f) => `<div class="mem-sugg">
    <span class="muted">Запомнить о Вас? Раздел «${esc(f.title)}»</span>
    <span class="t" data-sugg-text="${esc(f.id)}"${n.edit === f.id ? ' contenteditable="true"' : ""} spellcheck="false">${esc(f.text)}</span>
    <div class="mem-acts">${n.edit === f.id
      ? `<button type="button" class="btn primary" data-sugg-yes="${esc(f.id)}">Сохранить и запомнить</button><button type="button" class="btn" data-sugg-cancel>Отмена</button>`
      : `<button type="button" class="btn primary" data-sugg-yes="${esc(f.id)}">Да</button><button type="button" class="btn" data-sugg-no="${esc(f.id)}">Нет</button><button type="button" class="btn" data-sugg-edit="${esc(f.id)}">Изменить</button>`}</div></div>`).join("");
  const o = chatState.over;
  if (o && o.chat === chatState.id) {
    h += `<div class="mem-over"><b>Портрет ${o.size.toLocaleString("ru-RU")} знаков, а в начало чата у этой модели влезает ${o.budget.toLocaleString("ru-RU")}. ${o.start ? "Решите до вопроса — иначе ответ пойдет без портрета." : "В этот ответ он не пошел."}</b>`;
    if (o.props) {
      // Размер считает окно — тем же текстом, что уйдет в чат, с разделами и знаками.
      const text = o.props.proposals.map((x) => `${x.title}: ${x.text}`).join("\n"), size = o.props.size;
      h += `<p class="label-sm">Предложение: ${o.size.toLocaleString("ru-RU")} → ${size.toLocaleString("ru-RU")} знаков${size > o.budget ? " — все еще не влезает, лишнее лучше удалить в портрете" : ""}</p>
        <textarea readonly aria-label="Сжатый портрет">${esc(text)}</textarea>
        <div class="mem-acts"><button type="button" class="btn primary" data-over="apply">Принять сжатие</button><button type="button" class="btn" data-over="close">Не сейчас</button></div>
        <p class="muted">Каждый раздел станет короче. Сжатые факты заменятся предложением; одобренное после «Сжать» и ждущее одобрения останутся.</p>`;
    } else {
      h += `<div class="mem-acts"><button type="button" class="btn primary" data-over="compress"${o.busy ? " disabled" : ""}>${o.busy ? "Сжимаю…" : "Сжать портрет"}</button><button type="button" class="btn" data-over="relevant">Только нужное в этот чат</button><button type="button" class="btn" data-over="full">Целиком все равно</button></div>
        <p class="muted">«Только нужное» — кто Вы, предпочтения и факты по словам вопроса. «Целиком» — модель раньше забудет начало разговора.</p>`;
    }
    h += `</div>`;
  }
  return h;
}
$("#chat-log").addEventListener("click", async (e) => {
  const n = chatState.memNew;
  const yes = e.target.closest("[data-sugg-yes]");
  if (yes && n) {
    const t = document.querySelector(`[data-sugg-text="${CSS.escape(yes.dataset.suggYes)}"]`);
    n.edit = "";
    return void memApprove(yes.dataset.suggYes, t ? t.textContent.trim() : "");
  }
  const no = e.target.closest("[data-sugg-no]");
  if (no) return void memReject(no.dataset.suggNo);
  const ed = e.target.closest("[data-sugg-edit]");
  if (ed && n) {
    n.edit = ed.dataset.suggEdit;
    renderChat();
    const t = document.querySelector(`[data-sugg-text="${CSS.escape(n.edit)}"]`);
    if (t) { t.focus(); getSelection().selectAllChildren(t); getSelection().collapseToEnd(); }
    return;
  }
  if (e.target.closest("[data-sugg-cancel]") && n) { n.edit = ""; return void renderChat(); }
  const ov = e.target.closest("[data-over]"), o = chatState.over;
  if (!ov || !o) return;
  const act = ov.dataset.over;
  if (act === "relevant" || act === "full") {
    chatState.portraitMode[o.chat] = act;
    chatState.over = null;
    renderChat();
    return void toast("Портрет", act === "full" ? " · целиком в этот чат, со следующего вопроса" : " · только нужное в этот чат, со следующего вопроса", () => { delete chatState.portraitMode[o.chat]; refreshChatCost(); }, "info");
  }
  if (act === "close") { o.props = null; return void renderChat(); }
  if (act === "compress") {
    o.busy = true; renderChat();
    try { o.props = await native().PortraitCompress(); } catch (err) { toast("Не сжато", " · " + errText(err), null, "del"); }
    o.busy = false; renderChat();
    return;
  }
  if (act === "apply" && o.props) {
    const props = o.props;
    const n = props.proposals.length;
    if (await memDo(() => native().PortraitApplyCompressed(props), "Портрет сжат", ` · ${n} ${plural(n, "факт", "факта", "фактов")} вместо ${props.basis.length}`, null)) {
      chatState.over = null;
      renderChat();
    }
  }
});
$("#chat-log").addEventListener("keydown", (e) => {
  if (e.key === "Enter" && e.target.closest("[data-sugg-text]")) { e.preventDefault(); const b = document.querySelector(`[data-sugg-yes="${CSS.escape(e.target.dataset.suggText)}"]`); if (b) b.click(); }
});

// Колонки чата: видимость (значок в шапке) и ширина (край тянется) —
// удобство одного Мака, в localStorage. Ширина прилипает к SNAP в пределах
// 14 px; двойной щелчок по краю — обычная ширина.
const CHAT_PANES = {
  l: { selector: "#chat-side", def: 248, min: 180, max: 440, snap: [200, 248, 320, 400] },
  r: { selector: "#chat-docs-pane", def: 280, min: 220, max: 520, snap: [240, 280, 360, 480] },
};
const chatPanes = (() => { try { return JSON.parse(localStorage.getItem("chat-panes") || "{}"); } catch { return {}; } })();
const saveChatPanes = () => { try { localStorage.setItem("chat-panes", JSON.stringify(chatPanes)); } catch { /* только на сеанс */ } };
function applyChatPanes() {
  const view = $("#chat-view");
  view.dataset.panePriority = chatPanes.widthPriority || "";
  for (const [side, pane] of Object.entries(CHAT_PANES)) {
    const p = chatPanes[side] || {};
    const hidden = Boolean(p.hidden);
    $(pane.selector).inert = hidden;
    view.classList.toggle("hide-" + side, hidden);
    view.style.setProperty("--chat-" + side, (p.w || pane.def) + "px");
    view.style.setProperty("--chat-" + side + "-min", pane.min + "px");
    $("#chat-pane-" + side).setAttribute("aria-pressed", String(!hidden));
  }
}
function setChatPaneWidth(side, width) {
  chatPanes[side] = { ...(chatPanes[side] || {}), w: width };
  chatPanes.widthPriority = side;
  const view = $("#chat-view");
  view.dataset.panePriority = side;
  view.style.setProperty("--chat-" + side, width + "px");
}
function toggleChatPane(side) {
  chatPanes[side] = { ...(chatPanes[side] || {}), hidden: !(chatPanes[side] || {}).hidden };
  saveChatPanes();
  applyChatPanes();
}
document.querySelectorAll("#chat-view [data-pane]").forEach((b) => b.addEventListener("click", () => toggleChatPane(b.dataset.pane)));
document.addEventListener("keydown", (e) => {
  if ((e.metaKey || e.ctrlKey) && e.key === "\\" && !$("#chat-view").hidden) { e.preventDefault(); toggleChatPane("l"); }
});
function snapWidth(side, w) {
  const c = CHAT_PANES[side];
  w = Math.min(c.max, Math.max(c.min, Math.round(w)));
  const near = c.snap.find((x) => Math.abs(x - w) <= 14);
  return near ?? w;
}
document.querySelectorAll(".chat-grip").forEach((g) => {
  const side = g.dataset.side;
  g.addEventListener("pointerdown", (e) => {
    const view = $("#chat-view");
    if (!e.isPrimary || e.button !== 0 || view.classList.contains("dragging")) return;
    e.preventDefault();
    hideTip();
    const { pointerId, clientX: x0 } = e;
    g.setPointerCapture(pointerId);
    const w0 = $(CHAT_PANES[side].selector).getBoundingClientRect().width;
    const gesture = new AbortController();
    view.classList.add("dragging");
    g.classList.add("on");
    const move = (ev) => {
      if (ev.pointerId !== pointerId) return;
      const w = snapWidth(side, side === "l" ? w0 + ev.clientX - x0 : w0 - (ev.clientX - x0));
      setChatPaneWidth(side, w);
    };
    const finish = (ev) => {
      if (ev.pointerId !== pointerId) return;
      gesture.abort();
      view.classList.remove("dragging");
      g.classList.remove("on");
      saveChatPanes();
    };
    const options = { signal: gesture.signal };
    g.addEventListener("pointermove", move, options);
    g.addEventListener("pointerup", finish, options);
    g.addEventListener("pointercancel", finish, options);
    g.addEventListener("lostpointercapture", finish, options);
  });
  g.addEventListener("dblclick", () => {
    setChatPaneWidth(side, CHAT_PANES[side].def);
    saveChatPanes();
  });
  // Клавиатура: стрелки двигают край по SNAP.
  g.addEventListener("keydown", (e) => {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    e.preventDefault();
    const c = CHAT_PANES[side], cur = Math.round($(c.selector).getBoundingClientRect().width);
    const grow = (e.key === "ArrowRight") === (side === "l");
    const next = grow ? c.snap.find((x) => x > cur) ?? c.max : [...c.snap].reverse().find((x) => x < cur) ?? c.min;
    setChatPaneWidth(side, next);
    saveChatPanes();
  });
});
applyChatPanes();

// --- Тема окна --------------------------------------------------------------------
// Кнопка в шапке: как в системе → светлая → темная. Выбор — удобство этого
// Мака (localStorage); theme.js применяет его до первой отрисовки.
const THEMES = { system: "как в системе", light: "светлая", dark: "темная" };
function currentTheme() { return document.documentElement.dataset.theme || "system"; }
function paintThemeBtn() {
  const t = currentTheme();
  // У <svg> нет свойства hidden — только атрибут.
  document.querySelectorAll("[data-theme-icon]").forEach((svg) => svg.toggleAttribute("hidden", svg.dataset.themeIcon !== t));
  $("#theme-btn").dataset.tipB = THEMES[t] + " · нажмите, чтобы сменить";
}
$("#theme-btn").addEventListener("click", () => {
  const order = ["system", "light", "dark"];
  const next = order[(order.indexOf(currentTheme()) + 1) % order.length];
  setTheme(next);
  hideTip();
});
function setTheme(t) {
  if (t === "light" || t === "dark") document.documentElement.dataset.theme = t;
  else delete document.documentElement.dataset.theme;
  rememberTheme(t);
  paintThemeBtn();
}
// Тему переключили кнопкой витрины в рамке «Финансов»: окно берет ее себе,
// чтобы в одном окне не жили две темы.
window.addEventListener("storage", (e) => {
  // Только свои значения: чужая запись в ключ (не light/dark) не стирает выбор окна.
  if (e.key === FRAME_THEME_KEY && (e.newValue === "light" || e.newValue === "dark") && e.newValue !== currentTheme()) setTheme(e.newValue);
});
paintThemeBtn();

// --- Статистика (решение владельца 07.11) ----------------------------------------
// Пульт и Журнал на журнале вызовов модели. Правило переходов одно: день или
// назначение, модель, ошибки → Журнал с фильтром; сверху — откуда пришли.
const st = { screen: "pulse", days: 30, data: null, seq: 0, f: {}, open: null, from: null, hist: [], modes: { tokens: "area", share: "donut", feed: "bars", heat: "calls" }, feedSel: null, cal: null, calDay: null, money: null, calRequest: null };
const ST_MON = ["янв", "фев", "мар", "апр", "мая", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"];
const ST_COLORS = { answer: "--z-sp4", search: "--z-sp5", extract: "--z-sp1", compress: "--z-sp2", listen: "--z-src-teal", speak: "--z-src-violet", describe: "--z-sp3", forecast: "--z-sp6" };
const stCss = (v) => getComputedStyle(document.documentElement).getPropertyValue(v).trim();
const stNum = (n) => Math.round(n).toLocaleString("ru-RU");
const stTok = (n) => (n >= 1e6 ? (n / 1e6).toLocaleString("ru-RU", { maximumFractionDigits: 2 }) + " млн" : n >= 1e3 ? (n / 1e3).toLocaleString("ru-RU", { maximumFractionDigits: 1 }) + " тыс" : stNum(n));
const stDay = (iso) => { const [, m, d] = iso.split("-").map(Number); return d + " " + ST_MON[m - 1]; };
const stSec = (ms) => (ms / 1000).toLocaleString("ru-RU", { minimumFractionDigits: 1, maximumFractionDigits: 1 }) + " с";
const stSw = (c) => `<i class="st-sw" style="background:${stCss(c)}"></i>`;
const stNS = "http://www.w3.org/2000/svg";
const stEl = (tag, a = {}, p) => { const e = document.createElementNS(stNS, tag); for (const k in a) e.setAttribute(k, a[k]); if (p) p.appendChild(e); return e; };
const stReduce = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
let stTipEl = null;
function stTip(x, y, html) {
  if (!stTipEl) { stTipEl = document.createElement("div"); stTipEl.className = "st-tip"; document.body.appendChild(stTipEl); }
  stTipEl.innerHTML = html; stTipEl.hidden = false;
  const w = stTipEl.offsetWidth, h = stTipEl.offsetHeight;
  stTipEl.style.left = Math.max(8, x + 14 + w > innerWidth - 8 ? x - w - 14 : x + 14) + "px";
  stTipEl.style.top = Math.max(8, y + 14 + h > innerHeight - 8 ? y - h - 14 : y + 14) + "px";
}
const stTipHide = () => { if (stTipEl) stTipEl.hidden = true; };
const stRow = (c, n, v) => `<div class="r"><span>${stSw(c)}${esc(n)}</span><span>${v}</span></div>`;

function stResetPrices() {
  st.money = null;
  st.cal = null;
  st.calRequest = null;
}

let comparison;
async function openStats(fresh = true) {
  if (st.screen === "comparison") return stRender();
  if (fresh) {
    stResetPrices();
    if (st.f.journal) Object.assign(st, { f: {}, open: null, from: null, hist: [] });
  }
  $("#st-range").querySelectorAll("button").forEach((b) => b.setAttribute("aria-pressed", +b.dataset.d === st.days));
  await stLoad();
}
async function stLoad() {
  if (!native() || !native().Stats) { $("#st-body").innerHTML = `<div class="st-empty">Статистика работает в окне приложения.</div>`; return; }
  // Ответ на прежний период, пришедший позже нового, не рисуется: побеждает последний запрос.
  const seq = ++st.seq;
  let data;
  try { data = await native().Stats(st.days); }
  catch (e) { if (seq === st.seq) $("#st-body").innerHTML = `<div class="st-empty">Не прочитать журнал вызовов: ${esc(errText(e))}</div>`; return; }
  if (seq !== st.seq) return;
  st.data = data;
  stRender();
}
// stGo moves to a screen with a filter and says where from (why).
function stGo(screen, f, why) {
  st.hist.push({ screen: st.screen, f: st.f, open: st.open, from: st.from });
  Object.assign(st, { screen, f: f || {}, open: null, from: why || null });
  stRender();
}
$("#st-back").addEventListener("click", () => { const h = st.hist.pop(); if (h) { Object.assign(st, h); stRender(); } });
$("#st-reset").addEventListener("click", () => { Object.assign(st, { f: {}, open: null, from: null }); stRender(); });
document.querySelectorAll("#stats-view [data-st]").forEach((b) => b.addEventListener("click", () => { st.hist = []; Object.assign(st, { screen: b.dataset.st, f: {}, open: null, from: null }); stRender(); }));
$("#st-range").addEventListener("click", (e) => { const b = e.target.closest("[data-d]"); if (!b) return; st.days = +b.dataset.d; st.open = null; st.hist = []; if (st.f.day || st.f.from) Object.assign(st, { f: { ...st.f, day: undefined, from: undefined, to: undefined, journal: undefined, priceNote: undefined }, from: null }); openStats(false); }); // «Назад» не вернет строку, день и отрезок прежнего периода

const stChatTitle = (id) => st.data.chats?.[id] || st.money?.chats?.find((c) => c.id === id)?.title || "Удаленный чат";
function stDescribe() {
  const f = st.f, p = [];
  if (f.day) p.push(`день <b>${stDay(f.day)}</b>`);
  if (f.from) p.push(`период <b>${stDay(f.from)} — ${stDay(f.to)}</b>`);
  if (f.wd != null) p.push(`<b>${ST_WD_FULL[f.wd]}, ${f.hour}:00–${f.hour + 1}:00</b>`);
  if (f.purpose) p.push(`назначение <b>${esc(st.data.purposes.find((x) => x.id === f.purpose)?.title || f.purpose)}</b>`);
  if (f.model) p.push(`модель <b>${esc(f.model)}</b>`);
  if (f.chat) p.push(`чат <b>«${esc(stChatTitle(f.chat))}»</b>`);
  if (f.failed) p.push("<b>только с ошибкой</b>");
  if (f.uncounted) p.push("<b>без данных о токенах</b>");
  return p.join(", ");
}
function stRender() {
  stTipHide();
  document.querySelectorAll("#stats-view [data-st]").forEach((b) => { if (b.dataset.st === st.screen) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current"); });
  const comparing = st.screen === "comparison";
  $("#st-range").hidden = $("#st-body").hidden = comparing;
  $("#comparison").hidden = !comparing;
  if (comparing) {
    ++st.seq;
    $("#st-ctx").hidden = true;
    $("#st-cmd").textContent = "dvk stats comparison";
    comparison ??= createComparison($("#comparison"), native, esc, mkTip, stPicoUsd, errText);
    return comparison.show();
  }
  comparison?.hide();
  if (!st.data) {
    if (comparison) openStats();
    return;
  }
  const f = st.f, d = stDescribe();
  $("#st-cmd").textContent = "dvk stats" + (st.screen === "pulse" ? "" : " " + st.screen) + (st.screen === "money" ? " --month" : f.day ? ` --day ${f.day}` : f.from ? ` --from ${f.from} --to ${f.to}` : ` --since ${st.days}d`) + (f.wd != null ? ` --weekday ${f.wd + 1} --hour ${f.hour}` : "") + (f.purpose ? ` --purpose ${f.purpose}` : "") + (f.model ? ` --model ${f.model}` : "") + (f.chat ? ` --chat ${f.chat}` : "");
  $("#st-ctx").hidden = !(st.from || d);
  $("#st-ctx-text").innerHTML = (st.from ? `Вы пришли сюда, нажав ${esc(st.from)}. ` : "") + (d ? `Показано: ${d}.` : "");
  $("#st-back").hidden = !st.hist.length; $("#st-reset").hidden = !d;
  if (!st.data.total.calls && st.screen !== "money" && !f.journal?.length) {
    $("#st-body").innerHTML = `<div class="st-empty"><b>За ${st.days} дн вызовов модели нет.</b><span>Окно считает каждый вызов с этой версии: ответы в «Чате», поиск моделью, разбор портрета. Задайте вопрос в чате — он появится здесь.</span>${st.data.bad ? `<span>Нечитаемых строк в журнале: ${st.data.bad}.</span>` : ""}</div>`;
    return;
  }
  (ST_SCREENS[st.screen] || stPulse)($("#st-body"));
  if (!stReduce()) stCount($("#st-body"));
}
function stCount(root) {
  root.querySelectorAll("[data-n]").forEach((b) => {
    const v = +b.dataset.n, fmt = b.dataset.f === "tok" ? stTok : b.dataset.f === "usd" ? stUsd : stNum, t0 = performance.now();
    const step = (t) => { const k = Math.min(1, (t - t0) / 800); b.textContent = fmt(k === 1 ? v : v * (1 - Math.pow(1 - k, 3))); if (k < 1 && b.isConnected) requestAnimationFrame(step); };
    requestAnimationFrame(step);
  });
}
const stSeg = (id, opts, cur) => `<div class="st-seg" id="${id}">${opts.map(([v, n]) => `<button data-m="${v}" aria-pressed="${v === cur}">${n}</button>`).join("")}</div>`;
const stBindSeg = (id, key) => document.querySelectorAll(`#${id} button`).forEach((b) => b.addEventListener("click", () => { st.modes[key] = b.dataset.m; stRender(); }));

function stPulse(host) {
  const v = st.data, t = v.total, p = v.prev || {};
  const delta = (a, b) => { if (!b) return "<em>&nbsp;</em>"; const x = Math.round((a - b) / b * 100); return `<em class="${x >= 0 ? "st-up" : "st-down"}">${x >= 0 ? "+" : ""}${x}% к прошлым ${st.days} дн</em>`; };
  const k = (key, name, val, f, dl, to) => `<button data-k="${key}"><span>${name}</span><b data-n="${val}" data-f="${f}">${f === "tok" ? stTok(val) : stNum(val)}</b>${dl}<span class="to">${to} →</span></button>`;
  host.innerHTML = `<div class="st-kpis">${k("in", "Токены на вход", t.in, "tok", delta(t.in, p.in), "Журнал")}${k("out", "Токены на выход", t.out, "tok", delta(t.out, p.out), "Журнал")}${k("calls", "Вызовов модели", t.calls, "n", delta(t.calls, p.calls), "Журнал")}${k("failed", "С ошибкой", t.failed, "n", "<em>&nbsp;</em>", "Журнал")}${t.uncounted ? k("uncounted", "Токены неизвестны", t.uncounted, "n", "<em>сервер не прислал токены</em>", "Журнал") : ""}</div>
    ${stSpendSummary(t.spend, p.spend)}
    ${v.priceNote ? `<div class="st-sub">${esc(v.priceNote)}</div>` : ""}
    <div class="st-grid">
      <div class="st-panel"><div class="st-hd"><div><h3>Токены по дням</h3><div class="st-sub">нажмите на день — Журнал этого дня</div></div>${stSeg("st-m1", [["area", "площадь"], ["line", "линии"], ["bars", "столбцы"]], st.modes.tokens)}</div><div id="st-c1"></div>
        <div class="st-legend"><span>${stSw("--z-accent")}Вход</span><span>${stSw("--z-src-teal")}Выход</span></div></div>
      <div class="st-panel"><div class="st-hd"><div><h3>На что ушли токены</h3><div class="st-sub">нажмите — Журнал с этим назначением</div></div>${stSeg("st-m2", [["donut", "кольцо"], ["bars", "полоски"]], st.modes.share)}</div><div id="st-c2"></div></div>
    </div>
    <div class="st-panel"><h3>Модели</h3><div class="st-sub">нажмите на строку — Журнал по этой модели</div>
      <div style="overflow-x:auto"><table class="st-table"><thead><tr><th>Модель</th><th class="n">Вызовов</th><th class="n">Вход</th><th class="n">Выход</th><th class="n">С ошибкой</th><th class="n">Токены неизвестны</th></tr></thead><tbody>${v.models.map((m) => `<tr class="row" tabindex="0" data-model="${esc(m.id)}"><td>${esc(m.title)}${stSpend(m.spend)}</td><td class="n">${stNum(m.calls)}</td><td class="n">${stTok(m.in)}</td><td class="n">${stTok(m.out)}</td><td class="n">${m.failed}</td><td class="n">${m.uncounted}</td></tr>`).join("")}</tbody></table></div></div>
    ${stPurposeSpend(v.purposes)}
    ${v.bad ? `<div class="st-sub">Нечитаемых строк в журнале: ${v.bad} — они пропущены.</div>` : ""}`;
  host.querySelectorAll(".st-kpis button").forEach((b) => b.addEventListener("click", () => {
    const key = b.dataset.k, name = b.querySelector("span").textContent;
    stGo("log", key === "failed" ? { failed: true } : key === "uncounted" ? { uncounted: true } : {}, `«${name}» на Пульте`);
  }));
  host.querySelectorAll("tr[data-model]").forEach((tr) => { const go = () => stGo("log", { model: tr.dataset.model }, `модель ${tr.dataset.model} на Пульте`); tr.addEventListener("click", go); tr.addEventListener("keydown", (e) => e.key === "Enter" && go()); });
  stBindPurposeSpend(host, {}, "на Пульте");
  stBindSeg("st-m1", "tokens"); stBindSeg("st-m2", "share");
  stTimeChart($("#st-c1"), v.days, [{ name: "Вход", color: "--z-accent", get: (x) => x.in }, { name: "Выход", color: "--z-src-teal", get: (x) => x.out }], st.modes.tokens,
    (x) => stGo("log", { day: x.date }, `день ${stDay(x.date)} на графике токенов`));
  // Доли — только токены по счету: вызовы без счета (токены неизвестны) — строкой ниже, а не долей.
  const parts = v.purposes.filter((x) => x.in + x.out > 0).map((x) => ({ id: x.id, name: x.title, color: ST_COLORS[x.id] || "--z-faint", v: x.in + x.out }));
  const c2 = $("#st-c2"), unc = v.purposes.filter((x) => x.uncounted);
  if (parts.length) stShare(c2, parts, st.modes.share, (x) => stGo("log", { purpose: x.id }, `долю «${x.name}» на Пульте`));
  else c2.innerHTML = `<div class="st-sub">Токенов по счету за период нет.</div>`;
  if (unc.length) {
    c2.insertAdjacentHTML("beforeend", `<div class="st-sub">Токены неизвестны: ${unc.map((x) => `<button class="st-chip" data-unc="${esc(x.id)}">${esc(x.title)} · ${stNum(x.uncounted)}</button>`).join(" ")}</div>`);
    c2.querySelectorAll("[data-unc]").forEach((b) => b.addEventListener("click", () => stGo("log", { purpose: b.dataset.unc, uncounted: true }, `«без счета» под долями на Пульте`)));
  }
}

function stTimeChart(host, days, series, mode, onPick) {
  const W = 640, H = 210, L = 46, R = 8, T = 10, B = 24, n = days.length, bw = (W - L - R) / n;
  const svg = stEl("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": "токены по дням" }); host.appendChild(svg);
  const stacks = days.map((d) => { let a = 0; return series.map((s) => (a += s.get(d))); });
  const max = Math.max(1, ...stacks.map((s) => s[s.length - 1])) * 1.08;
  const x = (i) => (mode === "bars" ? L + bw * (i + 0.5) : L + (W - L - R) * (n === 1 ? 0.5 : i / (n - 1)));
  const y = (v) => T + (H - T - B) * (1 - v / max);
  for (let k = 0; k <= 3; k++) { const v = (max / 1.08) * k / 3; stEl("line", { x1: L, x2: W - R, y1: y(v), y2: y(v), stroke: stCss("--z-rule") }, svg); stEl("text", { x: L - 6, y: y(v) + 3, "text-anchor": "end" }, svg).textContent = stTok(v); }
  const step = Math.max(1, Math.round(n / 6));
  days.forEach((d, i) => { if (i % step === 0 || i === n - 1) stEl("text", { x: x(i), y: H - 6, "text-anchor": "middle" }, svg).textContent = stDay(d.date); });
  const g = stEl("g", { class: mode === "bars" ? "" : "st-draw" }, svg);
  if (mode === "bars") {
    days.forEach((d, i) => { let prev = 0; series.forEach((s, si) => { const v = stacks[i][si]; const r = stEl("rect", { class: "st-bar-r", x: x(i) - bw * 0.36, width: bw * 0.72, y: y(v), height: Math.max(0.5, y(prev) - y(v)), fill: stCss(s.color), "fill-opacity": 0.8 }, g); r.style.animationDelay = Math.min(0.6, i * 0.012) + "s"; prev = v; }); });
  } else {
    for (let si = series.length - 1; si >= 0; si--) {
      const top = days.map((d, i) => [x(i), y(mode === "line" ? series[si].get(d) : stacks[i][si])]);
      if (mode === "area") {
        const bot = days.map((_, i) => [x(i), y(si ? stacks[i][si - 1] : 0)]).reverse();
        stEl("path", { d: "M" + top.map((q) => q.join(",")).join("L") + "L" + bot.map((q) => q.join(",")).join("L") + "Z", fill: stCss(series[si].color), "fill-opacity": 0.28 }, g);
      }
      stEl("path", { d: "M" + top.map((q) => q.join(",")).join("L"), fill: "none", stroke: stCss(series[si].color), "stroke-width": mode === "line" ? 2 : 1.6 }, g);
    }
    requestAnimationFrame(() => requestAnimationFrame(() => g.classList.add("in")));
  }
  const cross = stEl("line", { y1: T, y2: H - B, stroke: stCss("--z-rule-2"), "stroke-dasharray": "3 3", visibility: "hidden" }, svg);
  const at = (e) => { const r = svg.getBoundingClientRect(), px = ((e.clientX - r.left) / r.width) * W; return Math.max(0, Math.min(n - 1, mode === "bars" ? Math.floor((px - L) / bw) : Math.round(((px - L) / (W - L - R)) * (n - 1)))); };
  svg.style.cursor = "pointer";
  svg.addEventListener("pointermove", (e) => {
    const i = at(e), d = days[i];
    cross.setAttribute("x1", x(i)); cross.setAttribute("x2", x(i)); cross.setAttribute("visibility", "visible");
    stTip(e.clientX, e.clientY, `<div class="t">${stDay(d.date)}</div>` + series.map((s) => stRow(s.color, s.name, stTok(s.get(d)))).join("") + stRow("--z-faint", "Вызовов", stNum(d.calls)) + stSpend(d.spend) + (d.uncounted ? stRow("--z-lvl-warn", "Токены неизвестны", d.uncounted) : "") + `<div class="st-hint">Нажмите — Журнал этого дня</div>`);
  });
  svg.addEventListener("pointerleave", () => { cross.setAttribute("visibility", "hidden"); stTipHide(); });
  svg.addEventListener("click", (e) => onPick(days[at(e)]));
}

function stShare(host, parts, mode, onPick) {
  const total = parts.reduce((a, p) => a + p.v, 0) || 1;
  const tip = (e, p) => stTip(e.clientX, e.clientY, `<div class="t">${esc(p.name)}</div>` + stRow(p.color, "Доля", Math.round((p.v / total) * 100) + "%") + `<div class="st-hint">Нажмите — Журнал с этим назначением</div>`);
  if (mode === "bars") {
    const max = Math.max(...parts.map((p) => p.v));
    host.innerHTML = `<div class="st-hbars">${parts.map((p, i) => `<button data-i="${i}"><span>${stSw(p.color)}${esc(p.name)}</span><i style="width:${Math.max(2, (p.v / max) * 100)}%;background:${stCss(p.color)}"></i><span>${Math.round((p.v / total) * 100)}%</span></button>`).join("")}</div>`;
    host.querySelectorAll("button").forEach((b) => { const p = parts[+b.dataset.i]; b.addEventListener("click", () => onPick(p)); b.addEventListener("pointermove", (e) => tip(e, p)); b.addEventListener("pointerleave", stTipHide); });
    return;
  }
  const S = 240, R = 100, r = 62, c = S / 2;
  const svg = stEl("svg", { viewBox: `0 0 ${S} ${S}`, role: "img", "aria-label": "доли назначений", class: "st-donut" }); host.appendChild(svg);
  let a0 = -Math.PI / 2;
  const segs = parts.map((p) => {
    const a1 = a0 + (p.v / total) * Math.PI * 2, big = a1 - a0 > Math.PI ? 1 : 0, pt = (a, rr) => [c + rr * Math.cos(a), c + rr * Math.sin(a)];
    const [x0, y0] = pt(a0, R), [x1, y1] = pt(a1 - 0.004, R), [x2, y2] = pt(a1 - 0.004, r), [x3, y3] = pt(a0, r);
    const s = stEl("path", { d: `M${x0},${y0}A${R},${R} 0 ${big} 1 ${x1},${y1}L${x2},${y2}A${r},${r} 0 ${big} 0 ${x3},${y3}Z`, fill: stCss(p.color), stroke: stCss("--z-bg-2"), "stroke-width": 2, tabindex: 0, role: "button", "aria-label": p.name + ": открыть в журнале" }, svg);
    s.style.cursor = "pointer"; a0 = a1;
    const hl = (e) => { segs.forEach((q) => q.setAttribute("fill-opacity", q === s ? 1 : 0.5)); bigT.textContent = Math.round((p.v / total) * 100) + "%"; small.textContent = p.name; if (e && e.clientX) tip(e, p); };
    s.addEventListener("pointermove", hl); s.addEventListener("focus", hl); s.addEventListener("pointerleave", stTipHide);
    s.addEventListener("click", () => onPick(p)); s.addEventListener("keydown", (e) => e.key === "Enter" && onPick(p));
    return s;
  });
  const bigT = stEl("text", { x: c, y: c + 2, "text-anchor": "middle" }, svg); bigT.style.cssText = "font-size:26px;font-weight:700;fill:var(--z-ink)";
  const small = stEl("text", { x: c, y: c + 22, "text-anchor": "middle" }, svg); small.style.cssText = "font-size:11px;fill:var(--z-muted)";
  const top = parts.reduce((a, p) => (p.v > a.v ? p : a)); bigT.textContent = Math.round((top.v / total) * 100) + "%"; small.textContent = top.name;
}

function stDayCalls(count) {
  return stNum(count) + " " + plural(count, "вызов", "вызова", "вызовов") + " за день";
}

// Доллары форматируем только после сложения. Даже целая часть в пико может
// выйти за предел точности Number. Нулевую цену отличаем по числу вызовов.
function stPicoUsd(pico) {
  const digits = BigInt(pico).toString().padStart(13, "0");
  const fraction = digits.slice(-12).replace(/0+$/, "").padEnd(2, "0");
  return "$" + BigInt(digits.slice(0, -12)).toLocaleString("ru-RU") + "," + fraction;
}

function stPrice(c) {
  if (!c.price && Number.isFinite(c.billedUSD) && c.billedUSD >= 0) {
    return { source: "actual", pico: BigInt(Math.round(c.billedUSD * 1e12)) };
  }
  const { source, pico } = c.price || {};
  if (["actual", "own", "catalog"].includes(source) && typeof pico === "string" && /^\d+$/.test(pico)) {
    return { source, pico: BigInt(pico) };
  }
  return { source: "unknown" };
}

function stCallPrice(c) {
  const { source, pico } = stPrice(c);
  if (source === "unknown") return "Цена неизвестна";
  const label = { actual: "Факт", own: "Оценка · свой тариф", catalog: "Оценка · каталог" };
  return label[source] + " · " + stPicoUsd(pico);
}

function stSumSpend(calls) {
  const sum = { actualPico: 0n, estimatedPico: 0n, actualCalls: 0, estimatedCalls: 0, unknownCalls: 0 };
  for (const c of calls) {
    const { source, pico } = stPrice(c);
    if (source === "unknown") sum.unknownCalls++;
    else if (source === "actual") {
      sum.actualPico += pico;
      sum.actualCalls++;
    } else {
      sum.estimatedPico += pico;
      sum.estimatedCalls++;
    }
  }
  return sum;
}

function stSpendPico(s) {
  return BigInt(s.actualPico || 0) + BigInt(s.estimatedPico || 0);
}

function stSpendTotal(s) {
  if (!s.actualCalls && !s.estimatedCalls && s.unknownCalls) return "—";
  return stPicoUsd(stSpendPico(s));
}

function stCompareLimit(pico, limit, percent = 100n) {
  const [whole, fraction = ""] = limit.replace(",", ".").split(".");
  const measured = BigInt(pico) * 100n * 10n ** BigInt(fraction.length);
  const threshold = BigInt(whole + fraction) * percent * 1_000_000_000_000n;
  return measured === threshold ? 0 : measured < threshold ? -1 : 1;
}

function stLimitComparison(m, percent) {
  if (!m.limit) return -1;
  if (m.spend) return stCompareLimit(stSpendPico(m.spend), m.limit, percent);
  return Math.sign(m.spent - +m.limit.replace(",", ".") * Number(percent) / 100);
}

function stSpend(s) {
  if (!s) return "";
  const amount = (n, pico) => n && pico != null && pico !== "" ? stPicoUsd(pico) + " (" + stNum(n) + ")" : "—";
  return `<span class="st-spend">
    <span>Факт <b>${amount(s.actualCalls, s.actualPico)}</b></span>
    <span>Оценка <b>${amount(s.estimatedCalls, s.estimatedPico)}</b></span>
    <span>Без цены <b>${stNum(s.unknownCalls || 0)}</b></span>
  </span>`;
}

function stSpendSummary(s, prev) {
  return s ? `<div class="st-spend-summary" tabindex="0"${mkTip("Как читать расход", "Факт передал провайдер. Оценка рассчитана по токенам и вашему тарифу или каталогу. В скобках — число вызовов. Вызовы без цены в суммы не входят.")}>
    ${stSpend(s)}
    ${prev ? `<details><summary>Предыдущие ${st.days} дн</summary>${stSpend(prev)}</details>` : ""}
  </div>` : "";
}

function stProviders(c) {
  const requested = c.requestedProvider ? `<div class="st-sub">Запрошен · ${esc(c.requestedProvider)}</div>` : "";
  const actual = c.provider ? "Ответил · " + esc(c.provider) : c.route === "gateway" ? "Маршрут неизвестен" : "";
  return requested + (actual ? `<div class="st-sub">${actual}</div>` : "");
}

function stLog(host) {
  const v = st.data, f = st.f;
  const calls = f.journal ?? v.calls;
  const purposes = f.journal ? [...new Map(calls.map((c) => [c.purpose, { id: c.purpose, title: c.title }])).values()] : v.purposes;
  const models = f.journal ? [...new Set(calls.map((c) => c.model))].sort().map((id) => ({ id, title: id })) : v.models;
  const note = f.priceNote ?? v.priceNote;
  const rows = calls.filter((c) => (!f.day || c.at.slice(0, 10) === f.day) && stInRange(c.at, f) && (f.wd == null || (stWd(c.at) === f.wd && +c.at.slice(11, 13) === f.hour)) && (!f.purpose || c.purpose === f.purpose) && (!f.model || (f.logIDs ? f.logIDs.includes(c.model) : c.model === f.model)) && (!f.reportingModel || !c.reportingModel || c.reportingModel === f.reportingModel) && (f.route == null || (c.route ?? "") === f.route) && (!f.chat || c.chat === f.chat) && (!f.failed || c.failed) && (!f.uncounted || !c.counted));
  const spend = stSumSpend(rows);
  const shown = rows.slice(0, 200);
  const prices = shown.map(stCallPrice);
  const counted = rows.filter(c => c.counted);
  const tokens = counted.length ? ` · ${counted.length < rows.length ? "известные токены, " : ""}вход ${stTok(counted.reduce((a, c) => a + c.in, 0))}, выход ${stTok(counted.reduce((a, c) => a + c.out, 0))}` : "";
  const time = (iso) => stDay(iso.slice(0, 10)) + " " + iso.slice(11, 16);
  host.innerHTML = `<div class="st-hd"><div class="st-chips">${purposes.map((p) => `<button class="st-chip" data-p="${p.id}" aria-pressed="${f.purpose === p.id}">${esc(p.title)}</button>`).join("")}</div>
      <div class="st-chips">${models.map((m) => `<button class="st-chip" data-m="${esc(m.id)}" aria-pressed="${f.model === m.id}">${esc(m.title)}</button>`).join("")}</div></div>
    <div class="st-sub">${rows.length ? `<b>${stNum(rows.length)}</b> ${plural(rows.length, "вызов", "вызова", "вызовов")}${tokens}. Нажмите строку — подробности.${rows.length > shown.length ? ` Показаны последние ${shown.length}.` : ""}` : "Под этот фильтр вызовов нет."}</div>
    ${rows.length ? stSpendSummary(spend) : ""}
    ${note ? `<div class="st-sub">${esc(note)}</div>` : ""}
    <div class="st-scroll"><table class="st-table"><thead><tr><th>Когда</th><th>Назначение и цена вызова</th><th>Модель</th><th class="n">Вход</th><th class="n">Выход</th><th class="n">До слова</th><th class="n">Всего</th></tr></thead><tbody>${shown.map((c, i) => `<tr class="row" tabindex="0" data-i="${i}" aria-expanded="${st.open === i}"><td>${time(c.at)}</td><td>${stSw(ST_COLORS[c.purpose] || "--z-faint")}${esc(c.title)}<div class="st-sub st-call-cost">${prices[i]}</div>${c.failed ? ' <span class="st-pill bad">ошибка</span>' : ""}</td><td>${esc(c.model)}${c.responseModel && c.responseModel !== c.model ? `<div class="st-sub">Ответила ${esc(c.responseModel)}</div>` : ""}${stProviders(c)}</td><td class="n">${c.counted ? stNum(c.in) : "—"}</td><td class="n">${c.counted ? stNum(c.out) : "—"}</td><td class="n">${c.purpose === "image" || c.firstTokenUnknown ? "—" : stSec(c.firstMs)}</td><td class="n">${stSec(c.tookMs)}</td></tr>` + (st.open === i ? `<tr class="det"><td colspan="7" id="st-card"></td></tr>` : "")).join("")}</tbody></table></div>`;
  host.querySelectorAll("[data-p]").forEach((b) => b.addEventListener("click", () => { st.f = { ...st.f, purpose: st.f.purpose === b.dataset.p ? undefined : b.dataset.p }; st.open = null; stRender(); }));
  host.querySelectorAll("[data-m]").forEach((b) => b.addEventListener("click", () => { st.f = { ...st.f, logIDs: undefined, route: undefined, reportingModel: undefined, model: st.f.model === b.dataset.m ? undefined : b.dataset.m }; st.open = null; stRender(); }));
  host.querySelectorAll("tr.row").forEach((tr) => { const go = () => { st.open = st.open === +tr.dataset.i ? null : +tr.dataset.i; stRender(); }; tr.addEventListener("click", go); tr.addEventListener("keydown", (e) => e.key === "Enter" && go()); });
  if (st.open != null && shown[st.open]) {
    const c = shown[st.open], day = c.at.slice(0, 10), same = calls.filter((x) => x.at.slice(0, 10) === day), h0 = +c.at.slice(11, 13);
    const byH = Array.from({ length: 24 }, (_, h) => same.filter((x) => +x.at.slice(11, 13) === h).length), mx = Math.max(1, ...byH);
    $("#st-card").innerHTML = `<div class="st-card">
      <div><b>${esc(c.title)}</b> · ${esc(c.model)} · ${time(c.at)}</div>
      <div class="st-sub">${prices[st.open]} · ${c.counted ? `Токенов: ${stNum(c.in)} на вход, ${stNum(c.out)} на выход` : "Токены неизвестны"} · ${c.purpose === "image" || c.firstTokenUnknown ? "" : `До первого слова ${stSec(c.firstMs)}, `}всего ${stSec(c.tookMs)}.${c.failed ? " Вызов закончился ошибкой." : ""} Текст вопроса в журнал не пишется.</div>
      <div class="st-sub">${stDay(day)}: вызовы по часам · синим отмечен выбранный час</div>
      <div class="st-hrs">${byH.map((n, h) => `<i class="${h === h0 ? "me" : ""}" style="height:${Math.max(4, (n / mx) * 100)}%" title="${h}:00 — ${n}"></i>`).join("")}</div>
      <div><button class="st-go" id="st-card-day">${stDayCalls(same.length)}</button></div></div>`;
    $("#st-card-day").addEventListener("click", (e) => { e.stopPropagation(); stGo("log", { day, journal: f.journal, priceNote: f.priceNote }, `вызов ${time(c.at)} в Журнале`); });
  }
}

// --- Лента, Карта активности, Деньги (#493) ---------------------------------------
// То же правило переходов: время → Лента, что именно → Журнал, один вызов →
// его день на Карте, цена и лимит → Деньги. Лента и Карта считаются здесь из
// вызовов периода; Деньги — из окна (StatsMoney): цены и лимит живут там.
const ST_WD = ["пн", "вт", "ср", "чт", "пт", "сб", "вс"];
const ST_WD_FULL = ["понедельник", "вторник", "среда", "четверг", "пятница", "суббота", "воскресенье"];
const ST_MON_FULL = ["январе", "феврале", "марте", "апреле", "мае", "июне", "июле", "августе", "сентябре", "октябре", "ноябре", "декабре"];
const stWd = (iso) => { const [y, m, d] = iso.slice(0, 10).split("-").map(Number); return (new Date(y, m - 1, d).getDay() + 6) % 7; };
const stUsd = (v) => "$" + v.toLocaleString("ru-RU", { minimumFractionDigits: 2, maximumFractionDigits: v > 0 && v < 1 ? 4 : 2 });
const stInRange = (iso, f) => (!f.from || iso.slice(0, 10) >= f.from) && (!f.to || iso.slice(0, 10) <= f.to);
// stShade colours a cell by its share of max: пусто — фон, дальше — от 18% акцента до полного.
const stShade = (max) => (n) => (n ? `color-mix(in srgb, var(--z-accent) ${Math.round(18 + (n / max) * 82)}%, var(--z-bg-3))` : "var(--z-bg-3)");
const stTitle = (id) => st.data.purposes.find((p) => p.id === id)?.title || id;

// stEnsure reloads a longer period when a link points before the current one
// (день календаря 90 дней при периоде 7 дн): Журнал читает вызовы периода.
async function stEnsure(day) {
  if (st.data.days.some((d) => d.date === day)) return;
  st.days = 90;
  $("#st-range").querySelectorAll("button").forEach((b) => b.setAttribute("aria-pressed", +b.dataset.d === st.days));
  const data = await stCalendarData();
  if (data && st.days === 90) st.data = data;
}

function stPurposeSpend(groups) {
  const priced = groups.filter((p) => p.spend);
  if (!priced.length) return "";
  return `<div class="st-panel"><h3>Расход по назначениям</h3>
    ${priced.map((p) => `<button class="st-purpose" data-purpose="${esc(p.id)}">${esc(p.title)}${stSpend(p.spend)}</button>`).join("")}
  </div>`;
}

function stBindPurposeSpend(host, range, why) {
  host.querySelectorAll("[data-purpose]").forEach((b) => b.addEventListener("click", () => {
    stGo("log", { ...range, purpose: b.dataset.purpose }, `расход по назначению ${why}`);
  }));
}

function stFeed(host) {
  const v = st.data, days = v.days, n = days.length, ids = v.purposes.map((p) => p.id);
  const at = Object.fromEntries(days.map((d, i) => [d.date, i]));
  const grid = days.map(() => Object.fromEntries(ids.map((id) => [id, 0])));
  for (const c of v.calls) { const i = at[c.at.slice(0, 10)]; if (i != null) grid[i][c.purpose] += c.in + c.out; }
  // Выделение хранится датами: после перезагрузки периода номера дней значат другое.
  const fa = st.feedSel ? days.findIndex((d) => d.date === st.feedSel.from) : -1, fb = st.feedSel ? days.findIndex((d) => d.date === st.feedSel.to) : -1;
  const sel = fa >= 0 && fb >= fa ? { a: fa, b: fb } : { a: 0, b: n - 1 };
  const whole = sel.a === 0 && sel.b === n - 1, from = days[sel.a].date, to = days[sel.b].date;
  const calls = v.calls.filter((c) => stInRange(c.at, { from, to }));
  const sum = (k) => calls.reduce((a, c) => a + c[k], 0), failed = calls.filter((c) => c.failed).length;
  const purposes = v.purposes.map((p) => {
    const group = calls.filter((c) => c.purpose === p.id);
    return { ...p, tokens: group.reduce((a, c) => a + c.in + c.out, 0), spend: whole ? p.spend : group.length && stSumSpend(group) };
  });
  const parts = purposes.filter((p) => p.tokens > 0).map((p) => ({
    id: p.id, name: p.title, color: ST_COLORS[p.id] || "--z-faint", v: p.tokens,
  }));
  const byModel = new Map();
  for (const c of calls) {
    if (!byModel.has(c.model)) byModel.set(c.model, []);
    byModel.get(c.model).push(c);
  }
  const models = [...byModel].sort((a, b) => b[1].length - a[1].length);
  const range = { from, to }, why = whole ? `Ленту за ${n} дн` : `период ${stDay(from)} — ${stDay(to)} на Ленте`;
  host.innerHTML = `<div class="st-panel"><div class="st-hd"><div><h3>Лента токенов по назначениям</h3><div class="st-sub">протяните по графику — цифры ниже пересчитаются под период; нажмите — один день</div></div>${stSeg("st-m3", [["bars", "столбцы"], ["area", "площадь"]], st.modes.feed)}</div><div id="st-c3"></div>
      <div class="st-legend">${ids.map((id) => `<span>${stSw(ST_COLORS[id] || "--z-faint")}${esc(stTitle(id))}</span>`).join("")}</div></div>
    <div class="st-line"><b>${whole ? `Весь период, ${n} дн` : `${stDay(from)} — ${stDay(to)}, ${sel.b - sel.a + 1} дн`}</b>${whole ? "" : ` <button class="st-chip" id="st-feed-all">весь период</button>`}
      <span class="st-gap"></span><button class="st-go" id="st-feed-log"${calls.length ? "" : " disabled"}>Открыть ${stNum(calls.length)} ${plural(calls.length, "вызов", "вызова", "вызовов")} периода в Журнале</button></div>
    ${stSpendSummary(whole && v.total.spend ? v.total.spend : stSumSpend(calls))}
    <div class="st-kpis"><button data-fk="in"><span>Вход</span><b data-n="${sum("in")}" data-f="tok">${stTok(sum("in"))}</b><span class="to">Журнал →</span></button><button data-fk="out"><span>Выход</span><b data-n="${sum("out")}" data-f="tok">${stTok(sum("out"))}</b><span class="to">Журнал →</span></button><button data-fk="calls"><span>Вызовов</span><b data-n="${calls.length}">${stNum(calls.length)}</b><span class="to">Журнал →</span></button><button data-fk="failed"><span>С ошибкой</span><b data-n="${failed}">${stNum(failed)}</b><span class="to">Журнал →</span></button></div>
    <div class="st-grid"><div class="st-panel"><h3>Доли за период</h3><div class="st-sub">нажмите — Журнал периода с этим назначением</div><div id="st-c4"></div></div>
      <div class="st-panel"><h3>Модели за период</h3><div class="st-sub">нажмите — Журнал периода по модели</div>${models.length ? `<div class="st-hbars">${models.map(([m, group]) => `<button data-fm="${esc(m)}"><span>${esc(m)}</span><i style="width:${Math.max(2, (group.length / models[0][1].length) * 100)}%;background:${stCss("--z-accent")}"></i><span>${stNum(group.length)}</span>${stSpend(stSumSpend(group))}</button>`).join("")}</div>` : `<div class="st-sub">Вызовов нет.</div>`}</div></div>`;
  host.insertAdjacentHTML("beforeend", stPurposeSpend(purposes));
  stBindPurposeSpend(host, whole ? {} : range, why);
  stBindSeg("st-m3", "feed");
  stFeedChart($("#st-c3"), days, ids, grid, st.modes.feed, whole ? null : sel, (a, b) => { st.feedSel = { from: days[a].date, to: days[b].date }; stRender(); });
  if ($("#st-feed-all")) $("#st-feed-all").addEventListener("click", () => { st.feedSel = null; stRender(); });
  $("#st-feed-log").addEventListener("click", () => stGo("log", whole ? {} : range, why));
  host.querySelectorAll("[data-fk]").forEach((b) => b.addEventListener("click", () => stGo("log", { ...(whole ? {} : range), ...(b.dataset.fk === "failed" ? { failed: true } : {}) }, `«${b.querySelector("span").textContent}» за ${why}`)));
  host.querySelectorAll("[data-fm]").forEach((b) => b.addEventListener("click", () => stGo("log", { ...(whole ? {} : range), model: b.dataset.fm }, `модель ${b.dataset.fm} за ${why}`)));
  if (parts.length) stShare($("#st-c4"), parts, st.modes.share, (p) => stGo("log", { ...(whole ? {} : range), purpose: p.id }, `долю «${p.name}» за ${why}`));
  else $("#st-c4").innerHTML = `<div class="st-sub">Токенов по счету за период нет.</div>`;
}

// stFeedChart draws tokens by day stacked by purpose; протяжка выделяет период.
function stFeedChart(host, days, ids, grid, mode, sel, onSel) {
  const W = 1040, H = 230, L = 46, R = 8, T = 10, B = 24, n = days.length, bw = (W - L - R) / n;
  const svg = stEl("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": "лента токенов по назначениям" }); host.appendChild(svg);
  const stacks = grid.map((g) => { let a = 0; return ids.map((id) => (a += g[id])); });
  const max = Math.max(1, ...stacks.map((s) => s[s.length - 1] || 0)) * 1.08;
  const x = (i) => L + bw * (i + 0.5), y = (v) => T + (H - T - B) * (1 - v / max);
  for (let k = 0; k <= 3; k++) { const v = (max / 1.08) * k / 3; stEl("line", { x1: L, x2: W - R, y1: y(v), y2: y(v), stroke: stCss("--z-rule") }, svg); stEl("text", { x: L - 6, y: y(v) + 3, "text-anchor": "end" }, svg).textContent = stTok(v); }
  const step = Math.max(1, Math.round(n / 6));
  days.forEach((d, i) => { if (i % step === 0 || i === n - 1) stEl("text", { x: x(i), y: H - 6, "text-anchor": "middle" }, svg).textContent = stDay(d.date); });
  const selR = stEl("rect", { class: "st-selr", y: T, height: H - T - B, x: 0, width: 0, visibility: "hidden" }, svg);
  const showSel = (a, b) => { const lo = Math.min(a, b), hi = Math.max(a, b); selR.setAttribute("x", L + bw * lo); selR.setAttribute("width", bw * (hi - lo + 1)); selR.setAttribute("visibility", "visible"); };
  if (sel) showSel(sel.a, sel.b);
  const g = stEl("g", { class: mode === "bars" ? "" : "st-draw" }, svg);
  if (mode === "bars") {
    grid.forEach((_, i) => { let prev = 0; ids.forEach((id, k) => { const v = stacks[i][k]; if (v === prev) return; const r = stEl("rect", { class: "st-bar-r", x: x(i) - bw * 0.36, width: bw * 0.72, y: y(v), height: Math.max(0.5, y(prev) - y(v)), fill: stCss(ST_COLORS[id] || "--z-faint"), "fill-opacity": 0.85 }, g); r.style.animationDelay = Math.min(0.6, i * 0.012) + "s"; prev = v; }); });
  } else {
    for (let k = ids.length - 1; k >= 0; k--) {
      const top = grid.map((_, i) => [x(i), y(stacks[i][k])]), bot = grid.map((_, i) => [x(i), y(k ? stacks[i][k - 1] : 0)]).reverse();
      stEl("path", { d: "M" + top.map((q) => q.join(",")).join("L") + "L" + bot.map((q) => q.join(",")).join("L") + "Z", fill: stCss(ST_COLORS[ids[k]] || "--z-faint"), "fill-opacity": 0.3 }, g);
      stEl("path", { d: "M" + top.map((q) => q.join(",")).join("L"), fill: "none", stroke: stCss(ST_COLORS[ids[k]] || "--z-faint"), "stroke-width": 1.6 }, g);
    }
    requestAnimationFrame(() => requestAnimationFrame(() => g.classList.add("in")));
  }
  const pos = (e) => { const r = svg.getBoundingClientRect(), px = ((e.clientX - r.left) / r.width) * W; return Math.max(0, Math.min(n - 1, Math.floor((px - L) / bw))); };
  let drag = null;
  svg.style.cursor = "crosshair";
  svg.addEventListener("pointerdown", (e) => { drag = pos(e); svg.setPointerCapture(e.pointerId); showSel(drag, drag); stTipHide(); });
  svg.addEventListener("pointermove", (e) => {
    const i = pos(e);
    if (drag != null) return showSel(drag, i);
    const d = days[i];
    stTip(e.clientX, e.clientY, `<div class="t">${stDay(d.date)}</div>` + ids.filter((id) => grid[i][id]).map((id) => stRow(ST_COLORS[id] || "--z-faint", stTitle(id), stTok(grid[i][id]))).join("") + stRow("--z-faint", "Вызовов", stNum(d.calls)) + stSpend(d.spend) + `<div class="st-hint">Протяните — период, нажмите — день</div>`);
  });
  svg.addEventListener("pointerleave", () => { if (drag == null) stTipHide(); });
  svg.addEventListener("pointerup", (e) => { if (drag == null) return; const a = drag, b = pos(e); drag = null; onSel(Math.min(a, b), Math.max(a, b)); });
  svg.addEventListener("pointercancel", () => { drag = null; });
}

function stHeat(host) {
  const v = st.data, byTok = st.modes.heat === "tokens";
  const cells = Array.from({ length: 7 }, () => Array(24).fill(0));
  for (const c of v.calls) cells[stWd(c.at)][+c.at.slice(11, 13)] += byTok ? c.in + c.out : 1;
  const shade = stShade(Math.max(1, ...cells.flat()));
  host.innerHTML = `<div class="st-panel"><div class="st-hd"><div><h3>Когда зовете модель</h3><div class="st-sub">дни недели × часы за ${st.days} дн; нажмите клетку — Журнал этого часа</div></div>${stSeg("st-m5", [["calls", "вызовы"], ["tokens", "токены"]], st.modes.heat)}</div>
      <div class="st-heat"><span></span>${Array.from({ length: 24 }, (_, h) => `<span class="hh">${h % 3 ? "" : h}</span>`).join("")}
      ${cells.map((row, wd) => `<span class="wd">${ST_WD[wd]}</span>` + row.map((n, h) => `<button data-wd="${wd}" data-h="${h}" style="background:${shade(n)}" aria-label="${ST_WD_FULL[wd]}, ${h}:00 — ${byTok ? stTok(n) + " токенов" : n + " " + plural(n, "вызов", "вызова", "вызовов")}"></button>`).join("")).join("")}</div></div>
    <div class="st-panel"><div class="st-hd"><div><h3>Календарь 90 дней</h3><div class="st-sub">нажмите день — карточка дня</div></div></div><div id="st-cal">${st.cal ? "" : '<div class="st-sub">читаю 90 дней…</div>'}</div><div id="st-calday"></div></div>`;
  stBindSeg("st-m5", "heat");
  host.querySelectorAll(".st-heat button").forEach((b) => {
    const wd = +b.dataset.wd, h = +b.dataset.h;
    b.addEventListener("pointermove", (e) => stTip(e.clientX, e.clientY, `<div class="t">${ST_WD_FULL[wd]}, ${h}:00–${h + 1}:00</div>` + stRow("--z-accent", byTok ? "Токенов" : "Вызовов", byTok ? stTok(cells[wd][h]) : stNum(cells[wd][h])) + `<div class="st-hint">Нажмите — Журнал этого часа</div>`));
    b.addEventListener("pointerleave", stTipHide);
    b.addEventListener("click", () => stGo("log", { wd, hour: h }, `клетку «${ST_WD[wd]}, ${h}:00» на Карте`));
  });
  if (st.days === 90) st.cal = v;
  if (st.cal) stCalendar();
  else stCalendarData().then((data) => {
    if (data && st.screen === "heat") stCalendar();
  }).catch((e) => {
    if ($("#st-cal")) $("#st-cal").innerHTML = `<div class="st-sub">Календарь не прочитан: ${esc(errText(e))}</div>`;
  });
}

// Карта и переход из Денег могут одновременно запросить те же 90 дней.
async function stCalendarData() {
  if (st.cal) return st.cal;
  const request = st.calRequest ||= native().Stats(90);
  try {
    const data = await request;
    if (request === st.calRequest) st.cal = data;
    return st.cal;
  } finally {
    if (request === st.calRequest) st.calRequest = null;
  }
}

function stCalendar() {
  const days = st.cal.days, pad = stWd(days[0].date), shade = stShade(Math.max(1, ...days.map((d) => d.calls)));
  $("#st-cal").innerHTML = `<div class="st-cal">${ST_WD.map((w) => `<span class="wd">${w}</span>`).join("")}${'<span></span>'.repeat(pad)}${days.map((d) => `<button data-day="${d.date}" aria-pressed="${st.calDay === d.date}" style="background:${shade(d.calls)}" aria-label="${stDay(d.date)}: ${d.calls} ${plural(d.calls, "вызов", "вызова", "вызовов")}"></button>`).join("")}</div>`;
  $("#st-cal").querySelectorAll("button").forEach((b) => {
    const d = days.find((x) => x.date === b.dataset.day);
    b.addEventListener("pointermove", (e) => stTip(e.clientX, e.clientY, `<div class="t">${stDay(d.date)}, ${ST_WD[stWd(d.date)]}</div>` + stRow("--z-accent", "Вызовов", stNum(d.calls)) + stRow("--z-faint", "Токенов", stTok(d.in + d.out)) + stSpend(d.spend) + `<div class="st-hint">Нажмите — карточка дня</div>`));
    b.addEventListener("pointerleave", stTipHide);
    b.addEventListener("click", () => { st.calDay = d.date; stCalendar(); });
  });
  stCalDay();
}
function stCalDay() {
  const host = $("#st-calday"), d = st.cal && st.cal.days.find((x) => x.date === st.calDay);
  if (!d) { host.innerHTML = ""; return; }
  const calls = st.cal.calls.filter((c) => c.at.slice(0, 10) === d.date);
  const by = Object.entries(calls.reduce((a, c) => ((a[c.title] = (a[c.title] || 0) + 1), a), {}));
  host.innerHTML = `<div class="st-card"><div><b>${stDay(d.date)}, ${ST_WD_FULL[stWd(d.date)]}</b></div>
    <div class="st-sub">${d.calls ? `${stNum(d.calls)} ${plural(d.calls, "вызов", "вызова", "вызовов")}: вход ${stTok(d.in)}, выход ${stTok(d.out)}${d.failed ? `, с ошибкой ${d.failed}` : ""}${d.uncounted ? `, без счета ${d.uncounted}` : ""}.` : "В этот день модель не звали."}</div>
    ${by.length ? `<div class="st-sub">${by.map(([t, k]) => `${esc(t)} — ${k}`).join(" · ")}</div>` : ""}
    ${stSpend(d.spend)}
    ${d.calls ? `<div><button class="st-go" id="st-calday-log">${stDayCalls(d.calls)} в журнале</button></div>` : ""}</div>`;
  if ($("#st-calday-log")) $("#st-calday-log").addEventListener("click", () => { stGo("log", { day: d.date, journal: st.cal.calls, priceNote: st.cal.priceNote }, `день ${stDay(d.date)} в календаре Карты`); });
}

async function stMoney(host) {
  if (!native().StatsMoney) { host.innerHTML = `<div class="st-empty">Деньги считает окно приложения.</div>`; return; }
  if (!st.money) {
    host.innerHTML = `<div class="st-empty">Считаю расход месяца…</div>`;
    try { st.money = await native().StatsMoney(); } catch (e) { host.innerHTML = `<div class="st-empty">Не посчитать: ${esc(errText(e))}</div>`; return; }
    if (st.screen !== "money") return;
  }
  const m = st.money, hasLim = !!m.limit, lim = hasLim ? +m.limit.replace(",", ".") : 0, mon = ST_MON_FULL[+m.month.slice(5, 7) - 1];
  // Журнал из Денег — за этот месяц, а не за период Статистики: числа сходятся с долларами.
  const monthF = { from: m.month + "-01", to: m.month + "-" + String(m.daysPassed).padStart(2, "0") };
  const toLog = async (f, why) => {
    if (!m.journal) await stEnsure(monthF.from);
    stGo("log", { ...monthF, ...f, journal: m.journal, priceNote: m.priceNote }, why);
  };
  const share = (x) => (m.spent ? Math.round((x / m.spent) * 100) : 0);
  const limitComparison = stLimitComparison(m, 100n);
  const forecastOverLimit = lim && (m.forecastPico ? stCompareLimit(m.forecastPico, m.limit) > 0 : m.forecast > lim);
  const percent = lim > 0 ? Math.round(m.spent / lim * 100) : 0;
  const warn = hasLim && m.spent > 0 && limitComparison >= 0
    ? `Лимит месяца ${limitComparison === 0 ? "достигнут" : "превышен"}.`
    : lim > 0 && stLimitComparison(m, 80n) >= 0
      ? (percent >= 100 ? "Расход почти достиг лимита месяца." : `Потрачено ${percent}% лимита месяца.`)
      : forecastOverLimit ? `По прогнозу месяц выйдет за лимит на ${stUsd(Math.max(0, m.forecast - lim))}.` : "";
  const tips = [];
  const topP = m.purposes.find((p) => p.cost > 0);
  if (topP && share(topP.cost) >= 40) tips.push({ text: `«${topP.title}» — ${share(topP.cost)}% расхода месяца (${stUsd(topP.cost)})`, f: { purpose: topP.id }, why: `совет про «${topP.title}» в Деньгах` });
  const search = m.purposes.find((p) => p.id === "search" && p.cost > 0);
  if (search) tips.push({ text: `Шаги поиска моделью стоили ${stUsd(search.cost)}: в режиме «Кто ищет документы → окно» этих шагов нет`, f: { purpose: "search" }, why: "совет про поиск моделью в Деньгах" });
  const topM = m.models.find((x) => x.cost > 0);
  if (topM && m.models.filter((x) => x.cost > 0).length > 1) tips.push({ text: `${topM.id}${topM.priceScope ? ` · ${topM.priceScope}` : ""} — ${share(topM.cost)}% расхода месяца (${stUsd(topM.cost)}); модель меняется в «Чат и модель»`, f: { model: topM.id, logIDs: topM.logIDs, route: topM.route, reportingModel: topM.id }, why: `совет про ${topM.id}${topM.priceScope ? ` · ${topM.priceScope}` : ""} в Деньгах` });
  // Дорогой чат (#541): длинный разговор дорожает с каждым вопросом — сжатие (#539) режет его.
  const chats = (m.chats || []).filter((c) => c.cost > 0 || c.spend);
  const topC = chats.find((c) => c.cost > 0 && c.id);
  if (topC && topC.share >= 0.4 && topC.calls >= 4 && topC.title !== "Удаленный чат") tips.push({ text: `Чат «${topC.title}» — ${Math.round(topC.share * 100)}% расхода месяца (${stUsd(topC.cost)}): длинный разговор дорожает с каждым вопросом, сжатие старой части в конспект это снимает`, f: { chat: topC.id }, why: `совет про чат «${topC.title}» в Деньгах`, act: "Открыть и сжать", run: () => openCostlyChat(topC.id) });
  if (!m.spend && m.unpriced) tips.push({ text: `${m.unpriced} ${plural(m.unpriced, "вызов", "вызова", "вызовов")} без цены модели — не вошли в расход; задайте цену в таблице ниже` });
  host.innerHTML = `<div class="st-kpis"><button data-mk="spent"><span>${m.spend ? "Факт + оценка" : "Потрачено"} в ${mon}</span>${m.spend ? `<b>${stSpendTotal(m.spend)}</b>` : `<b data-n="${m.spent}" data-f="usd">${stUsd(m.spent)}</b>`}<em>за ${m.daysPassed} ${plural(m.daysPassed, "день", "дня", "дней")}</em><span class="to">Журнал →</span></button>
      <button data-mk="forecast"><span>Прогноз на месяц</span><b data-n="${m.forecast}" data-f="usd">${stUsd(m.forecast)}</b><em>по среднему прошедших дней</em></button>
      <button data-mk="limit"><span>Лимит месяца</span><b>${hasLim ? stUsd(lim) : "не задан"}</b><em>${hasLim ? `осталось ${stUsd(Math.max(0, lim - m.spent))}` : "потяните шкалу ниже"}</em></button>
      ${!m.spend && (m.unpriced || m.uncounted) ? `<button data-mk="unknown"><span>Не вошло в расход</span><b>${stNum(m.unpriced + m.uncounted)}</b><em>${m.unpriced ? `без цены ${m.unpriced}` : ""}${m.unpriced && m.uncounted ? " · " : ""}${m.uncounted ? `без счета ${m.uncounted}` : ""}</em></button>` : ""}</div>
    ${stSpendSummary(m.spend)}
    ${warn ? `<div class="st-warn" role="status">${esc(warn)}</div>` : ""}
    <div class="st-panel"><div class="st-hd"><div><h3>Расход против лимита</h3><div class="st-sub">потяните метку лимита по шкале или впишите число; метка 80% — порог предупреждения</div></div>
      <div class="st-limit-in"><label>лимит, $ <input id="st-lim" inputmode="decimal" value="${esc(m.limit || "")}" placeholder="нет"></label><button class="st-chip" id="st-lim-save">Сохранить</button>${hasLim ? '<button class="st-chip" id="st-lim-off">Снять</button>' : ""}</div></div>
      <div class="st-scale" id="st-scale"></div><div id="st-c6"></div></div>
    <div class="st-grid"><div class="st-panel"><h3>Расход по назначениям</h3><div class="st-sub">нажмите — Журнал с этим назначением</div>${m.purposes.length ? `<div class="st-hbars">${m.purposes.map((p, i) => `<button data-mp="${i}"><span>${stSw(ST_COLORS[p.id] || "--z-faint")}${esc(p.title)}</span><i style="width:${m.spent && p.cost ? Math.max(2, (p.cost / m.spent) * 100) : 0}%;background:${stCss(ST_COLORS[p.id] || "--z-faint")}"></i><span>${p.spend ? stSpendTotal(p.spend) : stUsd(p.cost)}</span>${stSpend(p.spend)}</button>`).join("")}</div>` : `<div class="st-sub">В ${mon} вызовов нет.</div>`}</div>
      <div class="st-panel"><h3>Где сэкономить</h3>${tips.length ? `<div class="st-tips">${tips.map((x, i) => `<div>${esc(x.text)}${x.act ? ` <button class="st-chip" data-tip-a="${i}">${esc(x.act)}</button>` : ""}${x.f ? ` <button class="st-chip" data-tip-i="${i}">Журнал →</button>` : ""}</div>`).join("")}</div>` : `<div class="st-sub">Подсказок нет: расход ровный.</div>`}</div></div>
    <div class="st-panel"><h3>Расход по чатам</h3><div class="st-sub">чаты за ${esc(mon)} в порядке убывания расхода; доля — от всего расхода месяца, остальное — вызовы вне чатов (разбор, портрет); нажмите — Журнал этого чата</div>${chats.length ? `<div class="st-hbars chats">${chats.map((c, i) => `<button data-mc="${i}" title="${esc(c.title)}: ${c.spend ? stSpendTotal(c.spend) : stUsd(c.cost)}, ${c.calls} ${plural(c.calls, "вызов", "вызова", "вызовов")}"><span>${esc(c.title)}</span><i style="width:${c.cost ? Math.max(2, c.share * 100) : 0}%;background:${stCss("--z-accent")}"></i><span>${c.spend ? stSpendTotal(c.spend) : stUsd(c.cost)}${c.cost > 0 ? ` · ${Math.round(c.share * 100)}%` : ""}</span>${stSpend(c.spend)}</button>`).join("")}</div>` : `<div class="st-sub">В ${mon} расхода по чатам нет.</div>`}</div>
    <div class="st-panel"><h3>Тарифы моделей</h3><div class="st-sub">Вход и выход — базовые тарифы за миллион токенов. У каталога бывают отдельные ставки за кеш и длинный контекст. Ваша ставка заменяет тариф каталога для оценок. Чтобы вернуть тариф каталога, очистите оба поля и сохраните. Факт останется прежним.${m.priceNote ? ` <b>${esc(m.priceNote)}</b>` : ""}</div>
      <div style="overflow-x:auto"><table class="st-table"><thead><tr><th>Модель</th><th class="n">Вызовов</th><th class="n">Расход</th><th class="n"${mkTip("Входной тариф", "Сколько стоит миллион токенов вопроса и контекста. Сумма за один вызов видна в Журнале.")}>Вход, $/млн</th><th class="n"${mkTip("Выходной тариф", "Сколько стоит миллион токенов ответа. Оценка учитывает обе ставки.")}>Выход, $/млн</th><th>Тариф</th><th></th></tr></thead><tbody>${m.models.map((x, i) => `<tr data-mi="${i}"><td><button class="st-go st-model-log" type="button" data-model-spend="${i}"${mkTip("Открыть журнал модели", "Показать вызовы этой модели за месяц по тому же маршруту.")}>${esc(x.id)}</button>${x.priceScope ? ` <small class="st-sub">· ${esc(x.priceScope)}</small>` : ""}</td><td class="n">${stNum(x.calls)}</td><td class="n">${x.spend ? stSpendTotal(x.spend) : x.priced ? stUsd(x.cost) : "—"}${stSpend(x.spend)}</td>
        ${x.priceable ? `<td class="n"><input class="st-price" data-pin="${i}"${mkTip("Тариф на вход", "Доллары за миллион входных токенов. Пустое поле подставит текущую ставку, если заполнен выход.")} aria-label="Вход, $ за миллион токенов · ${esc(x.id)}" value="${esc(x.source === "своя" ? x.in : "")}" placeholder="${esc(x.in || "нет")}" inputmode="decimal"></td><td class="n"><input class="st-price" data-pout="${i}"${mkTip("Тариф на выход", "Доллары за миллион токенов ответа. Очистите оба поля, чтобы вернуться к каталогу.")} aria-label="Выход, $ за миллион токенов · ${esc(x.id)}" value="${esc(x.source === "своя" ? x.out : "")}" placeholder="${esc(x.out || "нет")}" inputmode="decimal"></td>
        <td>${stTariffLabel(x)}</td><td><button class="st-chip" data-psave="${i}">Сохранить</button></td>` : `<td colspan="4" class="st-sub">тариф по токенам неприменим</td>`}</tr>`).join("")}</tbody></table></div></div>`;
  const reload = async () => { st.money = null; await stMoney(host); if (!stReduce()) stCount(host); };
  const setLimit = async (v) => { try { await native().SetSpendLimit(v); showError(""); } catch (e) { showError("Лимит не сохранен: " + errText(e)); } await reload(); };
  $("#st-lim-save").addEventListener("click", () => setLimit($("#st-lim").value.trim()));
  $("#st-lim").addEventListener("keydown", (e) => e.key === "Enter" && setLimit($("#st-lim").value.trim()));
  if ($("#st-lim-off")) $("#st-lim-off").addEventListener("click", () => setLimit(""));
  host.querySelectorAll('[data-mk="forecast"], [data-mk="limit"]').forEach((b) => b.addEventListener("click", () => $("#st-lim").focus()));
  host.querySelector('[data-mk="spent"]').addEventListener("click", () => toLog({}, `«Потрачено в ${mon}» в Деньгах`));
  host.querySelectorAll("[data-mc]").forEach((b) => b.addEventListener("click", () => { const c = chats[+b.dataset.mc]; toLog({ chat: c.id }, `чат «${c.title}» в Деньгах`); }));
  host.querySelectorAll("[data-mp]").forEach((b) => b.addEventListener("click", () => { const p = m.purposes[+b.dataset.mp]; toLog({ purpose: p.id }, `«${p.title}» в Деньгах`); }));
  host.querySelectorAll("[data-tip-i]").forEach((b) => b.addEventListener("click", () => { const x = tips[+b.dataset.tipI]; toLog(x.f, x.why); }));
  host.querySelectorAll("[data-tip-a]").forEach((b) => b.addEventListener("click", () => tips[+b.dataset.tipA].run()));
  host.querySelectorAll("[data-model-spend]").forEach((b) => b.addEventListener("click", () => {
    const x = m.models[+b.dataset.modelSpend];
    toLog({ model: x.id, logIDs: x.logIDs, route: x.route, reportingModel: x.id }, `модель ${x.id} в Деньгах`);
  }));
  host.querySelectorAll("[data-psave]").forEach((b) => b.addEventListener("click", async () => {
    const i = +b.dataset.psave, x = m.models[i];
    let pin = host.querySelector(`[data-pin="${i}"]`).value.trim(), pout = host.querySelector(`[data-pout="${i}"]`).value.trim();
    // Заполнена одна сторона — другая берется из нынешней цены (ее и показывает подсказка поля).
    if (pin || pout) { pin = pin || x.in; pout = pout || x.out; }
    b.disabled = true;
    try {
      await native().SetModelPrice(x.priceKey || x.id, pin, pout);
      invalidateChatCost();
      showError("");
      toast("Сохранено", ` · тариф ${x.id}`);
    } catch (e) { b.disabled = false; showError("Тариф не сохранён: " + errText(e)); return; }
    // stLoad обновит вызовы и сам вызовет stMoney, если вкладка еще открыта.
    stResetPrices();
    await stLoad();
  }));
  stScale($("#st-scale"), m, lim, setLimit);
  stMonthChart($("#st-c6"), m, lim);
}

function stTariffLabel(x) {
  if (x.catalogPricing === "tiered") return `<span${mkTip("Ступенчатый тариф", "Каталог выбирает тариф по входным токенам одного вызова. Оценка в журнале учитывает подходящую ступень.")}>Каталог · ступени</span>`;
  if (x.catalogPricing === "cache") return `<span${mkTip("Тариф с кешем", "Каталог задаёт отдельные цены чтения и записи кеша. Для оценки нужны счётчики этих токенов.")}>Каталог · кеш</span>`;
  if (x.catalogPricing === "incomplete") return `<span${mkTip("Неполный тариф", "Каталог не передал все ставки для расчёта. В журнале цена останется неизвестной, пока её не пришлёт провайдер или вы не зададите свой тариф.")}>Каталог · неполный тариф</span>`;
  return esc(x.source || "") || '<span class="st-pill bad">нет тарифа</span>';
}

// stScale is the month's spend against the limit; метку лимита тянут мышью.
function stScale(host, m, lim, setLimit) {
  const top = Math.max(lim, m.forecast, m.spent, 1) * 1.25, pct = (v) => Math.min(100, (v / top) * 100);
  const round = (v) => (top > 20 ? String(Math.round(v)) : (Math.round(v * 10) / 10).toString());
  host.innerHTML = `<div class="st-track"><i class="fill${lim && stLimitComparison(m, 80n) >= 0 ? " hot" : ""}" style="width:${pct(m.spent)}%"></i><i class="fc" style="left:${pct(m.forecast)}%" title="прогноз ${stUsd(m.forecast)}"></i>
      ${lim ? `<i class="p80" style="left:${pct(lim * 0.8)}%"></i>` : ""}<button class="lim" id="st-lim-h" style="left:${pct(lim)}%" aria-label="Лимит месяца ${lim ? stUsd(lim) : "не задан"}; потяните"><span>${lim ? stUsd(lim) : "лимит"}</span></button></div>
    <div class="st-legend"><span>${stSw("--z-accent")}${m.spend ? "факт + оценка " + stSpendTotal(m.spend) : "потрачено " + stUsd(m.spent)}</span><span><i class="st-sw st-fc"></i>прогноз ${stUsd(m.forecast)}</span>${lim ? `<span><i class="st-sw st-p80"></i>80% лимита — ${stUsd(lim * 0.8)}</span>` : ""}<span>шкала до ${stUsd(top)}</span></div>`;
  const h = $("#st-lim-h"), track = host.querySelector(".st-track");
  let val = lim, moved = false;
  h.addEventListener("pointerdown", (e) => { h.setPointerCapture(e.pointerId); h.dataset.drag = "1"; moved = false; });
  h.addEventListener("pointercancel", () => { delete h.dataset.drag; stScale(host, m, lim, setLimit); }); // прерванная протяжка — метка на место
  h.addEventListener("pointermove", (e) => {
    if (!h.dataset.drag) return;
    const r = track.getBoundingClientRect(), k = Math.max(0, Math.min(1, (e.clientX - r.left) / r.width));
    val = +round(k * top);
    moved = true;
    h.style.left = k * 100 + "%";
    h.querySelector("span").textContent = stUsd(val);
  });
  h.addEventListener("pointerup", () => { if (!h.dataset.drag) return; delete h.dataset.drag; if (moved) setLimit(val > 0 ? String(val) : ""); }); // щелчок без протяжки лимит не переписывает
}

// stMonthChart is the cumulative spend by day with the forecast and the limit.
function stMonthChart(host, m, lim) {
  const W = 1040, H = 170, L = 46, R = 8, T = 10, B = 22, n = m.daysInMonth;
  const svg = stEl("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": "расход месяца нарастающим итогом" }); host.appendChild(svg);
  let a = 0; const cum = m.days.map((v) => (a += v));
  const max = Math.max(lim, m.forecast, a, 0.01) * 1.1, x = (i) => L + ((W - L - R) * i) / Math.max(1, n - 1), y = (v) => T + (H - T - B) * (1 - v / max);
  for (let k = 0; k <= 3; k++) { const v = (max / 1.1) * k / 3; stEl("line", { x1: L, x2: W - R, y1: y(v), y2: y(v), stroke: stCss("--z-rule") }, svg); stEl("text", { x: L - 6, y: y(v) + 3, "text-anchor": "end" }, svg).textContent = stUsd(v); }
  [1, 10, 20, n].forEach((d) => { stEl("text", { x: x(d - 1), y: H - 5, "text-anchor": "middle" }, svg).textContent = d; });
  if (lim) { stEl("line", { x1: L, x2: W - R, y1: y(lim), y2: y(lim), stroke: stCss("--z-lvl-warn") || stCss("--z-bad"), "stroke-dasharray": "5 4" }, svg); stEl("text", { x: W - R, y: y(lim) - 4, "text-anchor": "end" }, svg).textContent = "лимит " + stUsd(lim); }
  const g = stEl("g", { class: "st-draw" }, svg);
  if (cum.length) {
    stEl("path", { d: "M" + cum.map((v, i) => `${x(i)},${y(v)}`).join("L") + `L${x(cum.length - 1)},${y(0)}L${x(0)},${y(0)}Z`, fill: stCss("--z-accent"), "fill-opacity": 0.2 }, g);
    stEl("path", { d: "M" + cum.map((v, i) => `${x(i)},${y(v)}`).join("L"), fill: "none", stroke: stCss("--z-accent"), "stroke-width": 2 }, g);
    stEl("path", { d: `M${x(cum.length - 1)},${y(a)}L${x(n - 1)},${y(m.forecast)}`, fill: "none", stroke: stCss("--z-accent"), "stroke-width": 1.4, "stroke-dasharray": "3 4" }, g);
  }
  requestAnimationFrame(() => requestAnimationFrame(() => g.classList.add("in")));
  svg.addEventListener("pointermove", (e) => {
    const r = svg.getBoundingClientRect(), i = Math.max(0, Math.min(n - 1, Math.round((((e.clientX - r.left) / r.width) * W - L) / ((W - L - R) / Math.max(1, n - 1)))));
    stTip(e.clientX, e.clientY, `<div class="t">${i + 1} число</div>` + (i < cum.length ? stRow("--z-accent", "За день", m.daySpend?.[i] ? stSpendTotal(m.daySpend[i]) : stUsd(m.days[i])) + stSpend(m.daySpend?.[i]) + stRow("--z-accent", "С начала месяца", stUsd(cum[i])) : stRow("--z-faint", "Прогноз к этому дню", stUsd(a + ((m.forecast - a) * (i + 1 - cum.length)) / Math.max(1, n - cum.length)))));
  });
  svg.addEventListener("pointerleave", stTipHide);
}

const ST_SCREENS = { pulse: stPulse, feed: stFeed, heat: stHeat, money: stMoney, log: stLog };

// --- Доступы (#494) -------------------------------------------------------------
// Закрытое хранилище — черный сейф (решение владельца 07.11); Touch ID
// открывает (помощник kb-auth), внутри список и карточка, продукт своим цветом.
// Пароль — только по Touch ID, каждый раз: показать на 30 с или скопировать
// (буфер со скрытой пометкой, стирается через 30 с). Само закрывается без дела —
// время в «Оформление → Доступы». Состояние — в state.ac: showModule зовет
// acLeave раньше, чем дойдет до этих строк.
state.ac = { open: false, busy: false, draft: {}, editing: "", confirmDel: "", list: [], q: "", env: "", sel: "", shown: {}, adding: false, left: 0, idle: 0, timers: {},
  // Машины (#549): рядом с учетками, тот же замок и Touch ID.
  mode: "acc", machines: [], msel: "", madding: false, mediting: "", mdraft: {}, mconfirm: "", mshown: {}, scan: null };
const AC_HUES = ["--z-sp4", "--z-sp2", "--z-src-violet", "--z-sp6", "--z-sp5", "--z-sp1", "--z-sp3"];
const AC_GRADS = { spectrum: "Спектр DVK", gold: "Золото", ice: "Лед", dusk: "Закат", mono: "Без цвета" };
const AC_NAMES = ["Хранилище", "Шифр", "Сейф", "Ключи"];
// Цвет плашки логина (владелец 09.11: плашка должна выделяться и настраиваться по цветам).
const AC_LOGIN_COLORS = { accent: ["Акцент", ""], gold: ["Золото", "#e8b04a"], green: ["Зеленый", "#5fc98a"], ice: ["Лед", "#5aa9e6"], violet: ["Фиолет", "#9b7cff"], pink: ["Розовый", "#e8688f"], custom: ["Свой цвет", ""] };
const AC_HEX = /^#[0-9a-fA-F]{6}$/;
function acLoginColor() {
  const l = state.accents.look || {}, id = AC_LOGIN_COLORS[l["login-color"]] ? l["login-color"] : "accent";
  const hex = AC_HEX.test(l["login-hex"] || "") ? l["login-hex"] : "#e8b04a";
  return { id, hex, css: id === "custom" ? hex : AC_LOGIN_COLORS[id][1] };
}
function acLoginApply() { const c = acLoginColor(); if (c.css) document.body.style.setProperty("--ac-login", c.css); else document.body.style.removeProperty("--ac-login"); }
const AC_LOCKS = [["1", "1 мин"], ["3", "3 мин"], ["5", "5 мин"], ["never", "никогда"]];
const acLook = () => {
  const l = state.accents.look || {};
  return { name: l["vault-name"] || "Хранилище", grad: l["vault-grad"] || "spectrum", anim: l["vault-anim"] || "full", lock: l["vault-lock"] || "5" };
};
const acLockSec = () => { const v = acLook().lock; return v === "never" ? 0 : Math.max(1, Math.min(1440, +v || 5)) * 60; };
const acWait = (ms) => new Promise((r) => setTimeout(r, matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : ms));
const acFmt = (s) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;

async function openAccess() {
  const ac = state.ac;
  if (ac.open) await acLoad();
  acRender();
}
// Уход с вкладки запирает хранилище и стирает показанный пароль из разметки:
// скрытая секция иначе держала бы его, пока вкладку не откроют снова.
function acLeave() {
  $("#ac-error").hidden = true;
  const ac = state.ac;
  if (!ac || !ac.open) return;
  acClose();
}
let acLoadSeq = 0;
async function acLoad() {
  const ac = state.ac, query = ac.q, seq = ++acLoadSeq;
  const current = () => seq === acLoadSeq && ac.q === query;
  const api = native();
  // Ошибка чтения не означает, что в хранилище нет записей.
  const read = async method => {
    try {
      if (typeof api?.[method] !== "function") return null;
      const rows = await api[method](query);
      if (rows == null) return [];
      return Array.isArray(rows) ? rows : null;
    } catch { return null; }
  };
  const list = await read("AccessList");
  if (!current()) return false;
  const machines = api?.MachineList ? await read("MachineList") : [];
  if (!current()) return false;
  Object.assign(ac, { list: list || [], machines: machines || [], listFailed: !list, machinesFailed: !machines });
  const failure = acLoadFailure();
  if (failure && !$("#access-view").hidden) toast(failure, "", null, "bad");
  return true;
}
function acVaultHTML() {
  const L = acLook();
  const ticks = Array.from({ length: 36 }, (_, i) => { const a = (i * 10 * Math.PI) / 180, r1 = i % 3 ? 55 : 51; return `<line x1="${66 + Math.cos(a) * r1}" y1="${66 + Math.sin(a) * r1}" x2="${66 + Math.cos(a) * 58}" y2="${66 + Math.sin(a) * 58}"/>`; }).join("");
  return `<div class="vault-stage">
    <div class="vault g-${esc(L.grad)} anim-${esc(L.anim)}" id="vault" aria-label="Хранилище «${esc(L.name)}», заперто">
      <div class="shell"></div><div class="inside"></div>
      <div class="door"><div class="face"></div>
        <i class="hinge" style="top:22%"></i><i class="hinge" style="bottom:22%"></i>
        <span class="plate"><span>${esc(L.name)}</span></span>
        <div class="dial"><svg viewBox="0 0 132 132" aria-hidden="true"><g class="ticks">${ticks}</g>
          <g class="grip"><line class="spoke" x1="66" y1="30" x2="66" y2="46"/><line class="spoke" x1="66" y1="86" x2="66" y2="102"/><line class="spoke" x1="30" y1="66" x2="46" y2="66"/><line class="spoke" x1="86" y1="66" x2="102" y2="66"/><circle class="hub" cx="66" cy="66" r="15"/><circle cx="66" cy="66" r="4" fill="#08080a"/></g></svg></div>
        <i class="handle"></i>
        <span class="lamp"><i class="ac-led" id="ac-led"></i><span id="ac-lamp">заперто</span></span>
      </div>
    </div>
    <div class="vault-cap"><h3>${esc(L.name)}</h3>
      <span class="muted">Карточки доступов видны поиску и агенту; пароли — только по Touch ID.</span>
      <div class="btns"><button class="ac-btn pri" data-ac="open">Открыть · Touch ID</button></div></div>
  </div>`;
}
function acCardHTML(c) {
  const ac = state.ac, open = ac.shown[c.id];
  const row = (t, v) => (v ? `<dt>${t}</dt><dd>${esc(v)}</dd>` : "");
  return `<div class="ac-card" style="--c:var(${AC_HUES[acProducts().indexOf(c.product) % AC_HUES.length]})">
    <div class="crumb"><i class="ac-sw"></i>продукт</div>
    <h3>${esc(c.product)} <span class="ac-env ${esc(c.env)}">${esc(c.envName)}</span></h3>
    <dl class="ac-kv">
      <dt>${c.kind === "key" ? "название" : "логин"}</dt><dd><code class="ac-login" title="${c.kind === "key" ? "Как называется ключ" : "Это имя пользователя для входа"}">${esc(c.login)}</code></dd>
      <dt>${c.kind === "key" ? "ключ" : "пароль"}</dt><dd><div class="ac-secret"><code class="${open ? "open" : ""}">${open ? esc(open.pw) : "••••••••••••"}</code>
        <button class="ac-btn" data-ac="${open ? "hide" : "show"}" data-id="${esc(c.id)}">${open ? "Скрыть" : "Показать · Touch ID"}</button>
        <button class="ac-btn pri" data-ac="copy" data-id="${esc(c.id)}">Скопировать на 30 с</button>
        ${open ? `<span class="ac-cd" data-cd="${esc(c.id)}">скроется через ${open.left} с</span>` : ""}</div></dd>
      ${row("адрес", c.url)}${row("хост", c.host)}${row("роль", c.role)}${row("права", c.rights)}${row("выдал", [c.issuedBy, c.issuedAt].filter(Boolean).join(", "))}${row("заметка", c.note)}</dl>
    <div class="ac-note">${c.kind === "key" ? "Ключ" : "Пароль"} — в Связке ключей этого Мака; агенту через MCP уходит только карточка, без ${c.kind === "key" ? "ключа" : "пароля"} и заметки.
      ${ac.confirmDel === c.id ? `<span class="ac-del">Снять доступ ${esc(c.login)}? ${c.kind === "key" ? "Ключ" : "Пароль"} уйдет из Связки, это не отменить. <button class="ac-btn" data-ac="del-yes" data-id="${esc(c.id)}">Да, снять · Touch ID</button> <button class="ac-btn" data-ac="del-no">Нет</button></span>`
        : `<button class="ac-btn" data-ac="edit" data-id="${esc(c.id)}" title="Поменять адрес, заметку или пароль">Изменить</button> <button class="ac-btn ac-del-btn" data-ac="del" data-id="${esc(c.id)}">Удалить</button>`}</div></div>`;
}
const acProducts = () => [...new Set(state.ac.list.map((c) => c.product))];
function acAddHTML() {
  // Черновик живет в state.ac.draft: перерисовка (фильтр среды, поиск) не стирает набранное. Пароль в
  // состояние не кладется: он остается только в поле и после перерисовки вводится заново.
  const d = state.ac.draft, key = state.ac.mode === "key";
  const f = (k, t, type = "text") => `<label>${t}<input name="${k}" type="${type}" autocomplete="off" spellcheck="false"${k !== "password" && d[k] ? ` value="${esc(d[k])}"` : ""}></label>`;
  const env = (v, t) => `<option value="${v}"${(d.env || "prod") === v ? " selected" : ""}>${t}</option>`;
  return `<form class="ac-add" id="ac-add">
    ${f("product", "продукт (куда доступ)")}<label>среда<select name="env">${env("prod", "прод")}${env("stage", "стенд")}${env("test", "тест")}${env("dev", "dev")}</select></label>
    ${key ? `<input type="hidden" name="kind" value="key">${f("login", "название ключа (чтобы различать)")}${f("rights", "права")}${f("issuedBy", "кто выдал")}${f("issuedAt", "когда выдан", "date")}${f("url", "адрес (необязательно)")}${f("note", "заметка (видна только в окне)")}${f("password", "ключ (секрет)", "password")}`
    : `${f("login", "логин (имя для входа)")}${f("url", "адрес (ссылка для входа)")}${f("host", "хост (сервер или IP)")}${f("role", "роль")}${f("rights", "права")}${f("issuedBy", "кто выдал")}${f("issuedAt", "когда выдан", "date")}${f("note", "заметка (видна только в окне)")}
    ${f("password", "пароль", "password")}`}
    <div class="ac-acts"><button type="button" class="ac-btn" data-ac="add-cancel">Отмена</button><button class="ac-btn pri" type="submit">Сохранить</button></div></form>`;
}
// Правка доступа: можно исправить и продукт, среду, логин (ошибся при вводе): адрес карточки пересчитается,
// пароль в Связке переедет сам. Пароль необязателен: пусто — прежний остается. Поля держит черновик.
function acEditHTML(c) {
  const d = state.ac.draft, key = c.kind === "key", v = (k, cur) => esc(d[k] !== undefined ? d[k] : cur || "");
  const f = (k, t, cur, type = "text") => `<label>${t}<input name="${k}" type="${type}" value="${v(k, cur)}" autocomplete="off" spellcheck="false"></label>`;
  const env = d.env !== undefined ? d.env : c.env;
  const opt = (val, t) => `<option value="${val}"${env === val ? " selected" : ""}>${t}</option>`;
  return `<form class="ac-add ac-edit" id="ac-edit" data-id="${esc(c.id)}">
    <p class="ac-edit-who">${key ? "Изменить ключ. Если поправить продукт, среду или название, карточка и ключ перенесутся сами." : "Изменить доступ. Если поправить продукт, среду или логин, карточка и пароль перенесутся сами."}</p>
    ${f("product", "продукт (куда доступ)", c.product)}<label>среда<select name="env">${opt("prod", "прод")}${opt("stage", "стенд")}${opt("test", "тест")}${opt("dev", "dev")}</select></label>${f("login", key ? "название ключа" : "логин (имя для входа)", c.login)}
    ${f("url", key ? "адрес (необязательно)" : "адрес (ссылка для входа)", c.url)}${key ? "" : f("host", "хост (сервер или IP)", c.host) + f("role", "роль", c.role)}${f("rights", "права", c.rights)}
    ${f("issuedBy", "кто выдал", c.issuedBy)}${f("issuedAt", "когда выдан", c.issuedAt, "date")}${f("note", "заметка (видна только в окне)", c.note)}
    ${f("password", key ? "новый ключ (пусто — не менять)" : "новый пароль (пусто — не менять)", "", "password")}
    <div class="ac-acts"><button type="button" class="ac-btn" data-ac="edit-cancel">Отмена</button><button class="ac-btn pri" type="submit">Сохранить · Touch ID</button></div></form>`;
}
function acLoadFailure() {
  const ac = state.ac;
  if (ac.mode === "mach") return ac.machinesFailed ? "Не удалось загрузить список машин" : "";
  if (!ac.listFailed) return "";
  return ac.mode === "key" ? "Не удалось загрузить ключи" : "Не удалось загрузить учетные записи";
}

function acEmptyGrid(label, addLabel) {
  const failure = acLoadFailure();
  if (failure) return `<div class="ac-grid">
    <div class="ac-list" role="region" aria-label="${label}"><div class="ac-card"><b>${label}</b></div></div>
    <div class="ac-card" role="alert">
      <b style="color:var(--z-bad)">${failure}</b>
      <span class="muted">Попробуйте еще раз. Если список не появится, перезапустите DVK Desktop.</span>
      <div class="ac-acts"><button type="button" class="ac-btn" data-ac="retry-list">Повторить</button></div>
    </div>
  </div>`;
  const { env, q } = state.ac;
  const message = env ? "В этой среде нет совпадений" : q ? "По запросу ничего не найдено" : "Список пока пуст";
  const hint = env ? "Выберите другую среду или покажите все." : q ? "Измените запрос в строке поиска." : `Нажмите «${addLabel}», чтобы создать первую запись.`;
  return `<div class="ac-grid">
    <div class="ac-list" role="region" aria-label="${label}"><div class="ac-card">
      <b>${label}</b>${env ? '<button class="ac-btn" data-ac="reset-env">Все среды</button>' : ""}
    </div></div>
    <div class="ac-card" role="status"><b>${message}</b><span class="muted">${hint}</span></div>
  </div>`;
}

// Хвост экрана учеток: форма, список и карточка (как было до машин).
function acAccTailHTML(ac, list, cur, groups) {
  const key = ac.mode === "key";
  return `${ac.adding ? acAddHTML() : ""}${ac.editing && cur && cur.id === ac.editing ? acEditHTML(cur) : ""}
    ${list.length ? `<div class="ac-grid"><div class="ac-list" role="listbox" aria-label="Доступы">${groups}</div>${acCardHTML(cur)}</div>` : acEmptyGrid(key ? "Ключи" : "Учетки", key ? "Добавить ключ" : "Добавить доступ")}`;
}
function acInsideHTML() {
  const ac = state.ac, L = acLook(), sec = acLockSec();
  const list = ac.list.filter((c) => (ac.mode === "key") === (c.kind === "key") && (!ac.env || c.env === ac.env));
  const cur = list.find((c) => c.id === ac.sel) || list[0];
  const prods = acProducts();
  const groups = [...new Set(list.map((c) => c.product))].map((p) => {
    const items = list.filter((c) => c.product === p), n = items.length;
    return `<div class="ac-grp" style="--c:var(${AC_HUES[prods.indexOf(p) % AC_HUES.length]})"><div class="ac-gh"><b>${esc(p)}</b><span class="n">${ac.mode === "key" ? `${n} ${plural(n, "ключ", "ключа", "ключей")}` : `${n} ${plural(n, "доступ", "доступа", "доступов")}`}</span></div>
      ${items.map((c) => `<button class="ac-acc" data-ac="sel" data-id="${esc(c.id)}" aria-selected="${cur && c.id === cur.id}"><span><i class="ac-lbl">${c.kind === "key" ? "ключ" : "логин"}</i> ${esc(c.login)}</span><span class="ac-env ${esc(c.env)}">${esc(c.envName)}</span><small>${esc(c.role || c.url || c.host || c.rights || c.issuedBy)}</small></button>`).join("")}</div>`;
  }).join("");
  return `<div class="ac-inside">
    <div class="ac-meta"><span class="mini"><i class="ac-led on"></i>«${esc(L.name)}» открыто</span>
      <span class="mini">${sec ? `закроется через <b id="ac-idle">${acFmt(ac.left)}</b> без дела` : "само не закрывается"} <button class="ac-btn" data-ac="close">Закрыть</button></span></div>
    <div class="ac-find"><input id="ac-q" type="search" placeholder="найти доступ: продукт, среда, логин, роль, адрес" value="${esc(ac.q)}" autocomplete="off" spellcheck="false">
      ${["", "prod", "stage", "test", "dev"].map((e) => `<button class="look-chip" data-ac="env" data-env="${e}" aria-pressed="${ac.env === e}">${e ? { prod: "прод", stage: "стенд", test: "тест", dev: "dev" }[e] : "все"}</button>`).join("")}
      ${acModeHTML()}<button class="ac-btn pri" data-ac="${ac.mode === "mach" ? "madd" : "add"}">${(ac.mode === "mach" ? ac.madding : ac.adding) ? "Свернуть форму" : ac.mode === "mach" ? "Добавить машину" : ac.mode === "key" ? "Добавить ключ" : "Добавить доступ"}</button></div>
    ${ac.mode === "mach" ? acMachTailHTML() : acAccTailHTML(ac, list, cur, groups)}
  </div>`;
}
function acRender() {
  const ac = state.ac;
  $("#ac-body").innerHTML = ac.open ? acInsideHTML() : acVaultHTML();
  if (ac.open && document.activeElement && document.activeElement.id !== "ac-q") { /* фокус не трогаем */ }
}
async function acOpen() {
  const ac = state.ac;
  if (ac.busy) return;
  if (!native() || !native().AccessOpen) { showError("Доступы работают в окне приложения."); return; }
  ac.busy = true;
  try { await native().AccessOpen(); }
  catch (e) {
    ac.busy = false;
    const v = $("#vault"); v.classList.remove("shake"); void v.offsetWidth; v.classList.add("shake");
    showError(errText(e));
    return;
  }
  const L = acLook(), k = L.anim === "none" ? 0 : L.anim === "short" ? 0.4 : 1, v = $("#vault");
  $("#ac-lamp").textContent = "открываю"; v.classList.add("spin"); await acWait(750 * k);
  v.classList.add("unbolt"); $("#ac-led").classList.add("on"); $("#ac-lamp").textContent = "открыто"; await acWait(420 * k);
  v.classList.add("open"); await acWait(900 * k);
  await acLoad();
  Object.assign(ac, { open: true, busy: false, left: acLockSec() });
  acIdleStart();
  acRender();
}
function acClose() {
  clearTimeout(acQT);
  acLoadSeq++;
  const ac = state.ac;
  for (const id of Object.keys(ac.shown)) { clearInterval(ac.timers[id]); delete ac.shown[id]; }
  clearInterval(ac.idle);
  for (const id of Object.keys(ac.mshown)) { clearInterval(ac.timers["m:" + id]); delete ac.mshown[id]; }
  Object.assign(ac, { open: false, adding: false, editing: "", draft: {}, confirmDel: "", list: [], machines: [], madding: false, mediting: "", mdraft: {}, mconfirm: "", scan: null });
  if (native() && native().AccessClose) native().AccessClose().catch(() => {});
  acRender();
}
function acIdleStart() {
  const ac = state.ac;
  clearInterval(ac.idle);
  if (!acLockSec()) return;
  ac.idle = setInterval(() => {
    ac.left--;
    const el = $("#ac-idle"); if (el) el.textContent = acFmt(ac.left);
    if (ac.left <= 0) acClose();
  }, 1000);
}
// Любое действие на экране доступов откладывает автозакрытие.
for (const ev of ["click", "keydown", "input"]) $("#access-view").addEventListener(ev, (e) => {
  if (state.ac.open) state.ac.left = acLockSec();
  if (!e.target.closest("#ac-error")) $("#ac-error").hidden = true; // прежняя ошибка снимается следующим действием, «Подробнее» ее не трогает
}, true);
// ---- Машины (#549) --------------------------------------------------------------------------------------
// Сервер, на котором лежит много проектов: не учетка на стенде, а хост, порт, способ входа, цепочка через
// бастион и список проектов. Пароль (при входе по паролю) — в Связке, только по Touch ID; агенту через MCP
// уходит карточка без пароля, пути ключа, подсказки про токен и заметки. Скан читает проекты по ssh.
const MA_AUTH = { password: "Пароль", key: "Ключ ssh", token: "Сертификат или токен" };
function acModeHTML() {
  const modes = [["acc", "Учетки"], ["key", "Ключи"], ...(native().MachineList ? [["mach", "Машины"]] : [])]; // сборка без машин: «Ключи» остаются
  return `<span class="ac-seg" role="group" aria-label="Что показывать">${modes
    .map(([k, t]) => `<button class="look-chip" data-ac="mode" data-mode="${k}" aria-pressed="${state.ac.mode === k}">${t}</button>`).join("")}</span>`;
}
const maProjectsText = (m) => ((m && m.projects) || []).map((p) => [p.name, p.path, p.port, p.what].join(" | ").replace(/( \| )+$/, "")).join("\n");
// «имя | путь | порт | что это», по строке на проект; лишнее после четвертой черты остается в «что это».
function maParseProjects(text) {
  return text.split("\n").map((l) => l.trim()).filter(Boolean).map((l) => { const [name, path = "", port = "", ...what] = l.split("|").map((x) => x.trim()); return { name, path, port, what: what.join(" | ") }; });
}
function acMachFormHTML(m) {
  const d = state.ac.mdraft, v = (k, cur) => esc(d[k] !== undefined ? d[k] : cur === undefined || cur === null ? "" : cur);
  const f = (k, t, cur, type = "text") => `<label>${t}<input name="${k}" type="${type}" value="${v(k, cur)}" autocomplete="off" spellcheck="false"></label>`;
  const sel = (k, t, opts, cur) => { const val = d[k] !== undefined ? d[k] : cur; return `<label>${t}<select name="${k}">${opts.map(([o, n]) => `<option value="${esc(o)}"${val === o ? " selected" : ""}>${esc(n)}</option>`).join("")}</select></label>`; };
  const others = state.ac.machines.filter((x) => !m || x.id !== m.id).map((x) => [x.id, x.name]);
  const pj = d.projects !== undefined ? d.projects : maProjectsText(m);
  return `<form class="ac-add ${m ? "ac-edit" : ""}" id="${m ? "mach-edit" : "mach-add"}" data-id="${m ? esc(m.id) : ""}">
    ${m ? `<p class="ac-edit-who">Изменить машину. Пароль пустой — прежний остается.</p>` : ""}
    ${f("name", "имя машины", m && m.name)}${f("group", "группа (папка в списке)", m && m.group)}${sel("env", "среда (необязательно)", [["", "не задана"], ["prod", "прод"], ["stage", "стенд"], ["test", "тест"], ["dev", "dev"]], m ? m.env : "")}
    ${f("host", "хост (сервер или IP)", m && m.host)}${f("port", "порт ssh (пусто — 22)", m && m.port !== 22 ? m.port : "", "number")}${f("user", "пользователь", m && m.user)}
    ${sel("auth", "как входить", [["key", "Ключ ssh"], ["password", "Пароль"], ["token", "Сертификат или токен"]], m ? m.auth : "key")}${f("keyPath", "файл ключа (только путь)", m && m.keyPath)}${sel("jump", "заходить через (бастион)", [["", "напрямую"], ...others], m ? m.jump : "")}
    ${f("tokenHint", "токен или сертификат: где взять", m && m.tokenHint)}${f("note", "заметка (видна только в окне)", m && m.note)}${f("password", "пароль (если вход по паролю)", "", "password")}
    <label class="ac-wide ac-chk"><input type="checkbox" name="scan"${m ? "" : " checked"}> просканировать после сохранения <span class="muted">по ssh только чтение, на машине ничего не меняется; нужен ключ ssh или агент, по паролю скан не работает</span></label>
    <label class="ac-wide">что на машине: проект | путь | порт | что это, по строке на проект<textarea name="projects" rows="4" spellcheck="false">${esc(pj)}</textarea></label>
    <div class="ac-acts"><button type="button" class="ac-btn" data-ac="${m ? "medit-cancel" : "madd-cancel"}">Отмена</button><button class="ac-btn pri" type="submit">Сохранить${m ? " · Touch ID" : ""}</button></div></form>`;
}
function acScanHTML(m) {
  const s = state.ac.scan;
  if (!s || s.id !== m.id) return `<div class="ac-scan idle"><button class="ac-btn pri ac-scan-go" data-ac="mscan" data-id="${esc(m.id)}"><svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="2" fill="currentColor"/><path d="M4.6 4.6a4.8 4.8 0 0 0 0 6.8M11.4 4.6a4.8 4.8 0 0 1 0 6.8M2.3 2.3a8 8 0 0 0 0 11.4M13.7 2.3a8 8 0 0 1 0 11.4" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/></svg>Сканировать машину</button><span class="muted">по ssh только чтение: проекты на машине заполнятся сами</span></div>`;
  if (s.step === "ask") return `<div class="ac-scan"><b>Скан «${esc(m.name)}»</b><p class="muted">По ssh выполнится только чтение, на машине ничего не меняется:</p><pre class="ac-plan">${s.plan.map(esc).join("\n")}</pre>
    <p class="muted">Вход по вашему ключу или агенту ssh на этом Mac; пароль не подставляется, секреты и содержимое файлов не читаются, в карточку попадают имена, пути и порты.${m.auth === "password" ? " <b>У этой машины вход по паролю, скан по паролю не работает.</b>" : ""}</p>
    <div class="ac-acts"><button class="ac-btn" data-ac="mscan-x">Отмена</button><button class="ac-btn pri" data-ac="mscan-run" data-id="${esc(m.id)}"${m.auth === "password" ? " disabled" : ""}>Запустить скан</button></div></div>`;
  if (s.step === "run") return `<div class="ac-scan run"><i class="ac-run-bar" aria-hidden="true"></i><span class="muted">Сканирую «${esc(m.name)}»…</span></div>`;
  const n = s.found.filter((f) => f.new).length;
  return `<div class="ac-scan"><b>Найдено ${s.found.length}, новых ${n}</b>
    ${s.found.length ? `<div class="ac-found">${s.found.map((f, i) => `<label><input type="checkbox" data-scan="${i}"${f.new ? " checked" : " disabled"}> <b>${esc(f.name)}</b> <span class="muted">${[f.path, f.port ? "порт " + f.port : "", f.what, f.new ? "" : "уже в списке"].filter(Boolean).map(esc).join(" · ")}</span></label>`).join("")}</div>` : `<p class="muted">Ничего не нашлось: на машине нет docker, служб, сайтов nginx и каталогов в /srv, либо нет прав на чтение.</p>`}
    <div class="ac-acts"><button class="ac-btn" data-ac="mscan-x">Закрыть</button><button class="ac-btn pri" data-ac="mscan-add" data-id="${esc(m.id)}"${n ? "" : " disabled"}>Добавить выбранные</button></div>
    <p class="muted">Повторный скан покажет только новое; то, что вы вписали или поправили, не затирается.</p></div>`;
}
function acMachCardHTML(m) {
  const ac = state.ac, open = ac.mshown[m.id], row = (t, v) => (v ? `<dt>${t}</dt><dd>${esc(v)}</dd>` : "");
  const pw = m.auth === "password" ? `<dt>пароль</dt><dd><div class="ac-secret"><code class="${open ? "open" : ""}">${open ? esc(open.pw) : m.hasPassword ? "••••••••••••" : "не задан"}</code>
    <button class="ac-btn" data-ac="${open ? "mhide" : "mshow"}" data-id="${esc(m.id)}">${open ? "Скрыть" : "Показать · Touch ID"}</button>
    <button class="ac-btn pri" data-ac="mcopy" data-id="${esc(m.id)}">Скопировать на 30 с</button>${open ? `<span class="ac-cd" data-cd="m:${esc(m.id)}">скроется через ${open.left} с</span>` : ""}</div></dd>` : "";
  const pj = (m.projects || []).length ? `<table class="ac-pj"><thead><tr><th>проект</th><th>путь</th><th>порт</th><th>что это</th></tr></thead><tbody>${(m.projects || []).map((p) => `<tr><td>${esc(p.name)}</td><td>${esc(p.path || "")}</td><td>${esc(p.port || "")}</td><td>${esc(p.what || "")}</td></tr>`).join("")}</tbody></table>` : `<p class="muted">Проектов пока нет: просканируйте машину или впишите их при правке.</p>`;
  return `<div class="ac-card" style="--c:var(--z-sp4)">
    <div class="crumb"><i class="ac-sw"></i>машина${m.group ? " · " + esc(m.group) : ""}</div>
    <h3>${esc(m.name)} ${m.env ? `<span class="ac-env ${esc(m.env)}">${esc(m.envName)}</span>` : ""}</h3>
    ${m.command ? `<div class="ac-cmd"><code>${esc(m.command)}</code><button class="ac-btn" data-ac="mcmd" data-id="${esc(m.id)}">Скопировать</button></div>` : `<p class="ac-warn">Цепочка не собирается: ${esc(m.chainError)}</p>`}
    <dl class="ac-kv"><dt>хост</dt><dd><code class="ac-login">${esc(m.host)}:${m.port}</code></dd><dt>пользователь</dt><dd>${esc(m.user)}</dd>
      <dt>вход</dt><dd>${esc(MA_AUTH[m.auth] || m.auth)}${m.jump ? ` · через ${esc((ac.machines.find((x) => x.id === m.jump) || { name: m.jump }).name)}` : ""}</dd>
      ${row("ключ", m.keyPath)}${row("где взять", m.tokenHint)}${pw}${row("заметка", m.note)}</dl>
    <h4 class="ac-sub">Что на машине</h4>${pj}${acScanHTML(m)}
    <div class="ac-note">Пароль — в Связке ключей этого Мака; агенту через MCP уходит карточка без пароля, пути ключа, подсказки про токен и заметки.
      ${ac.mconfirm === m.id ? `<span class="ac-del">Снять машину ${esc(m.name)}? Пароль уйдет из Связки, это не отменить. <button class="ac-btn" data-ac="mdel-yes" data-id="${esc(m.id)}">Да, снять · Touch ID</button> <button class="ac-btn" data-ac="mdel-no">Нет</button></span>`
        : `<button class="ac-btn" data-ac="medit" data-id="${esc(m.id)}" title="Поменять хост, вход, проекты, заметку или пароль">Изменить</button> <button class="ac-btn ac-del-btn" data-ac="mdel" data-id="${esc(m.id)}">Удалить</button>`}</div></div>`;
}
// Хвост экрана машин: форма, список слева (по группам) и карточка справа; фильтр среды и поиск работают так же.
function acMachTailHTML() {
  const ac = state.ac, list = ac.machines.filter((m) => !ac.env || m.env === ac.env);
  const cur = list.find((m) => m.id === ac.msel) || list[0];
  const gname = (m) => m.group || "Без группы", groups = [...new Set(list.map(gname))];
  const left = groups.map((g) => { const items = list.filter((m) => gname(m) === g), n = items.length;
    return `<div class="ac-grp" style="--c:var(${AC_HUES[groups.indexOf(g) % AC_HUES.length]})"><div class="ac-gh"><b>${esc(g)}</b><span class="n">${n} ${plural(n, "машина", "машины", "машин")}</span></div>
      ${items.map((m) => `<button class="ac-acc" data-ac="msel" data-id="${esc(m.id)}" aria-selected="${cur && m.id === cur.id}"><span><i class="ac-lbl">машина</i> ${esc(m.name)}</span>${m.env ? `<span class="ac-env ${esc(m.env)}">${esc(m.envName)}</span>` : ""}</button>`).join("")}</div>`; }).join("");
  return `${ac.madding ? acMachFormHTML(null) : ""}${ac.mediting && cur && cur.id === ac.mediting ? acMachFormHTML(cur) : ""}
    ${list.length ? `<div class="ac-grid"><div class="ac-list" role="listbox" aria-label="Машины">${left}</div>${acMachCardHTML(cur)}</div>` : acEmptyGrid("Машины", "Добавить машину")}`;
}
// Форма окна → то, что принимает Go: порт числом, проекты списком.
function maInput(fd) {
  const o = { ...fd, port: fd.port ? Number(fd.port) : 0, projects: maParseProjects(fd.projects || "") };
  delete o.password;
  delete o.scan;
  return o;
}
async function acMShow(id) {
  const ac = state.ac;
  try {
    const pw = await native().MachineReveal(id);
    ac.mshown[id] = { pw, left: 30 };
    clearInterval(ac.timers["m:" + id]);
    ac.timers["m:" + id] = setInterval(() => {
      const s = ac.mshown[id]; if (!s) return;
      if (--s.left <= 0) { acMHide(id); return; }
      document.querySelectorAll(`[data-cd="${CSS.escape("m:" + id)}"]`).forEach((e) => (e.textContent = `скроется через ${s.left} с`));
    }, 1000);
    acRender();
  } catch (e) { showError(errText(e)); }
}
function acMHide(id) { const ac = state.ac; clearInterval(ac.timers["m:" + id]); delete ac.mshown[id]; acRender(); }
async function acMCopyCmd(btn, id) {
  const m = state.ac.machines.find((x) => x.id === id); if (!m || !m.command) return;
  try {
    if (window.runtime && window.runtime.ClipboardSetText) { if (!(await window.runtime.ClipboardSetText(m.command))) throw new Error("буфер"); }
    else await navigator.clipboard.writeText(m.command);
    btn.textContent = "скопировано ✓";
  } catch { const r = document.createRange(); r.selectNodeContents(btn.previousElementSibling); const sel = getSelection(); sel.removeAllRanges(); sel.addRange(r); btn.textContent = "выделено — ⌘C"; }
}
// Действия машин из общего обработчика кликов; true — клик обработан здесь.
async function acMachClick(b, ac, id) {
  switch (b.dataset.ac) {
    case "mode":
      ac.mode = b.dataset.mode;
      ac.adding = false; ac.editing = ""; ac.draft = {}; ac.scan = null; ac.confirmDel = ""; ac.mconfirm = "";
      acRender();
      $('#ac-body [data-ac="mode"][aria-pressed="true"]').focus();
      break;
    case "msel": ac.msel = id; ac.mconfirm = ""; ac.mediting = ""; ac.mdraft = {}; ac.scan = null; acRender(); break;
    case "madd": ac.madding = !ac.madding; ac.mediting = ""; acRender(); if (ac.madding) $("#mach-add [name=name]").focus(); break;
    case "madd-cancel": ac.madding = false; ac.mdraft = {}; acRender(); break;
    case "medit": ac.mediting = id; ac.madding = false; ac.mconfirm = ""; ac.mdraft = {}; acRender(); $("#mach-edit [name=name]").focus(); break;
    case "medit-cancel": ac.mediting = ""; ac.mdraft = {}; acRender(); break;
    case "mshow": acMShow(id); break;
    case "mhide": acMHide(id); break;
    case "mcopy":
      try { await native().MachineCopy(id); toast("Скопировано", " · пароль машины в буфере на 30 с, менеджеры буфера его не сохранят"); }
      catch (e) { showError(errText(e)); }
      break;
    case "mcmd": acMCopyCmd(b, id); break;
    case "mdel": ac.mconfirm = id; acRender(); break;
    case "mdel-no": ac.mconfirm = ""; acRender(); break;
    case "mdel-yes":
      if (ac.deleting) break;
      ac.deleting = true; b.disabled = true;
      try {
        await native().MachineDelete(id);
        ac.mconfirm = ""; delete ac.mshown[id]; clearInterval(ac.timers["m:" + id]); ac.msel = "";
        await acLoad(); acRender();
        toast("Снято", " · машина удалена: карточка и пароль из Связки");
      } catch (err) { showError("Машина не снята: " + errText(err)); }
      finally { ac.deleting = false; }
      break;
    case "mscan":
      try { ac.scan = { id, step: "ask", plan: (await native().MachineScanPlan()) || [] }; acRender(); }
      catch (e) { showError(errText(e)); }
      break;
    case "mscan-x": ac.scan = null; acRender(); break;
    case "mscan-run": {
      const plan = ac.scan && ac.scan.plan;
      ac.scan = { id, step: "run", plan }; acRender();
      try { ac.scan = { id, step: "done", plan, found: (await native().MachineScan(id)) || [] }; }
      catch (e) { showError("Скан не удался: " + errText(e)); ac.scan = { id, step: "ask", plan }; }
      acRender();
      break;
    }
    case "mscan-add": {
      const m = ac.machines.find((x) => x.id === id), s = ac.scan; if (!m || !s || s.step !== "done") break;
      const picked = [...document.querySelectorAll("[data-scan]:checked")].map((c) => s.found[+c.dataset.scan]);
      if (!picked.length) break;
      const input = { name: m.name, group: m.group, env: m.env, host: m.host, port: m.port, user: m.user, auth: m.auth, keyPath: m.keyPath, jump: m.jump, tokenHint: m.tokenHint, note: m.note,
        projects: [...(m.projects || []), ...picked.map((f) => ({ name: f.name, path: f.path || "", port: f.port || "", what: f.what }))] };
      try {
        await native().MachineUpdate(id, input, "");
        ac.scan = null; await acLoad(); acRender();
        toast("Добавлено", ` · из скана: ${picked.length} ${plural(picked.length, "проект", "проекта", "проектов")}`);
      } catch (err) { showError("Проекты не добавлены: " + errText(err)); }
      break;
    }
    default: return false;
  }
  return true;
}
// Скан после сохранения (галочка формы): найденное новое вставляется само, без выбора;
// пусто — «проектов пока 0». Не удался — машина все равно сохранена, об этом и говорим.
async function acAutoScan(name) {
  const ac = state.ac, m = ac.machines.find((x) => x.name === name);
  if (!m) return;
  if (m.auth === "password") return toast("Скан не выполнен", " · по паролю скан не работает: добавьте ключ ssh или агент, проектов пока 0", null, "bad");
  let found;
  try { found = (await native().MachineScan(m.id)) || []; }
  catch (e) { return toast("Машина сохранена, скан не удался", " · " + errText(e), null, "bad"); }
  const fresh = found.filter((f) => f.new);
  if (!fresh.length) return toast("Скан", found.length ? " · новых проектов нет" : " · проектов пока 0");
  const input = { name: m.name, group: m.group, env: m.env, host: m.host, port: m.port, user: m.user, auth: m.auth, keyPath: m.keyPath, jump: m.jump, tokenHint: m.tokenHint, note: m.note,
    projects: [...(m.projects || []), ...fresh.map((f) => ({ name: f.name, path: f.path || "", port: f.port || "", what: f.what }))] };
  try { await native().MachineUpdate(m.id, input, ""); await acLoad(); acRender(); toast("Скан", ` · найдено и добавлено: ${fresh.length} ${plural(fresh.length, "проект", "проекта", "проектов")}`); }
  catch (err) { showError("Проекты из скана не добавлены: " + errText(err)); }
}
async function acMachSubmit(form) {
  const fd = Object.fromEntries(new FormData(form)), pw = fd.password || "", scan = "scan" in fd;
  form.elements.password.value = ""; // пароль не остается в поле
  const input = maInput(fd), ac = state.ac;
  if (form.id === "mach-edit") {
    try { await native().MachineUpdate(form.dataset.id, input, pw); ac.mediting = ""; ac.mdraft = {}; await acLoad(); acRender(); toast("Сохранено", pw ? " · машина обновлена, пароль сменен" : " · машина обновлена"); }
    catch (err) { showError("Машина не изменена: " + errText(err)); return; }
    if (scan) await acAutoScan(input.name);
    return;
  }
  try { await native().MachineAdd(input, pw); ac.madding = false; ac.mdraft = {}; await acLoad(); acRender(); toast("Сохранено", pw ? " · машина добавлена, пароль — в Связке ключей" : " · машина добавлена"); }
  catch (err) { showError("Машина не сохранена: " + errText(err)); return; }
  if (scan) await acAutoScan(input.name);
}
async function acShow(id) {
  const ac = state.ac;
  try {
    const pw = await native().AccessReveal(id);
    ac.shown[id] = { pw, left: 30 };
    clearInterval(ac.timers[id]);
    ac.timers[id] = setInterval(() => {
      const s = ac.shown[id]; if (!s) return;
      if (--s.left <= 0) { acHide(id); return; }
      document.querySelectorAll(`[data-cd="${CSS.escape(id)}"]`).forEach((e) => (e.textContent = `скроется через ${s.left} с`));
    }, 1000);
    acRender();
  } catch (e) { showError(errText(e)); }
}
function acHide(id) { const ac = state.ac; clearInterval(ac.timers[id]); delete ac.shown[id]; acRender(); }
async function acCopy(id) {
  try { await native().AccessCopy(id); toast("Скопировано", " · пароль в буфере на 30 с, менеджеры буфера его не сохранят"); }
  catch (e) { showError(errText(e)); }
}
$("#access-view").addEventListener("click", async (e) => {
  const b = e.target.closest("[data-ac]"); if (!b) return;
  const ac = state.ac, id = b.dataset.id;
  if (await acMachClick(b, ac, id)) return;
  switch (b.dataset.ac) {
    case "open": acOpen(); break;
    case "close": acClose(); break;
    case "sel": ac.sel = id; ac.confirmDel = ""; ac.editing = ""; ac.draft = {}; acRender(); break;
    case "retry-list":
      b.disabled = true;
      if (await acLoad() && ac.open) {
        acRender();
        if (!acLoadFailure()) toast("Список загружен", "");
        ($('#ac-body [data-ac="retry-list"]') || $("#ac-q")).focus();
      }
      break;
    case "reset-env":
    case "env":
      ac.env = b.dataset.env || "";
      ac.confirmDel = ac.mconfirm = "";
      acRender();
      $('#ac-body [data-ac="env"][aria-pressed="true"]').focus();
      break;
    case "show": acShow(id); break;
    case "hide": acHide(id); break;
    case "copy": acCopy(id); break;
    case "edit": ac.editing = id; ac.adding = false; ac.confirmDel = ""; ac.draft = {}; acRender(); $("#ac-edit [name=url]").focus(); break;
    case "edit-cancel": ac.editing = ""; ac.draft = {}; acRender(); break;
    case "add": ac.adding = !ac.adding; ac.editing = ""; acRender(); if (ac.adding) $("#ac-add [name=product]").focus(); break; // свернутая форма держит набранное
    case "add-cancel": ac.adding = false; ac.draft = {}; acRender(); break;
    case "del": ac.confirmDel = id; acRender(); break;
    case "del-no": ac.confirmDel = ""; acRender(); break;
    case "del-yes":
      if (ac.deleting) break; // второй «Да», пока идет первый, — не второй Touch ID и не ложная ошибка
      ac.deleting = true; b.disabled = true;
      try {
        await native().AccessDelete(id);
        ac.confirmDel = ""; delete ac.shown[id]; clearInterval(ac.timers[id]);
        await acLoad(); acRender();
        toast("Снято", " · доступ удален: карточка и пароль из Связки");
      } catch (err) { showError("Доступ не снят: " + errText(err)); }
      finally { ac.deleting = false; }
      break;
  }
});
let acQT = 0;
$("#access-view").addEventListener("input", (e) => {
  if (e.target.id !== "ac-q") return;
  acLoadSeq++;
  state.ac.q = e.target.value;
  clearTimeout(acQT);
  acQT = setTimeout(async () => {
    if (!await acLoad() || !state.ac.open) return;
    const focused = document.activeElement;
    const typing = focused.id === "ac-q";
    acRender();
    if (typing) {
      const q = $("#ac-q");
      q.focus();
      q.setSelectionRange(q.value.length, q.value.length);
    } else if (["mode", "env"].includes(focused.dataset.ac)) {
      $(`#ac-body [data-ac="${focused.dataset.ac}"][aria-pressed="true"]`).focus();
    }
  }, 200);
});
$("#access-view").addEventListener("input", (e) => {
  const el = e.target;
  if (el.form && (el.form.id === "ac-add" || el.form.id === "ac-edit") && el.name !== "password") state.ac.draft[el.name] = el.value;
  if (el.form && (el.form.id === "mach-add" || el.form.id === "mach-edit") && el.name !== "password") state.ac.mdraft[el.name] = el.value;
});
$("#access-view").addEventListener("submit", async (e) => {
  if (e.target.id === "mach-add" || e.target.id === "mach-edit") { e.preventDefault(); acMachSubmit(e.target); return; }
  if (e.target.id === "ac-edit") {
    e.preventDefault();
    const fd = Object.fromEntries(new FormData(e.target)), pw = fd.password, id = e.target.dataset.id;
    delete fd.password;
    e.target.elements.password.value = ""; // пароль не остается в поле
    try {
      await native().AccessUpdate(id, fd, pw || "");
      state.ac.editing = ""; state.ac.draft = {}; state.ac.sel = ""; // адрес карточки мог измениться: выбор встанет на первую
      await acLoad(); acRender();
      toast("Сохранено", pw ? " · доступ обновлен, пароль сменен" : " · доступ обновлен");
    } catch (err) { showError("Доступ не изменен: " + errText(err)); }
    return;
  }
  if (e.target.id !== "ac-add") return;
  e.preventDefault();
  const fd = Object.fromEntries(new FormData(e.target)), pw = fd.password;
  delete fd.password;
  e.target.elements.password.value = ""; // пароль не остается в поле
  try {
    await native().AccessAdd(fd, pw);
    state.ac.adding = false;
    state.ac.draft = {};
    await acLoad();
    acRender();
    toast("Сохранено", " · доступ добавлен, пароль — в Связке ключей");
  } catch (err) { showError("Доступ не сохранен: " + errText(err)); }
});

// «Оформление → Доступы»: выбор значений сохраняется в config.json (accents.look).
function renderLookAccess() {
  const host = $("#look-access"); if (!host) return;
  const L = acLook(), editable = !!native(), dis = editable ? "" : " disabled";
  const hints = {
    "vault-name": "Выбрать надпись на табличке закрытого экрана «Доступы».",
    "vault-grad": "Выбрать цвет градиента на экране «Доступы».",
    "vault-anim": "Выбрать, как выглядит и сколько длится открытие «Доступов».",
    "login-color": "Выбрать цвет плашки с логином на карточках доступов.",
    "vault-lock": "Через это время без действий DVK снова закроет доступы.",
  };
  const chip = (k, v, label, pressed, extra = "") => `<button class="look-chip" data-look="${k}" data-v="${esc(v)}" aria-pressed="${pressed}"${mkTip(label, hints[k])}${dis}>${extra}${esc(label)}</button>`;
  const customLock = !AC_LOCKS.some(([v]) => v === L.lock);
  host.innerHTML = `
    <div class="row"><span${mkTip("Название на табличке", hints["vault-name"])}>Название на табличке</span><div class="opts">${AC_NAMES.map((n) => chip("vault-name", n, n, L.name === n)).join("")}
      <label class="muted" data-tip="Текст на табличке" data-tip-b="Свой вариант заменит выбранное название на закрытом экране.">свое <input id="look-name" type="text" maxlength="40" value="${AC_NAMES.includes(L.name) ? "" : esc(L.name)}" style="width:140px" data-tip="Своя надпись" data-tip-b="Введите свой текст для таблички экрана «Доступы», до 40 знаков."${dis}></label></div></div>
    <div class="row"><span${mkTip("Градиент сейфа", hints["vault-grad"])}>Градиент сейфа</span><div class="opts">${Object.entries(AC_GRADS).map(([g, n]) => chip("vault-grad", g, n, L.grad === g, `<i class="gs ink-${g}"></i>`)).join("")}</div></div>
    <div class="row"><span${mkTip("Открытие", hints["vault-anim"])}>Открытие</span><div class="opts">${[["full", "полное, 2 с"], ["short", "короткое, 0,8 с"], ["none", "без анимации"]].map(([v, n]) => chip("vault-anim", v, n, L.anim === v)).join("")}</div></div>
    <div class="row"><span${mkTip("Цвет плашки логина", hints["login-color"])}>Цвет плашки логина</span><div class="opts">${Object.entries(AC_LOGIN_COLORS).map(([id, [n, hex]]) => chip("login-color", id, n, acLoginColor().id === id, hex ? `<i class="gs" style="background:${hex}"></i>` : "")).join("")}
      ${acLoginColor().id === "custom" ? `<label class="muted"><input type="color" id="look-login-hex" aria-label="Свой цвет логина" value="${acLoginColor().hex}" data-tip="Свой цвет логина" data-tip-b="Задайте цвет плашки с логином на карточках доступов."${dis}></label>` : ""}
      <span class="muted">плашка с логином на карточке доступа</span></div></div>
    <div class="row"><span${mkTip("Закрывать без дела через", hints["vault-lock"])}>Закрывать без дела через</span><div class="opts">${AC_LOCKS.map(([v, n]) => chip("vault-lock", v, n, L.lock === v)).join("")}
      <label class="muted" data-tip="Своя задержка" data-tip-b="Задайте срок автоматической блокировки в минутах.">свое, мин <input id="look-lock" type="number" min="1" max="1440" value="${customLock ? esc(L.lock) : ""}" data-tip="Свое время блокировки" data-tip-b="Введите от 1 до 1440 минут без действий перед закрытием доступов."${dis}></label></div></div>`;
}
function saveLook(k, v) {
  const look = { ...(state.accents.look || {}), [k]: v };
  saveAccents({ ...state.accents, look });
  if (!state.ac.open) acRender(); else if (k === "vault-lock") { state.ac.left = acLockSec(); acIdleStart(); acRender(); }
}
$("#look-access").addEventListener("click", (e) => {
  const b = e.target.closest("[data-look]"); if (!b || !native()) return;
  saveLook(b.dataset.look, b.dataset.v);
});
$("#look-access").addEventListener("change", (e) => {
  if (!native()) return;
  if (e.target.id === "look-login-hex" && AC_HEX.test(e.target.value)) saveLook("login-hex", e.target.value);
  if (e.target.id === "look-name" && e.target.value.trim()) saveLook("vault-name", e.target.value.trim().slice(0, 40));
  if (e.target.id !== "look-lock") return;
  const n = Math.round(+e.target.value);
  if (n >= 1 && n <= 1440) saveLook("vault-lock", String(n));
});

// --- Справка (решение владельца 07.11) ----------------------------------------
const taskGuide = $("#task-guide");
let taskGuideTrigger;
document.addEventListener("click", (event) => {
  const trigger = event.target.closest("[data-task-help]");
  if (!trigger) return;
  const guide = helpGuide(trigger.dataset.taskHelp);
  if (!guide || taskGuide.open) return;
  taskGuideTrigger = trigger;
  $("#task-guide-title").textContent = guide.t;
  $("#task-guide-lead").textContent = guide.lead;
  $("#task-guide-steps").replaceChildren(...guide.items.map((item) => {
    const row = document.createElement("li");
    const title = document.createElement("h3");
    const body = document.createElement("p");
    title.textContent = item.k.join(" ");
    body.textContent = item.d;
    row.append(title, body);
    return row;
  }));
  taskGuide.showModal();
});
function restoreDialogFocus(dialog, trigger) {
  // The browser may have already restored focus and accepted another Tab
  // before dispatching the deferred close event.
  if (!dialog.open && (document.activeElement === document.body || dialog.contains(document.activeElement))) {
    trigger?.focus();
  }
}

taskGuide.addEventListener("close", () => {
  if (taskGuide.open) return;
  restoreDialogFocus(taskGuide, taskGuideTrigger);
  taskGuideTrigger = undefined;
});

function helpTextSize() {
  return state.accents.look?.["help-text-size"] === "large" ? "large" : "normal";
}
function helpNavigation() {
  return state.accents.look?.["help-navigation"] === "compact" ? "compact" : "auto";
}
function fileActionDetailsMode() {
  return state.accents.look?.["file-action-details"] === "expanded" ? "expanded" : "collapsed";
}
for (const key of ["help-text-size", "help-navigation", "file-action-details"]) {
  $(`#${key}`).addEventListener("change", (event) => {
    if (!native()) return;
    const look = { ...state.accents.look, [key]: event.currentTarget.value };
    saveAccents({ ...state.accents, look });
  });
}


const helpViewKey = "dvk.help.view";
function helpViewPreference() {
  try {
    const view = localStorage.getItem(helpViewKey);
    return ["app", "commands"].includes(view) ? view : "all";
  } catch {
    return "all";
  }
}
const hp = { terms: helpTerms(""), sec: "", cur: 0, sel: -1, first: true, view: helpViewPreference(), mark: helpMarker([]) };
const helpViewItems = (items) => items.filter((it) => hp.view === "all" || Boolean(it.cmd) === (hp.view === "commands"));
const hpKeys = (k) => k.map((x) => (x === "→" || x === "…" ? `<span class="hp-sep">${x}</span>` : `<span class="kbd">${hp.mark(x)}</span>`)).join(" ");
const hpHead = (it) => (it.cmd ? `<div class="hp-cmd"><span class="p">$ </span>${hp.mark(it.cmd)}</div>` : hpKeys(it.k));
function openHelpMarket(tab, trigger) {
  if (!moduleKeys().includes("module:markets")) return openSettings("prefs", trigger);
  pickTab("module:markets");
  mkTab(tab);
  $(`[data-mk-tab="${tab}"]`).focus();
}
function openHelpSearch() {
  pickTab("all");
  $("#q").focus();
}
const helpDestinations = new Map([
  ["start", ["Открыть справочник KB", () => openURL("https://github.com/VDV001/kb-engine/blob/main/docs/kb-surface-guide.md")]],
  ["local-finance", ["Перейти к настройкам финансов", () => openSettings("prefs")]],
  ["storage", ["Открыть хранилище", () => openSettings("storage")]],
  ["capabilities", ["Открыть подключения", () => openSettings("conn")]],
  ["first-document", ["Перейти к поиску", openHelpSearch]],
  ["model-comparison", ["Открыть сравнение", (trigger) => {
    if (!moduleKeys().includes("module:stats")) return openSettings("prefs", trigger);
    pickTab("module:stats");
    const tab = $("#st-t-comparison");
    tab.click();
    tab.focus();
  }, "Откроет вкладку «Сравнение». Если «Статистика» скрыта, откроются настройки модулей."]],
  ["files", ["Вернуться к поиску", openHelpSearch]],
  ["ozon-ads", ["Открыть рекламу Ozon", (trigger) => openHelpMarket("ads", trigger)]],
  ["ozon-attention", ["Открыть «Что проверить сегодня»", (trigger) => openHelpMarket("attention", trigger)]],
  ["ozon-telegram", ["Открыть настройки сводок Ozon", (trigger) => {
    openHelpMarket("attention", trigger);
    if (!$("#mk-attention").hidden) $("#attention-telegram").open = true;
  }]],
  ["ozon-card-draft", ["Открыть новую карточку Ozon", (trigger) => openHelpMarket("draft", trigger)]],
  ["unit-economics", ["Открыть магазин Ozon", (trigger) => openHelpMarket("shop", trigger)]],
  ["help-appearance", ["Настроить текст справки", async (trigger) => {
    await openSettings("look", trigger);
    $("#help-text-size").focus();
  }]],
]);
function helpDestinationButton(section) {
  const action = helpDestinations.get(section.id);
  if (!action) return "";
  const [label, , hint] = action;
  return `<button class="btn hp-destination" type="button" data-help-destination="${esc(section.id)}"${hint ? mkTip(label, hint) : ""}>${esc(label)}</button>`;
}
function hpRender(animate) {
  const q = hp.terms.words.length > 0;
  const eligible = HELP.map((section, index) => ({ section, index, total: helpViewItems(section.items).length }))
    .filter(({ total }) => total);
  const hits = new Map(eligible.map(({ section }) => [section.id, helpViewItems(helpHits(section, hp.terms))]));
  if (!hits.has(HELP[hp.cur].id)) hp.cur = eligible[0]?.index ?? 0;
  if (q && hp.sec && !hits.get(hp.sec)?.length) hp.sec = "";
  const shown = q
    ? eligible.map(({ section }) => section).filter((s) => (!hp.sec || s.id === hp.sec) && hits.get(s.id).length)
    : eligible.length ? [HELP[hp.cur]] : [];
  const total = eligible.reduce((n, entry) => n + entry.total, 0);
  for (const button of $("#hp-views").querySelectorAll("[data-help-view]")) {
    button.setAttribute("aria-pressed", String(button.dataset.helpView === hp.view));
  }
  const found = q ? shown.reduce((n, s) => n + hits.get(s.id).length, 0) : total;
  $("#hp-count").textContent = q ? `найдено ${found} из ${total}` : `${total} ${plural(total, "подсказка", "подсказки", "подсказок")}`;
  $("#hp-nav").innerHTML = eligible.map(({ section: s, index }) => {
    const n = hits.get(s.id).length;
    return `<button data-hs="${index}" aria-current="${q ? hp.sec === s.id : index === hp.cur}"${q && !n ? ' class="none" disabled' : ""}><span class="hp-dot" style="background:${s.c}"></span>${esc(s.t)}<span class="n">${n}</span></button>`;
  }).join("");
  const topics = eligible.filter(({ section }) => !q || hits.get(section.id).length);
  const topic = $("#hp-topic");
  const allTopics = q ? `<option value="">${topics.length ? "Все разделы" : "Нет совпадений"}</option>` : "";
  topic.innerHTML = allTopics + topics.map(({ section }) =>
    `<option value="${esc(section.id)}">${esc(section.t)}</option>`,
  ).join("");
  topic.disabled = topics.length === 0;
  topic.value = q ? hp.sec : HELP[hp.cur].id;
  let idx = 0;
  const main = $("#hp-main");
  main.classList.toggle("anim", !!animate);
  main.innerHTML = shown.length ? shown.map((s) => `<section class="hp-sec"><h3><span class="hp-dot" style="background:${s.c}"></span>${esc(s.t)}</h3><p class="hp-lead">${esc(s.lead)}</p>${hp.view === "commands" ? "" : helpDestinationButton(s)}` +
    hits.get(s.id).map((it) => `<div class="hp-item" data-hi="${idx}" style="--i:${idx++}"><div class="hp-body">${hpHead(it)}<div class="d">${hp.mark(it.d)}</div></div>${it.cmd ? `<button class="hp-copy" data-copy="${esc(it.cmd)}">копировать</button>` : ""}</div>`).join("") + `</section>`).join("")
    : `<div class="hp-empty">Ничего не нашлось по «<b>${esc($("#hp-q").value)}</b>». Попробуйте другие слова или выберите «Все подсказки».</div>`;
  if (animate) main.scrollTop = 0;
  hp.sel = q && idx ? 0 : -1;
  hpPaintSel();
}
function hpPaintSel() {
  document.querySelectorAll(".hp-item").forEach((el) => el.classList.toggle("sel", +el.dataset.hi === hp.sel));
  const el = document.querySelector(".hp-item.sel");
  if (el) el.scrollIntoView({ block: "nearest" });
}
async function hpCopy(btn) {
  const text = btn.dataset.copy;
  try {
    if (window.runtime && window.runtime.ClipboardSetText) { if (!(await window.runtime.ClipboardSetText(text))) throw new Error("буфер"); }
    else await navigator.clipboard.writeText(text);
  } catch {
    const cell = btn.parentElement.querySelector(".hp-cmd"), r = document.createRange();
    r.selectNodeContents(cell); const sel = getSelection(); sel.removeAllRanges(); sel.addRange(r);
    btn.textContent = "выделено — ⌘C"; return;
  }
  btn.textContent = "скопировано ✓"; btn.classList.add("ok");
  setTimeout(() => { btn.textContent = "копировать"; btn.classList.remove("ok"); }, 1400);
}
function hpSetQuery(v) {
  $("#hp-q").value = v;
  hp.terms = helpTerms(v);
  hp.mark = helpMarker(hp.terms.words);
  hp.sec = "";
  $("#hp-clear").hidden = !v;
  hpRender(false);
}
function openHelp() {
  hpRender(hp.first); // появление — при первом открытии, дальше вкладка не мигает
  hp.first = false;
  setTimeout(() => $("#hp-q").focus(), 0);
}
$("#hp-q").addEventListener("input", (e) => hpSetQuery(e.target.value));
$("#hp-q").addEventListener("keydown", (e) => {
  const n = document.querySelectorAll(".hp-item").length;
  if (e.key === "ArrowDown" && n) { e.preventDefault(); hp.sel = (hp.sel + 1) % n; hpPaintSel(); }
  else if (e.key === "ArrowUp" && n) { e.preventDefault(); hp.sel = (hp.sel - 1 + n) % n; hpPaintSel(); }
  else if (e.key === "Enter") { const b = document.querySelector(".hp-item.sel .hp-copy"); if (b) { e.preventDefault(); hpCopy(b); } }
  else if (e.key === "Escape" && e.target.value) { e.preventDefault(); e.stopPropagation(); hpSetQuery(""); }
  // пустой Esc уходит дальше: в модуле он прячет окно, как второй Esc поиска
});
$("#hp-clear").addEventListener("click", () => { hpSetQuery(""); $("#hp-q").focus(); });
$("#hp-views").addEventListener("click", (event) => {
  const button = event.target.closest("[data-help-view]");
  if (!button) return;
  hp.view = button.dataset.helpView;
  hp.sec = "";
  try { localStorage.setItem(helpViewKey, hp.view); } catch { /* режим остается до выхода */ }
  hpRender(false);
});
$("#hp-nav").addEventListener("click", (e) => {
  const b = e.target.closest("[data-hs]"); if (!b) return;
  const i = +b.dataset.hs;
  if (hp.terms.words.length) hp.sec = hp.sec === HELP[i].id ? "" : HELP[i].id;
  else { hp.cur = i; hp.sec = ""; } // нажатый чип не фильтрует следующий поиск молча (ревью #509)
  hpRender(true);
  $(`#hp-nav [data-hs="${i}"]`)?.focus();
});
$("#hp-topic").addEventListener("change", (event) => {
  const topic = event.currentTarget.value;
  if (hp.terms.words.length) {
    hp.sec = topic;
  } else {
    hp.cur = HELP.findIndex((section) => section.id === topic);
    hp.sec = "";
  }
  hpRender(true);
});
$("#hp-main").addEventListener("click", (event) => {
  const destination = event.target.closest("[data-help-destination]");
  if (destination) {
    void helpDestinations.get(destination.dataset.helpDestination)?.[1](destination);
    return;
  }
  const button = event.target.closest(".hp-copy");
  if (button) void hpCopy(button);
});
// / и ⌘K — в поиск справки, только когда она открыта и курсор не в поле.
document.addEventListener("keydown", (e) => {
  if ($("#help-view").hidden || settingsOpen()) return;
  const typing = e.target.closest && e.target.closest("input, textarea, [contenteditable]");
  if ((e.key === "/" && !typing) || ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k")) { e.preventDefault(); $("#hp-q").focus(); $("#hp-q").select(); }
});

// --- Маркеты (#580): экран «Ниша» по макету владельца 12.11 ----------------------
// Выгрузку читает Go (MarketsRead): колонки, ниши, оценку и сезон считает домен;
// окно показывает и объясняет. Помнит только путь и выбор колонок — в localStorage.
const mk = { tb: null, picks: [], q: "", sort: "", dir: -1, sel: 0, mp: "all", season: false, cmp: [], first: true };
const MK_KEY = "dvk.markets.niche";
const MK_MON = ["", "январь", "февраль", "март", "апрель", "май", "июнь", "июль", "август", "сентябрь", "октябрь", "ноябрь", "декабрь"];
const MK_IN = ["", "январе", "феврале", "марте", "апреле", "мае", "июне", "июле", "августе", "сентябре", "октябре", "ноябре", "декабре"];
const MK_MP = { wb: "Wildberries", ozon: "Ozon" };
const MK_PART = { growth: "рост к году", perSeller: "выручка на продавца", top10: "свобода от топ-10", months: "сезон" };
const MK_MISS = { growth: "роста к году", perSeller: "выручки (или продаж и цены) и продавцов", top10: "доли топ-10", months: "продаж по месяцам" };
// Что значит колонка: подсказка у заголовка таблицы, строки карточки и выбора колонки.
const MK_TIP = {
  name: "ниша — предмет или категория из выгрузки",
  sales: "продано штук в месяц по всей нише, по данным сервиса аналитики",
  revenue: "выручка всей ниши в месяц, ₽",
  sellers: "сколько продавцов торгует в нише; чем меньше, тем легче выделиться",
  price: "средняя цена продажи в нише, ₽",
  growth: "как изменился спрос к тому же периоду прошлого года; зеленый — растет, красный — падает",
  top10: "какую долю выручки забирают 10 крупнейших продавцов; больше 45 % — войти труднее",
  marketplace: "на каких площадках есть ниша",
};
function mkSave() { try { localStorage.setItem(MK_KEY, JSON.stringify({ path: mk.tb.path, picks: mk.picks, mps: mk.mps })); } catch { /* без хранилища окно просто не вспомнит файл */ } }
function mkLoad() { try { return JSON.parse(localStorage.getItem(MK_KEY) || "null"); } catch { return null; } }
const mkLabel = (id) => (id === "name" ? "Ниша" : id === "season" ? "Сезон" : id === "score" ? "Оценка" : ((mk.tb.fields.find((f) => f.id === id) || {}).label || id));
function mkVal(id, v) {
  if (v === undefined) return "—";
  if (id === "growth") return (v > 0 ? "+" : v < 0 ? "−" : "") + Math.abs(Math.round(v * 100)) + " %";
  if (id === "top10") return Math.round(v * 100) + " %";
  const s = fmt(Math.round(v));
  return id === "revenue" || id === "price" ? s + " ₽" : s;
}
const mkMoney = (v) => (v >= 1e6 ? fmt(Math.round(v / 1e6)) + " млн ₽" : v >= 1e3 ? fmt(Math.round(v / 1e3)) + " тыс. ₽" : fmt(Math.round(v)) + " ₽");
const mkLevel = (s) => (!s.ok ? "na" : s.score >= 65 ? "hi" : s.score >= 45 ? "mid" : "lo");
// mkScoreTip объясняет число: из каких частей и с каким весом сложено, чего не хватило.
function mkScoreTip(s) {
  const miss = s.missing.map((m) => MK_MISS[m]).filter(Boolean);
  if (!s.ok) return mkTip("Оценки нет", "в файле нет " + miss.join(", ") + ": без этого оценку не посчитать");
  const parts = s.parts.map((p) => `${MK_PART[p.id]}: ${Math.round(p.value * 100)} из 100, вес ${Math.round(p.weight * 100)} %`).join(" · ");
  return mkTip(`Оценка ${s.score} из 100`, parts + (miss.length ? ` · без ${miss.join(", ")}: веса поделены заново` : "") + " · подсказка, а не решение");
}
function mkErr(t) { $("#mk-err").textContent = t; $("#mk-err").hidden = !t; }
// Файл, категория и сезон делят один экран. Только последнее чтение
// меняет его. В хранилище попадает лишь успешно прочитанный выбор.
function mkBeginSource() {
  clearTimeout(mkMpsDateT);
  mk.busy = "";
  mk.seasonBusy = false;
  mk.wanted = null;
  mk.pendingMps = null;
  mk.fileFailed = false;
  $("#mk-file-error").hidden = true;
  mkErr("");
  return ++mkSourceSeq;
}
async function mkRead(path, picks) {
  const seq = mkBeginSource();
  mk.preview = null;
  mk.wanted = { path, picks };
  mk.mps = null;
  mk.mpsOpen = false;
  $("#mk-mps-bar").hidden = true;
  mkMpsRender();
  try {
    const tb = await native().MarketsRead(path, picks);
    if (seq !== mkSourceSeq) return;
    mk.tb = tb;
    mk.picks = picks;
    mk.cmp = mk.cmp.filter((i) => i < tb.niches.length);
    mkSave();
  } catch (e) {
    if (seq !== mkSourceSeq) return;
    $("#mk-file-message").textContent = "Не прочитал файл: " + errText(e);
    mk.fileFailed = true;
  }
  mkRender();
}
$("#mk-retry").addEventListener("click", () => {
  if (mk.wanted) mkRead(mk.wanted.path, mk.wanted.picks);
});
async function openMarkets() {
  if (!mk.first) {
    if (mkPlatform() === "wb") openWildberries();
    return;
  }
  mk.first = false;
  mkRender();
  if (!native() || !native().MarketsRead) return mkErr("Экран «Ниша» работает в окне приложения.");
  const last = mkLoad();
  // Ниши MPStats при запуске не качаются: это запросы тарифа (ревью #606). Панель —
  // с прошлой категорией и тем же «последние N дней», загрузка — по «Показать».
  if (last && last.mps && last.path && last.path.startsWith("mpstats:")) {
    const d = last.mps.days;
    mk.mps = { path: last.mps.path, from: d ? mkDaysBack(d) : last.mps.from, to: d ? mkYesterday() : last.mps.to, days: d };
    mk.mpsOpen = true; $("#mk-mps-bar").hidden = false; mkMpsRender();
    return mkErr("Ниши из MPStats: нажмите «Показать» — окно загрузит их за выбранные дни");
  }
  if (last && last.path) await mkRead(last.path, last.picks || []);
}
// --- «Ниша → Из MPStats» (решение владельца 13.11): подкатегории категории за
// выбранные дни и те же дни год назад; «Внутрь» и путь сверху — по дереву.
const MK_MPS_PRESETS = [[30, "30 дн."], [90, "90 дн."], [180, "180 дн."], [365, "год"]];
const mkYesterday = () => { const d = new Date(); d.setDate(d.getDate() - 1); return isoDay(d); };
const mkDaysBack = (n) => { const d = new Date(); d.setDate(d.getDate() - n); return isoDay(d); };
const mkIsMPS = () => !!(mk.tb && mk.tb.path && mk.tb.path.startsWith("mpstats:"));
let mkSourceSeq = 0, mkNichePathsRequest;

function mkReadNichePaths() {
  const app = native();
  if (!app?.MarketsMPStatsCategories) return Promise.reject(new Error("Список ниш доступен в окне приложения."));
  if (!mkNichePathsRequest) {
    mkNichePathsRequest = Promise.resolve().then(() => app.MarketsMPStatsCategories()).then(paths => {
      if (!Array.isArray(paths)) throw new Error("MPStats вернул список ниш в неизвестном формате.");
      return paths;
    }).catch(error => {
      mkNichePathsRequest = null;
      throw error;
    });
  }
  return mkNichePathsRequest;
}

async function mkLoadCats(strict) {
  if (mk.cats) return;
  try {
    const paths = await mkReadNichePaths();
    $("#mk-mps-cats").innerHTML = paths.map(p => `<option value="${esc(p)}">`).join("");
    mk.cats = paths;
  } catch (error) { if (strict) throw error; }
}
// mkLeaves — конечные категории MPStats (ниш внутри нет): «Внутрь» у них не
// показывается; узнаются при первом заходе (живая проверка 14.11).
const mkLeaves = new Set();
// inside — «Внутрь»: у конечной ниши таблица остается, а окно говорит, что внутри пусто.
async function mkReadMPS(path, from, to, days, inside) {
  if (!native() || !native().MarketsNichesMPStats) return mkErr("Экран «Ниша» работает в окне приложения.");
  if (!from) days = 30;
  from = from || mkDaysBack(30); to = to || mkYesterday();
  // Предпросмотр всех категорий не становится точкой отката.
  if (mk.preview) {
    mk.tb = mk.preview.previous;
    mk.preview = null;
  }
  const seq = mkBeginSource(), prev = mk.tb;
  // Период таблицы меняется только вместе с цифрами. Пока ответ в пути,
  // новые даты видны лишь в панели запроса.
  const request = { path: (path || "").split("/").map((x) => x.trim()).filter(Boolean).join("/"), from, to, days }; // «A / B» → «A/B»
  $("#mk-mps-bar").hidden = false;
  mk.pendingMps = request;
  mk.busy = inside ? request.path : "";
  mkMpsRender();
  mkRender(); // кнопка «загружаю…», таблица приглушена
  // Все категории: имена сразу из списка путей, цифры MPStats — следом (3-4 минуты, замер 14.11).
  if (!request.path) {
    await mkLoadCats();
    if (seq !== mkSourceSeq) return;
    const tops = [...new Set((mk.cats || []).map((p) => p.split("/")[0]).filter(Boolean))];
    if (tops.length) {
      mk.preview = { previous: prev };
      Object.assign(mk, { tb: { path: "mpstats:", file: "MPStats · все категории · цифры загружаются, 3-4 минуты", fields: (mk.tb && mk.tb.fields) || [], columns: [], problems: [],
        niches: tops.map((name) => ({ name, values: {}, months: [], markets: [], score: { ok: false, score: 0, missing: [], parts: [] } })) }, picks: [], sel: 0, sort: "", q: "", mp: "all", season: false, cmp: [] });
      $("#mk-q").value = "";
      mkRender();
    }
  }
  try {
    const tb = await native().MarketsNichesMPStats(request.path, from, to);
    if (seq !== mkSourceSeq) return;
    mk.busy = "";
    if (tb.leaf) mkLeaves.add(request.path);
    if (tb.leaf && inside && prev) {
      mk.pendingMps = null;
      toast("Внутри ниш нет", ` · «${path.split("/").pop()}» — конечная категория MPStats`, null, "info");
      mkMpsRender(); mkRender();
      return;
    }
    Object.assign(mk, { tb, preview: null, mps: request, pendingMps: null, picks: [], sel: 0, sort: "", q: "", mp: "all", season: false, cmp: [] });
    $("#mk-q").value = "";
    mkSave();
    mkLoadCats(); // пути MPStats — для поиска по всем категориям
    mkSeasonLoad(seq, request.path, from, to);
  } catch (e) {
    if (seq !== mkSourceSeq) return;
    mk.busy = "";
    // Отказ: панель — к тому, что на экране (ревью #606); таблица из файла под
    // ошибкой MPStats читалась бы как ответ MPStats (живая проверка 13.11) — убираем.
    mk.pendingMps = null;
    mk.preview = null;
    if (prev?.path?.startsWith("mpstats:")) mk.tb = prev;
    else { mk.tb = null; mk.picks = []; mk.mps = request; }
    mkErr("Ниши из MPStats не загружены: " + errText(e));
  }
  if (seq === mkSourceSeq) { mkMpsRender(); mkRender(); }
}
// mkSeasonLoad — сезон ниш вторым вызовом (отзыв 14.11): таблица уже на
// экране, месяцы MPStats отдает ≈ 13 с на нишу; выбор и фильтры остаются.
async function mkSeasonLoad(seq, path, from, to) {
  if (!native() || !native().MarketsNichesMPStatsSeason || !mk.tb || !mk.tb.niches.length || !path) return; // у верхних категорий сезон не грузится: 34 тяжелых запроса
  mk.seasonBusy = true; mkMpsRender();
  try {
    const tb = await native().MarketsNichesMPStatsSeason(path, from, to);
    if (seq !== mkSourceSeq) return;
    const selName = mk.tb.niches[mk.sel] && mk.tb.niches[mk.sel].name;
    const cmp = mk.cmp.map((i) => mk.tb.niches[i] && mk.tb.niches[i].name);
    mk.tb = tb;
    mk.sel = Math.max(0, tb.niches.findIndex((n) => n.name === selName));
    mk.cmp = cmp.map((nm) => tb.niches.findIndex((n) => n.name === nm)).filter((i) => i >= 0);
  } catch (e) {
    if (seq !== mkSourceSeq) return;
    toast("Сезон не загружен", " · " + errText(e), null, "bad");
  }
  if (seq !== mkSourceSeq) return;
  mk.seasonBusy = false; mkMpsRender(); mkRender();
}
function mkMpsRenderCrumbs(path) {
  const nav = $("#mk-mps-crumbs");
  if (nav.dataset.path === path) return;
  const restoreFocus = nav.contains(document.activeElement);
  const parts = path ? path.split("/") : [];
  const labels = ["Все категории", ...parts];
  nav.innerHTML = `<ol role="list">${labels.map((label, index) => {
    const separator = index ? '<span aria-hidden="true">›</span>' : "";
    if (index === parts.length) return `<li>${separator}<span aria-current="location" tabindex="-1">${esc(label)}</span></li>`;
    const target = parts.slice(0, index).join("/");
    const hint = index ? mkTip("К подкатегориям", "Открыть этот уровень за выбранный период.") :
      mkTip("К списку категорий", "Показать верхние категории Ozon за выбранный период.");
    return `<li>${separator}<button type="button" data-mk-crumb="${esc(target)}"${hint}>${esc(label)}</button></li>`;
  }).join("")}</ol>`;
  nav.dataset.path = path;
  if (restoreFocus) nav.querySelector('[aria-current="location"]').focus();
}
function mkMpsRender() {
  const m = mk.pendingMps || mk.mps || { path: "", from: mkDaysBack(30), to: mkYesterday() };
  if (document.activeElement !== $("#mk-mps-path")) $("#mk-mps-path").value = m.path;
  mkMpsRenderCrumbs(m.path);
  const status = $("#mk-mps-status");
  const message = mk.pendingMps ? "Загружаем данные из MPStats…" : mk.seasonBusy ? "Загружаем сезонность по месяцам. Это может занять до минуты." : "";
  if (status.textContent !== message) status.textContent = message;
  $("#mk-mps-presets").innerHTML = MK_MPS_PRESETS.map(([n, l]) => `<button type="button" data-mk-days="${n}" aria-pressed="${m.to === mkYesterday() && m.from === mkDaysBack(n)}"${mkTip(l, `последние ${n} дней до вчера`)}>${l}</button>`).join("");
  for (const [id, v] of [["#mk-mps-d1", m.from], ["#mk-mps-d2", m.to]]) { const i = $(id); i.max = mkYesterday(); if (document.activeElement !== i) i.value = v; }
  $("#mk-mps-go").disabled = !!mk.pendingMps;
  $("#mk-mps-go").textContent = $("#mk-mps-path").value.trim() ? "Показать" : "Показать все";
}
$("#mk-mps").addEventListener("click", async () => {
  hideTip();
  if (!native() || !native().MarketsMPStatsCategories) return mkErr("Экран «Ниша» работает в окне приложения.");
  const bar = $("#mk-mps-bar");
  mk.mpsOpen = mkIsMPS() || !mk.mpsOpen; // при нишах из MPStats панель остается
  bar.hidden = !mk.mpsOpen;
  mkMpsRender();
  if (bar.hidden) return;
  focusSoon("#mk-mps-path");
  if (mk.cats) return;
  const seq = mkSourceSeq;
  try {
    await mkLoadCats(true);
  } catch (e) {
    if (seq !== mkSourceSeq || bar.hidden) return;
    mkErr(errText(e));
    if (/подключения MPStats нет/.test(errText(e))) { await openSettings("conn"); showMPStatsForm(); }
  }
});
$("#mk-mps-go").addEventListener("click", () => { hideTip(); const m = mk.pendingMps || mk.mps || {}; mkReadMPS($("#mk-mps-path").value, m.from, m.to, m.days); });
$("#mk-mps-path").addEventListener("input", () => { $("#mk-mps-go").textContent = $("#mk-mps-path").value.trim() ? "Показать" : "Показать все"; });
$("#mk-mps-path").addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); $("#mk-mps-go").click(); } });
$("#mk-mps-bar").addEventListener("click", (e) => {
  const c = e.target.closest("[data-mk-crumb]");
  if (c) { hideTip(); const m = mk.pendingMps || mk.mps || {}; return mkReadMPS(c.dataset.mkCrumb, m.from, m.to, m.days); }
  const d = e.target.closest("[data-mk-days]");
  if (d) { hideTip(); return mkReadMPS((mk.pendingMps || mk.mps || {}).path || $("#mk-mps-path").value, mkDaysBack(+d.dataset.mkDays), mkYesterday(), +d.dataset.mkDays); }
});
let mkMpsDateT = 0;
for (const id of ["#mk-mps-d1", "#mk-mps-d2"]) $(id).addEventListener("change", () => {
  clearTimeout(mkMpsDateT);
  mkMpsDateT = setTimeout(() => {
    const a = $("#mk-mps-d1").value, b = $("#mk-mps-d2").value;
    if (a && b && /^\d{4}-/.test(a) && a.slice(0, 2) === "20" && b <= mkYesterday()) mkReadMPS((mk.pendingMps || mk.mps || {}).path || $("#mk-mps-path").value, a, b);
  }, 500);
});
$("#mk-open").addEventListener("click", async () => {
  hideTip();
  if (!native() || !native().MarketsPickFile) return mkErr("Экран «Ниша» работает в окне приложения.");
  let p = "";
  try { p = await native().MarketsPickFile(); } catch (e) { return mkErr("Файл не выбран: " + errText(e)); }
  if (!p) return;
  Object.assign(mk, { tb: null, picks: [], sel: 0, sort: "", q: "", mp: "all", season: false, cmp: [] });
  $("#mk-q").value = "";
  $("#mk-paths").hidden = true;
  mkRender();
  await mkRead(p, []);
});
// mkSeasonLabel — «пик в ноябре-январе»: этот месяц и два следующих, как в оценке.
function mkSeasonLabel() {
  const m = new Date().getMonth() + 1, last = ((m + 1) % 12) + 1;
  return `пик в ${MK_IN[m]}-${MK_IN[last]}`;
}
function mkRender() {
  if ($('[data-mk-tab="niche"]').getAttribute("aria-selected") !== "true") return; // «Ниша» нарисуется при возвращении на вкладку
  const tb = mk.tb;
  $("#mk-file-error").hidden = !mk.fileFailed;
  $("#mk-empty").hidden = !!tb;
  $("#mk-file").textContent = tb ? `${mkIsMPS() ? tb.file : "Выгрузка " + tb.file} · ${fmt(tb.niches.length)} ${plural(tb.niches.length, "ниша", "ниши", "ниш")}${mkIsMPS() && !mk.preview && mk.mps ? ` · ${mk.mps.from.split("-").reverse().join(".")} – ${mk.mps.to.split("-").reverse().join(".")}` : ""}` : "";
  if (mkIsMPS()) $("#mk-mps-bar").hidden = false;
  // Откуда ниши — ярлыком и словами (отзыв владельца 13.11: «непонятно, откуда»).
  srcTag("#mk-src-tag", !tb ? "" : mkIsMPS() ? "mps" : "file");
  // Шапка — одна строка (отзыв 14.11), остальное в подсказке.
  $("#mk-intro").dataset.tipB = "где спрос растет, а продавцов немного. " + (!tb
    ? "Ниши — из выгрузки файлом («Открыть выгрузку…») или из MPStats по ключу («Из MPStats»)."
    : mkIsMPS() ? "Сейчас ниши — из MPStats по ключу, за выбранные дни; файл — «Открыть выгрузку…»." : "Сейчас ниши — из выгрузки файлом; из MPStats по ключу — «Из MPStats».");
  $("#mk-file").dataset.tipB = !tb ? "" : mkIsMPS()
    ? `${$("#mk-file").textContent} · по ключу MPStats: категория и даты уходят в MPStats, ответ — в окно; каждый показ тратит запросы тарифа`
    : `${$("#mk-file").textContent} · ${tb.path} · окно только читает файл и помнит путь; данные никуда не уходят`;
  $("#mk-cols").hidden = !tb || mkIsMPS(); // у MPStats колонок файла нет
  $("#mk-body").hidden = !tb || tb.needName;
  $("#mk-body").classList.toggle("busy", !!mk.busy);
  if (!tb) return;
  mkRenderCols();
  if (!tb.needName) { mkRenderFilters(); mkRenderTable(); mkRenderCmp(); mkRenderProbs(); }
}
// mkRenderCols: колонки файла и что в них; без колонки ниши — вопрос раскрыт.
function mkRenderCols() {
  const tb = mk.tb, known = tb.columns.filter((c) => c.field || c.month).length, months = tb.columns.filter((c) => c.month).length;
  $("#mk-cols").classList.toggle("ask", tb.needName);
  if (tb.needName) $("#mk-cols").open = true;
  $("#mk-cols-sum").textContent = tb.needName ? "Не нашел колонку с названием ниши: выберите ее ниже"
    : tb.items ? `Товары категории MPStats: ниши собраны из ${fmt(tb.items)} товаров${tb.periodDays ? ` за ${fmt(tb.periodDays)} дн., продажи и выручка пересчитаны в месяц` : ", период не узнан: продаж в месяц нет"} · рост к году одна выгрузка не знает`
    : `Колонки файла: узнано ${known} из ${tb.columns.length}${months ? ` (месяцев ${months})` : ""} · заголовки в строке ${tb.headerRow}`;
  const opts = (sel) => `<option value=""${sel ? "" : " selected"}>не нужна</option>` +
    tb.fields.map((f) => `<option value="${esc(f.id)}"${f.id === sel ? " selected" : ""}>${esc(f.label)}</option>`).join("");
  $("#mk-cols-b").innerHTML = tb.columns.map((c) => {
    const head = `<label for="mk-c${c.index}" class="${c.field || c.month ? "" : "unk"}">${esc(c.header || "колонка " + (c.index + 1))}</label>`;
    if (c.month) return head + `<span class="mon"${mkTip("Продажи за месяц", "из таких колонок строится график сезона и ищется пик")}>продажи за месяц</span>`;
    const pick = mk.wanted?.picks.find(p => p.index === c.index);
    return head + `<select id="mk-c${c.index}" data-mk-col="${c.index}"${mkTip("Что в колонке", c.field ? MK_TIP[c.field] || "" : "окно не узнало колонку: выберите, что в ней, или оставьте «не нужна»")}>${opts(pick?.field ?? c.field)}</select>`;
  }).join("");
}
$("#mk-cols-b").addEventListener("change", (e) => {
  const s = e.target.closest("[data-mk-col]");
  if (!s || !mk.tb) return;
  const i = +s.dataset.mkCol;
  const picks = mk.wanted?.picks ?? mk.picks;
  mkRead(mk.tb.path, [...picks.filter((p) => p.index !== i), { index: i, field: s.value }]);
});
// mkShown: величины для таблицы по макету — из тех, что есть хоть у одной ниши.
function mkShown() {
  const ns = mk.tb.niches, has = (id) => ns.some((n) => n.values[id] !== undefined);
  const cols = ["sales", "growth", "sellers", "price"].filter(has);
  if (ns.some((n) => n.months.length)) cols.push("season");
  if (ns.some((n) => n.score.ok)) cols.push("score");
  return cols;
}
function mkRenderFilters() {
  const ns = mk.tb.niches, cols = mkShown();
  const mps = Object.keys(MK_MP).filter((m) => ns.some((n) => n.markets.includes(m)));
  if (mps.length < 2) mk.mp = "all";
  // Одна площадка или один порядок — выбирать не из чего: кнопка, которая
  // ничего не меняет, читается как сломанная (отзыв владельца 13.11).
  $("#mk-mp").innerHTML = mps.length > 1 ? [["all", "все", "ниши всех площадок"], ...mps.map((m) => [m, MK_MP[m], "только ниши, которые есть на " + MK_MP[m]])]
    .map(([v, n, t]) => `<button type="button" data-mk-mp="${v}" aria-pressed="${mk.mp === v}"${mkTip(n, t)}>${n}</button>`).join("") : "";
  const sorts = [["score", "по оценке", "сначала ниши с большей оценкой 0-100"], ["growth", "по росту", "сначала ниши, где спрос растет быстрее"], ["sales", "по продажам", "сначала ниши с большими продажами в штуках"]]
    .filter(([v]) => cols.includes(v));
  $("#mk-sort").innerHTML = sorts.length < 2 ? "" : `<span class="mk-seg-l">сортировка</span>` + sorts.map(([v, n, t]) => `<button type="button" data-mk-by="${v}" aria-pressed="${mk.sort === v}"${mkTip(n, t)}>${n}</button>`).join("");
  const hasSeason = ns.some((n) => n.score.peak);
  $("#mk-season-l").hidden = !hasSeason;
  if (!hasSeason) mk.season = false;
  $("#mk-season").checked = mk.season;
  $("#mk-season-t").textContent = mkSeasonLabel();
  $("#mk-season-l").dataset.tip = mkSeasonLabel();
  $("#mk-season-l").dataset.tipB = "только ниши, где пик продаж в этом месяце или в двух следующих: под них еще успеть с поставкой";
}
// mkList: номера ниш под поиском и фильтрами в порядке сортировки; ниша без величины — внизу.
function mkList() {
  const fold = (t) => t.toLowerCase().replace(/ё/g, "е");
  const q = fold(mk.q.trim()), key = mk.sort, ns = mk.tb.niches;
  const val = (n) => (key === "score" ? (n.score.ok ? n.score.score : undefined) : key === "season" ? (n.months.length ? n.score.peak : undefined) : n.values[key]);
  return ns.map((_, i) => i)
    .filter((i) => (!q || fold(ns[i].name).includes(q)) && (mk.mp === "all" || ns[i].markets.includes(mk.mp)) && (!mk.season || ns[i].score.inSeason))
    .sort((x, y) => {
      if (key === "name") return mk.dir * ns[x].name.localeCompare(ns[y].name, "ru");
      const a = val(ns[x]), b = val(ns[y]);
      if (a === undefined || b === undefined) return (a === undefined) - (b === undefined);
      return mk.dir * (a - b);
    });
}
// mkSpark рисует продажи по месяцам; точка — пик.
function mkSpark(months, w, h) {
  if (!months.length) return "";
  const vals = months.map((m) => m.value), top = Math.max(...vals) || 1, step = months.length > 1 ? (w - 4) / (months.length - 1) : 0;
  const pts = vals.map((v, i) => [2 + i * step, h - 2 - (v / top) * (h - 6)]);
  const line = pts.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
  const pk = pts[vals.indexOf(top)];
  return `<svg class="mk-spark" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" aria-hidden="true"><polygon class="ar" points="2,${h} ${line} ${pts[pts.length - 1][0].toFixed(1)},${h}"/><polyline class="ln" points="${line}"/><circle class="pk" cx="${pk[0].toFixed(1)}" cy="${pk[1].toFixed(1)}" r="${w > 120 ? 3 : 2}"/></svg>`;
}
const mkRange = (n) => (n.months.length ? `${n.months[0].label} — ${n.months[n.months.length - 1].label}` : "");
function mkSeasonTip(n) {
  if (!n.months.length) return mkTip("Сезона нет", "в файле нет продаж ниши по месяцам");
  const s = n.score;
  return mkTip("Продажи по месяцам", `${mkRange(n)}${s.peak ? ` · пик в ${MK_IN[s.peak]}` + (s.inSeason ? " — скоро" : " — сейчас не сезон") : " · пик не найти: нужно хотя бы полгода"}`);
}
const MK_HEAD_TIP = { ...MK_TIP, season: "продажи ниши по месяцам; точка — пик", score: "0-100: рост, выручка на продавца, свобода от топ-10 и сезон; подробнее — наведите на число в строке" };
// mkShort — имя ниши без общего пути категории MPStats (как в макете); полностью — в подсказке.
function mkShort(name) {
  const p = mkIsMPS() && !mk.preview && mk.mps && mk.mps.path;
  return p && name.startsWith(p + "/") ? name.slice(p.length + 1) : name;
}
function mkRenderTable() {
  const shown = mkShown(), ns = mk.tb.niches;
  if (mk.sort !== "name" && !shown.includes(mk.sort)) { mk.sort = shown.includes("score") ? "score" : shown.includes("sales") ? "sales" : shown[0] || "name"; mk.dir = mk.sort === "name" ? 1 : -1; }
  const list = mkList();
  if (!list.includes(mk.sel)) mk.sel = list.length ? list[0] : -1;
  const th = (id, cls) => `<th class="${cls}"${mk.sort === id ? ` aria-sort="${mk.dir > 0 ? "ascending" : "descending"}"` : ""}>` +
    `<button type="button" data-mk-sort="${id}"${mkTip(mkLabel(id), (MK_HEAD_TIP[id] || "") + " · нажмите — сортировка")}>${esc(mkLabel(id))}${mk.sort === id ? (mk.dir > 0 ? " ↑" : " ↓") : ""}</button></th>`;
  const td = (n, id) => {
    if (id === "season") return `<td class="sp"${mkSeasonTip(n)}>${mkSpark(n.months, 80, 22)}</td>`;
    if (id === "score") return `<td class="n"><span class="mk-sc ${mkLevel(n.score)}"${mkScoreTip(n.score)}>${n.score.ok ? n.score.score : "—"}</span></td>`;
    const v = n.values[id];
    return `<td class="n${id === "growth" && v > 0 ? " up" : id === "growth" && v < 0 ? " down" : ""}">${mkVal(id, v)}</td>`;
  };
  $("#mk-table").innerHTML = `<thead><tr>${th("name", "")}${shown.map((id) => th(id, id === "season" ? "" : "n")).join("")}</tr></thead><tbody>` +
    list.map((i) => `<tr tabindex="0" data-mk-n="${i}" aria-selected="${i === mk.sel}"><td title="${esc(ns[i].name)}">${esc(mkShort(ns[i].name))}</td>${shown.map((id) => td(ns[i], id)).join("")}</tr>`).join("") + "</tbody>";
  $("#mk-none").hidden = list.length > 0;
  for (const b of document.querySelectorAll("[data-mk-by]")) b.setAttribute("aria-pressed", String(b.dataset.mkBy === mk.sort));
  mkRenderCard();
}
// mkWhy — выводы карточки из фактов домена; числа те же, что в таблице.
function mkWhy(n) {
  const s = n.score, v = n.values, out = [];
  if (v.growth !== undefined) {
    const g = mkVal("growth", v.growth);
    out.push(s.growth === "fast" ? `спрос растет быстро: ${g} к прошлому году` : s.growth === "falling" ? `спрос падает: ${g} к прошлому году` : `спрос растет умеренно: ${g}`);
  }
  if (v.top10 !== undefined) out.push(`топ-10 держат ${mkVal("top10", v.top10)} выручки — ${s.crowded ? "войти труднее" : "рынок не занят"}`);
  if (s.perSeller) out.push(`на продавца в среднем ${mkMoney(s.perSeller)} выручки в месяц`);
  if (s.peak) out.push(!s.inSeason ? `пик в ${MK_IN[s.peak]}: сейчас не сезон` : s.weeksFrom === 0 ? `пик сейчас, в ${MK_IN[s.peak]}` : `пик в ${MK_IN[s.peak]}: до него ${s.weeksFrom}-${s.weeksTo} недель`);
  const miss = s.missing.map((m) => MK_MISS[m]).filter(Boolean);
  if (!s.ok) out.push(`оценки нет: в файле нет ${miss.join(", ")}`);
  else if (miss.length) out.push(`оценка без ${miss.join(", ")}: веса остальных частей поделены заново`);
  return out;
}
function mkRenderCard() {
  const n = mk.tb.niches[mk.sel];
  if (!n) { $("#mk-card").innerHTML = ""; return; }
  const v = n.values, s = n.score, kv = [];
  const rev = v.revenue !== undefined ? v.revenue : v.sales !== undefined && v.price !== undefined ? v.sales * v.price : undefined;
  if (rev !== undefined) kv.push(["Выручка ниши", mkMoney(rev) + " в месяц", v.revenue !== undefined ? "из колонки выручки" : "продажи × средняя цена: колонки выручки в файле нет"]);
  if (v.sales !== undefined) kv.push(["Продажи", fmt(Math.round(v.sales)) + " шт в месяц", MK_TIP.sales]);
  if (v.sellers !== undefined) kv.push(["Продавцов", fmt(Math.round(v.sellers)), MK_TIP.sellers]);
  if (v.price !== undefined) kv.push(["Средняя цена", mkVal("price", v.price), MK_TIP.price]);
  if (n.markets.length) kv.push(["Маркетплейсы", n.markets.map((m) => MK_MP[m]).join(", "), MK_TIP.marketplace]);
  const inCmp = mk.cmp.includes(mk.sel);
  $("#mk-card").innerHTML = `<div class="mk-card-h"><h3 title="${esc(n.name)}">${esc(mkShort(n.name))}</h3><span class="mk-sc ${mkLevel(s)}"${mkScoreTip(s)}>${s.ok ? s.score : "—"}</span></div>` +
    (n.months.length ? `<div${mkSeasonTip(n)}>${mkSpark(n.months, 300, 70)}</div><div class="cap">продажи по месяцам: ${esc(mkRange(n))}</div>` : "") +
    `<dl>${kv.map(([k, val, t]) => `<dt${mkTip(k, t)}>${k}</dt><dd>${esc(val)}</dd>`).join("")}</dl>` +
    `<ul>${mkWhy(n).map((w) => `<li>${esc(w)}</li>`).join("")}</ul>` +
    `<div class="row">${mkIsMPS() && !mkLeaves.has(n.name) && !(mk.tb.leaf && mk.tb.niches.length === 1) ? `<button class="btn" type="button" data-mk-in="${esc(n.name)}"${mk.busy === n.name ? " disabled" : ""}${mkTip("Внутрь", "ниши внутри этой: ее подкатегории за те же дни; MPStats отвечает до 20 секунд")}>${mk.busy === n.name ? "загружаю…" : "Внутрь"}</button>` : ""}<button class="btn primary" type="button" data-mk-go-fc="${esc(n.name)}"${mkTip("Прогноз по этой нише", "вкладка «Прогноз»: три файла по этой нише — прошлый год, сейчас и свои продажи")}>Прогноз по этой нише</button>` +
    `<button class="btn mk-main" type="button" data-mk-cmp="${mk.sel}" aria-pressed="${inCmp}"${mkTip(inCmp ? "Убрать из сравнения" : "Сравнить", "до трех ниш рядом по тем же цифрам; лучшее в строке — зеленым")}>${inCmp ? "Убрать из сравнения" : "Сравнить"}</button></div>`;
}
// mkRenderCmp — две-три ниши рядом; лучшее в строке подсвечено.
function mkRenderCmp() {
  const ns = mk.tb.niches, list = mk.cmp.filter((i) => ns[i]);
  $("#mk-cmp").hidden = !list.length;
  if (!list.length) return;
  const rows = [["score", "Оценка", (n) => (n.score.ok ? n.score.score : undefined), (x) => String(x), 1],
    ["sales", "Продажи, шт/мес", (n) => n.values.sales, (x) => fmt(Math.round(x)), 1],
    ["revenue", "Выручка, ₽/мес", (n) => n.values.revenue, mkMoney, 1],
    ["perSeller", "На продавца", (n) => n.score.perSeller || undefined, mkMoney, 1],
    ["growth", "Рост к году", (n) => n.values.growth, (x) => mkVal("growth", x), 1],
    ["sellers", "Продавцов", (n) => n.values.sellers, (x) => fmt(Math.round(x)), -1],
    ["top10", "Доля топ-10", (n) => n.values.top10, (x) => mkVal("top10", x), -1],
    ["peak", "Пик", (n) => n.score.peak || undefined, (x) => MK_MON[x], 0]]
    .filter(([, , get]) => list.some((i) => get(ns[i]) !== undefined));
  const cell = ([, , get, show, better]) => {
    const vals = list.map((i) => get(ns[i])), known = vals.filter((x) => x !== undefined);
    const best = better && known.length > 1 ? (better > 0 ? Math.max(...known) : Math.min(...known)) : undefined;
    return vals.map((x) => `<td class="${x !== undefined && x === best ? "best" : ""}">${x === undefined ? "—" : esc(show(x))}</td>`).join("");
  };
  $("#mk-cmp").innerHTML = `<div class="mk-cmp-h"><span>Сравнение ниш · ${list.length} из 3</span><button class="btn" type="button" data-mk-cmp-clear${mkTip("Очистить сравнение", "убрать все ниши из сравнения")}>Очистить</button></div>` +
    `<table><thead><tr><th></th>${list.map((i) => `<th>${esc(ns[i].name)}<button class="x" type="button" data-mk-cmp="${i}" aria-label="Убрать ${esc(ns[i].name)}">✕</button></th>`).join("")}</tr></thead>` +
    `<tbody>${rows.map((r) => `<tr><td${mkTip(r[1], r[4] > 0 ? "лучше — больше" : r[4] < 0 ? "лучше — меньше" : "месяц пика продаж")}>${r[1]}</td>${cell(r)}</tr>`).join("")}</tbody></table>`;
}
function mkRenderProbs() {
  const p = mk.tb.problems;
  $("#mk-probs").hidden = !p.length;
  $("#mk-probs-sum").textContent = `Не прочитано строк: ${p.length}`;
  $("#mk-probs-list").innerHTML = p.map((x) => `<li>строка ${x.row}: ${esc(x.reason)}</li>`).join("");
}
$("#markets-view").addEventListener("click", (e) => {
  const cmp = e.target.closest("[data-mk-cmp]");
  if (cmp) {
    hideTip();
    const i = +cmp.dataset.mkCmp;
    if (mk.cmp.includes(i)) mk.cmp = mk.cmp.filter((x) => x !== i);
    else if (mk.cmp.length >= 3) { toast("Сравнение", " · не больше трех ниш: уберите одну"); return; }
    else mk.cmp = [...mk.cmp, i];
    mkRenderCard(); mkRenderCmp();
    return;
  }
  if (e.target.closest("[data-mk-cmp-clear]")) { mk.cmp = []; mkRenderCard(); mkRenderCmp(); return; }
  const mp = e.target.closest("[data-mk-mp]");
  if (mp) { mk.mp = mp.dataset.mkMp; mkRenderFilters(); mkRenderTable(); return; }
  const by = e.target.closest("[data-mk-by]");
  if (by) { mk.sort = by.dataset.mkBy; mk.dir = -1; mkRenderTable(); return; }
  const b = e.target.closest("[data-mk-sort]");
  if (b) {
    const id = b.dataset.mkSort;
    if (mk.sort === id) mk.dir = -mk.dir; else { mk.sort = id; mk.dir = id === "name" ? 1 : -1; }
    mkRenderTable();
    const again = document.querySelector(`[data-mk-sort="${id}"]`); if (again) again.focus();
    return;
  }
  const tr = e.target.closest("[data-mk-n]");
  if (tr) { mk.sel = +tr.dataset.mkN; mkRenderTable(); }
});
$("#mk-season").addEventListener("change", (e) => { mk.season = e.target.checked; mkRenderTable(); });
$("#mk-table").addEventListener("keydown", (e) => {
  const tr = e.target.closest("[data-mk-n]");
  if (!tr) return;
  const sib = e.key === "ArrowDown" ? tr.nextElementSibling : e.key === "ArrowUp" ? tr.previousElementSibling : e.key === "Enter" ? tr : null;
  if (!sib) return;
  e.preventDefault();
  mk.sel = +sib.dataset.mkN;
  mkRenderTable();
  const now = document.querySelector(`[data-mk-n="${mk.sel}"]`); if (now) now.focus();
});
$("#mk-q").addEventListener("input", (e) => { mk.q = e.target.value; if (mk.tb && !mk.tb.needName) mkRenderTable(); mkPaths(); });
// mkPaths — поиск ниши ищет и по всем 3 562 путям MPStats (отзыв 14.11: «загрузить
// все, а потом отфильтровать»): щелчок — ниши этого пути с цифрами.
function mkPaths() {
  const box = $("#mk-paths"), q = (mk.q || "").trim().toLowerCase().replace(/ё/g, "е");
  const words = q.split(/\s+/).filter(Boolean);
  if (!mkIsMPS() || !words.length || !mk.cats) { box.hidden = true; return; }
  const hit = mk.cats.filter((p) => { const f = p.toLowerCase().replace(/ё/g, "е"); return words.every((w) => f.includes(w)); });
  box.hidden = false;
  box.innerHTML = `<div class="hd">Категории MPStats по «${esc(mk.q.trim())}»: ${fmt(hit.length)}</div>` +
    (hit.length ? hit.slice(0, 40).map((p) => `<button type="button" class="lnk" data-mk-path="${esc(p)}"${mkTip(p, "ниши этого пути с цифрами MPStats за те же дни")}>${esc(p)}</button>`).join("") + (hit.length > 40 ? `<span class="muted">…и еще ${fmt(hit.length - 40)}: уточните слова</span>` : "") : `<span class="muted">путей с этими словами нет: в списке MPStats бывают старые имена («Мужчинам», а не «Мужская одежда») — попробуйте другое слово или впишите путь в поле категории</span>`);
}
$("#mk-paths").addEventListener("click", (e) => {
  const b = e.target.closest("[data-mk-path]");
  if (!b) return;
  hideTip(); const m = mk.pendingMps || mk.mps || {};
  mk.q = ""; $("#mk-q").value = ""; mkPaths();
  mkReadMPS(b.dataset.mkPath, m.from, m.to, m.days);
});
$("#mk-q").addEventListener("keydown", (e) => {
  if (e.key === "Escape" && e.target.value) { e.preventDefault(); e.stopPropagation(); e.target.value = ""; mk.q = ""; mkRenderTable(); }
});
// --- Маркеты → Прогноз (#580 шаг 2) -----------------------------------------------
// Три файла, расчет формулой в Go (MarketsForecast), итоги, график по дням.
// Окно помнит только пути — в localStorage, удобство одного Мака.
const fc = { paths: ["", "", ""], v: null, niche: "", busy: false, cabs: [] };
const fcCabName = (id) => (fc.cabs.find((c) => c.id === id) || {}).name || "кабинет";
// Свои продажи из кабинета: «ozon:<id>» или «ozon:<id>#SKU,SKU» — выбранные товары
// едут в источнике, и «Прогноз» с «Планом» считают по одному выбору.
const fcCab = (p) => p.slice("ozon:".length).split("#")[0];
const fcSkus = (p) => (p.split("#")[1] || "").split(",").filter(Boolean);
const fcOwnOf = (id, skus) => "ozon:" + id + (skus.length ? "#" + skus.join(",") : "");
const FC_KEY = "dvk.markets.forecast";
const FC_SLOTS = [
  ["1 · Ниша, прошлый год", "Ниша, прошлый год", "выгрузка сервиса аналитики с продажами ниши по дням (дата — колонкой или строкой) за тот же период, что в файле 2, но год назад, и за месяцы после него — например, сен-дек 2025. Не «Товары категории» MPStats: там итог за период по товару, дней нет"],
  ["2 · Ниша, сейчас", "Ниша, сейчас", "та же выгрузка продаж ниши по дням за последние недели — например, сен-окт 2026; «Товары категории» не подойдут"],
  ["3 · Свои продажи", "Свои продажи", "из кабинета Ozon по ключу (90 дней, без отмен) или отчет площадки и своя таблица: дата и количество за те же недели"],
];
const FC_WD = ["вс", "пн", "вт", "ср", "чт", "пт", "сб"];
const fcDate = (s) => new Date(s + "T00:00:00");
const fcDay = (s) => { const d = fcDate(s); return `${d.getDate()} ${MON_GEN[d.getMonth()]}, ${FC_WD[d.getDay()]}`; };
const MON_GEN = ["января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"];
try { const p = JSON.parse(localStorage.getItem(FC_KEY) || "null"); if (Array.isArray(p) && p.length === 3) fc.paths = p.map(String); } catch { /* без хранилища — пустые поля */ }
function fcSave() { try { localStorage.setItem(FC_KEY, JSON.stringify(fc.paths)); } catch { /* окно просто не вспомнит файлы */ } }
// «Конкуренты» (#613): топ продавцов ниши из MPStats и изменения к прошлому периоду.
const rv = { seq: 0 };
function rvPage() {
  mkLoadCats(); // подсказки путей MPStats
  const p = $("#rv-path");
  if (!p.value) p.value = (mk.mps && mk.mps.path) || (fc.paths[0].startsWith("mpstats:") ? fcMpsPath(fc.paths[0]) : "");
}
const rvPct = (x) => `${x > 0 ? "+" : x < 0 ? "−" : ""}${Math.round(Math.abs(x) * 100)} %`;
function rvCh(x, title) {
  if (Math.round(Math.abs(x) * 100) === 0) return ""; // «±0 %» — не изменение
  return `<span class="rv-ch ${x > 0 ? "up" : "dn"}"${mkTip(title, "к прошлому такому же периоду")}>${rvPct(x)}</span>`;
}
function rvRender(v) {
  $("#rv-wrap").hidden = $("#rv-how").hidden = $("#rv-note").hidden = !v;
  if (!v) return;
  $("#rv-note").textContent = `${v.path} · ${v.period}, сравнение с ${v.prev}` + (v.note ? " · " + v.note : "");
  const n = (x) => `<td class="n">${x}</td>`;
  $("#rv-table").innerHTML = `<thead><tr><th>Продавец</th><th class="n">Доля ниши</th><th class="n">Продажи, шт</th><th class="n">Выручка</th><th class="n">Средняя цена</th><th class="n">Товаров</th><th class="n">Рейтинг</th></tr></thead><tbody>` +
    (v.rows.length ? v.rows.map((r) => `<tr><td>${esc(r.name || "—")}${r.new ? ` <span class="mk-pill peak"${mkTip("Новый", "в прошлом периоде у продавца не было продаж в нише или его не было среди продавцов, которых отдает MPStats (до 200 крупнейших)")}>новый</span>` : ""}</td>` +
      n(`${Math.round(r.share * 100)} %`) + n(fmt(Math.round(r.sales)) + rvCh(r.salesChange, "Продажи")) + n(fmt(Math.round(r.revenue)) + " ₽") +
      n(fmt(Math.round(r.avgPrice)) + " ₽" + rvCh(r.priceChange, "Средняя цена")) +
      n(fmt(r.items) + (r.itemsAdded ? `<span class="rv-ch up"${mkTip("Новых товаров", "насколько выросло число товаров продавца в нише: новинки или новые размеры")}>+${fmt(r.itemsAdded)}</span>` : "")) +
      n(r.rating ? r.rating.toFixed(1) : "—") + "</tr>").join("") : `<tr><td colspan="7">В нише за эти дни продаж нет.</td></tr>`) + "</tbody>";
}
$("#rv-go").addEventListener("click", async () => {
  hideTip();
  if (!native() || !native().MarketsCompetitors) return mkErr("Конкуренты работают в окне приложения.");
  const path = $("#rv-path").value.trim();
  if (!path) return mkErr("Впишите нишу: путь категории Ozon, как в MPStats.");
  const seq = ++rv.seq;
  mkErr(""); $("#rv-go").textContent = "Читаю MPStats…"; $("#rv-go").disabled = true;
  try {
    const v = await native().MarketsCompetitors(path, Number($("#rv-days").value));
    if (seq === rv.seq) rvRender(v);
  } catch (err) { if (seq === rv.seq) { rvRender(null); if (!$("#mk-rv").hidden) mkErr("Конкуренты не прочитаны: " + errText(err)); } } // на чужую вкладку ошибка не переезжает (ревью #619)
  $("#rv-go").textContent = "Показать"; $("#rv-go").disabled = false;
});
// Each marketplace remembers its own last section while «Маркеты» is open.
const MARKET_PANES = {
  ozon: ["niche", "forecast", "shop", "draft", "attention", "ads", "plan", "rivals"],
  yandex: ["yandex", "yandex-orders", "yandex-stocks"],
  wb: ["wb", "wb-orders", "wb-stocks", "wb-forecast"],
  management: ["management"],
};
function loadMarketManagementClient() {
  if (typeof window.mountMarketReport === "function") return Promise.resolve();
  return new Promise((resolve, reject) => {
    const script = document.createElement("script");
    script.src = "/market-report/app.js";
    script.onload = resolve;
    script.onerror = () => {
      script.remove();
      reject(new Error("интерфейс отчета недоступен"));
    };
    document.head.append(script);
  });
}
async function openMarketManagement() {
  const panel = $("#mk-management");
  if (panel.dataset.status === "ready") {
    panel.dispatchEvent(new Event("market-report-open"));
    return;
  }
  if (panel.dataset.status === "loading") return;
  panel.dataset.status = "loading";
  try {
    const url = "/market-report/";
    const [response] = await Promise.all([fetch(url), loadMarketManagementClient()]);
    if (!response.ok) throw new Error("экран отчета недоступен");
    const doc = new DOMParser().parseFromString(await response.text(), "text/html");
    const content = doc.querySelector(".market-ledger");
    if (!content || typeof window.mountMarketReport !== "function") throw new Error("неполный комплект интерфейса");
    panel.replaceChildren(...content.childNodes);
    window.mountMarketReport(panel, url, (title, text, tone) => toast(title, text ? " · " + text : "", null, tone));
    panel.dataset.status = "ready";
  } catch (error) {
    panel.dataset.status = "error";
    console.warn("Markets report failed to open", error);
    const retry = document.createElement("button");
    retry.type = "button";
    retry.className = "btn";
    retry.textContent = "Повторить";
    retry.onclick = openMarketManagement;
    const notice = document.createElement("div");
    notice.className = "mk-lead";
    notice.append(retry);
    panel.replaceChildren(notice);
    if (!panel.hidden) toast("Не удалось открыть отчет", " · Нажмите «Повторить». Если ошибка повторится, откройте DVK заново.", null, "bad");
  }
}
const marketSection = new Map();
function mkTab(id, target, { deferDraftNiches = false } = {}) {
  const market = Object.keys(MARKET_PANES).find(name => MARKET_PANES[name].includes(id));
  if (!market) return;
  ++navigationVersion;
  marketSection.set(market, id);
  const switchedMarket = mkPlatform() !== market;
  $("#markets-view").dataset.market = market;
  mkApply();
  for (const item of document.querySelectorAll("[data-market-page]")) {
    item.setAttribute("aria-pressed", String(item.dataset.marketPage === market));
  }
  for (const nav of document.querySelectorAll("[data-market-nav]")) nav.hidden = nav.dataset.marketNav !== market;
  for (const section of document.querySelectorAll("[data-market-content]")) section.hidden = section.dataset.marketContent !== market;
  mkErr(""); // сообщение одной вкладки не переезжает на другую (живая проверка 14.11)
  for (const t of document.querySelectorAll("[data-mk-tab]")) t.setAttribute("aria-selected", String(t.dataset.mkTab === id));
  for (const el of document.querySelectorAll('[data-mk-pane]')) el.hidden = el.dataset.mkPane !== id;
  $("#mk-mps-bar").hidden = id !== "niche" || !(mk.mpsOpen || mkIsMPS()); // панель MPStats — по своему состоянию
  if (id === "management") return openMarketManagement();
  if (id === "forecast") { fcRender(); if (native() && native().Connections) shCabinets().then((r) => { fc.cabs = r; fcRender(); }); } else if (id === "shop") return openShop(target); else if (id === "ads") return openAds(target); else if (id === "attention") return marketAttention.open(target); else if (id === "draft") marketDraft.open({ deferNiches: deferDraftNiches }); else if (market === "yandex") {
    $("[data-market-content=yandex]").dataset.ymSection = id;
    if (switchedMarket || id === "yandex") openYandexMarket();
  } else if (market === "wb") {
    $("#wb-title").textContent = id === "wb-orders" ? "Заказы магазина" : id === "wb-stocks" ? "Остатки магазина" : id === "wb-forecast" ? "Базовый прогноз" : "Ваш магазин";
    $("[data-market-content=wb]").dataset.wbSection = id;
    openWildberries();
  } else if (id === "plan") plPage(); else if (id === "rivals") rvPage(); else mkRender(); // «Ниша» сама решает, что из нее видно
}
$("#markets-view").addEventListener("click", (e) => {
  const page = e.target.closest("[data-market-page]");
  if (page) {
    const market = page.dataset.marketPage;
    hideTip();
    mkTab(marketSection.get(market) || MARKET_PANES[market][0]);
    return;
  }
  const t = e.target.closest("[data-mk-tab]");
  if (t) { hideTip(); mkTab(t.dataset.mkTab); return; }
  if (e.target.closest("[data-mk-conn]")) { hideTip(); return void openSettings("conn"); }
  const inn = e.target.closest("[data-mk-in]");
  if (inn) { hideTip(); const m = (mk.preview ? mk.pendingMps : mk.mps) || {}; return void mkReadMPS(inn.dataset.mkIn, m.from, m.to, m.days, true); }
  const go = e.target.closest("[data-mk-go-fc]");
  if (go) {
    hideTip();
    fc.niche = go.dataset.mkGoFc;
    fc.nicheFromFile = !mkIsMPS(); // путь из файла MPStats может не узнать
    if (fc.paths[0].startsWith("mpstats:")) { // источник MPStats берет новую нишу, а не считает прежнюю (ревью #605)
      const id = fc.paths[0].slice(8, fc.paths[0].indexOf("|"));
      fc.paths[0] = fc.paths[1] = `mpstats:${id}|${fc.niche}`; fc.v = null; fc.ask = false; $("#mk-model").hidden = true; fcSave();
    }
    mkTab("forecast");
    return;
  }
});
// «Маркеты → Реклама»: окно показывает последний отчёт кабинета и выбранный период.
let adsSeq = 0, adsReport = null, adsReportRevision = 0, adsScenarioSeq = 0;
const adsPending = new Map(), adsSelections = new Map();
const adsPendingHint = "Ozon ещё формирует отчёт. DVK проверяет готовность первые несколько минут, пока эта вкладка открыта. Можно нажать «Проверить готовность» вручную.";
const adsLoadHint = "Загрузите статистику для выбранной кампании и периода.";
const adsWindow = () => ({ campaign: $("#ads-campaign").value, from: $("#ads-from").value, to: $("#ads-to").value });
const adsSameWindow = (a, b) => !!a && a.campaign === b.campaign && a.from === b.from && a.to === b.to;
const adsStamp = (value) => new Date(value).toLocaleString("ru-RU", { dateStyle: "short", timeStyle: "short" });
const adsDecimal = (value) => value == null || value === "" ? "—" : String(value).replace(".", ",");
const adsCount = (value) => value == null ? "—" : fmt(value);
const adsPercent = (value) => value == null ? "—" : value.toLocaleString("ru-RU", { maximumFractionDigits: 2 }) + " %";
const adsMoney = (value) => value == null || value === "" ? "—" : adsDecimal(value) + " ₽";
let adsScenarioRows = [];
const adsBidFields = ["#ads-bid-a", "#ads-bid-b", "#ads-bid-c"];
const adsHistory = $("#ads-history"), adsHistorySKU = $("#ads-history-sku");
let adsHistorySeq = 0;

function adsRenderReport(report) {
  adsReport = report;
  ++adsReportRevision;
  if (report) {
    const snapshot = JSON.stringify([$("#ads-cab").value, report.campaign, report.model, report.from, report.to, report.loadedAt]);
    if (snapshot !== adsProfitSnapshot) {
      adsProfitSnapshot = snapshot;
      adsProfitCosts.clear();
      adsProfitModelCosts.clear();
    }
  }
  adsProfitOptions([]);
  const summary = $("#ads-summary");
  summary.hidden = !report;
  $("#ads-details").hidden = $("#ads-result").hidden = !report?.rows?.length;
  if (!report) { adsScenarioRows = []; adsResetScenario(); adsHistoryOptions([]); return; }
  const campaign = [...$("#ads-campaign").options].find((o) => o.value === report.campaign)?.textContent || report.campaign;
  summary.textContent = `${campaign} · ${report.from} — ${report.to} · оплата за клик · загружено ${adsStamp(report.loadedAt)}`;
  const loaded = new Date(report.loadedAt);
  if (!Number.isNaN(loaded.getTime())) {
    const day = new Intl.DateTimeFormat("en-CA", { timeZone: "Europe/Moscow", year: "numeric", month: "2-digit", day: "2-digit" }).format(loaded);
    if (report.to >= day) summary.textContent += " · Включён незавершённый день по Москве. Для сверки обновите отчёт после окончания периода.";
  }
  $("#ads-history-campaign").textContent = `Кампания «${campaign}»`;
  $("#ads-bid-note").textContent = [
    report.bidsAt ? `Снимок ставок Ozon на ${adsStamp(report.bidsAt)}.` : "Снимок ставок отсутствует.",
    ...(report.bidsWarnings || []),
    ...(report.historyWarning ? [report.historyWarning] : []),
    ...(report.rows?.some((row) => row.modelAttributed) ?
      ["Продажи в продвижении включают продажи моделей товара. Если в отчете указано их количество, внесите расходы на модели отдельной суммой."] : []),
    ...(report.rows?.some((row) => row.salesConflict) ?
      ["В отдельных строках нулевые продажи в продвижении расходятся с ДРР Ozon. Эти суммы исключены из расчётов. Сверьте рекламный отчёт по тому же SKU и периоду."] : []),
  ].join(" ");
  const extras = report.rows?.filter(row => row.inCampaign === false) || [];
  const anyCurrent = report.rows?.some(row => row.inCampaign === true);
  $("#ads-other-label").hidden = !extras.length;
  $("#ads-include-other").checked = !anyCurrent;
  $("#ads-other-text").textContent = "Показать вне текущего состава: " + extras.length + ". Расход этих строк за период: " + adsSpendSum(extras);
  adsRenderRows(true);
}

function adsSpendSum(rows) {
  let cents = 0n;
  for (const row of rows) {
    const m = /^(-?)([0-9]+)(?:[.,]([0-9]{1,2}))?$/.exec(row.spend ?? "");
    if (!m) return "нет данных";
    cents += BigInt(m[1] + m[2] + (m[3] || "").padEnd(2, "0"));
  }
  const digits = (cents < 0n ? -cents : cents).toString().padStart(3, "0");
  return (cents < 0n ? "−" : "") + digits.slice(0, -2) + "," + digits.slice(-2) + " ₽";
}

function adsRenderRows(resetBids = false) {
  const query = $("#ads-q").value.trim();
  const all = adsReport?.rows || [];
  const includeOther = $("#ads-include-other").checked;
  const filtered = all.filter(r => query ? r.sku.includes(query) : includeOther || r.inCampaign !== false);
  // ponytail: первые 200 строк и SKU сценария; длинный отчет можно сузить фильтром.
  const rows = filtered.slice(0, 200);
  $("#ads-rows").innerHTML = rows.map((r) => {
    const cells = [adsDecimal(r.currentBid), adsDecimal(r.competitiveBid),
      r.averageCpc?.toLocaleString("ru-RU", { maximumFractionDigits: 2 }) ?? "—",
      adsCount(r.impressions), adsCount(r.clicks), adsPercent(r.ctr), adsCount(r.carts),
      adsCount(r.orders), adsCount(r.soldUnits), adsDecimal(r.spend), adsDecimal(r.sales),
      adsPercent(r.actualDrr), adsPercent(r.overallDrr)];
    return `<tr><th scope="row">${shOzonSKU(r.sku)}${r.inCampaign === false ? "<small> · вне текущего состава</small>" : ""}</th>${cells.map((value) => `<td>${esc(value)}</td>`).join("")}</tr>`;
  }).join("");
  $("#ads-result").hidden = !rows.length;
  $("#ads-count").textContent = filtered.length ? `Показано ${rows.length} из ${filtered.length}` : "Товары с таким SKU не найдены.";
  if (all.length) {
    const status = all.some(r => r.inCampaign == null) ? " Состав подтверждён не для всех SKU." : "";
    $("#ads-count").textContent += " · Расход по всему отчёту: " + adsSpendSum(all) + ". " +
      "В показанных строках: " + adsSpendSum(rows) + "." + status;
  }
  const select = $("#ads-scenario-sku");
  const previous = adsScenarioRows[select.selectedIndex];
  const counts = new Map();
  for (const row of rows) counts.set(row.sku, (counts.get(row.sku) || 0) + 1);
  adsScenarioRows = rows;
  select.replaceChildren(...rows.map((row, index) => counts.get(row.sku) > 1
    ? new Option(`${row.sku} · строка ${index + 1} · клики ${adsCount(row.clicks)}`, `${row.sku}:${index}`)
    : new Option(row.sku, row.sku)));
  const retained = rows.indexOf(previous);
  if (retained >= 0) select.selectedIndex = retained;
  else if (previous && counts.get(previous.sku) === 1) select.value = previous.sku;
  $("#ads-scenario").hidden = !rows.length;
  adsHistoryOptions(rows, resetBids);
  adsProfitOptions(rows);
  if (resetBids || retained < 0) adsPrefillScenario();
  else adsResetScenario();
}

function adsHistoryOptions(rows, refresh = false) {
  const previous = adsHistorySKU.value;
  adsHistorySKU.replaceChildren(...rows.map((row) => new Option(row.sku, row.sku)));
  if (rows.some((row) => row.sku === previous)) adsHistorySKU.value = previous;
  adsHistory.hidden = !rows.length || !native()?.MarketsOzonAdsHistory;
  if (adsHistory.hidden) {
    ++adsHistorySeq;
    adsHistory.open = false;
  } else if (adsHistory.open && (refresh || previous !== adsHistorySKU.value)) {
    adsReadHistory();
  }
}

function adsHistoryTable(header, rows, name) {
  return `<div class="mk-plan-wrap" tabindex="0" role="region" aria-label="${esc(name)}"><table class="mk-plan-table">
    <thead><tr>${header.map((value) => `<th scope="col">${esc(value)}</th>`).join("")}</tr></thead>
    <tbody>${rows.map(([key, ...values]) => `<tr><th scope="row">${esc(key)}</th>${values.map((value) => `<td>${esc(value)}</td>`).join("")}</tr>`).join("")}</tbody>
    </table></div>`;
}
function adsHistoryResult(history) {
  const stamp = (value) => Number.isNaN(Date.parse(value)) ? "—" : adsStamp(value);
  const bids = (history?.bidSnapshots || []).map((row) => [stamp(row.at), adsMoney(row.currentBid), adsMoney(row.competitiveBid)]);
  const days = (history?.dailyResults || []).map((row) => [row.date || "—", adsCount(row.impressions), adsCount(row.clicks),
    adsPercent(row.ctr), adsCount(row.orders), adsMoney(row.spend), adsMoney(row.sales), stamp(row.loadedAt)]);
  $("#ads-history-bids").innerHTML = bids.length
    ? adsHistoryTable(["Время снимка", "Ставка", "Конкурентная ставка"], bids, "Таблица снимков ставок")
    : '<p class="mk-fc-note">Снимков ставок пока нет. DVK сохраняет их при загрузке доступных ставок.</p>';
  $("#ads-history-days").innerHTML = days.length
    ? adsHistoryTable(["День отчета", "Показы", "Клики", "CTR", "Заказы", "Расход", "Продажи в продвижении", "Данные получены"], days, "Таблица результатов по дням")
    : '<p class="mk-fc-note">Дневных результатов пока нет. Выберите один день в фильтре периода и нажмите «Загрузить статистику».</p>';
}
async function adsReadHistory() {
  const seq = ++adsHistorySeq, app = native();
  const cabinet = $("#ads-cab").value, campaign = adsReport?.campaign, sku = adsHistorySKU.value;
  if (adsHistory.hidden || !adsHistory.open || !cabinet || !campaign || !sku || !app?.MarketsOzonAdsHistory) return;
  const note = $("#ads-history-note"), results = $("#ads-history-results");
  const current = () => seq === adsHistorySeq && adsHistory.open && !adsHistory.hidden;
  note.textContent = "Читаю историю наблюдений…";
  results.hidden = true;
  try {
    const history = await app.MarketsOzonAdsHistory(cabinet, campaign, sku);
    if (!current()) return;
    adsHistoryResult(history);
    results.hidden = false;
    note.textContent = "";
  } catch (err) {
    if (current()) note.textContent = `Не удалось открыть историю. ${errText(err)} Нажмите «Обновить историю», чтобы попробовать снова.`;
  }
}
adsHistory.addEventListener("toggle", adsReadHistory);
adsHistorySKU.addEventListener("change", adsReadHistory);
$("#ads-history-refresh").addEventListener("click", adsReadHistory);

// Performance uses millionths of a ruble. The scenario accepts whole kopecks.
function adsScenarioBid(raw, label, example) {
  if (!raw) return { value: example, note: label + " — пример." };
  const [rubles, fraction = ""] = String(raw).split(".");
  const value = rubles + "," + (fraction + "00").slice(0, 2);
  if (!/[1-9]/.test(fraction.slice(2))) return { value, note: "" };
  const source = label + " в Ozon — " + adsMoney(raw);
  if (value === "0,00") return { value: "", note: source + ", меньше копейки. Введите ставку для сравнения." };
  return { value, note: source + ". Для примера округлили вниз до " + value + " ₽." };
}

function adsPrefillScenario() {
  const row = adsResetScenario();
  $("#ads-bid-a").value = "5";
  $("#ads-bid-b").value = adsScenarioBid(row?.currentBid, "Б", "10").value;
  $("#ads-bid-c").value = adsScenarioBid(row?.competitiveBid, "В", "11").value;
}

function adsResetScenario() {
  ++adsScenarioSeq;
  $("#ads-scenario-answer").replaceChildren();
  const row = adsScenarioRows[$("#ads-scenario-sku").selectedIndex];
  $("#ads-scenario-base").textContent = row
    ? `Основа расчета · ${adsCount(row.clicks)} кликов · продажи в продвижении ${adsMoney(row.sales)} · фактический расход ${adsMoney(row.spend)} · средний клик ${row.averageCpc == null ? "—" : adsMoney(row.averageCpc.toFixed(2))}. ${adsScenarioBid(row.currentBid, "Б", "10").note} ${adsScenarioBid(row.competitiveBid, "В", "11").note}`
    : "";
  return row;
}

$("#ads-scenario-sku").addEventListener("change", adsPrefillScenario);
for (const id of [...adsBidFields, "#ads-target-drr"]) $(id).addEventListener("input", adsResetScenario);
$("#ads-scenario-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const row = adsResetScenario(), seq = adsScenarioSeq, app = native();
  if (!row || !app?.MarketsOzonAdsScenario) return;
  const answer = $("#ads-scenario-answer");
  const bids = adsBidFields.map((id) => $(id).value.trim());
  const target = $("#ads-target-drr").value.trim();
  const requests = bids.map(async (bid) => app.MarketsOzonAdsScenario(bid, row.clicks, row.sales ?? ""));
  const targetRequest = target ? app.MarketsOzonAdsTarget(target, row.clicks, row.sales ?? "") : "";
  const results = await Promise.allSettled([...requests, targetRequest]);
  if (seq !== adsScenarioSeq) return;
  const labels = ["Ставка А", "Ставка Б", "Ставка В"];
  for (const [i, result] of results.slice(0, bids.length).entries()) {
    const item = document.createElement("p");
    item.textContent = result.status === "fulfilled"
      ? `${labels[i]} (${adsMoney(bids[i])}) · потолок расхода ${adsMoney(result.value.expenseCap)} · сценарный ДРР ${adsPercent(result.value.drr)}`
      : `${labels[i]} · ${errText(result.reason)}`;
    answer.append(item);
  }
  if (results[0].status === "fulfilled" && row.clicks > 0) {
    const explanation = document.createElement("small");
    explanation.textContent = `Пример А: ${adsCount(row.clicks)} кликов × ${adsMoney(bids[0])} = ${adsMoney(results[0].value.expenseCap)}. Это верхняя граница при такой цене каждого клика. Реальный расход за период — ${adsMoney(row.spend)}.`;
    answer.append(explanation);
  }
  if (!target) return;
  const result = results[bids.length];
  const item = document.createElement("p");
  if (result.status === "rejected") {
    item.textContent = errText(result.reason);
  } else {
    item.textContent = result.value === ""
      ? "Предел ставки для заданного ДРР недоступен без кликов и суммы продаж."
      : `Для ДРР ${target}% при том же объеме · до ${adsMoney(result.value)} за клик`;
  }
  answer.append(item);
});

// ponytail: затраты действуют для открытого отчета. Для сохранения нужна явная
// связь кабинетов и версионирование периода затрат.
const adsProfitCosts = new Map(), adsProfitModelCosts = new Map();
let adsProfitSeq = 0, adsProfitPrompt = "", adsProfitSnapshot = "";

function adsProfitOptions(rows) {
  const section = $("#ads-profitability"), select = $("#ads-profit-sku"), previous = select.value;
  section.hidden = !rows.length || !native()?.MarketsOzonAdsProfitability;
  // Profitability uses every row, even when a filter hides a duplicate.
  const seen = new Set();
  const duplicate = rows.length && adsReport?.rows?.find(row => {
    if (seen.has(row.sku)) return true;
    seen.add(row.sku);
    return false;
  });
  $("#ads-profit-form").hidden = !!duplicate;
  select.replaceChildren(...(duplicate ? [] : rows).map(row => new Option(row.sku, row.sku)));
  if (!duplicate && rows.some(row => row.sku === previous)) select.value = previous;
  adsProfitSelect();
  if (duplicate) {
    $("#ads-profit-basis").textContent = `В отчёте несколько строк для SKU ${duplicate.sku}. Для расчёта окупаемости нужна одна строка на товар. Сверьте выгрузку Ozon.`;
  }
}

function adsProfitClear() {
  ++adsProfitSeq;
  adsProfitPrompt = "";
  $("#ads-profit-copy").hidden = true;
  $("#ads-bid-advice").hidden = true;
  $("[data-profit-product]").replaceChildren();
  $("[data-profit-campaign]").replaceChildren();
  $("#ads-profit-note").hidden = true;
}

function adsProfitModelUnits(row) {
  const units = row?.modelSoldUnits;
  return row?.modelAttributed && Number.isSafeInteger(units) && units > 0 &&
    Number.isSafeInteger(row.soldUnits) && units <= row.soldUnits ? units : null;
}

function adsProfitUnitOffer(row) {
  const report = adsReport, form = $("#sh-card form[data-sh-unit]");
  if (!form || !row || report?.model !== "CPC" || !report.from || !report.to) return null;
  const shop = sh.v, product = shop?.products?.[sh.sel];
  if (shop?.source !== "ozon" || $("#sh-cab")?.value !== shop.path || String(product?.sku ?? "") !== row.sku ||
      shop.from !== report.from || shop.to !== report.to) return null;
  const modelUnits = adsProfitModelUnits(row);
  if (!Number.isSafeInteger(row.soldUnits) || row.soldUnits <= 0 || !(Number(row.sales) > 0) ||
      (row.modelAttributed && (modelUnits === null || modelUnits === row.soldUnits))) return null;
  const key = JSON.stringify([shop.path, product.sku, product.article]);
  if (form.dataset.shUnit !== key) return null;
  const state = shUnitScenarios.get(key);
  const answer = state && shUnitFormAnswer(form, product, state, { ignoreAdvertising: true });
  if (!answer?.calculated || !answer.costBeforeAds || !shop.file) return null;
  return { value: shUnitDecimal(answer.costBeforeAds), shop: shop.file, price: answer.fields.price };
}

function adsProfitPaintUnitSource(sku, row) {
  const cost = adsProfitCosts.get(sku), offer = adsProfitUnitOffer(row);
  const applied = offer && cost?.shop === offer.shop && cost.value === offer.value && cost.price === offer.price;
  $("#ads-profit-unit-offer").hidden = !offer || applied;
  $("#ads-profit-unit-caption").textContent = offer
    ? `${adsMoney(offer.value)} за штуку из магазина «${offer.shop}» при цене сценария ${adsMoney(offer.price)}. Сверьте магазин с рекламным кабинетом.` : "";
  const source = $("#ads-profit-unit-source");
  source.hidden = !cost?.shop;
  source.textContent = cost?.shop ? `Из юнит-экономики магазина «${cost.shop}». Цена сценария ${adsMoney(cost.price)}.` : "";
}

function adsProfitSelect() {
  adsProfitClear();
  const sku = $("#ads-profit-sku").value;
  const row = adsReport?.rows?.find((item) => item.sku === sku);
  const modelUnits = adsProfitModelUnits(row);
  $("#ads-profit-cost").value = adsProfitCosts.get(sku)?.value || "";
  $("#ads-profit-model-cost").value = adsProfitModelCosts.get(sku) || "";
  $("#ads-profit-cost-label").hidden = !!row?.modelAttributed && (modelUnits === null || modelUnits === row.soldUnits);
  $("#ads-profit-model-cost-label").hidden = modelUnits === null;
  adsProfitPaintUnitSource(sku, row);
  const split = !row?.modelAttributed ? "" : modelUnits === null
    ? " · Нет разбивки продаж по моделям. Перезагрузите отчет за нужный период."
    : ` · Прямых продаж ${adsCount(row.soldUnits - modelUnits)} шт., моделей ${adsCount(modelUnits)} шт.`;
  $("#ads-profit-basis").textContent = row
    ? `SKU ${sku} · ${adsReport.from} — ${adsReport.to} · Продано ${adsCount(row.soldUnits)} шт.${split}`
    : "";
}

const adsProfitMoney = (value) => adsMoney(value).replace(/^-/, "−");
function adsProfitReason(view) {
  if (view.missing === "cost") return "Задайте затраты на одну проданную единицу для каждого SKU с продажами.";
  if (view.missing === "model_cost") return "Укажите сумму затрат на проданные модели для строк с продажами моделей.";
  if (view.missing === "attribution") return "В исходных данных нет сопоставимых продаж и количества единиц.";
  if (view.missing === "no_activity") return "За этот период в отчете нет рекламных расходов и продаж.";
  return view.limited ? "Менее 10 проданных единиц. Для решения о ставке нужны дополнительные наблюдения." : "";
}

function adsProfitFacts(view) {
  return [
    ["Расход на рекламу", adsProfitMoney(view.spend)],
    ["Продажи в продвижении", adsProfitMoney(view.sales)],
    ["ДРР в продвижении", adsPercent(view.drr)],
    ["Вклад до рекламы", adsProfitMoney(view.contributionBeforeAds)],
    ["Вклад после рекламы", adsProfitMoney(view.profitAfterAds)],
  ];
}

function adsProfitDescription(label, view) {
  const outcome = { recoups: "Окупается", loss: "Не окупается", insufficient: "Недостаточно данных" };
  return [label, outcome[view.outcome], ...adsProfitFacts(view).map(([name, value]) => `${name}: ${value}`), adsProfitReason(view)].filter(Boolean);
}

function adsProfitRender(target, label, view) {
  const [title, status] = adsProfitDescription(label, view);
  const facts = adsProfitFacts(view).map(([name, value]) => `<dt>${esc(name)}</dt><dd>${esc(value)}</dd>`).join("");
  const reason = adsProfitReason(view);
  target.innerHTML = `<h4>${esc(title)}</h4><p><strong>${esc(status)}</strong></p>
    <dl>${facts}</dl>${reason ? `<p class="mk-fc-note">${esc(reason)}</p>` : ""}`;
}

function adsBidAdviceRender(view) {
  const section = $("#ads-bid-advice");
  if (!view) return "";
  const messages = {
    keep: "Ставка укладывается в расчетный запас",
    lower: "Проверьте более низкую ставку",
    missing_bid: "Снимок текущей ставки недоступен",
    missing_economics: "Нужны затраты и сопоставимые продажи за период отчета",
    low_sample: `Нужно больше наблюдений. Ориентир появится от ${view.minClicks} кликов и ${view.minUnits} проданных единиц.`,
    no_margin: "При заданных затратах и объеме нет положительной ставки с запасом.",
  };
  const status = messages[view.action];
  if (!status) return "";
  const rate = value => value ? adsProfitMoney(value) + " за клик" : "—";
  const facts = [["Текущая ставка", rate(view.current)]];
  if (view.breakEven) {
    facts.push(["Порог безубыточности", rate(view.breakEven)],
      ["Диапазон для теста", `${adsProfitMoney(view.lower)} — ${rate(view.upper)}`]);
  }
  $("#ads-bid-advice-status").textContent = status;
  $("#ads-bid-advice-values").innerHTML = facts.map(([label, value]) => `<dt>${esc(label)}</dt><dd>${esc(value)}</dd>`).join("");
  const method = `Порог равен вкладу до рекламы, разделенному на наблюдавшиеся клики. Диапазон — ${view.lowerPct}–${view.upperPct}% от порога. Округляем каждую границу вниз до копейки. Продажи, затраты и объем считаем неизменными. Условия аукциона и допустимые ставки проверяйте в кабинете. Для оценки будущей конверсии нужны сопоставимые наблюдения. Изменить ставку можно вручную в Ozon.`;
  $("#ads-bid-advice-method").textContent = method;
  section.hidden = false;
  return ["Ориентир по ставке", status, ...facts.map(([label, value]) => `${label} ${value}`), method].join("\n");
}

$("#ads-profit-sku").addEventListener("change", adsProfitSelect);
$("#ads-profit-cost").addEventListener("input", (e) => {
  const sku = $("#ads-profit-sku").value;
  adsProfitCosts.set(sku, { value: e.target.value.trim() });
  adsProfitPaintUnitSource(sku, adsReport?.rows?.find(item => item.sku === sku));
  adsProfitClear();
});
$("#ads-profit-model-cost").addEventListener("input", (e) => {
  adsProfitModelCosts.set($("#ads-profit-sku").value, e.target.value.trim());
  adsProfitClear();
});
$("#ads-profit-unit-import").addEventListener("click", () => {
  const sku = $("#ads-profit-sku").value, row = adsReport?.rows?.find(item => item.sku === sku);
  const offer = adsProfitUnitOffer(row);
  if (offer) adsProfitCosts.set(sku, offer);
  adsProfitSelect();
  if (offer) $("#ads-profit-cost").focus();
});
$("#ads-profit-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const report = adsReport, sku = $("#ads-profit-sku").value, app = native(), note = $("#ads-profit-note");
  if (!report || !sku || !app?.MarketsOzonAdsProfitability) return;
  adsProfitClear();
  const seq = adsProfitSeq;
  const inputs = report.rows.map(row => {
    const { sku, spend, sales, soldUnits, clicks, currentBid, modelAttributed } = row;
    const modelSoldUnits = adsProfitModelUnits(row);
    return {
      sku, spend, sales: sales ?? "", clicks: Number.isSafeInteger(clicks) && clicks >= 0 ? clicks : 0,
      currentBid: currentBid ?? "", modelAttributed: modelAttributed === true, modelSoldUnits,
      soldUnits: (!modelAttributed || modelSoldUnits !== null) && Number.isSafeInteger(soldUnits) ? soldUnits : null,
      costPerUnit: modelSoldUnits === soldUnits ? "" : adsProfitCosts.get(sku)?.value || "",
      modelCosts: modelSoldUnits === null ? "" : adsProfitModelCosts.get(sku) || "",
    };
  });
  try {
    const result = await app.MarketsOzonAdsProfitability(inputs, sku);
    if (seq !== adsProfitSeq) return;
    const product = `SKU ${sku}`, campaign = "Вся кампания";
    adsProfitRender($("[data-profit-product]"), product, result.product);
    adsProfitRender($("[data-profit-campaign]"), campaign, result.campaign);
    const cost = adsProfitCosts.get(sku), modelCosts = adsProfitModelCosts.get(sku);
    adsProfitPrompt = ["Объясни этот расчет. Используй только приведенные цифры и укажи ограничения.",
      `Кампания ${report.campaign}. Период ${report.from} — ${report.to}. Продажи и единицы связаны с рекламой по данным Ozon. Расход кампании вычтен один раз.`,
      cost?.value && `SKU ${sku}: затраты на штуку прямых продаж ${adsProfitMoney(cost.value)}${cost.shop ? ` из юнит-экономики магазина «${cost.shop}» при цене сценария ${adsProfitMoney(cost.price)}` : " введены вручную"}.`,
      modelCosts && `SKU ${sku}: затраты на проданные модели ${adsProfitMoney(modelCosts)} введены вручную общей суммой.`,
      ...adsProfitDescription(product, result.product), ...adsProfitDescription(campaign, result.campaign), adsBidAdviceRender(result.bid)].filter(Boolean).join("\n");
    $("#ads-profit-copy").hidden = false;
  } catch (err) {
    if (seq !== adsProfitSeq) return;
    note.textContent = errText(err);
    note.hidden = false;
  }
});

$("#ads-profit-copy").addEventListener("click", async () => {
  if (!adsProfitPrompt) return;
  try {
    if (window.runtime?.ClipboardSetText) {
      if (!await window.runtime.ClipboardSetText(adsProfitPrompt)) throw new Error("буфер");
    } else {
      await navigator.clipboard.writeText(adsProfitPrompt);
    }
    toast("Вопрос скопирован", " · вставьте его в выбранный чат");
  } catch {
    toast("Буфер обмена недоступен", " · выделите нужные показатели в расчете", null, "off");
  }
});

const adsCheckLimit = 12;
let adsCheckTimer, adsCheckKey = "", adsChecks = 0;

function adsRefreshNote(message) {
  if (!adsReport) return message;
  const stamp = adsReport.loadedAt ? " от " + adsStamp(adsReport.loadedAt) : "";
  return message + " Ниже показан предыдущий отчёт" + stamp + ".";
}

function adsPreparing(pending, showHint = true, message = "") {
  clearTimeout(adsCheckTimer);
  const button = $("#ads-load");
  button.dataset.pending = pending ? "true" : "";
  if (pending && native()?.MarketsOzonAdsCheck) {
    const id = $("#ads-cab").value, selected = adsWindow(), seq = adsSeq;
    const key = JSON.stringify([id, selected]);
    if (adsCheckKey !== key) { adsCheckKey = key; adsChecks = 0; }
    if (adsChecks < adsCheckLimit) adsCheckTimer = setTimeout(() => {
      if (seq !== adsSeq || id !== $("#ads-cab").value || !adsSameWindow(selected, adsWindow()) ||
          !$("#mk-ads").getClientRects().length || document.hidden || button.disabled || adsPending.has(id)) return;
      adsChecks++;
      $("#ads-form").requestSubmit();
    }, 15000);
  }
  $("#ads-load").textContent = pending ? "Проверить готовность" : "Загрузить статистику";
  if (pending && adsChecks >= adsCheckLimit && native()?.MarketsOzonAdsCheck) {
    const note = $("#ads-note");
    const reason = showHint ? adsRefreshNote(message || "Ozon ещё формирует отчёт.") : note.textContent;
    note.textContent = reason + " Автопроверка завершена. Нажмите «Проверить готовность».";
  } else if (pending && showHint) {
    $("#ads-note").textContent = adsRefreshNote(message || adsPendingHint);
  }
}

function adsRestorePending(job) {
  const campaigns = $("#ads-campaign");
  let option = [...campaigns.options].find(o => o.value === job.campaign);
  if (!option) {
    option = new Option(`Кампания ${job.campaign} · незавершённый отчёт`, job.campaign);
    option.dataset.pendingOnly = "true";
    campaigns.add(option);
  }
  option.disabled = false;
  campaigns.value = job.campaign;
  $("#ads-from").value = job.from;
  $("#ads-to").value = job.to;
  if (adsReport && !adsSameWindow(adsReport, job)) adsRenderReport(null);
  adsSelections.set($("#ads-cab").value, adsWindow());
  $("#ads-load").disabled = adsPending.has($("#ads-cab").value);
  adsPreparing(true, true, job.pendingMessage);
}

let adsPendingReadSeq = 0;
async function adsReadPending(showHint = true) {
  const app = native(), id = $("#ads-cab").value, selected = adsWindow(), seq = adsSeq, readSeq = ++adsPendingReadSeq;
  adsPreparing(false);
  if (!app?.MarketsOzonAdsPending || adsPending.has(id)) return;
  const current = () => readSeq === adsPendingReadSeq && seq === adsSeq && id === $("#ads-cab").value && adsSameWindow(selected, adsWindow()) && !adsPending.has(id);
  try {
    const pending = await app.MarketsOzonAdsPending(id);
    if (!current()) return;
    if (!pending) {
      adsCheckKey = "";
      return;
    }
    if (adsSameWindow(pending, selected)) adsPreparing(true, showHint, pending.pendingMessage);
    else if (showHint) adsRestorePending(pending);
  } catch (err) {
    if (current() && showHint) $("#ads-note").textContent = adsRefreshNote(errText(err));
  }
}

function adsRetryState(action) {
  const retry = $("#ads-retry");
  retry.hidden = !action;
  retry.onclick = action ? () => void action() : null;
}

async function openAds(target) {
  adsRetryState(null);
  adsPreparing(false);
  const seq = ++adsSeq, app = native(), note = $("#ads-note"), select = $("#ads-cab");
  select.disabled = true;
  $("#ads-load").disabled = true;
  $("#ads-campaign").replaceChildren();
  adsRenderReport(null);
  if (!app?.MarketsOzonAdsCampaigns) { note.textContent = "Статистика доступна в окне приложения."; return; }
  note.textContent = "Читаю список кабинетов…";
  try {
    const rows = (await app.Connections()).filter((r) => r.kind === "ozon-ads" && r.enabled);
    if (seq !== adsSeq) return;
    const previous = target?.id ?? select.value;
    select.replaceChildren(...rows.map((r) => new Option(r.name, r.id)));
    if (rows.some((r) => r.id === previous)) select.value = previous;
    else if (target?.id) {
      select.value = "";
      select.disabled = !rows.length;
      note.textContent = "Кабинет исходного отчёта CPC больше недоступен.";
      return;
    }
    select.disabled = !rows.length;
    await adsSelectCabinet(target);
  } catch (err) {
    if (seq !== adsSeq) return;
    note.textContent = errText(err);
    adsRetryState(() => openAds(target));
  }
}

async function adsSelectCabinet(target, pinnedReport) {
  adsRetryState(null);
  adsPreparing(false);
  const seq = ++adsSeq, id = $("#ads-cab").value, campaigns = $("#ads-campaign"), note = $("#ads-note");
  campaigns.replaceChildren();
  $("#ads-load").disabled = true;
  $("#ads-q").value = "";
  adsRenderReport(null);
  if (!id) { note.textContent = "Добавьте или включите Ozon Реклама в «Настройки → Подключения»."; return; }
  // An alert points to the saved observation, even while another report is loading.
  const app = native(), sourceWindow = target?.window;
  const beforeLoad = sourceWindow ? null : adsSelections.get(id);
  const inFlight = adsPending.get(id);
  const pending = !sourceWindow && inFlight && (!beforeLoad || adsSameWindow(inFlight.window, beforeLoad)) ? inFlight.promise : undefined;
  note.textContent = pending ? "Ozon готовит отчет…" : "Читаю список кампаний…";
  const savedRequest = pinnedReport ?? app.MarketsOzonAdsLast(id);
  const requests = Promise.allSettled([app.MarketsOzonAdsCampaigns(id), savedRequest, pending]);
  const [active] = await Promise.allSettled([app.MarketsOzonAdsPending?.(id)]);
  if (seq !== adsSeq) return;
  if (!sourceWindow && !inFlight && active.status === "fulfilled" && active.value) adsRestorePending(active.value);
  const [list, saved, loading] = await requests;
  if (seq !== adsSeq) return;
  if (list.status === "fulfilled") campaigns.replaceChildren(...list.value.map((c) => new Option(c.title ? `${c.title} · ID ${c.id}` : `ID ${c.id}`, c.id)));
  const preparing = loading.status === "fulfilled" && loading.value?.pending;
  const candidate = (loading.status === "fulfilled" && !preparing && loading.value) || (saved.status === "fulfilled" ? saved.value : null);
  const sourceMatches = sourceWindow && candidate?.campaign === target.campaign &&
    candidate.from === sourceWindow.from && candidate.to === sourceWindow.to && candidate.loadedAt === sourceWindow.loadedAt;
  // Пока список кампаний пуст, человек всё равно может изменить даты.
  const latest = sourceWindow ? null : adsSelections.get(id);
  const selection = latest && { ...latest, campaign: latest.campaign || beforeLoad?.campaign || campaigns.value };
  if (selection && selection.campaign !== latest.campaign) adsSelections.set(id, selection);
  const listed = id => [...campaigns.options].some(option => option.value === id);
  if (selection && listed(selection.campaign)) campaigns.value = selection.campaign;
  if (sourceMatches && !listed(candidate.campaign)) {
    const historical = new Option(`Кампания ${candidate.campaign} · сохранённый отчёт`, candidate.campaign);
    historical.disabled = true;
    campaigns.add(historical);
  }
  const report = sourceWindow ? (sourceMatches ? candidate : null)
    : ((!campaigns.options.length || listed(candidate?.campaign)) && (!selection || adsSameWindow(candidate, selection)) ? candidate : null);
  if (report) {
    if ([...campaigns.options].some((o) => o.value === report.campaign)) campaigns.value = report.campaign;
    $("#ads-from").value = report.from;
    $("#ads-to").value = report.to;
    if (sourceMatches) $("#ads-q").value = target.sku;
    adsRenderReport(report);
  } else {
    const today = new Intl.DateTimeFormat("en-CA", { timeZone: "Europe/Moscow", year: "numeric", month: "2-digit", day: "2-digit" }).format(new Date());
    const yesterday = new Date(Date.parse(today) - 86400000);
    $("#ads-to").value = selection?.to || yesterday.toISOString().slice(0, 10);
    $("#ads-from").value = selection?.from || new Date(yesterday.getTime() - 6 * 86400000).toISOString().slice(0, 10);
  }
  if (list.status === "rejected") {
    note.textContent = adsRefreshNote(errText(list.reason));
    adsRetryState(() => adsSelectCabinet(target, sourceMatches ? report : undefined));
  } else if (!list.value.length) note.textContent = "У кабинета нет кампаний с оплатой за клик.";
  else if (loading.status === "rejected") note.textContent = adsRefreshNote(errText(loading.reason));
  else if (!report && saved.status === "rejected") note.textContent = errText(saved.reason);
  else if (sourceWindow && !sourceMatches) note.textContent = "Исходный отчёт CPC уже заменён или недоступен. Проверьте отклонения ещё раз.";
  else note.textContent = report && !report.rows?.length ? "За этот период нет статистики по товарам." : "";
  $("#ads-load").disabled = !campaigns.value || campaigns.selectedOptions[0]?.disabled || adsPending.has(id);
  if (!sourceWindow && preparing) adsRestorePending(loading.value);
  else if (!sourceWindow && active.status === "fulfilled" && active.value && !loading.value?.loadedAt) adsRestorePending(active.value);
  else if (!sourceWindow && active.status === "rejected") note.textContent = adsRefreshNote(errText(active.reason));
}

$("#ads-cab").addEventListener("change", () => void adsSelectCabinet());
for (const selector of ["#ads-campaign", "#ads-from", "#ads-to"]) {
  $(selector).addEventListener("change", () => {
    const id = $("#ads-cab").value;
    if (id) adsSelections.set(id, adsWindow());
    const selected = $("#ads-campaign").selectedOptions[0];
    $("#ads-load").disabled = !selected || selected.disabled || adsPending.has(id);
    if (adsSameWindow(adsReport, adsWindow())) { void adsReadPending(); return; }
    if (adsReport) adsRenderReport(null);
    $("#ads-note").textContent = adsPending.has($("#ads-cab").value)
      ? "Предыдущий запрос ещё выполняется." : adsLoadHint;
    void adsReadPending();
  });
}
$("#ads-include-other").addEventListener("change", () => adsRenderRows());
$("#ads-q").addEventListener("input", () => adsRenderRows());
$("#ads-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const id = $("#ads-cab").value, button = $("#ads-load"), note = $("#ads-note");
  if (button.disabled || adsPending.has(id)) return;
  const seq = ++adsSeq, app = native(), selected = adsWindow();
  adsSelections.set(id, selected);
  if (adsReport && !adsSameWindow(adsReport, selected)) adsRenderReport(null);
  button.disabled = true;
  note.textContent = adsRefreshNote("Ozon готовит отчет…");
  let failed = false;
  try {
    const method = button.dataset.pending && app.MarketsOzonAdsCheck ? "MarketsOzonAdsCheck" : "MarketsOzonAdsReport";
    clearTimeout(adsCheckTimer);
    const pending = app[method](id, selected.campaign, selected.from, selected.to);
    adsPending.set(id, { window: selected, promise: pending });
    const report = await pending;
    if (seq !== adsSeq) return;
    if (!adsSameWindow(selected, adsWindow())) {
      note.textContent = adsLoadHint;
      return;
    }
    if (report.pending) { adsRestorePending(report); return; }
    if (!adsSameWindow(report, selected)) throw new Error("Получен отчёт за другую кампанию или период. Повторите загрузку.");
    adsPreparing(false);
    adsCheckKey = "";
    const option = $("#ads-campaign").selectedOptions[0];
    if (option?.dataset.pendingOnly) {
      option.textContent = `Кампания ${report.campaign} · сохранённый отчёт`;
      option.disabled = true;
    }
    $("#ads-q").value = "";
    adsRenderReport(report);
    note.textContent = report.rows?.length ? "" : "За этот период нет статистики по товарам.";
  } catch (err) {
    failed = true;
    if (seq === adsSeq && adsSameWindow(selected, adsWindow())) {
      note.textContent = adsRefreshNote(errText(err));
      toast("Ozon Реклама: отчёт недоступен", " · " + note.textContent, null, "bad");
    } else if (seq === adsSeq) note.textContent = adsLoadHint;
  } finally {
    adsPending.delete(id);
    if (id === $("#ads-cab").value && (failed || !adsSameWindow(selected, adsWindow()))) void adsReadPending(!failed);
    const option = $("#ads-campaign").selectedOptions[0];
    if (id === $("#ads-cab").value && option && !option.disabled) button.disabled = false;
  }
});

// Ниша из MPStats (#580): обе ниши — одним источником «mpstats:<id>|<путь>»;
// путь — ниша из «Ниши» («Прогноз по этой нише») или вписанный вручную.
const fcMpsPath = (p) => p.slice(p.indexOf("|") + 1);
function fcMPStatsSlot(i, title, hint, p, info) {
  const path = fcMpsPath(p);
  const meta = info ? `дней ${fmt(info.days)} · ${info.from}–${info.to} · прочитано` : i === 0 ? "те же дни годом раньше и 4 месяца после — загрузятся при расчете, MPStats отвечает до минуты" : "90 дней до вчера — загрузятся при расчете";
  return `<div class="mk-file${info ? " ok" : ""}"><h4${mkTip(title, hint)}>${esc(title)}</h4><span class="hint">${esc(hint)}</span>` +
    srcTagHTML("mps") + `<span class="name"${mkTip("Ниша в MPStats", path || "ниша не выбрана")}>MPStats · ${esc(path || "ниша не выбрана")}</span><span class="meta">${esc(meta)}</span>` +
    (i === 0 ? `<input class="mk-q" id="fc-mps-path" list="mk-mps-cats" value="${esc(path)}" placeholder="Путь категории Ozon: Одежда/Мужская одежда/…" autocomplete="off" spellcheck="false"${mkTip("Ниша в MPStats", "путь категории, как в MPStats: начните печатать — окно подскажет. Имена ниш из выгрузки файлом у MPStats другие; надежнее — «Ниша → Из MPStats» → «Прогноз по этой нише»")}>` +
      (fc.nicheFromFile ? `<span class="meta">ниша взята из выгрузки файлом — у MPStats путь может быть другим</span>` : "") : "") +
    `<button class="btn" type="button" data-fc-pick="${i}" data-fc-title="${esc(FC_SLOTS[i][1])}"${mkTip("Выбрать файл", "вернуться к выгрузке файлом вместо MPStats")}>Файлом…</button></div>`;
}
function fcRender() {
  if (!fc.v) plRender(null);
  $("#mk-fc-intro").textContent = (fc.niche ? `Ниша «${fc.niche}». ` : "") + "Прогноз Ваших продаж по дням: как продавала ниша в прошлом году, как продает сейчас и какая у Вас в ней доля.";
  $("#mk-files").innerHTML = FC_SLOTS.map(([title, dlg, hint], i) => {
    const p = fc.paths[i], info = fc.v && fc.v.files[i], oz = p.startsWith("ozon:"), mps = p.startsWith("mpstats:");
    if (mps) return fcMPStatsSlot(i, title, hint, p, info);
    const meta = info ? `${info.products ? `товаров ${fmt(info.products)} · ` : ""}дней ${fmt(info.days)} · ${info.from}–${info.to}${info.format === "ozon" ? " · заказы с отменами" : ""}${info.undated ? ` · без даты ${fmt(info.undated)}, не учтены` : ""} · прочитан` : p ? "выбран, прочитается при расчете" : "файл не выбран";
    return `<div class="mk-file${info ? " ok" : ""}"><h4${mkTip(title, hint)}>${esc(title)}</h4><span class="hint">${esc(hint)}</span>` +
      (p ? srcTagHTML(oz ? "ozon" : "file") : "") +
      `<span class="name"${p && !oz ? mkTip("Файл", p) : ""}>${esc(oz ? "Ozon · " + fcCabName(fcCab(p)) : p ? p.split("/").pop() : "—")}</span><span class="meta">${esc(oz && !info ? (fcSkus(p).length ? `товаров ${fmt(fcSkus(p).length)} (выбраны в «Плане») · ` : "") + "заказы по дням с отменами, загрузятся при расчете" : meta)}</span>` +
      (oz && fc.cabs.length > 1 ? `<select class="mk-sel" id="fc-cab" aria-label="Кабинет Ozon">${fc.cabs.map((c) => `<option value="${esc(c.id)}"${c.id === fcCab(p) ? " selected" : ""}>${esc(c.name)}</option>`).join("")}</select>` : "") +
      `<button class="btn" type="button" data-fc-pick="${i}" data-fc-title="${esc(dlg)}"${mkTip("Выбрать файл", "xlsx или csv: дни колонками (товары строками) или колонки «Дата» и «Количество»")}>${p && !oz ? "Другой файл…" : "Выбрать файл…"}</button>` +
      (i === 2 ? `<button class="btn" type="button" id="fc-ozon"${mkTip("Из кабинета Ozon", "свои продажи по дням за 90 дней до вчера, без отмен; кабинеты — в Настройках → Подключения")}>Из кабинета Ozon</button>` :
        `<button class="btn" type="button" data-fc-mps${mkTip("Из MPStats", "продажи ниши по дням по ключу MPStats — сразу для прошлого года и сейчас, без выгрузки; ключ — в Настройках → Подключения")}>Из MPStats</button>`) + `</div>`;
  }).join("");
  const v = fc.v;
  $("#mk-kpis").hidden = $("#mk-chart").hidden = $("#mk-fc-how").hidden = !v;
  if (v) { fcKpis(v); fcChart(v); }
}
$("#mk-files").addEventListener("change", (e) => {
  if (e.target.id === "fc-mps-path") {
    if (fc.busy) { mkErr("Идет расчет — ниша сменится после него."); return fcRender(); } // поле вернется к считаемой нише
    const id = fc.paths[0].slice(8, fc.paths[0].indexOf("|"));
    fc.nicheFromFile = false;
    fc.paths[0] = fc.paths[1] = `mpstats:${id}|${e.target.value.trim()}`;
    fc.v = null; fc.ask = false; $("#mk-model").hidden = true; fcSave(); return fcRender(); // сравнение с моделью — по прежней нише (ревью #605)
  }
  if (e.target.id !== "fc-cab" || fc.busy) return;
  fc.paths[2] = "ozon:" + e.target.value; fc.v = null; fc.ask = false; $("#mk-model").hidden = true; fcSave(); fcRender();
});
$("#mk-files").addEventListener("click", async (e) => {
  if (fc.busy && e.target.closest("#fc-ozon, [data-fc-pick], [data-fc-mps]")) return mkErr("Идет расчет — источник сменится после него."); // ответ по старым входам лег бы рядом с новыми (ревью #592)
  if (e.target.closest("[data-fc-mps]")) {
    hideTip();
    mkLoadCats(); // подсказки путей MPStats для поля ниши
    if (!native() || !native().Connections) return mkErr("Прогноз работает в окне приложения.");
    let rows = [];
    try { rows = ((await native().Connections()) || []).filter((c) => c.kind === "mpstats" && c.enabled); } catch { /* нет подключений — откроем форму */ }
    if (!rows.length) {
      await openSettings("conn");
      $("#conn-mpstats").hidden = false; $("#conn-add-mpstats").setAttribute("aria-expanded", "true");
      return focusSoon("#conn-m-key");
    }
    const src = `mpstats:${rows[0].id}|${fc.niche || ""}`;
    fc.paths[0] = fc.paths[1] = src; fc.v = null; fc.ask = false; $("#mk-model").hidden = true; fcSave(); fcRender();
    if (!fc.niche) focusSoon("#fc-mps-path");
    return;
  }
  if (e.target.closest("#fc-ozon")) {
    hideTip();
    if (!native() || !native().Connections) return mkErr("Прогноз работает в окне приложения.");
    const rows = await shCabinets();
    fc.cabs = rows;
    if (!rows.length) { await openSettings("conn"); return showOzonForm(); }
    const cur = fc.paths[2].startsWith("ozon:") && rows.some((c) => c.id === fcCab(fc.paths[2])) ? fc.paths[2] : "ozon:" + rows[0].id;
    fc.paths[2] = cur; fc.v = null; fc.ask = false; $("#mk-model").hidden = true; fcSave(); fcRender();
    return;
  }
  const b = e.target.closest("[data-fc-pick]"); if (!b) return;
  hideTip();
  if (!native() || !native().MarketsPickFileTitled) return mkErr("Прогноз работает в окне приложения.");
  let p = "";
  try { p = await native().MarketsPickFileTitled(b.dataset.fcTitle); } catch (err) { return mkErr("Файл не выбран: " + errText(err)); }
  if (!p) return;
  const i = +b.dataset.fcPick;
  if (i < 2 && fc.paths[1 - i].startsWith("mpstats:")) fc.paths[1 - i] = ""; // ниши — обе файлами или обе из MPStats
  fc.paths[i] = p; fc.v = null; fc.ask = false; $("#mk-model").hidden = true; fcSave(); fcRender();
});
$("#mk-fc-go").addEventListener("click", async () => {
  hideTip();
  if (fc.busy) return;
  if (!native() || !native().MarketsForecast) return mkErr("Прогноз работает в окне приложения.");
  const miss = FC_SLOTS.filter((_, i) => !fc.paths[i]).map((s) => s[1]);
  if (miss.length) return mkErr("Выберите файлы: " + miss.join(", ") + ".");
  mkErr(""); fc.busy = true; $("#mk-fc-go").textContent = "Считаю…";
  plRender(null); // новый прогноз — старый план не остается под ним (ревью #599)
  try { fc.v = await native().MarketsForecast(...fc.paths); } catch (err) { fc.v = null; mkErr("Прогноз не посчитан: " + errText(err)); }
  fc.busy = false; $("#mk-fc-go").textContent = "Посчитать прогноз";
  fcRender();
});
// «План продаж» (#580): по тем же трем источникам, что прогноз, и вводу человека.
const PL_KEY = "kb.markets.plan", PL_IN = ["stock", "cost", "price", "fee", "lead"];
try {
  const v = JSON.parse(localStorage.getItem(PL_KEY) || "null");
  if (v && v.fee === undefined && v.comm !== undefined) v.fee = String(Number(String(v.comm).replace(",", ".")) + Number(String(v.log || 0).replace(",", "."))); // прежние «Комиссия» и «Логистика» — одним полем, как в макете
  if (v) for (const k of PL_IN) if (v[k] !== undefined && v[k] !== "NaN") $("#pl-" + k).value = v[k];
} catch { /* без хранилища — значения по умолчанию */ }
const pl = { v: null, days: false, price: 0, lead: 10, stockFor: "", cab: null, pick: new Set() };
// Число как пишет человек: «1 500», «1.500» (точка — тысячи), «1500,5», «−5» (ревью #599).
function plNum(k) {
  let t = String($("#pl-" + k).value).replace(/[\s\u00a0₽%]/g, "").replace(/\u2212/g, "-");
  if (/^-?\d{1,3}(\.\d{3})+$/.test(t)) t = t.replace(/\./g, "");
  return t.split(",").length > 2 ? NaN : Number(t.replace(",", "."));
}
function plInput() {
  try { localStorage.setItem(PL_KEY, JSON.stringify(Object.fromEntries(PL_IN.map((k) => [k, $("#pl-" + k).value])))); } catch { /* окно просто не вспомнит ввод */ }
  const bad = PL_IN.filter((k) => !Number.isFinite(plNum(k)) || String($("#pl-" + k).value).trim() === "");
  if (bad.length) return null;
  return { stock: plNum("stock"), cost: plNum("cost"), price: plNum("price"), commission: plNum("fee"), logistics: 0, leadDays: Math.round(plNum("lead")) };
}
// plSrc names the forecast's sources in words: ниша и свои продажи.
function plSrc() {
  const base = (p) => p.split("/").pop();
  const [last, now, own] = fc.paths;
  const niche = last.startsWith("mpstats:") ? `ниша «${base(fcMpsPath(last))}» из MPStats` : last && now ? `ниша: файлы «${base(last)}» и «${base(now)}»` : "";
  const cab = own.startsWith("ozon:") && (fc.cabs || []).find((c) => c.id === fcCab(own));
  const n = own.startsWith("ozon:") ? fcSkus(own).length : 0;
  const mine = own.startsWith("ozon:") ? `свои продажи: кабинет ${cab ? cab.name : "Ozon"}, ${n ? `${fmt(n)} ${plural(n, "товар", "товара", "товаров")}` : "все товары"}` : own ? `свои продажи: «${base(own)}»` : "";
  return [niche, mine].filter(Boolean).join(" · ");
}
// plStockFill puts the cabinet's stock into «Остаток»: прогноз считается по
// продажам всего кабинета, поэтому и остаток — сумма по всем товарам (решение 14.11).
async function plStockFill() {
  const own = fc.paths[2] || "";
  pl.stockFor = own;
  if (!own.startsWith("ozon:") || !native() || !native().MarketsPlanStock) { $("#pl-stock-note").hidden = true; pl.cab = null; return; }
  $("#pl-stock-note").hidden = false;
  $("#pl-stock-get").hidden = $("#pl-pick-open").hidden = true;
  $("#pl-stock-txt").textContent = "Читаю остаток из кабинета…";
  try {
    const s = await native().MarketsPlanStock(own);
    if (fc.paths[2] !== own) return; // источник сменили, пока читали
    pl.cab = s;
    if (plNum("stock") !== s.qty) { $("#pl-stock").value = String(s.qty); $("#pl-xlsx").disabled = true; }
    $("#pl-stock-txt").textContent = `Остаток — из кабинета ${s.name}: ${fmt(s.qty)} шт ${plWhat(own, s)}, как и свои продажи в прогнозе. Поле можно поправить.`;
    $("#pl-pick-open").hidden = false;
    $("#pl-pick-open").textContent = fcSkus(own).length ? `Товары: ${fmt(fcSkus(own).length)}` : "Выбрать товары";
  } catch (err) {
    if (fc.paths[2] !== own) return;
    pl.stockFor = ""; pl.cab = null; // при следующем открытии — еще раз
    $("#pl-stock-txt").textContent = "Остаток из кабинета не прочитан: " + errText(err) + ". Впишите руками.";
  }
  $("#pl-stock-get").hidden = false;
}
$("#pl-stock-get").addEventListener("click", () => { hideTip(); plStockFill(); });
$("#pl-stock").addEventListener("input", () => {
  if (pl.cab) $("#pl-stock-txt").textContent = `Остаток вписан руками; в кабинете ${pl.cab.name} — ${fmt(pl.cab.qty)} шт ${plWhat(fc.paths[2], pl.cab)}.`;
});
// plWhat says what the stock is summed over: все товары или выбранные.
function plWhat(own, s) {
  const n = fcSkus(own).length;
  return n ? `по ${fmt(n)} ${plural(n, "выбранному товару", "выбранным товарам", "выбранным товарам")} (в наличии ${fmt(s.inStock)} из ${fmt(s.products)})`
    : `по всем товарам (в наличии ${fmt(s.inStock)} из ${fmt(s.products)})`;
}
// Выбор товаров «Плана» (решение владельца 14.11): план по нише — продажи и остаток только их.
const PL_PICK_MAX = 200; // строк в списке; остальное — через поиск
function plPickRender() {
  const q = $("#pl-pick-q").value.trim().toLowerCase();
  const items = ((pl.cab && pl.cab.items) || []).filter((it) => !q || [it.name, it.article, it.sku].some((x) => String(x || "").toLowerCase().includes(q)))
    .sort((a, b) => b.qty - a.qty);
  const shown = items.slice(0, PL_PICK_MAX);
  $("#pl-pick-list").innerHTML = shown.map((it) => `<label class="mk-pl-pick-row"><input type="checkbox" value="${esc(it.sku)}"${pl.pick.has(it.sku) ? " checked" : ""}><span class="nm">${esc(it.name || it.article || it.sku)}</span><span class="ar">${esc(it.article || "")}</span><span class="n">${fmt(Math.max(it.qty, 0))} шт</span></label>`).join("") ||
    `<p class="mk-fc-note">Ничего не нашлось${q ? ` по «${esc(q)}»` : ""}.</p>`;
  $("#pl-pick-more").hidden = items.length <= PL_PICK_MAX;
  $("#pl-pick-more").textContent = items.length > PL_PICK_MAX ? `Показаны ${fmt(PL_PICK_MAX)} из ${fmt(items.length)} по остатку — уточните поиск.` : "";
  $("#pl-pick-n").textContent = pl.pick.size ? `выбрано ${fmt(pl.pick.size)}` : "не выбрано — весь кабинет";
}
$("#pl-pick-open").addEventListener("click", () => {
  hideTip();
  if (!pl.cab) return;
  pl.pick = new Set(fcSkus(fc.paths[2]));
  $("#pl-pick").hidden = false; $("#pl-pick-q").value = "";
  plPickRender(); focusSoon("#pl-pick-q");
});
$("#pl-pick-q").addEventListener("input", plPickRender);
$("#pl-pick-list").addEventListener("change", (e) => {
  if (!e.target.matches("input[type=checkbox]")) return;
  if (e.target.checked) pl.pick.add(e.target.value); else pl.pick.delete(e.target.value);
  $("#pl-pick-n").textContent = pl.pick.size ? `выбрано ${fmt(pl.pick.size)}` : "не выбрано — весь кабинет";
});
function plPickApply(skus) {
  if (fc.busy) return mkErr("Идет расчет прогноза — товары сменятся после него.");
  $("#pl-pick").hidden = true;
  fc.paths[2] = fcOwnOf(fcCab(fc.paths[2]), skus);
  fc.v = null; fc.ask = false; $("#mk-model").hidden = true; fcSave(); fcRender(); // прогноз — по новому выбору
  plPage(); // остаток перечитается, прежний план сброшен
}
$("#pl-pick-ok").addEventListener("click", () => { hideTip(); plPickApply([...pl.pick]); });
$("#pl-pick-all").addEventListener("click", () => { hideTip(); plPickApply([]); });
$("#pl-pick-cancel").addEventListener("click", () => { hideTip(); $("#pl-pick").hidden = true; });
// plPage shows the «План» page: без трех источников — путь к «Прогнозу».
function plPage() {
  const ready = fc.paths.every(Boolean);
  $("#pl-none").hidden = ready;
  $("#pl-in").hidden = !ready;
  $("#pl-src").textContent = ready ? "По прогнозу: " + plSrc() : "";
  if (pl.key !== fc.paths.join("|")) pl.v = null; // источники «Прогноза» сменились — прежний план не про них
  plRender(ready ? pl.v : null);
  if (ready && pl.stockFor !== fc.paths[2]) plStockFill();
  if (!ready) $("#pl-stock-note").hidden = $("#pl-pick").hidden = true;
}
const PL_MON = ["янв", "фев", "мар", "апр", "мая", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"];
const plDate = (s) => { const [d, m, y] = s.split(".").map(Number); return new Date(y, m - 1, d); };
const plShort = (d) => `${d.getDate()} ${PL_MON[d.getMonth()]}`;
function plWeekLabel(w) { const a = plDate(w.from), b = new Date(a); b.setDate(a.getDate() + w.days - 1); return `${plShort(a)} – ${plShort(b)}`; }
function plRender(v) {
  const has = !!v;
  for (const id of ["#pl-kpis", "#pl-warn", "#pl-wrap", "#pl-acts", "#pl-how"]) $(id).hidden = !has;
  if (!has) return;
  const kpi = (k, val, sub, cls, tip) => `<div class="mk-kpi"${mkTip(k, tip)}><div class="k">${k}</div><div class="v${cls ? " " + cls : ""}">${val}</div><div class="s">${sub}</div></div>`;
  const nw = v.weeks.length;
  $("#pl-kpis").innerHTML = kpi(`Продать за ${fmt(nw)} ${plural(nw, "неделю", "недели", "недель")}`, fmt(v.sell), "штук по плану, не больше остатка", "", "сумма плана продаж по дням") +
    kpi("Прибыль по плану", fmt(v.profit) + " ₽", "после комиссии и себестоимости", v.profit < 0 ? "bad" : "", "до рекламы и налогов") +
    (v.supplyQty ? kpi(v.shortForPeak ? "Довезти до пика" : "Довезти", fmt(v.supplyQty) + " шт", v.supplyLate ? `срок прошел (${v.supplyBy}) — везти сейчас` : `успеть до ${plShort(plDate(v.supplyBy))}: поставка идет ~${pl.lead} дн.`, v.supplyLate ? "bad" : "hl", "недостающее к спросу; дата — когда кончится остаток, минус срок поставки")
      : kpi("Довезти", "не нужно", `остатка хватает, пик ${plShort(plDate(v.peak))}`, "", ""));
  // Одно предупреждение словами вместо пометки в каждой строке (отзыв 14.11: «непонятно»).
  const peak = plShort(plDate(v.peak));
  $("#pl-warn").className = "mk-pl-warn" + (v.out ? " bad" : "");
  $("#pl-warn").innerHTML = v.out
    ? `<b>Остатка не хватит${v.shortForPeak ? " на пик" : ""}.</b> ${fmt(v.stock)} шт хватит до ${plShort(plDate(v.out))}, а спрос за ${fmt(nw)} ${plural(nw, "неделю", "недели", "недель")} ≈ ${fmt(v.demand)} шт. Довезите ${fmt(v.supplyQty)} шт ${v.supplyLate ? "как можно скорее: срок поставки уже прошел" : "до " + plShort(plDate(v.supplyBy))}${v.shortForPeak ? `, иначе неделя пика (${peak}) пройдет без товара` : ""}.`
    : `<b>Остатка хватает.</b> ${fmt(v.stock)} шт покрывают спрос ≈ ${fmt(v.demand)} шт за ${fmt(nw)} ${plural(nw, "неделю", "недели", "недель")}; пик — ${peak}.`;
  const pct = (w) => Math.round(Math.abs(w.price / pl.price - 1) * 100);
  let shortSeen = false;
  const pills = (w) => {
    const out = [];
    if (w.peak) out.push(`<span class="mk-pill peak">пик: цена +${pct(w)}%</span>`);
    if (w.dip) out.push(`<span class="mk-pill low">провал: скидка ${pct(w)}%</span>`);
    if (w.short && !shortSeen) { shortSeen = true; out.push(`<span class="mk-pill low">кончается остаток</span>`); }
    return out.join("");
  };
  const n = (x) => `<td class="n">${x}</td>`;
  $("#pl-days").setAttribute("aria-pressed", String(pl.days));
  $("#pl-days").textContent = pl.days ? "План по неделям" : "План по дням";
  if (pl.days) {
    $("#pl-table").innerHTML = `<thead><tr><th>День</th><th class="n">Спрос, прогноз</th><th class="n">План продаж</th><th class="n">Остаток на конец</th><th class="n">Цена</th><th class="n">Прибыль</th></tr></thead><tbody>` +
      v.days.map((d) => `<tr class="${d.sell === 0 && d.demand > 0 ? "out" : ""}${d.day === v.peak ? " pk" : ""}"><td>${esc(plShort(plDate(d.day)))}</td>${n(fmt(d.demand))}${n(fmt(d.sell))}${n(fmt(d.stockEnd))}${n(fmt(d.price) + " ₽")}${n(fmt(d.profit) + " ₽")}</tr>`).join("") + "</tbody>";
    return;
  }
  $("#pl-table").innerHTML = `<thead><tr><th>Неделя</th><th class="n">Спрос, прогноз</th><th class="n">План продаж</th><th class="n">Остаток на конец</th><th class="n">Цена</th><th class="n">Прибыль</th><th></th></tr></thead><tbody>` +
    v.weeks.map((w) => `<tr class="${w.peak ? "pk" : ""}${w.sell === 0 && w.demand > 0 ? " out" : ""}"${w.sell === 0 && w.demand > 0 ? mkTip("Без товара", "остаток кончился раньше этой недели: продавать нечего") : ""}><td>${esc(plWeekLabel(w))}</td>${n(fmt(w.demand))}${n(fmt(w.sell))}${n(fmt(w.stockEnd))}${n(fmt(w.price) + " ₽")}${n(fmt(w.profit) + " ₽")}<td class="m">${pills(w)}</td></tr>`).join("") + "</tbody>";
}
$("#pl-go").addEventListener("click", async () => {
  hideTip();
  if (!native() || !native().MarketsPlan) return mkErr("План работает в окне приложения.");
  const inp = plInput();
  if (!inp) return mkErr("Заполните все поля плана числами.");
  mkErr(""); $("#pl-go").textContent = "Строю…";
  try { pl.v = await native().MarketsPlan(...fc.paths, inp); pl.key = fc.paths.join("|"); pl.price = inp.price; pl.lead = inp.leadDays; plRender(pl.v); $("#pl-xlsx").disabled = false; } catch (err) { pl.v = null; plRender(null); mkErr("План не построен: " + errText(err)); }
  // ввод с этого момента — тот, по которому построен план
  $("#pl-go").textContent = "Пересчитать план";
});
// Правка ввода после расчета — Excel гаснет до нового «Построить план»: файл не разойдется с таблицей.
$("#mk-pl").addEventListener("input", (e) => { if (e.target.matches("input")) $("#pl-xlsx").disabled = true; });
$("#pl-days").addEventListener("click", () => { hideTip(); pl.days = !pl.days; plRender(pl.v); });
$("#pl-xlsx").addEventListener("click", async () => {
  hideTip();
  if (!native() || !native().MarketsPlanExcel) return;
  try {
    const path = await native().MarketsPlanExcel(); // ровно план на экране (ревью #599)
    if (path) toast("План сохранен", " · " + path.split("/").pop());
  } catch (err) { mkErr("Excel не сохранен: " + errText(err)); }
});
// «Посчитать моделью»: первое нажатие говорит, что уйдет провайдеру; второе — отправляет.
fc.ask = false;
$("#mk-fc-model").addEventListener("click", async () => {
  hideTip();
  if (fc.busy) return;
  if (!native() || !native().MarketsModelForecast) return mkErr("Расчет моделью работает в окне приложения.");
  const miss = FC_SLOTS.filter((_, i) => !fc.paths[i]).map((s) => s[1]);
  if (miss.length) return mkErr("Выберите файлы: " + miss.join(", ") + ".");
  const box = $("#mk-model");
  if (!fc.ask) {
    fc.ask = true;
    box.hidden = false;
    box.innerHTML = `<h4>Отправить модели?</h4><p class="warn">Модели чата уйдут только суммы продаж по неделям из трех файлов и их периоды — без названий товаров, продавцов и файлов. Это вызов модели за деньги, он появится в «Статистике» как «Прогноз продаж». Нажмите «Посчитать моделью» еще раз, чтобы отправить.</p>`;
    $("#mk-fc-model").textContent = "Отправить модели";
    return;
  }
  fc.ask = false; fc.busy = true; mkErr("");
  $("#mk-fc-model").textContent = "Модель считает…";
  box.innerHTML = '<p class="warn">Модель считает…</p>';
  try { fcModel(await native().MarketsModelForecast(...fc.paths, true)); }
  catch (err) { box.innerHTML = `<h4>Модель не посчитала</h4><p class="warn">${esc(errText(err))}</p>`; }
  fc.busy = false; $("#mk-fc-model").textContent = "Посчитать моделью";
});
function fcModel(m) {
  const pct = (x) => (x > 0 ? "+" : x < 0 ? "−" : "") + Math.abs(Math.round(x * 100)) + " %";
  $("#mk-model").innerHTML = `<h4${mkTip("Расчет модели", "модель " + m.model + " посчитала по тем же суммам по неделям; формула выше проверена тестами, модель — нет")}>Расчет модели ${esc(m.model)} — перепроверьте</h4>` +
    `<p class="warn">Модель считает на глаз: ее числа нельзя проверить тестом, а формула выше проверена. Если расхождение больше 15 %, верьте формуле и спросите модель, почему она думает иначе.</p>` +
    `<table><thead><tr><th>Месяц</th><th>модель</th><th>формула</th><th>расхождение</th></tr></thead><tbody>` +
    m.months.map((x) => `<tr><td>${esc(x.label)}</td><td>${fmt(x.model)} шт</td><td>${x.formula ? fmt(x.formula) + " шт" : "—"}</td><td class="${Math.abs(x.diff) > 0.15 ? "far" : ""}">${x.formula ? pct(x.diff) : "нет в формуле"}</td></tr>`).join("") +
    `</tbody></table><p>Пик по модели: <b>${esc(fcDay(m.peak))}</b>${fc.v ? ` · по формуле: ${esc(fcDay(fc.v.peak.day))}` : ""}</p>` +
    (m.note ? `<p class="warn">Модель: ${esc(m.note)}</p>` : "");
}
function fcKpis(v) {
  const pct = (x) => (x * 100).toFixed(1).replace(".", ",") + " %";
  const months = v.months.map((m) => `<div class="mk-kpi"${mkTip(m.label + ", прогноз", "сумма прогноза по дням месяца; диапазон — из разброса прошлого года")}><div class="k">${esc(m.label[0].toUpperCase() + m.label.slice(1))}, прогноз</div>` +
    `<div class="v">${fmt(m.value)} шт</div><div class="s">${fmt(m.lo)}–${fmt(m.hi)}</div></div>`).join("");
  const g = v.growth, gs = (g > 0 ? "+" : g < 0 ? "−" : "") + Math.abs(Math.round(g * 100)) + " %";
  $("#mk-kpis").innerHTML = months +
    `<div class="mk-kpi"${mkTip("Пик продаж", "день с наибольшим прогнозом; рядом стоит проверить акции площадки")}><div class="k">Пик продаж</div><div class="v hl">${esc(fcDay(v.peak.day))}</div><div class="s">≈ ${fmt(Math.round(v.peak.value))} шт за день</div></div>` +
    `<div class="mk-kpi"${mkTip("Ваша доля ниши", "Ваши продажи в штуках к продажам ниши за те же дни из файлов 2 и 3")}><div class="k">Ваша доля ниши</div><div class="v">${pct(v.share)}</div><div class="s">по штукам, ${esc(v.files[2].from)}–${esc(v.files[2].to)}</div></div>` +
    `<div class="mk-kpi"${mkTip("Рост ниши", "продажи ниши сейчас к тем же дням прошлого года")}><div class="k">Рост ниши к году</div><div class="v">${gs}</div><div class="s">по файлам 1 и 2</div></div>`;
}
function fcChart(v) {
  const W = 920, H = 240, padL = 40, padB = 22, padT = 18, n = v.days.length;
  const top = Math.max(...v.days.map((d) => d.hi), ...v.lastYear.map((d) => d.value), 1);
  const x = (i) => padL + (n > 1 ? (i * (W - padL - 8)) / (n - 1) : 0), y = (val) => padT + (H - padT - padB) * (1 - val / top);
  const step = n > 1 ? (W - padL - 8) / (n - 1) : 0;
  const pts = (arr, k) => arr.map((d, i) => `${x(i).toFixed(1)},${y(d[k]).toFixed(1)}`).join(" ");
  const band = v.days.map((d, i) => `${x(i).toFixed(1)},${y(d.hi).toFixed(1)}`).join(" ") + " " + v.days.map((d, i) => `${x(i).toFixed(1)},${y(d.lo).toFixed(1)}`).reverse().join(" ");
  const we = v.days.map((d, i) => { const wd = fcDate(d.day).getDay(); return wd === 0 || wd === 6 ? `<rect class="we" x="${(x(i) - step / 2).toFixed(1)}" y="${padT}" width="${step.toFixed(1)}" height="${H - padT - padB}"/>` : ""; }).join("");
  const pi = v.days.findIndex((d) => d.day === v.peak.day);
  const ticks = v.days.map((d, i) => { const dt = fcDate(d.day); return dt.getDate() === 1 || dt.getDate() % 7 === 1 ? `<text class="ax" x="${x(i).toFixed(1)}" y="${H - 6}" text-anchor="middle">${dt.getDate()} ${MON_GEN[dt.getMonth()].slice(0, 3)}</text>` : ""; }).join("");
  const yt = [0, 0.5, 1].map((f) => `<text class="ax" x="${padL - 6}" y="${(y(top * f) + 3).toFixed(1)}" text-anchor="end">${fmt(Math.round(top * f))}</text>`).join("");
  const hits = v.days.map((d, i) => `<rect class="hit" x="${(x(i) - step / 2).toFixed(1)}" y="${padT}" width="${Math.max(step, 2).toFixed(1)}" height="${H - padT - padB}"` +
    `${mkTip(fcDay(d.day), `прогноз ${fmt(Math.round(d.value))} шт · диапазон ${fmt(Math.round(d.lo))}–${fmt(Math.round(d.hi))} · прошлый год в Вашем масштабе ${fmt(Math.round(v.lastYear[i].value))}`)}/>`).join("");
  $("#mk-chart").innerHTML = `<h4>Продажи по дням, ${esc(v.months.map((m) => m.label).join(" — "))}</h4>` +
    `<svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Прогноз продаж по дням">${we}<polygon class="band" points="${band}"/>` +
    `<polyline class="ly" points="${pts(v.lastYear, "value")}"/><polyline class="fc" points="${pts(v.days, "value")}"/>` +
    (pi >= 0 ? `<circle class="pk" cx="${x(pi).toFixed(1)}" cy="${y(v.days[pi].value).toFixed(1)}" r="4"/><text class="pkl" x="${x(pi).toFixed(1)}" y="${(y(v.days[pi].value) - 9).toFixed(1)}" text-anchor="middle">пик</text>` : "") +
    `${ticks}${yt}${hits}</svg>` +
    `<div class="mk-legend"><span><i class="fc"></i>прогноз, штук</span><span><i class="band"></i>диапазон</span><span><i class="ly"></i>прошлый год, кривая ниши в Вашем масштабе</span><span>серым — выходные</span></div>`;
}
// --- Маркеты → Магазин (#580) ----------------------------------------------------
// Отчет Ozon «По товарам» читает Go (MarketsShop): доли, проблемы и счет по ним
// считает домен; окно показывает и объясняет. Помнит только путь — в localStorage.
const sh = { v: null, q: "", issue: "", sort: "ordered", dir: -1, sel: 0, first: true, only: null, adv: "", periodState: "" };
const SH_KEY = "dvk.markets.shop";
let shCostSnapshot = null;
const SH_ISSUE = {
  cancels: ["отменяют больше половины", "отменили больше половины заказов: чаще всего товара нет на складе к сроку или долгая доставка"],
  stock: ["кончается остаток", "Ozon советует срочно поставить, товара не было на складе неделю и больше из последних четырех или запаса меньше чем на две недели продаж"],
  returns: ["много возвратов", "вернули больше 10 % заказов: смотрите размеры, фото и описание"],
  ads: ["дорогая реклама", "ДРР больше 15 %: реклама съедает заметную часть выручки"],
  rating: ["рейтинг ниже 4,5", "рейтинг ниже 4,5 при отзывах: читайте отзывы, что не нравится"],
};
// Колонки таблицы: [ключ, подпись, наше пояснение, поле подсказки Ozon].
const SH_COLS = [
  ["ordered", "Заказано", "заказано штук за период, включая отмены и возвраты", "ordered"],
  ["buyout", "Выкуп", "выкуплено к заказанному: сколько дошло до покупателя и осталось у него", "boughtOut"],
  ["cancel", "Отмены", "отменено к заказанному", "cancelled"],
  ["refuse", "Отказ", "отказались при получении — часть отмен; Ozon пишет «товар не подошел»: чаще всего размер или посадка", "refused"],
  ["return", "Возвраты", "возвращено к заказанному", "returned"],
  ["stock", "Остаток", "штук на складах на конец периода", "stock"],
  ["toCustomer", "В пути к клиенту", "доставляется покупателям по FBO, штук на дату загрузки · «—» означает, что данных нет", ""],
  ["toWarehouse", "В пути на склад", "едет в поставках на склад Ozon по FBO, штук на дату загрузки · «—» означает, что данных нет", ""],
  ["daysOut", "Без остатка", "дней без товара на складах из последних 28", "daysOut"],
  ["avgPrice", "Цена", "средняя цена реализации, ₽", "avgPrice"],
  ["drr", "ДРР", "доля расходов на рекламу в выручке", "drr"],
  ["rating", "Рейтинг", "оценка товара на конец периода", "rating"],
  ["onAccount", "На счет", "начислено за товар за период: продажи минус вознаграждение, доставка и услуги Ozon; до рекламы и себестоимости", "onAccount"],
  ["profit", "Прибыль", "на счет минус себестоимость проданного; до рекламы и налогов; «—» — себестоимость не задана", "profit"],
];
const shPct = (x) => Math.round(x * 100) + " %";
const shOzon = () => sh.v && sh.v.source === "ozon";
const SH_REFUSE = 0.4; // как adviceRefusals в домене: «40 % и больше»
// shCols — колонки, что есть у источника: у кабинета по API нет возвратов, ДРР, рейтинга и дней без остатка, у отчета — отказов.
// Деньги товара (на счет, прибыль) — только у кабинета: их дают начисления.
const shCols = () => SH_COLS.filter(([k]) => (shOzon() ? !["return", "daysOut", "drr", "rating"].includes(k) : !["refuse", "toCustomer", "toWarehouse", "onAccount", "profit"].includes(k)));
const shRub = (x) => fmt(Math.round(x) || 0) + " ₽";
function shVal(k, p) {
  switch (k) {
    case "buyout": case "cancel": case "refuse": case "return": case "drr": return p.ordered || k === "drr" ? shPct(p[k]) : "—";
    case "daysOut": return p.daysOutOf ? `${p.daysOut} из ${p.daysOutOf}` : "—";
    case "avgPrice": return p.avgPrice ? fmt(Math.round(p.avgPrice)) + " ₽" : "—";
    case "rating": return (p.reviews || p.rating) && Number.isFinite(p.rating) ? String(Math.round(p.rating * 100) / 100).replace(".", ",") : "—"; // отчет отдает 4,9340909…
    case "onAccount": return p.money && (p.money.units || p.money.total) ? shRub(p.onAccount) : "—";
    case "profit": return p.profit !== null && p.profit !== undefined ? shRub(p.profit) : "—";
    case "toCustomer": case "toWarehouse": return p[k] == null ? "—" : fmt(p[k]);
    default: return fmt(Math.round(p[k] || 0));
  }
}
const shHint = (k) => { const c = SH_COLS.find((x) => x[0] === k); const oz = c && sh.v && sh.v.hints[c[3]]; return (c ? c[2] : "") + (oz ? " · Ozon: " + oz : ""); };
// Источник помнится строкой: путь к отчету или «ozon:<id подключения>».
function shSave() { try { localStorage.setItem(SH_KEY, (shOzon() ? "ozon:" : "") + sh.v.path); } catch { /* окно просто не вспомнит отчет */ } }
function shOzonLoadError(message = "") {
  $("#sh-load-error-message").textContent = message;
  $("#sh-load-error").hidden = !message;
}
$("#sh-dismiss-load-error").addEventListener("click", () => shOzonLoadError());
async function shRead(src) {
  if (sh.loading) return; // вторая загрузка поверх первой перетерла бы выбор (ревью #590)
  sh.loading = true;
  shInvalidatePeriod();
  shSetPeriodState("");
  mkErr("");
  const oz = src.startsWith("ozon:"), b = $("#sh-ozon");
  $("#sh-open").disabled = b.disabled = true;
  const cab = oz && [...$("#sh-cab").options].find((o) => o.value === src.slice(5));
  const load = ++shLoad.seq;
  const stop = shProgress(oz ? `Загружаю кабинет${cab ? " «" + cab.textContent + "»" : ""} из Ozon` : "Читаю отчет", oz, load);
  const costSnapshot = oz ? shTrackCosts(src.slice(5)) : null;
  let done = "", loaded = false;
  try {
    sh.v = oz ? await native().MarketsOzon(src.slice(5), load) : await native().MarketsShop(src);
    loaded = true;
    if (oz) shOzonLoadError();
    Object.assign(sh, { sel: 0, only: null, adv: "" }, sh.sort ? {} : { sort: "ordered", dir: -1 });
    shSave();
    if (oz && [...$("#sh-cab").options].some((o) => o.value === sh.v.path)) $("#sh-cab").value = sh.v.path;
    if (!oz) done = `Отчет прочитан: товаров ${fmt(sh.v.products.length)}`;
  } catch (e) {
    const message = errText(e);
    if (oz) {
      const title = "Не удалось загрузить кабинет Ozon";
      shOzonLoadError(message);
      toast(title, " · " + message, null, "bad");
    } else mkErr("Не прочитал отчет: " + message);
  }
  finally {
    shFinishTrackedCosts(costSnapshot, loaded);
    sh.loading = false;
    $("#sh-open").disabled = b.disabled = false;
    stop(done);
  }
  shRender(true);
  if (oz && loaded) {
    shLastLine();
    if (sh.v.costsErr) {
      toast("Магазин загружен с предупреждением", " · подробности в разделе «Магазин»", null, "bad");
    } else {
      toast("Загружено из Ozon", " · товаров " + fmt(sh.v.products.length));
    }
  }
}
// Этапы «Загрузить из Ozon» в порядке полосы; события «markets:stage» шлет
// загрузчик кабинета (markets_ozon.go). Начисления и возвраты читаются
// параллельно с отправлениями, поэтому непройденные этапы все — «идет».
const SH_STAGES = [["posts", "отправления за 90 дней"], ["stock", "остатки"], ["accruals", "начисления"], ["returns", "возвраты"]];
// shLoad: номер последней загрузки кабинета и ее пройденные этапы; событие
// прежней загрузки (упала, а запоздавший список дочитался) не засчитывается.
const shLoad = { seq: 0, intent: 0, cur: 0, done: null };
if (window.runtime) window.runtime.EventsOn("markets:stage", (ev) => { if (shLoad.done && ev.load === shLoad.cur) { shLoad.done.add(ev.stage); shStagesRender(); } });
function shStagesRender() {
  const d = shLoad.done;
  $("#sh-progress-fill").style.width = `${Math.max(4, (d.size / SH_STAGES.length) * 100)}%`;
  $("#sh-stages").innerHTML = SH_STAGES.map(([k, l]) => `<li class="${d.has(k) ? "ok" : ""}">${d.has(k) ? "✓" : "…"} ${l}</li>`).join("");
}
// shProgress показывает полосу, пока идет загрузка: у кабинета (staged) она
// заполняется по этапам, у файла — бежит. stop(итог) убирает полосу и
// оставляет итог со временем, пустой итог — прячет блок (ошибку называет mkErr).
function shProgress(what, staged, load) {
  const box = $("#sh-progress"), bar = $("#sh-progress-bar"), st = $("#sh-stages"), t = $("#sh-progress-t"), t0 = Date.now();
  const tick = () => { t.textContent = `${what} · ${Math.round((Date.now() - t0) / 1000)} с`; };
  shLoad.done = staged ? new Set() : null;
  shLoad.cur = load;
  box.classList.remove("done");
  box.classList.toggle("indet", !staged);
  box.hidden = bar.hidden = false;
  st.hidden = !staged;
  if (staged) shStagesRender();
  tick();
  const timer = setInterval(tick, 1000);
  return (done) => {
    clearInterval(timer);
    shLoad.done = null;
    bar.hidden = st.hidden = true;
    box.classList.add("done");
    box.hidden = !done;
    t.textContent = done ? `✓ ${done} · ${new Date().toLocaleTimeString("ru", { hour: "2-digit", minute: "2-digit" })}` : "";
  };
}
// Прогноз и Магазин читают один список, но только Магазин меняет свой селектор.
async function shCabinets() {
  try { return ((await native().Connections()) || []).filter((c) => c.kind === "ozon" && c.enabled); }
  catch { return []; }
}
function shRenderCabinets(rows, selected) {
  const select = $("#sh-cab");
  select.replaceChildren(...rows.map((c) => new Option(c.name, c.id)));
  if (rows.some((c) => c.id === selected)) select.value = selected;
  select.hidden = rows.length < 2;
  shImportReportButton();
}
async function openShop(target) {
  if (target) {
    shInvalidatePeriod();
    shSetPeriodState("");
    sh.v = null;
    sh.issue = "";
    sh.q = $("#sh-q").value = "";
    $("#sh-progress").hidden = true;
  }
  shRender();
  if (!sh.first && !target) return;
  const intent = ++shLoad.intent;
  sh.first = !!target;
  const app = native(), { seq } = shLoad;
  const current = () => seq === shLoad.seq && intent === shLoad.intent &&
    (!target || state.tab === "module:markets" && !$("#mk-shop").hidden);
  let p = ""; try { p = localStorage.getItem(SH_KEY) || ""; } catch { /* нет хранилища */ }
  if (target) p = "ozon:" + target.id;
  if (app?.Connections) {
    const rows = await shCabinets();
    if (!current()) return;
    shRenderCabinets(rows, $("#sh-cab").value);
  }
  // Запоздалый кэш не должен заменять кабинет, который уже выбрали вручную.
  if (p.startsWith("ozon:") && app?.MarketsOzonLast) {
    let saved;
    try { saved = await app.MarketsOzonLast(p.slice(5)); } catch { /* последней загрузки нет — загрузим */ }
    if (!current()) return;
    const window = target?.window;
    const matches = !target || window && saved?.source === "ozon" && saved.path === target.id &&
      saved.from === window.from && saved.to === window.to && saved.snapshotAt === window.loadedAt;
    if (saved && matches) {
      sh.first = false;
      sh.v = saved;
      Object.assign(sh, { sel: 0, only: null, adv: "" }, sh.sort ? {} : { sort: "ordered", dir: -1 });
      if ([...$("#sh-cab").options].some((o) => o.value === saved.path)) $("#sh-cab").value = saved.path;
      if (target) {
        sh.sel = Math.max(0, saved.products.findIndex((row) => row.sku === target.sku));
        sh.issue = "";
        sh.q = $("#sh-q").value = target.sku;
      }
      shLastLine();
      return shRender();
    }
  }
  if (target) {
    mkErr("Исходный снимок магазина уже заменён или недоступен. Проверьте отклонения ещё раз.");
    return;
  }
  if (p && app?.MarketsShop) await shRead(p);
}
$("#sh-cab").addEventListener("change", () => { ++shLoad.intent; });
// shLastLine — строка «последняя загрузка …» над плитками: что на экране и как обновить.
function shLastLine() {
  const box = $("#sh-progress");
  if (!sh.v || !sh.v.loadedAt) return;
  box.hidden = false; box.classList.add("done"); box.classList.remove("indet");
  $("#sh-progress-bar").hidden = $("#sh-stages").hidden = true;
  $("#sh-progress-t").textContent = `Последняя загрузка из Ozon: ${sh.v.loadedAt} · обновить — «Загрузить из Ozon»`;
}
$("#sh-ozon").addEventListener("click", async () => {
  hideTip();
  if (sh.loading) return;
  if (!native()?.MarketsOzon) return mkErr("Магазин работает в окне приложения.");
  const intent = ++shLoad.intent, selected = $("#sh-cab").value;
  const rows = await shCabinets();
  if (intent !== shLoad.intent || sh.loading) return;
  const cabinet = rows.find(({ id }) => id === selected) ?? rows[0];
  shRenderCabinets(rows, cabinet?.id);
  if (!cabinet) { await openSettings("conn"); return showOzonForm(); }
  sh.issue = ""; sh.q = ""; $("#sh-q").value = "";
  await shRead("ozon:" + cabinet.id);
});
$("#sh-open").addEventListener("click", async () => {
  hideTip();
  const app = native();
  if (sh.loading) return;
  if (!app?.MarketsPickFileTitled) return mkErr("Магазин работает в окне приложения.");
  const intent = ++shLoad.intent;
  let p = "";
  try {
    p = await app.MarketsPickFileTitled("Отчет Ozon «По товарам»");
  } catch (err) {
    if (intent === shLoad.intent) mkErr("Файл не выбран: " + errText(err));
    return;
  }
  if (!p || intent !== shLoad.intent || sh.loading) return;
  sh.issue = ""; sh.q = ""; $("#sh-q").value = "";
  await shRead(p);
});
// srcTag — ярлык источника данных: файл, MPStats или кабинет Ozon; "" — прячет.
const SRC_TAGS = { file: ["Файл", "данные из файла с этого Мака: окно только читает его"], mps: ["MPStats", "данные из MPStats по ключу: запросы уходят в MPStats и тратят тариф"], ozon: ["Кабинет Ozon", "данные из кабинета по ключу Seller API, только чтение"] };
const srcTagHTML = (kind) => `<span class="src-tag" data-kind="${kind}"${mkTip("Источник: " + SRC_TAGS[kind][0], SRC_TAGS[kind][1])}>${SRC_TAGS[kind][0]}</span>`;
function srcTag(sel, kind) {
  const el = $(sel), t = SRC_TAGS[kind];
  el.hidden = !t;
  if (!t) return;
  el.textContent = t[0]; el.dataset.kind = kind; el.dataset.tip = "Источник: " + t[0]; el.dataset.tipB = t[1];
}
// shPart — показана часть загруженных дней.
const shPart = () => !!(sh.v && sh.v.windowFrom && (sh.v.from !== sh.v.windowFrom || sh.v.to !== sh.v.windowTo));
// shSourceLine — откуда данные одной строкой: «Кабинет Пример (Ozon) · 15.08.2026 – 12.11.2026 · 120 товаров».
function shSourceLine(v) {
  const what = shOzon() ? `Кабинет ${(v.file || "").replace(/^Ozon · /, "")} (Ozon)` : `Отчет ${v.file || ""}`;
  const n = (v.products || []).length;
  const gaps = (v.gaps || []).length ? "нет данных " + v.gaps.join(", ") : ""; // окно не загружалось дольше 90 дней (#614)
  return [what, v.period, `${fmt(n)} ${plural(n, "товар", "товара", "товаров")}`, gaps].filter((x) => x && !/undefined/.test(x)).join(" · ");
}
// Период «Магазина» (#580): Ozon отдает 90 дней, каждая загрузка дописывается
// к истории кабинета (#614), дни режутся из нее без запроса к Ozon. Быстрые
// кнопки — от последнего дня назад; «90 дн.» — когда история длиннее.
const SH_PRESETS = [["all", "все"], [90, "90 дн."], [30, "30 дн."], [7, "7 дн."], [1, "вчера"]];
const shDay = (iso) => iso.split("-").reverse().slice(0, 2).join(".");
const shDate = (iso) => (iso ? iso.split("-").reverse().join(".") : "—"); // с годом: отзывы бывают за несколько лет
// shYesterday: «вчера» — только если загружено сегодня; иначе последний день — датой (ревью #604).
const shYesterday = (v) => { const d = new Date(); d.setDate(d.getDate() - 1); return isoDay(d) === v.windowTo; };
const isoDay = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
function shPresetRange(p, v) {
  if (p === "all") return [v.windowFrom, v.windowTo];
  const [y, m, d] = v.windowTo.split("-").map(Number), from = new Date(y, m - 1, d - (p - 1));
  return [isoDay(from) < v.windowFrom ? v.windowFrom : isoDay(from), v.windowTo];
}
function shPeriodRender(syncDates = false) {
  const v = sh.v, on = !!(v && shOzon() && v.windowFrom);
  $("#sh-period").hidden = !on;
  if (!on) return;
  $("#sh-presets").innerHTML = SH_PRESETS.filter(([p]) => p !== 90 || shPresetRange(90, v)[0] !== v.windowFrom).map(([p, l]) => {
    const [a, b] = shPresetRange(p, v), cur = a === v.from && b === v.to;
    const label = p === "all" ? `вся история с ${shDay(v.windowFrom)}` : p === 1 && !shYesterday(v) ? shDay(v.windowTo) : l;
    return `<button type="button" data-sh-preset="${p}" aria-pressed="${cur}"${mkTip(label, p === "all" ? "вся история кабинета на этом Маке: каждая загрузка из Ozon дописывается к ней" : p === 1 ? "последний загруженный день; загрузите кабинет снова, чтобы увидеть свежие" : `последние ${p} дней истории`)}>${label}</button>`;
  }).join("");
  // Черновик периода не перезаписываем при промежуточной перерисовке.
  for (const [id, val] of [["#sh-d1", v.from], ["#sh-d2", v.to]]) {
    const input = $(id);
    input.min = v.windowFrom;
    input.max = v.windowTo;
    if (syncDates || (!sh.periodState && document.activeElement !== input)) input.value = val;
  }
}

// Ширина карточки — настройка окна. Выбор товара и фильтры живут отдельно.
const shGrid = $("#sh-grid"), shDivider = $("#sh-divider"), shDetails = $("#sh-card"), shToggle = $("#sh-card-toggle");
const SH_CARD_WIDTH_KEY = "shop-card-width", SH_CARD_MIN = 300, SH_TABLE_MIN = 320;
let shDrag = null;
try {
  const width = Number(localStorage.getItem(SH_CARD_WIDTH_KEY));
  if (Number.isFinite(width) && width > 0) shGrid.style.setProperty("--sh-card-width", `${width}px`);
} catch { /* ширина сохранится до закрытия окна */ }

function shPaneWidths() {
  const table = $("#sh-results").offsetWidth, card = shDetails.offsetWidth;
  return { table, card, available: table + card };
}
function shDividerAria() {
  const { table, card, available } = shPaneWidths();
  if (!shDivider.offsetWidth || !available) return;
  const percent = width => Math.round(width * 100 / available);
  shDivider.setAttribute("aria-valuemin", String(percent(SH_TABLE_MIN)));
  shDivider.setAttribute("aria-valuemax", String(percent(available - SH_CARD_MIN)));
  shDivider.setAttribute("aria-valuenow", String(percent(table)));
  shDivider.setAttribute("aria-valuetext", `Таблица ${table} пикселей, карточка ${card} пикселей`);
}
function shResizeCard(width) {
  const { available } = shPaneWidths();
  const bounded = Math.round(Math.max(SH_CARD_MIN, Math.min(available - SH_TABLE_MIN, width)));
  shGrid.style.setProperty("--sh-card-width", `${bounded}px`);
  shDividerAria();
}
function shSaveCardWidth() {
  try { localStorage.setItem(SH_CARD_WIDTH_KEY, String(shDetails.offsetWidth)); } catch { /* только до закрытия окна */ }
}
shToggle.addEventListener("click", () => {
  const visible = shDetails.hidden;
  shDetails.hidden = shDivider.hidden = !visible;
  shGrid.classList.toggle("sh-card-collapsed", !visible);
  shToggle.setAttribute("aria-expanded", String(visible));
  shToggle.setAttribute("aria-label", visible ? "Свернуть карточку товара" : "Развернуть карточку товара");
  shToggle.firstElementChild.textContent = visible ? "›" : "‹";
  shDividerAria();
});
shDivider.addEventListener("pointerdown", e => {
  if (e.button !== 0 || shDrag) return;
  shDivider.focus();
  shDivider.setPointerCapture(e.pointerId);
  shDrag = { id: e.pointerId, x: e.clientX, width: shDetails.offsetWidth };
  shGrid.classList.add("sh-resizing");
  e.preventDefault();
});
shDivider.addEventListener("pointermove", e => {
  if (shDrag?.id === e.pointerId) shResizeCard(shDrag.width + shDrag.x - e.clientX);
});
function shFinishResize(e) {
  if (shDrag?.id !== e.pointerId) return;
  if (shDetails.offsetWidth !== shDrag.width) shSaveCardWidth();
  shDrag = null;
  shGrid.classList.remove("sh-resizing");
}
for (const event of ["pointerup", "pointercancel", "lostpointercapture"]) shDivider.addEventListener(event, shFinishResize);
shDivider.addEventListener("keydown", e => {
  const { card, available } = shPaneWidths();
  const step = e.shiftKey ? 64 : 24;
  const width = { ArrowLeft: card + step, ArrowRight: card - step, Home: available - SH_TABLE_MIN, End: SH_CARD_MIN }[e.key];
  if (width === undefined) return;
  e.preventDefault();
  shResizeCard(width);
  shSaveCardWidth();
});
new ResizeObserver(shDividerAria).observe(shGrid);

// shPeriod: ответ устаревшего запроса (щелкнули второй период, сменили кабинет)
// отбрасывается по номеру; выбранный товар держится по SKU, а не по строке (ревью #604).
let shPeriodSeq = 0, shDateTimer = 0;
function shInvalidatePeriod() {
  clearTimeout(shDateTimer);
  shCostSnapshot = null;
  return ++shPeriodSeq;
}

function shSetPeriodState(state) {
  sh.periodState = state;
  $("#sh-period-status").textContent = {
    waiting: "Применяю выбранные даты…",
    invalid: "Укажите даты по порядку и в пределах истории кабинета.",
  }[state] || "";
  const form = $("#sh-card form[data-sh-unit]");
  const product = sh.v?.products[sh.sel];
  if (form && product) shUnitPaintAnswer(form, product, shUnitScenarios.get(form.dataset.shUnit));
}

async function shPeriod(from, to) {
  const app = native();
  if (sh.loading || !sh.v || !app?.MarketsOzonPeriod) return;
  const seq = shInvalidatePeriod(), path = sh.v.path;
  const costSnapshot = shTrackCosts(path);
  shSetPeriodState("waiting");
  mkErr("");
  let loaded = false;
  try {
    const v = await app.MarketsOzonPeriod(path, from, to);
    if (seq !== shPeriodSeq || sh.v?.path !== path) return;
    const sku = sh.v.products[sh.sel]?.sku;
    sh.v = v;
    loaded = true;
    sh.only = null; sh.adv = "";
    sh.sel = Math.max(0, v.products.findIndex((p) => p.sku === sku));
  } catch (err) {
    if (seq !== shPeriodSeq || sh.v?.path !== path) return;
    mkErr("Период не применен: " + errText(err));
  } finally {
    shFinishTrackedCosts(costSnapshot, loaded);
  }
  shSetPeriodState("");
  shRender(true);
}
$("#sh-presets").addEventListener("click", (e) => {
  const b = e.target.closest("[data-sh-preset]");
  if (!b || !sh.v) return;
  hideTip();
  const p = b.dataset.shPreset === "all" ? "all" : +b.dataset.shPreset;
  shPeriod(...shPresetRange(p, sh.v));
});
// Дата применяется, когда она целиком внутри загруженных дней: «0002-11-10» на
// полпути набора года — не повод для запроса и ошибки (ревью #604).
function shEditPeriodDates() {
  if (sh.loading || !native()?.MarketsOzonPeriod) return;
  shInvalidatePeriod();
  shSetPeriodState("waiting");
  mkErr("");
  shDateTimer = setTimeout(() => {
    const a = $("#sh-d1"), b = $("#sh-d2"), ok = (i) => i.value && i.value >= i.min && i.value <= i.max;
    if (ok(a) && ok(b) && a.value <= b.value) shPeriod(a.value, b.value);
    else shSetPeriodState("invalid");
  }, 500);
}
for (const id of ["#sh-d1", "#sh-d2"]) {
  $(id).addEventListener("input", shEditPeriodDates);
  $(id).addEventListener("change", shEditPeriodDates);
}
function shRender(syncPeriodDates = false) {
  const v = sh.v;
  $("#sh-empty").hidden = !!v;
  for (const id of ["#sh-kpis", "#sh-chips", "#sh-filters", "#sh-grid"]) $(id).hidden = !v;
  $("#sh-file").dataset.tipB = shOzon() ? "кабинет по ключу Seller API, только чтение; ключ — в Связке ключей, данные никуда не уходят" : "окно только читает файл и помнит путь; данные никуда не уходят";
  srcTag("#sh-src-tag", !v ? "" : shOzon() ? "ozon" : "file");
  $("#sh-file").textContent = v ? shSourceLine(v) : "";
  if (v) $("#sh-file").dataset.tipB = shSourceLine(v) + " · " + $("#sh-file").dataset.tipB; // строка обрезана — полностью здесь
  shPeriodRender(syncPeriodDates);
  $("#sh-costs").hidden = !shOzon();
  shImportReportButton();
  const transitNote = $("#sh-transit-note");
  transitNote.hidden = !v?.transitWhy;
  transitNote.textContent = v?.transitWhy || "";
  if (v && v.costsErr) mkErr("Себестоимость не прочитана, прибыль не посчитана: " + v.costsErr);
  if (!v) {
    if (shTableView) $("#sh-table").replaceChildren();
    shTableView = null;
    return void ($("#sh-advice").hidden = $("#sh-econ").hidden = $("#sh-loss").hidden = $("#sh-probs").hidden = true);
  }
  const t = v.total, urgent = v.products.filter((p) => p.urgent).length, oz = shOzon();
  const kpi = (k, val, s, cls, tip) => `<div class="mk-kpi"${mkTip(k, tip)}><div class="k">${k}</div><div class="v${cls ? " " + cls : ""}">${val}</div><div class="s">${s}</div></div>`;
  $("#sh-kpis").innerHTML =
    kpi("Заказано", fmt(t.ordered) + " шт", `на ${fmt(Math.round(t.orderedSum / 1e3))} тыс. ₽ за ${v.periodDays || "—"} дн., с отменами`, "", shHint("ordered") + " · сумма заказов — не выручка: в нее входят отмены") +
    kpi("Выкуп", shPct(t.buyout), `выкуплено ${fmt(t.boughtOut)} шт${t.boughtSum ? ` на ${fmt(Math.round(t.boughtSum / 1e3))} тыс. ₽` : ""}`, t.buyout < 0.5 ? "bad" : "", shHint("buyout") + (t.boughtSum ? " · сумма — по цене продажи, до комиссии и логистики Ozon" : "")) +
    kpi("Отмены", shPct(t.cancel), `отменено ${fmt(t.cancelled)} шт`, t.cancel > 0.5 ? "bad" : "", shHint("cancel")) +
    (oz ? kpi("Отказ при получении", shPct(t.refuse), `отказались ${fmt(t.refused)} шт — часть отмен`, t.refuse >= SH_REFUSE ? "bad" : "", shHint("refuse"))
      : kpi("Возвраты", shPct(t.return), `возвращено ${fmt(t.returned)} шт`, t.return > 0.1 ? "bad" : "", shHint("return"))) +
    kpi("Остаток", fmt(t.stock) + " шт", oz ? "к продаже сейчас" : t.daysOutOf ? `без остатка ${t.daysOut} из ${t.daysOutOf} дней` : "на конец периода", t.daysOut >= 7 ? "bad" : "", oz ? "штук на складах минус резерв, FBO и FBS вместе" : shHint("stock")) +
    (oz ? kpi("Срочно довезти", fmt(urgent), "товаров: запаса меньше чем на 2 недели", urgent ? "bad" : "", "товары, которых при нынешних продажах без отмен хватит меньше чем на две недели; сколько довезти на четыре — в карточке")
      : kpi("Срочно поставить", fmt(urgent), "товаров по рекомендации Ozon", urgent ? "bad" : "", "сколько товаров Ozon пометил «Срочно поставить»; сколько штук — в карточке товара"));
  shEcon();
  shLoss();
  shAdvice();
  $("#sh-chips").innerHTML = [["", "все товары", "показать все товары отчета"], ...Object.keys(SH_ISSUE).filter((k) => v.counts[k]).map((k) => [k, SH_ISSUE[k][0], SH_ISSUE[k][1]])]
    .map(([k, n, tip]) => `<button class="sh-chip" type="button" data-sh-issue="${k}" aria-pressed="${sh.issue === k && !sh.adv}"${mkTip(n, tip + " · нажмите — только такие товары")}>${k ? `<b>${v.counts[k]}</b>` : ""}${esc(n)}</button>`).join("");
  shTable();
  const p = v.problems;
  $("#sh-probs").hidden = !p.length;
  $("#sh-probs-sum").textContent = `Не прочитано строк: ${p.length}`;
  $("#sh-probs-list").innerHTML = p.map((x) => `<li>${x.row ? `строка ${x.row}: ` : ""}${esc(x.reason)}</li>`).join("");
}
// Деньги магазина (#580): строки «Экономики магазина» Ozon из начислений за тот же период.
const SH_ECON = [
  ["sales", "Продажи и возвраты", "по цене продавца, с баллами за скидки; возвраты — минусом"],
  ["commission", "Вознаграждение Ozon", "комиссия за продажи"],
  ["delivery", "Доставка", "логистика, обратная логистика отказов и возвратов, доставка до места выдачи силами Ozon"],
  ["promotion", "Продвижение", "оплата за клик и продвижение товара"],
  ["partners", "Услуги партнеров", "доставка до места выдачи, эквайринг, обработка возвратов, упаковка, временное размещение, звездные товары"],
  ["other", "Остальное", "прочие статьи Ozon: перенос карточек, материалы, вывоз, утилизация, компенсации"],
  ["total", "На счет", "все строки вместе: сколько начислено к выплате, до себестоимости товара"],
];
function shEcon() {
  const e = sh.v.economy, el = $("#sh-econ");
  el.hidden = !e;
  if (!e) return void (el.innerHTML = "");
  if (e.err) return void (el.innerHTML = `<h3>Деньги магазина</h3><div class="note">Начисления не загрузились: ${esc(e.err)}</div>`);
  // Доля — только от положительных продаж; знак строки виден по сумме; Math.round(-0,4) — без «-0» (ревью #594).
  const rub = (x) => fmt(Math.round(x) || 0) + " ₽", pct = (x) => (e.sales > 0 && Math.round(x) ? ` <small>${shPct(Math.abs(x) / e.sales)}</small>` : "");
  el.innerHTML = `<h3>Деньги магазина · ${esc(sh.v.period)}</h3><dl>` +
    SH_ECON.filter(([k]) => k !== "other" || e.other).map(([k, label, tip]) => `<div class="${k}"${mkTip(label, tip + " · по начислениям Ozon")}><dt>${label}</dt><dd>${rub(e[k])}${k === "sales" ? "" : pct(e[k])}</dd></div>`).join("") +
    `</dl><div class="note">как «Экономика магазина» в кабинете Ozon; доля — от продаж${shPart() ? "; по дню начисления, а заказы в таблице — по дню заказа: продажа заказа прошлого периода попадает сюда" : ""}</div>`;
}
// Возможные пропажи (#580): вид — что случилось и что сделать в кабинете.
const SH_LOSS = {
  no_sale: ["Доставлено, продажи нет", "отправление доставлено больше двух недель назад, а продажи в начислениях нет — проверьте отправление в кабинете и, если денег нет, напишите в поддержку Ozon"],
  write_off: ["Возврат списан", "Ozon списал невыкуп или возврат — проверьте, есть ли за него компенсация, иначе подайте претензию"],
  utilized: ["Возврат утилизирован", "товар утилизирован — если вы не заказывали утилизацию, подайте претензию"],
  lost: ["Возможно потерян", "Ozon пометил возврат «возможно потерян» — дождитесь компенсации или подайте претензию"],
  stuck: ["Возврат застрял", "возврат больше двух недель без движения — спросите поддержку Ozon, где товар"],
  pickup: ["Заберите возврат", "возврат FBS больше двух недель ждет вас в пункте выдачи — заберите его, пока не начали брать за хранение или не утилизировали"],
};
function shLoss() {
  const l = sh.v.losses, el = $("#sh-loss");
  el.hidden = !l || (!l.err && !l.rows.length);
  if (el.hidden) return void (el.innerHTML = "");
  if (l.err) return void (el.innerHTML = `<div class="note">Пропажи не проверены: ${esc(l.err)}</div>`);
  const sum = l.rows.reduce((a, r) => a + r.price, 0), kind = (k) => SH_LOSS[k] || [k, ""];
  el.innerHTML = `<details><summary><b>Проверить: ${fmt(l.rows.length)}</b> — возможные пропажи на ${fmt(Math.round(sum))} ₽ по цене товара${shPart() ? " · за все загруженные дни: пропажа видна через 14 дней" : ""}</summary><div class="wrap"><table><tbody>` +
    l.rows.map((r) => `<tr><td class="why"${mkTip(kind(r.kind)[0], kind(r.kind)[1])}>${esc(kind(r.kind)[0])}</td><td>${esc(r.name)}<br>отправление ${esc(r.posting)} · SKU ${shOzonSKU(r.sku)}</td><td class="n">${fmt(Math.round(r.price))} ₽</td><td class="n"${mkTip("Дата", "для «доставлено, продажи нет» — день последнего начисления по отправлению; для возврата — когда сменился его статус")}>${r.since ? "с " + esc(r.since) : "—"}</td></tr>`).join("") +
    `</tbody></table></div><div class="note">компенсации Ozon платит общей суммой без номера отправления — оплачена ли пропажа, смотрите в отчете о компенсациях в разделе «Финансы» кабинета</div></details>`;
}
// Советы (#580): домен решает, каким товарам какой совет; слова здесь.
const SH_ADV = {
  refusals: (a, n) => [`<b>Отказываются при получении</b>: ${fmt(n)} ${plural(n, "товар", "товара", "товаров")}, всего ${fmt(a.units)} шт`, "чаще всего не подходит размер или посадка: проверьте замеры изделия в карточке, таблицу размеров и фото на модели с ростом и размером, почитайте отзывы и вопросы"],
  supply: (a, n) => (shOzon() ? [`<b>Довезти</b>: ${fmt(n)} ${plural(n, "товар", "товара", "товаров")} с запасом меньше чем на две недели`, `на четыре недели нужно около ${fmt(a.units)} шт; расчет по продажам без отмен`]
    : [`<b>Поставить</b>: Ozon советует срочно поставить ${fmt(n)} ${plural(n, "товар", "товара", "товаров")}`, `всего ${fmt(a.units)} шт по рекомендации Ozon`]),
  dead: (a, n) => [`<b>Без заказов</b>: ${fmt(n)} ${plural(n, "товар", "товара", "товаров")}, ${fmt(a.units)} шт за ${fmt(sh.v.periodDays)} дн.`, "акция или скидка, реклама на ходовые размеры или вывоз со склада, чтобы не платить за хранение"],
  keep: (a, n) => [`<b>${shOzon() ? "Низкая доля отказов и отмен" : "Низкая доля отмен"}</b>: ${fmt(n)} ${plural(n, "товар", "товара", "товаров")} с 10+ заказами, ${shOzon() ? "отказами до 20 % и отменами до 30 %" : "отменами до 30 % и без проблем с возвратами, рекламой и рейтингом"}`, "поддерживайте запас по всем размерам"],
};
// Значок совета — в стиле значков окна (контур 24×24); цвет задает вид совета в style.css.
const SH_ADV_ICON = {
  refusals: '<path d="M9 14 4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 0 11H11"/>', // вернули при получении
  supply: '<path d="M2 6h12v11H2z"/><path d="M14 10h4l4 4v3h-8"/><circle cx="6" cy="18" r="2"/><circle cx="18" cy="18" r="2"/>', // довезти
  dead: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>', // лежит без заказов
  keep: '<path d="m3 17 6-6 4 4 8-8"/><path d="M15 7h6v6"/>', // продается чисто
};
function shAdvice() {
  const v = sh.v, el = $("#sh-advice"), adv = (v.advice || []).filter((a) => SH_ADV[a.kind]);
  el.hidden = !adv.length;
  const name = (sku) => (v.products.find((p) => p.sku === sku) || {}).name || sku;
  el.innerHTML = adv.length ? "<h3>Советы</h3>" + adv.map((a) => {
    const [head, how] = SH_ADV[a.kind](a, a.skus.length), on = sh.adv === a.kind;
    const ex = [...new Set(a.skus.map(name))].slice(0, 3).join(", ");
    const ic = SH_ADV_ICON[a.kind] ? `<span class="ic" aria-hidden="true"><svg viewBox="0 0 24 24">${SH_ADV_ICON[a.kind]}</svg></span>` : "";
    return `<div class="sh-adv" data-kind="${a.kind}" aria-current="${on}">${ic}<div>${head} — ${esc(how)}</div><div class="ex">например: ${esc(ex)}</div>` +
      `<button class="btn" type="button" data-sh-adv="${a.kind}"${mkTip(on ? "Все товары" : "Товары совета", on ? "вернуть все товары в таблицу" : "оставить в таблице только эти товары, по важности")}>${on ? "Все товары" : "Показать " + fmt(a.skus.length)}</button></div>`;
  }).join("") : "";
}
let shTableView = null, shDeferredCostCard = null, shScrollFrame = 0;
const SH_WINDOW_MIN = 5000, SH_WINDOW_ROW = 68, SH_WINDOW_MARGIN = 12;
function shList() {
  const fold = (t) => t.toLowerCase().replace(/ё/g, "е"), q = fold(sh.q.trim()), ps = sh.v.products, k = sh.sort;
  const missingLast = ["profit", "toCustomer", "toWarehouse"].includes(k);
  return ps.map((_, i) => i).filter((i) => (!q || fold(ps[i].name).includes(q) || ps[i].sku.includes(q) || fold(ps[i].article || "").includes(q)) && (!sh.issue || ps[i].issues.includes(sh.issue)) && (!sh.only || sh.only.has(ps[i].sku)))
    .sort((a, b) => (!k && sh.only ? sh.only.get(ps[a].sku) - sh.only.get(ps[b].sku) // совет: по его важности
      : k === "name" ? sh.dir * ps[a].name.localeCompare(ps[b].name, "ru")
      : missingLast && (ps[a][k] == null || ps[b][k] == null) ? (ps[a][k] == null) - (ps[b][k] == null) // «—» — в конце при любом направлении (ревью #598)
      : sh.dir * ((ps[a][k] || 0) - (ps[b][k] || 0))));
}
function shTable(renderCard = true) {
  const list = shList();
  if (!list.includes(sh.sel)) sh.sel = list[0] ?? -1;
  const table = $("#sh-table");
  if (shTableView?.report !== sh.v || !shTableView.body.isConnected) shTableView = shNewTable(table);
  const view = shTableView;
  shSortHeading(view);
  if (view.windowed) {
    if (view.dirty || !shSameOrder(view.order, list)) view.windowKey = "";
    view.order = list;
    table.setAttribute("aria-rowcount", String(list.length + 1));
    shRenderWindow(view);
  } else shRenderShopRows(view, list);
  shSelectRow(view);
  view.dirty = false;
  $("#sh-none").hidden = list.length > 0;
  if (renderCard) shCard();
}
const shSameOrder = (a, b) => a.length === b.length && a.every((i, pos) => i === b[pos]);
function shCacheRows(view, cache, list) {
  const missing = list.filter((index) => !cache[index]);
  if (missing.length) {
    const pending = document.createElement("tbody");
    pending.innerHTML = missing.map((i) => shRow(i, sh.v.products[i], view.columns, view.windowed)).join("");
    for (const row of pending.rows) cache[Number(row.dataset.shN)] = row;
  }
  return missing.length;
}
function shRenderShopRows(view, list) {
  const missing = shCacheRows(view, view.rows, list);
  // Leave filtered rows attached when the visible order permits it.
  // Restoring them avoids rebuilding the table's offscreen layout from detached nodes.
  const visible = new Set(list);
  const current = view.physical.filter((i) => visible.has(i));
  for (const i of view.order) {
    if (!visible.has(i) && view.rows[i]) view.rows[i].hidden = true;
  }
  for (const i of list) view.rows[i].hidden = false;
  if (view.dirty || missing || list.some((i, index) => i !== current[index])) {
    const focused = view.body.contains(document.activeElement) ? document.activeElement : null;
    const hidden = view.physical.filter((i) => !visible.has(i) && view.rows[i]);
    view.physical = list.concat(hidden);
    const rows = document.createDocumentFragment();
    for (const i of view.physical) rows.append(view.rows[i]);
    view.body.replaceChildren(rows);
    if (focused?.isConnected && focused !== document.activeElement) focused.focus({ preventScroll: true });
  }
  view.order = list;
}
// ponytail: large reports use fixed-height rows. The card and the name tooltip show the
// full text. Measured variable row heights can be added if multi-line rows are needed.
function shRenderWindow(view) {
  const host = $("#sh-results"), size = view.order.length;
  const first = Math.max(0, Math.min(size - 1, Math.floor(host.scrollTop / SH_WINDOW_ROW)) - SH_WINDOW_MARGIN);
  const end = Math.min(size, first + Math.ceil(host.clientHeight / SH_WINDOW_ROW) + SH_WINDOW_MARGIN * 2);
  const active = document.activeElement;
  const focused = view.body.contains(active) ? active : null;
  const focusedRow = focused?.closest("[data-sh-n]");
  const pinned = focusedRow ? view.order.indexOf(Number(focusedRow.dataset.shN)) : -1;
  const outside = pinned >= 0 && (pinned < first || pinned >= end) ? pinned : -1;
  const key = first + ":" + end + ":" + outside;
  if (key === view.windowKey) return;
  view.windowKey = key;

  const positions = Array.from({ length: end - first }, (_, index) => first + index);
  if (outside >= 0 && outside < first) positions.unshift(outside);
  else if (outside >= end) positions.push(outside);
  const old = view.rows, cache = [];
  for (const pos of positions) {
    const i = view.order[pos];
    cache[i] = old[i];
  }
  shCacheRows(view, cache, positions.map((pos) => view.order[pos]));

  const rows = document.createDocumentFragment();
  const gap = (count) => {
    if (count <= 0) return;
    const row = document.createElement("tr");
    row.className = "sh-row-gap";
    row.setAttribute("aria-hidden", "true");
    const cell = row.insertCell();
    cell.colSpan = view.columns.length + 2;
    cell.style.height = count * SH_WINDOW_ROW + "px";
    rows.append(row);
  };
  let previous = 0;
  for (const pos of positions) {
    gap(pos - previous);
    const i = view.order[pos], row = cache[i];
    row.setAttribute("aria-rowindex", pos + 2);
    row.setAttribute("aria-selected", i === sh.sel);
    rows.append(row);
    previous = pos + 1;
  }
  gap(size - previous);
  view.rows = cache;
  view.body.replaceChildren(rows);
  if (focused?.isConnected && focused !== document.activeElement) focused.focus({ preventScroll: true });
}
function shScheduleWindow() {
  const view = shTableView;
  if (!view?.windowed || shScrollFrame) return;
  shScrollFrame = requestAnimationFrame(() => {
    shScrollFrame = 0;
    if (view === shTableView) shRenderWindow(view);
    else shScheduleWindow();
  });
}
$("#sh-results").addEventListener("scroll", shScheduleWindow, { passive: true });
new ResizeObserver(shScheduleWindow).observe($("#sh-results"));

function shNewTable(table) {
  const columns = shCols(), windowed = sh.v.products.length >= SH_WINDOW_MIN;
  table.classList.toggle("sh-windowed", windowed);
  if (!windowed) {
    table.removeAttribute("aria-rowcount");
    table.style.removeProperty("--sh-table-min");
  }
  const widths = [36, ...columns.map(([, label]) => Math.max(16, label.length + 5)), 25];
  if (windowed) {
    table.style.setProperty("--sh-table-min", widths.reduce((sum, width) => sum + width, 0) + "ch");
    table.style.setProperty("--sh-window-row", SH_WINDOW_ROW + "px");
  }
  const colgroup = windowed ? `<colgroup>${widths.map((width) => `<col style="width:${width}ch">`).join("")}</colgroup>` : "";
  const th = (k, label, cls, tip) => `<th class="${cls}"><button type="button" data-sh-sort="${k}"${mkTip(label, tip + " · нажмите — сортировка")}>${label}</button></th>`;
  table.innerHTML = `${colgroup}<thead><tr>${th("name", "Товар", "", "название и SKU")}${columns.map(([k, label]) => th(k, label, "n", shHint(k))).join("")}${th("issues", "Что не так", "", "проблемы товара по порогам; пороги — в подсказках плашек выше")}</tr></thead><tbody></tbody>`;
  const headings = Array.from(table.tHead.querySelectorAll("[data-sh-sort]"), (button) => ({ button, label: button.textContent }));
  return { report: sh.v, columns, body: table.tBodies[0], headings, rows: [], order: [], physical: [], selected: -1, windowed };
}
function shSortHeading(view) {
  if (view.sort === sh.sort && view.dir === sh.dir) return;
  for (const { button, label } of view.headings) {
    const active = button.dataset.shSort === sh.sort;
    if (active) button.parentElement.setAttribute("aria-sort", sh.dir > 0 ? "ascending" : "descending");
    else button.parentElement.removeAttribute("aria-sort");
    button.textContent = label + (active ? (sh.dir > 0 ? " ↑" : " ↓") : "");
  }
  view.sort = sh.sort;
  view.dir = sh.dir;
}
function shRow(i, p, columns, windowed) {
  const bad = (k) => (k === "profit" && p.profit < 0) || (k === "onAccount" && p.onAccount < 0) || (k === "cancel" && p.cancel > 0.5) || (k === "refuse" && p.refuse >= SH_REFUSE) || (k === "return" && p.return > 0.1) || (k === "drr" && p.drr > 0.15) || (k === "daysOut" && p.daysOut >= 7) || (k === "rating" && p.reviews && Number.isFinite(p.rating) && p.rating < 4.5);
  const tags = p.issues.map((issue) => `<span class="sh-tag ${issue}"${mkTip(SH_ISSUE[issue][0], SH_ISSUE[issue][1])}>${esc(SH_ISSUE[issue][0])}</span>`).join("");
  const article = p.article ? (windowed
    ? `<span class="sh-row-article"><span class="sh-row-article-text" title="${esc(p.article)}">${esc(p.article)}</span>${shCopyBtn(p.article)} · </span>`
    : esc(p.article) + shCopyBtn(p.article) + " · ") : "";
  const name = windowed ? `<span class="sh-row-name"${mkTip("Название товара", p.name)}>${esc(p.name)}</span>` : esc(p.name);
  return `<tr tabindex="0" data-sh-n="${i}" aria-selected="${i === sh.sel}"><td>${name}<span class="sku">${article}${shOzonSKU(p.sku)}${p.scheme ? " · " + esc(p.scheme) : ""}</span></td>` +
    columns.map(([k, label]) => {
      const value = shVal(k, p);
      return `<td class="n${bad(k) ? " bad" : ""}"${windowed && value.length > 14 ? mkTip(label, value) : ""}>${value}</td>`;
    }).join("") +
    `<td${windowed && p.issues.length ? mkTip("Что не так", p.issues.map((issue) => SH_ISSUE[issue][0]).join(", ")) : ""}>${tags}</td></tr>`;
}
function shSelectRow(view) {
  if (view.selected === sh.sel) return;
  view.rows[view.selected]?.setAttribute("aria-selected", "false");
  view.rows[sh.sel]?.setAttribute("aria-selected", "true");
  view.selected = sh.sel;
}
function shFilterTable() {
  const selected = sh.sel;
  shTable(false);
  if (sh.sel !== selected) shCard();
}
function shPickRow(index) {
  const selected = sh.sel;
  sh.sel = index;
  if (shTableView?.report !== sh.v || shTableView.dirty) shTable();
  else if (selected !== index) {
    shSelectRow(shTableView);
    shCard();
  }
}
// shWhy — выводы по товару из тех же чисел, что в таблице.
function shWhy(p) {
  const out = [];
  if (p.refused && p.refused * 2 >= p.cancelled && p.refuse >= 0.2) out.push(`при получении отказались ${fmt(p.refused)} из ${fmt(p.ordered)} (${shPct(p.refuse)}): чаще всего не подошел размер или посадка — проверьте замеры, таблицу размеров и фото`);
  else if (p.issues.includes("cancels")) out.push(`отменили ${shPct(p.cancel)} заказов (${fmt(p.cancelled)} из ${fmt(p.ordered)})${p.daysOut ? ` — и товара не было ${p.daysOut} из ${p.daysOutOf} дней: похоже, отменяют из-за нехватки` : ""}`);
  if (p.urgent && shOzon()) out.push(`запаса меньше чем на две недели: остаток ${fmt(p.stock)} шт, на четыре недели довезти ${fmt(p.supplyQty)} шт`);
  else if (p.urgent) out.push(`Ozon советует срочно поставить${p.supplyQty ? ` ${fmt(p.supplyQty)} шт` : ""}; остаток ${fmt(p.stock)} шт`);
  else if (p.issues.includes("stock")) out.push(`товара не было ${p.daysOut} из ${p.daysOutOf} дней; остаток ${fmt(p.stock)} шт`);
  if (p.issues.includes("returns")) out.push(`вернули ${shPct(p.return)} заказов: проверьте размерную сетку и фото`);
  if (p.issues.includes("ads")) out.push(`реклама — ${shPct(p.drr)} выручки`);
  if (p.issues.includes("rating")) out.push(`рейтинг ${String(p.rating).replace(".", ",")} при ${fmt(p.reviews)} отзывах`);
  if (!out.length) out.push(p.ordered ? `выкуп ${shPct(p.buyout)}, явных проблем по порогам нет` : p.stock ? `заказов за период не было, лежит ${fmt(p.stock)} шт: акция, реклама или вывоз со склада` : "заказов за период не было");
  return out;
}
// shOzonSKU — SKU ссылкой на страницу товара на ozon.ru; не число — просто текст.
const shOzonSKU = (sku) => /^\d+$/.test(sku || "")
  ? `<button type="button" class="lnk" data-open-url="https://www.ozon.ru/product/${sku}/"${mkTip("Открыть на Ozon", "страница товара на ozon.ru в браузере")}>${sku} ↗</button>` : esc(sku || "—");
// shCopyBtn — значок «скопировать» у артикула продавца: его ищут в кабинете и в своих таблицах.
const COPY_ICON = `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V5a1 1 0 0 0-1-1H5a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h3"/></svg>`;
const shCopyBtn = (text) => `<button type="button" class="sh-copy" data-sh-copy="${esc(text)}" aria-label="Скопировать артикул"${mkTip("Скопировать артикул", text)}>${COPY_ICON}</button>`;
async function copyText(text) {
  if (window.runtime?.ClipboardSetText) {
    if (!await window.runtime.ClipboardSetText(text)) throw new Error("буфер");
  } else await navigator.clipboard.writeText(text);
}
async function shCopy(btn) {
  const text = btn.dataset.shCopy;
  try {
    await copyText(text);
    toast("Скопировано", ` · ${text}`);
  } catch { toast("Не скопировал", " · выделите артикул и нажмите ⌘C", null, "off"); }
}
document.addEventListener("click", (e) => { const b = e.target.closest("[data-sh-copy]"); if (b) { hideTip(); shCopy(b); } });
function shCard() {
  shDeferredCostCard = null;
  const p = sh.v.products[sh.sel];
  if (!p) { shRememberUnitOpen(); $("#sh-card").innerHTML = ""; return; }
  const rows = [["SKU", p.sku || "—", "номер товара на Ozon"], ["Артикул", p.article || "—", "артикул продавца: размер и цвет обычно в нем"], ["Схема", p.scheme || "—", "FBO — со склада Ozon, FBS — со своего"], ["ABC по сумме", p.abc || "—", sh.v.hints.abc || "A — 80 % заказов, B — 15 %, C — 5 %"],
    ["Заказано", `${fmt(p.ordered)} шт на ${fmt(Math.round(p.orderedSum))} ₽ с отменами`, shHint("ordered")],
    ["Выкуплено на", p.boughtSum ? fmt(Math.round(p.boughtSum)) + " ₽" : "—", "по цене продажи, до комиссии и логистики Ozon"], ["Доставлено", fmt(p.delivered) + " шт", sh.v.hints.delivered || ""],
    ["Выкуплено", `${fmt(p.boughtOut)} шт · ${shPct(p.buyout)}`, shHint("buyout")], ["Отменено", `${fmt(p.cancelled)} шт · ${shPct(p.cancel)}`, shHint("cancel")],
    ["Отказ при получении", `${fmt(p.refused)} шт · ${shPct(p.refuse)}`, shHint("refuse")],
    ["Возвращено", `${fmt(p.returned)} шт · ${shPct(p.return)}`, shHint("return")], ["Остаток", fmt(p.stock) + " шт", shHint("stock")],
    ["Цена", shVal("avgPrice", p), shHint("avgPrice")], ["Индекс цен", p.priceIndex || "—", sh.v.hints.priceIndex || ""], ["ДРР", shVal("drr", p), shHint("drr")],
    ["Рейтинг", `${shVal("rating", p)} · отзывов ${fmt(p.reviews)}`, shHint("rating")]];
  const gone = shOzon() ? ["ABC по сумме", "Возвращено", "Индекс цен", "ДРР", "Рейтинг"] : ["Отказ при получении", "Выкуплено на"];
  $("#sh-card").innerHTML = `<div class="mk-card-h"><h3>${esc(p.name)}</h3></div><dl>${rows.filter((r) => !gone.includes(r[0])).map(([k, v, t]) => `<dt${t ? mkTip(k, t) : ""}>${k}</dt><dd>${k === "SKU" ? shOzonSKU(p.sku) : k === "Артикул" && p.article ? esc(v) + shCopyBtn(p.article) : esc(v)}</dd>`).join("")}</dl>` +
    shMoneyCard(p) + shUnitEconomicsCard(p) + shTitleCard(p) + shTagsCard(p) + shPlacesCard(p) + shReviewsCard(p) + shDescCard(p) + shRichCard(p) + shPhotosCard(p) + shInfoCard(p) + `<ul>${shWhy(p).map((w) => `<li>${esc(w)}</li>`).join("")}</ul>`;
}
// «Название» в карточке (#607): главный запрос ниши MPStats и что добавить или
// убрать; ответ хранится по SKU, чтобы перерисовка таблицы его не стирала.
const shTitles = new Map(); // кабинет|SKU|название → { busy } | { v } | { err }: переименовали или другой кабинет — проверка заново (ревью #621)
const shTitleKey = (p) => `${(sh.v && sh.v.path) || ""}|${p.sku}|${p.name}`;
const shTitlePct = (x) => (x > 0 && x < 0.001 ? "меньше 0,1" : (Math.round(x * 1000) / 10).toString().replace(".", ",")) + " %";
function shTitleWhy(w, v) {
  const main = `«${v.main}»`;
  return {
    keep: `${shTitlePct(w.share)} спроса запросов ${main}`,
    main: `слово главного запроса ${main}, а в названии его нет`,
    often: `${shTitlePct(w.share)} спроса запросов ${main} — добавьте, если это про Ваш товар${/[a-z]/.test(w.word) ? " и это не чужой бренд: за чужой бренд в названии Ozon снимает карточку" : ""}`,
    rare: `в запросах ${main} почти не встречается: ${shTitlePct(w.share)} спроса`,
    brand: "бренд или продавец товара — оставить",
    "brand-niche": `${shTitlePct(w.share)} спроса запросов ${main}, но это бренд ниши в MPStats — за чужой бренд в названии Ozon снимает карточку`,
    attr: "цвет или пол — свойство товара, оставить, хоть его и редко ищут",
    own: `товар уже находят по запросу «${w.query}»${w.position ? `, позиция ${fmt(w.position)}` : ""} — оставить`,
  }[w.why] || "";
}
function shTitleCard(p) {
  if (!shOzon() || !/^\d+$/.test(p.sku || "")) return "";
  const t = shTitles.get(shTitleKey(p)), btn = `<button class="btn" type="button" data-sh-title="${esc(p.sku)}"${t && t.busy ? " disabled" : ""}${mkTip("Проверить название", "главный запрос ниши и слова названия — по запросам ниши в MPStats за 30 дней до вчера, бренды ниши не советуются; до четырех запросов тарифа, ниша хранится 10 минут — «Проверить еще раз» перечитывает")}>${t && t.busy ? "Читаю MPStats…" : t && t.v ? "Проверить еще раз" : "Проверить название"}</button>`;
  let body = "";
  if (t && t.err) body = `<div class="note">${esc(t.err)}</div>`;
  if (t && t.v) {
    const v = t.v, li = (w) => `<li><b>${esc(w.word)}</b> — ${esc(shTitleWhy(w, v))}</li>`;
    body = `<dl><dt${mkTip("Главный запрос", "запрос ниши, по которому чаще всего ищут и в выдаче больше всего товаров ниши: частота × товаров")}>Главный запрос</dt><dd>«${esc(v.main)}» · ${fmt(v.mainCount)} запросов за 30 дней, ${fmt(v.mainItems)} товаров ниши в выдаче</dd>` +
      `<dt${mkTip("Ниша", "ниша товара в MPStats, по его карточке")}>Ниша</dt><dd>${esc(v.niche)}</dd>` +
      `<dt${mkTip("Выводы по", "доли слов — по запросам со всеми словами главного")}>Выводы по</dt><dd>${fmt(v.related)} из ${fmt(v.total)} ${plural(v.total, "запроса", "запросов", "запросов")} ниши</dd></dl>` +
      (v.add.length ? `<div class="sh-title-h">Добавить</div><ul>${v.add.map(li).join("")}</ul>` : "") +
      (v.dropped.length ? `<div class="sh-title-h"${mkTip("Не советуем", `частые слова ниши, которые MPStats знает как бренды; учтено брендов ниши: ${fmt(v.nicheBrands)}`)}>Не советуем</div><ul>${v.dropped.map(li).join("")}</ul>` : "") +
      (v.remove.length ? `<div class="sh-title-h">Убрать</div><ul>${v.remove.map(li).join("")}</ul>` : "") +
      (!v.add.length && !v.remove.length ? `<div class="note">${v.dropped.length ? "Добавить нечего, кроме брендов ниши, а их советовать нельзя; убирать нечего." : "Добавить и убрать нечего: слова названия есть в запросах ниши."}</div>` : "") +
      `<div class="sh-title-h">Слова названия</div><ul>${v.words.filter((w) => w.why !== "rare").map(li).join("")}</ul>` + (v.note ? `<div class="note">${esc(v.note)}</div>` : "");
  }
  return `<h4 class="sh-money-h">Название</h4>${btn}${body}`;
}
// «Фото» в карточке (#608): свои фото и видео против лидеров ниши — правилом.
const shPhotos = new Map(); // кабинет|SKU → { busy } | { v } | { err }
const shPhotosKey = (p) => `${(sh.v && sh.v.path) || ""}|${p.sku}`;
const SH_PHOTO_ADV = {
  photos: (a) => `фото ${fmt(a.have)}, у лидеров ниши — ${String(a.their).replace(".", ",")} в середине: добавьте ракурсы, детали ткани, посадку на модели, размерную сетку`,
  video: (a) => `видео нет, а у ${Math.round(a.their * 100)} % лидеров есть: короткое видео на модели`,
  rich: () => "рич-контента нет: лидеры MPStats его не показывает, но он поднимает карточку — блоки с фото и преимуществами",
};
function shPhotosCard(p) {
  if (!shOzon() || !/^\d+$/.test(p.sku || "")) return "";
  const t = shPhotos.get(shPhotosKey(p)) || {}, btn = `<button class="btn" type="button" data-sh-photos="${esc(p.sku)}"${t.busy ? " disabled" : ""}${mkTip("Сравнить фото с лидерами", "свои фото и видео — из кабинета Ozon; лидеры ниши (топ по выручке среди товаров с отзывами) и их главные фото — из MPStats, до 8 запросов тарифа (карточка, товары ниши, фото 6 лидеров); ниша — в памяти 10 минут")}>${t.busy ? "Читаю Ozon и MPStats…" : t.v ? "Сравнить еще раз" : "Сравнить фото с лидерами"}</button>`;
  let body = t.err ? `<div class="note">${esc(t.err)}</div>` : "";
  if (t.v) {
    const v = t.v, img = (u, alt) => u ? `<img src="${esc(u)}" alt="${esc(alt)}" loading="lazy">` : `<span class="sh-ph-none">фото не загружено</span>`;
    body += `<div class="note">У карточки: фото ${fmt(v.ownCount)}, видео ${v.ownVideo ? "есть" : "нет"}, рич-контент ${v.ownRich ? "есть" : "нет"}.${v.leaders.length ? ` Лидеров ниши: ${fmt(v.leaders.length)}, фото у них в середине — ${String(v.median).replace(".", ",")}, с видео — ${Math.round(v.videoShare * 100)} %.` : " Лидеров с отзывами в нише MPStats не нашлось — сравнивать не с кем."}</div>` +
      (v.advice.length ? `<div class="sh-title-h">Что добавить</div><ul>${v.advice.map((a) => `<li>${esc((SH_PHOTO_ADV[a.kind] || (() => a.kind))(a))}</li>`).join("")}</ul>` : (v.leaders.length ? `<div class="note">По числу фото и видео карточка не хуже лидеров.</div>` : "")) +
      (v.own.length ? `<div class="sh-title-h">Ваши фото</div><div class="sh-ph-row">${v.own.map((u, i) => img(u, "фото " + (i + 1))).join("")}</div>` : "") +
      (v.leaders.length ? `<div class="sh-title-h">Лидеры ниши</div><div class="sh-ph-grid">${v.leaders.map((l) => `<div class="sh-ph-lead">${img(l.photo, l.name)}<div class="nm">${esc(l.name)}</div><div class="n">${shOzonSKU(l.sku)}</div><div class="n">${shRub(l.price)} · ★ ${String(l.rating).replace(".", ",")} · отзывов ${fmt(l.comments)}</div><div class="n">фото ${fmt(l.photos)}${l.video ? " · видео" : ""}</div></div>`).join("")}</div>` : "") +
      `<div class="note">Красоту и смысл фото окно не оценивает — только число, видео и рич-контент; сами фото лидеров — для сравнения глазами.</div>`;
  }
  return `<h4 class="sh-money-h">Фото</h4>${btn}${body}`;
}
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-sh-photos]");
  if (!b) return;
  hideTip();
  const p = sh.v && sh.v.products[sh.sel], sku = b.dataset.shPhotos;
  if (!p || p.sku !== sku) return;
  const key = shPhotosKey(p), fresh = !!(shPhotos.get(key) || {}).v;
  if (!native() || !native().MarketsPhotos) { shPhotos.set(key, { err: "Сравнение фото работает в окне приложения." }); return shCard(); }
  shPhotos.set(key, { busy: true }); shCard();
  try { shPhotos.set(key, { v: await native().MarketsPhotos(sh.v.path, sku, fresh) }); } catch (err) { shPhotos.set(key, { err: "Фото не сравнены: " + errText(err) }); }
  if (sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === sku) shCard();
});
// «Инфографика» в карточке (#609): ИИ Студия MPStats рисует по заданию и главному
// фото товара. Цены и баланс бесплатны; генерация платная — только кнопкой с ценой.
const shInfo = new Map(); // кабинет|SKU → { offer, offerBusy, model, prompt, draftBusy, genBusy, job, err }
const shInfoKey = (p) => `${(sh.v && sh.v.path) || ""}|${p.sku}`;
function shInfoCard(p) {
  if (!shOzon() || !/^\d+$/.test(p.sku || "")) return "";
  const t = shInfo.get(shInfoKey(p)) || {}, sku = esc(p.sku);
  let body = `<button class="btn" type="button" data-sh-info="offer" data-sku="${sku}"${t.offerBusy ? " disabled" : ""}${mkTip("Цены ИИ Студии", "баланс и цена картинки у трех моделей ИИ Студии MPStats; бесплатно, токены не тратятся")}>${t.offerBusy ? "Спрашиваю ИИ Студию…" : t.offer ? "Обновить цены" : "Показать цены ИИ Студии"}</button>`;
  if (t.err) body += `<div class="note">${esc(t.err)}</div>`;
  if (t.offer) {
    const o = t.offer, cur = o.models.find((m) => m.slug === t.model) || o.models.find((m) => !m.err) || o.models[0];
    body += `<div class="note">На балансе ИИ Студии: ${fmt(o.balance)} ${plural(o.balance, "токен", "токена", "токенов")}. Картинка — 3:4, как главное фото Ozon; товар берется с главного фото карточки.</div>` +
      `<div class="sh-info-models" role="radiogroup" aria-label="Модель ИИ Студии">${o.models.map((m) => `<label${m.err ? mkTip("Цена не узнана", m.err) : ""}><input type="radio" name="sh-info-m" data-sh-info-model="${esc(m.slug)}"${m === cur ? " checked" : ""}${m.err ? " disabled" : ""}> ${esc(m.name)} — ${m.err ? "цена не узнана" : `${fmt(m.cost)} ${plural(m.cost, "токен", "токена", "токенов")}`}</label>`).join("")}</div>` +
      `<div class="sh-title-h">Задание <button type="button" class="lnk" data-sh-info="draft" data-sku="${sku}"${t.draftBusy ? " disabled" : ""}${mkTip("Написать задание моделью окна", "пишет модель из «Чат и модель»: название, пол, цвет, описание карточки и главный запрос ниши уйдут ее провайдеру; расход — в «Статистике»")}>${t.draftBusy ? "модель пишет…" : "написать моделью окна"}</button></div>` +
      `<textarea class="sh-info-prompt" data-sh-info-prompt rows="5" placeholder="Что нарисовать: фон, 3–4 преимущества товара крупным текстом">${esc(t.prompt || "")}</textarea>`;
    const cost = cur && !cur.err ? cur.cost : 0, short = cost > o.balance, empty = !(t.prompt || "").trim(), running = t.job && !t.job.done;
    body += `<button class="btn mk-main" type="button" data-sh-info="gen" data-sku="${sku}"${t.genBusy || running || t.unsure || !cost || short || empty ? " disabled" : ""}${mkTip("Сгенерировать", `платно: ${fmt(cost)} ${plural(cost, "токен", "токена", "токенов")} спишется с баланса ИИ Студии MPStats; если цена изменится, окно остановится и покажет новую`)}>${t.genBusy ? "Запускаю…" : `Сгенерировать за ${fmt(cost)} ${plural(cost, "токен", "токена", "токенов")}`}</button>` +
      (t.repriced ? `<div class="note">С фото товара цена у этой модели выше — ${fmt(cost)} ${plural(cost, "токен", "токена", "токенов")}; токены не списаны, нажмите еще раз, если согласны.</div>` : "") +
      (t.unsure ? `<div class="note">Неизвестно, запущена ли генерация: ответ ИИ Студии не пришел. Не запускайте снова — проверьте историю ИИ Студии на сайте MPStats; кнопка оживет после «Обновить цены».</div>` : "") +
      (short ? `<div class="note">Токенов не хватает — пополните баланс ИИ Студии в MPStats.</div>` : empty ? `<div class="note">Сначала задание: напишите сами или попросите модель окна.</div>` : "");
  }
  return `<h4 class="sh-money-h">Инфографика</h4>${body}<div data-sh-info-job>${shInfoJob(t, sku)}</div>${shOwnCard(t, sku)}`;
}
// Своя модель изображений (#678): нарисовать моделью, которую человек подключил сам.
// Платно по его ключу; цена шлюза у каждой модели своя, окно ее заранее не знает,
// поэтому кнопка говорит об этом прямо, а итог вызова виден в «Статистике».
function shOwnCard(t, sku) {
  if (!shImg.asked && native()?.ImageSettings) loadImageSettings({ form: false }).then(refreshOwnImageCard);
  if (!shImg.on) return native()?.ImageSettings
    ? `<p class="note">Подключите шлюз и свой API-ключ для генерации.</p><button class="btn" type="button" data-sh-own="settings" data-sku="${sku}">Настроить свою модель</button>`
    : `<p class="note">Своя модель изображений настраивается в окне DVK.</p>`;
  const empty = !(t.ownPrompt ?? t.prompt ?? "").trim();
  const exportFormat = t.ownExportFormat ?? imageExportPreference.value;
  return `<div class="sh-title-h">Своя модель · ${esc(shImg.model)}</div>` +
    `<textarea class="sh-info-prompt" data-sh-own-prompt aria-label="Задание для своей модели" rows="4" placeholder="Что нарисовать: фон, 3–4 преимущества товара крупным текстом">${esc(t.ownPrompt ?? t.prompt ?? "")}</textarea>` +
    `<button class="btn mk-main" type="button" data-sh-own="gen" data-sku="${sku}"${t.ownBusy || empty ? " disabled" : ""}${mkTip("Нарисовать своей моделью", "платно: спишется по Вашему ключу, цену кадра назначает шлюз и окно ее заранее не знает; итог виден в «Статистике»; главное фото карточки уйдет модели как образец")}>${t.ownBusy ? "Рисую…" : "Нарисовать своей моделью"}</button>` +
    (t.ownErr ? `<div class="note">${esc(t.ownErr)}</div>` : "") +
    (t.own ? `<div class="sh-title-h">Готово · ${esc(t.own.model)}${t.own.cost ? ` · $${esc(t.own.cost)}` : ""}</div><div class="sh-ph-row sh-info-out"><figure><img src="${esc(t.own.data)}" alt="инфографика своей моделью" data-sh-own-image><figcaption class="note" role="status"></figcaption><label class="sh-image-format">Формат файла<select class="mk-sel" data-sh-own-export${t.ownExportFormat ? " data-export-override" : ""}><option value="original"${exportFormat === "original" ? " selected" : ""}>Оригинал</option><option value="ozon"${exportFormat === "ozon" ? " selected" : ""}>3:4 с белыми полями</option><option value="crop"${exportFormat === "crop" ? " selected" : ""}>3:4 без полей</option></select></label>
    <label class="sh-image-format" data-sh-position hidden><span></span><input type="range" min="0" max="100" value="${t.ownPosition ?? 50}" data-sh-crop data-tip="Сдвинуть кадр" data-tip-b="Подвиньте изображение, чтобы товар и текст не попали под обрезку."></label>
    <button class="btn" type="button" data-sh-own="save" data-sku="${sku}"${t.ownSaving ? " disabled" : ""}>Сохранить…</button></figure></div><div class="note">Перед загрузкой в Ozon проверьте текст на картинке: нейросеть могла исказить буквы.</div>` : "");
}
function shCropRect(w, h, position) {
  const unit = Math.min(w / 3, h / 4);
  const offset = Math.max(0, Math.min(100, position)) / 100;
  return [(w - 3 * unit) * offset, (h - 4 * unit) * offset, 3 * unit, 4 * unit];
}
function shOwnImageStatus(event) {
  const img = event.target;
  if (img instanceof HTMLImageElement && img.hasAttribute("data-sh-own-image")) shOwnPreview(img.closest("figure"));
}
function shOwnPreview(figure) {
  const img = figure.querySelector("[data-sh-own-image]"), note = img.nextElementSibling;
  const format = figure.querySelector("[data-sh-own-export]").value;
  const slider = figure.querySelector("[data-sh-crop]"), control = slider.closest("label");
  const { naturalWidth: w, naturalHeight: h } = img;
  const exact = w * 4 === h * 3;
  const crop = format === "crop" && !exact;
  control.hidden = !crop;
  img.classList.toggle("sh-crop-preview", crop);
  img.classList.toggle("sh-pad-preview", format === "ozon" && !exact);
  img.style.objectPosition = crop ? slider.value + "% " + slider.value + "%" : "";
  control.querySelector("span").textContent = w * 4 > h * 3 ? "Сдвиг кадра по горизонтали" : "Сдвиг кадра по вертикали";
  if (!w || !h) { note.textContent = "Размер файла не определен."; return; }
  const size = w + " × " + h + " px";
  if (exact) { note.textContent = size + " · Пропорция 3:4."; return; }
  if (format === "original") { note.textContent = size + " · Для Ozon выберите формат 3:4."; return; }
  const u = shOzonUnit(w, h, crop);
  note.textContent = size + " → " + 3 * u + " × " + 4 * u + " px. " +
    (crop ? "Края обрезаются. Проверьте товар и надписи." : "Весь кадр с белыми полями.");
}
function shOzonUnit(w, h, crop) {
  return Math.max(1, Math.min(800, crop ? Math.floor(Math.min(w / 3, h / 4)) : Math.ceil(Math.max(w / 3, h / 4))));
}
async function shOwnOzonFile(img, source, crop = false, position = 50) {
  await img.decode();
  const { naturalWidth: width, naturalHeight: height } = img;
  if (!width || !height) throw new Error("Не удалось определить размер изображения.");
  if (width * 4 === height * 3) return source;
  // ponytail: ограничиваем копию 2400×3200, чтобы PNG поместился в текущий диалог
  // сохранения. Для больших кадров нужен потоковый экспорт через desktop.
  const unit = shOzonUnit(width, height, crop);
  const canvas = document.createElement("canvas");
  canvas.width = 3 * unit;
  canvas.height = 4 * unit;
  const ctx = canvas.getContext("2d", { alpha: false });
  if (!ctx) throw new Error("Не удалось подготовить кадр 3:4.");
  if (crop) {
    ctx.drawImage(img, ...shCropRect(width, height, position), 0, 0, canvas.width, canvas.height);
    return canvas.toDataURL("image/png");
  }
  const scale = Math.min(1, canvas.width / width, canvas.height / height);
  const drawWidth = Math.max(1, Math.round(width * scale));
  const drawHeight = Math.max(1, Math.round(height * scale));
  ctx.fillStyle = "white";
  ctx.fillRect(0, 0, canvas.width, canvas.height);
  ctx.drawImage(img, Math.floor((canvas.width - drawWidth) / 2), Math.floor((canvas.height - drawHeight) / 2), drawWidth, drawHeight);
  return canvas.toDataURL("image/png");
}
$("#sh-card").addEventListener("load", shOwnImageStatus, true);
$("#sh-card").addEventListener("error", shOwnImageStatus, true);
$("#sh-card").addEventListener("change", ({ target }) => {
  if (!target.matches("[data-sh-own-export]")) return;
  const p = sh.v?.products?.[sh.sel];
  if (!p) return;
  const t = shInfo.get(shInfoKey(p));
  if (!t?.own) return;
  t.ownExportFormat = target.value;
  target.setAttribute("data-export-override", "");
  shOwnPreview(target.closest("figure"));
});
$("#sh-card").addEventListener("input", ({ target }) => {
  if (!target.matches("[data-sh-crop]")) return;
  const product = sh.v?.products?.[sh.sel];
  const info = product && shInfo.get(shInfoKey(product));
  if (info) info.ownPosition = target.valueAsNumber;
  shOwnPreview(target.closest("figure"));
});
document.addEventListener("input", (e) => {
  if (!e.target.matches("[data-sh-own-prompt]")) return;
  const p = sh.v && sh.v.products[sh.sel];
  if (!p) return;
  const key = shInfoKey(p);
  const t = shInfo.get(key) || {};
  shInfo.set(key, t);
  t.ownPrompt = e.target.value;
  const generate = $("#sh-card [data-sh-own=gen]");
  generate.disabled = !!t.ownBusy || !t.ownPrompt.trim();
});
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-sh-own]");
  if (!b) return;
  hideTip();
  const p = sh.v && sh.v.products[sh.sel], sku = b.dataset.sku;
  if (!p || p.sku !== sku) return;
  if (b.dataset.shOwn === "settings") {
    await openSettings("chat");
    if (panel.dataset.view === "chat" && settingsOpen()) {
      $("#img-model").open = true;
      $("#img-preset").focus();
    }
    return;
  }
  const key = shInfoKey(p);
  const t = shInfo.get(key) || {};
  shInfo.set(key, t);
  if (b.dataset.shOwn === "save") {
    if (t.ownSaving || !t.own) return;
    const preview = b.closest("figure");
    const format = preview.querySelector("[data-sh-own-export]").value;
    const position = preview.querySelector("[data-sh-crop]").valueAsNumber;
    const result = t.own;
    const restoreFocus = document.activeElement === b;
    t.ownSaving = true;
    b.disabled = true;
    try {
      const data = format === "original" ? result.data : await shOwnOzonFile(preview.querySelector("[data-sh-own-image]"), result.data, format === "crop", position);
      const path = await native().MarketsImageSave(data, sku);
      if (path) toast("Сохранено", " · " + path);
    } catch (err) {
      toast("Не сохранено", " · " + errText(err), null, "bad");
    } finally {
      t.ownSaving = false;
      const active = sh.v?.products?.[sh.sel];
      if (active && shInfoKey(active) === key) {
        const current = $("#sh-card [data-sh-own=save]");
        if (current) {
          current.disabled = false;
          if (restoreFocus && t.own === result && !current.closest("[hidden]") && document.activeElement === document.body) {
            current.focus({ preventScroll: true });
          }
        }
      }
    }
    return;
  }
  if (t.ownBusy) return;
  t.ownBusy = true; t.ownErr = ""; shCard();
  try {
    t.own = await native().MarketsImageGenerate(sh.v.path, sku, t.ownPrompt ?? t.prompt ?? "");
    delete t.ownExportFormat;
    delete t.ownPosition;
  } catch (err) { t.ownErr = "Не нарисовано: " + errText(err); }
  t.ownBusy = false;
  if (sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === sku) shCard();
});
// shInfoJob — ход и итог генерации; опрос перерисовывает только его, задание и выбор не трогает (ревью #629).
function shInfoJob(t, sku) {
  const j = t.job;
  let body = "";
  if (j) {
    if (!j.done) body += `<div class="note">${t.stale ? "ИИ Студия рисует дольше 5 минут" : "Рисую…"} статус: ${esc(j.status || "в очереди")}. Номер генерации ${esc(j.id)} — по нему результат найдется в ИИ Студии, если окно закрыть.</div>` +
      (t.stale ? `<button class="btn" type="button" data-sh-info="check" data-sku="${sku}">Проверить результат</button>` : "");
    else if (j.fail && j.fail !== j.status) body += `<div class="note">ИИ Студия не нарисовала: ${esc(j.fail)}.</div>`;
    else if (!j.images.length) body += `<div class="note">ИИ Студия закончила со статусом ${esc(j.status)} и без картинок.</div>`;
    else if (j.fail) body += `<div class="note">ИИ Студия не нарисовала: ${esc(j.fail)}.</div>`;
    else body += `<div class="sh-title-h">Готово</div><div class="sh-ph-row sh-info-out">${j.images.map((u, i) => `<figure><img src="${esc(u)}" alt="инфографика ${i + 1}"><button class="btn" type="button" data-sh-info="save" data-sku="${sku}" data-url="${esc(u)}">Сохранить…</button></figure>`).join("")}</div>` +
      `<div class="note">Перед загрузкой в Ozon проверьте текст на картинке: нейросеть могла исказить буквы.</div>`;
  }
  return body;
}
// shInfoPoll asks for the result every 5 s, up to 5 minutes; карточка перерисовывается, если она на экране.
async function shInfoPoll(key, sku, id) {
  for (let i = 0; i < 60; i++) {
    await new Promise((r) => setTimeout(r, 5000));
    const t = shInfo.get(key);
    if (!t || !t.job || t.job.id !== id) return;
    try { t.job = await native().MarketsInfographicResult(id); } catch (err) { t.job = { ...t.job, status: "не прочитан: " + errText(err) }; }
    shInfoJobPaint(t, sku);
    if (t.job.done) return;
  }
  const t = shInfo.get(key);
  if (t && t.job && t.job.id === id && !t.job.done) { t.stale = true; shInfoJobPaint(t, sku); }
}
function shInfoJobPaint(t, sku) {
  if (!(sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === sku)) return;
  if (t.job && t.job.done) return shCard(); // конец: кнопка «Сгенерировать» снова доступна — одна перерисовка
  const el = document.querySelector("[data-sh-info-job]");
  if (el) el.innerHTML = shInfoJob(t, sku);
}
document.addEventListener("input", (e) => {
  if (!e.target.matches("[data-sh-info-prompt]")) return;
  const p = sh.v && sh.v.products[sh.sel], t = p && shInfo.get(shInfoKey(p));
  if (!t) return;
  const was = !(t.prompt || "").trim();
  t.prompt = e.target.value;
  if (was !== !t.prompt.trim()) { const pos = e.target.selectionStart; shCard(); const ta = document.querySelector("[data-sh-info-prompt]"); if (ta) { ta.focus(); ta.setSelectionRange(pos, pos); } } // кнопка «Сгенерировать» оживает с первой буквы
});
document.addEventListener("change", (e) => {
  const r = e.target.closest("[data-sh-info-model]");
  const p = r && sh.v && sh.v.products[sh.sel], t = p && shInfo.get(shInfoKey(p));
  if (t) { t.model = r.dataset.shInfoModel; shCard(); }
});
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-sh-info]");
  if (!b) return;
  hideTip();
  const p = sh.v && sh.v.products[sh.sel], sku = b.dataset.sku;
  if (!p || p.sku !== sku) return;
  const key = shInfoKey(p), t = shInfo.get(key) || {};
  shInfo.set(key, t);
  if (!native() || !native().MarketsInfographicOffer) { t.err = "Инфографика работает в окне приложения."; return shCard(); }
  const act = b.dataset.shInfo;
  if (act === "save") {
    try { const path = await native().MarketsInfographicSave(b.dataset.url, sku); if (path) toast("Сохранено", " · " + path); } catch (err) { toast("Не сохранено", " · " + errText(err), null, "bad"); }
    return;
  }
  t.err = "";
  if (act === "check") {
    t.stale = false; shInfoJobPaint(t, sku);
    try { t.job = await native().MarketsInfographicResult(t.job.id); } catch (err) { t.err = "Результат не прочитан: " + errText(err); }
    if (!t.job.done) shInfoPoll(key, sku, t.job.id);
  } else if (act === "offer") {
    t.offerBusy = true; t.unsure = false; t.repriced = false; shCard();
    try { t.offer = await native().MarketsInfographicOffer(); } catch (err) { t.err = "Цены не получены: " + errText(err); }
    t.offerBusy = false;
  } else if (act === "draft") { // кнопка с явной подписью «моделью окна» — согласие отдать карточку провайдеру
    t.draftBusy = true; shCard();
    try { t.prompt = (await native().MarketsInfographicDraft(sh.v.path, sku, true)).text; } catch (err) { t.err = "Задание не написано: " + errText(err); }
    t.draftBusy = false;
  } else if (act === "gen") {
    const m = t.offer && (t.offer.models.find((x) => x.slug === t.model) || t.offer.models.find((x) => !x.err));
    if (!m || t.genBusy) return;
    t.genBusy = true; shCard();
    t.repriced = false;
    try {
      const j = await native().MarketsInfographicGenerate(sh.v.path, sku, m.slug, t.prompt || "", m.cost);
      if (j.repriced) { m.cost = j.repriced; t.repriced = true; } // цена с фото выше: токены не списаны, новая — на кнопке
      else { t.job = j; t.stale = false; shInfoPoll(key, sku, j.id); }
    } catch (err) {
      if (/могла состояться/.test(errText(err))) t.unsure = true; // не «не запущено»: повтор мог бы заплатить дважды (ревью #629)
      else t.err = "Не запущено, токены не списаны: " + errText(err);
    }
    t.genBusy = false;
  }
  if (sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === sku) shCard();
});
// «Описание» в карточке (#611): сверка с полом и цветом карточки и словами
// ниши — правилом; новое описание — моделью окна, только по кнопке.
const shDescs = new Map(); // кабинет|SKU → { busy, draftBusy, v, draft, err }
const shDescKey = (p) => `${(sh.v && sh.v.path) || ""}|${p.sku}`;
function shDescCard(p) {
  if (!shOzon() || !/^\d+$/.test(p.sku || "")) return "";
  const t = shDescs.get(shDescKey(p)) || {}, btn = `<button class="btn" type="button" data-sh-desc="${esc(p.sku)}"${t.busy || t.draftBusy ? " disabled" : ""}${mkTip("Проверить описание", "описание из кабинета Ozon против пола и цвета карточки и запросов ниши MPStats; без модели")}>${t.busy ? "Читаю Ozon и MPStats…" : t.v ? "Проверить еще раз" : "Проверить описание"}</button>`;
  let body = t.err ? `<div class="note">${esc(t.err)}</div>` : "";
  if (t.v) {
    const v = t.v, kind = { gender: "пол", color: "цвет" };
    body += (v.empty ? `<div class="note">У карточки нет описания.</div>` : `<div class="note">Описание — ${fmt(v.length)} знаков${v.main ? `; главный запрос ниши «${esc(v.main)}»` : ""}.</div>`) +
      (v.mismatch.length ? `<div class="sh-title-h">Не совпадает с товаром</div><ul>${v.mismatch.map((m) => `<li><b>${esc(m.found)}</b> — ${kind[m.kind] || m.kind} в описании, а у товара: ${esc(m.card)}</li>`).join("")}</ul>` : (v.empty ? "" : `<div class="note">С полом и цветом карточки описание не спорит.</div>`)) +
      (v.missing.length ? `<div class="sh-title-h">Нет в описании</div><ul>${v.missing.map((w) => `<li><b>${esc(w.word)}</b> — ${w.why === "main" ? `слово главного запроса «${esc(v.main)}»` : `${shTitlePct(w.share)} спроса запросов «${esc(v.main)}»`}</li>`).join("")}</ul>` : "") +
      (v.note ? `<div class="note">${esc(v.note)}</div>` : "") +
      `<button class="btn" type="button" data-sh-draft="${esc(p.sku)}"${t.draftBusy ? " disabled" : ""}${mkTip("Предложить новое описание", "пишет модель окна из «Чат и модель»: название, пол, цвет, текущее описание и слова ниши уйдут ее провайдеру; расход — в «Статистике»")}>${t.draftBusy ? "Модель пишет…" : t.draft ? "Предложить еще раз" : "Предложить новое — моделью окна"}</button>`;
    if (t.draft) body += `<div class="sh-title-h">Новое описание <button type="button" class="lnk" data-sh-copy="${esc(t.draft.text)}"${mkTip("Скопировать", "вставить в «Аннотацию» в кабинете Ozon; перед вставкой прочитайте — модель могла ошибиться")}>скопировать</button></div><div class="sh-desc-draft">${esc(t.draft.text)}</div><div class="note">Написала модель ${esc(t.draft.model)}: прочитайте перед вставкой.</div>`;
    if (t.draftErr) body += `<div class="note">${esc(t.draftErr)}</div>`;
  }
  return `<h4 class="sh-money-h">Описание</h4>${btn}${body}`;
}
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-sh-desc], [data-sh-draft]");
  if (!b) return;
  hideTip();
  const p = sh.v && sh.v.products[sh.sel], sku = b.dataset.shDesc || b.dataset.shDraft;
  if (!p || p.sku !== sku) return;
  const key = shDescKey(p), t = shDescs.get(key) || {};
  if (!native() || !native().MarketsDescription) { shDescs.set(key, { err: "Проверка описания работает в окне приложения." }); return shCard(); }
  if (b.dataset.shDraft) { // кнопка с явной подписью «моделью окна» — согласие отдать текст провайдеру
    shDescs.set(key, { ...t, draftBusy: true, draftErr: "" }); shCard();
    try { shDescs.set(key, { ...shDescs.get(key), draftBusy: false, draft: await native().MarketsDescriptionDraft(sh.v.path, sku, true) }); }
    catch (err) { shDescs.set(key, { ...shDescs.get(key), draftBusy: false, draftErr: "Описание не написано: " + errText(err) }); }
  } else {
    if (t.draftBusy) return; // пока модель пишет, проверка не стирает оплаченный черновик (ревью #626)
    shDescs.set(key, { busy: true, draft: t.draft }); shCard();
    try { shDescs.set(key, { v: await native().MarketsDescription(sh.v.path, sku, !!t.v), draft: t.draft }); } catch (err) { shDescs.set(key, { err: "Описание не проверено: " + errText(err), draft: t.draft }); }
  }
  if (sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === sku) shCard();
});
// «Хештеги» в карточке (#610): хештеги из кабинета Ozon против запросов ниши MPStats.
const shTags = new Map(); // кабинет|SKU → { busy } | { v } | { err }
const shTagsKey = (p) => `${(sh.v && sh.v.path) || ""}|${p.sku}`;
function shTagWhy(r) {
  return {
    ok: `${fmt(r.demand)} ${plural(r.demand, "запрос", "запроса", "запросов")} в месяц с этими словами`,
    own: `в запросах ниши нет, но товар уже находят по «${r.query}»${r.position ? `, позиция ${fmt(r.position)}` : ""} — оставить`,
    format: "не по правилам Ozon: начинается с #, только буквы и цифры, слова через _",
    long: "длиннее 30 символов — Ozon не примет",
    dup: "те же слова, что у хештега выше — дубль",
    brand: "бренд — Ozon просит хештеги без брендов",
    gender: "другой пол, чем у товара — не про товар",
    nodemand: "в запросах ниши нет — спроса нет",
    new: `${fmt(r.demand)} ${plural(r.demand, "запрос", "запроса", "запросов")} в месяц — частый запрос ниши; добавьте, если это про Ваш товар`,
  }[r.why] || "";
}
function shTagsCard(p) {
  if (!shOzon() || !/^\d+$/.test(p.sku || "")) return "";
  const t = shTags.get(shTagsKey(p)), btn = `<button class="btn" type="button" data-sh-tags="${esc(p.sku)}"${t && t.busy ? " disabled" : ""}${mkTip("Проверить хештеги", "хештеги карточки из кабинета Ozon против запросов ниши в MPStats; ниша — общая с «Названием» и хранится 10 минут; «Проверить еще раз» перечитывает")}>${t && t.busy ? "Читаю Ozon и MPStats…" : t && t.v ? "Проверить еще раз" : "Проверить хештеги"}</button>`;
  let body = "";
  if (t && t.err) body = `<div class="note">${esc(t.err)}</div>`;
  if (t && t.v) {
    const v = t.v, li = (r) => `<li><b>${esc(r.tag)}</b> — ${esc(shTagWhy(r))}</li>`, keep = v.tags.filter((r) => r.why === "ok" || r.why === "own");
    const copy = v.add.length ? `<button type="button" class="lnk" data-sh-copy="${esc(v.add.map((r) => r.tag).join(" "))}"${mkTip("Скопировать", "советы одной строкой через пробел — вставить в «#Хештеги» в кабинете")}>скопировать</button>` : "";
    body = `<div class="note">Главный запрос ниши «${esc(v.main)}»; хештегов ${fmt(v.tags.length)} из ${fmt(v.max)}. Ozon советует в хештегах тренд, стиль или тематику — без брендов.</div>` +
      (v.tooMany ? `<div class="note">Хештегов больше ${fmt(v.max)} — Ozon лишние не примет.</div>` : "") +
      (v.remove.length ? `<div class="sh-title-h">Убрать</div><ul>${v.remove.map(li).join("")}</ul>` : "") +
      (v.add.length ? `<div class="sh-title-h">Добавить ${copy}</div><ul>${v.add.map(li).join("")}</ul>` : "") +
      (keep.length ? `<div class="sh-title-h">Оставить</div><ul>${keep.map(li).join("")}</ul>` : "") +
      (!v.tags.length ? `<div class="note">У карточки нет хештегов.</div>` : "") + (v.note ? `<div class="note">${esc(v.note)}</div>` : "");
  }
  return `<h4 class="sh-money-h">Хештеги</h4>${btn}${body}`;
}
// «Место в выдаче» (#670): запросы, по которым товар находят в поиске Ozon, и
// место по каждому за 31 день из MPStats; без запросов — сравнение с прошлым.
const shPlaces = new Map(); // кабинет|SKU → { busy } | { v } | { err }
function shPlacesCard(p) {
  if (!shOzon() || !/^\d+$/.test(p.sku || "")) return "";
  const t = shPlaces.get(shTagsKey(p)), btn = `<button class="btn" type="button" data-sh-places="${esc(p.sku)}"${t && t.busy ? " disabled" : ""}${mkTip("Место в выдаче", "запросы, по которым товар в поиске Ozon, и место по каждому за 31 день — отчет keywords MPStats: 1 запрос тарифа, ноль, если «Название» или «Хештеги» уже читали; без запросов — еще 1 на сравнение с прошлым периодом")}>${t && t.busy ? "Читаю MPStats…" : t && t.v ? "Проверить еще раз" : "Место в выдаче"}</button>`;
  let body = "";
  if (t && t.err) body = `<div class="note">${esc(t.err)}</div>`;
  if (t && t.v) {
    const v = t.v, per = `${shDay(v.from)} – ${shDay(v.to)}`;
    const src = `<div class="note">${esc(v.source)} · ${v.calls ? `${fmt(v.calls)} ${plural(v.calls, "запрос", "запроса", "запросов")} тарифа` : "из памяти, без запросов тарифа"}</div>`;
    if (!v.rows.length) {
      const st = v.stats;
      body = `<div class="note">За ${per} товар не находят в поиске Ozon ни по одному запросу.${st && st.wordsBefore ? ` 30 днями раньше — по ${fmt(st.wordsBefore)} ${plural(st.wordsBefore, "запросу", "запросам", "запросам")}${st.avgBefore ? `, среднее место ${fmt(st.avgBefore)}` : ""}.` : ""}</div>` + (v.note ? `<div class="note">${esc(v.note)}</div>` : "") + src;
    } else {
      const row = (r) => `<tr><td>${esc(r.query)}</td><td class="n">${fmt(r.count)}</td><td class="n">${r.avg ? fmt(r.avg) : "—"}</td><td class="n">${r.last ? `${fmt(r.last)}${r.lastDay ? ` <span class="muted">${esc(shDay(r.lastDay))}</span>` : ""}` : "—"}</td><td class="n">${fmt(r.seen)} из ${fmt(r.days)}</td></tr>`;
      body = `<div class="note">За ${per}: ${fmt(v.total)} ${plural(v.total, "запрос", "запроса", "запросов")}, по которым товар в выдаче${v.total > v.rows.length ? `; показаны ${fmt(v.rows.length)} самых частых` : ""}. Место — номер в выдаче, меньше — выше.</div>` +
        `<div style="overflow-x:auto"><table class="st-table"><thead><tr><th>Запрос</th><th class="n">Запросов</th><th class="n">Среднее место</th><th class="n">Последнее</th><th class="n">Дней в выдаче</th></tr></thead><tbody>${v.rows.map(row).join("")}</tbody></table></div>` + src;
    }
  }
  return `<h4 class="sh-money-h">Место в выдаче</h4>${btn}${body}`;
}
// «Отзывы» (#612): сколько отзывов, с текстом, за какой период и оценки — без
// модели; «хвалят / жалуются» — моделью окна по кнопке с ее именем (согласие),
// при «Чату: разрешить» у MPStats. Число у вывода — сколько отзывов его назвали.
const shReviews = new Map(); // кабинет|SKU → { busy, v, err, fBusy, f, fErr }
function shReviewsCard(p) {
  if (!shOzon() || !/^\d+$/.test(p.sku || "")) return "";
  const t = shReviews.get(shTagsKey(p)) || {}, btn = `<button class="btn" type="button" data-sh-reviews="${esc(p.sku)}"${t.busy ? " disabled" : ""}${mkTip("Отзывы", "отзывы о товаре — отчет comments MPStats: 1 запрос тарифа, второй раз за 10 минут — из памяти")}>${t.busy ? "Читаю MPStats…" : t.v ? "Прочитать еще раз" : "Прочитать отзывы"}</button>`;
  let body = "";
  const v = t.v;
  if (v && !v.total) body = `<div class="note">У товара нет отзывов в MPStats.</div>`;
  if (v && v.total) {
    const stars = v.ratings.map((n, i) => `${i + 1}★ ${fmt(n)}`).reverse().join(" · ");
    body = `<div class="note">${fmt(v.total)} ${plural(v.total, "отзыв", "отзыва", "отзывов")} за ${esc(shDate(v.from))} – ${esc(shDate(v.to))}, с текстом ${fmt(v.withText)}; средняя оценка ${String(v.avg).replace(".", ",")}. ${stars}</div>` +
      `<div class="note">${esc(v.source)} · ${v.calls ? `${fmt(v.calls)} ${plural(v.calls, "запрос", "запроса", "запросов")} тарифа` : "из памяти, без запросов тарифа"}</div>`;
    if (v.withText) body += `<button class="btn" type="button" data-sh-findings="${esc(p.sku)}"${t.fBusy ? " disabled" : ""}${mkTip("Хвалят и жалуются", `пишет модель окна из «Чат и модель»: тексты ${fmt(Math.min(v.withText, 150))} последних отзывов уйдут ее провайдеру; нужно «Чату: разрешить» у MPStats; расход — в «Статистике»`)}>${t.fBusy ? "Модель читает…" : t.f ? "Выводы еще раз" : "Хвалят и жалуются — моделью окна"}</button>`;
    if (t.fErr) body += `<div class="note">${esc(t.fErr)}</div>`;
    if (t.f) {
      const li = (r) => `<li>${esc(r.text)} — ${fmt(r.count)} ${plural(r.count, "отзыв", "отзыва", "отзывов")}</li>`;
      body += (t.f.praise.length ? `<div class="sh-title-h">Хвалят</div><ul>${t.f.praise.map(li).join("")}</ul>` : "") +
        (t.f.complaints.length ? `<div class="sh-title-h">Жалуются</div><ul>${t.f.complaints.map(li).join("")}</ul>` : "") +
        (!t.f.praise.length && !t.f.complaints.length ? `<div class="note">Модель не нашла в текстах ни похвал, ни жалоб.</div>` : "") +
        `<div class="note">По ${fmt(t.f.used)} ${plural(t.f.used, "отзыву", "отзывам", "отзывам")} с текстом из ${fmt(t.f.total)}; выводы написала модель ${esc(t.f.model)}, число — сколько отзывов это сказали.${t.f.calls ? ` Память отзывов истекла — прочитаны заново: ${fmt(t.f.calls)} ${plural(t.f.calls, "запрос", "запроса", "запросов")} тарифа MPStats.` : ""}</div>`;
    }
  }
  if (t.err) body = `<div class="note">${esc(t.err)}</div>` + body;
  return `<h4 class="sh-money-h">Отзывы</h4>${btn}${body}`;
}
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-sh-reviews], [data-sh-findings]");
  if (!b) return;
  hideTip();
  const p = sh.v && sh.v.products[sh.sel], sku = b.dataset.shReviews || b.dataset.shFindings;
  if (!p || p.sku !== sku) return;
  const key = shTagsKey(p), t = shReviews.get(key) || {};
  if (!native() || !native().MarketsReviews) { shReviews.set(key, { err: "Отзывы читаются в окне приложения." }); return shCard(); }
  if (b.dataset.shFindings) { // кнопка с подписью «моделью окна» — согласие отдать тексты провайдеру
    if (t.fBusy) return;
    shReviews.set(key, { ...t, fBusy: true, fErr: "" }); shCard();
    try { shReviews.set(key, { ...shReviews.get(key), fBusy: false, f: await native().MarketsReviewFindings(sku, true) }); }
    catch (err) { shReviews.set(key, { ...shReviews.get(key), fBusy: false, fErr: "Выводы не сделаны: " + errText(err) }); }
  } else {
    if (t.fBusy) return; // пока модель читает, перечитывание не стирает оплаченные выводы
    const fresh = !!t.v;
    // Перечитывание не стирает оплаченные выводы и прежнюю сводку при сбое (ревью #674).
    shReviews.set(key, { ...t, busy: true, err: "" }); shCard();
    try { shReviews.set(key, { ...shReviews.get(key), busy: false, v: await native().MarketsReviews(sku, fresh) }); }
    catch (err) { shReviews.set(key, { ...shReviews.get(key), busy: false, err: "Отзывы не прочитаны: " + errText(err) }); }
  }
  if (sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === sku) shCard();
});
// «Рич-контент» (#671): варианты моделью окна по названию, описанию и выводам
// из отзывов (если сделаны); фото — карточки. JSON — в форме, которую Ozon
// принимает в «Rich-контент JSON»: сохранить файлом или скопировать.
const shRich = new Map(); // кабинет|SKU → { busy, v, err }
function shRichCard(p) {
  if (!shOzon() || !/^\d+$/.test(p.sku || "")) return "";
  const key = shTagsKey(p), t = shRich.get(key) || {}, f = (shReviews.get(key) || {}).f;
  const btn = `<button class="btn" type="button" data-sh-rich="${esc(p.sku)}"${t.busy ? " disabled" : ""}${mkTip("Рич-контент", `пишет модель окна из «Чат и модель»: название, описание карточки${f ? " и выводы из отзывов" : ""} уйдут ее провайдеру; фото — карточки; расход — в «Статистике»`)}>${t.busy ? "Модель пишет…" : t.v ? "Варианты еще раз" : "Варианты рич-контента — моделью окна"}</button>`;
  let body = t.err ? `<div class="note">${esc(t.err)}</div>` : "";
  if (t.v) {
    body += t.v.variants.map((v, i) => `<div class="sh-title-h">${esc(v.name || "Вариант " + (i + 1))} ` +
      `<button type="button" class="lnk" data-sh-rich-save="${i}"${mkTip("Сохранить JSON", "файл для «Rich-контент JSON» в кабинете Ozon")}>сохранить</button> ` +
      `<button type="button" class="lnk" data-sh-rich-copy="${i}"${mkTip("Скопировать JSON", "вставить в «Rich-контент JSON» в кабинете Ozon")}>скопировать</button></div>` +
      `<ul>${v.blocks.map((b) => `<li><b>${esc(b.title)}</b>${b.text ? " — " + esc(b.text) : ""} <span class="muted">· фото ${fmt(b.photo)}</span></li>`).join("")}</ul>` +
      (v.photosFixed ? `<div class="note">Модель назвала фото, которого у карточки нет, — окно поставило незанятое.</div>` : "")).join("") +
      `<div class="note">Написала модель ${esc(t.v.model)}: прочитайте тексты перед вставкой. Фото — карточки, по одному на блок.</div>`;
  }
  return `<h4 class="sh-money-h">Рич-контент</h4>${btn}${body}`;
}
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-sh-rich], [data-sh-rich-save], [data-sh-rich-copy]");
  if (!b) return;
  hideTip();
  const p = sh.v && sh.v.products[sh.sel];
  if (!p) return;
  const key = shTagsKey(p), t = shRich.get(key) || {};
  if (!native() || !native().MarketsRich) { shRich.set(key, { err: "Рич-контент предлагается в окне приложения." }); return shCard(); }
  if (b.dataset.shRichCopy !== undefined) { // по номеру: JSON не лежит в атрибуте и не показывается в подсказке (ревью #676)
    const v = t.v && t.v.variants[+b.dataset.shRichCopy];
    if (!v) return;
    try { await navigator.clipboard.writeText(v.json); toast("Скопировано", ` · «${v.name || "вариант"}» — вставьте в «Rich-контент JSON» в кабинете`); }
    catch { toast("Не скопировано", " · буфер обмена недоступен — сохраните вариант файлом", null, "bad"); }
    return;
  }
  if (b.dataset.shRichSave !== undefined) {
    const v = t.v && t.v.variants[+b.dataset.shRichSave];
    if (!v) return;
    try { const path = await native().MarketsRichSave(p.sku, v.name || "", v.json); if (path) toast("Сохранено", " · " + path); }
    catch (err) { toast("Не сохранено", " · " + errText(err), null, "bad"); }
    return;
  }
  if (b.dataset.shRich !== p.sku || t.busy) return;
  const f = (shReviews.get(key) || {}).f; // выводы из отзывов, если уже сделаны (#612)
  shRich.set(key, { ...t, busy: true, err: "" }); shCard();
  try { shRich.set(key, { busy: false, v: await native().MarketsRich(sh.v.path, p.sku, f ? f.praise.map((x) => x.text) : [], f ? f.complaints.map((x) => x.text) : [], true) }); }
  catch (err) { shRich.set(key, { ...shRich.get(key), busy: false, err: "Варианты не написаны: " + errText(err) }); }
  if (sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === p.sku) shCard();
});
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-sh-places]");
  if (!b) return;
  hideTip();
  const p = sh.v && sh.v.products[sh.sel], sku = b.dataset.shPlaces;
  if (!p || p.sku !== sku) return;
  const key = shTagsKey(p);
  if (!native() || !native().MarketsPlaces) { shPlaces.set(key, { err: "Место в выдаче смотрится в окне приложения." }); return shCard(); }
  const fresh = !!(shPlaces.get(key) || {}).v; // «Проверить еще раз» — мимо памяти
  shPlaces.set(key, { busy: true }); shCard();
  try { shPlaces.set(key, { v: await native().MarketsPlaces(sku, fresh) }); } catch (err) { shPlaces.set(key, { err: "Место в выдаче не прочитано: " + errText(err) }); }
  if (sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === sku) shCard();
});
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-sh-tags]");
  if (!b) return;
  hideTip();
  const p = sh.v && sh.v.products[sh.sel], sku = b.dataset.shTags;
  if (!p || p.sku !== sku) return;
  const key = shTagsKey(p);
  if (!native() || !native().MarketsHashtags) { shTags.set(key, { err: "Проверка хештегов работает в окне приложения." }); return shCard(); }
  const fresh = !!(shTags.get(key) || {}).v; // «Проверить еще раз» — мимо памяти
  shTags.set(key, { busy: true }); shCard();
  try { shTags.set(key, { v: await native().MarketsHashtags(sh.v.path, sku, fresh) }); } catch (err) { shTags.set(key, { err: "Хештеги не проверены: " + errText(err) }); }
  if (sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === sku) shCard();
});
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-sh-title]");
  if (!b) return;
  hideTip();
  const p = sh.v && sh.v.products[sh.sel], sku = b.dataset.shTitle;
  if (!p || p.sku !== sku) return;
  const key = shTitleKey(p);
  if (!native() || !native().MarketsTitle) { shTitles.set(key, { err: "Проверка названия работает в окне приложения." }); return shCard(); }
  const fresh = !!(shTitles.get(key) || {}).v; // «Проверить еще раз» — мимо памяти
  shTitles.set(key, { busy: true }); shCard();
  try { shTitles.set(key, { v: await native().MarketsTitle(sku, p.name, fresh) }); } catch (err) { shTitles.set(key, { err: "Название не проверено: " + errText(err) }); }
  if (sh.v && sh.v.products[sh.sel] && sh.v.products[sh.sel].sku === sku) shCard(); // товар сменили, пока читали — ответ дождется его
});
// Деньги товара в карточке (#580): строки начислений и себестоимость — поле, по артикулу.
function shMoneyRows(p, m) {
  const line = (k, v, t) => `<dt${mkTip(k, t)}>${k}</dt><dd>${esc(v)}</dd>`;
  return m && (m.units || m.total) ? line("Продано", `${fmt(m.units)} шт за вычетом возвратов`, "по начислениям Ozon за период") +
    line("Продажи", shRub(m.sales), "по цене продавца, с баллами за скидки") + line("Вознаграждение", shRub(m.commission), "комиссия Ozon") +
    line("Доставка", shRub(m.delivery), "логистика и обратная логистика") + line("Услуги", shRub(m.partners + m.other), "партнеры, эквайринг, упаковка, прочее") +
    line("На счет", shRub(m.total), "до рекламы: ее Ozon начисляет на магазин") + (m.hasCost ? line("Себестоимость", `${shRub(m.cost)} (${shRub(m.unitCost)} × ${fmt(m.units)})`, "себестоимость проданного") +
    line("Прибыль", shRub(p.profit ?? m.total - m.cost), "на счет минус себестоимость; до рекламы и налогов") : "")
    : line("Деньги", sh.v.economy && sh.v.economy.err ? "начисления не загрузились — причина в «Деньгах магазина»" : "начислений по товару за период нет", "");
}
function shMoneyCard(p) {
  if (!shOzon()) return "";
  const m = p.money;
  const cost = m?.hasCost ? String(m.unitCost).replace(".", ",") : "";
  return `<h4 class="sh-money-h">Деньги товара</h4><dl data-sh-money>${shMoneyRows(p, m)}</dl>` + (p.article
    ? `<label class="sh-cost"${mkTip("Себестоимость штуки", "по артикулу продавца; хранится на этом Mac, у каждого кабинета своя; пусто — убрать")}>Себестоимость штуки <input data-sh-cost="${esc(p.article)}" inputmode="decimal" value="${esc(cost)}" placeholder="—"> ₽</label>`
    : `<div class="note">у товара нет артикула — себестоимость не задать</div>`) + shPriceCalc(p);
}
// Калькулятор цены (отзыв владельца 16.11): «если цена такая — сколько со
// штуки». Только расчет: в Ozon ничего не уходит, ключ остается для чтения.
// Комиссия — та же доля от продаж, доставка и услуги — те же рубли за штуку,
// что в начислениях периода; спрос при другой цене не считается.
const shPrices = new Map(); // sku → набранная цена: живет, пока открыто окно
function shUnitMoney(m, price) {
  if (!(m && m.units > 0 && m.sales > 0 && price > 0)) return null;
  const share = m.commission / m.sales; // отрицательная: Ozon удерживает
  const fixed = (m.delivery + m.partners + m.other) / m.units;
  const toAccount = price * (1 + share) + fixed;
  return { toAccount, profit: m.hasCost ? toAccount - m.unitCost : null };
}
function shPriceCalc(p) {
  const m = p.money;
  if (!(m && m.units > 0 && m.sales > 0)) return "";
  const now = { toAccount: m.total / m.units, profit: m.hasCost ? m.total / m.units - m.unitCost : null };
  const raw = shPrices.get(p.sku) || "", calc = shUnitMoney(m, parseFloat(raw.replace(",", ".").replace(/\s/g, "")));
  const pair = (u) => `на счет ${shRub(u.toAccount)}${u.profit === null ? "" : ` · прибыль ${shRub(u.profit)}`}`;
  return `<label class="sh-cost"${mkTip("Если цена", "только расчет, в Ozon ничего не меняется: комиссия — та же доля от продаж, доставка и услуги — те же рубли за штуку, что за период; спрос при другой цене не учитывается")}>Если цена <input data-sh-price="${esc(p.sku)}" inputmode="decimal" value="${esc(raw)}" placeholder="${esc(String(Math.round(m.sales / m.units)))}"> ₽</label>` +
    `<div class="note" id="sh-price-out">со штуки сейчас: ${pair(now)}${calc ? `<br>при этой цене: ${pair(calc)}` : ""}${m.hasCost ? "" : " · задайте себестоимость — посчитаю прибыль"}</div>`;
}
$("#mk-shop").addEventListener("input", (e) => {
  const inp = e.target.closest("[data-sh-price]");
  if (!inp || !sh.v) return;
  shPrices.set(inp.dataset.shPrice, inp.value);
  const p = sh.v.products.find((x) => x.sku === inp.dataset.shPrice);
  if (p) shPaintPriceResult(p);
});
function shPaintPriceResult(p) {
  const out = $("#sh-price-out");
  if (out) out.outerHTML = shPriceCalc(p).replace(/^[\s\S]*?(<div class="note" id="sh-price-out">)/, "$1");
}
// ponytail: один сценарий на карточку до закрытия окна. Для сравнения нескольких
// сценариев понадобятся именованные черновики и сохранение отдельно от себестоимости.
const shUnitScenarios = new Map();
const shUnitFields = [
  ["price", "Цена продажи", "₽", true], ["cost", "Себестоимость", "₽", true],
  ["commission", "Комиссия", "%"], ["acquiring", "Эквайринг", "%"],
  ["logistics", "Логистика", "₽"], ["lastMile", "Последняя миля отдельно", "₽"],
  ["storage", "Хранение", "₽"], ["returns", "Резерв на возвраты", "₽"],
  ["advertising", "Реклама (ДРР)", "%"], ["tax", "Налог", "%"],
];
const shUnitDecimal = (value) => String(value).replace(".", ",");
const shUnitDefault = (value) => Number.isFinite(value) ? shUnitDecimal(Number(value.toFixed(2))) : "";
const shUnitActual = (fields) => Object.fromEntries(Object.entries(fields || {}).map(([name, value]) => [name, shUnitDefault(value)]));
// ponytail: explicitly transfer one loaded CPC campaign at a time. Cabinet-wide
// advertising needs a seller-to-advertising link and reports covering all campaigns.
function shUnitCPC(p, report) {
  if (report?.model !== "CPC" || report.from !== sh.v.from || report.to !== sh.v.to || !(p.money?.sales > 0)) return "";
  const matches = report.rows?.filter(r => r.sku === p.sku) || [];
  if (matches.length > 1) return null;
  const [row] = matches;
  if (!row?.spend?.trim()) return "";
  const ratio = Number(row.spend) / p.money.sales * 100;
  return ratio >= 0 && ratio <= 100 ? shUnitDefault(ratio) : "";
}
function shUnitAdsSource(report) {
  const account = $("#ads-cab").selectedOptions[0];
  const campaign = [...$("#ads-campaign").options].find(option => option.value === report.campaign);
  const accountSource = account ? `Кабинет «${account.textContent}» (${account.value}) · ` : "";
  const campaignSource = campaign?.textContent && campaign.textContent !== report.campaign ? ` «${campaign.textContent}»` : "";
  return `${accountSource}Кампания${campaignSource} (#${report.campaign})`;
}

function shUnitResult(result) {
  if (!result) return "";
  const roi = result.roi ? `${shUnitDecimal(result.roi)} %` : `— (${result.roiUnavailable || "нет данных"})`;
  const breakEven = result.breakEven ? `${shUnitDecimal(result.breakEven)} ₽` : `— (${result.breakEvenReason || "нет данных"})`;
  return [
    `Прибыль на штуку: ${shUnitDecimal(result.profit)} ₽`,
    `Маржа: ${shUnitDecimal(result.margin)} %`,
    `ROI: ${roi}`,
    `Цена безубыточности: ${breakEven}`,
  ].join("\n");
}

function shRememberUnitOpen() {
  const form = $("#sh-card form[data-sh-unit]");
  if (!form) return;
  const state = shUnitScenarios.get(form.dataset.shUnit);
  state.open = form.parentElement.open;
  const check = form.parentElement.querySelector("form[data-sh-check]");
  if (check) {
    state.checkOpen = check.parentElement.open;
    state.checkDraft = Object.fromEntries(new FormData(check));
  }
}

function shUnitProduct(p) {
  return { sku: String(p.sku ?? ""), name: p.name || "", article: p.article || "",
    period: sh.v.period || "", from: sh.v.from || "", to: sh.v.to || "" };
}

function shUnitPeriodBlocked() {
  return sh.loading || !!sh.periodState;
}

function shUnitCurrentAnswer(state, fields, product, sources, { ignoreAdvertising = false } = {}) {
  if (shUnitPeriodBlocked()) return null;
  const answer = state.answer;
  if (!answer) return null;
  return Object.keys(product).every((name) => product[name] === answer.product[name]) &&
    shUnitFields.every(([name]) => (ignoreAdvertising && name === "advertising") ||
      (answer.fields[name] === (fields[name] ?? "") && answer.sources[name] === sources[name]))
    ? answer : null;
}

function shUnitCanExport(state, answer) {
  return !!(native()?.MarketsUnitEconomicsExcel && answer?.calculated && answer.product.sku.trim() && !state.exporting);
}

function shUnitFormAnswer(form, p, state, options) {
  const { sources } = shUnitValues(p, state, shUnitCPC(p, adsReport));
  return shUnitCurrentAnswer(state, Object.fromEntries(new FormData(form)), shUnitProduct(p), sources, options);
}

function shUnitPaintAnswer(form, p, state) {
  const answer = shUnitFormAnswer(form, p, state);
  form.setAttribute("aria-busy", String(sh.loading || sh.periodState === "waiting" || !!state.pending));
  form.querySelector('button[type="submit"]').disabled = shUnitPeriodBlocked() || !!state.pending || shUnitReserveBlocked(state);
  form.querySelector("[data-sh-unit-output]").textContent = answer?.text || "";
  form.querySelector("[data-sh-unit-excel]").disabled = !shUnitCanExport(state, answer);
}

async function shUnitExport(form, p, state) {
  const answer = shUnitFormAnswer(form, p, state);
  if (!shUnitCanExport(state, answer)) return;
  state.exporting = true;
  form.querySelector("[data-sh-unit-excel]").disabled = true;
  try {
    const path = await native().MarketsUnitEconomicsExcel({
      product: answer.product, fields: answer.fields, sources: answer.sources,
    });
    if (path) toast("Сохранено", " · " + path);
  } catch (err) {
    toast("Excel не сохранен", " · " + errText(err), null, "bad");
  } finally {
    state.exporting = false;
    const current = $("#sh-card form[data-sh-unit]");
    if (current?.dataset.shUnit === form.dataset.shUnit) shUnitPaintAnswer(current, sh.v.products[sh.sel], state);
  }
}

function shUnitReserveBlocked(state) {
  return !Object.hasOwn(state.overrides, "returns") && (state.reserve?.pending || state.reserve?.failed);
}

function shUnitReturnReserve(state, logistics) {
  if (state.reserve?.logistics !== logistics) {
    const calculate = native()?.MarketsUnitReturnReserve;
    const request = { logistics, value: "", pending: !!logistics && !!calculate };
    state.reserve = request;
    if (request.pending) {
      const settle = (value, failed) => {
        if (state.reserve !== request) return;
        Object.assign(request, { value, pending: false, failed });
        const form = $("#sh-card form[data-sh-unit]");
        if (form && shUnitScenarios.get(form.dataset.shUnit) === state && !Object.hasOwn(state.overrides, "returns")) {
          shUnitRefreshFields(form, sh.v.products[sh.sel], state, "logistics");
        }
      };
      Promise.resolve().then(() => calculate(logistics)).then(
        value => settle(shUnitDecimal(value ?? ""), false),
        () => settle("", true),
      );
    }
  }
  return state.reserve.value;
}

const shUnitSavedCost = (p) => p.money?.hasCost ? shUnitDefault(p.money.unitCost) : "";
function shUnitOfferCost(state, p) {
  if (sh.v.source !== "ozon" || shUnitSavedCost(p) || state.costCleared || Object.hasOwn(state.overrides, "cost")) return "";
  return state.sellerCost || "";
}
const shUnitCostDraft = (state, p) => state.overrides.cost?.trim() || shUnitOfferCost(state, p);

function shUnitUpdateCostSave(form, state) {
  const button = form.querySelector("[data-sh-unit-save-cost]");
  if (!button) return;
  const draft = shUnitCostDraft(state, sh.v.products[sh.sel]);
  button.disabled = !!state.costSaving || !draft || form.elements.cost.value.trim() !== draft;
}

function shUnitSellerPriceSource(state) {
  if (Object.hasOwn(state.overrides, "price")) return "Вручную";
  if (!state.sellerPrice) return "Нет данных";
  return state.sellerPriceFailed ? "Последняя полученная цена · Ozon Seller" : "Цены на товары · Ozon Seller";
}

function shUnitValues(p, state, cpc) {
  const { returns: actualReturns, ...actual } = shUnitActual(p.unitExpenses);
  const selectedAds = cpc && state.adsSelection?.revision === adsReportRevision ? state.adsSelection : null;
  const fields = {
    ...actual,
    ...(selectedAds ? { advertising: cpc } : {}),
    price: sh.v.source === "ozon" ? state.sellerPrice ?? "" : p.avgPrice > 0 ? shUnitDefault(p.avgPrice) : "",
    cost: shUnitSavedCost(p) || shUnitOfferCost(state, p),
    ...state.overrides,
  };
  if (!Object.hasOwn(state.overrides, "returns")) fields.returns = shUnitReturnReserve(state, fields.logistics ?? "");
  const sources = {};
  for (const [name] of shUnitFields) {
    if (name === "cost" && state.sheetCost && state.sheetCost === state.overrides.cost) sources[name] = "Выгрузка Ozon · не сохранено";
    else if (Object.hasOwn(state.overrides, name)) sources[name] = "Вручную";
    else if (name === "returns") sources[name] = fields.returns ? "50% от логистики"
      : state.reserve?.pending ? "Рассчитываю резерв…" : state.reserve?.failed ? "Введите резерв вручную" : "Укажите логистику";
    else if (name === "tax") sources[name] = "Вручную";
    else if (name === "price" && sh.v.source === "ozon") sources[name] = shUnitSellerPriceSource(state);
    else if (name === "cost" && shUnitOfferCost(state, p)) sources[name] = "Ozon Seller · за штуку · не сохранено";
    else if (name === "cost" && !fields[name]) sources[name] = sh.v.source === "ozon" && p.article
      ? "Введите себестоимость и сохраните её в DVK" : "Введите себестоимость вручную";
    else if (!fields[name]) sources[name] = "Нет данных";
    else if (name === "price") sources[name] = "Средняя цена заказов за период";
    else if (name === "cost") sources[name] = "Локальная себестоимость DVK";
    else if (name === "advertising" && selectedAds) sources[name] = selectedAds.source;
    else sources[name] = "Начисления Ozon за период";
  }
  return { fields, sources, actualReturns };
}

function shUnitSiteNote(state, value) {
  const origin = state.realizationPrice ? "Цена реализации Ozon без обработки заказа в ПВЗ." : "Выгрузка Ozon.";
  const source = state.sheetPrice && state.sheetPrice === value
    ? origin + " Импорт " + state.sheetImportedAt + ". Дата цены и скидка по карте неизвестны."
    : value?.trim() ? "Введено вручную." : "Цена покупателя неизвестна.";
  return source + " Для сравнения с витриной. В расчёт не входит.";
}

// Observations are local to the cabinet, SKU and article. The calculator
// has its own form, so these prices never enter FormData for unit economics.
function shStorefrontAmount(raw) {
  const text = raw.trim().replace(/\s*₽$/, "");
  if (!/^(?:\d+|\d{1,3}(?:[ \u00a0\u202f]\d{3})+)(?:[.,]\d{1,2})?$/.test(text)) return null;
  const [whole, fraction = ""] = text.replace(/\s/g, "").split(/[.,]/);
  const cents = Number(whole) * 100 + Number(fraction.padEnd(2, "0"));
  return Number.isSafeInteger(cents) && cents > 0 && cents < 1e14 ? cents : null;
}

function shStorefrontSummary(item) {
  if (!item || typeof item.region !== "string" || !item.region.trim() || !Number.isSafeInteger(item.time) ||
      ![item.withCard, item.withoutCard].every(n => Number.isSafeInteger(n) && n > 0 && n < 1e14)) return "";
  const money = cents => (cents / 100).toLocaleString("ru-RU", {minimumFractionDigits: 2, maximumFractionDigits: 2}) + " ₽";
  const delta = item.withoutCard - item.withCard;
  const difference = delta === 0 ? "Цены совпадают" : "С картой " + (delta > 0 ? "дешевле на " : "дороже на ") + money(Math.abs(delta));
  const date = new Date(item.time).toLocaleString("ru-RU");
  return item.region + " · " + date + " · вручную\nС картой " + money(item.withCard) +
    " · без карты " + money(item.withoutCard) + "\n" + difference + ". Цены могли измениться.";
}

function shStorefrontForm(key, sku, state) {
  const draft = state.checkDraft || {};
  let observation;
  try { observation = JSON.parse(localStorage.getItem("dvk.ozon.observation.v1:" + key)); } catch { /* invalid or unavailable storage */ }
  const summary = shStorefrontSummary(observation);
  return `<details class="sh-price-check"${state.checkOpen ? " open" : ""}>
    <summary>Сверить цены покупателя на Ozon</summary>
    <form data-sh-check="${esc(key)}">
      <p class="note">Откройте SKU ${sku}. Сверьте вариант товара и регион доставки. Введите обе цены с одной страницы. Прибыль от них не зависит.</p>
      <button type="button" class="btn" data-open-url="${ozonCardURL(sku)}">Открыть товар на Ozon ↗</button>
      <div class="sh-unit-fields">
        <label class="sh-cost"><span>Регион доставки</span><input name="region" value="${esc(draft.region || "")}" maxlength="80" autocomplete="off" placeholder="Город или область"></label>
        <label class="sh-cost"><span>С картой Ozon, ₽</span><input name="withCard" value="${esc(draft.withCard || "")}" maxlength="24" autocomplete="off" inputmode="decimal"></label>
        <label class="sh-cost"><span>Без карты, ₽</span><input name="withoutCard" value="${esc(draft.withoutCard || "")}" maxlength="24" autocomplete="off" inputmode="decimal"></label>
      </div>
      <button type="submit" class="btn">Сохранить сверку</button>
      <span role="status" class="note" data-sh-check-status></span>
      <output data-sh-snapshot>${esc(summary)}</output>
    </form>
  </details>`;
}

$("#mk-shop").addEventListener("submit", e => {
  const form = e.target.closest("form[data-sh-check]");
  if (!form) return;
  e.preventDefault();
  const status = form.querySelector("[data-sh-check-status]");
  const {region, withCard, withoutCard} = form.elements;
  const item = {region:region.value.trim(), withCard:shStorefrontAmount(withCard.value), withoutCard:shStorefrontAmount(withoutCard.value), time:Date.now()};
  for (const [field, valid, message] of [
    [region, item.region, "Укажите регион доставки."],
    [withCard, item.withCard, "Проверьте цену с картой Ozon."],
    [withoutCard, item.withoutCard, "Проверьте цену без карты."]
  ]) {
    if (!valid) { status.textContent = message; field.focus(); return; }
  }
  try { localStorage.setItem("dvk.ozon.observation.v1:" + form.dataset.shCheck, JSON.stringify(item)); }
  catch { status.textContent = "Не удалось сохранить сверку на устройстве."; return; }
  form.querySelector("[data-sh-snapshot]").textContent = shStorefrontSummary(item);
  status.textContent = "Сверка сохранена на этом устройстве.";
  for (const field of [region, withCard, withoutCard]) field.value = "";
});

function shUnitEconomicsCard(p) {
  shRememberUnitOpen();
  const key = JSON.stringify([sh.v.path, p.sku, p.article]);
  const state = shUnitScenarios.get(key) ?? { overrides: {} };
  shUnitScenarios.set(key, state);
  const cpc = shUnitCPC(p, adsReport);
  const account = cpc ? $("#ads-cab")?.selectedOptions[0]?.textContent : "";
  const { fields, sources, actualReturns } = shUnitValues(p, state, cpc);
  const answer = shUnitCurrentAnswer(state, fields, shUnitProduct(p), sources);
  const inputs = shUnitFields.map(([name, label, unit, required]) =>
    `<div class="sh-unit-field"><label class="sh-cost"><span>${label}&nbsp;${unit}</span><input name="${name}" inputmode="decimal" aria-describedby="sh-unit-source-${name}" value="${esc(fields[name] ?? "")}"${required ? " required" : ' placeholder="—"'}></label><small id="sh-unit-source-${name}" class="sh-unit-source" data-sh-unit-source="${name}">${esc(sources[name])}</small></div>`);
  const siteSKU = sh.v.source === "ozon" && /^\d{1,18}$/.test(p.sku) ? ozonCardSKU(ozonCardURL(p.sku)) : "";
  let sitePrice = state.sitePrice;
  if (sitePrice === undefined && siteSKU) {
    try { sitePrice = localStorage.getItem("ozon-site-price:" + key); } catch { /* хранилище недоступно */ }
  }
  if (sh.v.source === "ozon" && siteSKU) {
    inputs.splice(2, 0, `<div class="sh-unit-field sh-unit-site-price"><label class="sh-cost"><span>Справочная цена, ₽</span><input name="sitePrice" inputmode="decimal" maxlength="32" placeholder="—" aria-describedby="sh-unit-site-price-note" value="${esc(sitePrice ?? "")}"></label><small id="sh-unit-site-price-note" class="sh-unit-source">${esc(shUnitSiteNote(state, sitePrice))}</small><button type="button" class="btn" data-open-url="${ozonCardURL(siteSKU)}">Открыть карточку на Ozon</button></div>`);
  }
  return `<details class="sh-unit"${state.open ? " open" : ""}><summary class="sh-money-h">Юнит-экономика</summary>
    <form data-sh-unit="${esc(key)}" aria-busy="${sh.loading || sh.periodState === "waiting" || !!state.pending}">
      <div class="sh-unit-fields">${inputs.join("")}</div>
      ${sh.v.source === "ozon" && p.article ? `<p class="note" data-sh-unit-price-status role="status">${esc(state.sellerPriceNote || "")}</p><div class="sh-unit-actions"><button type="button" class="btn" data-sh-unit-seller-price${state.sellerPricePending ? " disabled" : ""}>Обновить цену из Ozon</button><button type="button" class="btn" data-sh-unit-file data-tip="Выгрузка цен Ozon" data-tip-b="XLSX или CSV. Найдём артикул продавца, сверим SKU при наличии и заполним пустые поля. Для фиксации себестоимости нажмите «Сохранить себестоимость в DVK».">Из файла «Цены на товары»</button><button type="button" class="btn" data-sh-unit-price-connection${state.sellerPriceFailed ? "" : " hidden"}>Открыть подключение Ozon</button></div>` : ""}
      ${sh.v.source === "ozon" && p.article ? `<p class="note" role="status" data-sh-sheet-status>${esc(state.sheetNote || "")}</p>` : ""}
      <p class="note">${sh.v.source === "ozon" ? "Цена продавца и себестоимость за штуку загружаются из Ozon Seller. Сохранённая в DVK себестоимость имеет приоритет. Из файла можно взять себестоимость и цену покупателя. В шаблоне обновления цен используем лист «Товары и цены» и текущую цену реализации без обработки заказа в ПВЗ. Цена продавца и скидка по карте могут отличаться от витрины." : "Для загруженного файла используется средняя цена по заказам за период, включая отмененные."} Пустые расходы считаются нулем. Налог укажите как долю от цены.</p>
      <p class="note">Последнюю милю укажите отдельно, если ее еще нет в сумме логистики. При смене прямой логистики резерв пересчитывается до ручной правки.</p>
      ${actualReturns ? `<p class="note" data-sh-unit-returns-fact>Начисления за возвраты за период: ${esc(actualReturns)} ₽ на штуку. В расчет включен только резерв из формы.</p>` : ""}
      ${cpc === null ? '<p class="note">Для этого SKU в кампании несколько строк. Сверьте расход и введите ДРР вручную.</p>' : ""}
      ${cpc ? `<button type="button" class="btn" data-sh-unit-ads>Взять ДРР кампании ${esc(adsReport.campaign)}${account ? " · " + esc(account) : ""}</button><p class="note">Сверьте, что рекламный кабинет относится к этому магазину. В расчет пойдет расход выбранной кампании.</p>` : ""}
      <div class="sh-unit-actions">
        <button type="button" class="btn task-help" data-task-help="unit-economics">Как проверить расчёт</button>
        <button class="btn mk-main" type="submit"${shUnitPeriodBlocked() || state.pending || shUnitReserveBlocked(state) ? " disabled" : ""}>Рассчитать</button>
        <button type="button" class="btn" data-sh-unit-reset>Сбросить ручные правки</button>
        ${sh.v.source === "ozon" && p.article ? `<button type="button" class="btn" data-sh-unit-save-cost${state.costSaving || !shUnitCostDraft(state, p) ? " disabled" : ""}>Сохранить себестоимость в DVK</button>` : ""}
        <button type="button" class="btn" data-sh-unit-excel${shUnitCanExport(state, answer) ? "" : " disabled"}>Сохранить Excel</button>
      </div>
      <output class="note" data-sh-unit-output aria-live="polite">${esc(answer?.text || "")}</output>
      <details class="sh-unit-metrics">
        <summary>Как считаются ROI и цена безубыточности</summary>
        <p class="note">Расчет на одну выкупленную штуку. Прибыль равна цене за вычетом себестоимости, фиксированных расходов и процентных удержаний. ROI = прибыль ÷ себестоимость × 100%. При нулевой себестоимости он не определен.</p>
        <p class="note">Цена безубыточности — порог, начиная с которого при тех же расходах прибыль нулевая или положительная. Если цена задана в копейках, удержание = округление(цена × ставка в базисных пунктах ÷ 10 000) до ближайшей копейки, половины вверх. Сумма ставок от 100% не оставляет положительной доли от роста цены, поэтому такой порог не рассчитывается.</p>
        <p class="note">Калькулятор использует резерв на возвраты из формы. Он не прогнозирует будущий выкуп или спрос после изменения цены.</p>
      </details>
    </form>
    ${siteSKU ? shStorefrontForm(key, siteSKU, state) : ""}</details>`;
}

function shUnitClearAnswer(form, state) {
  state.answer = null;
  if (state.pending) state.pending.edited = true;
  form.querySelector("[data-sh-unit-output]").textContent = "";
  form.querySelector("[data-sh-unit-excel]").disabled = true;
}

function shUnitRefreshFields(form, p, state, skip = "") {
  const { fields, sources } = shUnitValues(p, state, shUnitCPC(p, adsReport));
  const cost = form.elements.cost;
  const editingBlankCost = form.ownerDocument.activeElement === cost && !cost.value.trim() && !shUnitOfferCost(state, p);
  for (const [name] of shUnitFields) {
    if (name !== skip && !(name === "cost" && editingBlankCost)) form.elements[name].value = fields[name] ?? "";
    form.querySelector(`[data-sh-unit-source="${name}"]`).textContent = sources[name];
  }
  shUnitClearAnswer(form, state);
  shUnitUpdateCostSave(form, state);
  form.querySelector('button[type="submit"]').disabled = shUnitPeriodBlocked() || !!state.pending || shUnitReserveBlocked(state);
}

function shUnitApplySellerCost(state, product, raw, revision) {
  const cost = /^\d+\.\d{2}$/.test(raw) && raw !== "0.00" ? shUnitDecimal(raw) : "";
  const previous = shUnitOfferCost(state, product);
  const keep = state.costSaving || state.costRevision !== revision ||
    Object.hasOwn(state.overrides, "cost") || shUnitSavedCost(product);
  state.sellerCost = cost;
  if (!keep) state.costCleared = false;
  state.sellerPriceNote += cost
    ? ` Себестоимость Ozon: ${cost} ₽ за штуку.`
    : " Ozon не передал положительную себестоимость. Можно ввести её вручную или взять из файла.";
  state.sellerPriceNote += " Получено " + new Date().toLocaleString("ru-RU") + ".";
  return previous !== shUnitOfferCost(state, product);
}

async function shUnitLoadSellerPrice(form, product, state) {
  const app = native();
  const load = app?.MarketsOzonUnitPrices || app?.MarketsOzonUnitPrice;
  if (!load || state.sellerPricePending) return;
  const revision = state.costRevision;
  const { from, to, period } = shUnitProduct(product);
  const cabinet = sh.v.path;
  const key = form.dataset.shUnit;
  const paint = () => {
    const current = $("#sh-card form[data-sh-unit]");
    if (!current || current.dataset.shUnit !== key || !current.querySelector("[data-sh-unit-seller-price]")) return null;
    current.querySelector("[data-sh-unit-price-status]").textContent = state.sellerPriceNote;
    current.querySelector('[data-sh-unit-source="price"]').textContent = shUnitSellerPriceSource(state);
    current.querySelector("[data-sh-unit-seller-price]").disabled = state.sellerPricePending;
    current.querySelector("[data-sh-unit-price-connection]").hidden = !state.sellerPriceFailed;
    return current;
  };
  state.sellerPriceTried = true;
  state.sellerPricePending = true;
  state.sellerPriceFailed = false;
  state.sellerPriceNote = "Запрашиваю цену и себестоимость в Ozon Seller…";
  paint();
  let changed = false;
  let timeout;
  try {
    const raw = await Promise.race([
      load.call(app, cabinet, product.article),
      new Promise((_, reject) => {
        timeout = setTimeout(() => reject(new Error("Не удалось дождаться цены. Ozon или приложение не ответили")), 20_000);
      }),
    ]);
    const current = sh.v?.products[sh.sel];
    if (!current || JSON.stringify([sh.v.path, current.sku, current.article]) !== key ||
        shUnitPeriodBlocked() || (sh.v.from || "") !== from || (sh.v.to || "") !== to || (sh.v.period || "") !== period) {
      state.sellerPriceTried = false;
      state.sellerPriceNote = "Товар или период изменился. Обновите данные повторно.";
      return;
    }
    const price = shUnitDecimal(raw?.price ?? raw);
    if (!/^\d+[,]\d{2}$/.test(price)) throw new Error("Ozon вернул цену в неизвестном формате");
    changed = state.sellerPrice !== price && !Object.hasOwn(state.overrides, "price");
    state.sellerPrice = price;
    state.sellerPriceNote = Object.hasOwn(state.overrides, "price")
      ? `Цена продавца Ozon: ${price} ₽. В этом сценарии оставлено введённое значение.`
      : "Цена продавца обновлена из Ozon.";
    if (typeof raw === "object") {
      changed = shUnitApplySellerCost(state, current, raw.cost, revision) || changed;
    }
  } catch (error) {
    state.sellerPriceFailed = true;
    state.sellerPriceNote = `${errText(error)}.${state.sellerPrice ? " Оставлена последняя полученная цена." : " Введите цену вручную или повторите загрузку."}`;
    if (state.sellerCost) state.sellerPriceNote += " Себестоимость Ozon не обновлена.";
  } finally {
    clearTimeout(timeout);
    state.sellerPricePending = false;
    const current = paint();
    if (current && changed) {
      shUnitRefreshFields(current, sh.v.products[sh.sel], state);
    }
  }
}
$("#mk-shop").addEventListener("toggle", (e) => {
  const details = e.target;
  if (!details.matches(".sh-unit[open]") || sh.v?.source !== "ozon") return;
  const form = details.querySelector("form[data-sh-unit]");
  const product = sh.v.products[sh.sel], state = shUnitScenarios.get(form?.dataset.shUnit);
  if (product?.article && state && !state.sellerPriceTried) void shUnitLoadSellerPrice(form, product, state);
}, true);

async function shUnitImportSheet(form, product, state, button) {
  const app = native(), status = form.querySelector("[data-sh-sheet-status]");
  const note = text => { state.sheetNote = text; status.textContent = text; };
  if (!app?.MarketsUnitSheet) return note("Для загрузки цен обновите DVK.");
  if (state.sheetBusy) return;
  const key = form.dataset.shUnit;
  const { from, to, period } = shUnitProduct(product);
  const edited = new Set();
  const trackEdit = event => edited.add(event.target.name);
  form.addEventListener("input", trackEdit);
  const active = () => form.isConnected && sh.v?.products[sh.sel] === product &&
    !shUnitPeriodBlocked() && (sh.v.from || "") === from && (sh.v.to || "") === to && (sh.v.period || "") === period &&
    JSON.stringify([sh.v.path, product.sku, product.article]) === key;
  state.sheetBusy = button.disabled = true;
  try {
    const row = await app.MarketsUnitSheet(product.article, product.sku);
    if (!active() || (!row?.cost && !row?.sitePrice)) return;
    const changes = [];
    if (row.cost && !edited.has("cost") && !form.elements.cost.value.trim() && !shUnitSavedCost(product) && !state.costSaving) {
      state.sheetCost = state.overrides.cost = shUnitDecimal(row.cost);
      changes.push("себестоимость");
      shUnitRefreshFields(form, product, state);
    }
    const site = form.elements.sitePrice;
    if (site && row.sitePrice && !edited.has("sitePrice") && !site.value.trim()) {
      state.realizationPrice = !!row.realizationPrice;
      state.sheetImportedAt = new Date().toLocaleString("ru-RU");
      state.sitePrice = state.sheetPrice = site.value = shUnitDecimal(row.sitePrice);
      form.querySelector("#sh-unit-site-price-note").textContent = shUnitSiteNote(state, site.value);
      changes.push("цену для покупателя");
    }
    const facts = [row.cost && "себестоимость " + shUnitDecimal(row.cost) + " ₽",
      row.sitePrice && (row.realizationPrice ? "цена реализации " : "цена покупателя ") + shUnitDecimal(row.sitePrice) + " ₽"].filter(Boolean);
    note("В файле: " + facts.join(", ") + ". " + (changes.length ?
      "Подставили " + changes.join(" и ") + ". Сверьте данные перед сохранением." :
      "Заполненные поля оставлены без изменений."));
  } catch (error) {
    if (active()) note("Не удалось прочитать выгрузку: " + errText(error));
  } finally {
    form.removeEventListener("input", trackEdit);
    state.sheetBusy = button.disabled = false;
  }
}

$("#mk-shop").addEventListener("click", (e) => {
  const button = e.target.closest("[data-sh-unit-file], [data-sh-unit-ads], [data-sh-unit-reset], [data-sh-unit-excel], [data-sh-unit-save-cost], [data-sh-unit-seller-price], [data-sh-unit-price-connection]");
  const form = button?.form, p = sh.v?.products[sh.sel];
  if (!form || !p) return;
  const state = shUnitScenarios.get(form.dataset.shUnit);
  if (button.hasAttribute("data-sh-unit-file")) {
    void shUnitImportSheet(form, p, state, button);
    return;
  }
  if (button.hasAttribute("data-sh-unit-price-connection")) {
    const key = form.dataset.shUnit;
    const returnToPrice = () => {
      const current = $("#sh-card form[data-sh-unit]");
      const shop = $('[data-mk-tab="shop"]');
      if (current?.dataset.shUnit !== key) return shop;
      return current.querySelector("[data-sh-unit-price-connection]:not([hidden])") ||
        current.querySelector("[data-sh-unit-seller-price]:not([disabled])") || shop;
    };
    void openSettings("conn", returnToPrice, sh.v.path);
    return;
  }
  if (button.hasAttribute("data-sh-unit-seller-price")) {
    void shUnitLoadSellerPrice(form, p, state);
    return;
  }
  if (button.hasAttribute("data-sh-unit-save-cost")) {
    const raw = shUnitCostDraft(state, p);
    if (!raw || state.costSaving || form.elements.cost.value.trim() !== raw) return;
    state.costSaving = true;
    shUnitUpdateCostSave(form, state);
    void shSaveCost(sh.v.path, p.article, raw, () => {
      if (shUnitCostDraft(state, p) === raw) {
        delete state.overrides.cost;
        delete state.sellerCost;
        delete state.sheetCost;
      }
    }).finally(() => {
      state.costSaving = false;
      const current = $("#sh-card form[data-sh-unit]");
      if (current?.dataset.shUnit === form.dataset.shUnit) shUnitUpdateCostSave(current, state);
    });
    return;
  }
  if (button.hasAttribute("data-sh-unit-excel")) {
    void shUnitExport(form, p, state);
    return;
  }
  if (button.hasAttribute("data-sh-unit-reset")) {
    state.overrides = {};
    state.costCleared = false;
    delete state.sheetCost;
    state.adsSelection = null;
  } else {
    if (!shUnitCPC(p, adsReport)) return;
    // Черновик хранит основание расчёта, предыдущие строки CPC не удерживаются.
    state.adsSelection = { revision: adsReportRevision, source: shUnitAdsSource(adsReport) };
    delete state.overrides.advertising;
  }
  shUnitRefreshFields(form, p, state);
});

$("#mk-shop").addEventListener("input", (e) => {
  const form = e.target.closest("form[data-sh-unit]"), p = sh.v?.products[sh.sel];
  if (!form || !p) return;
  const state = shUnitScenarios.get(form.dataset.shUnit);
  if (e.target.name === "sitePrice") {
    delete state.sheetPrice;
    delete state.realizationPrice;
    delete state.sheetImportedAt;
    form.querySelector("#sh-unit-site-price-note").textContent = shUnitSiteNote(state, e.target.value);
    state.sitePrice = e.target.value;
    try {
      const key = "ozon-site-price:" + form.dataset.shUnit;
      if (state.sitePrice.trim()) localStorage.setItem(key, state.sitePrice);
      else localStorage.removeItem(key);
    } catch { /* значение остаётся в открытом сценарии */ }
    return;
  }
  const { name, value } = e.target;
  if (name === "cost") {
    state.costRevision = (state.costRevision || 0) + 1;
    state.costCleared = !value.trim();
    delete state.sheetCost;
  }
  if (name === "cost" && !value.trim()) delete state.overrides.cost;
  else state.overrides[name] = value;
  shUnitRefreshFields(form, p, state, name);
});

$("#mk-shop").addEventListener("change", (e) => {
  const input = e.target.closest('form[data-sh-unit] input[name="cost"]');
  const form = input?.form, p = sh.v?.products[sh.sel];
  if (!form || !p || input.value.trim()) return;
  const state = shUnitScenarios.get(form.dataset.shUnit);
  if (!state) return;
  input.value = shUnitSavedCost(p);
  shUnitRefreshFields(form, p, state);
});

$("#mk-shop").addEventListener("submit", async (e) => {
  const form = e.target.closest("form[data-sh-unit]");
  if (!form) return;
  e.preventDefault();
  const output = form.querySelector("[data-sh-unit-output]");
  const app = native();
  if (!app?.MarketsUnitEconomics) {
    output.textContent = "Расчет доступен в окне приложения.";
    return;
  }
  const key = form.dataset.shUnit;
  const p = sh.v?.products[sh.sel];
  const state = shUnitScenarios.get(key);
  if (!p || state.pending || shUnitPeriodBlocked() || shUnitReserveBlocked(state)) return;
  const fields = Object.fromEntries(new FormData(form));
  const product = shUnitProduct(p);
  const { sources } = shUnitValues(p, state, shUnitCPC(p, adsReport));
  const pending = { edited: false };
  shUnitClearAnswer(form, state);
  state.pending = pending;
  shUnitPaintAnswer(form, p, state);
  let text, costBeforeAds, calculated = false;
  try {
    const result = await app.MarketsUnitEconomics(fields);
    text = shUnitResult(result);
    costBeforeAds = result.costBeforeAds;
    calculated = true;
  } catch (err) {
    text = errText(err);
  }
  state.pending = null;
  if (!pending.edited) state.answer = { fields, product, sources, text, calculated, costBeforeAds };
  const current = $("#sh-card form[data-sh-unit]");
  if (current?.dataset.shUnit === key) shUnitPaintAnswer(current, sh.v.products[sh.sel], state);
});
// Ответ кабинета может содержать снимок до сохранения затрат. Храним
// только подтвержденные правки того же кабинета на время текущего запроса.
function shTrackCosts(cabinet) {
  const token = Symbol();
  shCostSnapshot = { cabinet, token, costs: null };
  return token;
}
function shRememberTrackedCosts(cabinet, costs) {
  if (shCostSnapshot?.cabinet !== cabinet) return;
  Object.assign(shCostSnapshot.costs ??= Object.create(null), costs);
}
function shFinishTrackedCosts(token, loaded) {
  const snapshot = shCostSnapshot;
  if (!snapshot || snapshot.token !== token) return;
  shCostSnapshot = null;
  if (loaded && snapshot.costs && shOzon() && snapshot.cabinet === sh.v.path) {
    shApplyCosts(snapshot.costs, false);
  }
}
// Сохраняем правки одного артикула в порядке ввода. Очереди других кабинетов и артикулов независимы.
const shCostSaves = new Map();
$("#mk-shop").addEventListener("change", (e) => {
  const input = e.target.closest("[data-sh-cost]");
  if (input && shOzon()) void shSaveCost(sh.v.path, input.dataset.shCost, input.value.trim());
});
async function shSaveCost(cabinet, article, raw, onSaved) {
  const app = native();
  if (!app?.MarketsSetCost) return;
  const key = JSON.stringify([cabinet, article]);
  const previous = shCostSaves.get(key);
  const pending = (previous?.catch(() => {}) ?? Promise.resolve())
    .then(() => app.MarketsSetCost(cabinet, article, raw));
  shCostSaves.set(key, pending);
  const inCabinet = () => shOzon() && sh.v.path === cabinet;
  const isLatest = () => shCostSaves.get(key) === pending;
  try {
    const unit = await pending;
    const costs = { [article]: raw ? unit : null };
    if (isLatest()) onSaved?.();
    shRememberTrackedCosts(cabinet, costs);
    if (!inCabinet()) return;
    shApplyCosts(costs, isLatest());
    if (isLatest()) {
      mkErr("");
      toast("Себестоимость", raw ? ` · ${article}: ${shRub(unit)}` : ` · ${article}: убрана`);
    }
  } catch (err) {
    if (inCabinet() && isLatest()) {
      // Предыдущая запись могла сохраниться, пока поле показывало последнюю правку.
      if (previous) shRepaintCosts([article]);
      mkErr("Себестоимость не сохранена: " + errText(err));
    }
  } finally {
    if (isLatest()) shCostSaves.delete(key);
  }
}
function shRepaintCosts(articles) {
  const product = sh.v.products[sh.sel], input = $("#sh-card input[data-sh-cost]:focus");
  const refresh = !!product && articles.includes(product.article);
  const editing = input && input.value !== input.defaultValue;
  shTable(refresh && !editing);
  // Show the confirmed money figures without replacing a field with a newer draft.
  if (refresh && editing && input.isConnected) {
    const rows = $("#sh-card [data-sh-money]");
    if (rows) rows.innerHTML = shMoneyRows(product, product.money);
    shPaintPriceResult(product);
    const form = $("#sh-card form[data-sh-unit]");
    const state = form && shUnitScenarios.get(form.dataset.shUnit);
    if (state) shUnitRefreshFields(form, product, state);
    shDeferredCostCard = { report: sh.v, product };
  }
}
$("#sh-card").addEventListener("focusout", () => {
  if (!shDeferredCostCard) return;
  // Let the browser finish focus and change events before replacing controls.
  setTimeout(() => {
    const pending = shDeferredCostCard;
    if (!pending) return;
    if (pending.report !== sh.v || pending.product !== sh.v.products[sh.sel]) {
      shDeferredCostCard = null;
      return;
    }
    if ($("#sh-card").contains(document.activeElement)) return;
    const key = JSON.stringify([sh.v.path, pending.product.article]);
    if (!shCostSaves.has(key)) shCard();
  }, 0);
});
// shApplyCosts пересчитывает прибыль на месте: артикул → рубли, null — убрать.
function shApplyCosts(costs, repaint = true) {
  for (const [index, p] of sh.v.products.entries()) {
    if (!Object.hasOwn(costs, p.article)) continue;
    const unit = costs[p.article], m = (p.money ||= { units: 0, sales: 0, commission: 0, delivery: 0, partners: 0, other: 0, total: 0, unitCost: 0, hasCost: false, cost: 0 });
    Object.assign(m, { unitCost: unit ?? 0, hasCost: unit !== null, cost: unit !== null ? unit * Math.max(m.units, 0) : 0 });
    p.profit = unit !== null && (m.units || m.total) ? m.total - m.cost : null;
    if (shTableView?.report === sh.v) {
      shTableView.rows[index] = undefined;
      shTableView.dirty = true;
    }
  }
  if (repaint) shRepaintCosts(Object.keys(costs));
}

// Просмотр работает с сохраненным результатом, отдельно от загрузки CSV/XLSX.
const shImportDialog = $("#sh-import-report"), shImportStatus = $("#sh-import-status"), shImportBody = $("#sh-import-body");
const shImportID = $("#sh-import-id"), shImportOpen = $("#sh-import-report-open");
const shImportStates = new Map([["applied", "Применено"], ["rejected", "Отклонено"], ["superseded", "Заменено поздней строкой"]]);
const shImportView = { seq: 0, cabinet: "", opener: null };
const shImportCabinet = () => shOzon() ? sh.v.path : $("#sh-cab").value;
function shImportReportButton() {
  shImportOpen.hidden = !shImportCabinet() || !native()?.MarketsCostImportReport;
}
function shImportRender(report) {
  const date = new Date(report.createdAt);
  const created = Number.isNaN(date.getTime()) ? "" : ` · ${date.toLocaleString("ru", { dateStyle: "short", timeStyle: "short" })}`;
  const rows = report.rows || [];
  const superseded = rows.filter((row) => row.status === "superseded").length;
  const rowView = (row) => {
    const value = row.value == null || row.value === "" ? "" : ` ${esc(String(row.value))} ₽`;
    const retained = row.status === "rejected" && value ? `<small>Осталось${value}</small>` : "";
    const status = shImportStates.get(row.status) || "Неизвестный результат";
    return `<li data-status="${esc(String(row.status))}"><div><small>Строка ${fmt(row.line)}</small><b>${esc(row.article || "Без артикула")}</b></div>
      <div><small>Из файла</small>${esc(row.raw || "—")}</div>
      <div><b class="sh-import-state">${status}${row.status === "applied" ? value : ""}</b>${row.reason ? `<small>${esc(row.reason)}</small>` : ""}${retained}</div></li>`;
  };
  shImportBody.innerHTML = `<p class="sh-import-meta">Отчет <code>${esc(report.id)}</code>${esc(created)}</p>
    <p class="sh-import-counts">Применено ${fmt(report.applied)} из ${fmt(rows.length)} строк · Отклонено ${fmt(report.rejected)}${superseded ? ` · Заменено ${fmt(superseded)}` : ""}</p>
    <ul class="sh-import-rows">${rows.map(rowView).join("")}</ul>`;
  shImportBody.hidden = false;
  shImportBody.scrollTop = 0;
}
async function shImportRead(id) {
  const seq = ++shImportView.seq;
  const current = () => shImportDialog.open && seq === shImportView.seq;
  shImportBody.hidden = true;
  shImportStatus.textContent = "Открываю сохраненный отчет…";
  try {
    const report = await native().MarketsCostImportReport(shImportView.cabinet, id);
    if (!current()) return;
    shImportStatus.textContent = report ? "" : id ? "Отчет с таким номером не найден в этом кабинете." : "Отчетов об импорте пока нет.";
    if (report) shImportRender(report);
  } catch (err) {
    if (current()) shImportStatus.textContent = `Не удалось открыть отчет: ${errText(err)}`;
  }
}
function shImportShow(cabinet, opener, report) {
  if (!cabinet || shImportDialog.open) return;
  shImportView.cabinet = cabinet;
  shImportView.opener = opener;
  shImportID.value = report?.id || "";
  shImportStatus.textContent = "";
  shImportBody.hidden = true;
  shImportDialog.showModal();
  if (report) shImportRender(report);
  else shImportRead("");
}
shImportOpen.addEventListener("click", () => { hideTip(); shImportShow(shImportCabinet(), shImportOpen); });
shImportDialog.addEventListener("keydown", (e) => { if (e.key === "Escape") e.stopPropagation(); });
shImportDialog.addEventListener("close", () => { shImportView.seq++; shImportView.opener?.focus(); });
$("#sh-import-latest").addEventListener("click", () => { shImportID.value = ""; shImportRead(""); });
$("#sh-import-lookup").addEventListener("submit", (e) => {
  e.preventDefault();
  const id = shImportID.value.trim();
  if (id) shImportRead(id);
  else { shImportStatus.textContent = "Укажите номер отчета."; shImportID.focus(); }
});

$("#sh-costs").addEventListener("click", async (e) => {
  hideTip();
  if (!shOzon() || !native() || !native().MarketsImportCosts) return;
  const cabinet = sh.v.path, button = e.currentTarget;
  const sameCabinet = () => shOzon() && sh.v.path === cabinet;
  button.disabled = true;
  try {
    let path;
    try { path = await native().MarketsPickFileTitled("Себестоимость: колонки «Артикул» и «Себестоимость»"); }
    catch (err) { return mkErr("Файл не выбран: " + errText(err)); }
    if (!path || !sameCabinet()) return;
    const result = await native().MarketsImportCosts(cabinet, path);
    const costs = result.costs ?? {};
    shRememberTrackedCosts(cabinet, costs);
    if (!sameCabinet()) return;
    const problems = result.problems || [];
    const rejected = result.report?.rejected ?? problems.length;
    const summary = ` · применено ${fmt(result.read)}${rejected ? ` · пропущено ${fmt(rejected)}` : ""}`;
    toast("Себестоимость", summary, null, rejected ? "bad" : "");
    shApplyCosts(costs); // на месте, без новой загрузки кабинета (ревью #598)
    if (result.report && !$("#mk-shop").hidden && !$("#markets-view").hidden) {
      button.disabled = false;
      shImportShow(cabinet, button, result.report);
    }
  } catch (err) { if (sameCabinet()) mkErr("Себестоимость не прочитана: " + errText(err)); }
  finally { button.disabled = false; }
});
$("#mk-shop").addEventListener("click", (e) => {
  const c = e.target.closest("[data-sh-issue]");
  if (c) { hideTip(); Object.assign(sh, { issue: c.dataset.shIssue, only: null, adv: "" }, sh.sort ? {} : { sort: "ordered", dir: -1 }); shRender(); return; }
  const adv = e.target.closest("[data-sh-adv]");
  if (adv) {
    hideTip();
    const a = (sh.v.advice || []).find((x) => x.kind === adv.dataset.shAdv), on = sh.adv === adv.dataset.shAdv;
    Object.assign(sh, on || !a ? { only: null, adv: "", sort: "ordered", dir: -1 } : { only: new Map(a.skus.map((k, i) => [k, i])), adv: a.kind, issue: "", sort: "", sel: -1 });
    shRender(); return;
  }
  const s = e.target.closest("[data-sh-sort]");
  if (s) {
    const k = s.dataset.shSort === "issues" ? "cancel" : s.dataset.shSort;
    if (sh.sort === k) sh.dir = -sh.dir; else { sh.sort = k; sh.dir = k === "name" ? 1 : -1; }
    shFilterTable(); return;
  }
  const tr = e.target.closest("[data-sh-n]");
  if (tr && !tr.hidden && !e.target.closest("[data-open-url], [data-sh-copy]")) shPickRow(Number(tr.dataset.shN)); // ссылка и копирование не меняют выбор
});
const shRowButtons = (row) => Array.from(row.querySelectorAll("button:not(:disabled)"));
function shBringRowIntoWindow(position) {
  const view = shTableView, index = view.order[position];
  if (view.windowed && !view.rows[index]) {
    $("#sh-results").scrollTop = position * SH_WINDOW_ROW;
    shRenderWindow(view);
  }
  return view.rows[index];
}
$("#sh-table").addEventListener("keydown", (e) => {
  const row = e.target.closest("[data-sh-n]"), view = shTableView;
  if (!row || !view) return;
  const isArrow = e.key === "ArrowDown" || e.key === "ArrowUp";
  const isTab = e.key === "Tab" && view.windowed && !e.ctrlKey && !e.metaKey && !e.altKey;
  if (!isArrow && !isTab) return;
  const index = view.order.indexOf(Number(row.dataset.shN));
  if (index < 0) return;
  const backwards = e.key === "ArrowUp" || (isTab && e.shiftKey);
  const position = index + (backwards ? -1 : 1), next = view.order[position];
  if (next === undefined) return;
  if (isTab) {
    const edge = backwards ? row : shRowButtons(row).at(-1) ?? row;
    if (document.activeElement !== edge || view.rows[next]) return;
  }
  e.preventDefault();
  if (isArrow) shPickRow(next);
  const target = shBringRowIntoWindow(position);
  if (!target) return;
  (isTab && backwards ? shRowButtons(target).at(-1) ?? target : target).focus();
});
$("#sh-q").addEventListener("input", (e) => { sh.q = e.target.value; if (sh.v) shFilterTable(); });
$("#sh-q").addEventListener("keydown", (e) => { if (e.key === "Escape" && e.target.value) { e.preventDefault(); e.stopPropagation(); e.target.value = ""; sh.q = ""; shFilterTable(); } });
// «Оформление → Маркеты» (accents.look mk-*): палитра, свои цвета, анимация,
// вид графика и плотность строк. Владелец 13.11: гибкость, как у Артефактов.
const MK_ANIMS = [["full", "перелив при наведении"], ["none", "без анимации"]];
const MK_CHARTS = [["line", "линия"], ["area", "линия с заливкой"]];
const MK_DENSE = [["normal", "обычные"], ["dense", "плотные"]];
const MK_ADS_COLUMNS = [["all", "Все показатели"], ["core", "Основные"]];
const MK_KEYS = ["grad", "anim", "chart", "dense", "ads-columns", "c1", "c2", "c3"];
const MK_PLATFORMS = { ozon: "Ozon", yandex: "Яндекс Маркет", wb: "Wildberries" };
const MK_PALETTES = { ...MH_GRADS, emerald: "Изумруд", plum: "Слива", "brand-yandex": "Яндекс Маркет", "brand-wb": "Wildberries" };
const MK_DEFAULT_GRAD = { ozon: "spectrum", yandex: "brand-yandex", wb: "brand-wb" };
const MK_BRAND_COLORS = { yandex: "--ym-brand", wb: "--wb-brand" };
let mkLookPlatform = "ozon";

const mkPlatform = () => $("#markets-view").dataset.market || "ozon";
const mkLookKey = (key, market) => market === "ozon" ? "mk-" + key : "mk-" + market + "-" + key;
function mkLook(market = mkPlatform()) {
  const l = state.accents.look || {};
  const val = key => l[mkLookKey(key, market)];
  const pick = (k, list, d) => list.includes(val(k)) ? val(k) : d;
  const brand = MK_BRAND_COLORS[market];
  const css = brand && getComputedStyle(document.documentElement);
  const brandColor = (i, fallback) => css?.getPropertyValue(brand + i).trim() || fallback;
  const savedStart = MH_HEX.test(val("c1") || ""), savedEnd = MH_HEX.test(val("c2") || "");
  const end = savedEnd ? val("c2") : brandColor(3, "#5fb0d8");
  return {
    grad: pick("grad", Object.keys(MK_PALETTES), MK_DEFAULT_GRAD[market] || "spectrum"),
    anim: pick("anim", MK_ANIMS.map(([key]) => key), "full"),
    chart: pick("chart", MK_CHARTS.map(([key]) => key), "line"),
    dense: pick("dense", MK_DENSE.map(([key]) => key), "normal"),
    adsColumns: pick("ads-columns", MK_ADS_COLUMNS.map(([key]) => key), "all"),
    c1: savedStart ? val("c1") : brandColor(1, "#e8b84a"),
    c2: end,
    // У ранее сохраненного двухцветного градиента сохраняется прежняя середина.
    c3: MH_HEX.test(val("c3") || "") ? val("c3") : savedStart || savedEnd ? end : brandColor(2, end),
  };
}
function mkApply(L = mkLook()) {
  const st = document.body.style, b = document.body.dataset;
  b.mk = L.grad; b.mka = L.anim; b.mkc = L.chart; b.mkd = L.dense;
  b.adsColumns = L.adsColumns;
  for (const [i, v] of [[1, L.c1], [2, L.c3], [3, L.c2]]) {
    if (L.grad === "custom") st.setProperty("--mk" + i, v); else st.removeProperty("--mk" + i);
  }
}
function renderLookMarkets() {
  const host = $("#look-markets"); if (!host) return;
  const L = mkLook(mkLookPlatform), dis = native() ? "" : " disabled";
  const hints = {
    platform: "Показать настройки оформления для этой площадки.",
    grad: "Применить палитру к акцентам выбранной площадки.",
    anim: "Настроить анимацию элементов в разделе площадки.",
    chart: "Выбрать вид графика сезонности в «Маркетах».",
    "ads-columns": "Выбрать набор столбцов таблицы Ozon Рекламы.",
    dense: "Изменить высоту строк и объем данных, видимых в таблице одновременно.",
  };
  const chip = (k, v, label, on, extra = "") => `<button class="look-chip" type="button" data-ml="${k}" data-v="${v}" aria-pressed="${on}"${mkTip(label, hints[k])}${dis}>${extra}${esc(label)}</button>`;
  const platforms = Object.entries(MK_PLATFORMS).map(([id, name]) => chip("platform", id, name, id === mkLookPlatform)).join("");
  const grads = Object.entries(MK_PALETTES).map(([g, n]) => chip("grad", g, n, L.grad === g, g === "custom" ? `<i class="gs" style="background:linear-gradient(90deg,${L.c1},${L.c3},${L.c2})"></i>` : `<i class="gs ink-${g}"></i>`)).join("");
  const colors = L.grad === "custom" ? `<label class="muted" data-tip="Первый акцент" data-tip-b="Выберите начальный цвет градиента этой площадки.">Первый акцент <input type="color" data-mc="c1" value="${L.c1}" data-tip="Первый акцент" data-tip-b="Выберите начальный цвет градиента этой площадки."${dis}></label> <label class="muted" data-tip="Дополнительный цвет" data-tip-b="Выберите средний цвет градиента этой площадки.">Дополнительный цвет <input type="color" data-mc="c3" value="${L.c3}" data-tip="Дополнительный цвет" data-tip-b="Выберите цвет середины градиента этой площадки."${dis}></label> <label class="muted" data-tip="Второй акцент" data-tip-b="Выберите конечный цвет градиента этой площадки.">Второй акцент <input type="color" data-mc="c2" value="${L.c2}" data-tip="Второй акцент" data-tip-b="Выберите конечный цвет градиента этой площадки."${dis}></label>` : "";
  const chart = mkLookPlatform === "ozon" ? `<div class="row"><span${mkTip("График сезона", hints["chart"])}>График сезона</span><div class="opts">${MK_CHARTS.map(([v,n]) => chip("chart",v,n,L.chart === v)).join("")}</div></div>` : "";
  const adsColumns = mkLookPlatform === "ozon" ? `<div class="row"><span${mkTip("Колонки рекламы", hints["ads-columns"])}>Колонки рекламы</span><div class="opts" role="group" aria-label="Колонки рекламы Ozon">${MK_ADS_COLUMNS.map(([value, label]) => chip("ads-columns", value, label, L.adsColumns === value)).join("")}</div></div>` : "";
  host.innerHTML = `
    <div class="row"><span${mkTip("Площадка", hints["platform"])}>Площадка</span><div class="opts" role="group" aria-label="Оформление площадки">${platforms}</div></div>
    <div class="row"><span data-tip="Градиент" data-tip-b="Выберите готовую палитру или задайте начальный и конечный цвета вручную.">Градиент</span><div class="opts">${grads}${colors}</div></div>
    <div class="row"><span${mkTip("Анимация", hints["anim"])}>Анимация</span><div class="opts">${MK_ANIMS.map(([v, n]) => chip("anim", v, n, L.anim === v)).join("")}</div></div>
    ${chart}
    ${adsColumns}
    <div class="row"><span${mkTip("Строки таблицы", hints["dense"])}>Строки таблицы</span><div class="opts">${MK_DENSE.map(([v, n]) => chip("dense", v, n, L.dense === v)).join("")}</div></div>
    <div class="row"><span></span><div class="opts"><button class="look-chip" type="button" data-ml-reset data-tip="Сбросить вид площадки" data-tip-b="Вернуть стандартные цвета и вид раздела для выбранной площадки."${dis}>Сбросить вид площадки</button>
      <span class="muted">Акценты отдельных элементов можно выключить в списке выше.</span></div></div>`;
}
$("#look-markets").addEventListener("click", (e) => {
  if (!native()) return;
  if (e.target.closest("[data-ml-reset]")) {
    const look = { ...(state.accents.look || {}) };
    for (const k of MK_KEYS) delete look[mkLookKey(k, mkLookPlatform)];
    saveAccents({ ...state.accents, look });
    $("#look-markets [data-ml-reset]").focus();
    return;
  }
  const b = e.target.closest("[data-ml]"); if (!b) return;
  const { ml, v } = b.dataset;
  if (ml === "platform") {
    mkLookPlatform = v;
    renderLookMarkets();
  } else mhSave({ [mkLookKey(ml, mkLookPlatform)]: v });
  document.querySelector(`#look-markets [data-ml="${ml}"][data-v="${v}"]`)?.focus();
});
// Цвет меняется вживую, сохраняется при отпускании.
$("#look-markets").addEventListener("input", (e) => {
  const c = e.target.closest("[data-mc]"); if (!c) return;
  const L = { ...mkLook(mkLookPlatform), [c.dataset.mc]: c.value };
  if (mkLookPlatform === mkPlatform()) mkApply(L);
  const sw = $('#look-markets [data-v="custom"] .gs'); if (sw) sw.style.background = `linear-gradient(90deg,${L.c1},${L.c3},${L.c2})`;
});
$("#look-markets").addEventListener("change", (e) => {
  const c = e.target.closest("[data-mc]");
  if (c && native()) mhSave({ [mkLookKey(c.dataset.mc, mkLookPlatform)]: c.value });
});


// --- Память (ADR-0008) -------------------------------------------------------------
// Два слоя и журнал рядом, очередь на одобрение, потолок горячего слоя. Окно
// показывает те же файлы, что читает `kbengine memory`; своего хранилища нет.
const MEM_TREE = [
  ["health", "Здоровье", "можно ли доверять памяти", "Оценка из 100 учитывает давность осмотра, очередь предложений, целостность памяти и свежесть правил. Здесь можно увидеть, что требует внимания."],
  ["hot", "HOT.md", "читается в каждой сессии", "Процент показывает, сколько символов занимает весь файл относительно лимита. Откройте вкладку, чтобы прочитать файл и посмотреть, из чего состоит горячий слой."],
  ["cold", "cold/", "факты, которые ищутся", "Здесь хранятся записи, которые агент находит по теме при поиске. Число справа показывает количество записей."],
  ["journal", "journal/", "хроника, из поиска исключена", "Здесь можно посмотреть, что и когда одобрили, отклонили или подтвердили. Журнал исключен из поиска по памяти."],
  ["queue", "Ждет одобрения", "предложения агента", "Предложения ждут твоего решения. Их можно одобрить для памяти или отклонить. Число показывает размер очереди."],
];
const mmTip = (title, text) => `${mkTip(title, text)} data-mm-tip`;
const MEM_PROBLEMS = {
  "hot-too-big": "Горячий слой больше потолка",
  "no-topic-list": "В HOT.md нет перечня тем",
  "stale-topics": "Перечень тем отстал от записей",
  "no-topic": "У записи нет темы",
  "no-description": "У записи нет описания",
  "not-indexed": "Записи нет в индексе",
  "dangling-index": "Индекс ведет на файл, которого нет",
  "long-hook": "Крючок длиннее 150 знаков",
  "index-too-big": "Индекс больше потолка",
  "stale-vectors": "Векторы отстали от записей",
  "invalid-note": "У записи недопустимый текст",
  "hot-changed-outside": "HOT.md изменен мимо системы",
};
// Плашка при входе (решение владельца 09.11): эти файлы читают агенты в каждой
// сессии, поэтому правка горячего слоя меняет их поведение везде.
const MM_WARN = `<div class="mm-warn" role="note"><b>Чувствительный уровень.</b> Эти файлы читают агенты в каждой сессии: правило в горячем слое начинает действовать везде сразу, а в памяти могут лежать личные и рабочие факты. Решайте внимательно и не показывайте экран другим. Любая запись в HOT.md идет по Touch ID и остается в журнале решений; правка файла мимо системы будет видна. Отклоненное не удаляется, а уходит в journal/.</div>`;
const MEM_TOPIC_FIX = new Set(["no-topic-list", "stale-topics"]);
const mmTokens = (n) => n.toLocaleString("ru-RU");
// Путь у каждого свой (домашняя папка пользователя): на экране ~, чтобы имя учетной записи не светилось на скриншотах.
const mmPath = (p) => p.replace(/^\/Users\/[^/]+/, "~");
async function openMemory() { await mmLoad(); mmRender(); }
// Сигнал о здоровье виден и снаружи экрана: точка на кнопке «Память» в шапке (решение
// владельца 09.11: внимание должно бросаться в глаза, иначе человек пропустит и забудет).
function mmDot() { return state.mm.alert ? `<i class="mm-alert ${state.mm.alert}" role="img" aria-label="Память требует внимания" title="Память требует внимания: откройте раздел «Память»"></i>` : ""; }
function mmSetAlert(d) {
  const a = d && d.exists && d.health && d.health.mode !== "ok" ? d.health.mode : "";
  if (a !== state.mm.alert) { state.mm.alert = a; renderTabs(); }
}
async function mmProbe() {
  if (!native() || !state.modules.some((m) => m.id === "memory" && m.enabled)) return;
  try {
    const d = await native().MemoryState();
    mmSetAlert(d);
    if (!$("#memory-view").hidden && !state.mm.busy) { state.mm.data = d; mmRender(); } // открытый экран не остается со старым счетом
  } catch { /* сигнал необязателен: экран сам покажет ошибку */ }
}
setTimeout(mmProbe, 1500);
setInterval(mmProbe, 10 * 60 * 1000);
window.addEventListener("focus", mmProbe);
function mmAlertHTML(d) {
  const h = d.health;
  if (!d.exists || h.mode === "ok") return "";
  const bad = h.mode === "bad";
  const items = h.reasons.map((r) => { const [t, det, act] = mhReasonHTML(h, r); return `<li><span><b>${t}</b> <span class="muted">${det}</span></span>${act}</li>`; }).join("");
  return `<div class="mh-alert ${h.mode}" role="alert"><div class="mh-alert-ic" aria-hidden="true">!</div>
    <div class="mh-alert-main"><div class="mh-alert-t">${bad ? "ПАМЯТЬ НЕ ПРОВЕРЕНА: ЕЙ РАНО ДОВЕРЯТЬ" : "ПАМЯТИ НУЖЕН ОСМОТР"} <span class="mh-alert-n">${h.total}/100</span></div>
      <p>${esc(MH_MODES[h.mode][2])}</p><ul>${items}</ul></div></div>`;
}
async function mmLoad() {
  if (!native()) return;
  try { state.mm.data = await native().MemoryState(); mmSetAlert(state.mm.data); }
  catch (e) { state.mm.data = null; showError("Память не прочитать: " + errText(e)); }
}
function mmPct(h) { return h.limit ? Math.round((h.runes * 100) / h.limit) : 0; }
function mmTone(h) { const p = mmPct(h); return p > 100 ? "over" : p >= 80 ? "warn" : "ok"; }
function mmEmptyHTML(d) {
  return `<div class="mm-empty"><h3>Памяти еще нет</h3>
    <p class="muted">Заведем скелет: <code>HOT.md</code> читается в каждой сессии, в <code>cold/</code> лежат факты, в <code>journal/</code> хроника. Все это обычные файлы с правами 0600 в <code title="${esc(d.dir)}">${esc(mmPath(d.dir))}</code>, терминал их читает так же (<code>kbengine memory</code>).</p>
    <button class="ac-btn pri" data-mm="init">Завести память</button></div>`;
}
function mmHeadHTML(d) {
  const bad = d.problems;
  const list = bad.map((p) => `<li><b>${esc(MEM_PROBLEMS[p.kind] || p.kind)}</b> <span class="muted">${esc(p.file)} · ${esc(p.detail)}</span></li>`).join("");
  const fix = (bad.some((p) => MEM_TOPIC_FIX.has(p.kind)) ? `<button class="ac-btn pri" data-mm="topics">Пересобрать перечень тем · Touch ID</button>` : "") +
    (bad.some((p) => p.kind === "hot-changed-outside") ? `<button class="ac-btn pri" data-mm="seal" title="Подтверждение остается в журнале решений">Прочитал, принимаю текущий HOT.md · Touch ID</button>` : "");
  return `<div class="mm-head"><h2>Память</h2>
      ${bad.length ? `<span class="mm-bad" role="status">Нарушений: ${bad.length}</span>` : ""}
      <button class="mh-headpill" data-mm="hv" data-v="pulse"${mmTip("Здоровье памяти", "Откройте пульт, чтобы увидеть, из чего складывается оценка и что требует внимания.")}>${mhModePill(d.health)}<span class="muted">${d.health.total}/100</span></button>
      <span class="muted mm-dir" title="${esc(d.dir)}">${esc(mmPath(d.dir))}</span></div>
    ${bad.length ? `<ul class="mm-problems">${list}</ul><div class="mm-fix">${fix}</div>` : ""}`;
}
function mmTreeHTML(d) {
  const n = { health: String(d.health.total), hot: `${mmPct(d.hot)}%`, cold: d.cold.length, journal: d.journal.length, queue: d.queue.length };
  return `<div class="ac-list mm-tree" role="tablist" aria-label="Память">` + MEM_TREE.map(([id, name, hint, tip]) =>
    `<button class="mm-node${id === "queue" && d.queue.length ? " wait" : ""}${id === "health" ? " h-" + d.health.mode : ""}" role="tab" data-mm="sel" data-v="${id}" aria-selected="${state.mm.sel === id}"${mmTip(name, tip)}><span>${esc(name)}<small>${esc(hint)}</small></span><b>${esc(String(n[id]))}</b></button>`).join("") +
    `<div class="mm-sub">Все лежит файлами и читается и правится без окна.</div></div>`;
}
function mmHotHTML(d) {
  const h = d.hot, pct = mmPct(h);
  const topics = h.topics?.length ? h.topics.map((t) => `<span class="mm-chip">${esc(t)}</span>`).join("") : `<span class="muted">тем нет, они появятся с первой записью холодного слоя</span>`;
  return `<h3>HOT.md <span class="muted">· читается в каждой сессии</span></h3>
    <div class="mm-meter ${mmTone(h)}" role="meter" aria-label="Заполнение горячего слоя" aria-valuemin="0" aria-valuemax="${h.limit}" aria-valuenow="${h.runes}"><i style="width:${Math.min(pct, 100)}%"></i></div>
    <p class="mm-count"><b>${mmTokens(h.runes)}</b> из ${mmTokens(h.limit)} знаков · ${pct}% · на глаз ${mmTokens(h.tokens)} токенов на каждый ход</p>
    <form class="mm-limit" data-mm-form="limit"><label for="mm-limit">Потолок, знаков</label>
      <input id="mm-limit" type="number" min="200" max="200000" step="100" value="${h.limit}" inputmode="numeric">
      <button class="ac-btn" type="submit">Сохранить</button>
      <span class="muted">Новому человеку хватает 4 000, свод правил больше. Потолок лежит в memory.json: терминал меряет той же линейкой.</span></form>
    <div class="mm-topics"><span class="muted">Темы холодного слоя:</span> ${topics}</div>
    <div class="mm-acts"><button class="ac-btn" data-mm="who">Обновить «Кто я» из портрета · Touch ID</button></div>
    <pre class="mm-text" tabindex="0" aria-label="Текст HOT.md">${esc(h.text)}</pre>`;
}
function mmColdHTML(d) {
  if (!d.cold.length) return `<h3>cold/</h3><p class="muted">Холодный слой пуст. Запись добавляет <code>kbengine memory add</code> или вы одобряете предложение агента.</p>`;
  return `<h3>cold/ <span class="muted">· ${d.cold.length}</span></h3><ul class="mm-notes">` + d.cold.map((n) =>
    `<li><b class="mono">${esc(n.name)}</b> <span class="mm-chip">${esc(n.topic || "без темы")}</span>${n.origin === "agent" ? ` <span class="mm-chip agent">агент</span>` : ""}<div class="muted">${esc(n.description)}</div></li>`).join("") + `</ul>`;
}
function mmJournalHTML(d) {
  const dec = mhJournalHTML(d);
  const files = d.journal.length
    ? `<h4>Файлы</h4><p class="muted">Отклоненное и перенесенное в горячий слой, handoffs и хроника. В обычный поиск не входят.</p><ul class="mm-notes">${d.journal.slice().reverse().map((f) => `<li class="mono">${esc(f)}</li>`).join("")}</ul>`
    : `<h4>Файлы</h4><p class="muted">Файлов нет.</p>`;
  return `<h3>journal/ <span class="muted">· ${d.journal.length}</span></h3>${dec}${files}`;
}
function mmQueueHTML(d) {
  if (!d.queue.length) return `<h3>Ждет одобрения</h3><p class="muted">Очередь пуста. Агент сам в горячий слой не пишет: его предложения (<code>kbengine memory add --origin agent</code>) придут сюда.</p>`;
  return `<h3>Ждет одобрения <span class="muted">· ${d.queue.length}</span></h3>` + d.queue.map((n) =>
    `<article class="mm-card"><header><b class="mono">${esc(n.name)}</b> <span class="mm-chip">${esc(n.topic)}</span> <span class="muted">ждет ${mhDays(n.waitDays || 0)}</span></header>
      <p>${esc(n.description)}</p>${n.body ? `<pre class="mm-text">${esc(n.body)}</pre>` : ""}
      <div class="mm-acts"><button class="ac-btn pri" data-mm="approve" data-to="cold" data-name="${esc(n.name)}" title="Тема записи попадет в перечень HOT.md: потребуется Touch ID">В холодный слой · Touch ID</button>
        ${state.mm.confirm === n.name
          ? `<span class="mm-confirm" role="alert"><b>Правило «${esc(n.description)}» начнет действовать во всех сессиях агентов.</b> <button class="ac-btn pri" data-mm="approve-yes" data-name="${esc(n.name)}">Подтвердить · Touch ID</button> <button class="ac-btn" data-mm="approve-no">Отмена</button></span>`
          : `<button class="ac-btn" data-mm="approve-ask" data-name="${esc(n.name)}" title="В горячий слой уйдет одна строка: описание станет правилом; потребуется Touch ID">В горячий слой, как правило</button>`}
        <button class="ac-btn" data-mm="reject" data-name="${esc(n.name)}" title="Файл уйдет в journal/, не удалится">Отклонить</button></div></article>`).join("");
}
function mmRender() {
  const host = $("#mm-body"), m = state.mm, d = m.data;
  if (!native()) { host.innerHTML = `<div class="mm-empty"><h3>Память</h3><p class="muted">Экран работает в окне DVK.</p></div>`; return; }
  if (!d) { host.innerHTML = `<div class="mm-empty muted">Читаю…</div>`; return; }
  if (!d.exists) { host.innerHTML = mmEmptyHTML(d); return; }
  const active = document.activeElement;
  const focused = host.contains(active) && active.matches("[data-mm-tip]:focus-visible") ? active : null;
  const pane = { health: mmHealthHTML, hot: mmHotHTML, cold: mmColdHTML, journal: mmJournalHTML, queue: mmQueueHTML }[m.sel](d);
  host.innerHTML = mmAlertHTML(d) + MM_WARN + mmHeadHTML(d) + `<div class="ac-grid mm-grid">${mmTreeHTML(d)}<div class="mm-pane" role="tabpanel">${pane}</div></div>`;
  dropStaleTip();
  if (focused) {
    const same = [...host.querySelectorAll("[data-mm-tip]")].find((item) => item.dataset.mm === focused.dataset.mm &&
      item.dataset.v === focused.dataset.v && item.getAttribute("role") === focused.getAttribute("role"));
    same?.focus({ preventScroll: true });
  }
}
// --- Здоровье памяти (ADR-0008) ----------------------------------------------------
// Чем реже человек смотрит память, тем ниже доверие. Счет и причины считает Go (те же
// числа в терминале: `kbengine memory health`); страница рисует и ведет от ритма к дню,
// от дня к решению, от решения к правилу. Имена с префиксом mh: mm и mem заняты.
const MH_VIEWS = [
  ["pulse", "Пульт", "Посмотрите, из чего складывается оценка здоровья памяти и что можно сделать сейчас."],
  ["rhythm", "Ритм", "Выберите день, чтобы увидеть осмотры памяти и решения за эту дату."],
  ["rules", "Правила", "Здесь только правила из раздела «Правила работы» в HOT.md. Можно увидеть, когда каждое правило подтвердили."],
  ["modes", "Режимы", "Посмотрите, как оценка здоровья влияет на ответы агента и прием новых предложений."],
];
const MH_PARTS = { rhythm: "Давность осмотра", queue: "Очередь предложений", integrity: "Целостность", rules: "Свежесть правил" };
const MH_MODES = {
  ok: ["Доверяю", "ok", "Агент получает ответы памяти без оговорок, его предложения идут в очередь."],
  warn: ["С оговоркой", "warn", "Каждый ответ memory_find и memory_propose несет пометку «память давно не проверялась» и список правил без подтверждения больше 30 дней. Предложения идут в очередь."],
  bad: ["Не доверяю", "bad", "Ответы несут пометку «память не проверена», а memory_propose отказывает, пока вы не осмотрите память."],
};
const MH_KINDS = {
  "approve-hot": ["в горячий слой", "hot"], "approve-cold": ["в холодный слой", "cold"], reject: ["отклонено", "rej"], seal: ["печать подтверждена", "seal"],
  review: ["осмотр", "rev"], "confirm-rule": ["правило подтверждено", "hot"], topics: ["перечень тем", "up"], portrait: ["«Кто я»", "up"], index: ["индекс векторов", "up"], other: ["запись", "up"],
};
const MH_FILTERS = [["all", "Все"], ["hot", "Горячий слой"], ["cold", "Холодный слой"], ["rej", "Отклонено"], ["rev", "Осмотры"], ["up", "Обслуживание"]];
const MH_TILE_GO = { rhythm: `data-mm="hv" data-v="rhythm"`, queue: `data-mm="sel" data-v="queue"`, integrity: `data-mm="sel" data-v="hot"`, rules: `data-mm="hv" data-v="rules"` };
const MH_MON = ["янв", "фев", "мар", "апр", "мая", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"], MH_WD = ["вс", "пн", "вт", "ср", "чт", "пт", "сб"];
const mhNum = (iso) => { const [y, m, d] = iso.split("-").map(Number); return Math.round(Date.UTC(y, m - 1, d) / 864e5); };
const mhIso = (n) => new Date(n * 864e5).toISOString().slice(0, 10);
const mhLabel = (n) => { const x = new Date(n * 864e5); return `${MH_WD[x.getUTCDay()]}, ${x.getUTCDate()} ${MH_MON[x.getUTCMonth()]}`; };
const mhKey = (s) => s.toLowerCase().split(/\s+/).filter(Boolean).join(" ").replace(/\.+$/, "");
const mhTone = (ratio) => (ratio > 0.7 ? "ok" : ratio > 0.4 ? "warn" : "bad");
function mhRuleIndex(h, text) { const k = mhKey(text); return h.rules.findIndex((r) => mhKey(r.text) === k); }
const mhWord = (n, one, few, many) => { const a = Math.abs(n) % 100, b = a % 10; return a > 10 && a < 20 ? many : b === 1 ? one : b >= 2 && b <= 4 ? few : many; };
const mhDays = (n) => `${n} ${mhWord(n, "день", "дня", "дней")}`;
function mhReasonHTML(h, r) {
  const L = (view, label) => `<button class="ac-btn" data-mm="hv" data-v="${view}">${label} →</button>`;
  switch (r.kind) {
    case "seal": return [`HOT.md изменен мимо системы`, `файл правили после последней записи системы: прочитайте его и подтвердите`, `<button class="ac-btn pri" data-mm="seal">Принять · Touch ID</button>`];
    case "queue": return [`Предложения ждут решения: ${r.n}`, `самое старое ждет ${mhDays(h.oldestPendingDays)}`, `<button class="ac-btn" data-mm="sel" data-v="queue">Разобрать →</button>`];
    case "rules": return [`Правил без подтверждения больше 30 дней: ${r.n}`, `агент опирается на них вслепую`, L("rules", "Смотреть правила")];
    case "vectors": return [`Векторы отстали от записей: ${r.n}`, `поиск по смыслу их не видит; нужна локальная Ollama с bge-m3`, `<button class="ac-btn" data-mm="index">Пересобрать векторы</button>`];
    default: return [r.n < 0 ? `Решений в журнале нет` : `Осмотра не было ${mhDays(r.n)}`, `память лежит без суждения человека`, `<button class="ac-btn pri" data-mm="review">Отметить осмотр · Touch ID</button>`];
  }
}
function mhReasonsHTML(h) {
  if (!h.reasons.length) return `<p class="mh-ok">Все в порядке: осмотр свежий, очередь пуста, печать и векторы целы.</p>`;
  return h.reasons.map((r) => { const [t, d, act] = mhReasonHTML(h, r); return `<div class="mh-row"><div><b>${t}</b><div class="muted">${d}</div></div>${act}</div>`; }).join("");
}
function mhPartHint(h, id) {
  const q = h.reasons.find((r) => r.kind === "queue"), seal = h.reasons.find((r) => r.kind === "seal"), vec = h.reasons.find((r) => r.kind === "vectors");
  if (id === "rhythm") return h.idleDays < 0 ? "решений в журнале нет" : `последнее решение ${mhDays(h.idleDays)} назад`;
  if (id === "queue") return q ? `ждет ${q.n}, старшее ${mhDays(h.oldestPendingDays)}` : "очередь пуста";
  if (id === "integrity") return seal ? "HOT.md правили мимо системы" : vec ? `векторов отстало: ${vec.n}` : "печать и векторы в порядке";
  return `устаревших: ${h.staleRules} из ${h.rules.length}`;
}
function mhModePill(h) { const [name, tone] = MH_MODES[h.mode]; return `<span class="mh-pill ${tone}"><i></i>${name}</span>`; }
function mhHeat(h, cur) {
  const today = mhNum(h.today), judged = {};
  for (const e of h.events) if (e.judgment) judged[e.day] = (judged[e.day] || 0) + 1;
  const all = {};
  for (const e of h.events) all[e.day] = (all[e.day] || 0) + 1;
  return Array.from({ length: 91 }, (_, i) => {
    const n = today - 90 + i, iso = mhIso(n), c = judged[iso] || 0;
    const lvl = c >= 2 ? " l2" : c === 1 ? " l1" : all[iso] ? " up" : "";
    return `<button class="${lvl}${n === today ? " today" : ""}${iso === cur ? " sel" : ""}" data-mm="hv" data-v="rhythm" data-day="${iso}" title="${mhLabel(n)}: решений ${c}" aria-label="${mhLabel(n)}: решений ${c}"></button>`;
  }).join("");
}
function mhEventHTML(h, e, withDay = true, withRule = true) {
  const [label, cls] = MH_KINDS[e.kind] || MH_KINDS.other;
  const ri = withRule && (e.kind === "approve-hot" || e.kind === "confirm-rule") ? mhRuleIndex(h, e.text) : -1;
  const link = ri >= 0 ? ` <button class="mh-link" data-mm="hv" data-v="rules" data-rule="${ri}">→ правило</button>` : "";
  const day = withDay ? `<button class="mh-link faint" data-mm="hv" data-v="rhythm" data-day="${e.day}">${mhLabel(mhNum(e.day))}</button>` : "";
  return `<div class="mh-row"><div><span class="mh-chip ${cls}">${label}</span> ${esc(e.text)}${link}</div>${day}</div>`;
}
function mhPulseHTML(d) {
  const h = d.health, [mw, tone] = MH_MODES[h.mode];
  const head = h.mode === "ok" ? "Память в порядке" : h.mode === "warn" ? "Нужно внимание" : "Доверять рано";
  const tiles = h.parts.map((p) => { const t = mhTone(p.value / p.max); return `<button class="mh-tile" ${MH_TILE_GO[p.id]}><span class="mh-cap">${MH_PARTS[p.id]}</span><span class="mh-n ${t}">${Math.round(p.value)}<small> / ${p.max}</small></span><span class="mh-bar ${t}"><i style="width:${(p.value / p.max) * 100}%"></i></span><span class="muted">${esc(mhPartHint(h, p.id))}</span></button>`; }).join("");
  const mini = mhHeat(h, "");
  return `<div class="mh-top"><span class="mh-pill ${tone} lg"><i></i>${head}</span>
      <div class="mh-score ${tone} ${tone === "ok" ? "" : "mh-tone-" + tone}"><b>${h.total}</b><span class="muted"> / 100</span></div>
      <button class="ac-btn pri mh-push" data-mm="review" title="Запишет в журнал, что вы просмотрели память">Отметить осмотр · Touch ID</button></div>
    <div class="mh-bar ${tone} wide ${tone === "ok" ? "" : "mh-tone-" + tone}"><i style="width:${h.total}%"></i></div>
    <div class="mh-tiles">${tiles}</div>
    <h4>Что не так</h4>${mhReasonsHTML(h)}
    <div class="mh-side"><div class="mh-box"><h4>Режим доверия</h4><p>${mhModePill(h)}</p><p class="mh-eff ${tone}">${esc(mw)}: ${esc(MH_MODES[h.mode][2])}</p>
      <button class="mh-link" data-mm="hv" data-v="modes">что меняется на каждой ступени →</button></div>
    <div class="mh-box"><h4>Ритм · 13 недель</h4><p class="muted">Нажмите на день: откроется, что в тот день решали.</p><div class="mh-heat mini">${mini}</div>
      <button class="mh-link" data-mm="hv" data-v="rhythm">весь ритм →</button></div></div>`;
}
function mhRhythmHTML(d) {
  const h = d.health, hv = state.mm.hv, today = mhNum(h.today);
  const last = h.events.filter((e) => e.judgment).map((e) => e.day).sort().pop();
  const cur = hv.day && mhNum(hv.day) <= today && mhNum(hv.day) > today - 91 ? hv.day : last || h.today;
  const days = new Set(h.events.filter((e) => e.judgment).map((e) => e.day));
  const weeks = Array.from({ length: 13 }, (_, w) => Array.from({ length: 7 }, (_, k) => mhIso(today - 90 + w * 7 + k)).some((x) => days.has(x))).filter(Boolean).length;
  const ev = h.events.filter((e) => e.day === cur);
  const idleTone = h.idleDays < 0 || h.idleDays > 14 ? "bad" : h.idleDays > 7 ? "warn" : "ok";
  return `<p class="muted">Каждая клетка — день; чем ярче, тем больше решений человека (обслуживание перечня и индекса не в счет, оно бледнее). Здоровье равно регулярности.</p>
    <div class="mh-heat">${mhHeat(h, cur)}</div>
    <div class="mh-stats"><div><b>${weeks}</b> <span class="muted">из 13 недель с решениями</span></div>
      <div><b class="${idleTone}">${h.idleDays < 0 ? "—" : h.idleDays}</b> <span class="muted">${h.idleDays < 0 ? "решений в журнале нет" : "дн. с последнего решения"}</span></div></div>
    <div class="mh-box"><div class="mh-crumbs"><button class="mh-link" data-mm="hv" data-v="rhythm" data-day="">Ритм</button> › <b>${mhLabel(mhNum(cur))}</b></div>
      <h4>Решений в этот день: ${ev.length}</h4>
      ${ev.length ? ev.map((e) => mhEventHTML(h, e, false)).join("") : `<p class="muted">В этот день ничего не решали.${cur === h.today ? ` <button class="ac-btn" data-mm="review">Отметить осмотр сегодня · Touch ID</button>` : ""}</p>`}
      <p class="muted">Каждое решение остается в journal/decisions.md: что, когда и с каким текстом. <button class="mh-link" data-mm="sel" data-v="journal">весь журнал →</button></p></div>`;
}
function mhRulesHTML(d) {
  const h = d.health, hv = state.mm.hv;
  if (!h.rules.length) return `<p class="muted">Раздел «Правила работы» пуст. Процент рядом с HOT.md показывает заполнение всего файла, включая другие разделы. Здесь появятся правила после добавления в HOT.md или одобрения предложения в горячий слой.</p>`;
  const order = h.rules.map((r, i) => i).sort((a, b) => (h.rules[b].ageDays < 0 ? 9999 : h.rules[b].ageDays) - (h.rules[a].ageDays < 0 ? 9999 : h.rules[a].ageDays));
  const i = hv.rule != null && h.rules[hv.rule] ? hv.rule : order[0], sel = h.rules[i];
  const age = (r) => (r.ageDays < 0 ? "отметки нет" : `подтверждалось ${mhDays(r.ageDays)} назад`);
  const list = order.map((j) => { const r = h.rules[j], f = r.ageDays < 0 ? 0 : Math.max(0, 1 - r.ageDays / 60), t = f > 0.55 ? "ok" : f > 0.2 ? "warn" : "bad";
    return `<button class="mh-rule${j === i ? " sel" : ""}" data-mm="hv" data-v="rules" data-rule="${j}"><span>${esc(r.text)}<span class="muted">${age(r)}</span></span><b class="${r.stale ? "warn" : "ok"}">${r.stale ? "устарело" : "свежее"}</b><span class="mh-bar ${t}"><i style="width:${f * 100}%"></i></span></button>`; }).join("");
  const key = mhKey(sel.text), hist = h.events.filter((e) => (e.kind === "approve-hot" || e.kind === "confirm-rule") && mhKey(e.text) === key).slice().reverse();
  const seen = sel.stale ? `<span class="mh-badge bad">${sel.ageDays < 0 ? "не подтверждалось ни разу" : `проверено ${mhDays(sel.ageDays)} назад`}</span>` : `<span class="mh-badge ok">проверено ${mhDays(sel.ageDays)} назад</span>`;
  const agent = sel.stale ? "это правило агент получит в списке «давно не подтверждалось» в любом режиме" : "это правило агент получит без пометки: оно свежее";
  const stale = h.rules.filter((x) => x.stale).length;
  const bulk = !stale ? "" : state.mm.confirm === "*stale"
    ? `<div class="mm-confirm" role="alert"><b>Вы перечитали ${stale} ${mhWord(stale, "правило", "правила", "правил")} (${h.rules.filter((x) => x.stale).map((x) => "«" + esc(x.text) + "»").join(", ")}) и они верны?</b> <button class="ac-btn pri" data-mm="confirm-all">Подтвердить все · Touch ID</button> <button class="ac-btn" data-mm="confirm-all-no">Отмена</button></div>`
    : `<button class="ac-btn pri" data-mm="confirm-all-ask" title="Один Touch ID, запись в журнале по каждому правилу">Подтвердить все устаревшие (${stale})</button>`;
  return `<div class="mh-cols"><div><p class="muted">Здоровье у каждого правила свое: когда его в последний раз подтверждал человек (одобрение в горячий слой тоже считается).</p>${bulk}${list}</div>
    <div class="mh-stack"><div class="mh-box"><div class="mh-crumbs"><button class="mh-link" data-mm="hv" data-v="rules" data-rule="">Правила</button> › <b>правило ${i + 1}</b></div>
      <h3>${esc(sel.text)}</h3><p>${seen}</p>
      <button class="ac-btn pri" data-mm="confirm" data-i="${i}">Подтвердить сегодня · Touch ID</button>
      <h4>История решений по правилу</h4>${hist.map((e) => mhEventHTML(h, e, true, false)).join("") || `<p class="muted">Решений по этому правилу в журнале нет: правило было в HOT.md до учета.</p>`}</div>
    <div class="mh-box"><h4>Как это увидит агент</h4><p class="muted">${esc(agent)}.</p></div></div></div>`;
}
function mhModesHTML(d) {
  const h = d.health;
  const col = (k, range, items) => `<div class="mh-lvl ${k}${h.mode === k ? " cur" : ""}"><b>${MH_MODES[k][0]}</b><div class="muted">${range}</div><ul>${items.map((x) => `<li>${x}</li>`).join("")}</ul></div>`;
  return `<p class="muted">Режим считается из здоровья (${h.total} из 100) и действует через MCP (<code>kbengine-mcp</code>): он виден агенту в каждом ответе памяти. Сейчас: <b class="${MH_MODES[h.mode][1]}">${MH_MODES[h.mode][0]}</b>.</p>
    <div class="mh-lvls">${col("ok", "здоровье 75 и выше", ["ответы без оговорок; правила без подтверждения все равно называются", "предложения идут в очередь"])}
      ${col("warn", "от 50 до 74", ["ответы несут пометку «давно не проверялась»", "и список правил без подтверждения > 30 дней", "предложения идут в очередь"])}
      ${col("bad", "ниже 50 или правка HOT.md мимо системы", ["ответы несут пометку «память не проверена»", "memory_propose отказывает: очередь приостановлена"])}</div>
    <div class="mh-eff ${MH_MODES[h.mode][1]}">Для агента сейчас: ${esc(MH_MODES[h.mode][2])}</div>
    <p class="muted"><b>Чего режим не закрывает.</b> Агент, который читает HOT.md прямо с диска (а не через MCP), пометок не увидит; это сигнал, а не замок. Он честен ровно в той мере, в какой агент спрашивает память через инструменты.</p>
    <div class="mh-cols"><div class="mh-box"><h4>Что вернет доверие</h4>${mhReasonsHTML(h)}</div>
    <div class="mh-box"><h4>Как считается здоровье</h4><table class="mh-formula"><tr><td>Давность осмотра</td><td>35, минус 1 за каждый день без решений человека</td></tr><tr><td>Очередь</td><td>25, минус 3 за предложение и 0,6 за день ожидания сверх недели</td></tr><tr><td>Целостность</td><td>12 за целую печать HOT.md и 8 за свежие векторы (−2 за отстающий)</td></tr><tr><td>Свежесть правил</td><td>20, средняя свежесть; правило устаревает за 60 дней, «устарело» после 30</td></tr></table>
      <p class="muted">Формула не откалибрована: веса выбраны, а не измерены. То же считает <code>kbengine memory health</code>.</p></div></div>`;
}
function mmHealthHTML(d) {
  const hv = state.mm.hv, view = MH_VIEWS.some(([id]) => id === hv.view) ? hv.view : "pulse";
  const nav = `<div class="mh-nav" role="tablist" aria-label="Здоровье памяти">${MH_VIEWS.map(([id, name, tip]) => `<button role="tab" data-mm="hv" data-v="${id}" aria-selected="${id === view}"${mmTip(name, tip)}>${name}</button>`).join("")}</div>`;
  const body = { pulse: mhPulseHTML, rhythm: mhRhythmHTML, rules: mhRulesHTML, modes: mhModesHTML }[view](d);
  return `<h3>Здоровье <span class="muted">· чем реже смотрите память, тем ниже доверие</span></h3>${nav}<div class="mh-body">${body}</div>`;
}
function mhJournalHTML(d) {
  const h = d.health, jf = state.mm.hv.jf;
  const chips = `<div class="mh-filter">${MH_FILTERS.map(([id, name]) => `<button data-mm="jf" data-v="${id}" aria-pressed="${id === jf}">${name}</button>`).join("")}</div>`;
  const all = h.events.slice().reverse().filter((e) => jf === "all" || (MH_KINDS[e.kind] || MH_KINDS.other)[1] === jf);
  const shown = all.slice(0, 60);
  if (!h.events.length) return `<h4>Журнал решений</h4><p class="muted">Пока пуст: сюда попадет каждое ваше одобрение, отклонение и подтверждение.</p>`;
  return `<h4>Журнал решений</h4><p class="muted">Что вы одобрили, отклонили и подтвердили; только дописывается.</p>${chips}
    ${shown.map((e) => mhEventHTML(h, e)).join("") || `<p class="muted">В этом разрезе решений нет.</p>`}
    ${all.length > shown.length ? `<p class="muted">Показаны последние ${shown.length} из ${all.length}; остальное в journal/decisions.md.</p>` : ""}`;
}
// mmDo runs one action of the screen: блокирует повторное нажатие, после — перечитывает память.
async function mmDo(fn, done) {
  const m = state.mm;
  if (m.busy) return;
  m.busy = true;
  try { const r = await fn(); if (done) toast(...done(r)); }
  catch (e) { toast("Память", " · " + errText(e), null, "bad"); }
  finally { m.busy = false; await mmLoad(); mmRender(); }
}
$("#mm-body").addEventListener("focusin", (e) => {
  const target = e.target.closest("[data-mm-tip]");
  if (!target || (tipFor === target && !tip.hidden)) return;
  hideTip();
  tipFor = target;
  showTip(target);
});
$("#mm-body").addEventListener("focusout", (e) => {
  if (e.target === tipFor && e.target.matches("[data-mm-tip]")) hideTip();
});
$("#mm-body").addEventListener("click", (e) => {
  const b = e.target.closest("[data-mm]");
  if (!b) return;
  const a = b.dataset.mm, name = b.dataset.name;
  if (a === "sel") { state.mm.sel = b.dataset.v; mmRender(); return; }
  if (a === "hv") { // переход внутри «Здоровья»: ритм → день → решение → правило
    const hv = state.mm.hv;
    state.mm.sel = "health"; hv.view = b.dataset.v;
    if ("day" in b.dataset) hv.day = b.dataset.day || null;
    if ("rule" in b.dataset) hv.rule = b.dataset.rule === "" ? null : +b.dataset.rule;
    mmRender(); return;
  }
  if (a === "jf") { state.mm.hv.jf = b.dataset.v; mmRender(); return; }
  const api = native();
  if (a === "init") mmDo(() => api.MemoryInit(), () => ["Память заведена", " · HOT.md, cold/, journal/"]);
  else if (a === "review") mmDo(() => api.MemoryReview(), () => ["Осмотр отмечен", " · запись в журнале решений"]);
  else if (a === "index") mmDo(() => api.MemoryIndex(), (rep) => ["Векторы пересобраны", ` · новых ${rep.embedded}, из индекса ${rep.reused}${rep.failed ? `, отказов ${rep.failed}: служба не смогла встроить запись` : ""}`]);
  else if (a === "confirm-all-ask") { state.mm.confirm = "*stale"; mmRender(); }
  else if (a === "confirm-all-no") { state.mm.confirm = ""; mmRender(); }
  else if (a === "confirm-all") {
    state.mm.confirm = "";
    const texts = state.mm.data.health.rules.filter((x) => x.stale).map((x) => x.text);
    mmDo(() => api.MemoryConfirmRules(texts), () => ["Правила подтверждены", ` · ${texts.length}, запись в журнале по каждому`]);
  }
  else if (a === "confirm") {
    const r = state.mm.data.health.rules[+b.dataset.i];
    if (r) mmDo(() => api.MemoryConfirmRule(r.text), () => ["Правило подтверждено", " · запись в журнале решений"]);
  }
  else if (a === "topics") mmDo(() => api.MemoryTopics(), (ch) => ["Перечень тем", ch ? " · обновлен" : " · уже актуален"]);
  else if (a === "seal") mmDo(() => api.MemorySeal(), () => ["Принято", " · текущий HOT.md подтвержден, запись в журнале решений"]);
  else if (a === "who") mmDo(() => api.MemoryWho(), (ch) => ["«Кто я»", ch ? " · обновлено из портрета, одобренные факты теперь в HOT.md" : " · уже актуально"]);
  else if (a === "reject") mmDo(() => api.MemoryReject(name), () => ["Отклонено", ` · ${name}, файл в journal/`]);
  else if (a === "approve-ask") { state.mm.confirm = name; mmRender(); }
  else if (a === "approve-no") { state.mm.confirm = ""; mmRender(); }
  else if (a === "approve-yes") {
    state.mm.confirm = "";
    mmDo(() => api.MemoryApprove(name, "hot"), () => ["Одобрено", ` · ${name} стало правилом в HOT.md`]);
  }
  else if (a === "approve") {
    const to = b.dataset.to;
    mmDo(() => api.MemoryApprove(name, to), () => ["Одобрено", to === "hot" ? ` · ${name} стало правилом в HOT.md` : ` · ${name} в холодном слое`]);
  }
});
$("#mm-body").addEventListener("submit", (e) => {
  const f = e.target.closest("[data-mm-form]");
  if (!f) return;
  e.preventDefault();
  const n = parseInt($("#mm-limit").value, 10);
  // Пустое поле дало бы NaN, до Go дошел бы 0 («умолчание»), и свой потолок молча сбросился бы.
  if (!Number.isFinite(n)) { toast("Потолок", " · укажите число знаков", null, "bad"); return; }
  const runes = state.mm.data ? state.mm.data.hot.runes : 0;
  if (n < runes) toast("Потолок ниже размера", ` · сейчас в HOT.md ${mmTokens(runes)} знаков, check покажет нарушение`, null, "off");
  mmDo(() => native().MemorySetHotLimit(n), () => ["Потолок сохранен", ` · ${mmTokens(n)} знаков`]);
});


function showYandexConnection() {
  const form = $("#conn-yandex");
  form.hidden = false;
  $("#conn-add-yandex").setAttribute("aria-expanded", "true");
  form.querySelector("input").focus();
}
$("#conn-add-yandex").addEventListener("click", () => {
  const form = $("#conn-yandex");
  if (form.hidden) return showYandexConnection();
  form.hidden = true;
  $("#conn-add-yandex").setAttribute("aria-expanded", "false");
});

$("#conn-list").addEventListener("click", (event) => {
  const shop = event.target.closest("[data-conn-yandex-shop]");
  if (shop) {
    ymCabinet = shop.dataset.connYandexShop;
    connMarkets("yandex");
  }
});

$("#conn-yandex").addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const button = form.querySelector("button[type=submit]");
  const note = $("#conn-yandex-note");
  if (button.disabled) return;
  const app = native();
  if (!app?.AddYandexMarketConnection) {
    note.textContent = "Подключение доступно в приложении DVK.";
    return;
  }
  button.disabled = true;
  lockDraftFields(form, true);
  draftStatus(form, "Проверяем магазин и ключ…");
  try {
    const fields = new FormData(form);
    await app.AddYandexMarketConnection(fields.get("name"), fields.get("campaign"), fields.get("key"));
    form.reset();
    note.textContent = "";
    closeDraft("yandex");
    await renderConnections();
    ($("#conn-list [data-conn-yandex-shop]") || $("#conn-add-yandex")).focus();
  } catch (error) {
    draftStatus(form, errText(error), "bad");
    toast("Не добавлено", " · Яндекс Маркет: " + errText(error), null, "bad", "settings");
  } finally {
    button.disabled = false;
    lockDraftFields(form, false);
  }
});

try {
  const saved = Number(localStorage.getItem("wb-forecast-horizon"));
  if (Number.isInteger(saved) && saved >= 1 && saved <= 365) $("#wb-horizon").value = String(saved);
} catch { /* выбор на этот сеанс */ }
const wbState = { busy: false, seq: 0, selection: {}, orders: null, finance: null, stocks: null, forecast: null };
const wbValue = (value) => value == null || value === "" ? "—" : esc(String(value));
const wbDecimal = value => value == null ? "—" : wbValue(Number(value).toFixed(2));
const wbMoney = (value) => value == null || value === "" ? "—" : esc(String(value)) + " ₽";
const wbOrderFields = [
  ["orders", "Заказы в выборке"], ["buyouts", "Выкупы"], ["cancelled", "Отмены"],
  ["returns", "Возвраты"], ["defective", "Брак"],
  ["unknown", "Другие статусы"],
  ["orderedValue", "Сумма заказов", wbMoney], ["buyoutValue", "Сумма выкупов", wbMoney],
];
const wbFinanceFields = [
  ["revenue", "Выручка", wbMoney], ["commission", "Комиссия", wbMoney],
  ["logistics", "Логистика", wbMoney], ["forPay", "К перечислению за товар", wbMoney],
  ["other", "Прочие удержания", wbMoney], ["bankPayment", "Итого к оплате", wbMoney],
];
function wbSelection() {
  return ["#wb-cabinet", "#wb-from", "#wb-to", "#wb-horizon"].map(id => $(id).value);
}
function wbSyncReports() {
  const [id, from, to, horizon] = wbSelection();
  const keys = {orders: [id, from, to], finance: [id, from, to], stocks: [id], forecast: [id, from, to, horizon]};
  for (const [kind, parts] of Object.entries(keys)) {
    const key = JSON.stringify(parts);
    if (wbState.selection[kind] === key) continue;
    wbState.selection[kind] = key;
    wbState[kind] = null;
    $("#wb-" + kind + "-results").hidden = true;
    $("#wb-" + kind + "-note").textContent = "";
  }
}
function wbSetBusy(busy) {
  wbState.busy = busy;
  $("#wb-shop").querySelectorAll("button, select, input").forEach(control => { control.disabled = busy; });
}
async function openWildberries() {
  const app = native(), note = $("#wb-note"), form = $("#wb-shop");
  if (wbState.busy) return;
  if (!app?.Connections) {
    note.textContent = "Кабинеты Wildberries доступны в приложении DVK.";
    return;
  }
  const seq = ++wbState.seq, select = $("#wb-cabinet"), previous = select.value;
  try {
    const rows = (await app.Connections()).filter(row => row.kind === "wildberries" && row.enabled);
    if (seq !== wbState.seq || wbState.busy) return;
    select.replaceChildren(...rows.map(row => new Option(row.name, row.id)));
    if (rows.some(row => row.id === previous)) select.value = previous;
    if (!$("#wb-to").value) {
      const today = new Intl.DateTimeFormat("sv-SE", { timeZone: "Europe/Moscow" }).format(new Date());
      const yesterday = new Date(today + "T00:00:00Z");
      yesterday.setUTCDate(yesterday.getUTCDate() - (yesterday.getUTCDay() || 7));
      const from = new Date(yesterday);
      from.setUTCDate(from.getUTCDate() - 6);
      $("#wb-from").value = from.toISOString().slice(0, 10);
      $("#wb-to").value = yesterday.toISOString().slice(0, 10);
    }
    form.hidden = rows.length === 0;
    note.textContent = rows.length ? "" : "Подключите кабинет Wildberries в настройках.";
    wbSyncReports();
  } catch (error) {
    if (seq !== wbState.seq) return;
    note.textContent = errText(error);
    toast("Wildberries: подключения недоступны", " · " + note.textContent, null, "bad");
  }
}
function wbKpis(view, fields) {
  return '<div class="mk-kpis">' + fields.map(([field, label, render = wbValue]) =>
    `<div class="mk-kpi"><div class="k">${label}</div><div class="v">${render(view?.[field])}</div></div>`).join("") + "</div>";
}
function wbTable(title, rows, fields) {
  const section = document.createElement("section");
  section.className = "mk-cn-card wb-table-card";
  const list = Array.isArray(rows) ? rows : [];
  section.innerHTML = `<h4>${title} · ${fmt(list.length)}</h4>`;
  if (!list.length) {
    section.insertAdjacentHTML("beforeend", '<p class="muted">Нет данных.</p>');
    return section;
  }
  const scroll = document.createElement("div");
  scroll.className = "mk-scroll";
  const table = document.createElement("table");
  table.className = "mk-table";
  table.innerHTML = `<thead><tr>${fields.map(([, label]) => `<th scope="col">${label}</th>`).join("")}</tr></thead><tbody></tbody>`;
  scroll.append(table);
  section.append(scroll);
  const pager = document.createElement("button");
  pager.type = "button";
  pager.className = "btn";
  let offset = 0;
  function showNext() {
    const page = list.slice(offset, offset + 100);
    table.tBodies[0].insertAdjacentHTML("beforeend", page.map(row => `<tr>${fields.map(([field, , render = wbValue]) =>
      `<td>${render(row[field])}</td>`).join("")}</tr>`).join(""));
    offset += page.length;
    pager.hidden = offset >= list.length;
    pager.textContent = `Показать еще (${fmt(offset)} из ${fmt(list.length)})`;
  }
  pager.addEventListener("click", showNext);
  section.append(pager);
  showNext();
  return section;
}
function wbRender(kind, view) {
  const result = $("#wb-" + kind + "-results");
  result.replaceChildren();
  if (kind === "orders") {
    result.innerHTML = '<p class="muted">Заказы по дате последнего статуса. Сумма выкупов по цене продавца; финансовая выручка сверяется отдельно.</p>' + wbKpis(view, wbOrderFields);
    result.append(wbTable("По товарам", view.rows, [["sku", "SKU"], ["article", "Артикул"], ...wbOrderFields]));
  } else if (kind === "stocks") {
    result.innerHTML = '<p class="muted">Доступное количество и товары в пути показаны отдельно. Отрицательный ID — агрегат WB; разбивка по складам РФ может быть недоступна. WB обновляет данные каждые 30 минут. Указано время получения отчета; источники и страницы могут обновляться независимо. Учет складских операций DVK независим.</p>';
    for (const [source, title] of [[view.fbw, "FBW / FBO — склады WB"], [view.fbs, "FBS — склады продавца (включая другие модели продавца)"]]) {
      const status = document.createElement("p");
      status.className = "muted";
      status.textContent = title + " · " + (source?.report?.loadedAt || "Источник недоступен: " + (source?.warning || "нет ответа"));
      result.append(status);
      if (source?.report) {
        result.append(wbTable(title, source.report.rows, [
          ["nmId", "Артикул WB"], ["chrtId", "Размер"], ["warehouseId", "ID склада"],
          ["warehouseName", "Склад"], ["regionName", "Регион"], ["quantity", "Доступно"],
          ["inWayToClient", "К клиенту"], ["inWayFromClient", "От клиента"],
        ]));
      }
    }
  } else if (kind === "forecast") {
    result.innerHTML = '<p class="muted">Заказы и выкупы из воронки продаж по дате заказа. Выкупы, отмены и возвраты могут уточняться позже. Финансовая реализация сверяется отдельно. Прогноз = количество за выбранные календарные дни / число дней × горизонт. «—» означает отсутствие данных. Прогноз не учитывает сезонность.</p>';
    result.append(wbTable("Прогноз на " + wbValue(view.horizon) + " дней по " + wbValue(view.days) + " дням истории", view.rows, [
      ["nmId", "Артикул WB"], ["article", "Артикул продавца"], ["title", "Товар"],
      ["orders", "Заказы"], ["buyouts", "Выкупы"], ["ordersPerDay", "Заказов в день", wbDecimal],
      ["buyoutsPerDay", "Выкупов в день", wbDecimal], ["forecastOrders", "Прогноз заказов", wbDecimal],
      ["forecastBuyouts", "Прогноз выкупов", wbDecimal],
    ]));
  } else {
    if (!view.confirmed) {
      result.innerHTML = '<p class="muted">За этот период нет подтвержденного снимка. Нажмите «Обновить финансовый снимок».</p>';
      result.hidden = false;
      return;
    }
    result.innerHTML = '<p class="muted">Сверено с итогами отчетов реализации. Комиссия и эквайринг уже учтены в сумме к перечислению за товар. Итого к оплате не является чистой прибылью.</p>' + wbKpis(view.totals, wbFinanceFields);
    result.append(wbTable("Юнит-экономика по товарам до себестоимости", view.products, [
      ["sku","SKU",value=>value ? wbValue(value) : "Без SKU"],
      ["netUnits","Продано минус возвращено"],
      ["revenue","Выручка",wbMoney],["commission","Комиссия",wbMoney],["logistics","Логистика",wbMoney],
      ["other","Прочие удержания",wbMoney],["bankPayment","К оплате",wbMoney],["perUnit","На единицу до себестоимости",wbMoney],
    ]));
    result.append(wbTable("Операции", view.rows, [
      ["id", "ID"], ["sku", "SKU"], ["kind", "Операция"], ["amount", "Сумма", wbMoney],
      ...wbFinanceFields.filter(([field]) => ["commission", "logistics", "forPay","other","bankPayment"].includes(field)),
    ]));
    result.append(wbTable("Изменения снимка", view.changes, [
      ["id", "ID"], ["kind", "Изменение",value=>wbValue({added:"Добавлено",revised:"Изменено",removed:"Исключено"}[value]||value)], ["previous", "Было",wbMoney], ["current", "Стало",wbMoney],
    ]));
  }
  result.hidden = false;
}
async function wbLoad(kind, refresh = false) {
  const app = native(), note = $("#wb-" + kind + "-note");
  if (wbState.busy || !$("#wb-cabinet").reportValidity()) return;
  if (kind !== "stocks" && (!$("#wb-from").reportValidity() || !$("#wb-to").reportValidity())) return;
  if (kind === "forecast" && !$("#wb-horizon").reportValidity()) return;
  const [id, from, to, horizon] = wbSelection();
  if (kind !== "stocks" && from > to) {
    note.textContent = "Дата начала должна быть не позже даты окончания.";
    toast("Wildberries", " · " + note.textContent, null, "bad");
    return;
  }
  wbSyncReports();
  wbSetBusy(true);
  note.textContent = kind === "stocks" ? "Загружаем два источника остатков (до 5 минут)…" : kind === "forecast" ? "Загружаем воронку продаж (до 5 минут)…" : kind === "orders" ? "Загружаем заказы…" : refresh ? "Обновляем финансовый снимок…" : "Читаем сохраненный финансовый снимок…";
  try {
    const method = {orders: "MarketsWBLoad", finance: "MarketsWBFinance", stocks: "MarketsWBStocks", forecast: "MarketsWBForecast"}[kind];
    if (!app?.[method]) {
      throw new Error("Отчет пока недоступен в этой сборке DVK.");
    }
    const view = kind === "stocks" ? await app[method](id) : kind === "forecast" ? await app[method](id, from, to, Number(horizon)) : kind === "orders" ? await app[method](id, from, to) : await app[method](id, from, to, refresh);
    if (!view) throw new Error("Снимок недоступен. Попробуйте обновить отчет.");
    wbState[kind] = view;
    wbRender(kind, view);
    const date = kind === "finance" ? view.checkedAt : view.loadedAt;
    const confirmed = kind === "finance" ? (view.confirmed ? " · сверено" : " · подтверждение отсутствует") : "";
    const accountName = [...$("#wb-cabinet").options].find(option=>option.value===id)?.textContent;
    note.textContent = [accountName || view.account, [view.from, view.to].filter(Boolean).join(" — "), date].filter(Boolean).join(" · ") + confirmed;
    if (kind === "stocks") {
      const completed = [view.fbw, view.fbs].filter(source => source?.report).length;
      note.textContent += completed === 2 ? " · Оба источника получены" : completed === 1 ? " · Источники неполны: получен один из двух" : " · Ни один источник не получен";
      if (completed !== 2) {
        toast("Wildberries", " · " + note.textContent, null, "bad");
        return;
      }
    }
    toast("Wildberries", " · " + ({orders: "Заказы загружены", finance: "Финансовый снимок открыт", stocks: "Остатки проверены", forecast: "Прогноз рассчитан"}[kind]));
  } catch (error) {
    const previous = wbState[kind];
    const previousDate = previous?.[kind === "finance" ? "checkedAt" : "loadedAt"];
    note.textContent = errText(error) + (previous ? " · Показан предыдущий снимок" + (previousDate ? " от " + previousDate : "") : "");
    toast("Wildberries: отчет недоступен", " · " + errText(error), null, "bad");
  } finally {
    wbSetBusy(false);
  }
}
$("#wb-open-settings").addEventListener("click", async () => {
  await openSettings("conn");
  if (!$("#wb-cabinet").options.length) showWBConnection();
});
$("#wb-shop").addEventListener("change", event => {
  if (event.target.id === "wb-horizon" && event.target.validity.valid) {
    try { localStorage.setItem("wb-forecast-horizon", event.target.value); } catch { /* выбор на этот сеанс */ }
  }
  wbSyncReports();
});
$("#wb-shop").addEventListener("submit", event => {
  event.preventDefault();
  const section = $("[data-market-content=wb]").dataset.wbSection;
  wbLoad(section === "wb-stocks" ? "stocks" : section === "wb-forecast" ? "forecast" : "orders");
});
$("#wb-stocks-load").addEventListener("click", () => wbLoad("stocks"));
$("#wb-forecast-load").addEventListener("click", () => wbLoad("forecast"));
$("#wb-finance").addEventListener("click", () => wbLoad("finance"));
$("#wb-finance-refresh").addEventListener("click", () => wbLoad("finance", true));

let ymCabinet = "";
let ymOpenSeq = 0;
function yandexDates() {
  if ($("#ym-from").value && $("#ym-to").value) return;
  const today = new Intl.DateTimeFormat("sv-SE", { timeZone: "Europe/Moscow" }).format(new Date());
  const from = new Date(today + "T00:00:00Z");
  from.setUTCDate(from.getUTCDate() - 6);
  $("#ym-from").value = from.toISOString().slice(0, 10);
  $("#ym-to").value = today;
}
async function openYandexMarket() {
  const seq = ++ymOpenSeq;
  const app = native();
  const form = $("#ym-shop"), connect = $("#ym-connect"), note = $("#ym-note");
  form.hidden = true;
  connect.hidden = true;
  if (!app?.MarketsYandex) {
    note.textContent = "Кабинеты Яндекс Маркета доступны в приложении DVK.";
    return;
  }
  note.textContent = "Читаем подключенные магазины…";
  try {
    const rows = (await app.Connections()).filter(row => row.kind === "yandex-market" && row.enabled);
    if (seq !== ymOpenSeq) return;
    const select = $("#ym-cabinet");
    select.replaceChildren(...rows.map(row => new Option(row.name, row.id)));
    if (rows.some(row => row.id === ymCabinet)) select.value = ymCabinet;
    form.hidden = rows.length === 0;
    if (!rows.some(row => row.id === ymCabinet)) $("#ym-results").hidden = true;
    connect.hidden = rows.length !== 0;
    note.textContent = $("#ym-results").hidden ? "" : $("#ym-results").dataset.summary || "";
    yandexDates();
  } catch (error) {
    if (seq === ymOpenSeq) note.textContent = errText(error);
  }
}
$("#ym-open-settings").addEventListener("click", async () => {
  await openSettings("conn");
  if (!$("#ym-cabinet").options.length && native()?.AddYandexMarketConnection) showYandexConnection();
});

const YM_ORDER = {
  DELIVERED: "Доставлен", CANCELLED: "Отменен", PROCESSING: "В обработке", DELIVERY: "В доставке",
  PICKUP: "Ожидает получения", RETURNED: "Возвращен", UNPAID: "Не оплачен", PENDING: "Ожидает обработки",
};
function renderYandexMarket(view) {
  const container = $("#ym-results");
  const pageLimit = 100;
  const applied = [
    ["orders", "Заказы за период", view.orders, (order) =>
      `<b>№ ${esc(String(order.id))}</b><span>${esc(YM_ORDER[order.status] || order.status)}</span>
       <span class="muted">${order.created ? esc(shDay(order.created.slice(0, 10))) : ""}</span>`],
    ["stocks", "Остатки по складам", view.stocks, (row) =>
      `<b>${esc(row.sku)}</b><span class="muted">Склад ${esc(String(row.warehouseId))}</span>
       <span>${row.available == null ? "Нет данных" : fmt(row.available) + " шт."}</span>`],
  ];
  const delivered = view.orders.filter(order => order.status === "DELIVERED");
  const inStock = new Set(view.stocks.filter(row => row.available > 0).map(row => row.sku));
  const kpis = [["Заказы", view.orders.length, "за выбранный период"],
    ["Доставлено", delivered.length, "за выбранный период"], ["Товары в наличии", inStock.size, "по всем складам"]];
  const summary = `<div class="mk-kpis">${kpis.map(([title, count, note]) =>
    `<div class="mk-kpi"><div class="k">${title}</div><div class="v">${fmt(count)}</div><div class="s">${note}</div></div>`).join("")}</div>`;
  container.innerHTML = summary + '<div class="ym-report-grid">' + applied.map(([kind, title, rows, render]) => `<section class="mk-cn-card ym-report" data-ym-report="${kind}">
    <h4>${title} · ${fmt(rows.length)}</h4>
    ${rows.length > pageLimit ? `<p class="muted">Первые ${pageLimit} из ${fmt(rows.length)}</p>` : ""}
    ${rows.length ? `<ul>${rows.slice(0, pageLimit).map(row => `<li>${render(row)}</li>`).join("")}</ul>` : '<p class="muted">Нет данных.</p>'}
  </section>`).join("") + "</div>";
  container.hidden = false;
  container.dataset.summary = "Остатки показаны на момент загрузки.";
  $("#ym-note").textContent = container.dataset.summary;
}
$("#ym-shop").addEventListener("submit", async (event) => {
  event.preventDefault();
  const button = event.currentTarget.querySelector("button[type=submit]");
  const note = $("#ym-note");
  if (button.disabled) return;
  button.disabled = true;
  const controls = [...event.currentTarget.querySelectorAll("select, input")];
  const [cabinet, from, to] = controls.map(control => control.value);
  controls.forEach(control => { control.disabled = true; });
  ymCabinet = cabinet;
  note.textContent = "Загружаем заказы и остатки…";
  $("#ym-results").hidden = true;
  try {
    renderYandexMarket(await native().MarketsYandex(cabinet, from, to));
  } catch (error) {
    note.textContent = errText(error);
  } finally {
    controls.forEach(control => { control.disabled = false; });
    button.disabled = false;
  }
});
$("#ym-shop").addEventListener("change", () => {
  $("#ym-results").hidden = true;
  $("#ym-note").textContent = "";
});

const marketAttention = initMarketAttention($("#mk-attention"), native, (pane, target) => {
  if (pane === "shop" && sh.loading) {
    mkErr("Идёт загрузка магазина. Проверьте отклонения после её завершения.");
    return;
  }
  return mkTab(pane, target);
}, (message, bad) => toast("Telegram · Ozon", " · " + message, null, bad ? "bad" : "info"));
const marketDraft = initMarketDraft($("#mk-draft"), native, shCabinets, mkReadNichePaths, async (added, isCurrent) => {
  const startingTab = state.tab;
  await initialModules;
  if (!isCurrent() || state.tab !== startingTab) return false;
  const canOpen = moduleKeys().includes("module:markets");
  const title = added ? "Ссылка сохранена" : "Аналог уже в источниках";
  if (!canOpen) {
    toast(title, " · включите «Маркеты», чтобы открыть черновик Ozon");
    return false;
  }
  if (state.tab !== "module:markets") pickTab("module:markets");
  if ($("#mk-draft").hidden) mkTab("draft", undefined, { deferDraftNiches: true });
  toast(title, "");
  return true;
});
async function openOzonTelegramSummary(id) {
  await initialModules;
  if (!moduleKeys().includes("module:markets")) {
    toast("Сводка Ozon", " · включите «Маркеты», чтобы открыть сводку", null, "off");
    return;
  }
  const navigation = navigationVersion;
  const tab = state.tab;
  const attention = marketAttention.version();
  const isCurrent = () => navigation === navigationVersion && tab === state.tab &&
    attention === marketAttention.version();
  let summary;
  try {
    summary = await native().MarketsOzonTelegramSummary(id);
  } catch {
    if (!isCurrent()) return false;
    toast("Сводка Ozon недоступна", "", null, "off");
    return;
  }
  if (!isCurrent()) return false;
  if (state.tab !== "module:markets") pickTab("module:markets");
  await mkTab("attention", summary);
}
watchOzonHandoff(native(), window.runtime, marketDraft.previewAnalog, openOzonTelegramSummary,
  $("#attention-next-summary"), () => state.tab === "module:markets" && !$("#mk-attention").hidden);
