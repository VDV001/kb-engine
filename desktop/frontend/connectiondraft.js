// A draft check has no persistence side effects. An input event invalidates even
// an in-flight reply, so a response for an old token cannot mark a new one valid.
function draftStatus(form, text, state = "") {
  const note = form.querySelector('[role="status"]');
  note.textContent = text;
  note.classList.remove("ok", "bad");
  if (state) note.classList.add(state);
}
function initConnectionDraftCheck(form, probe, getApp, maskKeys, notify = () => {}) {
  const check = form.querySelector("[data-draft-check]");
  const save = form.querySelector("[type=submit]");
  let revision = 0;
  form.addEventListener("input", () => { ++revision; draftStatus(form, ""); });
  form.addEventListener("reset", () => { ++revision; draftStatus(form, ""); });
  check.addEventListener("click", async () => {
    if (save.disabled || !form.reportValidity()) return;
    if (!getApp()) return draftStatus(form, "Проверка доступна в окне приложения.", "bad");
    const current = ++revision;
    check.disabled = save.disabled = true;
    maskKeys();
    draftStatus(form, "Проверяю доступ…");
    try {
      const result = await probe(getApp());
      if (current === revision) {
        draftStatus(form, result.note, result.ok ? "ok" : "bad");
        notify(result.note, !result.ok);
      }
    } catch {
      if (current === revision) {
        const note = "Не удалось проверить подключение — попробуйте еще раз";
        draftStatus(form, note, "bad");
        notify(note, true);
      }
    } finally { check.disabled = save.disabled = false; }
  });
}

if (typeof module !== "undefined") module.exports = { draftStatus, initConnectionDraftCheck };
