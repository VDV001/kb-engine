/* global window, localStorage, ozonCardSKU, ozonCardURL, ozonAnalogFileURL, ozonAnalogFileLimit */
const draftAnalogPrefix = "Аналог MPStats — ";
const draftOzonAnalogPrefix = "Аналог Ozon — ";

function draftSKU(raw) {
  return typeof raw === "string" && /^\d{1,18}$/.test(raw) ? raw.replace(/^0+/, "") : "";
}

function draftAnalogFacts(analog) {
  return [
    ["Бренд", analog.brand], ["Продавец", analog.seller], ["Ниша MPStats", analog.niche],
    ["Цена", analog.price > 0 ? `${analog.price.toLocaleString("ru-RU")} ₽` : ""],
    ["Фото", Number.isInteger(analog.photos) && analog.photos > 0 ? String(analog.photos) : ""],
  ].filter(([, value]) => value).map(([label, value]) => `${label}: ${value}`).join(" · ");
}

function draftAnalogData(item, niche, previous = {}) {
  const clean = value => typeof value === "string" ? value.replace(/[\r\n]+/g, " ").trim() : "";
  const sku = draftSKU(item.sku);
  if (!sku) return null;
  const note = clean(item.note) || previous.note || "";
  return {
    ...(item.source === "ozon" ? { source: "ozon" } : {}),
    ...(note ? { note } : {}),
    sku, title: clean(item.title) || previous.title || `Ozon SKU ${sku}`,
    brand: clean(item.brand) || previous.brand || "",
    seller: clean(item.seller) || previous.seller || "",
    niche: clean(niche) || previous.niche || "",
    price: Number.isFinite(item.price) && item.price > 0 ? item.price : previous.price,
    photos: Number.isInteger(item.photos) && item.photos > 0 ? item.photos : previous.photos,
  };
}

function draftSourceLine(entry) {
  if (!entry.analog) return entry.text;
  const analog = entry.analog;
  const prefix = analog.source === "ozon" ? draftOzonAnalogPrefix : draftAnalogPrefix;
  const title = analog.source === "ozon" ? "" : analog.title;
  return prefix + [title, `SKU: ${analog.sku}`, draftAnalogFacts(analog), analog.note, ozonCardURL(analog.sku)]
    .filter(Boolean).join(" · ");
}

function draftFormatSources(entries) {
  return entries.map(draftSourceLine).join("\n");
}

function draftEditSources(text, previous = []) {
  if (!text) return [];
  const byLine = new Map(previous.filter(entry => entry.analog).map(entry => [draftSourceLine(entry), entry]));
  return text.split("\n").map(line => {
    const entry = byLine.get(line);
    byLine.delete(line);
    return entry || { text: line };
  });
}

function draftReadSources(saved) {
  if (!Array.isArray(saved?.sources)) {
    return draftEditSources(typeof saved?.references === "string" ? saved.references : "");
  }
  return saved.sources.flatMap(entry => {
    if (typeof entry?.text === "string") return [{ text: entry.text }];
    const analog = entry?.analog && draftAnalogData(entry.analog, entry.analog.niche);
    return analog ? [{ analog }] : [];
  });
}

