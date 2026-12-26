import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Input } from "@luminyra/console/ui/input";
import { useTranslation } from "react-i18next";

import type { Amount } from "@/lib/units";

export type Unit = "B" | "KB" | "MB" | "GB" | "TB" | "second" | "minute" | "hour" | "day" | "year";

const sizeUnits: Unit[] = ["KB", "MB", "GB", "TB"];
const spanUnits: Unit[] = ["minute", "hour", "day", "year"];

// AmountInput is a size or a span of time: a number and its unit. The smallest
// unit is offered only to what is written in it already.
export function AmountInput({ id, kind, label, value, onChange, "aria-invalid": invalid, "aria-describedby": describedBy }: { id?: string; kind: "size" | "span"; label: string; value: Amount; onChange: (v: Amount) => void; "aria-invalid"?: boolean; "aria-describedby"?: string }) {
  const { t } = useTranslation();
  const usual = kind === "size" ? sizeUnits : spanUnits;
  const units = usual.includes(value.unit as Unit) ? usual : [value.unit as Unit, ...usual];
  return (
    <div className="flex min-w-0 gap-2">
      <Input id={id} aria-label={label} aria-invalid={invalid} aria-describedby={describedBy} inputMode="decimal" autoComplete="off" className="w-24 min-w-0 flex-1 tabular-nums sm:flex-none" value={value.n} onChange={(e) => onChange({ ...value, n: e.target.value })} />
      <SelectDropdown aria-label={t("units.of", { name: label })} className="w-28 shrink-0" value={value.unit} items={units.map((u) => ({ value: u, label: t(`units.${u}`) }))} onChange={(unit) => onChange({ ...value, unit })} />
    </div>
  );
}
