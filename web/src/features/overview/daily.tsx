import { type Row, TimeChart } from "@luminyra/console/charts/time-chart";
import { useTranslation } from "react-i18next";

import { count, locale, unitOf } from "@/lib/format";
import type { byDay } from "@/lib/usage";

// Daily is what became of the uploads of each day, or how much they brought. It
// draws with Recharts, and so is a chunk of its own that the page does not wait
// for. The colors are those of the states over it, which name them.
export function Daily({ days, by }: { days: ReturnType<typeof byDay>; by: "uploads" | "bytes" }) {
  const { t } = useTranslation();
  // An axis has round steps in one unit: 2 GB, not 1.9.
  const { unit, size } = unitOf(Math.max(0, ...days.map((d) => d.bytes)));
  return by === "uploads" ? (
    <TimeChart
      kind="bar"
      data={days.map((d): Row => ({ x: d.day, completed: d.completed, pending: d.pending, abandoned: d.abandoned }))}
      series={[{ key: "completed", label: t("uploads.completed"), color: "var(--success)" }, { key: "pending", label: t("uploads.pending"), color: "var(--info)" }, { key: "abandoned", label: t("uploads.abandoned"), color: "var(--warning)" }]}
      format={count}
      height={240}
      legend={false}
      empty={t("overview.noUploads")}
    />
  ) : (
    <TimeChart
      kind="bar"
      data={days.map((d): Row => ({ x: d.day, bytes: d.bytes / size }))}
      series={[{ key: "bytes", label: t("overview.dayBytes"), color: "var(--chart-solo)" }]}
      format={(v) => `${v.toLocaleString(locale(), { maximumFractionDigits: v < 100 ? 1 : 0 })} ${unit}`}
      height={240}
      empty={t("overview.noUploads")}
    />
  );
}
