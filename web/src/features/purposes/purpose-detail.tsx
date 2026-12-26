import { StatusPill } from "@luminyra/console/cells";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DetailHeader } from "@luminyra/console/detail-header";
import { useAction } from "@luminyra/console/lib/use-action";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { FolderOpen, Lock, LockOpen, Trash2 } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { AppName } from "@/components/app-name";
import { Detail } from "@/components/detail";
import { Missing } from "@/components/missing";
import { NeedsRole } from "@/components/needs-role";
import { Trouble } from "@/components/trouble";
import { aboveBar, SaveBar, Unsaved } from "@/components/unsaved";
import { useMaySet, useSession } from "@/context/session";
import { useRememberApp } from "@/hooks/use-apps";
import { useSaveApp } from "@/hooks/use-save-app";
import { useTyped } from "@/hooks/use-typed";
import { ApiError, type AppSettings, type Purpose } from "@/lib/api";
import { bytes, count, duration, int } from "@/lib/format";
import { changed, draftOf, type Harm, harms, limited, mistakes, mostPurposes, purposeOf, withPurpose } from "@/lib/purpose-form";
import { appSettingsQuery, overviewQuery } from "@/lib/queries";
import { type Held, held } from "@/lib/usage";

import { PurposeFields } from "./purpose-fields";
import { Rules } from "./rules";

const one = getRouteApi("/purposes/$app/$purpose");
const added = getRouteApi("/purposes/$app/+new");

// PurposeDetailPage is one purpose of an app: its rules, which are changed here,
// and what its files keep from being changed.
export function PurposeDetailPage() {
  const { app, purpose } = one.useParams();
  return <Page key={`${app} ${purpose}`} app={app} name={purpose} />;
}

// NewPurposePage is the same form for a purpose that the app is to have.
export function NewPurposePage() {
  const { app } = added.useParams();
  const { name } = added.useSearch();
  return <Page key={app} app={app} preset={name} />;
}

function Page({ app, name, preset }: { app: string; name?: string; preset?: string }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  useRememberApp(app);
  const q = useQuery(appSettingsQuery(app));
  const o = useQuery(overviewQuery(app));
  const title = name ?? t("purposes.new");
  const list = <Link to="/purposes" search={{ app }} />;
  if (q.error instanceof ApiError && q.error.reason === "CRATE_UNKNOWN_APP") return <Missing title={t("missing.app")} link={<Link to="/" />} to={t("missing.toOverview")}>{t("missing.appHint", { id: app })}</Missing>;
  return (
    <Detail query={q} title={title}>
      {(settings) => {
        const was = settings.app.purposes?.find((p) => p.name === name);
        const files = held(o.data).find((h) => h.app === app && h.purpose === (name ?? preset));
        if (name !== undefined && !was) return <Missing title={t("missing.purpose")} link={list} to={t("missing.toPurposes")}>{t("missing.purposeHint", { name })}</Missing>;
        if (settings.app.stopped) return <Missing title={t("appSettings.problem")} link={<Link to="/settings" search={{ app }} />} to={t("appSettings.toRepair")}>{t("appSettings.stopped")}</Missing>;
        if (!maySet) return was ? <ReadOnly app={app} purpose={was} files={files} /> : <Missing title={title} link={list} to={t("missing.toPurposes")}>{t("appSettings.needsRole")}</Missing>;
        if (name === undefined && (settings.app.purposes?.length ?? 0) >= mostPurposes) return <Missing title={title} link={list} to={t("missing.toPurposes")}>{t("purposes.full", { max: mostPurposes })}</Missing>;
        return <Form settings={settings} name={name} preset={preset} files={files} known={o.isSuccess} />;
      }}
    </Detail>
  );
}

function Head({ app, purpose: p, files: h, actions, known = true }: { app: string; purpose: Purpose; files?: Held; actions?: ReactNode; known?: boolean }) {
  const { t } = useTranslation();
  const has = !!h?.files;
  return (
    <DetailHeader
      name={p.name}
      nameClassName="[overflow-wrap:anywhere]"
      icon={FolderOpen}
      status={<StatusPill tone={p.closed ? "off" : "ok"}>{t(p.closed ? "purpose.closed" : "purpose.open")}</StatusPill>}
      description={<AppName app={app} />}
      actions={actions}
      label={t("purpose.facts")}
      facts={[
        [t("purpose.files"), known && <Link key="files" to="/files" search={{ app, purpose: p.name }} className="text-link hover:underline">{has ? t("purpose.holds", { files: count(h.files), bytes: bytes(h.bytes) }) : t("purpose.noFiles")}</Link>],
      ]}
      note={has ? t("purpose.inUse") : undefined}
    />
  );
}

function ReadOnly({ app, purpose, files }: { app: string; purpose: Purpose; files?: Held }) {
  const { t } = useTranslation();
  return (
    <>
      <Head app={app} purpose={purpose} files={files} />
      <div className="flex flex-col gap-5">
        <NeedsRole />
        <Section title={t("purpose.rules")}><Rules purpose={purpose} /></Section>
      </div>
    </>
  );
}

// firstOf is what the form of a new purpose begins with. Users can upload only
// where the app has daily limits.
const firstOf = (s: AppSettings, name = "") => ({ ...draftOf(), name, uploaders: limited(s.app) ? ["users"] : [] });

