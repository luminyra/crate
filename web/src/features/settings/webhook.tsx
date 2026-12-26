import { StatusPill } from "@luminyra/console/cells";
import { CheckList } from "@luminyra/console/check-list";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { CopyButton } from "@luminyra/console/copy-button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { useAction } from "@luminyra/console/lib/use-action";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, RefreshCw, Trash2 } from "lucide-react";
import { useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { Raw } from "@/components/raw";
import { Trouble } from "@/components/trouble";
import { Unsaved } from "@/components/unsaved";
import { useMaySet } from "@/context/session";
import { useTyped } from "@/hooks/use-typed";
import { api, ApiError, appPath, type WebhookSettings } from "@/lib/api";
import { int } from "@/lib/format";
import { webhookQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { changed, type Draft, draftOf, eventTypes, type Mistake, mistakes, saveOf, type SecretName, signingSecret } from "@/lib/webhook-form";

type Set = (change: Partial<Draft>) => void;

const eventKey = (type: (typeof eventTypes)[number]) => (type === "file.completed" ? "completed" : "deleted");

// Webhook is where crate tells an app's backend what becomes of files. off says
// that the app is turned off, when nothing is sent.
export function Webhook({ app, off }: { app: string; off: boolean }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const q = useQuery(webhookQuery(app));
  const w = q.data;
  const there = int(w?.revision) > 0;
  if (!w) {
    return (
      <Section title={t("webhook.title")} description={t("webhook.hint")}>
        {q.error ? <ErrorAlert error={q.error} /> : <Skeleton className="h-40 rounded-xl" role="status" aria-label={t("common.loading")} />}
      </Section>
    );
  }
  return maySet ? <Form app={app} saved={w} there={there} off={off} /> : <ReadOnly saved={w} there={there} />;
}

function State({ saved: w, there }: { saved: WebhookSettings; there: boolean }) {
  const { t } = useTranslation();
  return <StatusPill tone={!there ? "off" : w.problem ? "bad" : w.enabled ? "ok" : "warn"}>{t(!there ? "webhook.absent" : w.problem ? "webhook.broken" : w.enabled ? "webhook.on" : "webhook.off")}</StatusPill>;
}

function Problem({ text }: { text: string }) {
  const { t } = useTranslation();
  return (
    <Trouble title={t("webhook.problem")}>
      <p>{t("webhook.problemHint")}</p>
      <Raw>{text}</Raw>
    </Trouble>
  );
}

function ReadOnly({ saved: w, there }: { saved: WebhookSettings; there: boolean }) {
  const { t } = useTranslation();
  return (
    <Section title={t("webhook.title")} description={t("webhook.hint")} action={<State saved={w} there={there} />}>
      {w.problem && <Problem text={w.problem} />}
      {there ? (
        <Facts
          items={[
            [t("webhook.url"), <span key="url" className="[overflow-wrap:anywhere]">{w.secretHints?.url ?? "—"}</span>],
            [t("webhook.events"), draftOf(w).events.map((e) => t(`webhook.event.${eventKey(e as (typeof eventTypes)[number])}`)).join(t("common.listComma"))],
            [t("webhook.secret"), <code key="secret">{w.secretHints?.secret ?? "—"}</code>],
            !!w.secretHints?.previous_secret && [t("webhook.previous"), <code key="previous">{w.secretHints.previous_secret}</code>],
          ]}
        />
      ) : (
        <p className="text-sm text-muted-foreground">{t("webhook.none")}</p>
      )}
    </Section>
  );
}

function Form({ app, saved, there, off }: { app: string; saved: WebhookSettings; there: boolean; off: boolean }) {
  const { t } = useTranslation();
  const queries = useQueryClient();
  const box = useRef<HTMLFormElement>(null);
  const { base, draft, set, clear } = useTyped(saved, draftOf);
  const [tried, setTried] = useState(false);
  const [asking, setAsking] = useState<"off" | "delete" | null>(null);
  const dirty = changed(draft, base);
  const wrong = mistakes(draft);
  const put = async (w: WebhookSettings, d: Draft, enabled: boolean) => {
    const next = await api.put<WebhookSettings>(appPath(app, "webhook"), { revision: w.revision ?? "0", enabled, ...saveOf(d, w) });
    queries.setQueryData(qk.webhook(app), next);
  };
  // A new turn puts away what the fields hold of their own.
  const [turn, setTurn] = useState(0);
  const discard = () => {
    clear();
    setTried(false);
    setTurn((n) => n + 1);
    save.reset();
  };
  const save = useAction({
    mutationFn: () => put(base, draft, there ? !!base.enabled : true),
    meta: { inline: true },
    onSuccess: () => {
      discard();
      toast.success(t(there ? "webhook.saved" : "webhook.added"));
    },
  });
  const start = useAction({ mutationFn: () => put(saved, draftOf(saved), true), onSuccess: () => toast.success(t("webhook.turnedOn")) });
  const internal = save.error instanceof ApiError && save.error.reason === "CRATE_INTERNAL_ADDRESS";
  const mistake = (name: string) => (tried ? wrong[name] : undefined);
  return (
    <Section
      title={t("webhook.title")}
      description={t("webhook.hint")}
      action={
        <>
          <State saved={saved} there={there} />
          {there && !dirty && !saved.problem && <Button size="sm" variant="outline" disabled={start.isPending} onClick={() => (saved.enabled ? setAsking("off") : start.mutate())}>{t(saved.enabled ? "webhook.turnOff" : "webhook.turnOn")}</Button>}
          {there && <Button size="icon-sm" variant="quietDanger" aria-label={t("webhook.delete")} title={t("webhook.delete")} onClick={() => setAsking("delete")}><Trash2 /></Button>}
        </>
      }
    >
      {saved.problem && <Problem text={saved.problem} />}
      {there && off && <p className="text-sm text-muted-foreground">{t("webhook.appOff")}</p>}
      <form
        key={`${base.revision} ${turn}`}
        ref={box}
        noValidate
        className="flex max-w-2xl flex-col gap-5"
        onSubmit={(e) => {
          e.preventDefault();
          setTried(true);
          if (Object.keys(wrong).length === 0) save.mutate();
          else requestAnimationFrame(() => box.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus());
        }}
      >
        <Secret name="url" label={t("webhook.url")} hint={t("webhook.urlHint")} saved={base} draft={draft} set={set} mistake={mistake("url")} error={internal ? t("webhook.internal") : undefined} />
        <Field data-invalid={!!mistake("events")}>
          <span className="text-sm font-medium">{t("webhook.events")}</span>
          <CheckList value={draft.events} onChange={(events) => set({ events })} items={eventTypes.map((e) => ({ value: e, label: t(`webhook.event.${eventKey(e)}`), hint: t(`webhook.eventHint.${eventKey(e)}`) }))} />
          {mistake("events") && <FieldError>{t("mistake.pick")}</FieldError>}
          <FieldDescription>{t("webhook.eventsHint")}</FieldDescription>
        </Field>
        <Secret name="secret" label={t("webhook.secret")} hint={t("webhook.secretHint")} saved={base} draft={draft} set={set} mistake={mistake("secret")} makes />
        {(there || draft.secrets.previous_secret !== undefined) && <Secret name="previous_secret" label={t("webhook.previous")} hint={t("webhook.previousHint")} saved={base} draft={draft} set={set} mistake={mistake("previous_secret")} optional />}
        <ErrorAlert error={save.error} onDone={discard} />
        {(dirty || !there || saved.problem) && (
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" disabled={save.isPending}>
              {save.isPending && <Spinner />}
              {t(there ? "common.save" : "webhook.first")}
            </Button>
            {dirty && <Button type="button" variant="ghost" onClick={discard}>{t("common.discard")}</Button>}
          </div>
        )}
      </form>
      <ConfirmDialog open={asking === "off"} onOpenChange={(open) => !open && setAsking(null)} title={t("webhook.turnOffTitle")} description={t("webhook.turnOffConfirm")} confirmLabel={t("webhook.turnOff")} done={t("webhook.turnedOff")} onConfirm={() => put(saved, draftOf(saved), false)} />
      <ConfirmDialog
        open={asking === "delete"}
        onOpenChange={(open) => !open && setAsking(null)}
        title={t("webhook.deleteTitle")}
        description={t("webhook.deleteConfirm")}
        confirmLabel={t("webhook.delete")}
        done={t("webhook.deleted")}
        onConfirm={async () => {
          await api.del(appPath(app, "webhook"));
          discard();
        }}
      />
      <Unsaved dirty={dirty} />
    </Section>
  );
}

// Secret takes a new secret, or says how the one that is saved ends. The
// address is one too, as its path may hold a password.
function Secret({ name, label, hint, saved, draft, set, mistake, error, makes, optional }: { name: SecretName; label: string; hint: string; saved: WebhookSettings; draft: Draft; set: Set; mistake?: Mistake; error?: string; makes?: boolean; optional?: boolean }) {
  const { t } = useTranslation();
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [replacing, setReplacing] = useState(false);
  const typed = draft.secrets[name];
  const shown = saved.secretHints?.[name];
  const kept = draft.kept.includes(name);
  const put = (v: string | undefined) => {
    const { [name]: _, ...rest } = draft.secrets;
    set({ secrets: v === undefined ? rest : { ...rest, [name]: v } });
  };
  const problem = error ?? (mistake && t(`mistake.${mistake}`));
  const about = { "aria-invalid": !!problem, "aria-describedby": [problem && `${id}-error`, `${id}-hint`].filter(Boolean).join(" ") };
  const rest = shown !== undefined && typed === undefined && !replacing && !error;
  return (
    <Field data-invalid={!!problem}>
      {rest ? <span className="text-sm font-medium">{label}</span> : (
        <FieldLabel htmlFor={id}>
          {label}
          {optional && <span className="font-normal text-muted-foreground">{t("webhook.optional")}</span>}
        </FieldLabel>
      )}
      {rest ? (
        <div className="flex min-h-10 flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border bg-muted/40 px-3 py-1.5 text-sm">
          <KeyRound className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <span className="min-w-0 flex-1 break-all">{kept ? t("webhook.kept", { hint: shown }) : t("webhook.goes")}</span>
          {kept ? (
            <span className="-mr-1.5 flex">
              <Button type="button" size="sm" variant="ghost" aria-label={`${t("webhook.replace")} ${label}`} onClick={() => { setReplacing(true); requestAnimationFrame(() => input.current?.focus()); }}>{t("webhook.replace")}</Button>
              {optional && <Button type="button" size="sm" variant="ghost" aria-label={`${t("common.remove")} ${label}`} onClick={() => set({ kept: draft.kept.filter((n) => n !== name) })}>{t("common.remove")}</Button>}
            </span>
          ) : (
            <Button type="button" size="sm" variant="ghost" onClick={() => set({ kept: [...draft.kept, name] })}>{t("webhook.undo")}</Button>
          )}
        </div>
      ) : (
        <>
          <Input ref={input} id={id} {...about} autoComplete="off" spellCheck={false} className="font-mono" placeholder={name === "url" ? "https://shop.example.com/hooks/crate" : "whsec_…"} value={typed ?? ""} onChange={(e) => put(e.target.value)} />
          {(makes || shown !== undefined) && (
            <div className="flex flex-wrap items-center gap-2">
              {makes && <Button type="button" size="sm" variant="outline" onClick={() => put(signingSecret())}><RefreshCw />{t("webhook.make")}</Button>}
              {makes && typed && <CopyButton value={typed} />}
              {shown !== undefined && <Button type="button" size="sm" variant="ghost" onClick={() => { put(undefined); setReplacing(false); }}>{t("webhook.keep")}</Button>}
            </div>
          )}
        </>
      )}
      {problem && <FieldError id={`${id}-error`}>{problem}</FieldError>}
      <FieldDescription id={`${id}-hint`}>{hint}</FieldDescription>
    </Field>
  );
}
