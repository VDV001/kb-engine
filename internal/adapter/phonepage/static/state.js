// Логика страницы телефона без DOM и сети (#622): привязка, разбор ящика,
// base64 — проверяется тестом phonepage в node (ревью #636).

const hex = (b) => Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");

// repair returns the state after scanning a QR. Тот же ключ (телефон привязан
// снова, ключ у сервера прежний) — номер ящика, счетчик, отправитель и seen
// прежние: иначе весь ящик проигрался бы поверх истории. Новый ключ — заново,
// но история чатов остается на телефоне.
export function repair(prev, pair, newSender) {
  if (prev?.pair && sameKey(prev.pair.keyId, pair.keyId)) {
    return { ...prev, pair, counter: BigInt(prev.counter ?? 0), outbox: prev.outbox || [] };
  }
  return { pair, sender: newSender, counter: 0n, after: 0, seen: {}, chats: prev?.chats || {}, outbox: [] };
}

// rebinds tells whether pairing with keyId moves an already paired phone to
// another key: такую привязку человек подтверждает сам — ссылку с чужим ключом
// может прислать кто угодно (ревью безопасности #636).
export function rebinds(prev, keyId) {
  return !!prev?.pair && !sameKey(prev.pair.keyId, keyId);
}

const lastPhoneQuestion = (c) => c?.msgs.findLast((m) => m.who === "me" && !m.window);
const latestQuestion = (c) => c?.msgs.findLast((m) => m.who === "me" && !m.answered && !m.refusal);
const matchesRequest = (p, q, own) => !p.request || (q?.counter === p.request && (q.sender || own) === p.requestSender);
const boundRequest = (p, q, own) => typeof p.request === "string" && /^[1-9][0-9]*$/.test(p.request) &&
  q?.counter === p.request && (q.sender || own) === p.requestSender;

const findBoundPhoneRequest = (c, p, own) => c?.msgs.find((m) => m.who === "me" && boundRequest(p, m, own));

function preserveAcceptance(c) {
  const q = lastPhoneQuestion(c);
  if (c.accepted && !c.windowTurn && q && !q.answered && !q.refusal) q.accepted = true;
}

function clearProgress(c) {
  delete c.accepted;
  delete c.executor;
  delete c.step;
}

function executionNotice(st, chat, c, p, own) {
  const listening = c?.listeningRequest;
  const dictated = boundRequest(p, listening, own);
  const request = dictated ? listening : findBoundPhoneRequest(c, p, own);
  if (!request) return false;
  const active = !dictated && !c.windowTurn && request === lastPhoneQuestion(c);
  if (!dictated && (request.answered || request.refusal || (active && !c.pending && !request.execution))) return false;
  if (request.execution?.kind === p.kind ||
      (p.kind === "unconfirmed" && (request.acceptedBy || request.accepted || (active && c.accepted) || request.execution?.kind === "interrupted"))) return false;

  request.execution = { kind: p.kind, executor: typeof p.executor === "string" ? p.executor : "" };
  if (dictated) delete c.listening;
  else {
    request.sent = true;
    if (active) {
      c.pending = false;
      clearProgress(c);
    }
  }
  // Статус от окна подтверждает доставку даже при потерянном ответе на POST.
  if (p.requestSender === own) {
    for (const item of st.outbox || []) if (item.chat === chat && item.counter === p.request) item.drop = true;
  }
  return true;
}

