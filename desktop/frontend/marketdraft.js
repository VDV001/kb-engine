/* global window, localStorage */
function initMarketDraft(root, native, cabinets, loadNiches) {
  const find = (selector) => root.querySelector(selector);
  const own = find("#mk-draft-own");
  const research = find("#mk-draft-research");
  const editor = find("#mk-draft-editor");
  const ownStatus = find("#mk-draft-own-status");
  const researchStatus = find("#mk-draft-research-status");
  const editorStatus = find("#mk-draft-editor-status");
  const ownResult = find("#mk-draft-own-result");
  const ownList = find("#mk-draft-own-fields");
  const analogs = find("#mk-draft-analogs");
  const key = "ozon-card-draft-v1";
  const fields = {
    title: "Название", article: "Артикул", category: "Категория", color: "Цвет",
    gender: "Пол", hashtags: "Хештеги", dimensions: "Габариты упаковки, Ш × В × Г", weight: "Вес с упаковкой", description: "Описание",
    attributes: "Характеристики и материалы", references: "Источники",
  };
  let ownValues = {}, ownAccepted, researchAccepted;
  let ownSeq = 0, researchSeq = 0, openSeq = 0;
  let ownBusy = false, researchBusy = false;
  const value = (form, name) => form.elements.namedItem(name).value.trim();

  try {
    const saved = JSON.parse(localStorage.getItem(key) || "{}");
    for (const name of Object.keys(fields)) {
      if (typeof saved?.[name] === "string") editor.elements.namedItem(name).value = saved[name];
    }
  } catch { editorStatus.textContent = "Сохранённый черновик не удалось прочитать."; }
  function save() {
    try {
      localStorage.setItem(key, JSON.stringify(Object.fromEntries(
        Object.keys(fields).map(name => [name, editor.elements.namedItem(name).value]),
      )));
      editorStatus.textContent = "Черновик сохранён на этом устройстве.";
    } catch { editorStatus.textContent = "Не удалось сохранить черновик. Скопируйте его перед закрытием."; }
  }

  function appendReference(text, replaceURL = "") {
    const input = editor.elements.namedItem("references");
    const lines = input.value.trimEnd().split("\n");
    if (lines.includes(text)) return true;
    const existing = replaceURL ? lines.findIndex(line => line.startsWith("Аналог MPStats — ") && line.endsWith(replaceURL)) : -1;
    if (existing >= 0) lines[existing] = text;
    else lines.push(text);
    const next = lines.filter(Boolean).join("\n");
    if (next.length > input.maxLength) {
      editorStatus.textContent = "В примечаниях нет места. Сократите список источников и повторите.";
      return false;
    }
    input.value = next;
    return true;
  }

  function referenceSKU(input) {
    if (/^\d{1,18}$/.test(input)) return input;
    try {
      const url = new URL(input);
      if (url.protocol === "https:" && ["ozon.ru", "www.ozon.ru"].includes(url.hostname)) {
        return /^\/product\/(?:[^/]+-)?(\d{1,18})\/?$/.exec(url.pathname)?.[1] || "";
      }
    } catch { /* The field also accepts a bare SKU. */ }
    return "";
  }

  editor.addEventListener("input", save);
  editor.addEventListener("submit", async (event) => {
    event.preventDefault();
    const text = Object.entries(fields).flatMap(([name, label]) => {
      const content = value(editor, name);
      return content ? [`${label}: ${content}`] : [];
    }).join("\n\n");
    if (!text) { editorStatus.textContent = "Добавьте хотя бы одно поле черновика."; return; }
    try {
      if (window.runtime?.ClipboardSetText) {
        if (!await window.runtime.ClipboardSetText(text)) throw new Error("clipboard");
      } else await navigator.clipboard.writeText(text);
      editorStatus.textContent = "Черновик скопирован.";
    } catch { editorStatus.textContent = "Буфер недоступен. Скопируйте нужные поля вручную."; }
  });

  function showOwn(snapshot) {
    ownValues = snapshot?.values || {};
    ownList.replaceChildren(...Object.entries(ownValues).map(([name, text]) => {
      const li = document.createElement("li"), label = document.createElement("label"), check = document.createElement("input");
      check.type = "checkbox";
      check.name = name;
      check.checked = true;
      label.append(check, `${fields[name]} — ${text.slice(0, 180)}${text.length > 180 ? "…" : ""}`);
      li.append(label);
      return li;
    }));
    ownResult.hidden = !Object.keys(ownValues).length;
  }

  function resetOwn() {
    ownSeq++;
    ownBusy = false;
    ownValues = {};
    ownResult.hidden = true;
    ownStatus.textContent = "";
    own.querySelector('[type="submit"]').disabled = !value(own, "cabinet");
  }
  own.addEventListener("input", (event) => {
    if (["cabinet", "kind", "identifier"].includes(event.target.name)) resetOwn();
  });
  own.addEventListener("submit", async (event) => {
    event.preventDefault();
    const app = native();
    if (!app?.MarketsDraftOwn) return;
    const seq = ++ownSeq;
    const cabinet = value(own, "cabinet"), kind = value(own, "kind"), identifier = value(own, "identifier");
    const request = JSON.stringify([cabinet, kind, identifier]);
    const previous = ownAccepted?.request === request ? ownAccepted : null;
    showOwn(previous);
    if (kind === "sku" && !/^\d{1,18}$/.test(identifier)) {
      ownStatus.textContent = "SKU Ozon состоит из цифр. Для кода продавца выберите «Артикулу продавца».";
      return;
    }
    const button = own.querySelector('[type="submit"]');
    ownBusy = button.disabled = true;
    ownStatus.textContent = "Читаю карточку из выбранного кабинета Ozon…";
    try {
      const result = await app.MarketsDraftOwn(cabinet, kind, identifier);
      if (seq !== ownSeq) return;
      // The existing article identifies the source. It must not become the
      // article of a different product by default.
      const fresh = Object.fromEntries(["title", "description", "color", "gender", "hashtags", "dimensions", "weight"].flatMap(name =>
        typeof result?.[name] === "string" && result[name].trim() ? [[name, result[name].trim()]] : [],
      ));
      const values = { ...previous?.values, ...fresh };
      const carried = Object.keys(values).some(name => !Object.hasOwn(fresh, name));
      ownAccepted = {
        request, values,
        source: `Ozon Seller, ${own.elements.cabinet.selectedOptions[0].textContent}, ${result.article || identifier}`,
      };
      showOwn(ownAccepted);
      ownStatus.textContent = Object.keys(values).length
        ? `Источник — ${ownAccepted.source}.${carried ? " Часть полей не пришла, показаны их предыдущие значения." : ""}`
        : "Карточка найдена, доступные поля оказались пустыми.";
    } catch (error) {
      if (seq !== ownSeq) return;
      const reason = error instanceof Error ? error.message : String(error);
      ownStatus.textContent = `${reason}${previous ? " Показаны ранее загруженные поля." : ""}`;
    } finally { if (seq === ownSeq) ownBusy = button.disabled = false; }
  });
  find("#mk-draft-apply").addEventListener("click", () => {
    const checks = [...ownList.querySelectorAll("input:checked")].filter(check => !value(editor, check.name));
    if (!checks.length) { editorStatus.textContent = "Выберите поля, которые ещё пусты в черновике."; return; }
    if (!appendReference(ownAccepted.source)) return;
    for (const check of checks) {
      const input = editor.elements.namedItem(check.name);
      input.value = ownValues[check.name].slice(0, input.maxLength);
    }
    save();
  });

  function showResearch(rows, niche = "") {
    analogs.replaceChildren();
    for (const item of rows) {
      if (!/^\d{1,18}$/.test(item.sku)) continue;
      const li = document.createElement("li"), link = document.createElement("a"), facts = document.createElement("small"), keep = document.createElement("button");
      link.href = `https://www.ozon.ru/product/${item.sku}/`;
      link.textContent = item.title || `Ozon SKU ${item.sku}`;
      const info = [
        ["Бренд", item.brand], ["Продавец", item.seller], ["Ниша MPStats", niche],
        ["Цена", item.price > 0 ? `${item.price.toLocaleString("ru-RU")} ₽` : ""],
        ["Фото", Number.isInteger(item.photos) ? String(item.photos) : ""],
      ].filter(([, detail]) => detail);
      facts.textContent = info.map(([label, detail]) => `${label}: ${detail}`).join(" · ");
      keep.type = "button";
      keep.className = "btn";
      keep.textContent = "Добавить данные аналога в черновик";
      keep.addEventListener("click", () => {
        const details = [link.textContent, `SKU: ${item.sku}`, facts.textContent].filter(Boolean)
          .join(" · ").replace(/[\r\n]+/g, " ");
        if (appendReference(`Аналог MPStats — ${details} · ${link.href}`, link.href)) save();
      });
      li.append(link, facts, keep);
      analogs.append(li);
    }
  }

  const nichePicker = research.elements.nicheChoice;
  const nicheInput = research.elements.niche;
  let nichePaths = [];
  function renderNiches() {
    const query = nicheInput.value.trim().toLocaleLowerCase("ru");
    const words = query.split(/\s+/).filter(Boolean);
    const matches = nichePaths.filter(path => words.every(word => path.toLocaleLowerCase("ru").includes(word)));
    nichePicker.replaceChildren(new Option(matches.length ? "Выберите нишу MPStats" : "Нет подходящих ниш", ""),
      ...matches.slice(0, 200).map(path => new Option(path, path)));
    nichePicker.disabled = !matches.length;
    if (matches.includes(nicheInput.value)) nichePicker.value = nicheInput.value;
  }
  nichePicker.addEventListener("change", () => {
    if (!nichePicker.value) return;
    nicheInput.value = nichePicker.value;
    nicheInput.dispatchEvent(new Event("input", { bubbles: true }));
  });
  research.addEventListener("input", (event) => {
    if (event.target === nichePicker) return;
    if (event.target === nicheInput) renderNiches();
    researchSeq++;
    researchBusy = false;
    research.querySelector('[type="submit"]').disabled = false;
    analogs.replaceChildren();
    researchStatus.textContent = "";
  });
  research.addEventListener("submit", async (event) => {
    event.preventDefault();
    const app = native();
    if (!app?.MarketsDraftResearch) return;
    const reference = value(research, "reference"), sku = reference ? referenceSKU(reference) : "";
    const niche = value(research, "niche"), query = value(research, "query");
    if (reference && !sku) { researchStatus.textContent = "Укажите SKU или полную ссылку на товар ozon.ru."; return; }
    if (!sku && !niche) { researchStatus.textContent = "Введите SKU аналога или путь ниши MPStats."; return; }
    const seq = ++researchSeq, button = research.querySelector('[type="submit"]');
    researchBusy = button.disabled = true;
    const request = JSON.stringify([sku, niche, query]);
    const previous = researchAccepted?.request === request ? researchAccepted : null;
    showResearch(previous?.rows || [], previous?.niche);
    researchStatus.textContent = "Читаю данные MPStats…";
    try {
      const result = await app.MarketsDraftResearch(sku, niche, query);
      if (seq !== researchSeq) return;
      const fresh = Array.isArray(result?.items) ? result.items : [];
      const combined = new Map(fresh.map(item => [item.sku, item]));
      if (result.note) {
        for (const item of previous?.rows || []) {
          if (!combined.has(item.sku)) combined.set(item.sku, item);
        }
      }
      const rows = [...combined.values()].slice(0, 12);
      researchAccepted = { request, rows, niche: result.niche || previous?.niche || "" };
      showResearch(rows, researchAccepted.niche);
      researchStatus.textContent = rows.length
        ? `Ниша: ${result.niche || "не указана"}. Показано ${rows.length}.${result.note ? " " + result.note : ""}${rows.length > fresh.length ? " Часть прежних результатов сохранена." : ""}`
        : "В выборке товаров ниши совпадений нет. Попробуйте убрать часть слов.";
    } catch (error) {
      if (seq !== researchSeq) return;
      const reason = error instanceof Error ? error.message : String(error);
      researchStatus.textContent = `${reason}${previous?.rows.length ? " Показаны ранее найденные аналоги." : ""}`;
    } finally { if (seq === researchSeq) researchBusy = button.disabled = false; }
  });
  analogs.addEventListener("click", (event) => {
    const link = event.target.closest("a");
    if (link && typeof window.runtime?.BrowserOpenURL === "function") {
      event.preventDefault();
      window.runtime.BrowserOpenURL(link.href);
    }
  });

  return {
    async open() {
      const seq = ++openSeq;
      const app = native();
      const nicheNote = find("#mk-draft-niches-note");
      void loadNiches(true).then(() => {
        if (seq !== openSeq) return;
        nichePaths = [...document.querySelector("#mk-mps-cats").options].map(option => option.value);
        renderNiches();
        nicheNote.hidden = true;
      }, () => {
        if (seq !== openSeq) return;
        nicheNote.textContent = "Список ниш сейчас недоступен. Можно указать путь вручную или искать по SKU аналога.";
        nicheNote.hidden = false;
      });
      const rows = app?.Connections ? await cabinets() : [];
      if (seq !== openSeq) return;
      const select = own.elements.cabinet, selected = select.value;
      select.replaceChildren(...rows.map(row => new Option(row.name, row.id)));
      if (rows.some(row => row.id === selected)) select.value = selected;
      if (select.value !== selected) resetOwn();
      own.querySelector('[type="submit"]').disabled = ownBusy || !rows.length || !app?.MarketsDraftOwn;
      research.querySelector('[type="submit"]').disabled = researchBusy || !app?.MarketsDraftResearch;
      if (!rows.length) ownStatus.textContent = "Подключите кабинет Ozon Seller в «Подключениях».";
    },
  };
}
