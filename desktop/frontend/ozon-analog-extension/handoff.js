// Shared by the extension popup and the DVK draft editor.
const ozonAnalogFileLimit = 1024;

function ozonCardSKU(input) {
  if (typeof input !== "string" || /[\s\\]/.test(input)) return "";
  const address = /^https:\/\/(?:www\.)?ozon\.ru(\/[^?#]*)/i.exec(input);
  if (!address || /%(?:2f|5c)/i.test(address[1])) return "";
  const sku = /^\/product\/(?:[^/]+-)?(\d{1,18})\/?$/.exec(address[1])?.[1];
  return sku?.replace(/^0+/, "") || "";
}

function ozonCardURL(sku) {
  return `https://www.ozon.ru/product/${sku}/`;
}

function ozonAnalogFileURL(text) {
  try {
    const data = JSON.parse(text);
    if (data?.version !== 1 || Object.keys(data).length !== 2) return "";
    const sku = ozonCardSKU(data.url);
    return sku ? ozonCardURL(sku) : "";
  } catch { return ""; }
}