function executionProgress(c, p, own, who) {
  if (!c || (p.kind === "step" && !p.text)) return false;
  const listening = c.listeningRequest;
  const dictated = boundRequest(p, listening, own);
  const request = dictated ? listening : p.request ? findBoundPhoneRequest(c, p, own) : latestQuestion(c);
  const validated = boundRequest(p, request, own) && typeof p.executor === "string" && !!p.executor.trim();
  if (request?.execution && (request.execution.kind !== "unconfirmed" || !validated)) return false;
  if (request?.acceptedBy && (!validated || request.acceptedBy !== who)) return false;
  if (dictated) {
    if (!validated) return false;
    request.acceptedBy = who;
    delete request.execution;
    delete request.timedOut;
    c.listening ||= Date.now();
    return true;
  }
  if (request?.answered || request?.refusal || !matchesRequest(p, request, own)) return false;
  const active = !p.request || (!c.windowTurn && request === lastPhoneQuestion(c));
  if (active && !c.pending && !request?.execution) return false;
  if (validated) {
    request.acceptedBy = who;
    delete request.execution;
  }
  if (!active) return validated;
  if (validated) c.pending = true;
  if (p.kind === "accepted" || p.executor) {
    c.accepted = true;
    c.executor = p.executor || "";
  }
  if (p.kind === "step") c.step = p.text;
  return true;
}

// Keep the identity after timeout, so a delayed recovery can still resolve it.
export function expireDictation(c, now) {
  if (typeof c?.listening !== "number" || now - c.listening <= 300_000) return false;
  delete c.listening;
  if (c.listeningRequest) c.listeningRequest.timedOut = true;
  return true;
}

export function executionText(status) {
  if (status?.kind === "interrupted") return "Обработка запроса прервана" + (status.executor ? " · " + status.executor : "");
  if (status?.kind === "unconfirmed") return "Не удалось подтвердить, что компьютер взял запрос в работу";
  return "";
}

// historyGap returns the missing interval before the first retained message.
export function historyGap(after, first) {
  if (!Number.isSafeInteger(after) || !Number.isSafeInteger(first) || after <= 0 || first - after <= 1) return null;
  return { from: after + 1, to: first - 1 };
}

// Schedule both reads and the marker write in one IndexedDB transaction.
// The returned reader is used only after the transaction commits.
export function queueHistoryGap(store, first, keyId, activeCursor) {
  const key = "mail-history-gap";
  const state = store.get("state"), marker = store.get(key);
  let gap = null;
  marker.onsuccess = () => {
    const after = activeCursor(state.result);
    if (!Number.isSafeInteger(after) || after <= 0) return;
    const previous = marker.result;
    const reported = previous?.keyId && sameKey(previous.keyId, keyId) ? previous.through : 0;
    gap = historyGap(Math.max(after, reported), first);
    if (gap) store.put({ keyId, through: gap.to }, key);
  };
  return () => gap;
}

