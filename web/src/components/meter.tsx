import { cn } from "cn";
import type { CSSProperties } from "react";
import { useTranslation } from "react-i18next";

// Meter is how much of a limit is used: in words, and as a bar that turns to
// the color of a warning when little is left.
export function Meter({ label, used, limit, format }: { label: string; used: number; limit: number; format: (n: number) => string }) {
  const { t } = useTranslation();
  const part = limit > 0 ? Math.min(1, used / limit) : 1;
  return (
    <div className="flex flex-col gap-1.5 text-sm">
      <p className="flex flex-wrap items-baseline justify-between gap-x-3">
        <span className="text-muted-foreground">{label}</span>
        <span className="tabular-nums">
          <span className={cn("font-medium", part >= 1 && "text-destructive")}>{format(used)}</span>
          <span className="text-muted-foreground"> / {format(limit)}</span>
        </span>
      </p>
      <div role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(part * 100)} aria-valuetext={t("usage.of", { used: format(used), limit: format(limit) })} className="h-1.5 overflow-hidden rounded-full bg-muted">
        <span className={cn("block h-full w-(--part) rounded-full", part >= 1 ? "bg-destructive" : part >= 0.8 ? "bg-warning" : "bg-(--chart-solo)")} style={{ "--part": `${part * 100}%` } as CSSProperties} />
      </div>
    </div>
  );
}
