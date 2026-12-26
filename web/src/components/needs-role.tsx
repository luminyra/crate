import { Lock } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useMaySet } from "@/context/session";

// NeedsRole tells who may only read the settings which role changes them.
export function NeedsRole() {
  const { t } = useTranslation();
  if (useMaySet()) return null;
  return (
    <p className="flex items-start gap-2 text-sm text-pretty text-muted-foreground">
      <Lock className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      {t("appSettings.needsRole")}
    </p>
  );
}
