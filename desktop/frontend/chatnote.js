// The note draft stays in the dialog while source settings are open.
function createChatNoteDialog({ dialog, api, sources, find, fallbackFocus, explain }) {
  const node = (id) => dialog.querySelector("#chat-note-" + id);
  const form = node("form");
  const title = node("title");
  const body = node("body");
  const folder = node("folder");
  const save = node("save");
  const addFolder = node("add-folder");
  const folderHint = node("folder-hint");
  const error = node("error");
  const result = node("result");
  const resultPath = node("path");
  const indexState = node("index");
  const retry = node("retry");
  const findButton = node("find");
  let choices = [];
  let opener;
  let waitingForSettings = false;
  let focusAfterClose = true;
  let saving = false;
  let savedPath = "";
  let readingFolders = false;
  let indexRequest = 0;
  let folderRequest = 0;
  let openRequest = 0;

  function showError(message = "") {
    error.textContent = message;
    error.hidden = !message;
  }

  function paintFolder() {
    const selected = choices.find((choice) => choice.id === folder.value);
    save.disabled = saving || !selected;
    folder.disabled = readingFolders || !choices.length;
    addFolder.hidden = readingFolders || choices.length > 0;
    folderHint.textContent = selected?.path ||
      (readingFolders ? "Загружаем подключенные папки…" : "Подключите локальную папку к поиску, чтобы сохранить заметку.");
  }

  async function loadFolders() {
    const request = ++folderRequest;
    const current = () => dialog.open && request === folderRequest;
    readingFolders = true;
    const selected = folder.value;
    choices = [];
    paintFolder();
    try {
      const available = (await api().ChatNoteFolders()) || [];
      if (!current()) return;
      choices = available;
    } catch (err) {
      if (current()) showError("Не удалось получить папки. " + explain(err));
    }
    if (current()) {
      readingFolders = false;
      folder.replaceChildren(...choices.map((choice) => new Option(choice.name || choice.path, choice.id)));
      if (choices.some((choice) => choice.id === selected)) folder.value = selected;
      paintFolder();
    }
  }

  async function checkIndex(path, refresh = false) {
    const request = ++indexRequest;
    const current = () => dialog.open && request === indexRequest;
    indexState.textContent = "Обновляем поиск…";
    retry.hidden = true;
    findButton.hidden = true;
    try {
      if (refresh) await api().RefreshChatNoteIndex();
      for (let attempt = 0; attempt < 30 && current(); attempt++) {
        const result = await api().ChatNoteIndex(path);
        if (!current()) return;
        if (result.status === "ready") {
          indexState.textContent = "Заметку можно найти в поиске.";
          findButton.hidden = false;
          return;
        }
        if (result.status === "failed") {
          indexState.textContent = result.error || "Поиск еще не обновился.";
          retry.hidden = false;
          return;
        }
        await new Promise((resolve) => setTimeout(resolve, 750));
      }
      if (!current()) return;
      indexState.textContent = "Заметка сохранена. Поиск еще обновляется.";
      retry.hidden = false;
    } catch (err) {
      if (!current()) return;
      indexState.textContent = "Не удалось проверить поиск. " + explain(err);
      retry.hidden = false;
    }
  }

  folder.addEventListener("change", paintFolder);
  addFolder.addEventListener("click", () => {
    waitingForSettings = true;
    dialog.close();
    sources();
  });
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (save.disabled || savedPath) return;
    const input = [folder.value, title.value, body.value];
    saving = true;
    node("fields").disabled = true;
    node("cancel").disabled = true;
    save.textContent = "Сохраняем…";
    paintFolder();
    showError();
    try {
      savedPath = await api().SaveChatNote(...input);
      resultPath.textContent = savedPath;
      form.hidden = true;
      result.hidden = false;
      node("open").focus();
      void checkIndex(savedPath);
    } catch (err) {
      showError(explain(err));
      error.focus();
    } finally {
      saving = false;
      node("fields").disabled = false;
      node("cancel").disabled = false;
      save.textContent = "Сохранить заметку";
      paintFolder();
    }
  });

  retry.addEventListener("click", () => { void checkIndex(savedPath, true); });
  node("open").addEventListener("click", async () => {
    const request = ++openRequest;
    showError();
    try {
      await api().Open(savedPath);
    } catch (err) {
      if (dialog.open && request === openRequest) showError("Не удалось открыть заметку. " + explain(err));
    }
  });
  findButton.addEventListener("click", () => {
    const query = title.value.trim().replace(/\.md$/i, "");
    focusAfterClose = false;
    dialog.close();
    find(query);
  });
  node("cancel").addEventListener("click", () => dialog.close());
  node("done").addEventListener("click", () => dialog.close());
  dialog.addEventListener("keydown", (event) => { event.stopPropagation(); });
  dialog.addEventListener("cancel", (event) => { if (saving) event.preventDefault(); });
  dialog.addEventListener("close", () => {
    if (waitingForSettings || dialog.open) return;
    indexRequest++;
    if (!focusAfterClose) return;
    if (opener?.isConnected) opener.focus();
    else fallbackFocus();
  });

  return {
    open(button, question, answer) {
      if (dialog.open) return;
      openRequest++;
      opener = button;
      focusAfterClose = true;
      waitingForSettings = false;
      savedPath = "";
      showError();
      form.hidden = false;
      result.hidden = true;
      title.value = question.split(/\r?\n/, 1)[0].replace(/[<>:"/\\|?*]/g, " ").trim().slice(0, 76) || "Заметка из чата";
      body.value = answer;
      dialog.showModal();
      title.focus();
      title.select();
      void loadFolders();
    },
    resume() {
      if (!waitingForSettings) return;
      waitingForSettings = false;
      dialog.showModal();
      title.focus();
      void loadFolders();
    },
  };
}
