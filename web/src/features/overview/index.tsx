import { AppMark } from "@luminyra/console/app-mark";
import { BarList } from "@luminyra/console/charts/bar-list";
import { StateBar } from "@luminyra/console/charts/state-bar";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { useHost } from "@luminyra/console/embed";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { columns } from "@luminyra/console/lib/table";
import { moreLink, overviewColumns, Picture, Todos } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { Figure, Figures, Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { CloudOff, CloudUpload, Files, HardDrive } from "lucide-react";
import { type CSSProperties, lazy, Suspense, useState } from "react";
import { useTranslation } from "react-i18next";

import { AddAppButton } from "@/components/add-app-button";
import { AppName } from "@/components/app-name";
import { NoApps } from "@/components/no-apps";
import { useSession } from "@/context/session";
import { useApps } from "@/hooks/use-apps";
import type { Overview } from "@/lib/api";
import { bytes, count, int, percent } from "@/lib/format";
import { overviewQuery } from "@/lib/queries";
import { byDay, type Held, held, inAll, today, total, week } from "@/lib/usage";

import { Waiting, waiting } from "./waiting";

const Daily = lazy(() => import("./daily").then((m) => ({ default: m.Daily })));

const route = getRouteApi("/");
const everyApp = "every";

// OverviewPage answers, for one app or all: how much is stored, how much comes
// in and how much of it never arrives; what needs somebody's eye; and which
// apps and purposes the room goes to.
export function OverviewPage() {
  const { t } = useTranslation();
  const { me } = useSession();
  const hosted = !!useHost();
  const { app } = route.useSearch();
  const navigate = useNavigate();
  const known = useApps();
  const q = useQuery(overviewQuery(app));
  const o = q.data;
  const go = (app?: string) => void navigate({ to: "/", search: { app }, replace: true });
  if (me.apps.length === 0) {
    return (
      <>
        <PageHeader title={t("nav.pages.overview")} description={t("overview.description")} />
        <NoApps />
      </>
    );
  }
  return (
    <>
      <PageHeader
        title={t("nav.pages.overview")}
        description={t("overview.description")}
        actions={
          <>
            {me.apps.length > 1 && !hosted && <SelectDropdown aria-label={t("common.app")} className="w-44" value={app ?? everyApp} items={[{ value: everyApp, label: t("overview.everyApp") }, ...me.apps.map((a) => ({ value: a.appId, label: known(a.appId).name }))]} onChange={(v) => go(v === everyApp ? undefined : v)} />}
            {me.apps.length > 0 && !app && <AddAppButton />}
          </>
        }
      />
      <ErrorAlert error={q.error} className="mb-5" />
      {(o || !q.error) && (
        <>
          <Headline overview={o} />
          <div className={overviewColumns}>
            <div>
              <Todos title={t("overview.todo")} count={waiting(o, me.apps, app)} done={t("overview.todoNone")} loading={!o}>
                <Waiting overview={o} app={app} />
              </Todos>
              <PerDay overview={o} />
              <Section flush title={t("overview.purposes")} description={t("overview.purposesHint")}>
                <Purposes overview={o} one={!!app || me.apps.length === 1} />
              </Section>
            </div>
            <div>
              {!app && me.apps.length > 1 && <PerApp overview={o} onOpen={go} />}
              <Setup app={app} />
            </div>
          </div>
        </>
      )}
    </>
  );
}

// Headline is what is stored and what comes in, in four figures.
function Headline({ overview: o }: { overview?: Overview }) {
  const { t } = useTranslation();
  const stored = total(o);
  const [now, all, lately] = [today(o), inAll(o), week(o)];
  const ended = all.completed + all.abandoned;
  return (
    <Figures className="mb-5">
      <Figure icon={HardDrive} label={t("overview.bytes")} value={bytes(stored.bytes)} sub={o && t("overview.bytesNote", { size: bytes(stored.files ? stored.bytes / stored.files : 0) })} loading={!o} />
      <Figure icon={Files} label={t("overview.files")} value={count(stored.files)} sub={o && t("overview.filesNote", { count: held(o).filter((h) => h.files > 0).length })} loading={!o} />
      <Figure icon={CloudUpload} label={t("overview.today")} value={count(now.all)} sub={o && t("overview.todayNote", { count: Math.round(lately.all / 7) })} loading={!o} />
      <Figure icon={CloudOff} label={t("overview.abandoned")} value={count(all.abandoned)} sub={o && t("overview.abandonedNote", { share: percent(all.abandoned, ended) })} loading={!o} />
    </Figures>
  );
}

// PerDay is the uploads of the last 30 days: what became of them, or how much
// they brought.
function PerDay({ overview: o }: { overview?: Overview }) {
  const { t } = useTranslation();
  const [by, setBy] = useState<"uploads" | "bytes">("uploads");
  const all = inAll(o);
  return (
    <Section title={t("overview.perDay")} description={t("overview.perDayHint")} action={<Segmented size="sm" label={t("overview.perDayBy")} value={by} onChange={setBy} items={[{ value: "uploads", label: t("overview.byUploads") }, { value: "bytes", label: t("overview.byBytes") }]} />}>
      {!o ? (
        <Skeleton className="h-75 w-full" />
      ) : (
        <>
          {all.all > 0 && by === "uploads" && (
            <StateBar
              label={t("overview.outcomes")}
              parts={[
                { key: "completed", label: t("uploads.completed"), count: all.completed, tone: "ok" },
                { key: "pending", label: t("uploads.pending"), count: all.pending, tone: "info" },
                { key: "abandoned", label: t("uploads.abandoned"), count: all.abandoned, tone: "warn" },
              ]}
            />
          )}
          {all.all > 0 && by === "bytes" && <p className="text-sm">{t("overview.broughtIn", { size: bytes(all.bytes) })}</p>}
          <Suspense fallback={<Skeleton className="h-60 w-full" />}>
            <Daily days={byDay(o)} by={by} />
          </Suspense>
        </>
      )}
    </Section>
  );
}

// Purposes is what the files of each purpose hold, and their part of all.
function Purposes({ overview: o, one }: { overview?: Overview; one: boolean }) {
  const { t } = useTranslation();
  const list = held(o);
  const all = total(o).bytes;
  const col = columns<Held>();
  const cols = col.columns([
    col.display({
      id: "purpose",
      header: t("common.purpose"),
      cell: ({ row: { original: h } }) => (
        <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
          <Link to="/files" search={{ app: h.app, purpose: h.purpose }} className="rounded-sm font-medium outline-ring [overflow-wrap:anywhere] hover:text-brand-ink focus-visible:outline-2">
            {h.purpose}
          </Link>
          {!h.configured && <Badge variant="secondary">{t("overview.gone")}</Badge>}
        </span>
      ),
    }),
    ...(one ? [] : [col.display({ id: "app", header: t("common.app"), meta: { className: "sm:max-w-40" }, cell: ({ row }) => <AppName app={row.original.app} /> })]),
    col.display({ id: "files", header: t("usage.files"), meta: { align: "right" }, cell: ({ row }) => count(row.original.files) }),
    col.display({ id: "bytes", header: t("usage.bytes"), meta: { align: "right" }, cell: ({ row }) => <span className="font-medium">{bytes(row.original.bytes)}</span> }),
    col.display({
      id: "share",
      header: t("overview.share"),
      meta: { className: "sm:w-44" },
      cell: ({ row: { original: h } }) => (
        <span className="flex w-36 items-center gap-2.5 max-sm:justify-end">
          <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted" aria-hidden="true">
            <span className="block h-full w-(--part) rounded-full bg-(--chart-solo)" style={{ "--part": `${all ? (h.bytes / all) * 100 : 0}%` } as CSSProperties} />
          </span>
          <span className="w-10 text-right text-xs text-muted-foreground tabular-nums">{percent(h.bytes, all)}</span>
        </span>
      ),
    }),
  ]);
  return <DataTable columns={cols} rowId={(h) => `${h.app} ${h.purpose}`} data={o && list} loading={!o} pageSize={8} empty={t("overview.noPurposes")} />;
}

// PerApp ranks the apps by what their files hold, each opening its own
// overview.
function PerApp({ overview: o, onOpen }: { overview?: Overview; onOpen: (app: string) => void }) {
  const { t } = useTranslation();
  const known = useApps();
  const apps = (o?.apps ?? []).map((a) => ({ ...known(a.appId), files: int(a.files), bytes: int(a.bytes) })).sort((a, b) => b.bytes - a.bytes);
  const few = 6;
  return (
    <Section title={t("overview.perApp")} description={t("overview.perAppHint")}>
      {!o ? (
        <Skeleton className="h-32 w-full" />
      ) : (
        <BarList
          label={t("overview.perApp")}
          format={bytes}
          total={apps.reduce((n, a) => n + a.bytes, 0)}
          items={apps.slice(0, few).map((a) => ({ key: a.id, name: a.name, label: a.name, icon: <AppMark id={a.id} name={a.name} icon={a.icon} size="sm" beside />, value: a.bytes, note: t("overview.fileCount", { count: a.files, files: count(a.files) }), onOpen: () => onOpen(a.id) }))}
          empty={t("overview.noFiles")}
        />
      )}
    </Section>
  );
}

// Setup is how the app is set up, or how many there are.
function Setup({ app }: { app?: string }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const one = me.apps.length === 1 ? me.apps[0] : me.apps.find((a) => a.appId === app);
  const number = (n: number) => <span className="font-medium tabular-nums">{count(n)}</span>;
  return (
    <Section title={t("overview.setup")} action={<Link to="/purposes" search={{ app }} className={moreLink}>{t("overview.allSetup")}</Link>}>
      <div className="flex items-center gap-4">
        <Picture />
        <p className="text-xs text-pretty text-muted-foreground">{t("overview.setupHint")}</p>
      </div>
      <Facts
        align="end"
        items={
          one
            ? [
                [t("common.purpose"), number(one.purposes?.length ?? 0)],
                [t("purposes.dailyUploads"), number(int(one.limits?.dailyUploads))],
                [t("purposes.dailyBytes"), <span key="bytes" className="font-medium tabular-nums">{bytes(int(one.limits?.dailyBytes))}</span>],
              ]
            : [
                [t("common.app"), number(me.apps.length)],
                [t("common.purpose"), number(me.apps.reduce((n, a) => n + (a.purposes?.length ?? 0), 0))],
              ]
        }
      />
    </Section>
  );
}
