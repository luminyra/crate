import { AppMark } from "@luminyra/console/app-mark";
import { PageHeader } from "@luminyra/console/page-header";
import { List, ListItem, Section } from "@luminyra/console/section";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { useTranslation } from "react-i18next";

import { NoApps } from "@/components/no-apps";
import { useSession } from "@/context/session";
import { useApps } from "@/hooks/use-apps";
import { bytes, count, int } from "@/lib/format";
import { overviewQuery } from "@/lib/queries";

// PickApp chooses the app that a page is of, where the host is at every app.
export function PickApp({ to, title, description, question }: { to: "/files" | "/settings"; title: string; description: string; question: string }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const known = useApps();
  const { data: o } = useQuery(overviewQuery());
  return (
    <>
      <PageHeader title={title} description={description} />
      {me.apps.length === 0 ? <NoApps /> : (
        <Section flush title={question}>
          <List>
            {me.apps.map(({ appId }) => {
              const app = known(appId);
              const held = o?.apps?.find((a) => a.appId === appId);
              return (
                <ListItem key={appId} className="relative min-h-15 hover:bg-muted/50">
                  <span className="flex min-w-0 items-center gap-3">
                    <AppMark {...app} size="sm" beside />
                    <span className="flex min-w-0 flex-col leading-snug">
                      <Link to={to} search={{ app: appId }} className="truncate rounded-sm font-medium outline-ring after:absolute after:inset-0 focus-visible:outline-2">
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
      )}
    </>
  );
}
