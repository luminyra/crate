// Sizes and spans of time as people type them: a number and a unit.

export interface Amount {
  n: string;
  unit: string;
}

type Units = Record<string, number>;

export const sizes = { B: 1, KB: 1024, MB: 1024 ** 2, GB: 1024 ** 3, TB: 1024 ** 4 } satisfies Units;
export const spans = { second: 1, minute: 60, hour: 3600, day: 86_400, year: 31_536_000 } satisfies Units;

// totalOf is an amount in the smallest unit, or null for what is no number.
export function totalOf({ n, unit }: Amount, units: Units): number | null {
  const text = n.trim();
  if (!/^\d+(\.\d+)?$/.test(text)) return null;
  const total = Math.round(Number(text) * units[unit]);
  return Number.isSafeInteger(total) ? total : null;
}

// amountOf writes a total in the largest unit that says it exactly, with two
// decimals at most, so that saving what is shown changes nothing. Nothing at all
// is an empty field in the usual unit.
export function amountOf(total: number, units: Units, usual: string): Amount {
  if (!total) return { n: "", unit: usual };
  for (const [unit, size] of Object.entries(units).sort((a, b) => b[1] - a[1])) {
    const n = String(Number((total / size).toFixed(2)));
    if (total >= size && totalOf({ n, unit }, units) === total) return { n, unit };
  }
  return { n: String(total), unit: Object.keys(units)[0] };
}
