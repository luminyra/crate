import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Gauge } from "lucide-react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { AmountInput } from "@/components/amount-input";
import { useReadSettings } from "@/hooks/use-read-settings";
import { useSaveApp } from "@/hooks/use-save-app";
import type { App, AppSettings } from "@/lib/api";
import { int } from "@/lib/format";
import { i18n } from "@/lib/text";
import { type Amount, amountOf, sizes, totalOf } from "@/lib/units";

// LimitsButton changes what each user and machine of an app may upload in a
// day.
export function LimitsButton({ app: a, name }: { app: App; name: string }) {
  const { t } = useTranslation();
  const settings = useReadSettings(a.appId);
  return (
    <>
      <Button size="sm" variant="outline" disabled={settings.pending} onClick={settings.open}>
        <Gauge />
        {t("limits.change")}
        <span className="sr-only"> {name}</span>
      </Button>
      {settings.base && <LimitsDialog base={settings.base} onClose={settings.close} />}
    </>
  );
}

const uploadsOf = (text: string) => (/^\d{0,15}$/.test(text.trim()) ? Number(text) : -1);
const bytesOf = (v: Amount) => (v.n.trim() ? (totalOf(v, sizes) ?? -1) : 0);

// schema takes nothing for a limit only where nobody but the backend uploads.
const schema = (needed: boolean) => {
  const least = needed ? 1 : 0;
  const error = () => i18n.t(needed ? "limits.bad" : "limits.badOrNone");
  return z.object({ uploads: z.string().refine((v) => uploadsOf(v) >= least, { error }), bytes: z.custom<Amount>().refine((v) => bytesOf(v) >= least, { error }) });
};

function LimitsDialog({ base, onClose }: { base: AppSettings; onClose: () => void }) {
  const { t } = useTranslation();
  const save = useSaveApp();
  const { limits, purposes = [] } = base.app;
  const needed = purposes.some((p) => p.uploaders?.length);
  const form = useForm({ resolver: zodResolver(schema(needed)), defaultValues: { uploads: int(limits?.dailyUploads) ? String(limits?.dailyUploads) : "", bytes: amountOf(int(limits?.dailyBytes), sizes, "GB") } });
  return (
    <FormDialog
      form={form}
      open
      onOpenChange={(open) => !open && onClose()}
      title={t("limits.title")}
      description={t(needed ? "limits.hint" : "limits.hintOrNone")}
      onSubmit={(v) => save(base, { limits: { ...limits, dailyUploads: String(uploadsOf(v.uploads)), dailyBytes: String(bytesOf(v.bytes)) } })}
    >
      <FormField control={form.control} name="uploads" label={t("limits.uploads")} description={t("limits.uploadsHint")}>
        {(field) => <Input {...field} inputMode="numeric" autoComplete="off" />}
      </FormField>
      <FormField control={form.control} name="bytes" label={t("limits.bytes")}>
        {({ id, value, onChange, ...field }) => <AmountInput id={id} kind="size" label={t("limits.bytes")} value={value} onChange={onChange} aria-invalid={field["aria-invalid"]} aria-describedby={field["aria-describedby"]} />}
      </FormField>
    </FormDialog>
  );
}
