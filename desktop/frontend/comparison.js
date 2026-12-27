// Локальные отчеты и подготовка платного сравнения. Запуск принимает только
// одноразовый токен показанного плана. Изменение формы отменяет этот план.
window.createComparison = function (root, api, escape, tip, usd, errorText) {
  const el = selector => root.querySelector(selector);
  const compactView = matchMedia("(max-width: 620px)");
  const h = value => escape(String(value ?? ""));
  const money = value => value == null ? "неизвестно" : usd(value);
  const ms = value => value == null ? "—" : value.toLocaleString("ru-RU") + " мс";
  const option = (value, label) => `<option value="${h(value)}">${h(label)}</option>`;
  const modelName = m => m?.name || m?.model || m?.id || "Модель";
  const routeTitles = { strict: "только выбранный", prefer: "предпочтение" };
  const depthTitles = { none: "без рассуждений", minimal: "минимальное", low: "низкое", medium: "среднее", high: "высокое", xhigh: "очень высокое", max: "максимальное" };
  const modelDetails = m => m ? [m.model !== modelName(m) && m.model, m.connection === "archive" ? "архив" : m.connection, m.provider && "запрошен " + m.provider,
    routeTitles[m.routing], depthTitles[m.reasoning], m.maxTokens && "до " + m.maxTokens + " токенов", m.unavailable].filter(Boolean).join(" · ") : "";
  const modelLabel = m => [modelName(m), modelDetails(m)].filter(Boolean).join(" · ");
  const states = { running: "В работе", paused: "Приостановлено", completed: "Завершено",
    stopped: "Остановлено", failed: "Ошибка", pending: "В очереди", unknown: "Исход неизвестен" };
  const errors = { empty: "Пустой ответ", duplicate: "Повтор ключа", invalid_json: "Ошибка JSON",
    missing: "Нет answer", extra: "Лишние поля", reference: "Ошибка эталона", type: "Неверный тип",
    content: "Неверное значение", markdown: "Обертка Markdown", transport: "Ошибка запроса", model: "Другая модель", length: "Лимит ответа" };
  const errorName = key => Object.hasOwn(errors, key) ? errors[key] : key;
  const metricTips = [
    ["Модель", "Точный ID, подключение, поставщик и режим этого прогона."],
    ["Верно", "Доля правильных ответов в выбранном режиме. Неотправленные задания в знаменатель не входят."],
    ["Строго / мягко", "Строгая оценка требует точного типа и формата JSON. Мягкая допускает обертку Markdown и число в строке."],
    ["Формат", "Доля ответов в виде JSON с единственным полем answer. Значение проверяется отдельно."],
    ["Вход / выход", "Суммы токенов из ответов поставщика. Под числом указано, для скольких ответов известны токены."],
    ["Стоимость", "Расход по ответам, включая ошибки. Если цены известны частично, показана отдельно известная сумма."],
    ["За строгий ответ", "Весь расход, включая ошибки, делится на число строго верных ответов. При неполной цене или без верных ответов показатель неизвестен."],
    ["Медиана / P95", "Медиана делит замеры пополам. P95 показывает время, в которое уложились 95% замеров. Меньше — быстрее."],
    ["Первый фрагмент", "Медиана и P95 времени до первого фрагмента. Без потока или без замера показан прочерк."],
  ];
  let home, data, token, timer, draftId, generation = 0, revision = 0, visible = false;
  const filter = () => ({ group: el("#cmp-group").value, excludeDisputed: el("#cmp-disputed").checked });
  const dataset = () => home.datasets[el("#cmp-dataset").selectedIndex];
  const status = message => { el("#cmp-status").textContent = message; };
  const fail = e => {
    el("#cmp-error").textContent = errorText(e);
    el("#cmp-error").scrollIntoView?.({ block: "nearest" });
  };
  const invalidate = () => {
    revision++;
    token = null;
    el("#cmp-plan").replaceChildren();
    el("#cmp-start").hidden = true;
    el("#cmp-cancel").hidden = true;
  };

  root.innerHTML = `
    <div class="cmp-line">
      <label>Отчет <select id="cmp-run"${tip("Отчет", "Откройте архив от 25 декабря или один из сохраненных прогонов.")}></select></label>
      <button class="btn" id="cmp-refresh"${tip("Обновить", "Перечитать сохраненные прогоны и наборы.")}>Обновить</button>
      <span class="st-gap"></span>
      <button class="btn primary" id="cmp-new"${tip("Новое сравнение", "Выберите набор, модели и лимиты. Перед запуском DVK покажет, какие данные получат модели.")}>Новое сравнение</button>
    </div>
    <div role="alert" id="cmp-error"></div>
    <div role="status" id="cmp-status"></div>
    <section class="st-panel" id="cmp-setup" hidden>
      <div class="cmp-line">
        <label id="cmp-source-label" hidden>Режим <select id="cmp-source"${tip("Режим прогона", "Повтор архива работает локально. В режиме через API новые ответы могут тарифицироваться.")}>
          <option value="replay">Повтор архива</option><option value="live">Через API</option>
        </select></label>
        <label>Набор <select id="cmp-dataset"${tip("Набор заданий", "Отчет сохраняет версию, чтобы сравнение можно было повторить на тех же заданиях.")}></select></label>
        <button class="btn" id="cmp-edit"${tip("Изменить набор", "Изменения сохраняются в новой версии.")}>Изменить</button>
        <button class="btn" id="cmp-create"${tip("Новый набор", "Открывает редактор с примером задания и эталона.")}>Новый набор</button>
        <button class="btn" id="cmp-import"${tip("Открыть JSON", "Файл с компьютера откроется в редакторе. Сохраните его, чтобы выбрать для сравнения.")}>Импорт JSON</button>
      </div>
      <div id="cmp-editor" hidden>
        <label>Набор в JSON<textarea id="cmp-json" rows="10" spellcheck="false"></textarea></label>
        <div class="cmp-line">
          <button class="btn" id="cmp-parse">Проверить JSON</button>
          <button class="btn" id="cmp-save">Сохранить версию</button>
          <button class="btn" id="cmp-discard">Закрыть редактор</button>
        </div>
      </div>
      <details id="cmp-text"><summary>Что получат модели</summary>
        <b>Системная инструкция</b><pre id="cmp-system"></pre>
        <label>Задание <select id="cmp-task"${tip("Текст запроса", "Модель получит задание и системную инструкцию. Эталон используется только для проверки.")}></select></label><pre id="cmp-prompt"></pre>
      </details>
      <fieldset id="cmp-models"><legend>Модели и подключения</legend></fieldset>
      <div class="cmp-line">
        <label>Лимит запросов <input type="number" id="cmp-limit" min="1"${tip("Число запросов", "По одному запросу на каждую пару задания и модели. При меньшем лимите часть заданий останется без ответа.")} required></label>
        <label><input type="checkbox" id="cmp-cap"${tip("Лимит расходов", "Перед отправкой DVK резервирует верхнюю сумму. Для денежного лимита требуется подтвержденная верхняя граница.")} checked> Бюджет, $</label>
        <input id="cmp-budget"${tip("Бюджет в долларах", "Максимальная сумма для этого прогона с учетом уже начатых запросов.")} aria-label="Бюджет в долларах" inputmode="decimal" value="1" required>
        <label><input type="checkbox" id="cmp-stream"${tip("Поток", "Позволяет измерить время до первой части ответа, если провайдер поддерживает поток.")}> Поток</label>
      </div>
      <div class="cmp-line"><button class="btn" id="cmp-prepare"${tip("Предпросмотр", "Проверяет получателей, настройки, текст и лимиты до отправки заданий.")}>Предпросмотр</button>
        <button class="btn" id="cmp-close">Закрыть настройки</button></div>
      <div id="cmp-plan"></div>
      <div class="cmp-line">
        <button class="btn primary" id="cmp-start"${tip("Запустить сравнение", "Отправляет задания выбранным моделям по показанному плану. Вызовы могут тарифицироваться.")} hidden>Запустить</button>
        <button class="btn" id="cmp-cancel" hidden>Отменить</button>
      </div>
    </section>
    <section id="cmp-view" hidden>
      <div class="cmp-line">
        <strong id="cmp-state" tabindex="0"${tip("Состояние прогона", "Неизвестный исход означает, что запрос мог дойти до поставщика. Такая пара занимает место в лимите.")}></strong>
        <button class="btn" id="cmp-stop"${tip("Остановить", "Останавливает отправку новых заданий. Сохраненные ответы остаются в отчете.")} hidden>Остановить</button>
        <button class="btn" id="cmp-resume" hidden${tip("Продолжить сравнение", "Отправятся оставшиеся задания в пределах прежнего лимита. Запросы с неизвестным исходом повторно не отправляются.")}>Продолжить</button>
      </div>
      <div class="cmp-line">
        <label>Категория <select id="cmp-group"${tip("Категория", "Меняет выборку, показатели и рекомендации.")}></select></label>
        <label><input type="checkbox" id="cmp-disputed"${tip("Спорные задания", "Исключает вопросы с неоднозначной формулировкой из расчета выбранного среза.")}> Исключить спорные</label>
        <label>Проверка <select id="cmp-grade"${tip("Оценка ответа", "Мягкая проверка допускает число в строке и обертку Markdown. Строгая требует точного типа и формата.")}>
          <option value="strict">Строгая</option><option value="mild">Мягкая</option></select></label>
      </div>
      <div id="cmp-summary"></div>
      <fieldset id="cmp-pick"><legend>Модели для рекомендации</legend></fieldset>
      <div id="cmp-best" tabindex="0"${tip("Рекомендации", "Модели сравниваются на общих заданиях. Равные результаты показаны вместе. Итог относится к выбранному набору.")}></div>
      <div class="cmp-line">
        <h3>Ответы</h3>
        <label>Модель <select id="cmp-model"${tip("Ответы модели", "Сужает список ответов и оставляет общую таблицу показателей.")}></select></label>
        <label>Ошибка <select id="cmp-error-type"${tip("Тип результата", "Показывает верные ответы или выбранную причину ошибки в текущем режиме оценки.")}></select></label>
        <span id="cmp-count" class="st-sub"></span>
      </div>
      <div id="cmp-rows"></div>
      <div class="cmp-line">
        <label><input id="cmp-include" type="checkbox"${tip("Состав файла", "Отчет учитывает категорию и спорные задания. Модель, тип ошибки и проверка меняют только просмотр ответов. По умолчанию тексты исключены.")}> Включить задания, эталоны и ответы</label>
        <button class="btn" data-export="csv"${tip("Сохранить CSV", "Таблица для повторного расчета в электронной таблице.")}>Сохранить CSV</button>
        <button class="btn" data-export="html"${tip("Сохранить HTML", "Автономный отчет для просмотра в браузере без сети.")}>Сохранить HTML</button>
      </div>
      <div id="cmp-path" role="status"></div>
    </section>`;

  function showDataset(d) {
    el("#cmp-task").innerHTML = d.tasks.map((t, i) => option(i, `№${t.id} · ${t.group}`)).join("");
    el("#cmp-task").onchange = () => { el("#cmp-prompt").textContent = d.tasks[el("#cmp-task").value]?.prompt ?? ""; };
    el("#cmp-task").onchange();
  }

  function chooseDataset() {
    invalidate();
    el("#cmp-editor").hidden = true;
    el("#cmp-dataset").disabled = false;
    el("#cmp-edit").disabled = el("#cmp-prepare").disabled = !dataset();
    el("#cmp-text").hidden = !dataset();
    if (dataset()) showDataset(dataset());
    updateLimit();
  }

  function listDatasets(index) {
    el("#cmp-dataset").innerHTML = home.datasets.map((d, i) => option(i, `${d.name} · v${d.version} · ${d.tasks.length} зад.`)).join("");
    el("#cmp-dataset").selectedIndex = index;
    chooseDataset();
  }

  function edit(source, id = "") {
    invalidate();
    draftId = id;
    el("#cmp-json").value = source;
    el("#cmp-editor").hidden = false;
    el("#cmp-prepare").disabled = true;
    el("#cmp-text").hidden = true;
    el("#cmp-dataset").disabled = true;
    el("#cmp-json").focus();
  }

  const replay = () => !el("#cmp-source-label").hidden && el("#cmp-source").value === "replay";
  function listModels(selected = []) {
    const options = replay() ? home.replayModels : home.models;
    el("#cmp-models").innerHTML = "<legend>Модели и подключения · от 2 до 5</legend>" + (options || []).map(m =>
      `<label><input type="checkbox" value="${h(m.id)}" ${m.unavailable ? "disabled" : ""} ${selected.includes(m.id) ? "checked" : ""}> ${h(modelLabel(m))}</label>`
    ).join("") + (!options?.length ? "Нет доступных моделей." : "");
    el("#cmp-stream").disabled = replay();
    if (replay()) el("#cmp-stream").checked = false;
    updateLimit();
  }

  function populate(index = 0, selected = [], runID = "") {
    el("#cmp-source-label").hidden = !home.replayModels?.length;
    listDatasets(index);
    el("#cmp-system").textContent = home.system;
    listModels(selected);
    const archive = home.archive || "archive";
    el("#cmp-run").innerHTML = option(archive, "Архив · 100 заданий") + (home.runs || []).filter(r => r.id !== archive)
      .map(r => option(r.id, [r.name || r.id, r.created && new Date(r.created).toLocaleString("ru-RU"), states[r.state] || r.state].filter(Boolean).join(" · "))).join("");
    if (Array.from(el("#cmp-run").options).some(o => o.value === runID)) el("#cmp-run").value = runID;
  }

  async function prepare() {
    invalidate();
    const d = dataset();
    const modelIds = Array.from(root.querySelectorAll("#cmp-models input:checked:not(:disabled)"), input => input.value);
    if (!d || modelIds.length < 2 || modelIds.length > 5) throw Error("Выберите сохраненный набор и от двух до пяти моделей.");
    if (!el("#cmp-editor").hidden) throw Error("Сначала сохраните или закройте редактор.");
    const requestLimit = Number(el("#cmp-limit").value);
    if (!Number.isSafeInteger(requestLimit) || requestLimit < 1 || requestLimit > d.tasks.length * modelIds.length) throw Error("Укажите лимит от 1 до числа пар «задание × модель».");
    const budget = el("#cmp-cap").checked ? el("#cmp-budget").value.trim().replace(",", ".") : "";
    if (el("#cmp-cap").checked && !/^\d+(\.\d{1,12})?$/.test(budget))
      throw Error("Укажите неотрицательный бюджет или снимите ограничение.");
    const params = { datasetId: d.id, version: d.version, modelIds, requestLimit, budget,
      stream: el("#cmp-stream").checked, replay: replay() };
    const seq = revision;
    const plan = await api().BenchmarkPrepare(params);
    if (revision !== seq || !visible) return;
    const { config, requests, bytes, upperPico, note } = plan;
    if (!plan.token || !config?.models?.length) throw Error("Не удалось подготовить запуск.");
    const tasks = config.dataset?.tasks || d.tasks;
    el("#cmp-plan").innerHTML = `<h3>${h(d.name)} · v${d.version}</h3>
      <div>${config.replay ? "Повтор архива" : "Получатели"} · ${config.models.map(m => h(modelLabel(m))).join(", ")}</div>
      <div>Запросов · ${h(requests)} из ${d.tasks.length * modelIds.length} пар · до ${h(bytes)} байт текста · ${params.stream ? "поток" : "без потока"}</div>
      <div>Бюджет · ${budget ? "$" + h(budget) : "без ограничения"} · Верхняя оценка · ${money(upperPico)}</div>
      <div>${h(note)}</div><b>Системная инструкция</b><pre>${h(home.system)}</pre>
      <details><summary>Тексты заданий (${tasks.length})</summary>${tasks.map(t => `<pre>№${t.id} · ${h(t.prompt)}</pre>`).join("")}</details>`;
    token = plan.token;
    el("#cmp-start").hidden = el("#cmp-cancel").hidden = false;
    el("#cmp-start").focus();
  }

  function initReport() {
    const { dataset, models } = data.run.config;
    el("#cmp-group").innerHTML = option("", "Все категории") +
      [...new Set(dataset.tasks.map(t => t.group))].map(g => option(g, g)).join("");
    el("#cmp-model").innerHTML = option("", "Все модели") + models.map(m => option(m.id, modelName(m))).join("");
    el("#cmp-error-type").innerHTML = option("", "Все ответы") + option("wrong", "Все ошибки") + option("ok", "Верные") +
      Object.entries(errors).map(([k, v]) => option(k, v)).join("");
    el("#cmp-pick").innerHTML = "<legend>Модели для рекомендации</legend>" +
      models.map(m => `<label><input type="checkbox" value="${h(m.id)}" checked> ${h(modelName(m))}</label>`).join("");
    el("#cmp-include").checked = false;
    el("#cmp-rows").replaceChildren();
    el("#cmp-path").textContent = "";
    el("#cmp-view").hidden = false;
  }

  const grade = () => el("#cmp-grade").value;
  function recommend() {
    const { report, run } = data;
    const selected = Array.from(root.querySelectorAll("#cmp-pick input:checked"), input => input.value);
    const candidates = (report.commonModels || []).filter(m => selected.includes(m.modelId));
    const best = el("#cmp-best");
    if (candidates.length < 2) {
      best.textContent = "Выберите хотя бы две модели.";
      return;
    }
    const settings = run.config.models.filter(m => selected.includes(m.id));
    if (!report.commonTasks || settings.some(m => m.reasoning !== settings[0].reasoning || m.maxTokens !== settings[0].maxTokens || m.routing !== settings[0].routing)) {
      best.textContent = report.commonTasks ? "Различаются маршруты, настройки рассуждения или лимиты ответа." : "Пока нет общих заданий.";
      return;
    }
    const leaders = (key, fn, title) => {
      if (candidates.some(m => m[key] == null || (key === "medianMs" && m.timed !== m.n))) return title + " · недостаточно данных";
      const value = fn(...candidates.map(m => m[key]));
      const names = candidates.filter(m => m[key] === value).map(m => modelName(settings.find(x => x.id === m.modelId)));
      return title + " · " + names.join(" = ");
    };
    best.textContent = [
      `Общие задания всех моделей · ${report.commonTasks}`,
      leaders(grade(), Math.max, "Точнее"),
      leaders("medianMs", Math.min, "Быстрее по медиане"),
      leaders("costCorrectPico", Math.min, "Дешевле за строгий ответ"),
    ].join("\n");
  }

  function summary() {
    const { report, run } = data;
    const { models, dataset } = run.config;
    const names = new Map(models.map(m => [m.id, m]));
    const score = (n, total) => total ? `${n}/${total} · ${(100 * n / total).toLocaleString("ru-RU", { maximumFractionDigits: 1 })}%` : "—";
    const previous = el("#cmp-summary .st-scroll");
    const left = previous?.scrollLeft || 0;
    const focused = previous && previous === document.activeElement;
    const metric = previous?.contains(document.activeElement) ? document.activeElement.dataset.metric : null;
    const first = report.models.some(m => m.firstTimed > 0);
    const headers = first ? metricTips : metricTips.slice(0, -1);
    el("#cmp-summary").innerHTML = `<div class="cmp-line"><b>${h(dataset.name)} · v${dataset.version}</b>
      <span tabindex="0"${tip("Задания в выборке", "Сколько заданий осталось после фильтра категории и спорных формулировок.")}>Заданий · ${report.tasks}</span>
      <span tabindex="0"${tip("Общие задания", "На этих заданиях у каждой модели была попытка. Рекомендации считают по этой выборке.")}>Общих · ${report.commonTasks}</span>
      <span tabindex="0"${tip("Строгая ошибка", "Задания, где хотя бы одна модель не прошла строгую проверку.")}>С ошибкой при строгой проверке · ${report.mismatchTasks}</span></div>
      <div class="st-scroll" tabindex="0" role="region" aria-label="Показатели моделей"><table class="st-table" role="table">
      <thead role="rowgroup"><tr role="row">${headers.map(([title, explanation], i) => `<th scope="col" role="columnheader" data-metric="${i}" tabindex="${compactView.matches ? -1 : 0}"${tip(title, explanation)}>${title}</th>`).join("")}</tr></thead>
      <tbody role="rowgroup">${report.models.map(m => {
        const cells = [
          `${h(modelName(names.get(m.modelId)))}<div class="st-sub">${h(modelDetails(names.get(m.modelId)))}</div>`,
          `<b>${score(m[grade()], m.n)}</b>`,
          `${m.strict} / ${m.mild}`,
          score(m.valid, m.n),
          `${m.inputKnown ? m.input : "—"} / ${m.outputKnown ? m.output : "—"}<div class="st-sub">Известно · ${m.inputKnown}/${m.n} и ${m.outputKnown}/${m.n}</div>`,
          `${money(m.costPico)}<div class="st-sub">Без цены · ${m.n - m.costKnown}${m.costKnown && m.costPico == null ? " · учтено " + money(m.knownPico) : ""}</div>`,
          money(m.costCorrectPico),
          `${ms(m.medianMs)} / ${ms(m.p95Ms)}<div class="st-sub">Замеров · ${m.timed}/${m.n}</div>`,
          `${ms(m.firstMedianMs)} / ${ms(m.firstP95Ms)}<div class="st-sub">Замеров · ${m.firstTimed}/${m.n}</div>`,
        ];
        return `<tr role="row">${headers.map(([label, hint], i) => `<td role="cell" data-label="${label}"${compactView.matches ? ` tabindex="0"${tip(label, hint)}` : ""}>${cells[i]}</td>`).join("")}</tr>`;
      }).join("")}</tbody></table></div>`;
    const table = el("#cmp-summary .st-scroll");
    table.scrollLeft = left;
    if (focused) table.focus({ preventScroll: true });
    else if (metric != null) table.querySelector(`[data-metric="${metric}"]`)?.focus({ preventScroll: true });
    recommend();
  }

  function rows() {
    const { report, run } = data;
    const mode = grade(), model = el("#cmp-model").value, type = el("#cmp-error-type").value;
    const tasks = new Map(run.config.dataset.tasks.map(t => [t.id, t]));
    const names = new Map(run.config.models.map(m => [m.id, modelName(m)]));
    const results = new Map(run.results.map(r => [r.taskId + ":" + r.modelId, r]));
    const items = (report.rows || []).filter(v => (!model || model === v.modelId) &&
      (!type || (type === "ok" ? v[mode] : !v[mode] && (type === "wrong" || type === v.error))));
    el("#cmp-count").textContent = "Показано · " + items.length;
    const host = el("#cmp-rows");
    const opened = new Set(Array.from(host.querySelectorAll("details[open]"), d => d.dataset.key));
    const focused = host.contains(document.activeElement) && document.activeElement.closest("details")?.dataset.key;
    const scroll = host.scrollTop;
    host.innerHTML = items.map(v => {
      const key = v.taskId + ":" + v.modelId, r = results.get(key), t = tasks.get(v.taskId);
      return `<details data-key="${h(key)}" ${opened.has(key) ? "open" : ""}>
        <summary${tip("Подробности ответа", "Откройте задание, чтобы увидеть эталон, ответ модели, токены, время и цену.")}>№${v.taskId} · ${h(v.group)} · ${h(names.get(v.modelId))} · <b class="${v[mode] ? "cmp-ok" : "cmp-bad"}">${v[mode] ? "Верно" : h(errorName(v.error))}</b>${v.disputed ? " · спорное" : ""}</summary>
        <div class="st-sub">Строго · ${v.strict ? "да" : "нет"} · Мягко · ${v.mild ? "да" : "нет"} · ${h(errorName(v.error))}</div>
        <b>Задание</b><pre>${h(t.prompt)}</pre><b>Эталон</b><pre>${h(data.references?.[t.id] ?? JSON.stringify(t.answer))}</pre>
        ${t.disputed ? `<p>Спорное задание · ${h(t.disputed)}</p>` : ""}
        <b>Ответ модели</b><pre>${h(r?.answer || "Пустой ответ")}</pre>
        <div>${h([r?.responseModel, r?.provider, r?.finish, r?.reason].filter(Boolean).join(" · "))}</div>
        <div>Вход / выход · ${r?.input ?? "—"} / ${r?.output ?? "—"}${r?.firstMs != null ? " · Первый фрагмент · " + ms(r.firstMs) : ""} · Всего · ${ms(r?.totalMs)} · ${money(r?.costPico)}</div>
      </details>`;
    }).join("") || "Нет ответов по этим фильтрам.";
    if (focused) Array.from(host.children).find(row => row.dataset.key === focused)?.querySelector("summary").focus({ preventScroll: true });
    host.scrollTop = scroll;
  }

  compactView.addEventListener("change", () => {
    if (visible && data) summary();
  });

  function renderReport() {
    data.run.results ??= [];
    const { run, active } = data;
    const done = run.results.filter(r => ["completed", "failed", "unknown"].includes(r.state)).length;
    const unknown = run.results.filter(r => r.state === "unknown").length;
    const pending = run.results.filter(r => r.state === "pending").length;
    el("#cmp-state").textContent = [run.archived ? "Архив" : run.config.replay ? "Повтор архива" : "", !run.archived && (active ? "В работе" : states[run.state] || run.state),
      `${done} из ${run.config.requestLimit} запросов`, pending && "Осталось пар · " + pending, unknown && "Исход неизвестен · " + unknown, run.reason, data.error].filter(Boolean).join(" · ");
    el("#cmp-stop").hidden = !active || run.archived;
    el("#cmp-resume").hidden = active || run.archived || !pending || done >= run.config.requestLimit;
    summary();
    rows();
  }

  // Только последний ответ относится к текущей паре «отчет + фильтр».
  // При опросе сохраняем элементы формы, фокус и раскрытые ответы.
  async function load(reset = false) {
    clearTimeout(timer);
    const seq = ++generation;
    const id = el("#cmp-run").value;
    if (reset) {
      data = null;
      el("#cmp-view").hidden = true;
      el("#cmp-group").replaceChildren();
      el("#cmp-disputed").checked = false;
      status("Читаю отчет…");
    }
    const filters = filter();
    try {
      const view = await api().BenchmarkRun(id, filters);
      if (seq !== generation || !visible) return;
      const first = !data;
      if (!first && view.active && view.run.updated && view.run.updated === data.run.updated &&
          data.active && data.filter.group === filters.group && data.filter.excludeDisputed === filters.excludeDisputed) {
        timer = setTimeout(() => load(), 1800);
        return;
      }
      data = { ...view, filter: filters };
      if (first) initReport();
      renderReport();
      status("");
      if (view.active) timer = setTimeout(() => load(), 1800);
    } catch (e) {
      if (seq !== generation) return;
      status("");
      fail(e);
    }
  }

  async function show() {
    if (visible) return;
    visible = true;
    try {
      if (!home) {
        if (!api()?.BenchmarkHome) throw Error("Откройте сравнение в окне приложения.");
        status("Читаю локальные наборы…");
        home = await api().BenchmarkHome();
        populate();
      }
      if (visible) await load(!data);
    } catch (e) {
      status("");
      fail(e);
    }
  }

  function hide() {
    if (!visible) return;
    visible = false;
    clearTimeout(timer);
    generation++;
    invalidate();
  }

  async function action(button, fn) {
    if (button.disabled) return;
    el("#cmp-error").textContent = "";
    button.disabled = true;
    try { await fn(); }
    catch (e) { fail(e); }
    finally { button.disabled = false; }
  }

  function bind(id, fn) {
    const button = el("#cmp-" + id);
    button.onclick = () => action(button, fn);
  }

  el("#cmp-run").onchange = () => {
    invalidate();
    el("#cmp-error").textContent = "";
    load(true);
  };
  bind("refresh", async () => {
    if (!home) { visible = false; return show(); }
    const selected = dataset();
    const modelIDs = Array.from(root.querySelectorAll("#cmp-models input:checked"), input => input.value);
    const id = el("#cmp-run").value;
    const limit = Number(el("#cmp-limit").value);
    const source = el("#cmp-editor").hidden ? null : el("#cmp-json").value;
    const editingID = draftId;
    const updated = await api().BenchmarkHome();
    if (!visible) return;
    home = updated;
    const index = home.datasets.findIndex(d => d.id === selected?.id && d.version === selected?.version);
    populate(Math.max(0, index), modelIDs, id);
    if (Number.isSafeInteger(limit) && limit > 0) el("#cmp-limit").value = Math.min(limit, Number(el("#cmp-limit").value));
    if (source != null) edit(source, editingID);
    await load(!data);
  });
  bind("new", () => {
    if (!home) throw Error("Обновите список наборов.");
    el("#cmp-setup").hidden = false;
    (el("#cmp-editor").hidden ? el("#cmp-dataset") : el("#cmp-json")).focus();
  });
  bind("close", () => {
    invalidate();
    el("#cmp-setup").hidden = true;
    el("#cmp-new").focus();
  });
  el("#cmp-setup").oninput = event => {
    if (event.target.id === "cmp-task") return;
    if (event.target.id === "cmp-json") el("#cmp-text").hidden = true;
    invalidate();
  };
  function updateLimit() {
    const count = root.querySelectorAll("#cmp-models input:checked").length;
    el("#cmp-limit").value = (dataset()?.tasks.length || 1) * Math.max(count, 1);
    invalidate();
  }
  el("#cmp-models").onchange = updateLimit;
  el("#cmp-source").onchange = () => listModels();
  el("#cmp-dataset").onchange = chooseDataset;
  el("#cmp-cap").onchange = () => { el("#cmp-budget").disabled = !el("#cmp-cap").checked; };
  bind("edit", async () => {
    const d = dataset();
    const source = await api().BenchmarkDatasetSource(d.id, d.version);
    if (d === dataset() && el("#cmp-editor").hidden) edit(source, d.id);
  });
  bind("create", () => edit(JSON.stringify({ name: "Новый набор", tasks: [
    { id: 1, group: "Счет", prompt: "Сколько будет 2 + 3? Дай число.", answer: 5 },
  ] }, null, 2)));
  bind("import", async () => {
    const source = await api().BenchmarkOpenDataset();
    if (source) edit(source);
  });
  bind("discard", chooseDataset);
  bind("parse", async () => {
    const source = el("#cmp-json").value;
    await api().BenchmarkCheckDataset(source);
    if (el("#cmp-editor").hidden || source !== el("#cmp-json").value) return;
    showDataset(JSON.parse(source));
    el("#cmp-text").hidden = false;
    el("#cmp-text").open = true;
    el("#cmp-task").focus();
  });
  bind("save", async () => {
    const source = el("#cmp-json").value;
    const id = draftId;
    const saved = await api().BenchmarkSaveDataset(source, id);
    home.datasets.push(saved);
    if (id !== draftId || el("#cmp-editor").hidden || source !== el("#cmp-json").value) return;
    listDatasets(home.datasets.length - 1);
    el("#cmp-dataset").focus();
  });
  bind("prepare", prepare);
  bind("cancel", () => { invalidate(); el("#cmp-prepare").focus(); });
  bind("start", async () => {
    if (!token || !visible || el("#cmp-setup").hidden || el("#cmp-start").hidden) return;
    const confirmed = token;
    invalidate();
    const name = dataset().name;
    const previousRun = el("#cmp-run").value;
    const id = await api().BenchmarkStart(confirmed);
    el("#cmp-setup").hidden = true;
    el("#cmp-run").insertAdjacentHTML("beforeend", option(id, name + " · " + new Date().toLocaleString("ru-RU")));
    if (el("#cmp-run").value !== previousRun && visible) return;
    el("#cmp-run").value = id;
    if (!visible) { data = null; return; }
    el("#cmp-run").focus();
    await load(true);
  });
  bind("stop", async () => {
    await api().BenchmarkStop(el("#cmp-run").value);
    await load();
  });
  bind("resume", async () => {
    await api().BenchmarkResume(el("#cmp-run").value);
    await load();
  });
  el("#cmp-group").onchange = el("#cmp-disputed").onchange = () => {
    el("#cmp-include").checked = false;
    el("#cmp-path").textContent = "";
    load();
  };
  el("#cmp-grade").onchange = () => { summary(); rows(); };
  el("#cmp-pick").onchange = recommend;
  el("#cmp-model").onchange = el("#cmp-error-type").onchange = rows;
  for (const button of root.querySelectorAll("[data-export]")) {
    button.onclick = () => action(button, async () => {
      const id = el("#cmp-run").value;
      const path = await api().BenchmarkExport(id, filter(), button.dataset.export, el("#cmp-include").checked);
      if (id === el("#cmp-run").value) el("#cmp-path").textContent = path || "";
    });
  }
  return { show, hide };
};
