import { localeOf } from "@luminyra/console/lib/format";

export { localeOf as locale, relative, shortDay, time, when } from "@luminyra/console/lib/format";

// int reads a 64-bit number of the API, a string that is left out when zero.
export const int = (v: string | number | undefined) => Number(v ?? 0);

export const count = (n: number) => n.toLocaleString(localeOf());

const units = ["B", "KB", "MB", "GB", "TB", "PB"];

// unitOf is the unit that a size reads best in, and how many bytes it has.
export function unitOf(n: number): { unit: string; size: number } {
  let i = 0;
  // What would round to 1,024 of a unit is 1 of the next.
  while (i < units.length - 1 && n / 1024 ** i >= 1023.5) i++;
  return { unit: units[i], size: 1024 ** i };
}

// bytes writes a size, by 1,024, as people know it from their own files: 2.4 MB.
export function bytes(n: number): string {
  const { unit, size } = unitOf(n);
  const v = n / size;
  return `${v.toLocaleString(localeOf(), { maximumFractionDigits: v < 100 ? 1 : 0 })} ${unit}`;
}

// percent writes a part of a whole, with a decimal where it is small.
export function percent(part: number, whole: number): string {
  const p = whole ? (part / whole) * 100 : 0;
  return `${p > 0 && p < 10 ? p.toFixed(1).replace(/\.0$/, "") : Math.round(p)}%`;
}

// duration words a span of time in its largest whole unit, such as 30 days.
export function duration(seconds: number): string {
  const sizes = [["year", 31_536_000], ["day", 86_400], ["hour", 3_600], ["minute", 60], ["second", 1]] as const;
  const [unit, size] = sizes.find(([, size]) => seconds % size === 0) ?? sizes[4];
  return new Intl.NumberFormat(localeOf(), { style: "unit", unit, unitDisplay: "long" }).format(seconds / size).replace(/(\d)(?=\p{Script=Han})/gu, "$1 ");
}
