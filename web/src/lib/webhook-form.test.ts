import assert from "node:assert/strict";
import { test } from "node:test";

import { changed, draftOf, isSecret, mistakes, saveOf, signingSecret } from "./webhook-form.ts";

const saved = { enabled: true, revision: "3", settings: { events: "file.*", later: "x" }, secretHints: { url: "https://a.example/••••", secret: "••••Zk4=", previous_secret: "••••" } };

test("what is not touched stays, secrets and unknown settings among it", () => {
  const d = draftOf(saved);
  assert.equal(changed(d, saved), false);
  assert.deepEqual(d.events, ["file.completed", "file.deleted"]);
  assert.deepEqual(saveOf(d, saved), { settings: { later: "x", events: "file.*" }, secrets: {}, keepSecrets: ["url", "secret", "previous_secret"] });
});

test("a new secret takes the place of the old one, and one can be removed", () => {
  const secret = signingSecret();
  const d = { ...draftOf(saved), secrets: { secret: ` ${secret} ` }, kept: ["url", "secret"] };
  assert.equal(changed(d, saved), true);
  assert.deepEqual(saveOf(d, saved), { settings: { later: "x", events: "file.*" }, secrets: { secret }, keepSecrets: ["url"] });
});

test("some events are named, and all of them are not", () => {
  assert.deepEqual(saveOf({ ...draftOf(saved), events: ["file.deleted"] }, saved).settings, { later: "x", events: "file.deleted" });
  const some = { ...saved, settings: { events: "file.deleted" } };
  assert.deepEqual(saveOf({ ...draftOf(some), events: ["file.completed", "file.deleted"] }, some).settings, {});
});

test("a new webhook needs an address and a secret", () => {
  const d = draftOf({ revision: "0" });
  assert.deepEqual(mistakes(d), { url: "required", secret: "required" });
  assert.deepEqual(mistakes({ ...d, events: [], secrets: { url: "shop.example.com", secret: "whsec_abc" } }), { url: "url", secret: "secret", events: "pick" });
  assert.deepEqual(mistakes({ ...d, secrets: { url: "https://shop.example.com/x", secret: signingSecret() } }), {});
});

test("a signing secret is 16 bytes or more in Base64", () => {
  assert.equal(isSecret(signingSecret()), true);
  assert.equal(isSecret(btoa("0123456789abcdef")), true);
  assert.equal(isSecret(`whsec_${btoa("0123456789abcde")}`), false);
  assert.equal(isSecret("whsec_not base64 at all!"), false);
});
