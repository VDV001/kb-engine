"use strict";
window.mountMarketReport = function(root, base, notify) {
const $ = id => root.querySelector('[id="ml-'+id+'"]');
const filters = [$("from"), $("to"), $("channel"), $("account-filter"), $("product-filter")];
const entry = $("entry"), dialog = $("operation");
if (!(entry instanceof HTMLFormElement) || !(dialog instanceof HTMLDialogElement)) throw new Error("Missing market operations form");
const form = entry.elements;
const price = new Intl.NumberFormat("ru-RU",{style:"currency",currency:"RUB",maximumFractionDigits:2,minimumFractionDigits:0});
const number = new Intl.NumberFormat("ru-RU",{maximumFractionDigits:2});
let revision = 0, demoMode = false, renderedQuery = null, saving = false, exporting = false, editing = null, ledgerMode = "manual";
const money = value => price.format(value / 100);
const demoNames = new Map([["A","Товар А"],["B","Товар Б"]]);
let productTitles = new Map(demoNames);
const productName = name => productTitles.get(name) || name;
const warehouseName = name => !name || name==="shared" ? "Общий склад" : name;
function el(tag,text) {
 const e = document.createElement(tag);
 if (text !== undefined) e.textContent = text;
 return e;
}
function tableRows(id,rows,span,message) {
 const target = $(id);
 const tr = rows.map(row => {
  const t = el("tr");
  t.append(...row.map(value => {
   if(value instanceof Node){const cell=el("td");cell.append(value);return cell;}
   return el("td",value);
  }));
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
function profitText(row, sourceGaps=[]) {
 const sourceIncomplete=sourceGaps.some(account=>row?.kind!=="channel"||account.startsWith(row.name+"/"));
 return row?.unknownCostUnits || sourceIncomplete ? "Расчет неполный" : money(row?.profit || 0);
}
function knownCostText(value, unknownUnits) {
 return unknownUnits ? money(value)+" по известным партиям" : money(value);
}
function saleDetail(s, origin, editable) {
 const details = el("details"); details.className = "ml-sale";
 const caption = el("summary",s.date+" · "+s.channel+" · "+productName(s.product)+" · "+s.units+" шт.");
 const profit = el("span",profitText(s)); profit.className = "amount"; caption.append(profit);
 const summary = el("p","Выручка "+money(s.revenue)+" · FIFO "+knownCostText(s.cost,s.unknownCostUnits)+" · комиссия "+money(s.commission)+" · логистика "+money(s.logistics)+" · реклама "+money(s.advertising));
 const list = el("ul"); list.className = "ml-lots";
 for (const a of s.allocations) list.append(el("li",a.unknownCost ? "Себестоимость неизвестна для "+a.units+" шт. Добавьте недостающее поступление на дату продажи или раньше." : "Партия "+a.receiptId+" от "+a.date+": "+a.units+" × "+money(a.unitPrice)+" = "+money(a.units*a.unitPrice)));
 details.append(caption,summary,list);
 if(origin) details.append(el("p","Источник "+origin.externalKey+" · "+origin.sku.account+" / "+origin.sku.sku
  +" · начисление "+(origin.accruedOn||"—")+" · выплата "+(origin.paidOn||"—")+" · версия "+(origin.version||1)));
 if(editable) details.append(editButton(s.id));
 return details;
}
function returnDetail(r) {
 const details=el("details");details.className="ml-sale";
 const line=el("summary",r.date+" · Возврат · "+r.channel+" · "+productName(r.product)+" · "+r.units+" шт.");
 const amount=el("span",r.restockDisposition==="sellable" ? profitText(r) : money(r.profit));amount.className="amount";line.append(amount);
 const explanation=el("p","Продажа №"+r.originalSaleId+" · "+warehouseName(r.warehouse)+" · возвращено "+money(-r.revenue)
  +" · исходная себестоимость "+knownCostText(r.originalCost,r.unknownCostUnits)+" · "+(r.restockDisposition==="sellable"?"товар снова в остатках":"товар не вернулся в доступный остаток"));
 details.append(line,explanation);
 if(r.unknownCostUnits) details.append(el("p","Себестоимость неизвестна для "+r.unknownCostUnits+" шт. из исходной продажи."));
 return details;
}
async function api(path,data,mode=ledgerMode) {
 const opts = data===undefined ? {} : {method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(data)};
 try {
  const url=new URL("api/"+path,new URL(base,location.href));
  if(mode==="demo") url.searchParams.set("mode","demo");
  const response = await fetch(url,opts);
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
function editButton(id) {
 const button=el("button","Исправить");button.type="button";button.className="btn";
 button.onclick=()=>void openEdit(id);
 return button;
}
function describeInput(input) {
 return input.date+" · "+productName(input.product)+" · "+input.units+" шт. × "+money(input.unitPrice);
}
function displayOptions(select,options,emptyLabel) {
 const previouslySelected=select.value;
 const first=el("option",emptyLabel);first.value="";
 select.replaceChildren(first,...options.map(([value,label])=>{const option=el("option",label);option.value=value;return option;}));
 if(options.some(([value])=>value===previouslySelected)) select.value=previouslySelected;
}
function display(report) {
 demoMode = report.demo;
 $("manual").hidden=ledgerMode!=="demo";
 productTitles = new Map([...demoNames,...(report.products||[]).map(row=>[row.id,row.name])]);
 displayOptions($("account-filter"),(report.accounts||[]).map(name=>[name,name==="manual"?"Ручной учет":name]),"Все кабинеты");
 displayOptions($("product-filter"),(report.products||[]).map(row=>[row.id,row.name]),"Все товары");
 const total = report.groups.find(g=>g.kind==="total");
 const expenses = g => g.commission+g.logistics+g.advertising+(g.unallocated||0);
 const stockGap=report.stock.reduce((sum,row)=>sum+(row.unknownCostUnits||0),0);
 $("revenue").textContent=money(total.revenue);
 $("cost").textContent=money(total.cost);
 $("cost-hint").textContent=total.unknownCostUnits ? "Известная часть FIFO. Нет стоимости для "+total.unknownCostUnits+" шт. в операциях." : "Списано из закупочных партий";
 $("expenses").textContent=money(expenses(total));
 const sourceGaps=report.sourceGaps||[];
 $("profit").textContent=profitText(total,sourceGaps);
 $("stock").textContent=money(report.stock.reduce((sum,row)=>sum+row.value,0));
 $("expense-detail").textContent = "Комиссия "+money(total.commission)+" · логистика "+money(total.logistics)+" · реклама "+money(total.advertising)+(total.unallocated?" · без товара "+money(total.unallocated):"");
 $("units").textContent = "Продано "+total.soldUnits+" шт."+(total.returnedUnits?" · возвраты "+total.returnedUnits+" шт. на "+money(total.returnedRevenue):"");
 $("margin").textContent = sourceGaps.length ? "Есть пропуски в отчетах: "+sourceGaps.join(", ") : total.unknownCostUnits ? "Маржа появится после уточнения FIFO" : total.revenue ? "Маржинальность "+number.format(100*total.profit/total.revenue)+"%" : "Маржинальность — без выручки";
 $("stock-hint").textContent = report.stock.reduce((sum,row)=>sum+row.units,0)+" шт. · все склады"+(stockGap ? " · стоимость неизвестна для "+stockGap+" шт." : "");
 const products = new Map(report.groups.filter(g=>g.kind==="product").map(g=>[g.name,g]));
 const stocks=new Map();
 for(const row of report.stock) {
  const v=stocks.get(row.product)||{units:0,value:0,unknownCostUnits:0};
  stocks.set(row.product,{units:v.units+row.units,value:v.value+row.value,unknownCostUnits:v.unknownCostUnits+(row.unknownCostUnits||0)});
 }
 const names = [...new Set([...products.keys(),...stocks.keys()])].sort();
 tableRows("products",names.map(name=>{const s=stocks.get(name);return [productName(name),money(products.get(name)?.revenue||0),profitText(products.get(name),sourceGaps),(s?.units||0)+" шт. · "+knownCostText(s?.value||0,s?.unknownCostUnits)];}),4,"Нет товаров за выбранный период.");
 tableRows("channels",report.groups.filter(g=>g.kind==="channel").map(g=>[g.name,money(g.revenue),money(expenses(g)),profitText(g,sourceGaps)]),4,"Нет продаж за выбранный период.");

 const unallocated=report.charges||[];
 $("unallocated-panel").hidden=!unallocated.length;
 tableRows("unallocated",unallocated.map(c=>[c.date,c.channel,c.description,money(c.otherExpense)]),4,"Расходов без товара нет.");
 tableRows("warehouses",report.stock.map(row=>[warehouseName(row.warehouse),productName(row.product),row.units,knownCostText(row.value,row.unknownCostUnits)]),4,"Нет остатков.");
 tableRows("receipts",report.receipts.map(r=>[r.id,r.date,productName(r.product),r.units,money(r.unitPrice),money(r.units*r.unitPrice),report.editable?.[r.id]?editButton(r.id):""]),7,"Нет поступлений за выбранный период.");
 const journal=[
  ...report.sales.map(s=>({date:s.date,id:s.id,node:saleDetail(s,report.saleOrigins?.[s.id],report.editable?.[s.id])})),
  ...(report.returns||[]).map(r=>({date:r.date,id:r.id,node:returnDetail(r)}))
 ].sort((a,b)=>a.date.localeCompare(b.date)||a.id-b.id);
 $("sales").replaceChildren(...(journal.length ? journal.map(row=>row.node) : [el("p","Нет продаж и возвратов за выбранный период.")]));
 $("warehouse-list").replaceChildren(...[...new Set(report.stock.map(row=>row.warehouse).filter(s=>s&&s!=="shared"))].map(name=>{const option=el("option",name);option.value=name;return option;}));
 $("catalog").replaceChildren(...[...new Set([...productTitles.keys(),...names])].map(name=>{const option=el("option",productName(name));option.value=name;return option;}));
 tableRows("manual-corrections",(report.corrections||[]).map(a=>[a.id,a.revision,a.reason,describeInput(a.previous),describeInput(a.current)]),5,"Исправлений пока нет.");
 const sources=report.sources||{};
 const coverage=sources.status||[];
 const changes=sources.changes||[];
 $("source-actions").hidden=!report.demo;
 tableRows("coverage",coverage.map(s=>[s.platform,s.account,s.from+" — "+s.to,s.received+" / "+s.expected,money(s.difference),s.complete?"Сверено":"Есть пропуск"]),6,"Отчеты площадок еще не загружены.");
 tableRows("source-changes",changes.map(s=>[s.key,s.date,s.asOf,s.originalSaleId ? "Поздний возврат по продаже №"+s.originalSaleId : s.previousRevision+" → "+s.revision,s.originalSaleId ? "—" : money(s.previousExpenses),s.originalSaleId ? "—" : money(s.expenses)]),6,"Корректировок пока нет.");
 $("status").textContent=report.demo ? "Деморежим · Fake API и ручные операции · общий склад" : "Локальный журнал · можно добавить операцию или загрузить демоданные";
 if(coverage.some(s=>!s.complete)) $("status").append(" · По неполному кабинету показана последняя сверенная версия");
}
function syncExport() { $("export").disabled=!renderedQuery || saving || exporting; }
async function refresh() {
 const request = ++revision;
 const query={mode:ledgerMode,from:$("from").value,to:$("to").value,channel:$("channel").value,account:$("account-filter").value,product:$("product-filter").value};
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
for(const [button,section] of [["go-operations","operations"],["go-catalog","catalog-panel"],["go-sources","sources-panel"]]){
 $(button).onclick=()=>{
  const target=$(section);
  if(target instanceof HTMLDetailsElement) target.open=true;
  target.scrollIntoView({block:"start"});
  const focusTarget=target.querySelector("summary") || target;
  focusTarget.focus({preventScroll:true});
 };
}
for (const control of filters) control.addEventListener("change",refresh);
$("clear").onclick=()=>{for(const control of filters) control.value=""; void refresh();};
$("demo").onclick=async()=>{
 $("demo").disabled=true;
 try { const imported=await api("import",{}); ledgerMode=imported.mode || "manual"; filters.forEach(control=>control.value=""); await refresh(); }
 catch(error) {notifyFailure("Не удалось загрузить демоданные",error);}
 finally {$("demo").disabled=false;}
};
$("manual").onclick=async()=>{
 ledgerMode="manual";filters.forEach(control=>control.value="");
 await refresh();
 if ($("catalog-panel").open) await refreshCatalog().catch(error=>notifyFailure("Не удалось открыть каталог",error));
};
let eligibleReturns=[], movementMode="manual";
function toggleKind() {
 const isSale=form.kind.value==="sale", isReturn=form.kind.value==="return", isCharge=form.kind.value==="charge";
 for(const label of root.querySelectorAll(".sale-only")) label.hidden=!isSale;
 for(const label of root.querySelectorAll(".return-only")) label.hidden=!isReturn;
 for(const label of root.querySelectorAll(".non-return")) label.hidden=isReturn||isCharge;
 for(const label of root.querySelectorAll(".charge-only")) label.hidden=!isCharge;
 for(const label of root.querySelectorAll(".channel-only")) label.hidden=!isSale&&!isCharge;
 for(const label of root.querySelectorAll(".stock-only")) label.hidden=isCharge;
 form.product.required=!isReturn&&!isCharge;
 form.price.required=!isReturn&&!isCharge;
 form.otherExpense.required=isCharge;
 form.description.required=isCharge;
 form.saleId.required=isReturn;
 form.units.max=isReturn ? String(eligibleReturns.find(order=>String(order.id)===form.saleId.value)?.remaining||1) : "1000000";
}
async function loadReturnOptions() {
 const select=form.saleId;
 select.disabled=true;
 try {
  const mode=movementMode;
  const orders=await api("return-options",undefined,mode);
  if(mode!==movementMode || form.kind.value!=="return")return;
  eligibleReturns=orders;
  const hint=el("option",eligibleReturns.length?"Выберите продажу":"Нет доступных продаж");
  hint.value="";
  select.replaceChildren(hint,...eligibleReturns.map(order=>{
   const option=el("option","№"+order.id+" · "+order.date+" · "+productName(order.product)+" · "+order.channel+" · до "+order.remaining+" шт.");
   option.value=order.id;return option;
  }));
 }catch(error){notifyFailure("Не удалось получить продажи для возврата",error);}
 finally{select.disabled=false;}
}
form.kind.onchange=()=>{toggleKind();if(form.kind.value==="return") void loadReturnOptions();};
form.saleId.onchange=toggleKind;
$("cancel").onclick=()=>{ if (!saving) dialog.close(); };
dialog.addEventListener("cancel",event=>{ if (saving) event.preventDefault(); });
dialog.addEventListener("close",()=>$("new").focus());
function setEditContext(current) {
 editing=current;
 $("operation-title").textContent=current?"Исправить операцию №"+current.id:"Новая операция";
 form.kind.disabled=!!current;
 $("edit-reason").hidden=!current;
 form.reason.required=!!current;
}
$("new").onclick=()=>{
 movementMode=ledgerMode; eligibleReturns=[];
 entry.reset(); setEditContext(null);
 form.date.value=$("to").value || (demoMode ? "2026-12-07" : new Date().toLocaleDateString("sv-SE"));
 feedback($("entry-error"),"");
 toggleKind(); dialog.showModal();
};
async function openEdit(id) {
 try{
  const mode=ledgerMode;
  const movement=await api("movements/"+id,undefined,mode);
  if(dialog.open)return;
  movementMode=mode; eligibleReturns=[];
  entry.reset();setEditContext(movement);
  const input=movement.input;
  for(const field of ["kind","date","product","units","warehouse","channel"]) if(input[field])form[field].value=input[field];
  form.price.value=String(input.unitPrice/100);
  for(const field of ["commission","logistics","advertising"])form[field].value=String(input[field]/100);
  feedback($("entry-error"),"");
  toggleKind();dialog.showModal();
 }catch(error){notifyFailure("Не удалось открыть операцию",error);}
}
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
  const isSale=form.kind.value==="sale", isReturn=form.kind.value==="return", isCharge=form.kind.value==="charge";
  const raw=form.product.value.trim();
  const product=new Map([["А","A"],["Б","B"],["а","A"],["б","B"],["a","A"],["b","B"]]).get(raw) || raw;
  const prior=eligibleReturns.find(order=>String(order.id)===form.saleId.value);
  if(isReturn&&!prior)throw new MarketMessage("Выберите исходную продажу");
  const movement={
   kind:form.kind.value,date:form.date.value,product:isCharge?"":isReturn?prior.product:product,
   units:isCharge?0:Number(form.units.value),unitPrice:isReturn||isCharge?0:parseMoney(form.price.value),
   warehouse:isReturn?prior.warehouse:form.warehouse.value.trim(),
   channel:isReturn?prior.channel:(isSale||isCharge)?form.channel.value:"",commission:isSale?parseMoney(form.commission.value):0,
   logistics:isSale?parseMoney(form.logistics.value):0,advertising:isSale?parseMoney(form.advertising.value):0,
   originalSaleId:isReturn?prior.id:0,restockDisposition:isReturn?form.restock.value:"",
   otherExpense:isCharge?parseMoney(form.otherExpense.value):0,description:isCharge?form.description.value:""
  };
  const mode=movementMode;
  saving=true; syncExport();
  const fields=Array.from(entry.querySelectorAll("input, select, button"));
  for(const field of fields) field.disabled=true;
  submit.textContent="Сохраняю…";
  try {
   if(editing) await api("movements/"+editing.id,{input:movement,revision:editing.revision,reason:form.reason.value},mode);
   else await api("movements",movement,mode);
  }
  finally {for(const field of fields) field.disabled=false; form.kind.disabled=!!editing; submit.textContent="Сохранить";}
  if (mode!==ledgerMode) {
   dialog.close();
   if (notify) notify("Операция записана",mode==="demo"?"в деможурнал":"в ручной журнал","ok");
   return;
  }
  if (($("from").value && movement.date<$("from").value)||($("to").value && movement.date>$("to").value)) {
   $("from").value=""; $("to").value="";
  }
  if (movement.channel && $("channel").value && $("channel").value!==movement.channel) $("channel").value="";
  if ($("product-filter").value && $("product-filter").value!==movement.product) $("product-filter").value="";
  if ($("account-filter").value && $("account-filter").value!=="manual") $("account-filter").value="";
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
  const query={...renderedQuery,mode:ledgerMode,format:$("export-format").value.toLowerCase()};
  const native=window.go?.main?.App?.MarketsSaveManagementReport;
  if (native) {
   const filename=await native(query);
   if(filename && notify) notify("Отчет сохранен",filename,"ok");
  } else {
   const url=new URL("api/export/"+query.format,new URL(base,location.href));
   url.search=new URLSearchParams({mode:query.mode,from:query.from,to:query.to,channel:query.channel,account:query.account,product:query.product,revision:query.revision});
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
   if(notify) notify(mode==="revision"?"Данные сверены":"Есть пропуск источника",mode==="revision"?"Проверьте журнал корректировок":"Последний полный итог сохранен для неполного кабинета",mode==="revision"?"ok":"bad");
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
const ozonLineLabels={sale:"Продажа или возврат выручки",commission:"Вознаграждение Ozon",service:"Услуга",rest:"Разница с итогом источника"};
const ozonChangeLabels={added:"Добавлено",revised:"Изменено",removed:"Исключено из сверенного отчета"};
function exactRubles(value) {
 const cents=BigInt(value), amount=cents<0n?-cents:cents;
 return (cents<0n?"−":"")+number.format(amount/100n)+","+String(amount%100n).padStart(2,"0")+" ₽";
}
function ozonOperation(op) {
 const detail=el("details"), caption=el("summary",op.unit?op.id+" · "+op.unit:op.id), lines=el("ul");
 for(const line of op.lines||[]) {
  const fields=[ozonLineLabels[line.kind]||line.kind,line.sku&&"SKU "+line.sku,line.typeId&&"код "+line.typeId,line.units&&line.units+" шт.",exactRubles(line.amount)];
  lines.append(el("li",fields.filter(Boolean).join(" · ")));
 }
 detail.append(caption,lines);
 return detail;
}
function showOzonJournal(view) {
 $("ozon-journal-result").hidden=!view.confirmed;
 if(!view.confirmed) {$("ozon-journal-status").textContent="За эту дату данные еще не загружены.";return;}
 $("ozon-journal-status").textContent="Сверено по API · итог Ozon "+exactRubles(view.controlTotal)+
  " · в журнале "+exactRubles(view.total)+" · "+new Date(view.checkedAt).toLocaleString("ru-RU");
 tableRows("ozon-journal-rows",(view.operations||[]).map(op=>[ozonOperation(op),op.unit||"—",op.revision,exactRubles(op.total)]),4,"Ozon подтвердил, что начислений за этот день нет.");
 const changes=view.changes||[];
 $("ozon-journal-changes").hidden=changes.length===0;
 tableRows("ozon-journal-history",changes.slice().reverse().map(c=>[
  c.id,ozonChangeLabels[c.kind]+" · "+new Date(c.at).toLocaleString("ru-RU"),exactRubles(c.previous),exactRubles(c.current),
 ]),4,"Изменений нет.");
}
async function setupOzonJournal(app) {
 if(typeof app?.MarketsManagementOzonAccounts!=="function"||typeof app.MarketsManagementOzonJournal!=="function")return;
 const sourceForm=$("ozon-journal-form"), {account,day}=sourceForm.elements, submit=sourceForm.querySelector("button[type=submit]");
 const yesterday=new Date(); yesterday.setDate(yesterday.getDate()-1);
 day.value=yesterday.toLocaleDateString("sv-SE");
 $("ozon-journal").hidden=false;
 let seq=0, accountsSeq=0;
 const pendingBySelection=new Map();
 async function load(refresh) {
  const request=++seq;
  feedback($("ozon-journal-error"),"");
  if(!account.value||!day.value){$("ozon-journal-result").hidden=true;$("ozon-journal-status").textContent="Выберите кабинет и дату начисления.";submit.disabled=false;return;}
  if(!refresh) $("ozon-journal-result").hidden=true;
  submit.disabled=true;
  $("ozon-journal-status").textContent=refresh?"Получаю начисления Ozon…":"Проверяю локальный журнал…";
  try {
   const selection={account:account.value,day:day.value};
   const key=JSON.stringify(selection);
   let pending=pendingBySelection.get(key);
   if(refresh&&!pending) {
    pending=app.MarketsManagementOzonJournal({...selection,refresh:true}).finally(()=>pendingBySelection.delete(key));
    pendingBySelection.set(key,pending);
   }
   if(!refresh&&pending) await pending.catch(()=>{});
   if(request!==seq)return;
   const view=await (refresh?pending:app.MarketsManagementOzonJournal({...selection,refresh:false}));
   if(request===seq)showOzonJournal(view);
  } catch(error) {
   if(request!==seq)return;
   const message=typeof error==="string"?error:error?.message||"Повторите загрузку.";
   $("ozon-journal-status").textContent=$("ozon-journal-result").hidden?"Сверка за эту дату не подтверждена.":"Показана последняя сверенная версия.";
   feedback($("ozon-journal-error"),message);
   if(notify)notify("Не удалось прочитать начисления",message,"bad");
  } finally {if(request===seq)submit.disabled=false;}
 }
 async function loadAccounts() {
  const request=++accountsSeq;
  try {
   const accounts=await app.MarketsManagementOzonAccounts();
   if(request!==accountsSeq)return;
   const selected=account.value;
   displayOptions(account,accounts.map(c=>[c.id,c.name]),"Выберите кабинет Ozon");
   account.value=accounts.some(c=>c.id===selected)?selected:accounts[0]?.id||"";
   if(!account.value) {
    ++seq;
    submit.disabled=true;
    $("ozon-journal-result").hidden=true;
    feedback($("ozon-journal-error"),"");
    $("ozon-journal-status").textContent="Добавьте или включите кабинет Ozon Seller в настройках подключений.";
    return;
   }
   await load(false);
  } catch {
   if(request===accountsSeq)feedback($("ozon-journal-error"),"Не удалось прочитать список кабинетов Ozon.");
  }
 }
 root.addEventListener("market-report-open",()=>void loadAccounts());
 sourceForm.addEventListener("change",()=>void load(false));
 sourceForm.addEventListener("submit",event=>{event.preventDefault();void load(true);});
 await loadAccounts();
}
void setupOzonJournal(window.go?.main?.App);
void refresh();
};
const standaloneReport = document.querySelector("body.market-ledger-page .market-ledger");
if (standaloneReport) window.mountMarketReport(standaloneReport, "./");
