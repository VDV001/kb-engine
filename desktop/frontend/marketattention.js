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

  function initMarketAttention(root, native, openSource) {
    const shop = root.querySelector("#attention-shop");
    const ads = root.querySelector("#attention-ads");
    const status = root.querySelector("#attention-status");
    const form = root.querySelector("#attention-form");
    const submit = form.querySelector("button[type=submit]");
    const items = root.querySelector("#attention-items");
    let request = 0;

    function fill(select, connections) {
      const previous = select.value;
      const initial = select.options.length === 0;
      select.replaceChildren(new Option("Не выбран", ""), ...connections.map((row) => new Option(row.name, row.id)));
      if (connections.some((row) => row.id === previous)) select.value = previous;
      else if (initial && connections.length === 1) select.value = connections[0].id;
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
        button.onclick = () => openSource(ad ? "ads" : "shop", { id, sku: row.sku });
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
      void refresh();
    });
    for (const select of [shop, ads]) select.addEventListener("change", () => void refresh());

    return {
      async open() {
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
          fill(shop, rows.filter((row) => row.kind === "ozon"));
          fill(ads, rows.filter((row) => row.kind === "ozon-ads"));
          shop.disabled = ads.disabled = submit.disabled = false;
          await refresh();
        } catch {
          if (seq === request) status.textContent = "Кабинеты не удалось прочитать. Откройте вкладку ещё раз.";
        }
      },
    };
  }
  return initMarketAttention;
})();