// take applies one message of the mailbox; o — открытое (null — чужое,
// поддельное). Номер ящика двигается всегда; ответ — «чат изменился,
// перерисовать».
export function take(st, m, o) {
  st.after = Math.max(st.after, m.seq);
  if (!o) return false;
  const who = hex(o.sender);
  const key = m.chat + "|" + m.from + "|" + who;
  if (o.counter <= BigInt(st.seen[key] || "0")) return false; // повтор: сервер мог прислать еще раз
  st.seen[key] = o.counter.toString();
  let p;
  try { p = JSON.parse(new TextDecoder().decode(o.plain)); } catch { return false; }
  const at = Date.parse(m.at) || Date.now();
  const own = hex(st.sender);
  if (m.from === "desk") st.lastDesk = Math.max(st.lastDesk || 0, at);
  if (m.chat === deskChat(st)) return desked(st, m, p);
  if (m.chat.startsWith("desk-")) return false; // состояние окна для другого телефона того же ключа
  if (m.chat === searchChat(st)) return found(st, m, p);
  if (m.chat.startsWith("search-")) return false; // поиск другого телефона того же ключа
  if (st.gone?.[m.chat]) return false; // удаленный чат: поздний ответ или отказ его не возвращают (ревью #662)
  if (m.from === "desk" && (p.kind === "remember" || p.kind === "memory")) return remembered(st.chats[m.chat], p);
  if (m.from === "desk" && (p.kind === "interrupted" || p.kind === "unconfirmed")) {
    return executionNotice(st, m.chat, st.chats[m.chat], p, own);
  }
  if (m.from === "desk" && (p.kind === "accepted" || p.kind === "step")) {
    return executionProgress(st.chats[m.chat], p, own, who);
  }
  if (m.from === "desk" && (p.kind === "rename" || p.kind === "delete" || p.kind === "edited")) { // один чат в двух местах (#649)
    if (p.kind === "edited" || !st.chats[m.chat]) return false; // подтверждение — правка уже на телефоне
    // Чат окна выпал из 50 (#669): с неотправленным вопросом он остается — окно
    // ответит на него новым чатом, написанное не пропадет (ревью #675).
    if (p.kind === "delete" && p.text === "evicted" && st.chats[m.chat].msgs.some((x) => x.who === "me" && x.sent === false)) return false;
    if (p.kind === "delete") forget(st, m.chat);
    else st.chats[m.chat].title = p.text;
    return true;
  }
  if (m.from === "desk" && p.kind === "asked") { // вопрос, заданный в окне (#669): заводит чат окна на телефоне
    const c = (st.chats[m.chat] ||= { title: trimChatTitle(p.title || "Чат"), msgs: [], updated: 0 });
    preserveAcceptance(c);
    clearProgress(c);
    c.msgs.push({ who: "me", text: p.text || "", at, sent: true, window: true });
    c.pending = true; // ответ окна идет следом
    c.windowTurn = true; // его ответ без источников и счетчика — свои не сбрасывать (ревью #675)
    c.updated = Date.now();
    return true;
  }
  if (m.from === "desk" && p.kind === "history") { // история чата окна пачкой (#669, ревью #675)
    const c = (st.chats[m.chat] ||= { title: trimChatTitle(p.title || "Чат"), msgs: [], updated: 0 });
    for (const x of p.history || []) {
      c.msgs.push({ who: "me", text: x.q || "", at, sent: true, window: true });
      c.msgs.push({ who: "desk", text: x.a || "", at, sources: [] });
    }
    c.updated = Date.now();
    return true;
  }
  const listening = st.chats[m.chat]?.listeningRequest;
  const matchesListening = listening?.execution || listening?.timedOut ? boundRequest(p, listening, own) : matchesRequest(p, listening, own);
  if (m.from === "desk" && (p.kind === "heard" || (p.kind === "error" && listening && matchesListening))) {
    const c = st.chats[m.chat];
    if (!c || !matchesListening) return false;
    delete c.listening; // «heard» — ответ только диктовке: «ждет» вопроса не трогает (повторное ревью #660)
    delete c.listeningRequest;
    if (p.kind === "error") c.listenError = VOICE_WORDS[p.text] || p.text;
    else c.heard = p.text || "";
    return true;
  }
  const answer = m.from === "desk" && (p.kind === "answer" || p.kind === "error");
  const voice = p.kind === "voice-v2" && p.text === "ask";
  if (!answer && !(m.from === "phone" && (p.kind === "question" || p.kind === "question-v2" || voice))) return false;
  const c = (st.chats[m.chat] ||= { title: "Чат", msgs: [], updated: 0 });
  if (answer) {
    const active = latestQuestion(c);
    const phone = lastPhoneQuestion(c);
    const waitingForVoice = phone?.voice && phone.counter && !phone.answered && !phone.refusal && !phone.execution;
    const q = p.request ? findBoundPhoneRequest(c, p, own) : active?.execution || waitingForVoice ? undefined : active;
    const finishesActive = p.request ? !!q && !c.windowTurn && q === phone && !q.answered && !q.refusal : !active?.execution && !waitingForVoice;
    const withFile = q?.attach;
    const text = p.kind === "error" ? (withFile && ATTACH_WORDS[p.text]) || VOICE_WORDS[p.text] || p.text : p.text;
    c.msgs.push({ who: p.kind === "error" ? "error" : "desk", text, at, sources: p.sources || [],
      ...(p.kind === "answer" && p.model && { model: p.model }), ...(p.executor && { executor: p.executor }) });
    if (q) {
      q.answered = true;
      delete q.execution;
      delete q.acceptedBy;
      delete q.accepted;
    }
    if (finishesActive) {
      c.pending = false;
      clearProgress(c);
    }
    // Без счета провайдера — без круга, как в окне; сбой хода круг не трогает:
    // в окне он ничего не сохраняет и прежний счет остается (ревью #654).
    if (!listening && finishesActive) delete c.listening;
    const voiceQuestion = p.request ? q : c.msgs.findLast((x) => x.who === "me" && x.voice && !x.counter && !x.execution);
    if (voiceQuestion?.voice) {
      if (p.heard) voiceQuestion.text = p.heard;
      // Only the active conversation may read the answer and resume its mic.
      const latestOwn = c.msgs.findLast((x) => x.who === "me" && !x.window && (x.sender || own) === own);
      if (p.heard && p.kind === "answer" && p.requestSender === own && voiceQuestion === latestOwn) {
        c.say = { text: p.text, at, counter: p.request, sender: own };
      }
      delete voiceQuestion.voice;
    }
    if (!p.request && c.windowTurn) delete c.windowTurn; // ход окна: источники и счетчик чата — прежние
    else if (finishesActive) {
      if (p.context?.used > 0) c.context = { used: p.context.used, window: p.context.window || 0 };
      else if (p.kind === "answer") delete c.context;
      if (p.kind === "answer") c.only = p.only?.length ? p.only : undefined; // источники чата — от окна (#647); нет — все
      if (p.kind === "answer" && p.pick) confirmPick(c, p.pick); // выбор телефона подтвержден окном (#657)
    }
  } else {
    const counter = o.counter.toString();
    const sent = c.msgs.find((x) => x.who === "me" && x.counter === counter && (x.sender || own) === who);
    if (sent) {
      sent.sent = true; // свой вопрос дошел: в чате он уже есть
    } else {
      const question = voice ? "🎤 вопрос голосом" : p.attach?.name ? "📎 " + p.attach.name + (p.text ? "\n" + p.text : "") : p.text;
      if (!c.msgs.length) c.title = trimChatTitle(question);
      asked(c, question, counter, at, who);
      Object.assign(c.msgs.at(-1), { sent: true, ...(voice && { voice: true }), ...(p.attach && { attach: true }) });
    }
  }
  c.updated = Date.now();
  return true;
}

