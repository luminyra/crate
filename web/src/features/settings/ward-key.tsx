import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Row } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { TriangleAlert } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Raw } from "@/components/raw";
import { useMaySet } from "@/context/session";
import { api, appPath, type AppSettings } from "@/lib/api";
import { atField } from "@/lib/at-field";
import { wardKey } from "@/lib/schemas";

// WardKey is the key with which crate asks ward who of the app's users was
// deleted. It is written and never read.
export function WardKey({ settings: s, name }: { settings: AppSettings; name: string }) {
  const { t } = useTranslation();
  // crate takes no key while the rest of the app's settings cannot be read.
  const maySet = useMaySet() && !s.app.problem;
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(z.object({ key: wardKey })), defaultValues: { key: "" } });
  const set = (key: string) => api.post(appPath(s.app.appId, ":setWardKey"), { key });
  const turn = (next: boolean) => {
    // What was typed is not kept, whether it was saved or not.
    form.reset();
    setOpen(next);
  };
  const action = t(s.wardKeyHint ? "wardKey.replace" : "wardKey.set");
  return (
    <Row title={t("wardKey.title")} description={t("wardKey.hint")}>
      <div className="flex flex-col gap-2 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <span className={s.wardKeyHint ? "mr-1 font-mono text-[13px]" : "mr-1 text-muted-foreground"}>{s.wardKeyHint ? t("wardKey.saved", { hint: s.wardKeyHint }) : t("wardKey.none")}</span>
          {maySet && (
            <FormDialog
              form={form}
              trigger={<Button size="sm" variant="outline">{action}</Button>}
              open={open}
              onOpenChange={turn}
              title={action}
              description={t("wardKey.checked")}
              onSubmit={(v) => atField(form, "key", t("wardKey.refused"), () => set(v.key))}
            >
              <FormField control={form.control} name="key" label={t("wardKey.label")}>
                {(field) => <Input {...field} type="password" autoComplete="new-password" spellCheck={false} placeholder="rk_… / sk_…" />}
              </FormField>
            </FormDialog>
          )}
          {maySet && s.wardKeyHint && <ConfirmDialog trigger={<Button size="sm" variant="ghost">{t("common.remove")}</Button>} title={t("wardKey.removeTitle", { name })} description={t("wardKey.removeConfirm")} confirmLabel={t("common.remove")} done={t("wardKey.removed")} onConfirm={() => set("")} />}
        </div>
        {s.wardKeyProblem && (
          <div className="flex gap-2 text-destructive">
            <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <div className="flex min-w-0 flex-col gap-1">
              <p>{t("wardKey.problem")}</p>
              <Raw>{s.wardKeyProblem}</Raw>
            </div>
          </div>
        )}
      </div>
    </Row>
  );
}
