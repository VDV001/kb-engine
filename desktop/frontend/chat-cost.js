"use strict";

// Суммы приходят строками. Ноль известен, пустое значение — нет.
function chatCostHTML(estimate, cost) {
  if (!estimate && !cost) return "";
  const money = value => typeof value === "string" && /^\d+$/.test(value) ? stPicoUsd(value) : "";
  const summary = [], info = [], hints = [];
  if (estimate) {
    const e = estimate;
    const quote = money(e.quotePico), input = money(e.inputPico), output = money(e.outputPico);
    const label = quote ? "Оценка · " + quote : input ? "Только вход · " + input : "Оценка недоступна";
    summary.push(label + (e.partial && quote ? " (частично)" : ""));
    const atLimit = money(e.atLimitPico);
    if (atLimit) summary.push("При лимите ответа · " + atLimit);
    info.push([e.model, e.route].filter(Boolean).join(" · "));
    info.push("Тариф · " + (e.tariffSource || "неизвестен"));
    if (e.currency) info.push("Валюта · " + e.currency);
    info.push("Токенов на входе · " + stNum(e.inputTokens) + (input ? " · " + input : ""));
    if (e.outputTokens != null) info.push("Токенов в ответе · около " + stNum(e.outputTokens) + (output ? " · " + output : ""));
    info.push(e.assumption || (e.outputTokens == null ? "Длина ответа неизвестна" : ""));
    info.push(e.maxOutputTokens ? "Лимит ответа в токенах · " + stNum(e.maxOutputTokens) : "Лимит ответа не задан");
    if (e.components?.length) info.push("Учтено · " + e.components.join(", "));
    if (e.partial) info.push("Оценка учитывает только часть расходов.");
    info.push(...(e.limitations || []));
    if (atLimit) info.push("Сумма при лимите приведена для одного вызова. Итог может быть выше.");
    hints.push("Токенов на входе около " + stNum(e.inputTokens) + ". Оценка зависит от тарифа и длины ответа.");
    if (atLimit) hints.push("При лимите показан пример для одного вызова. Поиск и повторные вызовы могут увеличить расход.");
  }
  if (cost) {
    const actual = money(cost.actualPico);
    const incomplete = cost.billedCalls < cost.calls;
    summary.unshift("По данным провайдера · " + (actual || "нет суммы") + (actual && incomplete ? " (частично)" : ""));
    info.unshift("Стоимость вызовов для ответа · " + cost.billedCalls + " из " + cost.calls);
    if (cost.providers?.length) info.unshift("Ответили · " + cost.providers.join(", "));
    if (cost.usedModel && estimate?.model && cost.usedModel !== estimate.model) info.unshift("Ответила модель · " + cost.usedModel);
    if (cost.background) info.unshift("Разбор ответа для портрета учитывается отдельно в «Статистика → Журнал».");
    if (estimate) info.unshift(cost.shown ? "Оценка, показанная до отправки."
      : "Оценка по настройкам на момент отправки.");
    if (cost.changed) info.unshift("Данные изменились. Сохранена оценка, показанная перед отправкой.");
    if (incomplete) info.push("Полная стоимость вызовов для ответа неизвестна.");
    if (cost.note) info.push(cost.note);
    hints.push("Вызовов с известной стоимостью · " + cost.billedCalls + " из " + cost.calls + ".");
    if (incomplete) hints.push("Полная стоимость неизвестна.");
    hints.push("Расход может отличаться от оценки из-за длины ответа, кеша, маршрута и шагов поиска.");
  }
  const title = cost ? "Стоимость ответа" : "Оценка до отправки";
  const tipBody = hints.join(" ");
  const labels = summary.map(s => `<span>${esc(s)}</span>`).join(" ");
  const rows = info.filter(Boolean).map(s => `<div>${esc(s)}</div>`).join("");
  return `<details class="chat-cost"><summary${mkTip(title, tipBody)}>${labels}</summary><div class="chat-cost-info">${rows}</div></details>`;
}

// История заменяется целиком при чтении чата. Сравниваем ссылку, чтобы
// не сериализовать все ответы на каждую клавишу.
function createChatCost(box, snapshot) {
  let current, shown, timer, expiry, sequence = 0;
  // Сверяем состояние и до обращения к окну, и после ожидания ответа.
  function currentTurn(turn) {
    if (turn !== sequence) return false;
    refresh();
    return turn === sequence;
  }
  function refresh() {
    const next = snapshot();
    if (current?.key === next?.key && current?.history === next?.history) return;
    current = next;
    const turn = ++sequence;
    clearTimeout(timer);
    clearTimeout(expiry);
    shown = undefined;
    box.hidden = true;
    box.replaceChildren();
    dropStaleTip();
    if (!next) return;
    timer = setTimeout(async () => {
      if (!currentTurn(turn)) return;
      try {
        const estimate = await native().ChatCostEstimate(next.request);
        if (!currentTurn(turn) || !estimate || estimate.model !== next.model) return;
        if (estimate.expiresAt && estimate.expiresAt <= Date.now()) {
          invalidate();
          return;
        }
        box.innerHTML = chatCostHTML(estimate);
        box.hidden = false;
        shown = estimate;
        if (estimate.expiresAt) expiry = setTimeout(invalidate, estimate.expiresAt - Date.now());
      } catch { /* Оценка необязательна, отправка доступна и без нее. */ }
    }, 350);
  }
  function invalidate() {
    current = undefined;
    refresh();
  }
  refresh.shownID = () => {
    refresh();
    return shown && (!shown.expiresAt || shown.expiresAt > Date.now()) ? shown.quoteId : undefined;
  };
  return refresh;
}
