// Тема страницы до первой отрисовки, как theme.js окна на Маке: выбор человека
// из localStorage ставится на <html> раньше стилей, иначе страница мелькнула бы
// чужой темой. Нет выбора — как в системе (prefers-color-scheme в style.css).
// Полоса состояния — тоже сразу: иначе она мелькнула бы цветом системы до
// загрузки app.js (цвета — --z-bg из style.css, сверяет state_test).
try {
  const t = localStorage.getItem("theme");
  if (t === "light" || t === "dark") {
    document.documentElement.dataset.theme = t;
    for (const m of document.querySelectorAll('meta[name="theme-color"]')) m.content = t === "dark" ? "#0b0b0c" : "#ffffff";
  }
} catch { /* как в системе */ }

// Apply this device's accent settings before the first paint.
globalThis.dvkPhoneAppearance = (() => {
  const storageKey = "dvk-phone-appearance";
  const defaults = Object.freeze({ mode: "mine", palette: "cool", frame: true, selection: false, author: true,
    deskFrame: false, deskAccent: false, header: true, updateAccent: true, deskTone: "normal", density: "normal" });
  const modes = new Set(["mine", "all", "none"]);
  const palettes = new Set(["cool", "warm", "spectrum"]);
  const tones = new Set(["soft", "normal", "bold"]);
  const densities = new Set(["compact", "normal", "roomy"]);
  let settings = defaults;

  function accents() {
    if (settings.mode === "mine") return settings;
    const enabled = settings.mode === "all";
    return { frame: enabled, selection: enabled, author: enabled, deskFrame: enabled, deskAccent: enabled, header: enabled, updateAccent: enabled };
  }

  function apply(input) {
    settings = {
      mode: modes.has(input?.mode) ? input.mode : defaults.mode,
      palette: palettes.has(input?.palette) ? input.palette : defaults.palette,
      frame: typeof input?.frame === "boolean" ? input.frame : defaults.frame,
      selection: typeof input?.selection === "boolean" ? input.selection : defaults.selection,
      author: typeof input?.author === "boolean" ? input.author : defaults.author,
      deskFrame: typeof input?.deskFrame === "boolean" ? input.deskFrame : defaults.deskFrame,
      deskAccent: typeof input?.deskAccent === "boolean" ? input.deskAccent : defaults.deskAccent,
      header: typeof input?.header === "boolean" ? input.header : defaults.header,
      updateAccent: typeof input?.updateAccent === "boolean" ? input.updateAccent : defaults.updateAccent,
      density: densities.has(input?.density) ? input.density : defaults.density,
      deskTone: tones.has(input?.deskTone) ? input.deskTone : defaults.deskTone,
    };
    const root = document.documentElement;
    root.dataset.phonePalette = settings.palette;
    const active = accents();
    root.toggleAttribute("data-phone-plain-frame", !active.frame);
    root.toggleAttribute("data-phone-selection", active.selection);
    root.toggleAttribute("data-phone-plain-author", !active.author);
    root.toggleAttribute("data-phone-desk-frame", active.deskFrame);
    root.toggleAttribute("data-phone-desk-accent", active.deskAccent);
    root.toggleAttribute("data-phone-header-accent", active.header);
    root.toggleAttribute("data-phone-update-accent", active.updateAccent);
    root.dataset.phoneDensity = settings.density;
    root.dataset.phoneDeskTone = settings.deskTone;
  }

  function restore(value) {
    try { apply(JSON.parse(value)); }
    catch { apply(defaults); }
  }

  try { restore(localStorage.getItem(storageKey)); }
  catch { apply(defaults); }
  addEventListener("storage", (event) => {
    if (event.key === storageKey || event.key === null) restore(event.newValue);
  });
  return {
    storageKey, defaults, accents,
    get: () => settings,
    set: (input) => {
      apply(input);
      try { localStorage.setItem(storageKey, JSON.stringify(settings)); }
      catch { /* applies for this page if storage is unavailable */ }
    },
  };
})();