function Form({ settings, name, preset, files, known }: { settings: AppSettings; name?: string; preset?: string; files?: Held; known: boolean }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const navigate = useNavigate();
  const put = useSaveApp();
  const box = useRef<HTMLFormElement>(null);
  const saved = useRef(false);
  const app = settings.app.appId;
  const find = (s: AppSettings) => s.app.purposes?.find((p) => p.name === name);
  const { base, draft, set, clear } = useTyped(settings, (s) => (name === undefined ? firstOf(s, preset) : draftOf(find(s))));
  const was = find(base);
  const [tried, setTried] = useState(false);
  const [asked, setAsked] = useState<Harm[] | null>(null);
  const holds = files?.files ?? 0;
  const dirty = name === undefined ? JSON.stringify(draft) !== JSON.stringify(firstOf(base, preset)) : changed(draft, was);
  const wrong = mistakes(draft, { others: (base.app.purposes ?? []).map((p) => p.name).filter((n) => n !== name), limited: limited(base.app), buckets: me.buckets, variantsAvailable: me.variantsAvailable });
  const next = purposeOf(draft, was);
  const send = async () => {
    await put(base, { purposes: withPurpose(base.app, name ?? "", next) });
    saved.current = true;
    clear();
    setTried(false);
    if (next.name !== name) void navigate({ to: "/purposes/$app/$purpose", params: { app, purpose: next.name }, replace: true });
  };
  const save = useAction({ mutationFn: send, meta: { inline: true }, onSuccess: () => toast.success(t(name === undefined ? "purpose.added" : "common.saved")) });
  const discard = () => {
    clear();
    setTried(false);
    save.reset();
  };
  const said: Record<Harm, string> = {
    private: t("purpose.harm.private"),
    expires: t("purpose.harm.expires", { time: duration(int(next.retentionSeconds) || 1) }),
    sooner: t("purpose.harm.sooner", { time: duration(int(next.retentionSeconds) || 1) }),
    goes: t("purpose.harm.goes"),
  };
  return (
    <>
      {was ? (
        <Head app={app} purpose={was} files={files} known={known} actions={<Actions settings={base} purpose={was} holds={holds} known={known} dirty={dirty} />} />
      ) : (
        <PageHeader title={t("purposes.new")} description={<AppName app={app} />} />
      )}
      {was?.closed && <Trouble tone="warn" title={t("purpose.isClosed")} className="mb-5"><p>{t("purpose.isClosedHint")}</p></Trouble>}
      <form
        ref={box}
        noValidate
        aria-label={name ?? t("purposes.new")}
        className={cn("flex flex-col gap-5", aboveBar)}
        onSubmit={(e) => {
          e.preventDefault();
          setTried(true);
          if (Object.keys(wrong).length) return void requestAnimationFrame(() => box.current?.querySelector<HTMLElement>("[aria-invalid=true],[data-wrong]")?.focus());
          const harm = harms(next, was, holds);
          if (harm.length) setAsked(harm);
          else save.mutate();
        }}
      >
        <PurposeFields draft={draft} set={set} wrong={tried ? wrong : {}} was={was} holds={holds} known={known} />
        {(dirty || !was) && <SaveBar label={t(was ? "common.save" : "purposes.add")} pending={save.isPending} error={save.error} onDiscard={was && discard} onNewest={discard} />}
      </form>
      {asked && (
        <ConfirmDialog
          open
          onOpenChange={(open) => !open && setAsked(null)}
          title={t("purpose.harm.title", { name: next.name })}
          description={asked.map((h) => said[h]).join(" ")}
          confirmLabel={t("purpose.harm.confirm")}
          done={t("common.saved")}
          onConfirm={send}
        />
      )}
      <Unsaved dirty={dirty} saved={saved} />
    </>
  );
}

// Actions close a purpose, open it again, or take out one without files.
function Actions({ settings, purpose: p, holds, known, dirty }: { settings: AppSettings; purpose: Purpose; holds: number; known: boolean; dirty: boolean }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const put = useSaveApp();
  const app = settings.app.appId;
  const [asking, setAsking] = useState<"close" | "remove" | null>(null);
  const turn = (closed: boolean) => put(settings, { purposes: withPurpose(settings.app, p.name, { ...p, closed }) });
  const open = useAction({ mutationFn: () => turn(false), onSuccess: () => toast.success(t("purpose.opened")) });
  // A save of one thing would leave the other typed over settings of before.
  if (dirty) return <span className="text-sm text-muted-foreground">{t("purpose.saveFirst")}</span>;
  return (
    <>
      <Button size="sm" variant="outline" disabled={open.isPending} onClick={() => (p.closed ? open.mutate() : setAsking("close"))}>
        {p.closed ? <LockOpen /> : <Lock />}
        {t(p.closed ? "purpose.reopen" : "purpose.close")}
      </Button>
      {known && holds === 0 && (
        <Button size="sm" variant="destructive" onClick={() => setAsking("remove")}>
          <Trash2 />
          {t("purpose.remove")}
        </Button>
      )}
      <ConfirmDialog
        open={asking === "close"}
        onOpenChange={(open) => !open && setAsking(null)}
        title={t("purpose.closeTitle", { name: p.name })}
        description={t("purpose.closeConfirm")}
        confirmLabel={t("purpose.close")}
        done={t("purpose.closedDone")}
        onConfirm={() => turn(true)}
      />
      <ConfirmDialog
        open={asking === "remove"}
        onOpenChange={(open) => !open && setAsking(null)}
        title={t("purpose.removeTitle", { name: p.name })}
        description={t("purpose.removeConfirm")}
        confirmLabel={t("purpose.remove")}
        done={t("purpose.removed")}
        onConfirm={async () => {
          await put(settings, { purposes: withPurpose(settings.app, p.name, null) });
          void navigate({ to: "/purposes", search: { app }, replace: true });
        }}
      />
    </>
  );
}
