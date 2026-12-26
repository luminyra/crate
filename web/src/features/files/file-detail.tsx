import { DetailHeader } from "@luminyra/console/detail-header";
import { Copyable, Facts } from "@luminyra/console/facts";
import { moreLink } from "@luminyra/console/overview";
import { Section } from "@luminyra/console/section";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Info } from "lucide-react";
import { useTranslation } from "react-i18next";

import { AppName } from "@/components/app-name";
import { Detail } from "@/components/detail";
import { iconOf } from "@/components/file-mark";
import { State } from "@/components/state";
import { UploaderName } from "@/components/uploader-name";
import { useMayChange, useSession } from "@/context/session";
import { useRememberApp } from "@/hooks/use-apps";
import { useWords } from "@/hooks/use-words";
import type { FileDetail, Variant } from "@/lib/api";
import { bytes, int, when } from "@/lib/format";
import { fileQuery } from "@/lib/queries";

import { Content } from "./content";
import { DeleteDialog } from "./delete-dialog";
import { History } from "./history";

const route = getRouteApi("/files/$app/$uploader/$name");

// FileDetailPage is everything that crate knows of a file: what it is and
// whose, where it stands, its content for an admin who opens it, who may have
// it and until when, and what operators did with it.
export function FileDetailPage() {
  const { app, uploader, name } = route.useParams();
  const key = `${uploader}/${name}`;
  useRememberApp(app);
  const q = useQuery(fileQuery(app, key));
  return (
    <Detail query={q} title={key}>
      {(d) => <FilePage detail={d} />}
    </Detail>
  );
}

function FilePage({ detail: d }: { detail: FileDetail }) {
  const { t } = useTranslation();
  const mayChange = useMayChange();
  const words = useWords();
  const { file: f } = d;
  const gone = f.state === "FILE_STATE_DELETED";
  const pending = f.state === "FILE_STATE_PENDING";
  return (
    <>
      <DetailHeader
        name={f.name || t("files.unnamed")}
        nameClassName="[overflow-wrap:anywhere]"
        icon={iconOf(f.contentType)}
        status={<State state={f.state} />}
        description={<AppName app={f.appId} />}
        actions={mayChange && !gone && <DeleteDialog file={f} />}
        label={t("files.facts")}
        facts={[
          [t("common.type"), words.type(f.contentType)],
          [t("common.size"), <span key="size" className="font-medium tabular-nums">{bytes(int(f.size))}</span>],
          [t("common.purpose"), <Link key="purpose" to="/files" search={{ app: f.appId, purpose: f.purpose }} className="text-link hover:underline">{f.purpose}</Link>],
          [t("common.uploader"), <UploaderName key="uploader" app={f.appId} id={f.uploader} kind={f.uploaderKind} whole />],
          [t("common.uploaded"), <When key="created" value={f.createTime} />],
          gone ? [t("files.deleted"), <When key="deleted" value={f.deleteTime} />] : pending ? [t("files.completeBy"), <When key="until" value={d.uploadUntil} />] : [t("files.expires"), f.expireTime ? <When key="expires" value={f.expireTime} /> : t("files.never")],
        ]}
      />
      <Notice detail={d} />
      <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-[minmax(0,1fr)_24rem]">
        <div className="flex min-w-0 flex-col gap-5">
          {!gone && !pending && <Content file={f} />}
          {!gone && !!d.variants?.length && <Variants variants={d.variants} />}
          <History file={f} />
        </div>
        <div className="flex min-w-0 flex-col gap-5">
          {!gone && <Rules detail={d} />}
          <Technical detail={d} />
        </div>
      </div>
    </>
  );
}

// Notice says what is out of the ordinary with a file.
function Notice({ detail: { file: f, ...d } }: { detail: FileDetail }) {
  const { t } = useTranslation();
  const said = [
    f.state === "FILE_STATE_DELETED" && t(f.completeTime ? "files.notice.deleted" : "files.notice.givenUp"),
    f.state === "FILE_STATE_PENDING" && t("files.notice.pending", { time: when(d.uploadUntil) }),
    d.uploaderDeleted && t("files.notice.uploaderDeleted"),
    !d.purposeConfigured && t("files.notice.purposeGone", { purpose: f.purpose }),
  ].filter((x) => x !== false && x !== undefined);
  if (!said.length) return null;
  return (
    <aside aria-label={t("files.notice.label")} className="mb-5 flex items-start gap-3 rounded-xl border bg-muted/50 px-4 py-3 text-sm sm:px-5">
      <Info className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <div className="flex min-w-0 flex-col gap-1.5 text-pretty">{said.map((x) => <p key={x}>{x}</p>)}</div>
    </aside>
  );
}

// Variants are the smaller versions that apps can ask for.
function Variants({ variants }: { variants: Variant[] }) {
  const { t } = useTranslation();
  const words = useWords();
  return (
    <Section title={t("files.variants")} description={t("files.variantsHint")}>
      <Facts items={variants.map((v) => [v.name, <span key={v.name}>{words.variant(v)}<span className="text-muted-foreground"> · {v.format?.toUpperCase()}{!!v.quality && ` · ${t("rules.variant.quality", { quality: v.quality })}`}</span></span>])} />
    </Section>
  );
}

// Rules are what the file's purpose says of it.
function Rules({ detail: d }: { detail: FileDetail }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const words = useWords();
  const p = me.apps.find((a) => a.appId === d.file.appId)?.purposes?.find((p) => p.name === d.file.purpose);
  return (
    <Section title={t("files.rules")} action={p && <Link to="/purposes/$app/$purpose" params={{ app: d.file.appId, purpose: p.name }} className={moreLink}>{t("files.toRules")}</Link>}>
      <Facts
        items={[
          [t("rules.whoDownloads"), words.downloads(d.downloads)],
          !!p && [t("rules.kept"), words.retention(p)],
          !!p && d.file.uploaderKind !== "UPLOADER_KIND_BACKEND" && [t("rules.afterwards"), t(p.keepDeleted ? "rules.keeps" : "rules.deletes")],
        ]}
      />
    </Section>
  );
}

// Technical is what a programmer asks for.
function Technical({ detail: { file: f, ...d } }: { detail: FileDetail }) {
  const { t } = useTranslation();
  const parts = d.partCount ?? 0;
  return (
    <Section title={t("files.technical")} description={t("files.technicalHint")}>
      <Facts
        items={[
          [t("files.key"), <Copyable key="key" value={f.key} />],
          [t("files.contentType"), <code key="type" className="font-mono text-[13px] [overflow-wrap:anywhere]">{f.contentType}</code>],
          !!d.bucket && [t("purpose.bucket"), <code key="bucket" className="font-mono text-[13px] [overflow-wrap:anywhere]">{d.bucket}</code>],
          !!d.object && [t("files.object"), <Copyable key="object" value={d.object} />],
          !!d.sha256 && [t("files.sha256"), <Copyable key="sha256" value={d.sha256} />],
          !!f.completeTime && [t("files.completed"), <When key="completed" value={f.completeTime} />],
          parts > 1 && [t("files.parts"), t("files.partsOf", { count: parts, size: bytes(int(d.partSize)) })],
          !!d.uploadId && [t("files.uploadId"), <Copyable key="upload" value={d.uploadId} />],
        ]}
      />
    </Section>
  );
}
