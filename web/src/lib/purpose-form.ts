import type { App, AppSettings, Downloads, Limits, Purpose } from "./api.ts";
import { isType, scriptable } from "./content.ts";
import { isTerm } from "./key.ts";
import { type Amount, amountOf, sizes, spans, totalOf } from "./units.ts";

// How a purpose is filled in: this turns what crate answers into a draft and a
// draft into what crate takes. crate checks a save itself; what is wrong here is
// what can be said beside a field before asking.

export interface TypeDraft {
  type: string;
  max: Amount;
}

export interface VariantDraft {
  name: string;
  resize: string;
  width: string;
  height: string;
  format: string;
  quality: string;
}

export interface Draft {
  name: string;
  uploaders: string[];
  // downloads is empty until it is chosen.
  downloads: Downloads | "";
  types: TypeDraft[];
  // expires says that files are deleted by themselves, after time.
  expires: boolean;
  time: Amount;
  keepDeleted: boolean;
  variants: VariantDraft[];
  // bucket is empty for the usual one.
  bucket: string;
}

export const uploaders = ["users", "machines"] as const;
export const formats = ["webp", "avif", "jpg", "png"] as const;
export const mostPurposes = 50;
export const mostVariants = 10;
const largest = 5 * sizes.TB;
const longest = 100 * spans.year;
const widest = 8192;

const digits = (n: number | undefined) => (n ? String(n) : "");

export function draftOf(p?: Purpose): Draft {
  const seconds = Number(p?.retentionSeconds ?? 0);
  return {
    name: p?.name ?? "",
    uploaders: uploaders.filter((u) => p?.uploaders?.includes(u)),
    downloads: p?.downloads ?? "",
    types: (p?.types ?? []).map((x) => ({ type: x.contentType, max: amountOf(Number(x.maxSize ?? 0), sizes, "MB") })),
    expires: seconds > 0,
    time: amountOf(seconds, spans, "day"),
    keepDeleted: !!p?.keepDeleted,
    variants: (p?.variants ?? []).map((v) => ({ name: v.name, resize: v.resize ?? "fit", width: digits(v.width), height: digits(v.height), format: v.format ?? "webp", quality: digits(v.quality) })),
    bucket: p?.bucket ?? "",
  };
}

// purposeOf is what crate takes. What the form does not show stays as it was.
export function purposeOf(d: Draft, was?: Purpose): Purpose {
  return {
    ...was,
    name: d.name.trim(),
    uploaders: d.uploaders,
    downloads: d.downloads || "DOWNLOADS_BACKEND",
    types: d.types.map((x) => ({ contentType: x.type, maxSize: String(totalOf(x.max, sizes) ?? 0) })),
    retentionSeconds: String(d.expires ? (totalOf(d.time, spans) ?? 0) : 0),
    keepDeleted: d.keepDeleted,
    variants: d.variants.map((v) => ({ name: v.name.trim(), resize: v.resize, width: Number(v.width), height: Number(v.height), format: v.format, quality: Number(v.quality) })),
    bucket: d.bucket,
    closed: !!was?.closed,
  };
}

export const changed = (d: Draft, was?: Purpose) => JSON.stringify(d) !== JSON.stringify(draftOf(was));

export type Mistake = "required" | "name" | "nameTaken" | "limits" | "downloads" | "types" | "size" | "time" | "noImages" | "noVariants" | "variantTaken" | "side" | "sides" | "oneSide" | "quality" | "bucket";

// Around is what else a purpose has to fit.
export interface Around {
  // others are the names of the app's other purposes.
  others: string[];
  // limited says that the app has daily limits, which users and machines need.
  limited: boolean;
  buckets: string[];
  variantsAvailable: boolean;
}

const whole = (text: string, most: number) => /^\d+$/.test(text) && Number(text) >= 1 && Number(text) <= most;

