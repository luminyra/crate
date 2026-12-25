import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { short } from "@/lib/key";

// OperatorName is who did something. crate knows operators by their ID at
// ward; the one who is signed in is named.
export function OperatorName({ id }: { id: string }) {
  const { t } = useTranslation();
  const { me } = useSession();
  if (id === me.id) return <span title={id}>{t("audit.you", { name: me.name || short(id) })}</span>;
  return (
    <span title={id} className="font-mono text-[13px] whitespace-nowrap">
      {short(id)}
    </span>
  );
}
