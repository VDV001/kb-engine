package phonepage_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/phonepage"
)

const choicePanelCheck = `
import assert from "node:assert/strict";
import fs from "node:fs";

const { bindChoicePanel } = await import("data:text/javascript;base64," +
  Buffer.from(fs.readFileSync(0)).toString("base64"));
const element = () => ({
  hidden: true,
  listeners: new Map(),
  attributes: new Map(),
  addEventListener(kind, fn) { this.listeners.set(kind, fn); },
  setAttribute(key, value) { this.attributes.set(key, value); },
  contains(node) { return node === this || node.parent === this; },
  focus() { this.focused = true; },
});
const doc = element(), panel = element(), model = element(), sources = element();
let painted = 0;
const close = bindChoicePanel(doc, panel, [model, sources], () => { painted++; });
const tap = node => {
  const event = { target: node };
  node.listeners?.get("click")?.(event);
  doc.listeners.get("click")?.(event);
};

tap(sources);
assert.equal(panel.hidden, false);
assert.equal(sources.attributes.get("aria-expanded"), "true");
tap({ parent: panel });
assert.equal(panel.hidden, false, "choosing a source keeps the panel open");
tap({});
assert.equal(panel.hidden, true, "tapping elsewhere dismisses the panel");
assert.equal(model.attributes.get("aria-expanded"), "false");
tap(sources);
tap(sources);
assert.equal(panel.hidden, true, "second tap on the trigger dismisses the panel");
tap(model);
doc.listeners.get("keydown")?.({ key: "Escape", preventDefault() {} });
assert.equal(panel.hidden, true);
assert.equal(model.focused, true);
tap(model);
close();
assert.equal(panel.hidden, true);
assert.equal(painted, 4);
`

func TestChoicePanelDismissal(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("нет node: поведение выбора источников не проверено")
	}
	asset := get(phonepage.Handler(), "/m/choicepanel.js")
	if asset.Code != 200 {
		t.Fatalf("choice panel asset: HTTP %d", asset.Code)
	}
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", choicePanelCheck)
	cmd.Stdin = strings.NewReader(asset.Body.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