function trimChatTitle(text) {
  return Array.from(text).slice(0, 60).join("");
}

// forget deletes chat id on the phone (ревью #662): чат, его неотправленное из
// исходящих (вопрос удаленного чата не стоит платного хода) и метка «удален» —
// поздний ответ окна не заведет чат-призрак. Неотправленное помечается в том
// же массиве: отправка держит его голову через await (ревью #665).
// ponytail: метки «удален» копятся по одной на удаленный чат (16 байт id);
// станут заметны — забывать старше месяца.
export function forget(st, id) {
  delete st.chats[id];
  (st.gone ||= {})[id] = 1;
  for (const o of st.outbox || []) if (o.chat === id) o.drop = true;
}

// waitView is what the waiting question of chat c shows (#646).
// В очереди → отправлено → компьютер принял → шаг хода; ответ снимает ожидание.
// silent — окно молчит дольше asleep: принятый вопрос оно уже не переспросит.
export function waitView(c, silent = false) {
  const who = c.executor || "Компьютер";
  if (c.accepted && silent) return { text: who + " принял вопрос и замолчал. Проверьте компьютер перед повтором.", step: "" };
  if (c.accepted) return { text: who + " принял · отвечает", step: typeof c.step === "string" ? c.step : "" };
  const q = latestQuestion(c);
  return { text: q && q.sent === false ? "Ждет отправки" : "Отправлено · ждет компьютер", step: "" };
}

// Пороги — как CTX_HINT_AT и CTX_WARN_AT окна (desktop/frontend/app.js).
const CTX_HINT_AT = 0.5, CTX_WARN_AT = 0.8;

