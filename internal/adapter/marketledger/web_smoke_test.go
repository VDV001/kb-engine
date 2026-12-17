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
 constructor(){this.value="";this.elements={id:new ElementInput(),kind:new ElementInput(),saleId:new ElementInput(),product:new ElementInput(),price:new ElementInput(),units:new ElementInput(),otherExpense:new ElementInput(),description:new ElementInput()};}
 addEventListener(){}
 append(){}
 replaceChildren(){}
}
class ElementInput {constructor(){this.value="";}}
class Form extends Element {}
class Dialog extends Element {}
const nodes=new Map();
const root={querySelector(q){if(!nodes.has(q))nodes.set(q,q.includes("entry")?new Form():q.includes("operation")?new Dialog():new Element());return nodes.get(q);}};
const urls=[];
const payload={groups:[{kind:"total",revenue:0,cost:0,profit:0,commission:0,logistics:0,advertising:0,soldUnits:0}],stock:[],receipts:[],sales:[],returns:[],revision:"proof"};
const context={window:{},document:{querySelector(){return null;},createElement(){return new Element();}},HTMLFormElement:Form,HTMLDialogElement:Dialog,
 location:{href:"http://example.test/market-report/"}, URL, URLSearchParams, console:{warn(){}},fetch:async(url)=>{urls.push(url.href);
 return {ok:true,json:async()=>url.pathname.endsWith("/import")?{ok:true,mode:"demo"}:payload};}};
vm.runInNewContext(fs.readFileSync(process.argv[1],"utf8"),context);
const idle=()=>new Promise(resolve=>setImmediate(resolve));
(async()=>{
 context.window.mountMarketReport(root,"/market-report/");
 await idle();
 assert.match(urls[0]||"",/api\/report\?/);
 await root.querySelector('[id="ml-demo"]').onclick();
 assert.match(urls.at(-1),/mode=demo/);
 assert.equal(root.querySelector('[id="ml-manual"]').hidden,false);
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