// mistakes says what is wrong with a draft, by the name of the field, such as
// name or types.0.
export function mistakes(d: Draft, around: Around): Record<string, Mistake> {
  const out: Record<string, Mistake> = {};
  const name = d.name.trim();
  if (!name) out.name = "required";
  else if (!isTerm(name)) out.name = "name";
  else if (around.others.includes(name)) out.name = "nameTaken";
  if (d.uploaders.length && !around.limited) out.uploaders = "limits";
  if (!d.downloads) out.downloads = "downloads";
  if (!d.types.length) out.types = "types";
  d.types.forEach((x, i) => {
    const max = totalOf(x.max, sizes);
    if (!max || max > largest) out[`types.${i}`] = "size";
  });
  const time = totalOf(d.time, spans);
  if (d.expires && (!time || time > longest)) out.time = "time";
  if (d.variants.length && !around.variantsAvailable) out.variants = "noVariants";
  else if (d.variants.length && !d.types.some((x) => x.type.startsWith("image/"))) out.variants = "noImages";
  d.variants.forEach((v, i) => {
    const at = `variants.${i}`;
    const label = v.name.trim();
    if (!label) out[`${at}.name`] = "required";
    else if (!isTerm(label)) out[`${at}.name`] = "name";
    else if (d.variants.slice(0, i).some((x) => x.name.trim() === label)) out[`${at}.name`] = "variantTaken";
    for (const side of ["width", "height"] as const) {
      if (v[side] ? !whole(v[side], widest) : v.resize === "fill") out[`${at}.${side}`] = v[side] ? "side" : "sides";
    }
    if (v.resize !== "fill" && !v.width && !v.height) out[`${at}.width`] = "oneSide";
    if (v.quality && !whole(v.quality, 100)) out[`${at}.quality`] = "quality";
  });
  if (d.bucket && !around.buckets.includes(d.bucket)) out.bucket = "bucket";
  return out;
}

// typeMistake says why a content type cannot be added to those of a purpose.
export function typeMistake(type: string, there: TypeDraft[]): "type" | "script" | "typeTaken" | null {
  if (!isType(type)) return "type";
  if (scriptable(type)) return "script";
  return there.some((x) => x.type === type) ? "typeTaken" : null;
}

// Harm is what a save does that cannot be taken back, or that deletes files
// later on.
export type Harm = "private" | "expires" | "sooner" | "goes";

// harms names what to ask about before a purpose that has files, or none yet,
// is saved.
export function harms(next: Purpose, was: Purpose | undefined, files: number): Harm[] {
  if (!was) return [];
  const [after, before] = [Number(next.retentionSeconds ?? 0), Number(was.retentionSeconds ?? 0)];
  return [
    files > 0 && was.downloads === "DOWNLOADS_APP" && next.downloads !== "DOWNLOADS_APP" && ("private" as const),
    after > 0 && !before && ("expires" as const),
    after > 0 && before > after && ("sooner" as const),
    files > 0 && !!was.keepDeleted && !next.keepDeleted && ("goes" as const),
  ].filter((x) => x !== false);
}

// --- a save of an app, which always sends all of it ---

export interface Update {
  revision: string;
  enabled: boolean;
  purposes: Purpose[];
  limits: Limits;
}

// updateOf is the settings as they were read, with a change.
export const updateOf = (s: AppSettings, change: Partial<Omit<Update, "revision">>): Update => ({ revision: s.revision ?? "0", enabled: !!s.app.enabled, purposes: s.app.purposes ?? [], limits: s.app.limits ?? {}, ...change });

// withPurpose puts next in the place of the purpose called name, at the end when
// there is none, or takes that one out when there is no next. The others stay as
// they were read.
export function withPurpose(app: App, name: string, next: Purpose | null): Purpose[] {
  const all = app.purposes ?? [];
  if (!all.some((p) => p.name === name)) return next ? [...all, next] : all;
  return all.flatMap((p) => (p.name !== name ? [p] : next ? [next] : []));
}

export const limited = (a: App) => Number(a.limits?.dailyUploads ?? 0) > 0 && Number(a.limits?.dailyBytes ?? 0) > 0;

// Kept is what has to be said of a purpose that has files and that the settings
// lack, for crate to have it again.
export interface Kept {
  name: string;
  downloads: Downloads | "";
  keepDeleted: "yes" | "no" | "";
}

// restored is such a purpose, closed: it takes nothing until somebody has said
// what. The type stands for none, as crate wants at least one.
export const restored = (k: Kept): Purpose => ({
  name: k.name,
  uploaders: [],
  downloads: k.downloads || "DOWNLOADS_BACKEND",
  types: [{ contentType: "application/octet-stream", maxSize: "1" }],
  retentionSeconds: "0",
  keepDeleted: k.keepDeleted !== "no",
  variants: [],
  bucket: "",
  closed: true,
});
