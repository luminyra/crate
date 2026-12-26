import { HomeBody, Unserved, useHost } from "@luminyra/console/embed";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { Waiting, waiting } from "@/features/overview/waiting";
import { bytes, count } from "@/lib/format";
import { overviewQuery } from "@/lib/queries";
import { inAll, today, total } from "@/lib/usage";

// Home is crate on the first page of a unified console: what is stored, what
// comes in today, what never arrived in the last 30 days, and what needs
// somebody's eye.
export function Home() {
  const { t } = useTranslation();
  const { me } = useSession();
  const app = useHost()?.app || undefined;
  const served = !app || me.apps.some((a) => a.appId === app);
  const { data: o, error } = useQuery({ ...overviewQuery(app), enabled: served });
  if (!served) return <Unserved />;
  return (
    <HomeBody
      loading={!o}
      error={o ? null : error}
      figures={[
        { label: t("overview.bytes"), value: bytes(total(o).bytes) },
        { label: t("overview.today"), value: count(today(o).all) },
        { label: t("overview.abandonedLately"), value: count(inAll(o).abandoned) },
      ]}
      count={waiting(o, me.apps, app)}
      done={t("overview.todoNone")}
    >
      <Waiting overview={o} app={app} />
    </HomeBody>
  );
}
