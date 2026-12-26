import assert from "node:assert/strict";
import { test } from "node:test";

import type { AppSettings, Purpose } from "./api.ts";
import { type Around, changed, draftOf, harms, mistakes, purposeOf, restored, typeMistake, updateOf, withPurpose } from "./purpose-form.ts";

const photo: Purpose = {
  name: "photo",
  uploaders: ["machines", "users"],
  downloads: "DOWNLOADS_APP",
  types: [{ contentType: "image/png", maxSize: "10485760" }, { contentType: "video/mp4", maxSize: "10000001" }],
  retentionSeconds: "15552000",
  variants: [{ name: "thumb", resize: "fill", width: 200, height: 200, format: "webp" }],
  bucket: "archive",
  closed: true,
};
const invoice: Purpose = { name: "invoice", downloads: "DOWNLOADS_BACKEND", types: [{ contentType: "application/pdf", maxSize: "1" }], keepDeleted: true };
const settings = { app: { appId: "a", enabled: true, purposes: [photo, invoice], limits: { dailyUploads: "300", dailyBytes: "1073741824" } }, revision: "41" } satisfies AppSettings;
const around: Around = { others: ["invoice"], limited: true, buckets: ["files", "archive"], variantsAvailable: true };

test("a purpose that is not touched is saved as it was", () => {
  assert.equal(changed(draftOf(photo), photo), false);
  const next = purposeOf(draftOf(photo), photo);
  assert.deepEqual(next.types, photo.types);
  assert.deepEqual([next.retentionSeconds, next.bucket, next.closed], ["15552000", "archive", true]);
  assert.deepEqual(next.variants, [{ ...photo.variants![0], quality: 0 }]);
  assert.deepEqual(mistakes(draftOf(photo), around), {});
});

test("what the form does not know is carried through", () => {
  const odd = { ...invoice, later: { x: 1 } } as Purpose;
  assert.deepEqual((purposeOf(draftOf(odd), odd) as Purpose & { later: unknown }).later, { x: 1 });
});

test("a save has all of the app and the revision that was read", () => {
  const next = { ...photo, closed: false };
  assert.deepEqual(updateOf(settings, { purposes: withPurpose(settings.app, "photo", next) }), { revision: "41", enabled: true, purposes: [next, invoice], limits: settings.app.limits });
  assert.deepEqual(withPurpose(settings.app, "photo", null), [invoice]);
  assert.deepEqual(withPurpose(settings.app, "", restored({ name: "old", downloads: "DOWNLOADS_APP", keepDeleted: "no" })).map((p) => [p.name, !!p.closed]), [["photo", true], ["invoice", false], ["old", true]]);
  assert.deepEqual(updateOf({ app: { appId: "a" } }, {}), { revision: "0", enabled: false, purposes: [], limits: {} });
});

test("a retention that is off is none, whatever is still typed", () => {
  assert.equal(purposeOf({ ...draftOf(photo), expires: false }, photo).retentionSeconds, "0");
});

test("what is wrong is said by its field", () => {
  const d = { ...draftOf(), name: "in voice", expires: true };
  assert.deepEqual(mistakes(d, around), { name: "name", downloads: "downloads", types: "types", time: "time" });
  assert.equal(mistakes({ ...d, name: "invoice" }, around).name, "nameTaken");
  assert.equal(mistakes({ ...d, uploaders: ["users"] }, { ...around, limited: false }).uploaders, "limits");
  const big = { ...draftOf(photo), types: [{ type: "image/png", max: { n: "6", unit: "TB" } }, { type: "text/csv", max: { n: "", unit: "MB" } }] };
  assert.deepEqual(mistakes(big, around), { "types.0": "size", "types.1": "size" });
  assert.equal(mistakes(draftOf(photo), { ...around, buckets: ["files"] }).bucket, "bucket");
});

test("smaller versions need images, sides and names of their own", () => {
  const v = { name: "a", resize: "fit", width: "", height: "", format: "webp", quality: "101" };
  const wrong = mistakes({ ...draftOf(photo), variants: [v, { ...v, resize: "fill", width: "9000", quality: "" }] }, around);
  assert.deepEqual(wrong, { "variants.0.width": "oneSide", "variants.0.quality": "quality", "variants.1.name": "variantTaken", "variants.1.width": "side", "variants.1.height": "sides" });
  assert.equal(mistakes({ ...draftOf(photo), types: [draftOf(photo).types[1]] }, around).variants, "noImages");
  assert.equal(mistakes(draftOf(photo), { ...around, variantsAvailable: false }).variants, "noVariants");
});

test("types that can run script are never taken", () => {
  assert.equal(typeMistake("image/svg+xml", []), "script");
  assert.equal(typeMistake("text/html", []), "script");
  assert.equal(typeMistake("Image/PNG", []), "type");
  assert.equal(typeMistake("image/png", draftOf(photo).types), "typeTaken");
  assert.equal(typeMistake("application/epub+zip", []), null);
});

test("what cannot be taken back or deletes files is asked about", () => {
  assert.deepEqual(harms({ ...photo, downloads: "DOWNLOADS_BACKEND", retentionSeconds: "60" }, photo, 3), ["private", "sooner"]);
  assert.deepEqual(harms({ ...photo, downloads: "DOWNLOADS_BACKEND" }, photo, 0), []);
  assert.deepEqual(harms({ ...invoice, retentionSeconds: "60", keepDeleted: false }, invoice, 3), ["expires", "goes"]);
  assert.deepEqual(harms({ ...photo, retentionSeconds: "0" }, photo, 3), []);
  assert.deepEqual(harms(photo, undefined, 0), []);
});
