const assert = require("node:assert/strict");
const test = require("node:test");
const { initConnectionDraftCheck } = require("./frontend/connectiondraft.js");

function fixture(probe) {
  const check = Object.assign(new EventTarget(), { disabled: false });
  const save = { disabled: false };
  const classes = new Set();
  const note = {
    textContent: "",
    classList: {
      add: value => classes.add(value),
      remove: (...values) => values.forEach(value => classes.delete(value)),
    },
  };
  const form = Object.assign(new EventTarget(), {
    reportValidity: () => true,
    querySelector: selector => ({
      "[data-draft-check]": check,
      "[type=submit]": save,
      '[role="status"]': note,
    })[selector],
  });
  initConnectionDraftCheck(form, probe, () => ({}), () => {});
  return { check, save, form, note, classes };
}

const click = check => check.dispatchEvent(new Event("click"));
const tick = () => new Promise(resolve => setImmediate(resolve));

test("draft check reports failure and clears it on new credentials", async () => {
  const f = fixture(async () => ({ ok: false, note: "fixture rejected" }));
  click(f.check);
  await tick();
  assert.equal(f.note.textContent, "fixture rejected");
  assert(f.classes.has("bad"));
  f.form.dispatchEvent(new Event("input"));
  assert.equal(f.note.textContent, "");
  assert.equal(f.classes.size, 0);
});

test("in-flight check locks the save action and ignores replies after an edit", async () => {
  let complete;
  let calls = 0;
  const f = fixture(() => {
    calls++;
    return new Promise(resolve => { complete = resolve; });
  });
  click(f.check);
  assert(f.check.disabled && f.save.disabled);
  click(f.check);
  assert.equal(calls, 1);
  f.form.dispatchEvent(new Event("input"));
  complete({ ok: true, note: "stale fixture success" });
  await tick();
  assert.equal(f.note.textContent, "");
  assert.equal(f.classes.size, 0);
  assert(!f.check.disabled && !f.save.disabled);
});

test("reset invalidates a late reply and thrown checks return red status", async () => {
  let reject;
  const f = fixture(() => new Promise((_, no) => { reject = no; }));
  click(f.check);
  f.form.dispatchEvent(new Event("reset"));
  reject(new Error("synthetic transport error"));
  await tick();
  assert.equal(f.note.textContent, "");
  click(f.check);
  reject(new Error("synthetic transport error"));
  await tick();
  assert(f.classes.has("bad"));
  assert(!f.save.disabled);
});
