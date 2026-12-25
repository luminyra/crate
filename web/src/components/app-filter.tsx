import { useHost } from "@luminyra/console/embed";
import { PickFilter } from "@luminyra/console/filters";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { useApps } from "@/hooks/use-apps";

// AppFilter narrows a list to one app. In a unified console the app is picked
// there, for every page.
export function AppFilter({ value, onChange }: { value: string | undefined; onChange: (app: string | undefined) => void }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const known = useApps();
  if (useHost() || me.apps.length < 2) return null;
  return <PickFilter label={t("common.app")} value={value} items={me.apps.map((a) => ({ value: a.appId, label: known(a.appId).name }))} onChange={onChange} />;
}