// ctxView is the context ring of a chat (#647): x — заполнение из ответа,
// talked — в чате уже был ответ. Счета нет: после разговора — «—», как в окне,
// до него — круга нет. over — запрос уже не помещается в окно модели.
//
// ponytail: заполнение — снимок последнего ответа: сжатие чата и новый размер
// окна модели в окне дойдут до телефона только со следующим ответом. Путь —
// состояние окна в ящике (#647, выбор модели и источников).
export function ctxView(x, talked = false) {
  if (!(x?.used > 0)) return talked ? { text: "—", tone: "ok", fill: 0, unknown: true } : null;
  if (!x.window) return { text: "?", tone: "ok", fill: 0 };
  const f = x.used / x.window;
  return { text: Math.round(f * 100) + "%", tone: f >= CTX_WARN_AT ? "bad" : f >= CTX_HINT_AT ? "warn" : "ok", fill: Math.min(1, f), over: f >= 1 };
}

// asked starts a new question in chat c (#646): его ожидание — с нуля.
export function asked(c, text, counter, at, sender) {
  preserveAcceptance(c);
  c.msgs.push({ who: "me", text, at, counter, sent: false, ...(sender && { sender }) });
  c.pending = true;
  c.updated = at;
  clearProgress(c); // «принял» и шаг — прежнего вопроса (ревью #653)
}

// posted marks the question of outbox item o sent: сервер его принял, ждать
// своего эха из ящика (до опроса) незачем (ревью #653). Старые исходящие —
// без счетчика: их отметит эхо.
export function posted(st, o, refusal) {
  if (!o.counter) return;
  const c = st.chats[o.chat];
  if (!c) return;
  const own = hex(st.sender);
  const m = c.msgs.find((x) => x.who === "me" && x.counter === o.counter && (x.sender || own) === own);
  if (m && refusal && !m.execution) {
    const active = latestQuestion(c) === m;
    m.refusal = refusal;
    if (active) c.pending = false;
  } else if (m) m.sent = true;
  if (c.listeningRequest?.counter === o.counter && c.listeningRequest.sender === own && !c.listeningRequest.execution) {
    if (refusal) {
      delete c.listeningRequest;
      c.listenError = refusal;
    } else c.listening = Date.now();
  }
}

// remembered applies «Запомнить о Вас?» of the desk to chat c (#647):
// предложение — карточки без дублей; итог — снять или оставить со словами.
// Чат, которого телефон не знает, — мимо: пустой чат из одних карточек не нужен.
function remembered(c, p) {
  if (!c) return false;
  const facts = p.facts || [];
  if (p.kind === "remember") {
    c.remember ||= [];
    for (const f of facts) if (f.id && !c.remember.some((x) => x.id === f.id)) c.remember.push({ id: f.id, title: f.title || "", text: f.text || "" });
    return facts.length > 0;
  }
  const f = c.remember?.find((x) => x.id === facts[0]?.id);
  if (!f) return false;
  if (p.text === "saved" || p.text === "skipped" || p.text === "gone") c.remember = c.remember.filter((x) => x !== f); // gone — решено или забыто в окне
  else Object.assign(f, { busy: false, err: p.text || "окно не приняло решение" });
  return true;
}

// hideFact drops the card of fact id on the phone: окно отказало, а карточка
// не нужна (ревью #655).
export function hideFact(c, id) {
  if (c.remember) c.remember = c.remember.filter((x) => x.id !== id);
}

// deciding marks fact id of chat c sent for a decision (#647).
export function deciding(c, id) {
  const f = c.remember?.find((x) => x.id === id);
  if (f) Object.assign(f, { busy: true, err: "" });
}

// searchChat is the mailbox chat of this phone's searches: выдача и документы
// идут им и в список чатов не попадают. От отправителя — повторная привязка
// тем же ключом сохраняет его.
export function searchChat(st) {
  return "search-" + hex(st.sender || []);
}

// deskChat is the mailbox chat of the window's state for this phone (#647):
// свой, а не чат поиска — отказ на desk не становится ошибкой поиска.
export function deskChat(st) {
  return "desk-" + hex(st.sender || []);
}

