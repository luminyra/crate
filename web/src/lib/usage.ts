import type { App, Overview, UploadDay } from "./api";
import { int } from "./format.ts";

// What the console works out of an overview.

export interface Held {
  app: string;
  purpose: string;
  files: number;
  bytes: number;
  // configured says that the configuration still has the purpose.
  configured: boolean;
}

// held is what each purpose of each app holds, the most first.
export function held(o: Overview | undefined): Held[] {
  return (o?.apps ?? [])
    .flatMap((a) => (a.purposes ?? []).map((p) => ({ app: a.appId, purpose: p.purpose, files: int(p.files), bytes: int(p.bytes), configured: !!p.configured })))
    .sort((a, b) => b.bytes - a.bytes || b.files - a.files || a.purpose.localeCompare(b.purpose));
}

export function total(o: Overview | undefined): { files: number; bytes: number } {
  const apps = o?.apps ?? [];
  return { files: apps.reduce((n, a) => n + int(a.files), 0), bytes: apps.reduce((n, a) => n + int(a.bytes), 0) };
}

export interface Uploads {
  all: number;
  completed: number;
  abandoned: number;
  pending: number;
  bytes: number;
}

const uploads = (d: UploadDay | undefined): Uploads => ({ all: int(d?.uploads), completed: int(d?.completed), abandoned: int(d?.abandoned), pending: int(d?.pending), bytes: int(d?.completedBytes) });

export const inAll = (o: Overview | undefined) => uploads(o?.total);

// today is the last day of the overview, which is still going on, in UTC.
export const today = (o: Overview | undefined) => uploads(o?.days?.at(-1));

export const byDay = (o: Overview | undefined) => (o?.days ?? []).map((d) => ({ day: d.day ?? "", ...uploads(d) }));

// week is the last days of the overview, as many as days, added up.
export function week(o: Overview | undefined, days = 7): Uploads {
  const sum: Uploads = { all: 0, completed: 0, abandoned: 0, pending: 0, bytes: 0 };
  for (const d of byDay(o).slice(-days)) for (const k of Object.keys(sum) as (keyof Uploads)[]) sum[k] += d[k];
  return sum;
}

// Uploads that people give up are a part of life. More than one in ten that
// came to an end, and more than a few, is worth a look at the app.
const often = 0.1;
const few = 10;

// failing is the last week when too many of its uploads were never completed,
// or null.
export function failing(o: Overview | undefined): (Uploads & { share: number }) | null {
  const w = week(o);
  const share = w.abandoned / Math.max(1, w.abandoned + w.completed);
  return w.abandoned >= few && share > often ? { ...w, share } : null;
}

// leftover are purposes that an app no longer has and that still hold files:
// crate no longer knows whom to let download those. The settings of an app that
// is stopped cannot be read, which is said of the app itself.
export const leftover = (o: Overview | undefined, apps: App[] = []) => held(o).filter((h) => !h.configured && h.files > 0 && !apps.some((a) => a.appId === h.app && a.stopped));
