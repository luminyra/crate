import assert from "node:assert/strict";
import { test } from "node:test";

import { bytes, duration, int, percent, unitOf } from "./format.ts";

test("a size reads in the unit it fills", () => {
  assert.deepEqual([0, 1, 1023, 1024, 1536, 10_485_760, 157_286_400, 1_073_741_824, 5 * 1024 ** 4].map(bytes), ["0 B", "1 B", "1,023 B", "1 KB", "1.5 KB", "10 MB", "150 MB", "1 GB", "5 TB"]);
});

test("a size never reads as 1,024 of a unit", () => {
  assert.equal(bytes(1024 * 1024 - 1), "1 MB");
  assert.equal(bytes(1024 ** 3 - 1), "1 GB");
  assert.equal(unitOf(2 * 1024 ** 6).unit, "PB");
});

test("numbers that the API leaves out are zero", () => {
  assert.equal(int(undefined), 0);
  assert.equal(int("104857600"), 104_857_600);
});

test("a small part keeps a decimal, and none of nothing is zero", () => {
  assert.deepEqual([percent(1, 40), percent(1, 100), percent(1, 3), percent(0, 0)], ["2.5%", "1%", "33%", "0%"]);
});

test("a retention reads in whole units", () => {
  assert.deepEqual([31_536_000, 315_360_000, 2_592_000, 7_200, 90].map(duration), ["1 year", "10 years", "30 days", "2 hours", "90 seconds"]);
});
