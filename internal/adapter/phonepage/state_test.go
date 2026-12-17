package phonepage_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/usecase/mailrelay"
)

// stateCheck runs static/state.js in node: логика страницы без DOM и сети —
// привязка, разбор ящика, base64 (ревью #636). Печатает «ok» или список провалов.
const stateCheck = `
const s = await import(process.argv[1]);
const fails = [];
const want = (ok, what) => { if (!ok) fails.push(what); };
const u8 = (...b) => new Uint8Array(b);
const key1 = { keyId: u8(1, 1, 1, 1) }, key2 = { keyId: u8(2, 2, 2, 2) };

// 1. Повторная привязка тем же ключом: номер, счетчик, отправитель, seen — прежние.
const prev = { pair: { token: "old", ...key1 }, sender: u8(9, 9, 9, 9, 9, 9, 9, 9), counter: 5n, after: 40,
  seen: { "c|desk|aa": "3" }, chats: { c: { title: "Чат", msgs: [{ who: "me", text: "x" }], updated: 1 } }, outbox: [] };
const same = s.repair(prev, { token: "new", ...key1 }, u8(7, 7, 7, 7, 7, 7, 7, 7));
want(same.pair.token === "new" && same.after === 40 && same.counter === 5n && same.sender[0] === 9 && same.seen["c|desk|aa"] === "3" && same.chats.c.msgs.length === 1, "repair with the same key keeps the cursor");
// Новый ключ: номер и счетчики заново, отправитель новый, история чатов остается.
const other = s.repair(prev, { token: "new", ...key2 }, u8(7, 7, 7, 7, 7, 7, 7, 7));
want(other.after === 0 && other.counter === 0n && other.sender[0] === 7 && Object.keys(other.seen).length === 0 && other.chats.c.msgs.length === 1, "repair with a new key resets the cursor, keeps chats");
want(s.repair(null, { token: "t", ...key1 }, u8(7, 7, 7, 7, 7, 7, 7, 7)).after === 0, "first pairing");

// A nonzero cursor can precede the oldest retained mailbox record.
const gap = s.historyGap?.(10, 14);
want(gap?.from === 11 && gap?.to === 13, "mailbox history gap: expected 11–13");
want(s.historyGap?.(13, 14) === null, "resume retains the first available item");
want(s.historyGap?.(10, 11) === null, "contiguous mailbox history");
want(s.historyGap?.(0, 14) === null, "first pairing has no history gap");
want(s.historyGap?.(10, undefined) === null, "older server can omit the first item");
want(s.historyGap?.(10, 14.5) === null, "invalid sequence cannot advance the cursor");

// Transactions from two tabs share a durable marker, even without Web Locks.
if (typeof s.queueHistoryGap !== "function") {
  want(false, "a history warning requires one IndexedDB transaction");
} else {
  const historyKey = "mail-history-gap", pair = { keyId: key1.keyId };
  let stored = new Map([["state", { after: 10, pair }]]);
  let tail = Promise.resolve();
  function transaction(first, failWrite = false) {
    const result = tail.then(() => {
      const next = new Map(stored), steps = [];
      const store = {
        get: (key) => {
          const request = {};
          steps.push(() => { request.result = next.get(key); request.onsuccess?.(); });
          return request;
        },
        put: (value, key) => {
          steps.push(() => {
            if (failWrite) throw new Error("storage write");
            next.set(key, value);
          });
        },
      };
      const notice = s.queueHistoryGap(store, first, pair.keyId, (record) => record?.after);
      for (const step of steps) step();
      stored = next;
      return notice();
    });
    tail = result.catch(() => {});
    return result;
  }
  const [a, b] = await Promise.all([transaction(14), transaction(14)]);
  want(a?.from === 11 && a?.to === 13 && b === null, "two tabs report the stored interval once");
  stored.get("state").after = 9;
  want(await transaction(14) === null && stored.get("state").after === 9, "cursor rollback neither repeats the warning nor rewrites messages");
  await transaction(16, true).then(
    () => want(false, "failed marker transaction must reject the warning"),
    () => want(stored.get(historyKey)?.through === 13, "failed write does not advance the warning boundary"),
  );
  const retry = await transaction(16);
  want(retry?.from === 14 && retry?.to === 15, "retry reports only the newly expired interval");
  stored = new Map([["state", { after: 0, pair }]]);
  want(await transaction(14) === null, "first pairing does not report a missing interval");
}

// 2. take: ответ окна — в чат и снимает «ждет»; повтор — мимо; свое — отмечает
// доставленным. take отвечает «чат изменился — перерисовать»; номер двигается всегда.
const st = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [{ who: "me", text: "вопрос", counter: "1", sent: false }], pending: true, updated: 1 } } };
const enc = (o) => new TextEncoder().encode(JSON.stringify(o));
const desk = { sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: 1n, plain: enc({ kind: "answer", text: "ответ" }) };
want(s.take(st, { seq: 1, chat: "c", from: "desk", at: "2026-11-15T10:00:00Z" }, desk) === true, "answer changes the state");
want(st.chats.c.msgs.length === 2 && st.chats.c.msgs[1].who === "desk" && !st.chats.c.pending && st.after === 1, "answer lands in the chat");
want(s.take(st, { seq: 2, chat: "c", from: "desk", at: "2026-11-15T10:00:01Z" }, desk) === false && st.chats.c.msgs.length === 2, "replay is dropped");
const own = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), counter: 1n, plain: enc({ kind: "question", text: "вопрос" }) };
s.take(st, { seq: 3, chat: "c", from: "phone", at: "2026-11-15T10:00:02Z" }, own);
want(st.chats.c.msgs.length === 2 && st.chats.c.msgs[0].sent === true && st.after === 3, "own message marks the question delivered, not doubled");
const twin = { sender: u8(3, 3, 3, 3, 3, 3, 3, 3), counter: 1n, plain: enc({ kind: "question", text: "с другого" }) };
s.take(st, { seq: 4, chat: "c", from: "phone", at: "2026-11-15T10:00:03Z" }, twin);
want(st.chats.c.msgs.length === 3 && st.chats.c.pending === true, "another phone's question shows and waits");
want(s.take(st, { seq: 5, chat: "c", from: "desk" }, null) === false && st.after === 5, "unreadable message only moves the cursor");

// 2б. Метки «взято» ответа окна — в сообщение (решение 15.11: ответ как в окне).
const st2 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [], pending: true, updated: 1 } } };
const withSrc = { sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: 1n, plain: enc({ kind: "answer", text: "312", sources: [{ kind: "connection", name: "Ozon · Пример" }] }) };
s.take(st2, { seq: 1, chat: "c", from: "desk", at: "2026-11-15T10:00:00Z" }, withSrc);
want(st2.chats.c.msgs[0].sources?.[0]?.name === "Ozon · Пример", "answer keeps its sources");

// 2в. Поиск идет служебным чатом ящика: выдача и документ — в st.search и st.doc,
// в список чатов не попадают; ошибка снимает «ищет».
const sc = s.searchChat(st2);
want(typeof sc === "string" && sc.length >= 8 && sc === s.searchChat({ ...st2 }), "search chat is stable for the phone");
st2.search = { q: "альфа", pending: true };
const res = { sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: 2n, plain: enc({ kind: "results", text: "альфа", hits: [{ ref: "file:a.pdf", kind: "pdf", title: "Альфа.pdf" }] }) };
want(s.take(st2, { seq: 2, chat: sc, from: "desk", at: "2026-11-15T10:00:01Z" }, res) === true, "results change the state");
want(st2.search.pending === false && st2.search.hits.length === 1 && st2.search.q === "альфа" && !st2.chats[sc], "results land in search, not in chats");
const docp = { sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: 3n, plain: enc({ kind: "doc", title: "Альфа.pdf", text: "текст", hits: [{ ref: "file:a.pdf", where: "Договоры" }] }) };
s.take(st2, { seq: 3, chat: sc, from: "desk", at: "2026-11-15T10:00:02Z" }, docp);
want(st2.doc?.title === "Альфа.pdf" && st2.doc.text === "текст" && st2.doc.ref === "file:a.pdf" && st2.doc.where === "Договоры", "doc lands in st.doc");
st2.search.pending = true;
const serr = { sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: 4n, plain: enc({ kind: "error", text: "поиск не подключен" }) };
s.take(st2, { seq: 4, chat: sc, from: "desk", at: "2026-11-15T10:00:03Z" }, serr);
want(st2.search.pending === false && st2.search.error === "поиск не подключен", "search error shows and stops waiting");
// Результаты старого запроса после нового — не подменяют новый.
st2.search = { q: "новый", pending: true };
const stale = { sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: 5n, plain: enc({ kind: "results", text: "старый", hits: [] }) };
s.take(st2, { seq: 5, chat: sc, from: "desk", at: "2026-11-15T10:00:04Z" }, stale);
want(st2.search.q === "новый" && st2.search.pending === true, "stale results do not replace the current query");

// 2г. Компьютер «спит»: вопрос ждет дольше 45 с без вестей от окна.
const t0 = Date.parse("2026-11-15T10:00:00Z");
const idle = { lastDesk: t0 - 3_600_000, chats: { c: { pending: true, msgs: [{ who: "me", at: t0 }] } } };
want(s.asleep(idle, t0 + 30_000) === 0, "30 s of waiting is not asleep");
want(s.asleep(idle, t0 + 60_000) === t0 - 3_600_000, "60 s of waiting: asleep since the last word of the desk");
want(s.asleep({ lastDesk: t0 + 50_000, chats: idle.chats }, t0 + 60_000) === 0, "desk spoke after the question: not asleep");
want(s.asleep({ chats: {} }, t0) === 0, "nothing waits: not asleep");
// Старый вопрос, оставшийся без ответа, не прячет сон компьютера после нового.
const stuck = { lastDesk: t0 - 600_000, chats: { old: { pending: true, msgs: [{ who: "me", at: t0 - 3_600_000 }] }, c: { pending: true, msgs: [{ who: "me", at: t0 }] } } };
want(s.asleep(stuck, t0 + 60_000) === t0 - 600_000, "an old stuck question does not hide the sleep after a new one");

// 3. Счетчик двух вкладок: при записи — наибольший.
want(s.mergeCounter(4n, "5") === 5n && s.mergeCounter(6n, "5") === 6n && s.mergeCounter(3n, undefined) === 3n, "counter merge takes the max");

// 4. base64 большого шифротекста — без spread на 64 КБ.
const big = new Uint8Array(65536).map((_, i) => i * 7);
want(s.unb64(s.b64(big)).every((b, i) => b === big[i]) && s.b64(u8(0xfb, 0xff)) === "+/8=", "base64 round trip of 64 KB");

// 5. Ревью #636: поиск другого телефона того же ключа — не чат на этом телефоне.
const st5 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: {} };
const theirs = "search-" + "03".repeat(8);
const tq = { sender: u8(3, 3, 3, 3, 3, 3, 3, 3), counter: 1n, plain: enc({ kind: "search", text: "альфа" }) };
const terr = { sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: 1n, plain: enc({ kind: "error", text: "источник не ответил" }) };
s.take(st5, { seq: 1, chat: theirs, from: "phone" }, tq);
s.take(st5, { seq: 2, chat: theirs, from: "desk" }, terr);
want(Object.keys(st5.chats).length === 0 && st5.after === 2, "another phone's search makes no chat here");
// Ответ окна неизвестного вида — тоже не заводит чат.
s.take(st5, { seq: 3, chat: "c9", from: "desk" }, { sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: 2n, plain: enc({ kind: "results", hits: [] }) });
want(!st5.chats.c9, "an unknown kind makes no chat");

// 6. Отказ открыть документ виден на экране документа, а не на вкладке поиска.
const st6 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: {}, search: { q: "альфа", hits: [], opening: "file:a.pdf" }, doc: { title: "Альфа.pdf", text: "", ref: "file:a.pdf" } };
s.take(st6, { seq: 1, chat: s.searchChat(st6), from: "desk" }, { sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: 1n, plain: enc({ kind: "error", text: "файл не читается" }) });
want(st6.doc.error === "файл не читается" && !st6.search.opening && !st6.search.error, "open refusal lands on the document screen");

// 7. single: второй вызов во время прогона не идет параллельно, но и не теряется.
let running = 0, most = 0, runs = 0;
const job = s.single(async () => { running++; most = Math.max(most, running); runs++; await new Promise((r) => setTimeout(r, 5)); running--; });
await Promise.all([job(), job(), job()]);
want(most === 1 && runs === 2, "single: one at a time, calls during a run fold into one more (most " + most + ", runs " + runs + ")");
const failing = s.single(async () => { throw new Error("x"); });
await failing().catch(() => {});
let again = false;
await s.single(async () => { again = true; })();
want(again, "single runs again after a failure");

// 8. Ревью безопасности #636: чужой ключ в ссылке — перепривязка с подтверждением.
want(s.rebinds(prev, key2.keyId) === true, "a new key on a paired phone rebinds");
want(s.rebinds(prev, key1.keyId) === false, "the same key is not a rebind");
want(s.rebinds(null, key2.keyId) === false && s.rebinds({}, key2.keyId) === false, "first pairing is not a rebind");

// 9. Ход модели: шаг окна — под «Компьютер отвечает», ответ его убирает (#622).
const st9 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [{ who: "me", text: "сроки?" }], pending: true, updated: 1 } } };
const dk = (n, o) => ({ sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: BigInt(n), plain: enc(o) });
want(s.take(st9, { seq: 1, chat: "c", from: "desk" }, dk(1, { kind: "step", text: "Документы: поставки" })) === true, "a step changes the chat");
want(st9.chats.c.step === "Документы: поставки" && st9.chats.c.msgs.length === 1 && st9.chats.c.pending, "a step shows as the window words it, not as a message");
s.take(st9, { seq: 2, chat: "c", from: "desk" }, dk(2, { kind: "answer", text: "30 дней" }));
want(!st9.chats.c.step && st9.chats.c.msgs.length === 2, "the answer clears the step");
s.take(st9, { seq: 3, chat: "c", from: "desk" }, dk(3, { kind: "step", text: "поздно" }));
want(!st9.chats.c.step, "a late step after the answer does not show");

// 10. Карточка уведомлений (#622): что сказать и какую кнопку дать.
const pv = (o) => s.pushView({ serverOn: true, supported: true, ios: false, standalone: false, permission: "default", subscribed: false, ...o });
want(pv({}).action === "on", "push off by default offers to turn on");
want(pv({ subscribed: true, permission: "granted" }).action === "off", "subscribed offers to turn off");
want(!pv({ permission: "denied" }).action && /запрещ/.test(pv({ permission: "denied" }).status), "denied: no button, says where to allow");
want(pv({ supported: false, ios: true }).guide && /Домой/.test(pv({ supported: false, ios: true }).text), "iPhone in Safari: home screen first");
want(!pv({ supported: false }).action && !/Домой/.test(pv({ supported: false }).text), "other browser without push");
want(!pv({ serverOn: false, subscribed: true }).action, "server without push: no button even if subscribed");

// 11. Ключ сервера сменился (перепривязка, новый ключ VAPID) — подписка старым
// ключом мертва, ее надо оформить заново (ревью #643).
const k1 = new Uint8Array([4, 1, 2, 3]), k2 = new Uint8Array([4, 1, 2, 4]);
want(s.sameKey(k1.buffer, new Uint8Array([4, 1, 2, 3])) && !s.sameKey(k1.buffer, k2) && !s.sameKey(null, k2), "subscription key compared with the server's");

// 12. Тема как в окне на Маке: как в системе → светлая → темная по кругу.
want(s.nextTheme("system") === "light" && s.nextTheme("light") === "dark" && s.nextTheme("dark") === "system", "theme cycles like the Mac window");
want(s.nextTheme("purple") === "light", "unknown theme counts as system");
// Полоса состояния — цвет фона выбранной темы, а «как в системе» — по системе.
want(s.themeColor("light", true) === "#ffffff" && s.themeColor("dark", false) === "#0b0b0c", "explicit theme wins over the system");
want(s.themeColor("system", true) === "#0b0b0c" && s.themeColor("system", false) === "#ffffff", "system theme follows the system");

// 13. Цвет полосы состояния — тот же --z-bg, что у страницы (ревью #644).
const css = (await import("node:fs")).readFileSync(new URL("style.css", process.argv[1]), "utf8");
const bgs = [...css.matchAll(/--z-bg:\s*(#[0-9a-fA-F]+)/g)].map((m) => m[1].toLowerCase().replace(/^#(.)(.)(.)$/, "#$1$1$2$2$3$3"));
const themeJs = (await import("node:fs")).readFileSync(new URL("theme.js", process.argv[1]), "utf8");
want(themeJs.includes('"' + s.themeColor("dark", true) + '"') && themeJs.includes('"' + s.themeColor("light", false) + '"'), "theme.js paints the same status bar colors");
want(bgs.length >= 2 && bgs[0] === s.themeColor("dark", true) && bgs.slice(1).every((c) => c === s.themeColor("light", false)), "status bar color equals --z-bg of style.css: " + bgs.join(","));

// 14. Состояния вопроса на телефоне (#646): в очереди → отправлено → компьютер
// принял → отвечает (шаг) → ответ.
const dk14 = (n, p) => ({ sender: u8(2, 2, 2, 2, 2, 2, 2, 2), counter: BigInt(n), plain: enc(p) });
const st14 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [{ who: "me", text: "сколько?", counter: "1", sent: false }], pending: true, updated: 1 } } };
want(s.waitView(st14.chats.c).text === "Ждет отправки", "unsent question waits to be sent: " + s.waitView(st14.chats.c).text);
s.take(st14, { seq: 1, chat: "c", from: "phone", at: "2026-11-16T10:00:00Z" }, { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), counter: 1n, plain: enc({ kind: "question", text: "сколько?" }) });
want(s.waitView(st14.chats.c).text === "Отправлено · ждет компьютер", "sent question waits for the computer: " + s.waitView(st14.chats.c).text);
want(s.take(st14, { seq: 2, chat: "c", from: "desk" }, dk14(1, { kind: "accepted", text: "" })) === true, "accepted changes the chat");
const v14 = s.waitView(st14.chats.c);
want(v14.text === "Компьютер принял · отвечает" && !v14.step && st14.chats.c.msgs.length === 1, "accepted shows, not as a message: " + JSON.stringify(v14));
s.take(st14, { seq: 3, chat: "c", from: "desk" }, dk14(2, { kind: "step", text: "Документы: поставки" }));
want(s.waitView(st14.chats.c).step === "Документы: поставки", "the step shows under accepted");
s.take(st14, { seq: 4, chat: "c", from: "desk" }, dk14(3, { kind: "answer", text: "12" }));
want(!st14.chats.c.pending && !st14.chats.c.accepted, "the answer clears the wait");
want(s.take(st14, { seq: 5, chat: "c", from: "desk" }, dk14(4, { kind: "accepted", text: "" })) === false && !st14.chats.c.accepted, "a late accepted after the answer does not show");

// 15. Круг контекста (#647): заполнение приходит с ответом, пороги — как в окне.
const st15 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [], pending: true, updated: 1 } } };
s.take(st15, { seq: 1, chat: "c", from: "desk" }, dk14(1, { kind: "answer", text: "ок", context: { used: 6000, window: 12000 } }));
want(st15.chats.c.context?.used === 6000, "the answer keeps the context fill");
const r15 = s.ctxView(st15.chats.c.context);
want(r15?.text === "50%" && r15.tone === "warn" && Math.abs(r15.fill - 0.5) < 1e-9, "half full warns like the window: " + JSON.stringify(r15));
want(s.ctxView({ used: 1000, window: 12000 }).tone === "ok" && s.ctxView({ used: 11000, window: 12000 }).tone === "bad", "thresholds 0.5 and 0.8");
want(s.ctxView({ used: 13000, window: 12000 }).fill === 1 && s.ctxView({ used: 13000, window: 12000 }).text === "108%", "overflow shows over 100 and a full ring");
want(s.ctxView({ used: 6000, window: 0 })?.text === "?" && s.ctxView(null) === null, "no window — «?», no count — no ring");
s.take(st15, { seq: 2, chat: "c", from: "desk" }, dk14(2, { kind: "answer", text: "без счета" }));
want(st15.chats.c.context === undefined, "an answer without a count drops the old fill, like the window");
// Ревью #654: сбой хода кольца не снимает — в окне оно остается; переполнение
// называется переполнением; разговор без счета — «—», как в окне.
s.take(st15, { seq: 3, chat: "c", from: "desk" }, dk14(3, { kind: "answer", text: "ок", context: { used: 11000, window: 12000 } }));
s.take(st15, { seq: 4, chat: "c", from: "desk" }, dk14(4, { kind: "error", text: "провайдер отказал" }));
want(st15.chats.c.context?.used === 11000, "an error keeps the ring");
want(s.ctxView({ used: 13000, window: 12000 }).over === true && !s.ctxView({ used: 11000, window: 12000 }).over, "overflow is marked as overflow");
const talk = s.ctxView(undefined, true);
want(talk?.text === "—" && talk.unknown === true && s.ctxView(undefined, false) === null, "a chat with answers but no count shows «—»: " + JSON.stringify(talk));

// 16. Ревью #653: новый вопрос не наследует «принял» и шаг прежнего; вопрос,
// принятый сервером, — «отправлено» сразу, а не после опроса; окно замолчало
// посреди ответа — так и сказать, а не «отвечает» без конца.
const st16 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [{ who: "me", text: "первый", counter: "1", sent: true }], pending: true, accepted: true, step: "Документы: поставки", updated: 1 } } };
s.asked(st16.chats.c, "второй", "2", 5);
const v16 = s.waitView(st16.chats.c);
want(v16.text === "Ждет отправки" && !v16.step && st16.chats.c.msgs.length === 2 && st16.chats.c.pending, "a new question starts its own wait: " + JSON.stringify(v16));
s.posted(st16, { chat: "c", counter: "2" });
want(st16.chats.c.msgs[1].sent === true && s.waitView(st16.chats.c).text === "Отправлено · ждет компьютер", "a question the server took is sent at once");
s.posted(st16, { chat: "c" }); s.posted(st16, { chat: "нет", counter: "9" }); // старые исходящие без счетчика, чужой чат
st16.chats.c.accepted = true;
want(/замолчал/.test(s.waitView(st16.chats.c, true).text) && !/отвечает/.test(s.waitView(st16.chats.c, true).text), "accepted but the desk went silent: " + s.waitView(st16.chats.c, true).text);
want(s.waitView(st16.chats.c, false).text === "Компьютер принял · отвечает", "accepted and the desk alive");

// 17. «Запомнить о Вас?» на телефоне (#647): предложение окна — карточки в
// чате; повтор — без дубля; «запомнено»/«не запоминаю» снимает, отказ — остается со словами.
const st17 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [{ who: "desk", text: "ок" }], updated: 1 } } };
const offer = { kind: "remember", text: "", facts: [{ id: "f1", title: "Работа", text: "Ведет закупки" }, { id: "f2", title: "Семья", text: "Двое детей" }] };
want(s.take(st17, { seq: 1, chat: "c", from: "desk" }, dk14(1, offer)) === true && st17.chats.c.remember?.length === 2, "the offer shows as cards");
s.take(st17, { seq: 2, chat: "c", from: "desk" }, dk14(2, offer));
want(st17.chats.c.remember.length === 2 && st17.chats.c.msgs.length === 1, "a repeated offer is not doubled and is not a message");
s.deciding(st17.chats.c, "f1");
want(st17.chats.c.remember[0].busy === true, "a sent decision marks the card busy");
s.take(st17, { seq: 3, chat: "c", from: "desk" }, dk14(3, { kind: "memory", text: "saved", facts: [{ id: "f1" }] }));
want(st17.chats.c.remember.length === 1 && st17.chats.c.remember[0].id === "f2", "saved takes the card away");
s.take(st17, { seq: 4, chat: "c", from: "desk" }, dk14(4, { kind: "memory", text: "портрет недоступен", facts: [{ id: "f2" }] }));
want(st17.chats.c.remember[0].err === "портрет недоступен" && !st17.chats.c.remember[0].busy, "a refusal keeps the card with the words");
// Ревью #655: «gone» (решено в окне, не предлагался) снимает карточку; другой
// код — карточка остается с ним; «Скрыть» убирает карточку на телефоне.
st17.chats.c.remember = [{ id: "g1", text: "a" }, { id: "g2", text: "b" }, { id: "g3", text: "c" }];
s.take(st17, { seq: 10, chat: "c", from: "desk" }, dk14(10, { kind: "memory", text: "gone", facts: [{ id: "g1" }] }));
want(!st17.chats.c.remember.some((x) => x.id === "g1"), "gone takes the card away");
s.take(st17, { seq: 11, chat: "c", from: "desk" }, dk14(11, { kind: "memory", text: "bad", facts: [{ id: "g2" }] }));
want(st17.chats.c.remember.find((x) => x.id === "g2")?.err === "bad", "another code stays on the card");
s.hideFact(st17.chats.c, "g2");
want(st17.chats.c.remember.length === 1 && st17.chats.c.remember[0].id === "g3", "hide takes the card away on the phone");
const st17b = { ...st17, seen: {}, chats: {} };
want(s.take(st17b, { seq: 5, chat: "x", from: "desk" }, dk14(5, offer)) === false && !st17b.chats.x, "an offer to a chat the phone does not know is dropped");

// 18. Модель и источники чата (#647): телефон показывает, менять — в окне.
// Состояние окна — своим служебным чатом: отказ на desk не становится
// ошибкой поиска; desk другого телефона — мимо.
const st18 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [], pending: true, updated: 1 } } };
const desk18 = { model: "qwen3", sources: [{ id: "f-1", name: "notes" }, { id: "oz1", name: "Ozon · Пример", conn: true }] };
const dc = s.deskChat(st18);
want(dc !== s.searchChat(st18) && dc === s.deskChat({ ...st18 }), "the desk has its own stable chat");
s.take(st18, { seq: 1, chat: dc, from: "desk" }, dk14(1, { kind: "error", text: "окно старое" }));
want(!st18.search?.error && !st18.desk, "a desk refusal is not a search error");
// Состояние окна — не сообщение: чат не прокручивается вниз (ревью #656),
// перерисовку дает опрос.
want(s.take(st18, { seq: 2, chat: dc, from: "desk" }, dk14(2, { kind: "desk", desk: desk18 })) === false && st18.desk?.model === "qwen3", "the desk state lands from its chat, not as a message");
s.take(st18, { seq: 3, chat: "desk-ffff", from: "desk" }, dk14(3, { kind: "desk", desk: { model: "x" } }));
want(st18.desk?.model === "qwen3", "another phone's desk chat is not ours");
// Ответ окна говорит источники чата; без источников — все. Модель в окне
// одна на все чаты — показ берет ее из состояния окна (ревью #656).
s.take(st18, { seq: 4, chat: "c", from: "desk" }, dk14(4, { kind: "answer", text: "ок", model: "llama3", only: ["f-1", "gone"] }));
want(st18.chats.c.only?.join() === "f-1,gone", "the answer tells the chat's sources");
const v18 = s.choiceView(st18.chats.c, st18.desk);
want(v18?.model === "qwen3" && v18.on === 1 && v18.total === 2 && v18.names.join() === "notes", "the view: the window's model, known sources only");
s.take(st18, { seq: 5, chat: "c", from: "desk" }, dk14(5, { kind: "answer", text: "ок" }));
const all18 = s.choiceView(st18.chats.c, st18.desk);
want(st18.chats.c.only === undefined && all18?.on === 2 && all18?.names.length === 2, "an answer without sources — all");
want(s.choiceView({ msgs: [] }, st18.desk)?.model === "qwen3", "a chat without an answer — the window's model");
want(s.choiceView(st18.chats.c, null) === null, "no desk state — nothing to show");

// 20. Голос (#648): WAV 16 кГц моно 16 бит из отсчетов микрофона; диктовка
// возвращается текстом в чат; голосовой вопрос получает расслышанный текст,
// ответ на него читается вслух.
const w = s.wavOf(new Float32Array(48000).fill(0.5), 48000);
const dv = new DataView(w.buffer);
const tag = (at) => String.fromCharCode(...w.slice(at, at + 4));
want(w.length === 44 + 32000 && w.length > 44 && tag(0) === "RIFF" && tag(8) === "WAVE" && tag(36) === "data" && dv.getUint32(24, true) === 16000 && dv.getUint16(22, true) === 1 && dv.getUint16(34, true) === 16, "wav header: 16 kHz mono 16 bit, one second");
want(w.length > 45 && Math.abs(dv.getInt16(44, true) - 16383) <= 1, "wav samples are scaled to int16");
const st20 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [], updated: 1, listening: true } } };
want(s.take(st20, { seq: 1, chat: "c", from: "desk" }, dk14(1, { kind: "heard", text: "срок поставки" })) === true && st20.chats.c.heard === "срок поставки" && !st20.chats.c.listening, "dictation lands in the chat as heard text");
want(s.take(st20, { seq: 2, chat: "x", from: "desk" }, dk14(2, { kind: "heard", text: "а" })) === false && !st20.chats.x, "heard for an unknown chat is dropped");
st20.chats.c.msgs.push({ who: "me", text: "🎤", voice: true, counter: "3" });
st20.chats.c.pending = true;
const q20 = st20.chats.c.msgs.find((x) => x.who === "me");
const own20 = "0101010101010101", other20 = "0202020202020202";
s.take(st20, { seq: 3, chat: "c", from: "desk" }, dk14(3, { kind: "asked", text: "вопрос с Мака" }));
s.take(st20, { seq: 4, chat: "c", from: "desk" }, dk14(4, { kind: "answer", text: "ответ на Маке", heard: "старый голос" }));
want(q20.voice && !q20.answered && !st20.chats.c.say, "an unbound desktop answer cannot end or restart the phone turn");
s.take(st20, { seq: 5, chat: "c", from: "desk" }, dk14(5, { kind: "answer", request: "3", requestSender: own20, text: "30 дней", heard: "какой срок?" }));
want(q20.text === "какой срок?" && !q20.voice && st20.chats.c.say?.text === "30 дней", "the voice question gets its words, the answer is to be read aloud");
want(st20.chats.c.say?.counter === "3" && st20.chats.c.say?.sender === own20, "spoken answers retain the exact voice request identity");
st20.chats.c.msgs.push({ who: "me", text: "🎤", voice: true, counter: "3", sender: other20 });
s.take(st20, { seq: 6, chat: "c", from: "desk" }, dk14(6, { kind: "answer", request: "3", requestSender: other20, text: "ответ другому телефону", heard: "его фраза" }));
want(st20.chats.c.say?.text === "30 дней", "a voice answer for another phone cannot overwrite this phone's playback");
delete st20.chats.c.say;
s.asked(st20.chats.c, "текстовый вопрос", "4", Date.now());
s.take(st20, { seq: 7, chat: "c", from: "desk" }, dk14(7, { kind: "answer", request: "4", requestSender: own20, text: "ответ на текст", heard: "не голосовой запрос" }));
want(!st20.chats.c.say, "a text question cannot produce spoken output or resume the microphone");
const cVoice = { title: "Чат", msgs: [], updated: 0 };
const stVoice = { sender: st20.sender, after: 0, seen: {}, chats: { c: cVoice } };
for (const counter of ["1", "2"]) {
  s.asked(cVoice, "🎤", counter, Date.now(), own20);
  cVoice.msgs.at(-1).voice = true;
}
const voiceReply = (seq, p) => s.take(stVoice, { seq, chat: "c", from: "desk" }, dk14(seq, p));
voiceReply(1, { kind: "answer", request: "2", requestSender: own20, text: "текущий", heard: "два" });
voiceReply(2, { kind: "answer", request: "1", requestSender: own20, text: "запоздалый", heard: "один" });
want(cVoice.say?.text === "текущий", "an older reply for the same phone cannot overwrite current playback");
s.asked(cVoice, "🎤", "3", Date.now(), own20);
cVoice.msgs.at(-1).voice = true;
voiceReply(3, { kind: "unconfirmed", request: "3", requestSender: own20, executor: "Компьютер" });
voiceReply(4, { kind: "asked", text: "вопрос в окне" });
voiceReply(5, { kind: "answer", text: "ответ в окне" });
want(!cVoice.pending, "an unconfirmed voice request cannot keep a later desktop turn pending");

// 21. Ревью #660: тихий вопрос голосом снимает «ждет» и заглушку; коды отказа
// голоса — словами; ответ читается вслух, только пока свежий; Apple через сеть
// берет до минуты — запись короче; телефон говорит, кто слышит его голос.
const st21 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [{ who: "me", text: "🎤", voice: true }], pending: true, updated: 1 } } };
s.take(st21, { seq: 1, chat: "c", from: "desk" }, dk14(1, { kind: "error", text: "silent" }));
want(!st21.chats.c.pending && !st21.chats.c.msgs.some((x) => x.voice), "a silent voice question stops waiting and loses its placeholder flag");
s.take(st21, { seq: 2, chat: "c", from: "desk" }, dk14(2, { kind: "error", text: "unheard" }));
const e21 = st21.chats.c.msgs.at(-1);
want(e21.who === "error" && e21.text !== "unheard" && /распозна/.test(e21.text), "a voice refusal code is told in words");
st21.chats.c.msgs.push({ who: "me", text: "🎤", voice: true, counter: "3" });
st21.chats.c.pending = true;
s.take(st21, { seq: 3, chat: "c", from: "desk" }, dk14(3, { kind: "answer", request: "3", requestSender: own20, text: "30 дней", heard: "срок?" }));
want(st21.chats.c.say?.text === "30 дней" && st21.chats.c.say.at > 0, "the answer to be read aloud carries when it came");
want(s.voiceLimit({ hear: "apple" }) < 60_000 && s.voiceLimit({ hear: "device" }) === 90_000, "Apple through the network takes under a minute");
want(/без сети/.test(s.hearNote("device")) && /Apple/.test(s.hearNote("apple")) && /облак/.test(s.hearNote("cloud")) && s.hearNote("") === "", "who hears the voice, in words");

// 22. «+» (#650): файл больше 10 МБ — отказ словами; пустой — тоже; куски —
// подряд, без дыр и перекрытий, не больше предела куска.
want(/10 МБ/.test(s.attachRefusal(s.MAX_ATTACH + 1)) && /пуст/.test(s.attachRefusal(0)) && s.attachRefusal(s.MAX_ATTACH) === "", "the 10 MB limit and an empty file are refused in words");
const pb = s.pieceBounds(7, 3);
want(JSON.stringify(pb) === JSON.stringify([[0, 3], [3, 6], [6, 7]]), "pieces cover the file in order");
want(s.pieceBounds(6, 3).length === 2 && s.pieceBounds(1, 3).length === 1, "pieces: exact and small");
// 23. Повторное ревью #660: свежесть «читать вслух» — по времени сообщения;
// отказ голоса снимает признак заглушки, и диктовка потом не трогает «ждет»
// текстового вопроса; тишина вопроса — код silent словами.
const st23 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [{ who: "me", text: "🎤", voice: true, counter: "7" }], pending: true, updated: 1 } } };
const hourAgo = new Date(Date.now() - 3600_000).toISOString();
s.take(st23, { seq: 1, chat: "c", from: "desk", at: hourAgo }, dk14(1, { kind: "answer", request: "7", requestSender: own20, text: "30 дней", heard: "срок?" }));
want(Date.now() - st23.chats.c.say.at > 3000_000, "an old answer is old for reading aloud");
st23.chats.c.msgs.push({ who: "me", text: "🎤", voice: true });
st23.chats.c.pending = true;
s.take(st23, { seq: 2, chat: "c", from: "desk" }, dk14(2, { kind: "error", text: "unheard" }));
want(!st23.chats.c.msgs.some((x) => x.voice), "a voice refusal clears the placeholder flag");
st23.chats.c.msgs.push({ who: "me", text: "текстом", counter: "9" });
st23.chats.c.pending = true;
s.take(st23, { seq: 3, chat: "c", from: "desk" }, dk14(3, { kind: "heard", text: "диктовка" }));
want(st23.chats.c.pending === true && st23.chats.c.heard === "диктовка", "dictation does not stop a typed question waiting");
s.take(st23, { seq: 4, chat: "c", from: "desk" }, dk14(4, { kind: "error", text: "silent" }));
want(/не расслышал/.test(st23.chats.c.msgs.at(-1).text), "silence of a voice question is told in words");

// 25. Ревью #661: отказ по вопросу с файлом — словами про файл, а не про
// голос; у «больше 10 МБ» свои слова.
const st25 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Чат", msgs: [{ who: "me", text: "📎 договор.pdf", attach: true }], pending: true, updated: 1 } } };
s.take(st25, { seq: 1, chat: "c", from: "desk" }, dk14(1, { kind: "error", text: "mismatch" }));
want(/файл/i.test(st25.chats.c.msgs.at(-1).text) && !/запис|голос/i.test(st25.chats.c.msgs.at(-1).text), "a file refusal speaks of the file");
st25.chats.c.msgs.push({ who: "me", text: "📎 big.pdf", attach: true });
s.take(st25, { seq: 2, chat: "c", from: "desk" }, dk14(2, { kind: "error", text: "toolarge" }));
want(/10 МБ/.test(st25.chats.c.msgs.at(-1).text), "too large has words");
// 24. Один чат в двух местах (#649): переименование и удаление из окна — в
// чат телефона; подтверждение окна чат не меняет; отказ — словами.
const st24 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Старое", msgs: [], updated: 1 }, d: { title: "Другой", msgs: [], updated: 1 } } };
want(s.take(st24, { seq: 1, chat: "c", from: "desk" }, dk14(1, { kind: "rename", text: "Поставки" })) === true && st24.chats.c.title === "Поставки", "the window's rename reaches the phone");
want(s.take(st24, { seq: 2, chat: "d", from: "desk" }, dk14(2, { kind: "delete", text: "chat" })) === true && !st24.chats.d, "the window's delete reaches the phone");
want(s.take(st24, { seq: 3, chat: "c", from: "desk" }, dk14(3, { kind: "edited", text: "rename" })) === false && st24.chats.c.msgs.length === 0, "the window's acknowledgement changes nothing");
s.take(st24, { seq: 4, chat: "c", from: "desk" }, dk14(4, { kind: "error", text: "chaterr" }));
want(/не смогло/.test(st24.chats.c.msgs.at(-1)?.text || ""), "a refused edit is told in words");

// 26. Удаленный на телефоне чат не возвращается призраком (ревью #662): ответ,
// отказ и шаг окна для него — мимо; его неотправленное из исходящих уходит —
// платного хода для удаленного чата нет; удаление из окна — то же забвение.
want(typeof s.forget === "function", "forget is exported");
if (typeof s.forget === "function") {
  const st26 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { c: { title: "Сроки", msgs: [{ who: "me", text: "сроки?" }], pending: true, updated: 1 }, k: { title: "Другой", msgs: [], updated: 1 } },
    outbox: [{ chat: "c", sealed: "q", counter: "1" }, { chat: "k", sealed: "x", counter: "2" }] };
  const ob = st26.outbox;
  s.forget(st26, "c");
  // Тот же массив (ревью #665): отправка держит его голову через await —
  // новый массив снял бы чужое сообщение. Неотправленное помечено, не вынуто.
  want(!st26.chats.c && st26.outbox === ob && st26.outbox.filter((o) => !o.drop).length === 1 && st26.outbox.find((o) => !o.drop).chat === "k", "forget marks the chat's queued messages in place");
  want(s.take(st26, { seq: 1, chat: "c", from: "desk", at: "2026-11-16T10:00:00Z" }, dk14(1, { kind: "answer", text: "ответ" })) === false && !st26.chats.c, "an answer does not bring a deleted chat back");
  want(s.take(st26, { seq: 2, chat: "c", from: "desk" }, dk14(2, { kind: "error", text: "chaterr" })) === false && !st26.chats.c, "a refusal does not bring it back either");
  s.take(st26, { seq: 3, chat: "k", from: "desk" }, dk14(3, { kind: "delete", text: "chat" }));
  want(!st26.chats.k && s.take(st26, { seq: 4, chat: "k", from: "desk" }, dk14(4, { kind: "answer", text: "поздно" })) === false && !st26.chats.k, "the window's delete forgets the chat too");
}
// 27. Чат окна на телефоне (#669): «asked» заводит чат с названием окна, вопрос
// помечен «в окне» и ждет ответа; ответ ложится как обычно; удаленный — мимо.
const st27 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: {}, gone: { old: 1 } };
want(s.take(st27, { seq: 1, chat: "w", from: "desk", at: "2026-11-17T10:00:00Z" }, dk14(1, { kind: "asked", text: "сроки?", title: "Поставки" })) === true, "asked changes the state");
const c27 = () => st27.chats.w || { msgs: [] };
want(c27().title === "Поставки" && c27().msgs.length === 1 && c27().msgs[0].who === "me" && c27().msgs[0].window === true && c27().msgs[0].text === "сроки?" && c27().pending, "asked opens the window's chat on the phone");
s.take(st27, { seq: 2, chat: "w", from: "desk", at: "2026-11-17T10:00:01Z" }, dk14(2, { kind: "answer", text: "до пятницы" }));
want(c27().msgs.length === 2 && c27().msgs[1]?.who === "desk" && !c27().pending, "the window's answer follows its question");
s.take(st27, { seq: 3, chat: "w", from: "desk" }, dk14(3, { kind: "asked", text: "еще?", title: "Новое имя" }));
want(c27().title === "Поставки" && c27().msgs.length === 3, "a later asked keeps the phone's title");
want(s.take(st27, { seq: 4, chat: "old", from: "desk" }, dk14(4, { kind: "asked", text: "x", title: "y" })) === false && !st27.chats.old, "a deleted chat does not come back by asked");
// 28. Ревью #675: история пачкой; ответ на ход окна не сбрасывает источники и
// счетчик чата; «выпал из 50» не стирает чат с неотправленным вопросом.
const st28 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: {}, outbox: [] };
s.take(st28, { seq: 1, chat: "h", from: "desk", at: "2026-11-17T10:00:00Z" }, dk14(1, { kind: "history", title: "Поставки", history: [{ q: "q1", a: "a1" }, { q: "q2", a: "a2" }] }));
const h28 = st28.chats.h || { msgs: [] };
want(h28.title === "Поставки" && h28.msgs.length === 4 && h28.msgs[0].who === "me" && h28.msgs[0].window && h28.msgs[3].who === "desk" && h28.msgs[3].text === "a2" && !h28.pending, "history lands as window questions and answers");
const st28b = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { p: { title: "Чат", msgs: [], updated: 1, only: ["src-1"], context: { used: 900, window: 1000 } } } };
s.take(st28b, { seq: 1, chat: "p", from: "desk" }, dk14(1, { kind: "asked", text: "из окна" }));
s.take(st28b, { seq: 2, chat: "p", from: "desk" }, dk14(2, { kind: "answer", text: "ответ окна" }));
want(st28b.chats.p.only?.[0] === "src-1" && st28b.chats.p.context?.used === 900, "a window turn keeps the phone's sources and context");
const st28c = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { e: { title: "Старый", msgs: [{ who: "me", text: "не ушел", counter: "3", sent: false }], updated: 1 }, f: { title: "Пусто", msgs: [], updated: 1 } },
  outbox: [{ chat: "e", sealed: "q", counter: "3" }] };
s.take(st28c, { seq: 1, chat: "e", from: "desk" }, dk14(1, { kind: "delete", text: "evicted" }));
s.take(st28c, { seq: 2, chat: "f", from: "desk" }, dk14(2, { kind: "delete", text: "evicted" }));
want(st28c.chats.e && st28c.outbox.filter((o) => !o.drop).length === 1 && !st28c.chats.f, "evicted keeps a chat with an unsent question, drops an idle one");
// 29. Выбор модели и источников с телефона (#657): только из разрешенного,
// отправка — только измененного, «ждет окна» снимает подтверждение; ответ
// без выбора не затирает более поздний выбор телефона.
want(typeof s.setPick === "function" && typeof s.pickToSend === "function", "pick helpers exported");
if (typeof s.setPick === "function") {
  const desk29 = { model: "qwen3", models: ["qwen3", "llama-phone"], sources: [{ id: "a", name: "A" }, { id: "b", name: "B" }, { id: "c", name: "C" }] };
  const c29 = { title: "Чат", msgs: [], updated: 1, only: ["a", "b"] }; // окно дает чату a и b
  let v29 = s.choiceView(c29, desk29);
  want(v29.models.length === 2 && v29.model === "qwen3" && v29.choices.map((x) => x.id).join() === "a,b" && v29.choices.every((x) => x.on), "choices are the window's chat sources, all on");
  want(s.pickToSend(c29) === null, "nothing to send without a change");
  s.setPick(c29, { model: "llama-phone", only: ["b"] });
  v29 = s.choiceView(c29, desk29);
  want(v29.model === "llama-phone" && v29.pending && v29.choices.find((x) => x.id === "b").on && !v29.choices.find((x) => x.id === "a").on, "a local pick shows as waiting");
  want(s.pickToSend(c29)?.model === "llama-phone" && s.pickToSend(c29).only.join() === "b", "the change goes with the next question");
  const st29 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { p: c29 } };
  s.take(st29, { seq: 1, chat: "p", from: "desk" }, dk14(1, { kind: "answer", text: "ранний ответ", only: ["a", "b"] }));
  want(s.choiceView(c29, desk29).pending && s.choiceView(c29, desk29).model === "llama-phone", "an answer without the pick keeps the phone's later choice");
  s.take(st29, { seq: 2, chat: "p", from: "desk" }, dk14(2, { kind: "answer", text: "ответ", only: ["a", "b"], pick: { model: "llama-phone", only: ["b"] } }));
  v29 = s.choiceView(c29, desk29);
  want(!v29.pending && v29.model === "llama-phone" && s.pickToSend(c29) === null, "the window's confirmation clears «waiting»");
  s.setPick(c29, { model: "", only: [] }); // как в окне
  want(s.pickToSend(c29) && s.pickToSend(c29).model === "" && (s.pickToSend(c29).only || []).length === 0, "back to the window's choice is a change too");
  // Модель, которую окно перестало разрешать, не показывается выбранной.
  want(s.choiceView({ msgs: [], pick: { model: "gone-model" } }, desk29).model === "qwen3", "a revoked model falls back to the window's");
}
// 30. Ревью #677: п.1 — выбор, вернувшийся к подтвержденному, не «ждет окна»;
// п.2 — модель, которую окно отозвало, сбрасывается и уходит сбросом;
// п.3 — сохраненное в окне (сброс, другой телефон) телефон берет из ответа.
if (typeof s.setPick === "function") {
  const desk30 = { model: "qwen3", models: ["qwen3", "llama-phone"], sources: [{ id: "a", name: "A" }, { id: "b", name: "B" }] };
  const c30 = { title: "Чат", msgs: [], updated: 1, pick: { model: "llama-phone", only: ["b"] } };
  s.setPick(c30, { model: "", only: [] });
  s.setPick(c30, { model: "llama-phone", only: ["b"] });
  want(!c30.pickLocal && !s.choiceView(c30, desk30).pending, "a pick back at the confirmed one is not waiting");
  const c30b = { title: "Чат", msgs: [], updated: 1, pick: { model: "gone-model", only: [] } };
  const st30 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { p: c30b } };
  s.take(st30, { seq: 1, chat: s.deskChat(st30), from: "desk" }, dk14(1, { kind: "desk", desk: desk30 }));
  want(s.pickToSend(c30b)?.model === "" && s.choiceView(c30b, desk30).model === "qwen3", "a revoked model is reset and the reset goes with the next question");
  const c30c = { title: "Чат", msgs: [], updated: 1, pickLocal: { model: "llama-phone", only: [] } };
  const st30c = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { p: c30c } };
  s.take(st30c, { seq: 1, chat: "p", from: "desk" }, dk14(1, { kind: "answer", text: "ок", pick: {} }));
  want(s.choiceView(c30c, desk30).pending && c30c.pick.model === "", "an answer's empty pick is the window's «as in the window», a later local pick stays");
  const c30d = { title: "Чат", msgs: [], updated: 1, pick: { model: "llama-phone", only: ["b"] } };
  const st30d = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { p: c30d } };
  s.take(st30d, { seq: 1, chat: "p", from: "desk" }, dk14(1, { kind: "answer", text: "ок", pick: {} }));
  want(s.choiceView(c30d, desk30).model === "qwen3" && s.pickToSend(c30d) === null, "the window's reset shows on the phone");
}
// 31. Телефон подписывает ответ моделью и помечает вторую модель (#685).
{
  const c31 = { title: "Чат", msgs: [], updated: 1 };
  const st31 = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: { p: c31 } };
  s.take(st31, { seq: 1, chat: "p", from: "desk" }, dk14(1, { kind: "answer", text: "ок", model: "anthropic/claude-haiku-5.5" }));
  want(c31.msgs.at(-1).model === "anthropic/claude-haiku-5.5", "an answer keeps the model that wrote it");
  s.take(st31, { seq: 2, chat: "p", from: "desk" }, dk14(2, { kind: "answer", text: "еще" }));
  want(c31.msgs.at(-1).model === undefined, "an answer without a model is not signed");
  const desk31 = { model: "qwen3", second: "llama-phone", models: ["qwen3", "llama-phone"], sources: [] };
  want(s.choiceView({ msgs: [], updated: 1 }, desk31).second === "llama-phone", "the second model is marked in the choice");
  want(s.choiceView({ msgs: [], updated: 1 }, { model: "qwen3", models: ["qwen3"], sources: [] }).second === "", "no second model — no mark");
}
// 32. Вложение переживает перезапуск, повтор использует сохранённые шифротексты и ссылки.
{
  const { stageUpload, refreshUpload, uploadNext, finishUpload } = await import(new URL("./outbound.js", process.argv[1]));
  const { importKey, open, openFile, MAX_FILE_PLAIN } = await import(new URL("./crypto.js", process.argv[1]));
  const pair = await importKey("A".repeat(43));
  const payload = { kind: "question-v2", text: "секрет", attach: { name: "test.txt", type: "text/plain", size: MAX_FILE_PLAIN + 2 } };
  const bytes = new Uint8Array(payload.attach.size).fill(42);
  const entry = { chat: "c", counter: "9", upload: await stageUpload(pair, payload, bytes) };
  want(entry.upload.parts.length === 2, "large attachment is staged as encrypted pieces");
  want(!new TextDecoder().decode(entry.upload.meta).includes("test.txt"), "file metadata is encrypted in storage");
  const first = { id: "1".repeat(32), sha256: "a".repeat(64), size: entry.upload.parts[0].length };
  entry.upload = await uploadNext(entry.upload, async sealed => {
    want((await openFile(pair, sealed)).length === MAX_FILE_PLAIN, "piece uses mailbox encryption");
    return first;
  });
  const restored = structuredClone(entry);
  const second = { id: "2".repeat(32), sha256: "b".repeat(64), size: restored.upload.parts[0].length };
  await uploadNext(restored.upload, async () => { throw new Error("offline"); }).catch(() => {});
  want(restored.upload.refs.length === 1 && restored.upload.parts.length === 1, "failed retry keeps the saved checkpoint");
  restored.upload = await uploadNext(restored.upload, async () => second);
  const sealed = await finishUpload(pair, u8(1,2,3,4,5,6,7,8), restored);
  const opened = await open(pair, "c", "phone", s.unb64(sealed));
  const sent = JSON.parse(new TextDecoder().decode(opened.plain));
  want(opened.counter === 9n && sent.attach.pieces[0].id === first.id && sent.attach.pieces[1].id === second.id, "the envelope keeps its counter and resumes only missing pieces");
  const oldBatch = Date.UTC(2026, 11, 1);
  const expires = oldBatch + 2 * 24 * 60 * 60 * 1000;
  let pending = await stageUpload(pair, payload, bytes);
  pending = await uploadNext(pending, async () => first, oldBatch);
  pending = structuredClone(pending); // the app closed while the first piece was on the server
  const renewed = { ...first, id: "3".repeat(32) };
  pending = await uploadNext(pending, async sealed => {
    want((await openFile(pair, sealed)).length === MAX_FILE_PLAIN, "after expiration, resume reuploads the first piece");
    return renewed;
  }, expires);
  pending = await uploadNext(pending, async () => second, expires);
  const renewedItem = { ...entry, upload: pending };
  const renewedMessage = await open(pair, "c", "phone", s.unb64(await finishUpload(pair, u8(1,2,3,4,5,6,7,8), renewedItem)));
  const renewedRefs = JSON.parse(new TextDecoder().decode(renewedMessage.plain)).attach.pieces;
  want(renewedRefs.length === 2 && renewedRefs[0].id === renewed.id && renewedRefs[1].id === second.id,
    "the final message contains only current server references");
  const almostSent = refreshUpload(pending, expires + 2 * 24 * 60 * 60 * 1000);
  want(almostSent.parts.length === 2 && almostSent.refs.length === 0,
    "a pause just before assembling the envelope also resets the checkpoint");
  const legacy = { ...entry, upload: { meta: entry.upload.meta, parts: [], refs: [first, second] } };
  const checked = [];
  await finishUpload(pair, u8(1,2,3,4,5,6,7,8), legacy, async id => { checked.push(id); return true; });
  want(checked.join() === [first.id, second.id].join(), "older checkpoints with live links still send");
  try {
    await finishUpload(pair, u8(1,2,3,4,5,6,7,8), legacy, async () => false);
    want(false, "older checkpoints must not send missing links");
  } catch (err) {
    want(err.permanent && err.message.includes("Приложите файл снова"), "an expired legacy checkpoint explains how to recover");
  }
  const voice = { chat: "v", counter: "10", upload: await stageUpload(pair, { kind:"voice-v2", text:"ask" }, u8(1, 2, 3)) };
  voice.upload = await uploadNext(voice.upload, async () => first);
  const heard = await open(pair, "v", "phone", s.unb64(await finishUpload(pair, u8(1,2,3,4,5,6,7,8), voice)));
  want(JSON.parse(new TextDecoder().decode(heard.plain)).file.id === first.id, "voice uses the same durable queue");
}
// 33. Ход другого запроса не присваивает исполнителя новому вопросу.
{
  const c = { msgs: [], pending: false };
  const st = { chats:{c}, seen:{}, after:0, sender:u8(1,1,1,1,1,1,1,1) };
  s.asked(c, "старый", "1", 1, "01".repeat(8));
  s.asked(c, "новый", "2", 2, "01".repeat(8));
  const remote = (seq, p) => s.take(st, { seq, chat:"c", from:"desk" }, dk14(seq, p));
  remote(1, { kind:"accepted", text:"", executor:"Ноутбук", request:"1", requestSender:"01".repeat(8) });
  want(!c.accepted, "acceptance of an earlier request does not change the active request");
  remote(2, { kind:"answer", text:"старый ответ", executor:"Ноутбук", request:"1", requestSender:"01".repeat(8) });
  want(c.pending && c.msgs.at(-1).executor === "Ноутбук", "an earlier answer keeps the next question pending");
  remote(3, { kind:"accepted", text:"", executor:"Стационарный ПК", request:"2", requestSender:"02".repeat(8) });
  want(!c.accepted, "equal counters of different phones do not match");
  remote(4, { kind:"accepted", text:"", executor:"Стационарный ПК", request:"2", requestSender:"01".repeat(8) });
  want(s.waitView(c).text.includes("Стационарный ПК"), "current executor appears in the wait view");
}
// Статусы исполнения привязаны к запросу по счетчику и отправителю (#820).
{
  const sender = "01".repeat(8), other = "03".repeat(8);
  const c = { msgs: [{ who: "desk", text: "прежний ответ" }], context: { used: 42 }, only: ["прежний источник"] };
  const st = { chats: { c }, seen: {}, after: 0, sender: u8(1,1,1,1,1,1,1,1), outbox: [] };
  let seq = 0;
  const remote = (kind, request, fields = {}) => s.take(st, { seq: ++seq, chat: "c", from: "desk" },
    dk14(seq, { kind, request, requestSender: sender, ...fields }));
  const q = (counter) => {
    s.asked(c, "вопрос " + counter, counter, seq, sender);
    return c.msgs.at(-1);
  };
  const status = (question) => s.executionText?.(question.execution) || "";
  const first = q("1");
  for (const [request, fields] of [[undefined, {}], [1, {}], ["01", {}], ["1", { requestSender: "" }], ["1", { requestSender: other }]]) {
    want(!remote("interrupted", request, fields) && c.pending && !status(first), "invalid interruption leaves normal waiting intact");
  }
  first.voice = true;
  st.outbox.push({ chat: "c", counter: "1" }, { chat: "c", counter: "2" }, { chat: "other", counter: "1" });
  want(remote("unconfirmed", "1", { executor: "Другой компьютер" }) && !c.pending && first.sent && status(first).includes("подтвердить"),
    "ambiguity stops waiting for a voice question and persists readable text");
  want(st.outbox.length === 3 && st.outbox[0].drop && !st.outbox[1].drop && !st.outbox[2].drop,
    "only the exact delivered request is suppressed in the outbox");
  want(status(structuredClone(first)) === status(first) && c.context.used === 42 && c.only[0] === "прежний источник",
    "status survives storage and preserves previous results");
  want(!remote("accepted", undefined, { executor: "Ноутбук" }) && !remote("step", "1", { text: "Шаг" }) &&
    !remote("accepted", "1", { executor: "Ноутбук", requestSender: other }) && !c.pending,
    "untagged or unverified progress cannot revive a request");
  want(remote("step", "1", { executor: "Ноутбук", text: "Читаю" }) && c.pending && !status(first) && c.step === "Читаю",
    "correlated progress from the winner revives waiting even if another executor reported ambiguity");
  const losingStep = { sender: u8(3,3,3,3,3,3,3,3), counter: 1n,
    plain: enc({ kind: "step", request: "1", requestSender: sender, executor: "Ноутбук", text: "Чужой шаг" }) };
  want(!s.take(st, { seq: ++seq, chat: "c", from: "desk" }, losingStep) && c.step === "Читаю",
    "another desk sender cannot replace winning progress even with the same label");
  want(!remote("unconfirmed", "1") && c.pending && c.accepted, "ambiguity cannot supersede validated progress");
  want(remote("interrupted", "1", { executor: "Ноутбук" }) && !c.pending && status(first).includes("прервана") && !c.accepted && !c.step,
    "durable interruption replaces progress and has distinct text");
  want(!remote("unconfirmed", "1") && !remote("accepted", "1", { executor: "Ноутбук" }) && !c.pending,
    "interruption cannot be downgraded or revived by progress");
  want(remote("answer", "1", { executor: "Ноутбук", text: "готово", heard: "расшифровка" }) &&
    first.answered && !first.voice && first.text === "расшифровка" && !status(first) && c.msgs.at(-1).text === "готово",
    "a correlated voice answer replaces the interruption and keeps its transcript");
  want(!remote("interrupted", "1") && !c.pending, "completion wins over a later interruption");
  const second = q("2"), third = q("3");
  want(remote("unconfirmed", "2") && !!status(second) && !status(third) && c.pending, "older request shows its status while the newer question keeps waiting");
  want(remote("unconfirmed", "3") && !c.pending && !!status(third), "current question shows ambiguity");
  want(remote("answer", "2", { text: "старый ответ" }) && !!status(third) && !c.pending,
    "older reply leaves the newer ambiguity in place");
  want(remote("accepted", "3", { executor: "Ноутбук" }) && c.pending && !status(third), "correlated acceptance also revives waiting");
  want(remote("answer", "3", { text: "новый ответ" }) && !c.pending, "normal answer finishes revived waiting");
  const fourth = q("4");
  c.listeningRequest = { counter: "5", sender };
  c.listening = Date.now();
  want(typeof s.expireDictation === "function" && s.expireDictation(c, c.listening + 300_001) &&
    !c.listening && c.listeningRequest?.counter === "5" && c.listeningRequest.timedOut,
    "dictation timeout retains the request identity so a later outcome can still arrive");
  want(remote("unconfirmed", "5") && !c.listening && !!status(c.listeningRequest) && c.pending && !status(fourth),
    "dictation ambiguity persists independently from a waiting question");
  want(!remote("heard", undefined, { text: "чужая диктовка" }) && !!status(c.listeningRequest),
    "an unbound transcript cannot resolve a dictation status");
  want(remote("accepted", "5", { executor: "Ноутбук" }) && c.listening && !status(c.listeningRequest) && !c.accepted,
    "dictation acceptance restores only its own listening state");
  want(remote("interrupted", "5") && !c.listening && status(c.listeningRequest).includes("прервана") && c.pending,
    "dictation interruption independently persists in the chat");
  want(remote("heard", "5", { text: "поздняя диктовка" }) && c.heard === "поздняя диктовка" && !c.listeningRequest && c.pending,
    "late correlated dictation clears its status without finishing a question");
  want(!remote("interrupted", "5") && c.pending, "completed dictation ignores notices");
  const fifth = q("6");
  delete fifth.sender; // own question stored by a previous page version
  want(remote("unconfirmed", "6") && remote("answer", "6", { text: "сразу ответ" }) && fifth.answered && !status(fifth),
    "real answer supersedes ambiguity without a progress event");
  const sixth = q("7");
  remote("answer", "7", { text: "новый завершён" });
  want(sixth.answered && remote("interrupted", "4") && status(fourth).includes("прервана") && !status(sixth) && !c.pending,
    "a late outcome is attached to the old question without changing newer completion");
  const seventh = q("8");
  remote("asked", undefined, { text: "вопрос с компьютера" });
  remote("answer", undefined, { text: "ответ на запрос окна" });
  want(remote("answer", "8", { text: "ответ телефону", context: { used: 17, window: 100 }, only: ["источник телефона"] }) &&
    seventh.answered && c.context?.used === 17 && c.only?.[0] === "источник телефона",
    "a completed window turn does not mask the latest phone reply metadata");
  const eighth = q("9");
  c.accepted = true; // legacy accepted state has no per-request executor marker
  want(!remote("unconfirmed", "9") && c.pending && c.accepted && !status(eighth),
    "an ambiguous notice cannot replace a stored legacy acceptance");
  remote("asked", undefined, { text: "вопрос из окна" });
  want(!remote("unconfirmed", "9") && !status(eighth) && c.windowTurn,
    "a window turn does not erase previously stored phone acceptance");
  remote("answer", undefined, { text: "ответ окна" });
  const ninth = q("10"), tenth = q("11");
  want(remote("accepted", "10", { executor: "Победитель" }) && c.pending && !c.accepted && !status(tenth),
    "acceptance for an older request is recorded without changing newer pending");
  const unknownByLoser = { sender: u8(3,3,3,3,3,3,3,3), counter: 2n,
    plain: enc({ kind: "unconfirmed", request: "10", requestSender: sender, executor: "Проигравший" }) };
  want(!s.take(st, { seq: ++seq, chat: "c", from: "desk" }, unknownByLoser) && !status(ninth) && c.pending,
    "an ambiguous notice cannot supersede an older request's acceptance");
  s.forget(st, "c");
  want(!remote("interrupted", "7") && !remote("unconfirmed", "7") && !remote("answer", "7", { text: "поздно" }) && !st.chats.c,
    "late statuses and answers never recreate a deleted chat");
}
// Заголовки новых чатов из окна обрезаются по кодовым точкам.
for (const kind of ["asked", "history"]) {
  const st = { sender: u8(1, 1, 1, 1, 1, 1, 1, 1), after: 0, seen: {}, chats: {} };
  const prefix = "a".repeat(59);
  const cases = [
    [prefix + "😀z", prefix + "😀"],
    [prefix + "az", prefix + "a"],
    ["", "Чат"],
  ];
  for (const [index, [title, expected]] of cases.entries()) {
    const chat = kind + index;
    s.take(st, { seq: index + 1, chat, from: "desk" }, dk(index + 1, { kind, title }));
    want(st.chats[chat]?.title === expected, kind + " preserves title code points (case " + index + ")");
  }
}
console.log(fails.length ? fails.join("\n") : "ok");
`

