// The native action records both the decision and its durable result.
const fileActionsDialog = $("#file-actions");
const fileActionsBody = $("#file-actions-body");
const fileActionsStatus = $("#file-actions-status");
const fileActionsClose = $("#file-actions-close");
const fileActionLabels = {
  pending: "Ждет подтверждения",
  completed: "Файл скопирован",
  cancelled: "Отменено",
  expired: "Срок плана истек",
  failed: "Копирование не выполнено",
  unknown: "Результат не подтвержден. Проверьте папку назначения перед повтором.",
};
const fileActionReasons = {
  agent_access_revoked: "Право агента на предложение копии отозвано. При необходимости создайте свой план из карточки файла.",
  source_changed: "Исходный файл изменился. Откройте его карточку снова.",
  source_unavailable: "Исходный файл больше недоступен.",
  destination_unavailable: "Папка назначения недоступна. Проверьте подключение в настройках.",
  name_conflict: "Файл с таким именем уже есть. Он сохранен без изменений.",
  invalid_name: "Имя файла не подходит для назначения.",
  write_failed: "Не удалось записать файл. Проверьте разрешения папки и свободное место.",
};
let fileActionTrigger, fileActionPlan, fileActionBusy = false;

function fileActionBegin(title, trigger) {
  fileActionTrigger = trigger;
  fileActionPlan = undefined;
  fileActionsStatus.textContent = "";
  fileActionsBody.replaceChildren();
  $("#file-actions-title").textContent = title;
  fileActionsDialog.showModal();
}

function fileActionSetBusy(busy) {
  fileActionBusy = busy;
  fileActionsClose.disabled = busy;
  for (const button of fileActionsBody.querySelectorAll("button")) button.disabled = busy;
}

function fileActionDescription(op) {
  return `<dl class="file-action-paths">
    <dt>Исходный файл</dt><dd>${esc(op.source.path)}</dd>
    <dt>Новый файл</dt><dd>${esc(op.destination)}</dd>
  </dl><details class="file-card-details"${fileActionDetailsMode() === "expanded" ? " open" : ""}><summary data-tip="Подробнее об операции" data-tip-b="Показать номер операции, версию исходного файла, автора и состояние подтверждения.">Подробнее об операции</summary>
    <dl class="file-action-paths">
      <dt>ID</dt><dd>${esc(op.id)}</dd>
      <dt>Версия исходного файла</dt><dd>${esc(op.source.revision)}</dd>
      <dt>Предложил</dt><dd>${op.initiator === "human" ? "Пользователь DVK" : "Агент"}</dd>
      <dt>Подтверждение</dt><dd>${op.confirmed ? "Получено" : "Не получено"}</dd>
    </dl>
  </details>`;
}

async function openCopyFile(card, trigger) {
  fileActionBegin("Копировать файл", trigger);
  fileActionsStatus.textContent = "Загружаются подключенные папки…";
  fileActionSetBusy(true);
  try {
    const folders = await native().ChatNoteFolders();
    const name = card.name;
    fileActionsBody.innerHTML = `<p>Исходный файл <strong>${esc(name)}</strong> останется на месте.</p>`;
    if (!(folders || []).length) {
      fileActionsStatus.textContent = "Подключите папку в «Настройки → Источники», затем откройте карточку снова.";
      return;
    }
    fileActionsBody.insertAdjacentHTML("beforeend", `<form id="copy-file-draft">
      <label>Папка для копии <select required name="folder" data-tip="Папка для копии" data-tip-b="Выберите подключенную папку, куда DVK запишет копию после подтверждения.">
        <option value="">Выберите папку</option>
        ${folders.map(folder => `<option value="${esc(folder.id)}">${esc(folder.name || folder.path)}${folder.name ? ` · ${esc(folder.path)}` : ""}</option>`).join("")}
      </select></label>
      <button class="btn primary" type="submit" data-tip="Проверить назначение" data-tip-b="Проверить доступ к папке и показать план копирования перед созданием файла.">Проверить назначение</button>
    </form>`);
    $("#copy-file-draft").addEventListener("submit", event => {
      event.preventDefault();
      void fileActionPreview(card.ref, event.currentTarget.elements.folder.value);
    });
    fileActionsStatus.textContent = "";
  } catch (error) {
    fileActionsStatus.textContent = errText(error);
  } finally {
    fileActionSetBusy(false);
    (fileActionsBody.querySelector("select") || fileActionsClose).focus();
  }
}

async function fileActionPreview(ref, folder) {
  if (fileActionBusy) return;
  fileActionSetBusy(true);
  try {
    fileActionPlan = await native().CopyFilePlan(ref, folder);
    showCopyPlan(fileActionPlan);
  } catch (error) {
    fileActionsStatus.textContent = errText(error);
  } finally {
    fileActionSetBusy(false);
    if (fileActionPlan) $("#copy-file-cancel").focus();
  }
}

function showCopyPlan(op) {
  fileActionPlan = op;
  fileActionsBody.innerHTML = `${fileActionDescription(op)}
    <div class="file-action-buttons">
      <button class="btn" id="copy-file-cancel" type="button" data-tip="Отменить копирование" data-tip-b="Отменить этот план. Файл не будет записан.">Отменить</button>
      <button class="btn primary" id="copy-file-confirm" type="button" data-tip="Подтвердить копирование" data-tip-b="Создать копию по указанному пути. Если там уже есть файл с таким именем, DVK остановится.">Подтвердить копирование</button>
    </div>`;
  $("#copy-file-cancel").onclick = () => fileActionDecision("cancel");
  $("#copy-file-confirm").onclick = () => fileActionDecision("confirm");
  fileActionsStatus.textContent = "План действует десять минут с момента создания.";
  if (!fileActionBusy) $("#copy-file-cancel").focus();
}

