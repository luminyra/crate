// span is the moments, in RFC 3339, that bound the days from and to of the
// operator's own calendar, both included, as the API takes them: since, and
// until, which is not included. An empty day is no bound.
export function span(from: string | undefined, to: string | undefined): { since?: string; until?: string } {
  return { since: start(from, 0), until: start(to, 1) };
}

function start(day: string | undefined, plus: number): string | undefined {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day ?? "");
  if (!m) return undefined;
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]) + plus);
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}
