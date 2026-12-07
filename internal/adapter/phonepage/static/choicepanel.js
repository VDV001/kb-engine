export function bindChoicePanel(doc, panel, triggers, paint) {
  let opener = null;
  function setOpen(open) {
    panel.hidden = !open;
    for (const trigger of triggers) trigger.setAttribute("aria-expanded", String(open));
  }
  for (const trigger of triggers) {
    trigger.addEventListener("click", () => {
      setOpen(panel.hidden);
      if (!panel.hidden) {
        opener = trigger;
        paint();
      }
    });
  }
  function closeOutside(target) {
    if (!panel.hidden && !panel.contains(target) && !triggers.some((trigger) => trigger.contains(target))) {
      setOpen(false);
    }
  }
  doc.addEventListener("click", ({ target }) => closeOutside(target));
  doc.addEventListener("pointerup", ({ pointerType, target }) => {
    // Leave interactive controls in place until their click has activated them.
    if (pointerType === "touch" && !target.closest?.("button, a[href], input, textarea, select, label")) {
      closeOutside(target);
    }
  }, { passive: true });
  doc.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || panel.hidden) return;
    event.preventDefault();
    setOpen(false);
    opener?.focus();
  });
  return () => setOpen(false);
}