async function fileActionDecision(action) {
  if (fileActionBusy || !fileActionPlan) return;
  fileActionSetBusy(true);
  try {
    const op = await native().CopyFileDecision(fileActionPlan.id, action);
    fileActionPlan = undefined;
    if (action === "cancel" && op.state === "cancelled") {
      fileActionsDialog.close();
      return;
    }
    fileActionsBody.innerHTML = fileActionDescription(op);
    if (op.state === "completed") {
      fileActionsBody.insertAdjacentHTML("beforeend", '<button class="btn" id="copy-file-result" type="button" data-tip="Открыть копию" data-tip-b="Открыть скопированный файл в приложении для этого типа файла.">Открыть копию</button>');
      $("#copy-file-result").onclick = () => openFile(op.destination);
    }
    fileActionsStatus.textContent = [fileActionLabels[op.state], fileActionReasons[op.reason]].filter(Boolean).join(" ");
  } catch (error) {
    fileActionsStatus.textContent = errText(error);
  } finally {
    fileActionSetBusy(false);
    if (fileActionsDialog.open) fileActionsClose.focus();
  }
}

function openFileActions(trigger) {
  fileActionBegin("История действий с файлами", trigger);
  void loadFileActionsPage("");
}

async function loadFileActionsPage(after) {
  fileActionsStatus.textContent = "Читается история…";
  fileActionSetBusy(true);
  let focusAfterLoad = fileActionsClose;
  try {
    const page = await native().CopyFileHistory(after);
    const history = page.items || [];
    fileActionsBody.innerHTML = history.map((op, i) => `<section class="file-action-history">
      <h3>${esc(fileActionLabels[op.state] || op.state)}</h3>
      <p>${esc(exactFileDate.format(new Date(op.at)))}</p>
      ${fileActionDescription(op)}
      ${op.reason ? `<p>${esc(fileActionReasons[op.reason] || "")}</p>` : ""}
      ${op.state === "pending" ? `<button class="btn" type="button" data-review-copy="${i}" data-tip="Посмотреть план" data-tip-b="Сверить исходный файл и назначение перед подтверждением или отменой.">Посмотреть план</button>` : ""}
      ${op.canOpen ? `<button class="btn" type="button" data-open-copy="${i}" data-tip="Открыть копию" data-tip-b="Открыть сохраненный файл по пути назначения.">Открыть копию</button>` : ""}
    </section>`).join("");
    for (const button of fileActionsBody.querySelectorAll("[data-review-copy]")) {
      button.onclick = () => showCopyPlan(history[Number(button.dataset.reviewCopy)]);
    }
    for (const button of fileActionsBody.querySelectorAll("[data-open-copy]")) {
      button.onclick = () => openFile(history[Number(button.dataset.openCopy)].destination);
    }
    if (page.next || after) {
      fileActionsBody.insertAdjacentHTML("beforeend", `<div class="file-action-buttons">
        ${after ? '<button class="btn" type="button" id="copy-history-reset" data-tip="В начало истории" data-tip-b="Вернуться к последним операциям.">В начало истории</button>' : ""}
        ${page.next ? '<button class="btn" type="button" id="copy-history-next" data-tip="Следующие действия" data-tip-b="Показать более ранние операции.">Следующие действия</button>' : ""}
      </div>`);
      const reset = $("#copy-history-reset");
      const next = $("#copy-history-next");
      if (reset) reset.onclick = () => loadFileActionsPage("");
      if (next) next.onclick = () => loadFileActionsPage(page.next);
    }
    fileActionsStatus.textContent = history.length ? "" : "На этой странице нет доступных действий.";
  } catch (error) {
    fileActionsStatus.textContent = errText(error);
    let retry = $("#copy-history-retry");
    if (!retry) {
      fileActionsBody.insertAdjacentHTML("beforeend", `<div class="file-action-buttons">
        <button class="btn" type="button" id="copy-history-retry" data-tip="Повторить загрузку истории" data-tip-b="Снова запросить ту же страницу истории действий с файлами.">Повторить загрузку истории</button>
      </div>`);
      retry = $("#copy-history-retry");
    }
    retry.onclick = () => loadFileActionsPage(after);
    if (after && !$("#copy-history-reset")) {
      retry.insertAdjacentHTML("afterend", '<button class="btn" type="button" id="copy-history-reset" data-tip="В начало истории" data-tip-b="Вернуться к последним операциям.">В начало истории</button>');
      $("#copy-history-reset").onclick = () => loadFileActionsPage("");
    }
    focusAfterLoad = retry;
  } finally {
    fileActionSetBusy(false);
    focusAfterLoad.focus();
  }
}

function closeFileActions() {
  if (fileActionBusy) return;
  if (fileActionPlan) void fileActionDecision("cancel");
  else fileActionsDialog.close();
}

fileActionsClose.onclick = closeFileActions;
fileActionsDialog.addEventListener("cancel", event => {
  event.preventDefault();
  closeFileActions();
});
fileActionsDialog.addEventListener("close", () => {
  if (fileActionsDialog.open) return;
  restoreDialogFocus(fileActionsDialog, fileActionTrigger);
  fileActionTrigger = undefined;
});
$("#open-file-actions").onclick = event => openFileActions(event.currentTarget);
