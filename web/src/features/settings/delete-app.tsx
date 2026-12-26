import { zodResolver } from "@hookform/resolvers/zod";
import { useHost } from "@luminyra/console/embed";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Row, Settings } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { useNavigate } from "@tanstack/react-router";
import { Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { api, appPath } from "@/lib/api";

// DeleteApp takes an app out of crate that nobody ever uploaded to. holds says
// that it has files, with which crate refuses that; undefined is not known.
export function DeleteApp({ app, name, holds }: { app: string; name: string; holds?: boolean }) {
  const { t } = useTranslation();
  const host = useHost();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(z.object({ id: z.string().refine((v) => v.trim() === app, { error: () => t("appSettings.deleteOther") }) })), defaultValues: { id: "" } });
  return (
    <Settings>
      <Row title={t("appSettings.delete")} description={t("appSettings.deleteHint")}>
        {holds ? (
          <p className="text-sm text-pretty text-muted-foreground">{t("appSettings.deleteHolds")}</p>
        ) : (
          <FormDialog
            form={form}
            destructive
            trigger={<Button size="sm" variant="destructive"><Trash2 />{t("appSettings.delete")}</Button>}
            open={open}
            onOpenChange={(next) => { if (next) form.reset(); setOpen(next); }}
            title={t("appSettings.deleteTitle", { name })}
            description={t("appSettings.deleteConfirm")}
            submitLabel={t("appSettings.delete")}
            done={t("appSettings.deleted")}
            onSubmit={async () => {
              await api.del(appPath(app));
              host?.pickApp("");
              void navigate({ to: "/" });
            }}
          >
            <FormField control={form.control} name="id" label={t("appSettings.deleteType")} description={<code className="break-all">{app}</code>}>
              {(field) => <Input {...field} autoComplete="off" spellCheck={false} className="font-mono" />}
            </FormField>
          </FormDialog>
        )}
      </Row>
    </Settings>
  );
}