// desked applies the window's state (#647). Отказ (окно без desk) — мимо:
// модель и источники не показываются, повтор — через срок askDesk. Не
// сообщение: false — чат не прокручивается вниз, перерисовку дает опрос
// (ревью #656).
function desked(st, m, p) {
  if (m.from === "desk" && p.kind === "desk") {
    st.desk = p.desk || null;
    st.deskAt = Date.now();
    for (const c of Object.values(st.chats || {})) dropRevoked(c, st.desk);
  }
  return false;
}

// dropRevoked resets the phone's model in chat c when the window no longer
// offers it (#657): «как в окне» видно сразу, а сброс уходит с ближайшим
// вопросом — окно хранит прежний выбор и иначе откажет ходу.
function dropRevoked(c, desk) {
  const cur = c.pickLocal || c.pick;
  if (!desk?.models || !cur?.model || desk.models.includes(cur.model)) return;
  c.pickLocal = { model: "", only: [...(cur.only || [])] };
}

// choiceView is what the phone shows of chat c's model and sources (#647, #657):
// модели — окна и разрешенные «Телефону: разрешить»; источники — те, что окно
// дает чату (c.only от окна; нет — все). Выбор телефона — свой (pickLocal ждет
// окна, pick — подтвержден); модель, которую окно перестало разрешать, —
// модель окна. Без состояния окна — нечего показать.
export function choiceView(c, desk) {
  if (!desk) return null;
  const all = desk.sources || [], only = Array.isArray(c.only) ? c.only : null;
  const allowed = only ? all.filter((x) => only.includes(x.id)) : all;
  const models = desk.models?.length ? desk.models : [desk.model || ""];
  const cur = c.pickLocal || c.pick || { model: "", only: [] };
  const picked = (cur.only || []).filter((id) => allowed.some((x) => x.id === id));
  const choices = allowed.map((x) => ({ ...x, on: !picked.length || picked.includes(x.id) }));
  const shown = choices.filter((x) => x.on);
  return { model: cur.model && models.includes(cur.model) ? cur.model : desk.model || "", models, second: models.includes(desk.second) ? desk.second : "", choices, pending: !!c.pickLocal,
    on: shown.length, total: all.length, names: shown.map((x) => x.name) };
}

// setPick keeps the phone's choice for chat c until the window confirms it
// (#657): модель ("" — как в окне) и источники (пусто — все, что дает окно).
export function setPick(c, pick) {
  c.pickLocal = { model: pick.model || "", only: [...(pick.only || [])] };
  if (samePick(c.pickLocal, c.pick || { model: "", only: [] })) delete c.pickLocal; // вернулся к подтвержденному — ждать нечего
}

// pickToSend is the choice to send with the next question: только измененный.
export function pickToSend(c) {
  return c.pickLocal && !samePick(c.pickLocal, c.pick || { model: "", only: [] }) ? c.pickLocal : null;
}

// confirmPick applies the window's confirmation: «ждет окна» снимается, только
// если подтвержден тот же выбор — более поздний выбор телефона остается.
function confirmPick(c, pick) {
  c.pick = { model: pick.model || "", only: pick.only || [] };
  if (c.pickLocal && samePick(c.pickLocal, c.pick)) delete c.pickLocal;
}

function samePick(a, b) {
  const sa = [...(a.only || [])].sort().join("|"), sb = [...(b.only || [])].sort().join("|");
  return (a.model || "") === (b.model || "") && sa === sb;
}

// found applies the desk's answer to a search: выдача, документ или отказ.
// Выдача старого запроса не подменяет новый.
function found(st, m, p) {
  if (m.from !== "desk") return false; // свой запрос: на экране он уже есть
  const s = (st.search ||= { q: "", hits: [] });
  if (p.kind === "results") {
    if (p.text !== s.q) return false;
    Object.assign(s, { hits: p.hits || [], pending: false, error: "" });
  } else if (p.kind === "doc") {
    const h = (p.hits || [])[0] || {};
    st.doc = { title: p.title || h.title || "", text: p.text || "", ref: h.ref || "", where: h.where || "" };
    s.opening = "";
  } else if (p.kind === "error" && s.opening && st.doc) { // отказ открыть — на экране документа
    st.doc.error = p.text;
    s.opening = "";
  } else if (p.kind === "error") {
    Object.assign(s, { pending: false, error: p.text });
  } else {
    return false;
  }
  return true;
}