// Логика страницы телефона проверяется, а не верится на слово: повторная
// привязка, повтор, свое, другой телефон, счетчик двух вкладок, base64 64 КБ.
func TestPhoneStateLogic(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("нет node: логика страницы телефона не проверена")
	}
	mod, _ := filepath.Abs("static/state.js")
	out, err := exec.Command(node, "--input-type=module", "-e", stateCheck, "file://"+mod).CombinedOutput()
	if got := strings.TrimSpace(string(out)); err != nil || got != "ok" {
		t.Fatalf("node: %v\n%s", err, got)
	}
}

const voiceConversationCheck = `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(process.argv[1], 'utf8');
const first = source.indexOf('const QUIET_MS =');
const last = source.indexOf('// «+» (#650)', first);
assert.ok(first >= 0 && last > first);
const buttons = new Map();
const listeners = new Map();
const doc = Object.assign(new EventTarget(), { hidden: false });
const audio = { streams: 0, active: 0, played: [], input: null, reading: null };
const chat = { msgs: [], pending: false };
const st = { chats: { c: chat }, desk: { hear: 'device' }, pair: {} };
let now = 0;
let requestCount = 0;
let delayMic;
class AudioContext {
  sampleRate = 16000;
  destination = {};
  resume() { return Promise.resolve(); }
  close() { return Promise.resolve(); }
  createMediaStreamSource() { return { connect() {}, disconnect() {} }; }
  createScriptProcessor() { audio.input = { connect() {}, disconnect() {} }; return audio.input; }
}
const scope = {
  st, ui: { chat: 'c', view: 'chat' }, pairingRejected: false, restoringDraft: false,
  document: doc, AudioContext, AbortController, Float32Array,
  window: { speechSynthesis: true },
  speechSynthesis: {
    getVoices: () => [{ lang: 'ru-RU', localService: true }],
    cancel() {},
    speak(utterance) { if (utterance.text) { audio.reading = utterance; audio.played.push(utterance.text); } },
  },
  SpeechSynthesisUtterance: class { constructor(text) { this.text = text; } },
  navigator: { mediaDevices: { async getUserMedia() {
    audio.streams++;
    if (delayMic) await new Promise(resolve => { delayMic.ready = resolve; });
    audio.active++;
    return { getTracks: () => [{ stop() { audio.active--; } }] };
  } } },
  Date: { now: () => now }, setTimeout: () => 1, clearTimeout() {},
  addEventListener: (event, f) => listeners.set(event, f), removeEventListener() {},
  $: id => {
    if (!buttons.has(id)) buttons.set(id, { addEventListener(event, f) { this[event] = f; }, setAttribute(k,v) { this[k] = v; } });
    return buttons.get(id);
  },
  currentPair: (a, b) => a.pair === b.pair, askDesk() {}, persist() {}, note() {}, poll() {},
  show: () => voice.paintVoice(chat), expireDictation: () => false, voiceLimit: () => 90000,
  hearNote: () => '', wavOf: x => x, stageUpload: async () => ({}),
  asked: (c, text, counter, at, sender) => { c.msgs.push({ who: 'me', text, counter, at, sender }); c.pending = true; },
  enqueue: async (id, payload, mark) => { assert.equal(id, 'c'); assert.equal(payload.text, 'ask'); mark(chat, String(++requestCount), 'phone'); },
};
const voice = vm.runInNewContext(source.slice(first, last) + '\n({paintVoice, stopVoiceConversation})', scope);
const settled = () => new Promise(resolve => setImmediate(resolve));
const talk = buttons.get('talk');
const frame = value => audio.input.onaudioprocess({ inputBuffer: { getChannelData: () => new Float32Array([value]) } });
async function ask() {
  frame(1);
  now += 1600;
  frame(0);
  await settled();
  assert.equal(audio.active, 0, 'waiting for a reply must not keep recording');
}
function reply(counter, sender = 'phone') {
  chat.say = { at: now, text: 'ответ ' + counter, counter: String(counter), sender };
  voice.paintVoice(chat);
}
(async () => {
  talk.click();
  await settled();
  assert.equal(audio.active, 1);
  await ask();
  reply(1, 'other-phone');
  assert.deepEqual(audio.played, [], 'an answer to a different device must not start playback');
  chat.pending = false;
  reply(1);
  assert.deepEqual(audio.played, ['ответ 1']);
  assert.equal(audio.active, 0, 'during playback the microphone must be closed');
  audio.reading.onend();
  await settled();
  assert.equal(audio.active, 1, 'next turn starts after speech ends');
  await ask();
  chat.pending = false;
  reply(2);
  const stoppedSpeech = audio.reading;
  talk.click();
  stoppedSpeech.onend();
  await settled();
  assert.equal(audio.streams, 2, 'late end after Stop must not reopen mic');
  assert.equal(talk['aria-pressed'], 'false');

  delayMic = {};
  talk.click();
  await settled();
  talk.click();
  delayMic.ready();
  await settled();
  assert.equal(audio.active, 0, 'late permission result must close its stream after Stop');
  delayMic = null;

  talk.click();
  await settled();
  doc.hidden = true;
  doc.dispatchEvent(new Event('visibilitychange'));
  await settled();
  assert.equal(audio.active, 0, 'hidden screen stops recording');
  doc.hidden = false;
  doc.dispatchEvent(new Event('visibilitychange'));
  await settled();
  assert.equal(audio.active, 0, 'returning never enables the microphone without another tap');
})().catch(err => { console.error(err); process.exitCode = 1; });
`

func TestPhoneVoiceConversation(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("нет node: голосовой разговор не проверен")
	}
	cmd := exec.CommandContext(t.Context(), node, "-e", voiceConversationCheck, "static/app.js")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("голосовой разговор: %v\n%s", err, out)
	}
}

// Предел файла на телефоне — тот же, что у окна (ревью #661): разойдутся —
// телефон пропустит, окно ответит отказом.
func TestPhoneAttachLimitMatchesTheRelay(t *testing.T) {
	src, err := os.ReadFile("static/state.js")
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("export const MAX_ATTACH = %d;", mailrelay.MaxAttachment)
	if !strings.Contains(string(src), want) {
		t.Errorf("state.js has no %q", want)
	}
}
