import { Button } from "@luminyra/console/ui/button";
import { Plus } from "lucide-react";
import { lazy, Suspense, useState } from "react";
import { useTranslation } from "react-i18next";

import { useMaySet } from "@/context/session";

const AddApp = lazy(() => import("@/features/settings/add-app").then((m) => ({ default: m.AddApp })));

// AddAppButton has crate serve another app of ward, appId if it is known. It is
// not there for who may not.
export function AddAppButton({ appId, primary }: { appId?: string; primary?: boolean }) {
  const { t } = useTranslation();
  const [adding, setAdding] = useState(false);
  if (!useMaySet()) return null;
  return (
    <>
      <Button variant={primary ? "default" : "outline"} onClick={() => setAdding(true)}>
        <Plus />
        {t("appSettings.add")}
      </Button>
      {adding && <Suspense><AddApp appId={appId} onClose={() => setAdding(false)} /></Suspense>}
    </>
  );
}
