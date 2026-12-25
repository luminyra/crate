import { useHost } from "@luminyra/console/embed";
import { EmptyState } from "@luminyra/console/empty-state";
import { moreLink } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { AppMark } from "@luminyra/console/app-mark";
import { FolderOpen } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { useApps } from "@/hooks/use-apps";
import { useWords } from "@/hooks/use-words";
import type { App, Purpose } from "@/lib/api";
import { bytes, count, int } from "@/lib/format";

const route = getRouteApi("/purposes");
const everyApp = "every";

// PurposesPage is how each app is configured, in words: what it takes files
// for, from whom and for whom, how large and for how long, and what a user may
// upload in a day. It changes nothing: the configuration is crate's file.
export function PurposesPage() {
  const { t } = useTranslation();
  const { me } = useSession();
  const hosted = !!useHost();
  const navigate = useNavigate();
  const known = useApps();
  const { app } = route.useSearch();
  const shown = me.apps.filter((a) => !app || a.appId === app);
  return (
    <>
      <PageHeader
        title={t("nav.pages.purposes")}
        description={t("purposes.description")}
        actions={me.apps.length > 1 && !hosted && <SelectDropdown aria-label={t("common.app")} className="w-44" value={app ?? everyApp} items={[{ value: everyApp, label: t("overview.everyApp") }, ...me.apps.map((a) => ({ value: a.appId, label: known(a.appId).name }))]} onChange={(v) => void navigate({ to: "/purposes", search: { app: v === everyApp ? undefined : v }, replace: true })} />}
      />
      <div className="flex flex-col gap-5">
        {shown.map((a) => <AppRules key={a.appId} app={a} />)}
        {shown.length === 0 && <EmptyState>{t("purposes.noApp")}</EmptyState>}
      </div>
    </>
  );
}

// AppRules is one app: what holds for all of its files, then its purposes.
function AppRules({ app: a }: { app: App }) {
  const { t } = useTranslation();
  const app = useApps()(a.appId);
  const purposes = a.purposes ?? [];
  return (
    <section aria-label={app.name} className="min-w-0 overflow-hidden rounded-xl border bg-card">
      <div className="flex flex-wrap items-center justify-between gap-x-10 gap-y-4 px-4 py-4 sm:px-5">
        <div className="flex min-w-0 items-center gap-3">
          <AppMark {...app} size="md" beside />
          <div className="min-w-0">
            <h2 className="text-section">{app.name}</h2>
            <p className="text-xs text-muted-foreground">{t("purposes.count", { count: purposes.length })}</p>
          </div>
        </div>
        <dl className="flex flex-wrap gap-x-10 gap-y-3 text-sm">
          <Term label={t("purposes.daily")}>{t("purposes.dailyOf", { uploads: count(int(a.limits?.dailyUploads)), bytes: bytes(int(a.limits?.dailyBytes)) })}</Term>
          <Term label={t("purposes.webhook")}>{a.webhookHost ? <span className="[overflow-wrap:anywhere]">{a.webhookHost}</span> : <span className="text-muted-foreground">{t("purposes.noWebhook")}</span>}</Term>
        </dl>
      </div>
      {purposes.length > 0 ? <ul className="divide-y border-t">{purposes.map((p) => <PurposeRules key={p.name} app={a.appId} purpose={p} />)}</ul> : <p className="border-t px-5 py-4 text-sm text-muted-foreground">{t("overview.noPurposes")}</p>}
    </section>
  );
}

function Term({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="text-xs leading-5 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 text-pretty">{children}</dd>
    </div>
  );
}

function PurposeRules({ app, purpose: p }: { app: string; purpose: Purpose }) {
  const { t } = useTranslation();
  const words = useWords();
  return (
    <li className="grid gap-x-8 gap-y-3 px-4 py-4 sm:px-5 lg:grid-cols-[13rem_minmax(0,1fr)]">
      <div className="flex min-w-0 items-start justify-between gap-3 lg:flex-col lg:justify-start lg:gap-1">
        <h3 className="flex min-w-0 items-center gap-2 font-medium">
          <FolderOpen className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <span className="[overflow-wrap:anywhere]">{p.name}</span>
        </h3>
        <Link to="/files" search={{ app, purpose: p.name }} className={moreLink}>
          {t("purposes.seeFiles")}
          <span className="sr-only"> {p.name}</span>
        </Link>
      </div>
      <dl className="grid gap-x-8 gap-y-3 text-sm sm:grid-cols-2 xl:grid-cols-3">
        <Term label={t("rules.whoUploads")}>{words.uploaders(p)}</Term>
        <Term label={t("rules.whoDownloads")}>{words.downloads(p.downloads)}</Term>
        <Term label={t("rules.takes")}>
          {words.types(p).map((x) => <span key={x} className="block">{x}</span>)}
        </Term>
        <Term label={t("rules.kept")}>{words.retention(p)}</Term>
        {!!p.uploaders?.length && <Term label={t("rules.afterwards")}>{t(p.keepDeleted ? "rules.keeps" : "rules.deletes")}</Term>}
        {!!p.variants?.length && (
          <Term label={t("files.variants")}>
            {p.variants.map((v) => (
              <span key={v.name} className="block">
                {v.name} <span className="text-muted-foreground">· {words.variant(v)}</span>
              </span>
            ))}
          </Term>
        )}
      </dl>
    </li>
  );
}