// sleepAfter — столько вопрос ждет, прежде чем телефон скажет «компьютер спит»:
// окно забирает ящик раз в 10 с, ход модели — еще десятки секунд.
const sleepAfter = 45_000;

// asleep returns since when the desk is silent, if the newest waiting question
// waits longer than sleepAfter without a word from it; 0 — не спит или ждать
// нечего. Самый свежий, а не самый старый: старый вопрос, оставшийся без
// ответа, иначе прятал бы сон навсегда — любой позднейший ответ «перекрыл» бы его.
export function asleep(st, now) {
  let newest = 0;
  for (const c of Object.values(st.chats || {})) {
    if (!c.pending) continue;
    const q = [...c.msgs].reverse().find((x) => x.who === "me");
    if (q && q.at > newest) newest = q.at;
  }
  if (!newest || now - newest < sleepAfter || (st.lastDesk || 0) > newest) return 0;
  return st.lastDesk || newest;
}

// single runs fn one at a time: вызов во время прогона — еще один прогон
// после, а не второй параллельно (ревью #636: два flush снимали чужой запрос).
export function single(fn) {
  let run = null, again = false;
  return () => {
    if (run) { again = true; return run; }
    run = (async () => {
      try { do { again = false; await fn(); } while (again); } finally { run = null; }
    })();
    return run;
  };
}

// mergeCounter takes the larger of this tab's counter and the stored one:
// две вкладки (экран «Домой» и браузер) не откатывают счетчик друг другу.
export function mergeCounter(mine, stored) {
  const s = BigInt(stored ?? 0);
  return mine > s ? mine : s;
}

// b64 encodes in chunks: String.fromCharCode(...64 КБ) упирается в предел
// числа аргументов (JavaScriptCore на iOS).
export function b64(bytes) {
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(s);
}

export function unb64(text) {
  return Uint8Array.from(atob(text), (ch) => ch.charCodeAt(0));
}

// pushView is the notifications card: текст и кнопка (on, off или null).
// iOS дает push только странице с экрана «Домой» (с 16.4); разрешение браузер
// спрашивает только по нажатию — поэтому кнопка, а не запрос при открытии.
export function pushView(o) {
  if (!o.serverOn) return { status: "Сервер отключил push", text: "На этом kb-сервере уведомления не включены." };
  if (o.ios && !o.standalone) return { status: "DVK открыт в Safari", text: "Для уведомлений откройте DVK с экрана «Домой».", guide: true };
  if (!o.supported) return { status: "Push недоступен", text: "На этом устройстве не удалось запустить веб-уведомления." };
  if (o.permission === "denied") return { status: "Доступ запрещён", text: "Разрешите уведомления DVK в настройках телефона, затем обновите статус." };
  return o.subscribed && o.permission === "granted"
    ? { status: "Включены", text: "Телефон сообщит, когда компьютер ответит.", action: "off" }
    : { status: "Выключены", text: "Разрешите DVK присылать уведомления об ответах компьютера.", action: "on" };
}

// sameKey compares two keys: id ключа привязки или applicationServerKey
// подписки (он приходит ArrayBuffer'ом) с ключом сервера.
export function sameKey(a, b) {
  if (!a || !b) return false;
  const x = new Uint8Array(a), y = new Uint8Array(b);
  return x.length === y.length && x.every((v, i) => v === y[i]);
}

// nextTheme is the theme after t on a tap: как кнопка окна на Маке.
const THEME_ORDER = ["system", "light", "dark"];
export function nextTheme(t) {
  return THEME_ORDER[(Math.max(0, THEME_ORDER.indexOf(t)) + 1) % THEME_ORDER.length];
}

