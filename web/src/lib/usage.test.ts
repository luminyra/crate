import assert from "node:assert/strict";
import { test } from "node:test";

import type { Overview } from "./api";
import { failing, held, leftover, today, total, week } from "./usage.ts";

const day = (n: number, completed: number, abandoned: number) => ({ day: `2026-12-${String(n).padStart(2, "0")}`, uploads: String(completed + abandoned + 1), completed: String(completed), abandoned: String(abandoned), pending: "1", completedBytes: String(completed * 1000) });
const overview: Overview = {
  apps: [
    { appId: "a", files: "5", bytes: "500", purposes: [{ purpose: "avatar", files: "3", bytes: "100", configured: true }, { purpose: "scan", files: "2", bytes: "400" }] },
    { appId: "b", purposes: [{ purpose: "avatar", configured: true }] },
  ],
  days: Array.from({ length: 30 }, (_, i) => day(i + 1, 10, 0)),
};

test("what each purpose holds, the most first", () => {
  assert.deepEqual(held(overview).map((h) => [h.app, h.purpose, h.bytes]), [["a", "scan", 400], ["a", "avatar", 100], ["b", "avatar", 0]]);
  assert.deepEqual(total(overview), { files: 5, bytes: 500 });
  assert.deepEqual(total(undefined), { files: 0, bytes: 0 });
});

test("a purpose that is no longer configured and holds files needs a look", () => {
  assert.deepEqual(leftover(overview).map((h) => h.purpose), ["scan"]);
  // Of an app whose settings cannot be read, all of them would seem gone.
  assert.deepEqual(leftover(overview, [{ appId: "a", stopped: true }]), []);
});

test("today is the last day, and a week the last seven", () => {
  assert.equal(today(overview).all, 11);
  assert.deepEqual(week(overview), { all: 77, completed: 70, abandoned: 0, pending: 7, bytes: 70_000 });
});

test("many uploads that are never completed need a look, a few do not", () => {
  const lately = (abandoned: number) => failing({ days: [...overview.days!.slice(0, 29), day(30, 10, abandoned)] });
  assert.equal(failing(undefined), null);
  assert.equal(lately(5), null);
  assert.equal(lately(30)?.share, 0.3);
  // As many, among far more that went well.
  assert.equal(failing({ days: [day(30, 1000, 30)] }), null);
});
