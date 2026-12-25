import { DataTable } from "@luminyra/console/data-table/data-table";
import { Filters, PickFilter, RangeFilter, TextFilter } from "@luminyra/console/filters";
import { columns } from "@luminyra/console/lib/table";
import { useFilters } from "@luminyra/console/lib/use-filters";
import { PageHeader } from "@luminyra/console/page-header";
import { Card } from "@luminyra/console/ui/card";
import { Hint, When } from "@luminyra/console/when";
import { getRouteApi, Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { actionKey, actions, ActionTile } from "@/components/action-tile";
import { AppFilter } from "@/components/app-filter";
import { AppName } from "@/components/app-name";
import { paramsOf } from "@/components/file-link";
import { OperatorName } from "@/components/operator-name";
import { useSession } from "@/context/session";
import { useWords } from "@/hooks/use-words";
import type { AuditEvent } from "@/lib/api";
import { span } from "@/lib/days";
import { bytes, int } from "@/lib/format";
import { short } from "@/lib/key";
import { auditQuery, pageSize, usePages } from "@/lib/queries";

const route = getRouteApi("/audit");

// AuditPage lists each time an operator opened or deleted a file, the newest
// first: who, which file, why, and what it was.
export function AuditPage() {
  const { t } = useTranslation();
  const { me } = useSession();
  const search = route.useSearch();
  const { set, put, clear, active, key } = useFilters(search);
  const list = usePages(auditQuery({ app_id: search.app, actor_id: search.operator, action: search.action, resource_id: search.file, ...span(search.from, search.to) }));
  const col = columns<AuditEvent>();
  const cols = col.columns([
    col.display({
      id: "action",
      header: t("audit.action"),
      cell: ({ row: { original: e } }) => (
        <span className="flex items-center gap-3">
          <ActionTile action={e.action} />
          <span className="flex min-w-0 flex-col gap-0.5 leading-snug">
            <span className="font-medium">{t(actionKey(e.action))}</span>
            <Resource event={e} />
          </span>
        </span>
      ),
    }),
    col.display({ id: "what", header: t("files.one"), cell: ({ row }) => <What event={row.original} /> }),
    ...(search.app || me.apps.length < 2 ? [] : [col.display({ id: "app", header: t("common.app"), cell: ({ row }) => (row.original.appId ? <AppName app={row.original.appId} /> : "—") })]),
    col.display({ id: "reason", header: t("common.reason"), meta: { className: "sm:max-w-xs", wide: true }, cell: ({ row }) => (row.original.reason ? <span className="text-pretty [overflow-wrap:anywhere]">{row.original.reason}</span> : <span className="text-muted-foreground">{t("audit.noReason")}</span>) }),
    col.display({
      id: "operator",
      header: t("audit.operator"),
      cell: ({ row: { original: e } }) => (
        <Hint content={e.clientIp && t("audit.from", { ip: e.clientIp })}>
          <OperatorName id={e.actorId ?? ""} />
        </Hint>
      ),
    }),
    col.display({ id: "time", header: t("common.time"), cell: ({ row }) => <When value={row.original.time} /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.audit")} description={t("audit.description")} />
      <Card className="gap-0 py-0">
        <Filters active={active} onClear={clear}>
          <PickFilter label={t("audit.action")} value={search.action} items={actions.map((a) => ({ value: a, label: t(actionKey(a)) }))} onChange={set("action")} />
          <AppFilter value={search.app} onChange={set("app")} />
          <TextFilter label={t("audit.operatorId")} value={search.operator} onChange={set("operator")} />
          <TextFilter label={t("files.key")} value={search.file} onChange={set("file")} className="sm:[&_input]:w-52" />
          <RangeFilter label={t("filters.dates")} from={search.from} to={search.to} onChange={(from, to) => put({ from, to })} />
        </Filters>
        <DataTable error={list.error} key={key} columns={cols} rowId={(e) => e.id} loading={list.loading} empty={active ? t("common.noMatches") : t("audit.empty")} pageSize={pageSize} cursor={list.cursor} />
      </Card>
    </>
  );
}

// Resource is the file by the end of its key: the audit log keeps no names.
function Resource({ event: { appId, resourceId = "" } }: { event: AuditEvent }) {
  const { name } = paramsOf("", resourceId);
  if (!appId || !name) return <span className="font-mono text-xs text-muted-foreground">{resourceId}</span>;
  return (
    <Link to="/files/$app/$uploader/$name" params={paramsOf(appId, resourceId)} title={resourceId} className="w-fit rounded-sm font-mono text-xs font-normal text-link outline-ring hover:underline focus-visible:outline-2">
      {short(name)}
    </Link>
  );
}

// What is what the file was then.
function What({ event: { attributes: a = {} } }: { event: AuditEvent }) {
  const words = useWords();
  if (!a.content_type) return <span className="text-muted-foreground">—</span>;
  return (
    <span className="flex min-w-0 flex-col leading-snug max-sm:items-end">
      <span>
        {words.type(a.content_type)} <span className="text-muted-foreground">· {bytes(int(a.size))}</span>
      </span>
      <span className="text-xs text-muted-foreground">{a.purpose}</span>
    </span>
  );
}
