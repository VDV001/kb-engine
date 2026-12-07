/* global chrome, ozonCardSKU, ozonCardURL */
async function showOzonAnalog() {
  const status = document.querySelector("#status");
  try {
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    const sku = ozonCardSKU(tab?.url);
    if (!sku) {
      status.textContent = "Откройте карточку товара на ozon.ru.";
      return;
    }
    const payload = JSON.stringify({ version: 1, url: ozonCardURL(sku) });
    const open = document.querySelector("#open");
    open.href = `dvk-ozon://preview/v1/${sku}`;
    open.hidden = false;
    const save = document.querySelector("#save");
    save.href = "data:application/json;charset=utf-8," + encodeURIComponent(payload);
    save.download = `ozon-${sku}.dvk-ozon.json`;
    status.textContent = `SKU ${sku}`;
    save.hidden = false;
    document.querySelector("#next").hidden = false;
  } catch {
    status.textContent = "Не удалось прочитать адрес вкладки. Откройте расширение ещё раз.";
  }
}

void showOzonAnalog();
