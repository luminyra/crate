import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { Button } from "@luminyra/console/ui/button";
import { useTranslation } from "react-i18next";

import { Raw } from "@/components/raw";
import { Trouble } from "@/components/trouble";
import { useMaySet } from "@/context/session";
import { useSaveApp } from "@/hooks/use-save-app";
import type { AppSettings } from "@/lib/api";
import type { Held } from "@/lib/usage";

import { RestoreButton } from "./restore";

// Unreadable says that the database has settings that crate cannot use, and what
// it does meanwhile. Saving writes over them with those that are shown. While
// the app is stopped there are none, and what has files must be named again.
export function Unreadable({ settings: s, held }: { settings: AppSettings; held?: Held[] }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const save = useSaveApp();
  return (
    <Trouble title={t("appSettings.problem")}>
      <p>{t(s.app.stopped ? "appSettings.stopped" : "appSettings.kept")}</p>
      <Raw>{s.app.problem}</Raw>
      {maySet && held && (s.app.stopped && held.length > 0 ? (
        <RestoreButton app={s.app.appId} held={held} label={t("appSettings.repair")} />
      ) : (
        <ConfirmDialog
          trigger={<Button size="sm" variant="outline">{t("appSettings.repair")}</Button>}
          tone="default"
          title={t("appSettings.repairTitle")}
          description={t(s.app.stopped ? "appSettings.repairEmpty" : "appSettings.repairKept")}
          confirmLabel={t("common.save")}
          done={t("common.saved")}
          onConfirm={() => save(s, {})}
        />
      ))}
    </Trouble>
  );
}
