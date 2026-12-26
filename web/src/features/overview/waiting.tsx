import { moreLink, Todo } from "@luminyra/console/overview";
import { Link } from "@tanstack/react-router";
import { CloudAlert, FolderX, Settings2 } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { useApps } from "@/hooks/use-apps";
import type { App, Overview } from "@/lib/api";
import { bytes, count, percent } from "@/lib/format";
import { failing, leftover } from "@/lib/usage";

// How many purposes are named one by one.
const most = 3;

// broken are the apps, or the one, whose settings crate cannot use.
const broken = (apps: App[], app?: string) => apps.filter((a) => a.problem && (!app || a.appId === app));

// waiting is how many things need somebody's eye.
export const waiting = (o: Overview | undefined, apps: App[], app?: string) => broken(apps, app).length + (failing(o) ? 1 : 0) + leftover(o, apps).length;

// Waiting is what of an overview needs somebody's eye, and where to look:
// for uploads, at the pending ones, as crate forgets those that were given up.
export function Waiting({ overview: o, app }: { overview?: Overview; app?: string }) {
  const { t } = useTranslation();
  const known = useApps();
  const { me } = useSession();
  const week = failing(o);
  const left = leftover(o, me.apps);
  return (
    <>
      {broken(me.apps, app).map((a) => (
        <Todo key={a.appId} tone="bad" icon={<Settings2 />} title={t("overview.broken", { app: known(a.appId).name })} action={<Link to="/settings" search={{ app: a.appId }} className={moreLink}>{t("overview.fix.broken")}</Link>}>
          {t(a.stopped ? "appSettings.stopped" : "appSettings.kept")}
        </Todo>
      ))}
      {week && (
        <Todo icon={<CloudAlert />} title={t("overview.failing", { share: percent(week.abandoned, week.abandoned + week.completed) })} action={<Link to="/files" search={{ app, state: "pending" }} className={moreLink}>{t("overview.fix.failing")}</Link>}>
          {t("overview.failingNote", { count: week.abandoned })}
        </Todo>
      )}
      {left.slice(0, most).map((h) => (
        <Todo key={`${h.app} ${h.purpose}`} icon={<FolderX />} title={t("overview.leftover", { purpose: h.purpose })} action={<Link to="/files" search={{ app: h.app, purpose: h.purpose }} className={moreLink}>{t("overview.fix.leftover")}</Link>}>
          {t("overview.leftoverNote", { app: known(h.app).name, files: count(h.files), bytes: bytes(h.bytes) })}
        </Todo>
      ))}
      {left.length > most && <li className="px-4 py-3 text-xs text-muted-foreground sm:px-5">{t("overview.moreLeftover", { count: left.length - most })}</li>}
    </>
  );
}
