import { StatusPill } from "@luminyra/console/cells";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { CopyButton } from "@luminyra/console/copy-button";
import { useHost } from "@luminyra/console/embed";
import { useAction } from "@luminyra/console/lib/use-action";
import { moreLink } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { Row, Settings } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { Missing } from "@/components/missing";
import { NeedsRole } from "@/components/needs-role";
import { PickApp } from "@/components/pick-app";
import { useMaySet, useSession } from "@/context/session";
import { useApps, useOneApp, useRememberApp } from "@/hooks/use-apps";
import { useSaveApp } from "@/hooks/use-save-app";
import { useWords } from "@/hooks/use-words";
import { ApiError, type AppSettings } from "@/lib/api";
import { appSettingsQuery, overviewQuery } from "@/lib/queries";
import { held, leftover } from "@/lib/usage";

import { DeleteApp } from "./delete-app";
import { Keys } from "./keys";
import { Leftover } from "./leftover";
import { Unreadable } from "./unreadable";
import { WardKey } from "./ward-key";
import { Webhook } from "./webhook";

// SettingsPage is what crate keeps of an app, apart from what it takes files
// for, which has pages of its own.
export function SettingsPage() {
  const { t } = useTranslation();
  const app = useOneApp();
  useRememberApp(app);
  return app ? <One key={app} app={app} /> : <PickApp to="/settings" title={t("nav.pages.settings")} description={t("appSettings.description")} question={t("appSettings.pickApp")} />;
}

function One({ app }: { app: string }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const hosted = !!useHost();
  const navigate = useNavigate();
  const known = useApps();
  const q = useQuery(appSettingsQuery(app));
  if (q.error instanceof ApiError && q.error.reason === "CRATE_UNKNOWN_APP") return <Missing title={t("missing.app")} link={<Link to="/" />} to={t("missing.toOverview")}>{t("missing.appHint", { id: app })}</Missing>;
  return (
    <>
      <PageHeader
        title={t("nav.pages.settings")}
        description={t("appSettings.description")}
        actions={me.apps.length > 1 && !hosted && <SelectDropdown aria-label={t("common.app")} className="w-44" value={app} items={me.apps.map((a) => ({ value: a.appId, label: known(a.appId).name }))} onChange={(app) => void navigate({ to: "/settings", search: { app }, replace: true })} />}
      />
      <ErrorAlert error={q.error} className="mb-5" />
      {q.isPending && <Skeleton className="h-96 rounded-xl" role="status" aria-label={t("common.loading")} />}
      {q.data && <Shown settings={q.data} name={known(app).name} />}
    </>
  );
}

function Shown({ settings: s, name }: { settings: AppSettings; name: string }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const words = useWords();
  const save = useSaveApp();
  const app = s.app.appId;
  const { data: o } = useQuery(overviewQuery(app));
  const holds = o && held(o).filter((h) => h.app === app && h.files > 0);
  const [stopping, setStopping] = useState(false);
  const start = useAction({ mutationFn: () => save(s, { enabled: true }), onSuccess: () => toast.success(t("appSettings.turnedOn")) });
  return (
    <div className="flex flex-col gap-5">
      <NeedsRole />
      {s.app.problem && <Unreadable settings={s} held={holds} />}
      <Leftover app={app} held={leftover(o, [s.app]).filter((h) => h.app === app)} />
      <Settings>
        <Row title={t("appSettings.id")} description={t("appSettings.idAbout")}>
          <span className="flex min-w-0 items-center gap-1 text-sm">
            <code className="min-w-0 break-all">{app}</code>
            <CopyButton value={app} compact />
          </span>
        </Row>
        <Row title={t("appSettings.status")} description={t("appSettings.statusHint")}>
          <span className="flex flex-wrap items-center gap-3">
            <StatusPill tone={s.app.stopped ? "bad" : s.app.enabled ? "ok" : "warn"}>{t(s.app.stopped ? "appSettings.notServed" : s.app.enabled ? "appSettings.on" : "appSettings.off")}</StatusPill>
            {maySet && !s.app.problem && (
              <Button size="sm" variant="outline" disabled={start.isPending} onClick={() => (s.app.enabled ? setStopping(true) : start.mutate())}>{t(s.app.enabled ? "appSettings.turnOff" : "appSettings.turnOn")}</Button>
            )}
          </span>
        </Row>
        <Row title={t("nav.pages.purposes")} description={t("appSettings.rulesHint")}>
          <div className="flex flex-col items-start gap-1 text-sm">
            <p>{s.app.stopped ? t("purposes.unknown") : t("purposes.count", { count: s.app.purposes?.length ?? 0 })}</p>
            {!s.app.stopped && <p className="text-muted-foreground">{t("purposes.daily")}{t("common.colon")}{words.limits(s.app.limits)}</p>}
            {!s.app.stopped && <Link to="/purposes" search={{ app }} className={`${moreLink} mt-1`}>{t(maySet ? "appSettings.toRules" : "appSettings.seeRules")}</Link>}
          </div>
        </Row>
      </Settings>
      <Webhook app={app} off={!s.app.enabled} />
      <Settings>
        <WardKey settings={s} name={name} />
      </Settings>
      <Keys app={app} />
      {maySet && <DeleteApp app={app} name={name} holds={holds && holds.length > 0} />}
      <ConfirmDialog open={stopping} onOpenChange={setStopping} title={t("appSettings.turnOffTitle", { name })} description={t("appSettings.turnOffConfirm")} confirmLabel={t("appSettings.turnOff")} done={t("appSettings.turnedOff")} onConfirm={() => save(s, { enabled: false })} />
    </div>
  );
}
