// The renderer receives names and supported models only. Native code resolves
// credentials again when issuing a ticket and when consuming it.
function initChatImageProfiles({ native, refresh, openSettings, el }) {
  const dialog = el("ci-profiles"), profile = el("ci-profile"), choice = el("ci-choice");
  const existing = el("ci-existing"), credentials = el("ci-credentials"), note = el("ci-profile-note");
  const key = el("ci-key"), name = el("ci-name"), gateway = el("ci-gateway");
  let rows = [], activeID, activeModel, busy = false, replacing = null, opener, settings = false;
  const providers = new Map([["ai-gateway.vercel.sh", "Vercel"], ["openrouter.ai", "OpenRouter"]]);
  const selected = () => rows.find(item => item.id === profile.value);

  function renderModels(preferred) {
    const row = selected();
    const models = row?.models || [];
    choice.replaceChildren(...models.map(id => new Option(id, id)));
    if (models.includes(preferred)) choice.value = preferred;
    const legacy = !row || row.id === "markets";
    el("ci-tools").hidden = legacy;
    el("ci-enable").querySelector("span").textContent = row?.disabled ? "Включить" : "Отключить";
    choice.disabled = !!row?.disabled || !models.length;
    el("ci-select").disabled = choice.disabled;
    note.textContent = row?.disabled ? "Подключение отключено. Включите его или выберите другое." : "";
  }
  function clearCredentials() {
    replacing = null;
    key.value = name.value = "";
    credentials.hidden = true;
    existing.hidden = el("ci-select").hidden = !rows.length;
  }
  function edit(row) {
    note.textContent = "";
    key.value = name.value = "";
    gateway.value = "";
    gateway.disabled = !!row;
    replacing = row;
    existing.hidden = el("ci-select").hidden = true;
    credentials.hidden = false;
    el("ci-new-fields").hidden = !!row;
    name.required = !row;
    el("ci-key-label").textContent = row ? `Новый ключ · ${row.name} · ${row.provider}` : "API-ключ";
    el("ci-commit").textContent = row ? "Заменить ключ" : "Добавить и выбрать";
    (row ? key : name).focus();
  }
  async function load(keep) {
    const view = await native().ChatImageProfiles();
    rows = view.items || [];
    activeID = view.selected;
    activeModel = view.model;
    profile.replaceChildren(...rows.map(item => new Option(
      [item.name, providers.get(item.provider) || item.provider, item.disabled ? "отключено" : ""].filter(Boolean).join(" · "), item.id)));
    const id = keep || view.selected;
    if (rows.some(item => item.id === id)) profile.value = id;
    clearCredentials();
    renderModels(profile.value === activeID ? activeModel : "");
    if (!rows.length) edit(null);
  }
  async function perform(action) {
    if (busy) return;
    busy = true;
    dialog.setAttribute("aria-busy", "true");
    try { await action(); }
    catch {
      key.value = "";
      note.textContent = "Не удалось применить изменения. Проверьте имя, доступ к ключу и настройки шлюза.";
    } finally {
      busy = false;
      dialog.removeAttribute("aria-busy");
    }
  }
  // Keep chat shortcuts outside the modal, preserving native Escape and Tab.
  dialog.addEventListener("keydown", e => {
    e.stopPropagation();
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "n") e.preventDefault();
  });
  dialog.addEventListener("cancel", e => { if (busy) e.preventDefault(); });
  dialog.addEventListener("close", () => {
    clearCredentials();
    if (settings) {
      settings = false;
      void openSettings(opener, true);
    } else {
      opener?.focus();
      void refresh();
    }
  });
  el("ci-close").onclick = () => { if (!busy) dialog.close(); };
  el("ci-market-settings").onclick = () => {
    if (busy) return;
    settings = true;
    dialog.close();
  };
  profile.onchange = () => renderModels(profile.value === activeID ? activeModel : "");
  el("ci-add").onclick = () => { if (!busy) edit(null); };
  el("ci-rotate").onclick = () => { if (!busy) edit(selected()); };
  el("ci-cancel").onclick = () => {
    if (busy) return;
    if (!rows.length) return dialog.close();
    const trigger = replacing ? "ci-rotate" : "ci-add";
    clearCredentials();
    renderModels(choice.value);
    el(trigger).focus();
  };
  el("ci-select").onclick = () => perform(async () => {
    await native().SelectChatImage(profile.value, choice.value);
    dialog.close();
  });
  el("ci-enable").onclick = () => perform(async () => {
    const row = selected();
    await native().SetChatImageProfileEnabled(row.id, !!row.disabled);
    await load(row.id);
  });
  credentials.onsubmit = e => {
    e.preventDefault();
    void perform(async () => {
      const send = replacing
        ? native().ReplaceChatImageKey(replacing.id, key.value)
        : native().AddChatImageProfile(name.value.trim(), gateway.value, key.value);
      key.value = "";
      await send;
      dialog.close();
    });
  };
  return button => {
    if (!native()?.ChatImageProfiles) return openSettings(button, true);
    if (busy || dialog.open) return;
    opener = button;
    rows = [];
    clearCredentials();
    note.textContent = "Читаю подключения…";
    dialog.showModal();
    void perform(async () => {
      await load();
      if (rows.length) profile.focus();
    });
  };
}
