const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const vm = require("node:vm");

const assets = process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets");
const view = { window: {} };
vm.runInNewContext(fs.readFileSync(path.join(assets, "quotaall.js"), "utf8"), view);
const { mergeQuotas } = view.window;

test("organization budgets are added once per organization and type", () => {
  const window = (name, sharedBudget, amount, limit) => ({ name, sharedBudget, amount, limit, unit: "USD" });
  const old = { asOf: "2026-12-01T00:00:00Z", windows: [window("API · Month", "org-one", 0.8, 15), window("Month", "org-one", 3, 150)] };
  const next = { asOf: "2026-12-02T00:00:00Z", windows: [window("API · Month", "org-one", 1.31, 15)] };
  const other = { asOf: next.asOf, windows: [window("API · Month", "org-two", 2, 20)] };
  const unknown = { asOf: next.asOf, windows: [window("API · Month", "", 2, 20)] };
  const api = (rows) => mergeQuotas(rows).windows.find((item) => item.name === "API · Month");
  for (const rows of [[old, next], [next, old]]) {
    assert.equal(api(rows).limit, 15);
    assert.equal(api(rows).amount, 1.31);
    assert.equal(mergeQuotas(rows).windows.find((item) => item.name === "Month").limit, 150);
  }
  assert.equal(api([old, next, other]).limit, 35);
  assert.equal(api([old, next, unknown]), undefined);
});
