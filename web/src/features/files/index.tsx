import { AppMark } from "@luminyra/console/app-mark";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { useHost } from "@luminyra/console/embed";
import { Filters, PickFilter, RangeFilter, TextFilter } from "@luminyra/console/filters";
import { columns } from "@luminyra/console/lib/table";
import { useFilters } from "@luminyra/console/lib/use-filters";
import { PageHeader } from "@luminyra/console/page-header";
import { List, ListItem, Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Card } from "@luminyra/console/ui/card";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { useTranslation } from "react-i18next";

import { FileLink } from "@/components/file-link";
import { State, type StateName, stateNames, states } from "@/components/state";
import { UploaderName } from "@/components/uploader-name";
import { UploaderHolds, UploaderToday } from "@/components/uploader-usage";
import { useSession } from "@/context/session";
import { useApps, useFilesApp, useRememberApp } from "@/hooks/use-apps";
import type { FileInfo } from "@/lib/api";
import { families } from "@/lib/content";
import { span } from "@/lib/days";
import { bytes, count, int } from "@/lib/format";
import { partsOf } from "@/lib/key";
import { filesQuery, overviewQuery, pageSize, uploaderQuery, usePages } from "@/lib/queries";

const route = getRouteApi("/files");

// FilesPage lists the files of one app, in every state. crate has no list of
// every app's: where none is picked, one is chosen first.
export function FilesPage() {
  const app = useFilesApp();
  useRememberApp(app);
  return app ? <FileList key={app} app={app} /> : <PickApp />;
}

function FileList({ app }: { app: string }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const hosted = !!useHost();
  const navigate = useNavigate();
  const known = useApps();
  const { app: _, ...search } = route.useSearch();
  // The largest files are listed for an app alone, not for one uploader.
  const order = search.uploader ? undefined : search.order;
  const { set, put, active, key } = useFilters({ ...search, order });
  const list = usePages(filesQuery(app, { uploader: search.uploader, purpose: search.purpose, type_family: search.type, state: search.state && states[search.state as StateName], ...span(search.from, search.to), order: order && "FILE_ORDER_LARGEST" }));
  const purposes = [...new Set([...(me.apps.find((a) => a.appId === app)?.purposes ?? []).map((p) => p.name), ...(search.purpose ? [search.purpose] : [])])];
  const look = (typed: string | undefined) => {
    const parts = partsOf(typed ?? "");
    if (parts) void navigate({ to: "/files/$app/$uploader/$name", params: { app, ...parts } });
    else put({ uploader: typed, order: undefined });
  };
  const col = columns<FileInfo>();
  const cols = col.columns([
    col.display({ id: "file", header: t("files.one"), meta: { className: "sm:max-w-80" }, cell: ({ row }) => <FileLink file={row.original} /> }),
    col.display({ id: "purpose", header: t("common.purpose"), cell: ({ row }) => <span className="[overflow-wrap:anywhere]">{row.original.purpose}</span> }),
    ...(search.uploader ? [] : [col.display({ id: "uploader", header: t("common.uploader"), cell: ({ row: { original: f } }) => <UploaderName app={app} id={f.uploader} kind={f.uploaderKind} /> })]),
    col.display({ id: "size", header: t("common.size"), meta: { align: "right" }, cell: ({ row }) => <span className="whitespace-nowrap">{bytes(int(row.original.size))}</span> }),
    col.display({ id: "state", header: t("common.state"), meta: { aside: true }, cell: ({ row }) => <State state={row.original.state} /> }),
    col.display({ id: "time", header: t("common.uploaded"), cell: ({ row }) => <When value={row.original.createTime} /> }),
  ]);
  return (
    <>
      <PageHeader
        title={t("nav.pages.files")}
        description={t("files.description")}
        actions={me.apps.length > 1 && !hosted && <SelectDropdown aria-label={t("common.app")} className="w-44" value={app} items={me.apps.map((a) => ({ value: a.appId, label: known(a.appId).name }))} onChange={(app) => void navigate({ to: "/files", search: { app }, replace: true })} />}
      />
      {search.uploader && <Of app={app} id={search.uploader} />}
      <Card className="gap-0 py-0">
        <Filters
          active={active}
          onClear={() => void navigate({ to: "/files", search: { app }, replace: true })}
          quick={!search.uploader && <Segmented size="sm" label={t("files.order")} value={order ?? "newest"} onChange={(v) => put({ order: v === "largest" ? v : undefined })} items={[{ value: "newest", label: t("files.newest") }, { value: "largest", label: t("files.largest") }]} />}
          search={<TextFilter search className="sm:w-72" label={t("files.look")} value={search.uploader} onChange={look} />}
        >
          <PickFilter label={t("common.purpose")} value={search.purpose} items={purposes.map((p) => ({ value: p, label: p }))} onChange={set("purpose")} />
          <PickFilter label={t("files.kind")} value={search.type} items={families.map((f) => ({ value: f, label: t(`families.${f}`) }))} onChange={set("type")} />
          <PickFilter label={t("common.state")} value={search.state} items={stateNames.map((s) => ({ value: s, label: t(`states.${s}`) }))} onChange={set("state")} />
          <RangeFilter label={t("filters.dates")} from={search.from} to={search.to} onChange={(from, to) => put({ from, to })} />
        </Filters>
        <DataTable error={list.error} key={key} columns={cols} rowId={(f) => f.key} loading={list.loading} empty={list.cursor.hasMore ? t("files.goOn") : active ? t("common.noMatches") : t("files.none")} pageSize={pageSize} cursor={list.cursor} />
      </Card>
    </>
  );
}

// Of is the user, machine or backend whose files are listed. An ID that is
// still being typed is nobody's, which the list says by itself.
function Of({ app, id }: { app: string; id: string }) {
  const { t } = useTranslation();
  const { data: u } = useQuery(uploaderQuery(app, id));
  if (!u || (!int(u.files) && !int(u.todayUploads))) return null;
  return (
    <Section className="mb-5" title={t("usage.title")} description={u.deleted ? t("usage.deleted") : undefined}>
      <div className="grid gap-x-12 gap-y-5 md:grid-cols-2">
        <UploaderHolds uploader={u} />
        <UploaderToday uploader={u} />
      </div>
    </Section>
  );
}

// PickApp chooses the app whose files to list, where the host is at every app.
function PickApp() {
  const { t } = useTranslation();
  const { me } = useSession();
  const known = useApps();
  const { data: o } = useQuery(overviewQuery());
  return (
    <>
      <PageHeader title={t("nav.pages.files")} description={t("files.description")} />
      <Section flush title={t("files.pickApp")}>
        <List>
          {me.apps.map(({ appId }) => {
            const app = known(appId);
            const held = o?.apps?.find((a) => a.appId === appId);
            return (
              <ListItem key={appId} className="relative min-h-15 hover:bg-muted/50">
                <span className="flex min-w-0 items-center gap-3">
                  <AppMark {...app} size="sm" beside />
                  <span className="flex min-w-0 flex-col leading-snug">
                    <Link to="/files" search={{ app: appId }} className="truncate rounded-sm font-medium outline-ring after:absolute after:inset-0 focus-visible:outline-2">
                      {app.name}
                    </Link>
                    {held && <span className="text-xs text-muted-foreground tabular-nums">{t("overview.holds", { files: count(int(held.files)), bytes: bytes(int(held.bytes)) })}</span>}
                  </span>
                </span>
                <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              </ListItem>
            );
          })}
        </List>
      </Section>
    </>
  );
}
