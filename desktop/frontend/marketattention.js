const initMarketAttention = (() => {
  const statuses = {
    missing: "загрузите отчёт",
    stale: "обновите отчёт за недавний период",
    incomplete: "в отчёте не хватает данных за завершённый период",
    ready: "отчёт проверен",
  };

  const metric = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 });
  const date = new Intl.DateTimeFormat("ru-RU", { dateStyle: "short", timeStyle: "short" });
  const formatDay = (day) => day.split("-").reverse().join(".");

  function initTelegram(root, native, notify) {
    const panel = root.querySelector("#attention-telegram");
    const form = root.querySelector("#attention-telegram-form");
    const refresh = root.querySelector("#attention-telegram-refresh");
    const sendNow = root.querySelector("#attention-telegram-send-now");
    const status = root.querySelector("#attention-telegram-status");
    const { shopId, adsId, linkServerId, enabled, delivery, dailyTime, timeZone } = form.elements;
    const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
    const zones = root.querySelector("#attention-telegram-zones");
    for (const zone of new Set(["UTC", localZone, ...(Intl.supportedValuesOf?.("timeZone") ?? [])])) {
      zones.append(new Option(zone, zone));
    }
    let busy = false;
    let dirty = false;
    let saved = null;
    let connections = [];

    function updateDeliveryFields() {
      const daily = delivery.value === "daily";
      for (const field of [dailyTime, timeZone]) {
        field.closest("label").hidden = !daily;
        field.required = daily;
      }
    }

    function updateSendNow() {
      if (sendNow) sendNow.disabled = busy || dirty || !saved?.chatId || saved.awaitingDeliveryCheck || !(saved.shopId || saved.adsId);
    }

    function show(view, note) {
      saved = view;
      updateSendNow();
      status.textContent = [
        note,
        view.chatId ? "Общий чат Telegram настроен." : "Настройте общий чат Telegram.",
        view.enabled ? "Автоотправка включена." : "Автоотправка выключена.",
        view.lastSent ? "Последняя отправка " + date.format(new Date(view.lastSent)) + "." : "",
        view.checkStatus === view.lastError ? "" : view.checkStatus,
        view.lastError,
      ].filter(Boolean).join(" ");
    }

    function choices(select, rows, selected, empty, unavailable) {
      select.replaceChildren(new Option(empty, ""), ...rows.map((row) => new Option(row.name, row.id)));
      if (selected && !Array.from(select.options).some((option) => option.value === selected)) {
        select.add(new Option(unavailable, selected));
      }
      select.value = selected;
    }

    async function perform(action) {
      if (busy) return;
      busy = true;
      for (const control of form.elements) control.disabled = true;
      try {
        await action(native());
      } catch (error) {
        status.textContent = (typeof error === "string" ? error : error?.message) ||
          "Действие не удалось. Попробуйте ещё раз.";
        notify(status.textContent, true);
      } finally {
        busy = false;
        for (const control of form.elements) control.disabled = !saved && control !== refresh;
        updateSendNow();
      }
    }

    async function load(app) {
      const view = await app.MarketsOzonTelegram();
      if (saved && saved.destinationRevision !== view.destinationRevision) dirty=false;
      choices(shopId, connections.filter((row) => row.kind === "ozon"),
        dirty ? shopId.value : view.shopId, "Не выбран", "Кабинет недоступен");
      choices(adsId, connections.filter((row) => row.kind === "ozon-ads"),
        dirty ? adsId.value : view.adsId, "Не выбран", "Кабинет недоступен");
      choices(linkServerId, view.linkServers || [], dirty ? linkServerId.value : view.linkServerId || "",
        "Без ссылки", "Сервер недоступен");
      if (!dirty) {
        enabled.checked = view.enabled;
        delivery.value = view.dailyTime || view.timeZone ? "daily" : "instant";
        dailyTime.value = view.dailyTime || "09:00";
        timeZone.value = view.timeZone || localZone;
        updateDeliveryFields();
      }
      show(view, dirty ? "Есть несохранённые изменения." : "");
    }

    form.addEventListener("input", () => {
      updateDeliveryFields();
      dirty = true;
      updateSendNow();
      status.textContent = "Есть несохранённые изменения.";
    });
    form.addEventListener("submit", (event) => {
      event.preventDefault();
      void perform(async (app) => {
        await app.MarketsOzonSubscriptionSave({
          enabled: enabled.checked, shopId: shopId.value, adsId: adsId.value,
          linkServerId: linkServerId.value,
          ...(saved?.destinationRevision != null && {destinationRevision:saved.destinationRevision}),
          ...(delivery.value === "daily" && { dailyTime: dailyTime.value, timeZone: timeZone.value }),
        });
        dirty = false;
        show(await app.MarketsOzonTelegram(), "Настройки сохранены.");
        notify("Настройки сохранены.", false);
      });
    });
    refresh.addEventListener("click", () => void perform(load));
    sendNow?.addEventListener("click",()=>{
      if(dirty||sendNow.disabled)return;
      void perform(async app=>{
        if(!app?.MarketsOzonTelegramSendNow)throw new Error("Разовая сводка недоступна в этой версии DVK.");
        try {
          await app.MarketsOzonTelegramSendNow(saved.destinationRevision || 0);
        } catch (error) {
          // Read back the persisted pause after an explicit refusal. Keep the original delivery error.
          try { await load(app); } catch { /* Настройки можно обновить отдельной кнопкой. */ }
          throw error;
        }
        show(await app.MarketsOzonTelegram(),"Разовая сводка отправлена.");
        notify("Разовая сводка отправлена.",false);
      });
    });

    const open = async (rows) => {
      if (!native()?.MarketsOzonTelegram) return;
      connections = rows;
      panel.hidden = false;
      await perform(load);
    };
    open.refresh = async () => {
      if (!saved) return;
      await perform(async (app) => {
        await load(app);
        if (!saved.enabled) enabled.checked = false;
      });
    };
    return open;
  }

  function initMarketAttention(root, native, openSource, notify = () => {}) {
    const shop = root.querySelector("#attention-shop");
    const ads = root.querySelector("#attention-ads");
    const status = root.querySelector("#attention-status");
    const form = root.querySelector("#attention-form");
    const submit = form.querySelector("button[type=submit]");
    const items = root.querySelector("#attention-items");
    const filters = [[shop, "shopId"], [ads, "adsId"]];
    const selectionKey = "dvk.markets.ozon.attention";
    const chosen = {};
    const initialChoice = {};
    let request = 0;
    const openTelegram = initTelegram(root, native, notify);

    try {
      const saved = JSON.parse(localStorage.getItem(selectionKey));
      for (const [, key] of filters) {
        if (typeof saved?.[key] === "string") chosen[key] = saved[key];
      }
    } catch { /* выбор останется доступен в текущем окне */ }

    function fill(select, connections, key) {
      if (select.options.length === 0) initialChoice[key] = connections.length === 1 ? connections[0].id : "";
      select.replaceChildren(new Option("Не выбран", ""), ...connections.map((row) => new Option(row.name, row.id)));
      const id = chosen[key] ?? initialChoice[key];
      select.value = connections.some((row) => row.id === id) ? id : "";
    }

    function sourceStatus(label, select, state, incomplete, error) {
      if (!select.value) return "";
      return label + " — " + (error || statuses[state]) +
        (incomplete ? ". Строк с неполными данными: " + metric.format(incomplete) : "");
    }

    function render(report) {
      const messages = [
        sourceStatus("Магазин", shop, report.shop, report.shopIncomplete, report.shopError),
        sourceStatus("Реклама", ads, report.ads, report.adsIncomplete, report.adsError),
      ].filter(Boolean);
      if (!report.items.length && (report.shop === "ready" || report.ads === "ready")) {
        messages.unshift("В проверенных строках отклонений нет.");
      }
      status.textContent = messages.join(" ");
      for (const row of report.items) {
        const ad = row.kind === "cpc_no_orders";
        const item = document.createElement("li");
        const details = document.createElement("div");
        const title = document.createElement("strong");
        title.textContent = ad ? "Расход CPC без заказов" : "Запаса меньше чем на две недели";
        const facts = document.createElement("p");
        const values = ad
          ? "Кампания " + row.campaign + ", расход " + metric.format(Number(row.spend)) + " ₽, заказов 0"
          : "Остаток " + metric.format(row.stock) + " шт., без отмен " + metric.format(row.ordersPerDay) + " шт. в день";
        facts.textContent = "SKU " + row.sku + ". " + values + ". " +
          formatDay(row.window.from) + " – " + formatDay(row.window.to) +
          ". Загружено " + date.format(new Date(row.window.loadedAt)) + ".";
        details.append(title, facts);
        const button = document.createElement("button");
        button.type = "button";
        button.className = "btn";
        button.textContent = ad ? "Открыть отчёт CPC" : "Открыть товар";
        const id = ad ? ads.value : shop.value;
        button.disabled = !id;
        button.onclick = () => openSource(ad ? "ads" : "shop", {
          id, sku: row.sku, window: row.window, ...(ad && { campaign: row.campaign }),
        });
        item.append(details, button);
        items.append(item);
      }
      items.hidden = !report.items.length;
    }

    async function refresh() {
      const seq = ++request;
      items.replaceChildren();
      items.hidden = true;
      if (!shop.value && !ads.value) {
        status.textContent = "Выберите подключённый кабинет магазина или рекламы.";
        return;
      }
      status.textContent = "Проверяю сохранённые отчёты…";
      try {
        const report = await native().MarketsOzonAttention(shop.value, ads.value);
        if (seq === request) render(report);
      } catch {
        if (seq === request) status.textContent = "Отчёты не удалось проверить. Попробуйте ещё раз.";
      }
    }

    form.addEventListener("submit", (event) => {
      event.preventDefault();
      void (shop.disabled ? open() : refresh());
    });
    for (const [select, key] of filters) {
      select.addEventListener("change", () => {
        chosen[key] = select.value;
        try { localStorage.setItem(selectionKey, JSON.stringify(chosen)); } catch { /* только до закрытия окна */ }
        void refresh();
      });
    }

    async function open(summary) {
      const seq = ++request;
      const app = native();
      items.replaceChildren();
      items.hidden = true;
      if (!app?.MarketsOzonAttention) {
        status.textContent = "Проверка доступна в окне DVK.";
        return;
      }
      shop.disabled = ads.disabled = submit.disabled = true;
      status.textContent = "Читаю список кабинетов…";
      try {
        const rows = (await app.Connections()).filter((row) => row.enabled);
        if (seq !== request) return;
        fill(shop, rows.filter((row) => row.kind === "ozon"), "shopId");
        fill(ads, rows.filter((row) => row.kind === "ozon-ads"), "adsId");
        shop.disabled = ads.disabled = submit.disabled = false;
        void openTelegram(rows);
        if (summary) {
          shop.value = summary.shopId || "";
          ads.value = summary.adsId || "";
          render({ items: summary.items, shop: shop.value ? "ready" : "missing", ads: ads.value ? "ready" : "missing" });
          const missing = summary.shopId && !shop.value || summary.adsId && !ads.value;
          status.textContent = missing
            ? "Сигналы из сводки Telegram. Один из кабинетов недоступен."
            : "Сигналы из сводки Telegram.";
          return;
        }
        await refresh();
      } catch {
        if (seq !== request) return;
        status.textContent = "Кабинеты не удалось прочитать. Повторите проверку отчётов.";
        submit.disabled = false;
      }
    }
    return { open, refreshTelegram: openTelegram.refresh, version: () => request };
  }
  return initMarketAttention;
})();
