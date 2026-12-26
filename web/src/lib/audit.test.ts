import assert from "node:assert/strict";
import { test } from "node:test";

import { actionKey, partsOf } from "./audit.ts";

test("a change of settings says what it was about", () => {
  assert.deepEqual(partsOf({ attributes: { fields: "purposes.avatar, limits, enabled, later" } }), [{ purpose: "avatar" }, { key: "limits" }, { key: "enabled" }]);
  assert.deepEqual(partsOf({}), []);
});

test("an action that is not known is something else", () => {
  assert.equal(actionKey("app.ward_key"), "audit.actions.wardKey");
  assert.equal(actionKey("app.dance"), "audit.actions.other");
});
