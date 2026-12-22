// The image workspace has its own inputs. Text chat history is never serialized here.
function chatImageStore() {
  let opening;
  function database() {
    if (!opening) opening = new Promise((resolve, reject) => {
      const request = indexedDB.open("dvk-chat-images", 1);
      request.onupgradeneeded = () => {
        request.result.createObjectStore("results", { autoIncrement: true });
        request.result.createObjectStore("draft");
      };
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
      request.onblocked = () => reject(new Error("blocked"));
    });
    return opening;
  }
  async function run(name, mode, action) {
    const db = await database();
    return new Promise((resolve, reject) => {
      const tx = db.transaction(name, mode);
      const request = action(tx.objectStore(name));
      tx.oncomplete = () => resolve(request.result);
      tx.onabort = () => reject(tx.error);
    });
  }
  return {
    add: result => run("results", "readwrite", store => store.add(result)),
    keys: () => run("results", "readonly", store => store.getAllKeys()),
    get: id => run("results", "readonly", store => store.get(id)),
    reference: () => run("draft", "readonly", store => store.get("sample")),
    setReference: data => run("draft", "readwrite", store => store.put(data, "sample")),
  };
}

function initChatImages({ native, toast, textHost, openSettings, settingsOpen, closePopups, canSwitch, restoreText, preview, exportFrame }) {
  const el = id => document.getElementById(id);
  const textMode = el("chat-text-mode"), imageMode = el("chat-image-mode"), provider = el("chat-provider");
  const form = el("ci-form"), prompt = el("ci-prompt"), model = el("ci-model"), size = el("ci-size");
  const resolution = el("ci-resolution");
  const send = el("ci-send"), gallery = el("ci-gallery"), list = el("ci-list"), error = el("ci-error");
  const sample = el("ci-reference"), file = el("ci-file"), more = el("ci-more");
  // ponytail: a single local gallery for this desktop profile. Per-conversation
  // galleries require linking the anonymous draft to its first saved chat ID.
  const store = chatImageStore();
  const enabled = !!native()?.ChatImageOffer;
  el("chat-modes").hidden = el("chat-create-image").hidden = !enabled;
  let offer, busy = false, reading = false, reference = "", opened = false, version = 0;
  let missing = false, sampleState;
  let formatWrites = Promise.resolve();
  let formats = {}, savedSize = "", ids = [], referenceVersion = 0;
  const active = () => !form.hidden;
  const notice = message => {
    error.querySelector("span").textContent = message;
    error.hidden = false;
  };
  function mergeFormats() {
    try {
      const other = JSON.parse(localStorage.getItem("dvk.image.draft.v1") || "{}")?.formats;
      for (const [key, value] of Object.entries(other || {})) {
        if (key.startsWith("[") && Number.isSafeInteger(value?.updated) && value.updated > (formats[key]?.updated || 0)) formats[key] = value;
      }
    } catch { /* One damaged local entry must not block new input. */ }
  }
  const remember = () => {
    mergeFormats();
    try { localStorage.setItem("dvk.image.draft.v1", JSON.stringify({ prompt: prompt.value, size: savedSize, formats, sampleState })); }
    catch { notice("Описание не сохранилось на устройстве."); }
  };
  function controls() {
    send.disabled = busy || reading || missing || !offer?.ticket || !prompt.value.trim();
    send.textContent = busy ? "Создаю…" : "Создать";
    for (const item of [prompt, size, resolution, el("ci-pick"), el("ci-remove"), model]) item.disabled = busy || reading;
    provider.disabled = active() && busy;
    list.querySelectorAll("[data-ci-edit]").forEach(b => { b.disabled = busy || reading; });
    el("ci-note").textContent = missing ? "Образец недоступен. Выберите его заново или уберите." : busy ? "Запрос отправлен. Автоматических повторов нет." :
      "Платный запрос. Провайдер получит только описание" + (reference ? " и выбранный образец." : ".");
  }
  function setSample(data, persist = true, unavailable = false) {
    if (missing && !unavailable) error.hidden = true;
    missing = unavailable;
    reference = data || "";
    sample.hidden = !reference && !missing;
    const img = sample.querySelector("img");
    img.hidden = !reference;
    if (reference) img.src = reference;
    else img.removeAttribute("src");
    if (persist) {
      const seq = ++referenceVersion;
      // Never restore the previous raster while its replacement is still pending.
      sampleState = missing || reference ? "missing" : "none";
      remember();
      store.setReference(reference).then(() => {
        if (seq !== referenceVersion || !reference) return;
        sampleState = "ready";
        remember();
      }).catch(() => {
        if (seq === referenceVersion && reference) notice("Образец не сохранился. После перезапуска выберите его заново.");
      });
    }
    controls();
  }
  function sampleError() {
    setSample("", true, true);
    notice("Образец не загружен. Выберите PNG, JPEG или WebP до 16 МБ либо уберите образец.");
  }
  async function prepareSample(data) {
    if (!data || !/^data:image\/(png|jpeg|webp);base64,/.test(data)) throw new Error("format");
    const img = new Image();
    img.src = data;
    await img.decode();
    if (img.naturalWidth * img.naturalHeight > 24000000) throw new Error("size");
    if (!data.startsWith("data:image/webp;")) return data;
    const canvas = document.createElement("canvas");
    canvas.width = img.naturalWidth;
    canvas.height = img.naturalHeight;
    canvas.getContext("2d").drawImage(img, 0, 0);
    return canvas.toDataURL("image/png");
  }
  async function replaceSample(read) {
    reading = true;
    referenceVersion++; // Invalidate outstanding writes before reading the next file.
    controls();
    sampleState = "missing";
    remember();
    try {
      const data = await prepareSample(await read());
      if (data.length > 32 * 1024 * 1024) throw new Error("size");
      setSample(data);
    } catch { sampleError(); }
    finally { reading = false; controls(); if (active()) prompt.focus(); }
  }
  function card(result, first = false) {
    const figure = el("ci-card").content.firstElementChild.cloneNode(true);
    const img = figure.querySelector("img"), format = figure.querySelector("select"), slider = figure.querySelector("input");
    const save = figure.querySelector("[data-ci-save]"), edit = figure.querySelector("[data-ci-edit]");
    figure.querySelector("figcaption").textContent = result.prompt;
    const meta = figure.querySelector(".ci-meta"), dimensions = figure.querySelector(".ci-dimensions");
    figure.querySelector(".ci-cost").textContent = result.cost != null && result.cost !== "" ? "$" + result.cost : "Цена неизвестна";
    const created = new Date(result.created);
    for (const [title, value] of [
      ["Модель", result.model], ["Подключение", result.connection], ["Шлюз", result.provider],
      ["Создано", Number.isNaN(created.getTime()) ? "" : created.toLocaleString("ru-RU")],
    ]) {
      if (!value) continue;
      const term = document.createElement("dt"), detail = document.createElement("dd");
      term.textContent = title;
      detail.textContent = value;
      meta.append(term, detail);
    }
    const update = () => {
      preview(figure);
      const { naturalWidth: w, naturalHeight: h } = img;
      const exact = w * 4 === h * 3;
      format.hidden = !w || !h || exact;
      dimensions.textContent = w && h ? w + " × " + h + " px" + (exact ? " · 3:4" : "") : "";
      img.nextElementSibling.hidden = !!w && !!h && format.value === "original";
    };
    img.addEventListener("load", update);
    img.addEventListener("error", () => {
      img.nextElementSibling.hidden = false;
      img.nextElementSibling.textContent = "Не удалось открыть сохранённое изображение.";
      edit.hidden = true;
    });
    format.addEventListener("change", update);
    slider.addEventListener("input", update);
    edit.addEventListener("click", () => {
      if (busy || reading) return;
      void replaceSample(() => result.data);
    });
    save.addEventListener("click", async () => {
      if (save.disabled) return;
      save.disabled = true;
      try {
        const data = format.value === "original" ? result.data :
          await exportFrame(img, result.data, format.value === "crop", slider.valueAsNumber);
        if (await native().SaveChatImage(data)) toast("Изображение сохранено", "");
      } catch { notice("Не удалось сохранить изображение. Проверьте место на диске."); }
      finally { save.disabled = false; }
    });
    img.src = result.data;
    edit.disabled = busy || reading;
    el("ci-empty").hidden = true;
    if (first) { list.prepend(figure); gallery.scrollTop = 0; }
    else list.append(figure);
  }
  async function showOlder() {
    more.disabled = true;
    try {
      for (const id of ids.splice(0, 4)) {
        const result = await store.get(id);
        if (result?.data) card(result);
      }
    } catch { notice("Не удалось открыть часть истории изображений."); }
    finally { more.disabled = false; more.hidden = !ids.length; }
  }
  async function restore() {
    try {
      const draft = JSON.parse(localStorage.getItem("dvk.image.draft.v1") || "{}");
      prompt.value = draft.prompt || "";
      savedSize = draft.size || "";
      if (draft.formats && typeof draft.formats === "object" && !Array.isArray(draft.formats)) formats = draft.formats;
      sampleState = draft.sampleState;
    } catch { notice("Не удалось вернуть описание."); }
    const expected = sampleState === "ready" || sampleState === "missing";
    if (expected) setSample("", false, true);
    if (typeof indexedDB === "undefined") return;
    reading = true;
    controls();
    const seq = referenceVersion;
    try {
      const readSample = sampleState !== "none" && sampleState !== "missing";
      const [data, keys] = await Promise.all([readSample ? store.reference() : "", store.keys()]);
      if (seq === referenceVersion && data) {
        try { setSample(await prepareSample(data), false); }
        catch { sampleError(); }
      }
      ids = keys.reverse();
      await showOlder();
    } catch {
      if (seq === referenceVersion && sampleState !== "none" && !reference) setSample("", false, true);
      notice("Не удалось открыть локальную историю. Проверьте образец перед отправкой.");
    }
    finally { reading = false; controls(); if (active()) prompt.focus(); }
  }
  let priceTimer, priceUntil = 0;
  function showEstimate(value, until = 0) {
    clearTimeout(priceTimer);
    const remaining = until - Date.now();
    const known = remaining > 0 && typeof value === "string" && /^\d+(\.\d+)?$/.test(value);
    priceUntil = known ? until : 0;
    // Timers longer than 2^31-1 ms wrap in WebViews.
    if (known) priceTimer = setTimeout(() => showEstimate(value, until), Math.min(remaining, 2 ** 31 - 1));
    el("ci-price").textContent = known ? "≈ $" + value.replace(".", ",") : "Цена неизвестна";
    send.dataset.tipB = (known ? "Ориентир по тарифу Vercel на 21.12.2026 за один кадр. " : "") +
      "Один запрос к указанному провайдеру. История чата и документы не отправляются.";
  }
  async function refresh() {
    if (!enabled) return;
    const seq = ++version;
    if (!active()) {
      provider.textContent = textHost() || "Настроить";
      provider.dataset.tipB = provider.textContent;
      provider.disabled = false;
      return;
    }
    if (busy) return;
    offer = null;
    showEstimate();
    controls();
    let current;
    await formatWrites;
    if (seq !== version || !active()) return;
    try { current = await native().ChatImageOffer(); }
    catch { if (seq === version) notice("Проверьте подключение модели изображений в настройках."); }
    if (seq !== version || !active()) return;
    offer = current;
    provider.textContent = [offer?.connection, offer?.provider].filter(Boolean).join(" · ") || "Настроить";
    provider.dataset.tipB = provider.textContent;
    model.dataset.tipB = offer?.model || "Выберите подключение и модель";
    model.textContent = offer?.model || "Настроить модель";
    mergeFormats();
    if (offer?.format && (offer.format.updated || 0) >= (formats[formatKey()]?.updated || 0)) {
      formats[formatKey()] = offer.format;
    }
    const stored = formats[formatKey()];
    const sizes = offer?.sizes || [], tiers = offer?.resolutions || [];
    size.replaceChildren(...sizes.map(v => new Option(v === "2048x2048" ? "1:1" : v === "1728x2304" ? "3:4" : v, v)));
    resolution.replaceChildren(...tiers.map(v => new Option(v, v)));
    size.hidden = !sizes.length;
    resolution.hidden = !tiers.length;
    const preferred = stored?.size || savedSize;
    if (sizes.includes(preferred)) size.value = preferred;
    if (tiers.includes(stored?.resolution)) resolution.value = stored.resolution;
    showEstimate(offer?.estimateUSD, offer?.estimateUntil);
    controls();
  }
  function mode(images) {
    if (!enabled || images === active()) return;
    if (images && !canSwitch()) {
      toast("Сначала завершите диктовку или разговор", "", null, "off");
      return;
    }
    closePopups();
    textMode.setAttribute("aria-pressed", String(!images));
    imageMode.setAttribute("aria-pressed", String(images));
    el("chat-ask").hidden = el("chat-log").hidden = images;
    el("chat-view").classList.toggle("image-mode", images);
    form.hidden = gallery.hidden = !images;
    if (images) {
      if (!opened) { opened = true; void restore(); }
      prompt.focus();
    } else {
      restoreText();
      el("chat-q").focus();
    }
    void refresh();
  }
  textMode.onclick = () => mode(false);
  imageMode.onclick = el("chat-create-image").onclick = () => mode(true);
  const choose = initChatImageProfiles({ native, refresh, openSettings, el });
  provider.onclick = () => active() ? choose(provider) : openSettings(provider, false);
  model.onclick = () => choose(model);
  more.onclick = showOlder;
  el("ci-dismiss").onclick = () => { error.hidden = true; prompt.focus(); };
  el("ci-pick").onclick = () => file.click();
  el("ci-remove").onclick = () => { setSample(""); prompt.focus(); };
  prompt.oninput = () => { remember(); controls(); };
  function formatKey() {
    return JSON.stringify([offer?.profile || offer?.connection || "", offer?.provider, offer?.model]);
  }
  size.oninput = resolution.oninput = size.onchange = resolution.onchange = () => {
    if (!offer?.ticket) return;
    mergeFormats();
    const choice = { size: size.value, resolution: resolution.value };
    const key = formatKey(), previous = formats[key], ticket = offer.ticket;
    if (previous?.size === choice.size && previous.resolution === choice.resolution) return;
    choice.updated = Math.max(Date.now(), (previous?.updated || 0) + 1);
    formats[key] = choice;
    remember();
    if (!native().SaveChatImageFormat) return;
    formatWrites = formatWrites.then(() => native().SaveChatImageFormat(ticket, choice.size, choice.resolution, choice.updated)).catch(() => {
      if (formats[key] === choice) {
        delete formats[key];
        notice("Не удалось сохранить формат изображения. Проверьте выбор после перезапуска.");
      }
    });
  };
  file.onchange = () => {
    const f = file.files[0];
    file.value = "";
    if (!f || busy || reading) return;
    if (!["image/png","image/jpeg","image/webp"].includes(f.type) || f.size > 16 * 1024 * 1024) {
      sampleError();
      return;
    }
    void replaceSample(() => new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result);
      reader.onerror = reader.onabort = reject;
      reader.readAsDataURL(f);
    }));
  };
  document.addEventListener("keydown", e => {
    if (e.key !== "Escape" || !active() || e.defaultPrevented || settingsOpen() || el("chat-view").hidden || document.querySelector("dialog[open]")) return;
    e.preventDefault();
    if (!error.hidden) el("ci-dismiss").click();
    else mode(false);
  });
  // A fast response can re-enable the button before the second click arrives.
  send.addEventListener("click", event => { if (event.detail > 1) event.preventDefault(); });
  send.addEventListener("keydown", event => { if (event.repeat && event.key === "Enter") event.preventDefault(); });
  form.onsubmit = async e => {
    e.preventDefault();
    if (!active() || send.disabled || busy || !offer?.ticket) return;
    if (priceUntil && Date.now() >= priceUntil) {
      showEstimate();
      notice("Ориентир цены устарел. Если готовы продолжить без оценки, нажмите «Создать» ещё раз.");
      return;
    }
    const request = { ticket: offer.ticket, prompt: prompt.value.trim(), size: size.value, reference };
    if (resolution.value) request.resolution = resolution.value;
    busy = true;
    error.hidden = true;
    controls();
    try {
      if (native().SaveChatImageFormat) await formatWrites;
      const result = await native().CreateChatImage(request);
      const record = { ...result, prompt: request.prompt };
      card(record, true);
      try {
        await store.add(record);
        toast("Изображение готово", "");
      } catch {
        const warning = "Сохраните кадр в файл до закрытия окна. Локальная история недоступна.";
        notice(warning);
        toast("Изображение готово", " · " + warning, null, "bad");
      }
    } catch (err) {
      const code = typeof err === "string" ? err : err?.message;
      const warning = imageFailureMessage(code);
      notice(warning);
      if (!active() || el("chat-view").hidden) toast("Изображение", " · " + warning, null, "bad");
    } finally {
      busy = false;
      offer = null;
      controls();
      void refresh();
    }
  };
  return { refresh, active, text: () => mode(false) };
}

// Unknown errors may include credentials or provider payloads. Never render them.
function imageFailureMessage(code) {
  switch (code) {
    case "image:key": return "Шлюз отклонил запрос. Проверьте ключ и лимит выбранного подключения.";
    case "image:credit": return "Недостаточно средств. Проверьте баланс выбранного подключения.";
    case "image:rate": return "Шлюз ограничил частоту запросов. Подождите перед повторной отправкой.";
    case "image:invalid": return "Не удалось открыть ответ модели. Перед повтором проверьте расходы в статистике.";
    default: return "Изображение не получено. Проверьте подключение и расходы перед повторной попыткой.";
  }
}
