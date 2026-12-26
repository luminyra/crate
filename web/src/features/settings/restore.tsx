import { FormDialog } from "@luminyra/console/form-dialog";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Field, FieldError, FieldLabel } from "@luminyra/console/ui/field";
import { FolderSync } from "lucide-react";
import { useId } from "react";
import { Controller, useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";

import { useReadSettings } from "@/hooks/use-read-settings";
import { useSaveApp } from "@/hooks/use-save-app";
import type { AppSettings, Downloads } from "@/lib/api";
import { bytes, count } from "@/lib/format";
import { type Kept, limited, restored } from "@/lib/purpose-form";
import type { Held } from "@/lib/usage";

// RestoreButton gives an app back the purposes that have files and that its
// settings lack. crate takes no other change until they are there, all at once.
export function RestoreButton({ app, held, label }: { app: string; held: Held[]; label?: string }) {
  const { t } = useTranslation();
  const settings = useReadSettings(app);
  return (
    <>
      <Button size="sm" variant="outline" disabled={settings.pending} onClick={settings.open}>
        <FolderSync />
        {label ?? t("restore.open")}
      </Button>
      {settings.base && <RestoreDialog base={settings.base} held={held} onClose={settings.close} />}
    </>
  );
}

// The limits of an app that is just added, for one whose own cannot be read.
const usualLimits = { dailyUploads: "300", dailyBytes: String(1024 ** 3) };

function RestoreDialog({ base, held, onClose }: { base: AppSettings; held: Held[]; onClose: () => void }) {
  const { t } = useTranslation();
  const save = useSaveApp();
  const form = useForm<{ kept: Kept[] }>({ defaultValues: { kept: held.map((h) => ({ name: h.purpose, downloads: "", keepDeleted: "" })) } });
  return (
    <FormDialog
      form={form}
      open
      onOpenChange={(open) => !open && onClose()}
      title={t("restore.title")}
      description={t("restore.hint")}
      submitLabel={t("restore.save")}
      onSubmit={({ kept }) => save(base, { purposes: [...(base.app.purposes ?? []), ...kept.map(restored)], ...(limited(base.app) ? {} : { limits: usualLimits }) })}
    >
      {held.map((h, i) => (
        <section key={h.purpose} aria-label={h.purpose} className="flex flex-col gap-4 rounded-xl border p-4">
          <div>
            <h3 className="font-medium [overflow-wrap:anywhere]">{h.purpose}</h3>
            <p className="text-xs text-muted-foreground tabular-nums">{t("overview.holds", { files: count(h.files), bytes: bytes(h.bytes) })}</p>
          </div>
          <Controller
            control={form.control}
            name={`kept.${i}.downloads`}
            rules={{ validate: (v) => !!v || t("mistake.downloads") }}
            render={({ field, fieldState }) => <Choice label={t("rules.whoDownloads")} value={field.value} onChange={(v) => field.onChange(v as Downloads)} error={fieldState.error?.message} items={[{ value: "DOWNLOADS_BACKEND", label: t("purpose.downloads.backend") }, { value: "DOWNLOADS_APP", label: t("purpose.downloads.app") }]} />}
          />
          <Controller
            control={form.control}
            name={`kept.${i}.keepDeleted`}
            rules={{ validate: (v) => !!v || t("mistake.downloads") }}
            render={({ field, fieldState }) => <Choice label={t("rules.afterwards")} value={field.value} onChange={field.onChange} error={fieldState.error?.message} items={[{ value: "yes", label: t("rules.keeps") }, { value: "no", label: t("rules.deletes") }]} />}
          />
        </section>
      ))}
    </FormDialog>
  );
}

function Choice({ label, value, onChange, error, items }: { label: string; value: string; onChange: (v: string) => void; error?: string; items: { value: string; label: string }[] }) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <Field data-invalid={!!error}>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <SelectDropdown id={id} value={value} onChange={onChange} items={items} placeholder={t("restore.choose")} aria-invalid={!!error} aria-describedby={error && `${id}-error`} />
      {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
    </Field>
  );
}
