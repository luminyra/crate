import assert from "node:assert/strict";
import { test } from "node:test";

import { amountOf, sizes, spans, totalOf } from "./units.ts";

test("a total is written in the largest unit that says it exactly", () => {
  assert.deepEqual(amountOf(10 * 1024 ** 2, sizes, "MB"), { n: "10", unit: "MB" });
  assert.deepEqual(amountOf(1.5 * 1024 ** 3, sizes, "MB"), { n: "1.5", unit: "GB" });
  assert.deepEqual(amountOf(10_000_000, sizes, "MB"), { n: "10000000", unit: "B" });
  assert.deepEqual(amountOf(180 * 86_400, spans, "day"), { n: "180", unit: "day" });
  assert.deepEqual(amountOf(315_360_000, spans, "day"), { n: "10", unit: "year" });
  assert.deepEqual(amountOf(0, spans, "day"), { n: "", unit: "day" });
});

test("what is shown is what was there, to the byte", () => {
  for (const n of [1, 1023, 1024, 1025, 999_999, 1_234_567, 5 * 1024 ** 4, 1024 ** 3 + 1]) assert.equal(totalOf(amountOf(n, sizes, "MB"), sizes), n);
  for (const n of [1, 59, 61, 3600, 5400, 86_401, 31_536_000]) assert.equal(totalOf(amountOf(n, spans, "day"), spans), n);
});

test("what is no number has no total", () => {
  for (const n of ["", " ", "-1", "1,5", "ten", "1e3", "99999999999999999"]) assert.equal(totalOf({ n, unit: "GB" }, sizes), null, n);
  assert.equal(totalOf({ n: " 2.5 ", unit: "MB" }, sizes), 2_621_440);
});
