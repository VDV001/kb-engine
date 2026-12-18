function initTelegramConnection(root, native, notify, onSaved = () => {}, openOzon = () => {}) {
  const form = root.querySelector("form");
  const { chatId, token } = form.elements;
  const test = root.querySelector("[data-telegram-test]");
  const save = form.querySelector('button[type="submit"]');
  const badge = root.querySelector("[data-telegram-badge]");
  const status = root.querySelector("[data-telegram-status]");
  const ozon = root.querySelector("[data-telegram-ozon]");
  const ozonSettings = root.querySelector("[data-telegram-ozon-settings]");
  const dialog = root.querySelector("#telegram-subscriptions-dialog");
  const openSubscriptions = root.querySelector("[data-telegram-subscriptions-open]");
  const find = root.querySelector("[data-telegram-find]");
  const choices = root.querySelector("[data-telegram-chat-choice]");
  let saved = null;
  let busy = false;
  let dirty = false;
  let checked = false;

  function buttons() {
    test.disabled = busy || !chatId.value.trim() || !(token.value.trim() || saved?.hasToken);
    save.disabled = busy || !dirty || !checked;
    if (ozon) ozon.disabled = busy || dirty || !saved?.hasToken || !saved?.chatId || (!saved?.ozonReady && !saved?.ozonEnabled);
  }

  function show(view) {
    saved = view;
    clearChats();
    chatId.value = view.chatId;
    token.value = "";
    token.placeholder = view.hasToken ? "•••••••• · сохранён в Связке ключей" : "Токен от BotFather";
    const ready = view.hasToken && !!view.chatId;
    badge.textContent = ready ? "настроен" : "не подключен";
    badge.classList.toggle("ok", ready);
    root.querySelector(".mk-cn-card").classList.toggle("on", ready);
    root.querySelector(".dot").classList.toggle("ok", ready);
    status.textContent = view.lastError || view.status;
    status.classList.toggle("bad", !!view.lastError);
    ozon?.setAttribute("aria-pressed", String(!!view.ozonEnabled));
    if (ozon) ozon.textContent = view.ozonEnabled ? "Включено" : "Выключено";
    dirty = false;
    checked = false;
    buttons();
  }

  async function perform(action, message) {
    if (busy) return;
    busy = true;
    for (const control of form.elements) control.disabled = true;
    if (ozon) ozon.disabled = true;
    try {
      await action();
      show(await native().TelegramConnection());
      if (message) notify(message, false);
    } catch (error) {
      const note = typeof error === "string" ? error : error?.message || "Действие не удалось.";
      status.textContent = note;
      status.classList.add("bad");
      notify(note, true);
    } finally {
      busy = false;
      for (const control of form.elements) control.disabled = false;
      buttons();
    }
  }

  function clearChats(){
    if(choices){choices.replaceChildren();choices.closest("label").hidden=true;}
  }
  form.addEventListener("input", (event) => {
    if(event.target===token)clearChats();
    dirty = true;
    checked = false;
    buttons();
  });
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    if (save.disabled) return;
    void perform(async () => {
      await native().TelegramConnectionSave({ chatId: chatId.value, token: token.value });
      token.value = "";
      await onSaved();
    }, "Настройки сохранены.");
  });
  test.addEventListener("click", async () => {
    if (test.disabled) return;
    if (!dirty) {
      void perform(() => native().TelegramConnectionTest(), "Telegram принял тестовое сообщение.");
      return;
    }
    busy=true;
    checked=false;
    for (const control of form.elements) control.disabled=true;
    try {
      await native().TelegramConnectionProbe({chatId:chatId.value,token:token.value});
      checked=true;
      status.textContent="Тестовое сообщение отправлено. Теперь сохраните подключение.";
      status.classList.remove("bad");
      notify(status.textContent,false);
    } catch (error) {
      status.textContent=typeof error==="string"?error:error?.message||"Тест не удался.";
      status.classList.add("bad");
      notify(status.textContent,true);
    } finally {
      busy=false;
      for (const control of form.elements) control.disabled=false;
      buttons();
    }
  });
  find?.addEventListener("click", async () => {
    if (busy || !native()?.TelegramConnectionDiscover) return;
    clearChats();
    busy = true;
    for (const control of form.elements) control.disabled = true;
    try {
      const rows = await native().TelegramConnectionDiscover(token.value);
      choices.replaceChildren(new Option("Выберите чат",""), ...rows.map(row=>new Option(row.title ? row.title+" · "+row.id : row.id,row.id)));
      choices.closest("label").hidden = !rows.length;
      status.textContent = rows.length ? "Выберите нужный чат и сохраните подключение." : "Чаты не найдены. Откройте бота в Telegram, нажмите «Начать» и повторите.";
      status.classList.remove("bad");
    } catch (error) {
      status.textContent = typeof error==="string"?error:error?.message||"Не удалось найти чат Telegram.";
      status.classList.add("bad");
      notify(status.textContent,true);
    } finally {
      busy=false;
      for (const control of form.elements) control.disabled=false;
      buttons();
    }
  });
  choices?.addEventListener("change",()=>{
    if(!choices.value)return;
    chatId.value=choices.value;
    dirty=true;
    checked=false;
    buttons();
  });
  openSubscriptions?.addEventListener("click",()=>dialog.showModal());
  dialog?.addEventListener("keydown",event=>{if(event.key==="Escape")event.stopPropagation();});
  root.querySelector("[data-telegram-subscriptions-close]")?.addEventListener("click",()=>dialog.close());
  ozonSettings?.addEventListener("click",()=>{dialog.close();openOzon();});
  ozon?.addEventListener("click", () => {
    if (dirty || busy || ozon.disabled) return;
    void perform(async () => {
      const current = await native().MarketsOzonTelegram();
      await native().MarketsOzonSubscriptionSave({
        enabled: !current.enabled, shopId:current.shopId, adsId:current.adsId,
        linkServerId:current.linkServerId, dailyTime:current.dailyTime, timeZone:current.timeZone,
        ...(current.destinationRevision != null && {destinationRevision:current.destinationRevision}),
      });
      await onSaved();
    }, "Подписка Ozon обновлена.");
  });

  return async () => {
    root.hidden = !native()?.TelegramConnection;
    if (!root.hidden && !dirty) await perform(async () => {});
  };
}
