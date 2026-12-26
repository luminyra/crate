import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Button } from "@luminyra/console/ui/button";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useBlocker } from "@tanstack/react-router";
import { type RefObject, useEffect } from "react";
import { useTranslation } from "react-i18next";

const appOf = (search: unknown) => (search as { app?: string }).app;

// Unsaved asks before the page is left with something typed in it. saved is set
// by a form that goes on by itself once it is saved.
export function Unsaved({ dirty, saved }: { dirty: boolean; saved?: RefObject<boolean> }) {
  const { t } = useTranslation();
  const leaving = useBlocker({
    shouldBlockFn: ({ current, next }) => dirty && !saved?.current && (current.pathname !== next.pathname || appOf(current.search) !== appOf(next.search)),
    enableBeforeUnload: () => dirty,
    withResolver: true,
  });
  useEffect(() => {
    if (!dirty && saved) saved.current = false;
  }, [dirty, saved]);
  return (
    <ConfirmDialog
      open={leaving.status === "blocked"}
      onOpenChange={(open) => !open && leaving.reset?.()}
      title={t("unsaved.title")}
      description={t("unsaved.leave")}
      confirmLabel={t("unsaved.confirm")}
      done={null}
      onConfirm={async () => leaving.proceed?.()}
    />
  );
}

// aboveBar keeps what has the focus in a form out from under its SaveBar.
export const aboveBar = "[&_:is(input,button)]:scroll-mb-28";

// SaveBar stays in sight at the foot of a long form while there is something to
// save, with why it was not.
export function SaveBar({ label, pending, error, onDiscard, onNewest }: { label: string; pending: boolean; error: Error | null; onDiscard?: () => void; onNewest: () => void }) {
  const { t } = useTranslation();
  // It comes up as something is typed, which may be where it stands.
  useEffect(() => {
    // It returns a promise in newer browsers, which an effect may not.
    void document.activeElement?.scrollIntoView({ block: "nearest" });
  }, []);
  return (
    <div className="sticky bottom-3 z-10 flex flex-col gap-3 rounded-xl border bg-card p-3 shadow-lg sm:px-5">
      <ErrorAlert error={error} onDone={onNewest} />
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" disabled={pending}>
          {pending && <Spinner />}
          {label}
        </Button>
        {onDiscard && <Button type="button" variant="ghost" onClick={onDiscard}>{t("common.discard")}</Button>}
        {onDiscard && <span className="text-sm text-muted-foreground max-sm:hidden">{t("unsaved.note")}</span>}
      </div>
    </div>
  );
}
