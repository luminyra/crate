import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Button } from "@luminyra/console/ui/button";
import { Textarea } from "@luminyra/console/ui/textarea";
import { Trash2, TriangleAlert } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { api, type FileInfo, filePath } from "@/lib/api";
import { reason } from "@/lib/schemas";

const schema = z.object({ reason });

// DeleteDialog deletes a file for good, for a reason.
export function DeleteDialog({ file: f }: { file: FileInfo }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { reason: "" } });
  const ready = f.state === "FILE_STATE_READY";
  return (
    <FormDialog
      form={form}
      destructive
      trigger={
        <Button variant="destructive">
          <Trash2 data-icon="inline-start" />
          {t("deletion.open")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset();
        setOpen(next);
      }}
      title={t("deletion.title")}
      description={<span className="[overflow-wrap:anywhere]">{f.name || f.key}</span>}
      submitLabel={t("deletion.confirm")}
      done={t("deletion.done")}
      onSubmit={(v) => api.post(filePath(f.appId, f.key, ":delete"), v)}
    >
      <div className="flex items-start gap-3 rounded-xl bg-destructive/8 p-4 text-sm">
        <TriangleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />
        <div className="flex min-w-0 flex-col gap-1.5 text-pretty">
          <p className="font-medium">{t(ready ? "deletion.warning" : "deletion.warningPending")}</p>
          <p>{t(ready ? "deletion.effects" : "deletion.effectsPending")}</p>
        </div>
      </div>
      <FormField control={form.control} name="reason" label={t("common.reason")} description={t("common.reasonHint")}>
        {(field) => <Textarea {...field} rows={3} maxLength={500} placeholder={t("deletion.example")} />}
      </FormField>
    </FormDialog>
  );
}