// themeColor is the status bar color for theme t (system — по prefers-color-scheme).
export function themeColor(t, systemDark) {
  const dark = t === "dark" || (t !== "light" && systemDark);
  return dark ? "#0b0b0c" : "#ffffff";
}

// wavOf builds a WAV 16 кГц моно 16 бит from the microphone's float samples
// at rate (#648): то, что понимает любой распознаватель окна, Apple Speech тоже.
export function wavOf(samples, rate) {
  const step = rate / 16000, n = Math.floor(samples.length / step);
  const out = new Uint8Array(44 + n * 2), v = new DataView(out.buffer);
  const tag = (at, t) => { for (let i = 0; i < 4; i++) out[at + i] = t.charCodeAt(i); };
  tag(0, "RIFF"); v.setUint32(4, 36 + n * 2, true); tag(8, "WAVE");
  tag(12, "fmt "); v.setUint32(16, 16, true); v.setUint16(20, 1, true); v.setUint16(22, 1, true);
  v.setUint32(24, 16000, true); v.setUint32(28, 32000, true); v.setUint16(32, 2, true); v.setUint16(34, 16, true);
  tag(36, "data"); v.setUint32(40, n * 2, true);
  for (let i = 0; i < n; i++) { // среднее по окну: без него высокие частоты завернулись бы в речь
    const a = Math.floor(i * step), b = Math.min(samples.length, Math.max(a + 1, Math.floor((i + 1) * step)));
    let sum = 0;
    for (let j = a; j < b; j++) sum += samples[j];
    v.setInt16(44 + i * 2, Math.round(Math.max(-1, Math.min(1, sum / (b - a))) * 0x7fff), true);
  }
  return out;
}

// voiceLimit is how long one recording may be (мс); hearNote says who hears it.
// Apple Speech через сеть берет запись до минуты: дальше конец пропал бы.
export function voiceLimit(desk) {
  return desk?.hear === "apple" ? 55_000 : 90_000;
}

const HEAR_NOTE = {
  device: "распознает компьютер без сети",
  apple: "распознает Apple через интернет",
  cloud: "распознает облако из настроек окна",
  server: "распознает Ваш сервер распознавания",
};

export function hearNote(hear) {
  return HEAR_NOTE[hear] || "";
}

// ATTACH_WORDS — те же коды по вопросу с файлом (ревью #661): о файле, а не о голосе.
const ATTACH_WORDS = {
  unsupported: "Окно DVK на компьютере старше файлов с телефона — обновите его.",
  mismatch: "Файл подменили по дороге, компьютер его не взял — приложите еще раз.",
  gone: "Файл не дошел до компьютера — приложите еще раз.",
  toolarge: "Файл больше 10 МБ — компьютер его не взял.",
};

// VOICE_WORDS — коды отказа голоса (mailrelay.Voice*) словами человеку.
const VOICE_WORDS = {
  unsupported: "Окно DVK на компьютере старше голоса с телефона — обновите его.",
  mismatch: "Запись подменили по дороге, компьютер ее не взял — скажите еще раз.",
  gone: "Запись не дошла до компьютера — скажите еще раз.",
  unheard: "Компьютер не смог распознать запись — проверьте «Слушает» в настройках окна.",
  silent: "Компьютер не расслышал вопрос — скажите еще раз.",
  chaterr: "Окно DVK не смогло переименовать или удалить чат — попробуйте еще раз.",
};

// MAX_ATTACH — предел файла с телефона (#650, mailrelay.MaxAttachment).
export const MAX_ATTACH = 10485760; // 10 МБ; сверено тестом с Go

// attachRefusal says why a file can't go; "" — может.
export function attachRefusal(size) {
  if (!size) return "Файл пустой — прикладывать нечего.";
  if (size > MAX_ATTACH) return "Файл больше 10 МБ — так много телефон не передаст. Сожмите фото или приложите часть.";
  return "";
}

// pieceBounds cuts size bytes into pieces of at most max: [начало, конец).
export function pieceBounds(size, max) {
  const out = [];
  for (let at = 0; at < size; at += max) out.push([at, Math.min(size, at + max)]);
  return out;
}
