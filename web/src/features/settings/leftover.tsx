import { useTranslation } from "react-i18next";

import { Trouble } from "@/components/trouble";
import { useMaySet } from "@/context/session";
import type { Held } from "@/lib/usage";

import { RestoreButton } from "./restore";

// Leftover says that an app lacks purposes that have files, without which crate
// refuses every save of the app's settings.
export function Leftover({ app, held, className }: { app: string; held: Held[]; className?: string }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  if (!held.length) return null;
  return (
    <Trouble tone="warn" title={t("restore.missing", { count: held.length, names: held.map((h) => h.purpose).join(t("common.listComma")) })} className={className}>
      <p>{t("restore.missingHint", { count: held.length })}</p>
      {maySet && <RestoreButton app={app} held={held} />}
    </Trouble>
  );
}
