import assert from "node:assert/strict";
import { test } from "node:test";

import { isUploader, partsOf, short } from "./key.ts";

test("a pasted key is told from an ID", () => {
  assert.deepEqual(partsOf(" backend/T2KQ7XGZP4M8N3RVW6YHJD5CAB "), { uploader: "backend", name: "T2KQ7XGZP4M8N3RVW6YHJD5CAB" });
  for (const text of ["backend", "backend/", "backend/T2K", "a/b/T2KQ7XGZP4M8N3RVW6YHJD5CAB", "/T2KQ7XGZP4M8N3RVW6YHJD5CAB", "一/T2KQ7XGZP4M8N3RVW6YHJD5CAB"]) assert.equal(partsOf(text), null, text);
  assert.ok(isUploader("01a2a202-8db2-72e1-b280-002527dc3780"));
  assert.ok(!isUploader("发票 2026"));
});

test("IDs made at the same time stay apart when shortened", () => {
  assert.equal(short("01a2a202-8db2-72e1-b280-002527dc3780"), "01a2a202…dc3780");
  assert.equal(short("backend"), "backend");
});
