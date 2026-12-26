import { ErrorAlert } from "@luminyra/console/error-alert";
import { moreLink } from "@luminyra/console/overview";
import { List, ListItem, Section } from "@luminyra/console/section";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { ActionTile } from "@/components/action-tile";
import { OperatorName } from "@/components/operator-name";
import type { FileInfo } from "@/lib/api";
import { actionKey } from "@/lib/audit";
import { fileAuditQuery } from "@/lib/queries";

// History is what operators did with a file, the last first.
export function History({ file: f }: { file: FileInfo }) {
  const { t } = useTranslation();
  const q = useQuery(fileAuditQuery(f.appId, f.key));
  const events = q.data?.events ?? [];
  return (
    <Section flush title={t("files.history")} description={t("files.historyHint")} action={q.data?.more && <Link to="/audit" search={{ app: f.appId, file: f.key }} className={moreLink}>{t("files.allHistory")}</Link>}>
      {q.error ? (
        <ErrorAlert error={q.error} className="m-4 w-auto sm:m-5" />
      ) : (
        <List loading={q.isPending} empty={!events.length && t("files.noHistory")}>
          {events.map((e) => (
            <ListItem key={e.id} className="min-h-14">
              <span className="flex min-w-0 items-center gap-3">
                <ActionTile action={e.action} />
                <span className="flex min-w-0 flex-col leading-snug">
                  <span className="flex flex-wrap items-baseline gap-x-2.5">
                    <span className="font-medium">{t(actionKey(e.action))}</span>
                    <span className="text-muted-foreground"><OperatorName id={e.actorId ?? ""} /></span>
                  </span>
                  {e.reason && <span className="text-xs text-pretty text-muted-foreground [overflow-wrap:anywhere]">{e.reason}</span>}
                </span>
              </span>
              <When value={e.time} />
            </ListItem>
          ))}
        </List>
      )}
    </Section>
  );
}
