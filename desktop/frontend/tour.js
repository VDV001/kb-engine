// The lesson has its own controls. It never selects a directory or opens a file.
(() => {
  const dialog = $("#tour");
  const repeat = $("#tour-repeat");
  const guide = $("#task-guide");
  const query = $("#tour-query");
  const result = $("#tour-result");
  const steps = [
    ["Где и когда встречаемся?", "Забыли время встречи, но помните название кафе? DVK найдёт записку по одному слову. Попробуем на примере. Ваши файлы останутся на месте.", "start"],
    ["Покажите, где искать", "Папка похожа на коробку с записками. В DVK она называется источником. Подключите учебную папку «Материалы».", "source"],
    ["Найдите файл по фразе", "Введите «атлас». DVK найдёт слово внутри документа. Выберите результат или нажмите Enter.", "query"],
    ["Откройте результат", "Сверьте название и папку в карточке. Нажмите «Открыть версию», чтобы увидеть текст.", "open"],
    ["Документ открыт", "Время встречи нашлось в тексте. Теперь откройте справку о поиске и вернитесь сюда, закрыв её.", "help"],
    ["Теперь попробуйте сами", "Во сколько в пятницу плавание? Найдите слово «плавание», откройте расписание и выберите время.", "practice"],
    ["Верно, в пятницу в 15:00!", "Теперь попробуйте со своим документом. В поиске нажмите «Добавить папку» или откройте «Настройки → Источники».", "finish"],
  ];
  let step = 0;
  let opener;
  let waitingForHelp = false;
  let started = false;

  function choice() {
    try { return localStorage.getItem("dvk.tour"); } catch { return null; }
  }
  function refreshLabel() {
    repeat.textContent = choice() === "completed" ? "Повторить обучение" : "Пройти обучение";
  }
  function show(index, lesson) {
    step = index;
    const [title, hint, target] = steps[index] || (lesson
      ? [lesson.title, lesson.goal, "title"]
      : ["Все уроки", "Выбирайте любую тему. Можно возвращаться и повторять. Все примеры учебные.", "title"]);
    $("#tour-title").textContent = title;
    $("#tour-hint").textContent = hint;
    $("#tour-progress").textContent = index === 0 ? "DVK · Знакомство" :
      index === 6 ? "Первый поиск пройден" : index === 7 ? "Пройдено " + done.size + " из " + ids.length :
      lesson ? lesson.group : "Первый поиск · " + index + " из 5";
    $("#tour-catalog").hidden = index === 7;
    for (const pane of dialog.querySelectorAll("[data-lesson]")) pane.hidden = +pane.dataset.lesson !== index;
    $("#tour-back").hidden = index <= 1 || index >= 7;
    dialog.querySelector("footer").hidden = !index;
    dialog.scrollTop = 0;
    $("#tour-" + target).focus();
  }
  function open(trigger, first) {
    if (dialog.open || typeof dialog.showModal !== "function") return;
    started = true;
    opener = trigger;
    reset();
    dialog.showModal();
    if (first === 7) catalog(); else show(first);
  }
  function close(completed) {
    if (completed || choice() !== "completed") {
      try { localStorage.setItem("dvk.tour", completed ? "completed" : "skipped"); } catch { /* profile creation still prevents offers on restart */ }
    }
    waitingForHelp = false;
    dialog.close();
    refreshLabel();
    opener?.focus();
  }
  function search() {
    const text = query.value.trim().toLocaleLowerCase("ru");
    const match = text && notes[0].join(" ").toLocaleLowerCase("ru").includes(text);
    result.hidden = !match;
    $("#tour-feedback").textContent = !text ? "" : match ? "Найден 1 документ" : "Совпадений нет. Попробуйте «атлас».";
  }

  const library = $("#tour-library");
  const practice = $("#tour-practice");
  const ids = ["first-document", ...Object.keys(TOUR_LESSONS)];
  const done = new Set();
  try {
    const saved = JSON.parse(localStorage.getItem("dvk.tour.done"));
    if (Array.isArray(saved)) for (const id of saved) if (ids.includes(id)) done.add(id);
  } catch { /* damaged progress must not block a lesson */ }
  function remember(key, value) {
    try { localStorage.setItem(key, value); } catch { /* keep session progress */ }
  }
  function complete(id) {
    done.add(id);
    remember("dvk.tour.done", JSON.stringify([...done]));
    if (id === ids[0]) remember("dvk.tour", "completed");
    refreshLabel();
  }
  function size(large) {
    dialog.dataset.large = String(large);
    $("#tour-size").setAttribute("aria-pressed", String(large));
    $("#tour-size").textContent = large ? "Обычный текст" : "Крупнее";
  }
  try { size(localStorage.getItem("dvk.tour.large") === "true"); } catch { size(false); }
  $("#tour-size").onclick = () => {
    size(dialog.dataset.large !== "true");
    remember("dvk.tour.large", dialog.dataset.large);
  };
  function element(tag, text) {
    const node = document.createElement(tag);
    node.textContent = text;
    return node;
  }
  function button(label, action, style = "btn") {
    const b = element("button", label);
    b.type = "button";
    b.className = style;
    b.onclick = action;
    return b;
  }
  function catalog() {
    const list = $("#tour-list");
    list.replaceChildren();
    let group;
    for (const id of ids) {
      const lesson = TOUR_LESSONS[id] || { group: "Попробуйте сами", title: "Первый поиск" };
      if (lesson.group !== group) {
        group = lesson.group;
        list.append(element("h3", group));
      }
      const row = button(lesson.title, () => study(id), "tour-hit");
      row.dataset.topic = id;
      if (done.has(id)) row.append(element("span", "Пройдено · Повторить"));
      list.append(row);
    }
    show(7);
  }
  function study(id) {
    if (id === ids[0]) {
      reset();
      show(1);
      return;
    }
    const lesson = TOUR_LESSONS[id];
    const index = ids.indexOf(id);
    const next = $("#tour-next");
    const reply = $("#tour-reply");
    $("#tour-action").textContent = lesson.action;
    $("#tour-outcome").textContent = lesson.result;
    $("#tour-reference").open = false;
    $("#tour-details").replaceChildren(...HELP.find(h => h.id === id).items.map(item => {
      const row = document.createElement("li");
      row.append(element("strong", item.k?.join(" ") || item.cmd), element("p", item.d));
      return row;
    }));
    $("#tour-question").textContent = lesson.question;
    reply.textContent = "";
    next.hidden = true;
    next.textContent = ids[index + 1] ? "Следующий урок" : "Все уроки";
    next.onclick = () => ids[index + 1] ? study(ids[index + 1]) : catalog();
    const answers = [lesson.right, lesson.wrong];
    if (index % 2) answers.reverse();
    $("#tour-answers").replaceChildren(...answers.map(answer => button(answer, () => {
      const correct = answer === lesson.right;
      reply.textContent = correct ? "Верно! " + lesson.right : lesson.hint + " Попробуйте ещё раз.";
      next.hidden = !correct;
      if (correct) complete(id);
    })));
    show(8, lesson);
  }
  const notes = [
    ["План поездки.txt", dialog.querySelector('[data-lesson="4"] .tour-paper').textContent.trim()],
    ["Расписание занятий.txt", "В среду в 10:00 рисование. В пятницу в 15:00 плавание."],
  ];
  function findNotes() {
    const term = practice.value.trim().toLowerCase();
    const matches = term ? notes.filter(note => note.join(" ").toLowerCase().includes(term)) : [];
    $("#tour-note").hidden = true;
    $("#tour-found").textContent = !term ? "" : matches.length ? "Выберите документ" : "Ничего не нашли. Попробуйте часть слова, например «плав».";
    $("#tour-matches").replaceChildren(...matches.map(([name, text]) => button(name, () => {
      const correct = text.includes("плавание");
      $("#tour-note").hidden = false;
      $("#tour-text").textContent = text;
      $("#tour-check").hidden = !correct;
      $("#tour-retry").textContent = correct ? "" : "Здесь только поездка. Поищите расписание.";
      if (correct) $("#tour-when").focus();
    }, "tour-hit")));
  }
  function reset() {
    practice.value = query.value = "";
    search();
    findNotes();
  }
  $("#tour-wrong").onclick = () => { $("#tour-retry").textContent = "В 10:00 рисование. Найдите в расписании пятницу и попробуйте ещё раз."; };
  $("#tour-correct").onclick = () => {
    if (step !== 5 || $("#tour-note").hidden || $("#tour-check").hidden) return;
    complete(ids[0]);
    show(6);
  };
  $("#tour-example").onclick = () => { practice.value = "плавание"; findNotes(); $("#tour-matches button").focus(); };
  practice.oninput = findNotes;
  $("#tour-fill").onclick = () => { query.value = "атлас"; search(); result.focus(); };
  library.onclick = () => open(library, 7);
  $("#tour-catalog").onclick = $("#tour-more").onclick = catalog;

  $("#tour-start").onclick = () => show(1);
  $("#tour-source").onclick = () => show(2);
  query.oninput = search;
  query.onkeydown = e => {
    if (e.key === "Enter" && !e.isComposing && !result.hidden) {
      e.preventDefault();
      show(3);
    }
  };
  result.onclick = () => show(3);
  $("#tour-open").onclick = () => show(4);
  $("#tour-help").onclick = () => { waitingForHelp = true; };
  guide.addEventListener("close", () => {
    if (!waitingForHelp || !dialog.open || guide.open) return;
    waitingForHelp = false;
    show(5);
  });
  $("#tour-back").onclick = () => show(step - 1);
  $("#tour-dismiss").onclick = $("#tour-skip").onclick = () => close(false);
  $("#tour-finish").onclick = () => { if (step === 6) close(true); };
  dialog.addEventListener("cancel", e => { e.preventDefault(); close(false); });
  dialog.addEventListener("keydown", e => {
    e.stopPropagation();
    if (e.altKey && e.key === "ArrowLeft" && step > 1 && step <= 6) {
      e.preventDefault();
      show(step - 1);
    }
  });
  // The global settings shortcut runs on document capture, before dialog handlers.
  window.addEventListener("keydown", e => {
    if (dialog.open && modKey(e) && e.key === ",") {
      e.preventDefault();
      e.stopPropagation();
    }
  }, true);
  repeat.onclick = () => open(repeat, 1);
  refreshLabel();

  async function offer() {
    if (!native()?.FirstLaunch || choice()) return;
    const first = await native().FirstLaunch();
    if (!first || started || choice() || settingsOpen() || document.querySelector("dialog[open]") ||
        $("#q").value || (document.activeElement !== document.body && document.activeElement !== $("#q"))) return;
    open($("#q"), 0);
  }
  // A missing binding or unavailable web storage must not block normal startup.
  offer().catch(() => {});
})();
