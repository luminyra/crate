import { DataTable } from "@luminyra/console/data-table/data-table";
import type { Person as Of } from "@luminyra/console/embed";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { columns } from "@luminyra/console/lib/table";
import { moreLink } from "@luminyra/console/overview";
import { List, Section } from "@luminyra/console/section";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { FileLink } from "@/components/file-link";
import { State } from "@/components/state";
import { UploaderHolds, UploaderToday } from "@/components/uploader-usage";
import { useSession } from "@/context/session";
import type { FileInfo } from "@/lib/api";
import { bytes, int } from "@/lib/format";
import { latestFilesQuery, uploaderQuery } from "@/lib/queries";

// Person is what crate knows of one user of one app, for the page about them
// in a unified console: their newest files, what all of them hold, and what
// they uploaded today against the limits.
export function Person({ app, user }: Of) {
  const { t } = useTranslation();
  const { me } = useSession();
  if (!me.apps.some((a) => a.appId === app)) return <p className="text-sm text-muted-foreground">{t("embed.unserved", { name: "crate" })}</p>;
  return (
    <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-[minmax(0,1fr)_22rem]">
      <Latest app={app} user={user} />
      <Usage app={app} user={user} />
    </div>
  );
}

function Latest({ app, user }: Of) {
  const { t } = useTranslation();
  const q = useQuery(latestFilesQuery(app, user));
  const col = columns<FileInfo>();
  const cols = col.columns([
    col.display({ id: "file", header: t("files.one"), meta: { className: "sm:max-w-72" }, cell: ({ row }) => <FileLink file={row.original} /> }),
    col.display({ id: "purpose", header: t("common.purpose"), cell: ({ row }) => <span className="[overflow-wrap:anywhere]">{row.original.purpose}</span> }),
    col.display({ id: "size", header: t("common.size"), meta: { align: "right" }, cell: ({ row }) => <span className="whitespace-nowrap">{bytes(int(row.original.size))}</span> }),
    col.display({ id: "state", header: t("common.state"), meta: { aside: true }, cell: ({ row }) => <State state={row.original.state} /> }),
    col.display({ id: "time", header: t("common.uploaded"), cell: ({ row }) => <When value={row.original.createTime} /> }),
  ]);
  return (
    <Section flush title={t("embedded.latest")} action={!!q.data?.length && <Link to="/files" search={{ app, uploader: user }} className={moreLink}>{t("embedded.all")}</Link>}>
      <DataTable columns={cols} rowId={(f) => f.key} data={q.data} loading={q.isPending} error={q.error} empty={t("embedded.none")} />
    </Section>
  );
}

function Usage({ app, user }: Of) {
  const { t } = useTranslation();
  const { data: u, error } = useQuery(uploaderQuery(app, user));
  return (
    <Section flush={!u} title={t("usage.title")} description={u?.deleted ? t("usage.deleted") : undefined}>
      {u ? (
        <>
          <UploaderHolds uploader={u} />
          <div className="border-t pt-4">
            <UploaderToday uploader={u} />
          </div>
        </>
      ) : error ? (
        <ErrorAlert error={error} className="m-4 w-auto" />
      ) : (
        <List loading />
      )}
    </Section>
  );
}
