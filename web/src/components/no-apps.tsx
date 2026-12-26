import { EmptyState } from "@luminyra/console/empty-state";
import { Section } from "@luminyra/console/section";
import { AppWindow } from "lucide-react";
import { useTranslation } from "react-i18next";

import { AddAppButton } from "@/components/add-app-button";
import { useMaySet } from "@/context/session";

// NoApps stands where the apps would be while crate serves none.
export function NoApps() {
  const { t } = useTranslation();
  const maySet = useMaySet();
  return (
    <Section title={t("appSettings.none")}>
      <div className="flex flex-col items-center gap-1 pb-6">
        <EmptyState icon={AppWindow} className="pb-4">{t(maySet ? "appSettings.noneHint" : "appSettings.noneViewer")}</EmptyState>
        <AddAppButton primary />
      </div>
    </Section>
  );
}
