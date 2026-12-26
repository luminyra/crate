import { AppMark } from "@luminyra/console/app-mark";
import { StatusPill } from "@luminyra/console/cells";
import { useHost } from "@luminyra/console/embed";
import { EmptyState } from "@luminyra/console/empty-state";
import { moreLink } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { buttonVariants } from "@luminyra/console/ui/button";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { FolderOpen, Plus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { NeedsRole } from "@/components/needs-role";
import { NoApps } from "@/components/no-apps";
import { Trouble } from "@/components/trouble";
import { useMaySet, useSession } from "@/context/session";
import { Leftover } from "@/features/settings/leftover";
import { useApps } from "@/hooks/use-apps";
import { useWords } from "@/hooks/use-words";
import type { App, Purpose } from "@/lib/api";
import { bytes, count } from "@/lib/format";
import { mostPurposes } from "@/lib/purpose-form";
import { overviewQuery } from "@/lib/queries";
import { type Held, held, leftover } from "@/lib/usage";

import { LimitsButton } from "./limits";
import { Rules, Term } from "./rules";

const route = getRouteApi("/purposes");
const everyApp = "every";

// PurposesPage is the rules of each app, in words: what it takes files for, from
// whom and for whom, how large and for how long, and what a user may upload in a
// day. Who may change settings changes them from here.
export function PurposesPage() {
  const { t } = useTranslation();
  const { me } = useSession();
  const hosted = !!useHost();
  const navigate = useNavigate();
  const known = useApps();
  const { app } = route.useSearch();
  const { data: overview } = useQuery(overviewQuery(app));
  const shown = me.apps.filter((a) => !app || a.appId === app);
  const holds = held(overview);
  return (
    <>
      <PageHeader
        title={t("nav.pages.purposes")}
        description={t("purposes.description")}
        actions={me.apps.length > 1 && !hosted && <SelectDropdown aria-label={t("common.app")} className="w-44" value={app ?? everyApp} items={[{ value: everyApp, label: t("overview.everyApp") }, ...me.apps.map((a) => ({ value: a.appId, label: known(a.appId).name }))]} onChange={(v) => void navigate({ to: "/purposes", search: { app: v === everyApp ? undefined : v }, replace: true })} />}
      />
      <div className="flex flex-col gap-5">
        {shown.length > 0 && <NeedsRole />}
        {shown.map((a) => <AppRules key={a.appId} app={a} holds={holds.filter((h) => h.app === a.appId)} left={leftover(overview, me.apps).filter((h) => h.app === a.appId)} />)}
        {shown.length === 0 && (me.apps.length === 0 ? <NoApps /> : <EmptyState>{t("purposes.noApp")}</EmptyState>)}
      </div>
    </>
  );
}

// AppRules is one app: what holds for all of its files, then its purposes.
function AppRules({ app: a, holds, left }: { app: App; holds: Held[]; left: Held[] }) {
  const { t } = useTranslation();
  const app = useApps()(a.appId);
  const words = useWords();
  const maySet = useMaySet();
  const purposes = a.purposes ?? [];
  return (
    <section aria-label={app.name} className="min-w-0 overflow-hidden rounded-xl border bg-card">
      <div className="flex flex-wrap items-center justify-between gap-x-10 gap-y-4 px-4 py-4 sm:px-5">
        <div className="flex min-w-0 items-center gap-3">
          <AppMark {...app} size="md" beside />
          <div className="min-w-0">
            <span className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
              <h2 className="text-section">{app.name}</h2>
              {!a.enabled && <StatusPill tone="warn">{t("appSettings.off")}</StatusPill>}
            </span>
            <p className="text-xs text-muted-foreground">{t("purposes.count", { count: purposes.length })}</p>
          </div>
        </div>
        <dl className="flex flex-wrap gap-x-10 gap-y-3 text-sm">
          <Term label={t("purposes.daily")}>{words.limits(a.limits)}</Term>
          <Term label={t("purposes.webhook")}>{a.webhookHost ? <span className="[overflow-wrap:anywhere]">{a.webhookHost}</span> : <span className="text-muted-foreground">{t("purposes.noWebhook")}</span>}</Term>
        </dl>
        <div className="flex w-full flex-wrap items-center gap-2">
          {maySet && !a.stopped && (
            <>
              {purposes.length < mostPurposes && (
                <Link to="/purposes/$app/+new" params={{ app: a.appId }} className={cn(buttonVariants({ size: "sm", variant: "outline" }))}>
                  <Plus />
                  {t("purposes.add")}
                  <span className="sr-only"> {app.name}</span>
                </Link>
              )}
              <LimitsButton app={a} name={app.name} />
            </>
          )}
          <Link to="/settings" search={{ app: a.appId }} className={`${moreLink} sm:ml-auto`}>
            {t("purposes.settings")}
            <span className="sr-only"> {app.name}</span>
          </Link>
        </div>
      </div>
      {a.problem && (
        <Trouble title={t("appSettings.problem")} className="mx-4 mb-4 sm:mx-5">
          <p>{t(a.stopped ? "appSettings.stopped" : "appSettings.kept")}</p>
          <Link to="/settings" search={{ app: a.appId }} className={moreLink}>{t("appSettings.toRepair")}</Link>
        </Trouble>
      )}
      <Leftover app={a.appId} held={left} className="mx-4 mb-4 sm:mx-5" />
      {purposes.length > 0 ? <ul className="divide-y border-t">{purposes.map((p) => <PurposeRules key={p.name} app={a.appId} purpose={p} held={holds.find((h) => h.purpose === p.name)} />)}</ul> : <p className="border-t px-5 py-4 text-sm text-pretty text-muted-foreground">{t(a.stopped ? "purposes.unknown" : "purposes.none")}</p>}
    </section>
  );
}

function PurposeRules({ app, purpose: p, held: h }: { app: string; purpose: Purpose; held?: Held }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  return (
    <li className="grid gap-x-8 gap-y-3 px-4 py-4 sm:px-5 lg:grid-cols-[13rem_minmax(0,1fr)]">
      <div className="flex min-w-0 flex-col gap-1">
        <h3 className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 font-medium">
          <FolderOpen className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <span className="[overflow-wrap:anywhere]">{p.name}</span>
          {p.closed && <StatusPill tone="off">{t("purpose.closed")}</StatusPill>}
        </h3>
        {h && <p className="text-xs text-muted-foreground tabular-nums">{h.files ? t("overview.holds", { files: count(h.files), bytes: bytes(h.bytes) }) : t("purpose.noFiles")}</p>}
        <p className="flex gap-x-4">
          {maySet && (
            <Link to="/purposes/$app/$purpose" params={{ app, purpose: p.name }} className={moreLink}>
              {t("common.edit")}
              <span className="sr-only"> {p.name}</span>
            </Link>
          )}
          <Link to="/files" search={{ app, purpose: p.name }} className={moreLink}>
            {t("purposes.seeFiles")}
            <span className="sr-only"> {p.name}</span>
          </Link>
        </p>
      </div>
      <Rules purpose={p} />
    </li>
  );
}