function draftTextSKUs(text = "") {
  const separated = text.replace(/([,;])(?=https:\/\/)/giu, "$1 ");
  return (separated.match(/https:\/\/[^\s·<>"']+/giu) || [])
    .map(link => ozonCardSKU(link.replace(/[),.;\]]+$/u, "")))
    .filter(Boolean);
}

function draftLegacyAnalog({ text }) {
  const prefix = [draftAnalogPrefix, draftOzonAnalogPrefix].find(value => text?.startsWith(value));
  if (!prefix) return null;
  const links = [...text.matchAll(/https:\/\/www\.ozon\.ru\/product\/(\d{1,18})\/(?=\s|$)/g)];
  const last = links.at(-1);
  const link = last && !text.slice(last.index + last[0].length).trim() ? last : links[0];
  const sku = draftSKU(link?.[1]);
  if (!sku || draftTextSKUs(text).some(other => other !== sku)) return null;
  const note = (text.slice(prefix.length, link.index) + text.slice(link.index + link[0].length))
    .split("·").map(part => part.trim()).filter(part => part && part !== `SKU: ${link[1]}`).join(" · ");
  return { sku, source: "ozon", title: `Ozon SKU ${sku}`, note };
}

function draftUpsertAnalog(entries, item, niche) {
  const sku = draftSKU(item.sku);
  if (!sku) return entries;
  // A link-only import adds no facts. Never rewrite a manually entered line.
  if (item.source === "ozon" &&
      entries.some(entry => entry.analog?.sku === sku || draftTextSKUs(entry.text).includes(sku))) return entries;
  const saved = entries.map(entry => entry.analog ?? draftLegacyAnalog(entry));
  const index = saved.findIndex(analog => analog?.sku === sku);
  const previous = entries.find(entry => entry.analog?.sku === sku)?.analog;
  const notes = new Set(saved.filter(analog => analog?.sku === sku && analog.note).map(analog => analog.note));
  const entry = { analog: draftAnalogData(item, niche, { ...previous, note: [...notes].join(" · ") }) };
  if (index >= 0) return entries.flatMap((current, i) => i === index ? [entry] : saved[i]?.sku === sku ? [] : [current]);
  let end = entries.length;
  while (end && entries[end - 1].text === "") end--;
  return [...entries.slice(0, end), entry];
}

function initMarketDraft(root, native, cabinets, loadNiches, onImported) {
  const find = (selector) => root.querySelector(selector);
  const own = find("#mk-draft-own");
  const research = find("#mk-draft-research");
  const editor = find("#mk-draft-editor");
  const ownStatus = find("#mk-draft-own-status");
  const researchStatus = find("#mk-draft-research-status");
  const editorStatus = find("#mk-draft-editor-status");
  const ownApply = find("#mk-draft-apply");
  const ownResult = find("#mk-draft-own-result");
  const ownList = find("#mk-draft-own-fields");
  const analogs = find("#mk-draft-analogs");
  const key = "ozon-card-draft-v1";
  const fields = {
    title: "Название", article: "Артикул", category: "Категория", color: "Цвет",
    gender: "Пол", hashtags: "Хештеги", dimensions: "Габариты упаковки, Ш × В × Г", weight: "Вес с упаковкой", description: "Описание",
    attributes: "Характеристики и материалы", references: "Источники",
  };
  const references = editor.elements.namedItem("references");
  const savedAnalogs = find("#mk-draft-saved-analogs");
  const savedAnalogsList = savedAnalogs.querySelector("ul");
  const savedFields = Object.keys(fields).filter(name => name !== "references");
  let sources = [];
  let ownValues = {}, ownAccepted, researchAccepted;
  let ownSeq = 0, researchSeq = 0, openSeq = 0;
  let ownBusy = false, researchBusy = false;
  const value = (form, name) => form.elements.namedItem(name).value.trim();

  try {
    const saved = JSON.parse(localStorage.getItem(key) || "{}");
    for (const name of savedFields) {
      if (typeof saved?.[name] === "string") editor.elements.namedItem(name).value = saved[name];
    }
    sources = draftReadSources(saved);
    references.value = draftFormatSources(sources);
    showSavedAnalogs();
  } catch { editorStatus.textContent = "Сохранённый черновик не удалось прочитать."; }
  function fillDraft(entries, next, { status, source, keepSource = false, hint = "" }) {
    const updates = {}, skipped = [];
    for (const [name, text] of entries) {
      const field = editor.elements.namedItem(name);
      let reason = "";
      if (field.value.trim()) reason = "уже заполнено";
      else if (!text) reason = "нет данных";
      else if (field.maxLength >= 0 && text.length > field.maxLength) reason = `лимит ${field.maxLength} символов`;
      if (reason) skipped.push(fields[name] + " — " + reason + ".");
      else updates[name] = text;
    }
    const names = Object.keys(updates);
    if (!names.length && !keepSource) {
      status.textContent = skipped.join(" ") || "Выберите поля, которые ещё пусты в черновике.";
      return false;
    }
    if (!applySources(next, status, updates)) return false;
    for (const name of names) editor.elements.namedItem(name).value = updates[name];
    const origin = find("#mk-draft-origin");
    origin.hidden = false;
    const labels = names.map(name => fields[name]).join("», «");
    origin.textContent = [
      source + ".",
      names.length ? (names.length === 1 ? "Перенесено поле" : "Перенесены поля") + " «" + labels + "»." : "",
      ...skipped, hint,
    ].filter(Boolean).join(" ");
    return true;
  }

  function fillFromAnalog(analog, next) {
    const title = analog.title === `Ozon SKU ${analog.sku}` ? "" : analog.title;
    if (fillDraft([["title", title], ["category", analog.niche]], next, {
      status: researchStatus, source: `Аналог MPStats · SKU ${analog.sku}`, keepSource: true,
      hint: "Сверьте название и категорию. Артикул, описание, материалы, вес и размеры заполните для своего товара.",
    })) {
      researchStatus.textContent = editorStatus.textContent = "Данные аналога сохранены в черновике.";
    }
  }

  function showSavedAnalogs() {
    const unique = new Map();
    for (const entry of sources) {
      const analog = entry.analog ?? draftLegacyAnalog(entry);
      const fromSource = analog ? [analog] : draftTextSKUs(entry.text).map(sku => ({
        sku, source: "ozon", title: `Ozon SKU ${sku}`,
      }));
      for (const item of fromSource) {
        if (entry.analog || !unique.has(item.sku)) unique.set(item.sku, item);
      }
    }
    const rows = [...unique.values()].map(analog => {
      const doc = root.ownerDocument, item = doc.createElement("li"), link = doc.createElement("button");
      link.type = "button";
      link.className = "lnk";
      link.dataset.openUrl = ozonCardURL(analog.sku);
      link.textContent = analog.title;
      const facts = draftAnalogFacts(analog);
      item.dataset.draftAnalogSku = analog.sku;
      const detail = analog.source === "ozon" ? "Сохранена ссылка." : facts ? "MPStats · " + facts : "Данные из MPStats.";
      item.append(link, ` · SKU: ${analog.sku} · ${detail}`);
      if (analog.note) item.append(` · ${analog.note}`);
      if (analog.source !== "ozon" && (analog.niche || analog.title !== `Ozon SKU ${analog.sku}`)) {
        const fill = doc.createElement("button");
        fill.type = "button";
        fill.className = "btn";
        fill.textContent = "Заполнить пустые поля";
        fill.dataset.tip = "Взять из аналога";
        fill.dataset.tipB = "Переносим только название и категорию. Ваши правки останутся на месте.";
        fill.addEventListener("click", () => fillFromAnalog(analog, sources));
        item.append(fill);
      }
      if (analog.source === "ozon") {
        const lookup = doc.createElement("button");
        lookup.type = "button";
        lookup.className = "btn";
        lookup.dataset.draftAnalogLookup = "";
        lookup.textContent = "Найти данные в MPStats";
        lookup.addEventListener("click", () => lookupSavedAnalog(analog.sku));
        item.append(lookup);
      }
      return item;
    });
    savedAnalogsList.replaceChildren(...rows);
    savedAnalogs.hidden = !rows.length;
  }
  function save(next = sources, updates = {}) {
    try {
      const values = Object.fromEntries(savedFields.map(name => [name, editor.elements.namedItem(name).value]));
      // Keep the text projection readable by builds released before structured sources.
      localStorage.setItem(key, JSON.stringify({ ...values, ...updates, references: draftFormatSources(next), sources: next }));
      editorStatus.textContent = "Черновик сохранён на этом устройстве.";
      return true;
    } catch {
      editorStatus.textContent = "Не удалось сохранить черновик. Скопируйте его перед закрытием.";
      return false;
    }
  }

  function applySources(next, status, updates) {
    const text = draftFormatSources(next);
    if (text.length > references.maxLength) {
      status.textContent = "В примечаниях нет места. Сократите список источников и повторите.";
      return false;
    }
    if (!save(next, updates)) {
      status.textContent = editorStatus.textContent;
      return false;
    }
    sources = next;
    references.value = text;
    showSavedAnalogs();
    return true;
  }

  function referenceSKU(input) {
    return /^\d{1,18}$/.test(input) ? input : ozonCardSKU(input);
  }

  const importFile = find("#mk-draft-import-file");
  const importStatus = find("#mk-draft-import-status");
  const importPreview = root.ownerDocument.querySelector("#mk-draft-import-preview");
  const previewStatus = importPreview.querySelector("#mk-draft-import-preview-status");
  const confirmImport = importPreview.querySelector("#mk-draft-import-confirm");
  let importSeq = 0, pendingSKU = "";

  function closeImportPreview() {
    importSeq++;
    pendingSKU = "";
    if (importPreview.open) importPreview.close();
  }

  function previewAnalog(sku) {
    const normalized = draftSKU(sku);
    if (!normalized) return;
    importSeq++;
    pendingSKU = normalized;
    importStatus.textContent = "";
    previewStatus.textContent = `Ozon SKU ${pendingSKU} · ${ozonCardURL(pendingSKU)}`;
    confirmImport.disabled = false;
    if (!importPreview.open) importPreview.showModal();
  }

  importFile.addEventListener("change", async () => {
    closeImportPreview();
    const seq = importSeq, file = importFile.files[0];
    importFile.value = "";
    importStatus.textContent = "";
    if (!file) return;
    try {
      const url = file.size <= ozonAnalogFileLimit ? ozonAnalogFileURL(await file.text()) : "";
      if (seq !== importSeq) return;
      if (!url) {
        importStatus.textContent = "Выберите файл аналога, сохранённый расширением DVK.";
        return;
      }
      previewAnalog(ozonCardSKU(url));
    } catch {
      if (seq === importSeq) importStatus.textContent = "Не удалось прочитать файл аналога.";
    }
  });

  importPreview.addEventListener("cancel", event => {
    event.preventDefault();
    closeImportPreview();
  });
  importPreview.querySelector("#mk-draft-import-cancel").addEventListener("click", closeImportPreview);

  confirmImport.addEventListener("click", async () => {
    if (!importPreview.open || !pendingSKU) return;
    const sku = pendingSKU;
    const next = draftUpsertAnalog(sources, { sku, source: "ozon" });
    const added = next !== sources;
    if (added && !applySources(next, previewStatus)) return;
    closeImportPreview();
    const seq = importSeq;
    const isCurrent = () => seq === importSeq;
    if (await onImported?.(added, isCurrent) && isCurrent()) {
      const saved = savedAnalogsList.querySelector(`[data-draft-analog-sku="${sku}"]`);
      (saved?.querySelector("[data-draft-analog-lookup]") || saved?.querySelector(".lnk"))?.focus();
    }
  });

  editor.addEventListener("input", event => {
    if (event.target === references) {
      sources = draftEditSources(references.value, sources);
      showSavedAnalogs();
    }
    else if (!savedFields.includes(event.target.name)) return;
    save();
  });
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
    ownBusy = ownApply.disabled = false;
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
    ownBusy = ownApply.disabled = button.disabled = true;
    ownStatus.textContent = "Читаю карточку из выбранного кабинета Ozon…";
    try {
      const result = await app.MarketsDraftOwn(cabinet, kind, identifier);
      if (seq !== ownSeq) return;
      // The existing article identifies the source. It must not become the
      // article of a different product by default.
      const fresh = Object.fromEntries(["title", "description", "color", "gender", "hashtags", "dimensions", "weight"].flatMap(name =>
        typeof result?.[name] === "string" && result[name].trim() ? [[name, result[name].trim()]] : [],
      ));
      const returnedArticle = result.article?.trim();
      const article = returnedArticle || previous?.article || "";
      const changed = previous?.article && article !== previous.article;
      const values = changed ? fresh : { ...previous?.values, ...fresh };
      const carried = Object.keys(values).some(name => !Object.hasOwn(fresh, name));
      const sourceID = returnedArticle || (kind === "sku" ? `SKU ${identifier}` : identifier);
      ownAccepted = {
        request, article, values,
        source: `Ozon Seller, ${own.elements.cabinet.selectedOptions[0].textContent}, ${sourceID}`,
      };
      showOwn(ownAccepted);
      ownStatus.textContent = Object.keys(values).length
        ? `Источник — ${ownAccepted.source}.${carried ? " Часть полей не пришла, показаны их предыдущие значения." : ""}`
        : "Карточка найдена, доступные поля оказались пустыми.";
    } catch (error) {
      if (seq !== ownSeq) return;
      const reason = error instanceof Error ? error.message : String(error);
      ownStatus.textContent = `${reason}${previous ? " Показаны ранее загруженные поля." : ""}`;
    } finally { if (seq === ownSeq) ownBusy = ownApply.disabled = button.disabled = false; }
  });
  ownApply.addEventListener("click", () => {
    if (!ownAccepted || ownResult.hidden) return;
    const entries = [...ownList.querySelectorAll("input:checked")].map(check => [check.name, ownValues[check.name]]);
    const text = ownAccepted.source;
    const next = sources.some(entry => entry.text === text) ? sources : [...sources, { text }];
    if (fillDraft(entries, next, { status: ownStatus, source: text })) {
      ownStatus.textContent = find("#mk-draft-origin").textContent;
    }
  });

  function showResearch(rows) {
    analogs.replaceChildren();
    for (const { item, niche } of rows) {
      const analog = draftAnalogData(item, niche);
      if (!analog) continue;
      const li = document.createElement("li"), link = document.createElement("button"), facts = document.createElement("small"), keep = document.createElement("button");
      link.type = "button";
      link.className = "lnk";
      link.dataset.openUrl = ozonCardURL(analog.sku);
      link.dataset.tip = "Открыть на Ozon";
      link.dataset.tipB = "Страница товара на ozon.ru в браузере";
      const arrow = document.createElement("span");
      arrow.setAttribute("aria-hidden", "true");
      arrow.textContent = " ↗";
      link.append(analog.title, arrow);
      facts.textContent = draftAnalogFacts(analog);
      keep.type = "button";
      keep.className = "btn";
      keep.textContent = "Добавить данные аналога в черновик";
      keep.addEventListener("click", () => {
        fillFromAnalog(analog, draftUpsertAnalog(sources, item, niche));
      });
      li.append(link, facts, keep);
      analogs.append(li);
    }
  }

  const nichePicker = research.elements.nicheChoice;
  const nicheInput = research.elements.niche;
  const nicheSuggestions = find("#mk-draft-niche-paths");
  let nichePaths, nichesPending;
  function renderNiches() {
    if (!nichePaths) return;
    const query = nicheInput.value.trim().toLocaleLowerCase("ru");
    const words = query.split(/\s+/).filter(Boolean);
    const matches = nichePaths.filter(path => words.every(word => path.toLocaleLowerCase("ru").includes(word)));
    nichePicker.replaceChildren(new Option(matches.length ? "Выберите нишу MPStats" : "Нет подходящих ниш", ""),
      ...matches.slice(0, 200).map(path => new Option(path, path)));
    nichePicker.disabled = !matches.length;
    if (matches.includes(nicheInput.value)) nichePicker.value = nicheInput.value;
  }
  function loadDraftNiches() {
    if (nichePaths || nichesPending) return;
    const note = find("#mk-draft-niches-note");
    nichesPending = loadNiches().then(paths => {
      nichePaths = paths;
      nicheSuggestions.replaceChildren(...paths.map(path => new Option(path)));
      renderNiches();
      note.hidden = true;
    }, () => {
      note.textContent = "Список ниш сейчас недоступен. Можно указать путь вручную или искать по SKU аналога.";
      note.hidden = false;
    }).finally(() => { nichesPending = null; });
  }
  nicheInput.addEventListener("focus", loadDraftNiches);
  nichePicker.addEventListener("focus", loadDraftNiches);
  nichePicker.addEventListener("change", () => {
    if (!nichePicker.value) return;
    nicheInput.value = nichePicker.value;
    nicheInput.dispatchEvent(new Event("input", { bubbles: true }));
  });
  function resetResearch() {
    researchSeq++;
    researchBusy = false;
    research.querySelector('[type="submit"]').disabled = false;
    analogs.replaceChildren();
    researchStatus.textContent = "";
  }
  function lookupSavedAnalog(sku) {
    const reference = research.elements.reference;
    if (researchBusy && reference.value === sku && !nicheInput.value && !research.elements.query.value) return;
    reference.value = sku;
    nicheInput.value = research.elements.query.value = "";
    renderNiches();
    resetResearch();
    reference.focus();
    research.requestSubmit();
  }
  research.addEventListener("input", (event) => {
    if (event.target === nichePicker) return;
    if (event.target === nicheInput) renderNiches();
    resetResearch();
  });
  research.addEventListener("submit", async (event) => {
    event.preventDefault();
    const app = native();
    if (researchBusy) return;
    if (!app?.MarketsDraftResearch) {
      researchStatus.textContent = "Поиск MPStats доступен в окне приложения.";
      return;
    }
    const reference = value(research, "reference"), sku = reference ? referenceSKU(reference) : "";
    const niche = value(research, "niche"), query = value(research, "query");
    if (reference && !sku) { researchStatus.textContent = "Укажите SKU или полную ссылку на товар ozon.ru."; return; }
    if (!sku && !niche) { researchStatus.textContent = "Введите SKU аналога или путь ниши MPStats."; return; }
    const seq = ++researchSeq, button = research.querySelector('[type="submit"]');
    researchBusy = button.disabled = true;
    const request = JSON.stringify([sku, niche, query]);
    const previous = researchAccepted?.request === request ? researchAccepted : null;
    showResearch(previous?.rows || []);
    researchStatus.textContent = "Читаю данные MPStats…";
    const slow = setTimeout(() => {
      if (seq === researchSeq) researchStatus.textContent = "Продолжается ожидание ответа MPStats. Повторно запускать поиск не нужно.";
    }, 10000);
    try {
      const result = await app.MarketsDraftResearch(sku, niche, query);
      if (seq !== researchSeq) return;
      const currentNiche = result.niche || "";
      const fresh = (Array.isArray(result.items) ? result.items : []).filter(item => {
        const analog = draftAnalogData(item, currentNiche);
        return analog && (analog.title !== `Ozon SKU ${analog.sku}` || draftAnalogFacts(analog));
      });
      const combined = new Map(fresh.map(item => [item.sku, { item, niche: currentNiche }]));
      if (result.note) {
        for (const row of previous?.rows || []) {
          if (!combined.has(row.item.sku) && (!currentNiche || row.niche === currentNiche)) {
            combined.set(row.item.sku, row);
          }
        }
      }
      const rows = [...combined.values()].slice(0, 12);
      researchAccepted = { request, rows };
      showResearch(rows);
      researchStatus.textContent = rows.length
        ? `Ниша: ${result.niche || "не указана"}. Показано ${rows.length}.${result.note ? " " + result.note : ""}${rows.length > fresh.length ? " Часть прежних результатов сохранена." : ""}`
        : (sku ? `MPStats не вернул сведения по SKU ${sku}.` : "В выборке товаров ниши совпадений нет. Попробуйте убрать часть слов.")
          + (result.note ? " " + result.note : "");
    } catch (error) {
      if (seq !== researchSeq) return;
      const reason = error instanceof Error ? error.message : String(error);
      researchStatus.textContent = `${reason}${previous?.rows.length ? " Показаны ранее найденные аналоги." : ""}`;
    } finally {
      clearTimeout(slow);
      if (seq === researchSeq) researchBusy = button.disabled = false;
    }
  });

  return {
    previewAnalog,
    async open({ deferNiches = false } = {}) {
      const seq = ++openSeq;
      const app = native();
      if (!deferNiches) loadDraftNiches();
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

// Subscribe before checking the cold-start inbox. Serial reads keep an older
// bridge response from replacing a newer preview.
function watchOzonHandoff(app, runtime, preview, openSummary, nextSummary, attentionOpen) {
  const modern = typeof app?.TakeOzonHandoff === "function";
  if ((!modern && !app?.TakeOzonAnalogPreview) || !runtime) return;
  let reading = Promise.resolve();
  let phoneQueueStarted = false;
  // ponytail: waiting links live for the WebView session. Restoring this queue
  // after a restart would require acknowledgement and persistence in DVK.
  const waiting = [];
  const logError = error => console.error("Не удалось открыть ссылку Ozon", error);
  async function showNextSummary() {
    if (!waiting.length) return;
    nextSummary.hidden = true;
    try {
      phoneQueueStarted = true;
      // A newer manual action can supersede this open. Keep the summary
      // available for a later click on the next-summary button.
      if (await openSummary(waiting[0]) !== false) waiting.shift();
    } finally {
      nextSummary.hidden = !waiting.length;
    }
  }
  nextSummary?.addEventListener("click", () => {
    reading = reading.then(showNextSummary).catch(logError);
  });
  function receive() {
    reading = reading.then(async () => {
      const link = modern ? await app.TakeOzonHandoff() : { sku: await app.TakeOzonAnalogPreview() };
      if (link?.summaryId && link.phone && nextSummary) {
        waiting.push(link.summaryId);
        if (!phoneQueueStarted || !attentionOpen()) await showNextSummary();
        else nextSummary.hidden = false;
      } else if (link?.summaryId) await openSummary(link.summaryId);
      else if (link?.sku) preview(link.sku);
    }).catch(logError);
  }
  runtime.EventsOn(modern ? "ozon:handoff" : "ozon-analog:preview", receive);
  receive();
}
