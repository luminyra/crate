import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Input } from "@luminyra/console/ui/input";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { useSession } from "@/context/session";
import { api, type AppSettings } from "@/lib/api";
import { atField } from "@/lib/at-field";
import { servedQuery } from "@/lib/queries";
import { appID } from "@/lib/schemas";

// AddApp has crate serve another app of ward, appId if it is known, and goes on
// to its settings.
export function AddApp({ appId = "", onClose }: { appId?: string; onClose: () => void }) {
  const { t } = useTranslation();
  const { config } = useSession();
  const navigate = useNavigate();
  const queries = useQueryClient();
  const form = useForm({ resolver: zodResolver(z.object({ appId: appID(config.client_id) })), defaultValues: { appId } });
  return (
    <FormDialog
      form={form}
      open
      onOpenChange={(open) => !open && onClose()}
      title={t("appSettings.add")}
      description={t("appSettings.addHint")}
      submitLabel={t("appSettings.add")}
      done={t("appSettings.added")}
      onSubmit={async (v) => {
        const made = await atField(form, "appId", t("appSettings.idUnknown"), () => api.post<AppSettings>("apps", v));
        // The page of the app needs the list that it is in.
        await queries.fetchQuery({ ...servedQuery, staleTime: 0 });
        void navigate({ to: "/settings", search: { app: made.app.appId } });
      }}
    >
      <FormField control={form.control} name="appId" label={t("appSettings.id")} description={t("appSettings.idHint")}>
        {(field) => <Input {...field} autoComplete="off" spellCheck={false} className="font-mono" />}
      </FormField>
    </FormDialog>
  );
}
