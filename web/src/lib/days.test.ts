import assert from "node:assert/strict";
import { test } from "node:test";

import { span } from "./days.ts";

test("a range of days holds both of its ends", () => {
  const { since, until } = span("2026-12-24", "2026-12-24");
  assert.equal(since, new Date(2026, 11, 24).toISOString());
  assert.equal(until, new Date(2026, 11, 25).toISOString());
});

test("a day that is none is no bound", () => {
  assert.deepEqual(span(undefined, "soon"), { since: undefined, until: undefined });
});
