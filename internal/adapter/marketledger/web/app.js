"use strict";
window.mountMarketReport = function(root, base, notify) {
const $ = id => root.querySelector('[id="ml-'+id+'"]');
const filters = [$("from"), $("to"), $("channel")];
const entry = $("entry"), dialog = $("operation");
if (!(entry instanceof HTMLFormElement) || !(dialog instanceof HTMLDialogElement)) throw new Error("Missing market operations form");
const form = entry.elements;
const price = new Intl.NumberFormat("ru-RU",{style:"currency",currency:"RUB",maximumFractionDigits:2,minimumFractionDigits:0});
const number = new Intl.NumberFormat("ru-RU",{maximumFractionDigits:2});
let revision = 0, demoMode = false, renderedQuery = null, saving = false, exporting = false;
const money = value => price.format(value / 100);
const demoNames = new Map([["A","Товар А"],["B","Товар Б"]]);
let productTitles = new Map(demoNames);
const productName = name => productTitles.get(name) || name;
function el(tag,text) {
 const e = document.createElement(tag);
 if (text !== undefined) e.textContent = text;
 return e;
}
function tableRows(id,rows,span,message) {
 const target = $(id);
 const tr = rows.map(row => {
  const t = el("tr");
  t.append(...row.map(value => el("td",value)));
  return t;
 });
 if (!tr.length) {
  const t = el("tr"), cell = el("td",message);
  cell.colSpan = span;
  cell.className = "empty";
  t.append(cell);
  tr.push(t);
 }
 target.replaceChildren(...tr);
}
function saleDetail(s, origin) {
 const details = el("details"); details.className = "ml-sale";
 const caption = el("summary",s.date+" · "+s.channel+" · "+productName(s.product)+" · "+s.units+" шт.");
 const profit = el("span",money(s.profit)); profit.className = "amount"; caption.append(profit);
 const summary = el("p","Выручка "+money(s.revenue)+" · FIFO "+money(s.cost)+" · комиссия "+money(s.commission)+" · логистика "+money(s.logistics)+" · реклама "+money(s.advertising));
 const list = el("ul"); list.className = "ml-lots";
 for (const a of s.allocations) list.append(el("li","Партия "+a.receiptId+" от "+a.date+": "+a.units+" × "+money(a.unitPrice)+" = "+money(a.units*a.unitPrice)));
 details.append(caption,summary,list);
 if(origin) details.append(el("p","Источник "+origin.externalKey+" · "+origin.sku.account+" / "+origin.sku.sku
  +" · начисление "+(origin.accruedOn||"—")+" · выплата "+(origin.paidOn||"—")+" · версия "+(origin.version||1)));
 return details;
}
async function api(path,data) {
 const opts = data===undefined ? {} : {method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(data)};
 try {
  const response = await fetch(new URL("api/"+path,new URL(base,location.href)),opts);
  const result = await response.json();
  if (!response.ok) throw new MarketMessage(result.error || "Повторите операцию");
  return result;
 } catch (error) {
  if (error instanceof MarketMessage) throw error;
  console.warn("Markets request failed", error);
  throw new MarketMessage("Нет связи с локальным отчетом. Попробуйте еще раз.");
 }
}
class MarketMessage extends Error {}
function notifyFailure(title,error) {
 const message=error instanceof MarketMessage ? error.message : "Попробуйте еще раз.";
 if (!(error instanceof MarketMessage)) console.warn("Markets operation failed",error);
 if (notify) notify(title,message,"bad");
 else feedback($("error"),title+". "+message);
}
function feedback(target,message) {
 target.hidden = !message;
 target.textContent = message || "";
}
function display(report) {
 demoMode = report.demo;
 productTitles = new Map([...demoNames,...(report.products||[]).map(row=>[row.id,row.name])]);
 const total = report.groups.find(g=>g.kind==="total");
 const expenses = g => g.commission+g.logistics+g.advertising;
 for (const [id,value] of Object.entries({revenue:total.revenue,cost:total.cost,expenses:expenses(total),profit:total.profit,stock:report.stock.reduce((sum,row)=>sum+row.value,0)})) $(id).textContent=money(value);
 $("expense-detail").textContent = "Комиссия "+money(total.commission)+" · логистика "+money(total.logistics)+" · реклама "+money(total.advertising);
 $("units").textContent = "Продано "+total.units+" шт.";
 $("margin").textContent = total.revenue ? "Маржинальность "+number.format(100*total.profit/total.revenue)+"%" : "Маржинальность — без выручки";
 $("stock-hint").textContent = report.stock.reduce((sum,row)=>sum+row.units,0)+" шт. · общий склад";
 const products = new Map(report.groups.filter(g=>g.kind==="product").map(g=>[g.name,g]));
 const stocks = new Map(report.stock.map(s=>[s.product,s]));
 const names = [...new Set([...products.keys(),...stocks.keys()])].sort();
 tableRows("products",names.map(name=>[productName(name),money(products.get(name)?.revenue||0),money(products.get(name)?.profit||0), (stocks.get(name)?.units||0)+" шт. · "+money(stocks.get(name)?.value||0)]),4,"Нет товаров за выбранный период.");
 tableRows("channels",report.groups.filter(g=>g.kind==="channel").map(g=>[g.name,money(g.revenue),money(expenses(g)),money(g.profit)]),4,"Нет продаж за выбранный период.");
 tableRows("receipts",report.receipts.map(r=>[r.id,r.date,productName(r.product),r.units,money(r.unitPrice),money(r.units*r.unitPrice)]),6,"Нет поступлений за выбранный период.");
 $("sales").replaceChildren(...(report.sales.length ? report.sales.map(s=>saleDetail(s,report.saleOrigins?.[s.id])) : [el("p","Нет продаж за выбранный период.")]));
 $("catalog").replaceChildren(...[...new Set([...productTitles.keys(),...names])].map(name=>{const option=el("option",productName(name));option.value=name;return option;}));
 const sources=report.sources||{};
 const coverage=sources.status||[];
 const changes=sources.changes||[];
 $("source-actions").hidden=!report.demo;
 tableRows("coverage",coverage.map(s=>[s.platform,s.account,s.from+" — "+s.to,s.received+" / "+s.expected,money(s.difference),s.complete?"Сверено":"Есть пропуск"]),6,"Отчеты площадок еще не загружены.");
 tableRows("source-changes",changes.map(s=>[s.key,s.date,s.asOf,s.previousRevision+" → "+s.revision,money(s.previousExpenses),money(s.expenses)]),6,"Корректировок пока нет.");
 $("status").textContent=report.demo ? "Деморежим · Fake API и ручные операции · общий склад" : "Локальный журнал · можно добавить операцию или загрузить демоданные";
 if(coverage.some(s=>!s.complete)) $("status").append(" · Есть пропуск источника, сохранены последние сверенные данные");
}
function syncExport() { $("export").disabled=!renderedQuery || saving || exporting; }
async function refresh() {
 const request = ++revision;
 const query={from:$("from").value,to:$("to").value,channel:$("channel").value};
 renderedQuery=null; syncExport();
 try {
  const report = await api("report?"+new URLSearchParams(query));
  if (revision===request) {
   feedback($("error"),""); display(report); renderedQuery={...query,revision:report.revision}; syncExport();
   if (report.unmapped?.length) $("status").append(" · Частичный отчет: "+report.unmapped.length+" SKU без привязки");
  }
 } catch(error) {
  if (revision===request) notifyFailure("Не удалось обновить отчет",error);
 }
}
for (const control of filters) control.addEventListener("change",refresh);
$("clear").onclick=()=>{for(const control of filters) control.value=""; void refresh();};
$("demo").onclick=async()=>{
 $("demo").disabled=true;
 try { await api("import",{}); filters.forEach(control=>control.value=""); await refresh(); }
 catch(error) {notifyFailure("Не удалось загрузить демоданные",error);}
 finally {$("demo").disabled=false;}
};
function toggleSale() {
 const active=form.kind.value==="sale";
 for(const label of root.querySelectorAll(".sale-only")) label.hidden=!active;
}
form.kind.onchange=toggleSale;
$("cancel").onclick=()=>{ if (!saving) dialog.close(); };
dialog.addEventListener("cancel",event=>{ if (saving) event.preventDefault(); });
dialog.addEventListener("close",()=>$("new").focus());
$("new").onclick=()=>{
 entry.reset();
 form.date.value=$("to").value || (demoMode ? "2026-12-07" : new Date().toLocaleDateString("sv-SE"));
 feedback($("entry-error"),"");
 toggleSale();
 dialog.showModal();
};
function parseMoney(input) {
 const raw=input.trim().replace(",",".");
 const m=/^(\d{1,8})(?:\.(\d{1,2}))?$/.exec(raw);
 if(!m) throw new MarketMessage("Введите сумму цифрами, максимум с двумя знаками после запятой");
 return 100*Number(m[1])+Number((m[2]||"").padEnd(2,"0"));
}
entry.onsubmit=async event=>{
 event.preventDefault();
 const submit=entry.querySelector('[type="submit"]');
 if(saving)return;
 try{
  const isSale=form.kind.value==="sale";
  const raw=form.product.value.trim();
  const product=new Map([["А","A"],["Б","B"],["а","A"],["б","B"],["a","A"],["b","B"]]).get(raw) || raw;
  const movement={
   kind:form.kind.value,date:form.date.value,product,units:Number(form.units.value),unitPrice:parseMoney(form.price.value),
   channel:isSale?form.channel.value:"",commission:isSale?parseMoney(form.commission.value):0,
   logistics:isSale?parseMoney(form.logistics.value):0,advertising:isSale?parseMoney(form.advertising.value):0
  };
  saving=true; syncExport();
  const fields=Array.from(entry.querySelectorAll("input, select, button"));
  for(const field of fields) field.disabled=true;
  submit.textContent="Сохраняю…";
  try {await api("movements",movement);}
  finally {for(const field of fields) field.disabled=false; submit.textContent="Сохранить";}
  if (($("from").value && movement.date<$("from").value)||($("to").value && movement.date>$("to").value)) {
   $("from").value=""; $("to").value="";
  }
  if (movement.channel && $("channel").value && $("channel").value!==movement.channel) $("channel").value="";
  dialog.close();
  await refresh();
  if (notify) notify("Операция записана","","ok");
  else $("status").append(" · Операция записана");
 }catch(error){feedback($("entry-error"), error instanceof MarketMessage ? error.message : "Не удалось сохранить операцию.");}
 finally{saving=false;syncExport();}
};
$("export").onclick=async()=>{
 if(!renderedQuery || saving || exporting)return;
 exporting=true;syncExport();
 try {
  const query={...renderedQuery,format:$("export-format").value.toLowerCase()};
  const native=window.go?.main?.App?.MarketsSaveManagementReport;
  if (native) {
   const filename=await native(query);
   if(filename && notify) notify("Отчет сохранен",filename,"ok");
  } else {
   const url=new URL("api/export/"+query.format,new URL(base,location.href));
   url.search=new URLSearchParams({from:query.from,to:query.to,channel:query.channel,revision:query.revision});
   const response=await fetch(url);
   if(!response.ok) throw new MarketMessage((await response.json()).error || "Не удалось выгрузить отчет");
   const href=URL.createObjectURL(await response.blob());
   const link=document.createElement("a");
   link.href=href;
   link.download="DVK-Markets."+query.format;
   link.click();
   setTimeout(()=>URL.revokeObjectURL(href),1000);
   $("status").textContent="Отчет выгружен";
  }
  feedback($("error"),"");
 } catch(error) {notifyFailure("Не удалось сохранить отчет",error);}
 finally {exporting=false;syncExport();}
};
for(const [id,mode] of [["revision","revision"],["gap","gap"]]) {
 const button=$(id);
 button.onclick=async()=>{
  $("revision").disabled=$("gap").disabled=true;
  try {
   await api("reconcile",{mode}); await refresh();
   if(notify) notify(mode==="revision"?"Данные сверены":"Есть пропуск источника",mode==="revision"?"Проверьте журнал корректировок":"Суммы сохранены по последней полной загрузке",mode==="revision"?"ok":"bad");
  }catch(error){notifyFailure("Не удалось сверить источники",error);}
  finally{$("revision").disabled=$("gap").disabled=false;}
 };
}
const catalogPanel=$("catalog-panel"), productForm=$("product-form"), bindingForm=$("binding-form");
const bindingStatus=$("binding-status"), bindingApply=$("binding-apply");
let listedProducts=[], pendingBinding=null;
function fillProductForm() {
 const p=listedProducts.find(row=>row.id===productForm.elements.id.value);
 productForm.elements.name.value=p?.name||"";
 productForm.elements.article.value=p?.article||"";
}
function resetBindingPreview() {
 pendingBinding=null;bindingApply.disabled=true;bindingStatus.textContent="";
}
function catalogOptions(select,options,label) {
 const old=select.value;
 const blank=el("option",label);blank.value="";
 select.replaceChildren(blank,...options.map(p=>{const option=el("option",p.name+" · "+p.article);option.value=p.id;return option;}));
 if(options.some(p=>p.id===old)) select.value=old;
}
async function refreshCatalog() {
 const catalog=await api("catalog");
 listedProducts=catalog.products;
 productTitles=new Map([...demoNames,...catalog.products.map(row=>[row.id,row.name])]);
 catalogOptions(productForm.elements.id,catalog.products,"Новый товар");
 catalogOptions(bindingForm.elements.product,catalog.products,"Выберите товар");
 fillProductForm();
 tableRows("bindings",catalog.bindings.map(b=>[b.platform,b.account,b.sku,productName(b.product)]),4,"Привязок пока нет.");
 $("unmapped").replaceChildren(...catalog.unmapped.map(u=>{
  const b=el("button","Привязать "+u.platform+" · "+u.sku);b.className="btn";b.type="button";
  b.onclick=()=>{bindingForm.elements.platform.value=u.platform;bindingForm.elements.account.value=u.account;bindingForm.elements.sku.value=u.sku;resetBindingPreview();bindingForm.elements.product.focus();};
  return b;
 }));
 const last=catalog.history.at(-1);
 $("binding-history").textContent=last ? "Последняя привязка: "+last.sku+" → "+productName(last.product)+" · операций в пересчете: "+last.affected : "";
}
catalogPanel.addEventListener("toggle",()=>{
 if(catalogPanel.open) refreshCatalog().catch(error=>notifyFailure("Не удалось открыть каталог",error));
});
productForm.elements.id.onchange=fillProductForm;
productForm.onsubmit=async event=>{
 event.preventDefault();
 const button=productForm.querySelector("button"); button.disabled=true;
 try {
  const fields=productForm.elements;
  const saved=await api("catalog/products",{id:fields.id.value,name:fields.name.value,article:fields.article.value});
  await refreshCatalog(); fields.id.value=saved.id; fillProductForm();
  await refresh(); if(notify) notify("Товар сохранен",saved.name,"ok");
 } catch(error){notifyFailure("Не удалось сохранить товар",error);}
 finally {button.disabled=false;}
};
bindingForm.addEventListener("input",resetBindingPreview);
bindingForm.onsubmit=async event=>{
 event.preventDefault();
 try {
  const fields=bindingForm.elements;
  const preview=await api("catalog/preview",{platform:fields.platform.value,account:fields.account.value,sku:fields.sku.value,product:fields.product.value});
  pendingBinding={platform:preview.platform,account:preview.account,sku:preview.sku,product:preview.product,previous:preview.previous};
  bindingStatus.textContent="Будет затронуто операций: "+preview.affected+(preview.previous?" · прежний товар: "+productName(preview.previous):"");
  bindingApply.disabled=false;
 }catch(error){notifyFailure("Не удалось подготовить привязку",error);}
};
bindingApply.onclick=async()=>{
 if(!pendingBinding)return;
 bindingApply.disabled=true;
 try {
  await api("catalog/bindings",pendingBinding);
  resetBindingPreview(); await refreshCatalog(); await refresh();
  if(notify) notify("Привязка сохранена","","ok");
 }catch(error){resetBindingPreview();notifyFailure("Не удалось сохранить привязку",error);}
};
void refresh();
};
const standaloneReport = document.querySelector("body.market-ledger-page .market-ledger");
if (standaloneReport) window.mountMarketReport(standaloneReport, "./");
