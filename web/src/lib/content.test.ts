import assert from "node:assert/strict";
import { test } from "node:test";

import { familyOf, nameKey, shownAs } from "./content.ts";

test("a content type has a family and a name", () => {
  assert.equal(familyOf("image/png"), "image");
  assert.equal(familyOf("font/woff2"), undefined);
  assert.equal(nameKey("application/pdf"), "pdf");
  assert.equal(nameKey("text/plain; charset=utf-8"), "plain");
  assert.equal(nameKey("constructor"), undefined);
});

test("only what browsers draw is drawn in the page", () => {
  assert.deepEqual(["image/jpeg", "image/heic", "video/mp4", "application/pdf", "application/zip", "text/plain"].map(shownAs), ["image", "tab", "tab", "tab", "none", "none"]);
});
