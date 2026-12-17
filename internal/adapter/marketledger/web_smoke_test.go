package marketledger

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWebPanelKeepsDemoAndManualRequestsSeparate(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires Node.js")
	}
	const script = `
const assert=require("node:assert/strict");
const fs=require("node:fs");
const vm=require("node:vm");
class Element {
 constructor(){this.value="";this.elements={id:new ElementInput(),warehouse:new ElementInput(),channel:new ElementInput(),reason:new ElementInput(),date:new ElementInput(),kind:new ElementInput(),saleId:new ElementInput(),product:new ElementInput(),price:new ElementInput(),units:new ElementInput(),otherExpense:new ElementInput(),description:new ElementInput()};}
 addEventListener(){}
 append(){}
 replaceChildren(){}
}
class ElementInput {constructor(){this.value="";}}
class Form extends Element {reset(){} querySelector(){return new Element();} querySelectorAll(){return [];}}
class Dialog extends Element {showModal(){} close(){}}
const nodes=new Map();
const root={querySelectorAll(){return [];},querySelector(q){if(!nodes.has(q))nodes.set(q,q.includes("entry")?new Form():q.includes("operation")?new Dialog():new Element());return nodes.get(q);}};
const urls=[];
let finishImport;
const payload={groups:[{kind:"total",revenue:0,cost:0,profit:0,commission:0,logistics:0,advertising:0,soldUnits:0}],stock:[],receipts:[],sales:[],returns:[],revision:"proof"};
const context={window:{},document:{querySelector(){return null;},createElement(){return new Element();}},HTMLFormElement:Form,HTMLDialogElement:Dialog,
 location:{href:"http://example.test/market-report/"}, URL, URLSearchParams, console:{warn(){}},fetch:async(url)=>{urls.push(url.href);
 if(url.pathname.endsWith("/import")) await new Promise(resolve=>{finishImport=resolve;});
 return {ok:true,json:async()=>url.pathname.endsWith("/import")?{ok:true,mode:"demo"}:payload};}};
vm.runInNewContext(fs.readFileSync(process.argv[1],"utf8"),context);
const idle=()=>new Promise(resolve=>setImmediate(resolve));
(async()=>{
 context.window.mountMarketReport(root,"/market-report/");
 await idle();
 assert.match(urls[0]||"",/api\/report\?/);
 const importing=root.querySelector('[id="ml-demo"]').onclick();
 root.querySelector('[id="ml-new"]').onclick();
 const form=root.querySelector('[id="ml-entry"]');
 form.elements.kind.value="receipt";
 form.elements.product.value="A";
 form.elements.price.value="100";
 form.elements.units.value="1";
 finishImport();
 await importing;
 assert.match(urls.at(-1),/mode=demo/);
 assert.equal(root.querySelector('[id="ml-manual"]').hidden,false);
 await form.onsubmit({preventDefault(){}});
 const write=urls.find(url=>new URL(url).pathname.endsWith("/movements"));
 assert.ok(write,"receipt must be saved");
 assert.notEqual(new URL(write).searchParams.get("mode"),"demo");

 await root.querySelector('[id="ml-manual"]').onclick();
 assert.match(urls.at(-1),/mode=manual/);
 assert.equal(root.querySelector('[id="ml-manual"]').hidden,true);
})().catch(err=>{console.error(err);process.exitCode=1;});
`
	// resolve from the package directory; Node only reads the embedded client.
	cmd := exec.CommandContext(t.Context(), node, "-e", script, filepath.Join("web", "app.js"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("market web smoke: %v\n%s", err, out)
	}
}
