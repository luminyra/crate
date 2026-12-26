import { useHost, useHostApp } from "@luminyra/console/embed";
import { useLocation, useNavigate, useParams, useSearch } from "@tanstack/react-router";

import { useSession } from "@/context/session";

// useAppOfPage ties the app of the open page to the one picked in the page
// this console is embedded in: every list has it in its address, and a file or
// a purpose is one app's. The page is shown once they agree, and when crate serves that
// app. Where the console stands alone, always.
export function useAppOfPage(): { agreed: boolean; served: boolean } {
  const host = useHost();
  const { me } = useSession();
  const pathname = useLocation({ select: (l) => l.pathname });
  const { app: of } = useParams({ strict: false });
  const { app: only } = useSearch({ strict: false });
  const navigate = useNavigate();
  const page = of ?? (byApp.includes(pathname) ? (only ?? "") : null);
  const agreed = useHostApp(page, (next) => {
    const app = next || undefined;
    // Another app has files and purposes of its own.
    const list = pathname.startsWith("/purposes/") ? "/purposes" : of || pathname === "/files" ? "/files" : null;
    void (list ? navigate({ to: list, search: { app }, replace: true }) : navigate({ to: ".", search: (was: object) => ({ ...was, app, file: undefined }), replace: true }));
  });
  return { agreed, served: !host?.app || page === null || me.apps.some((a) => a.appId === host.app) };
}

const byApp = ["/", "/files", "/purposes", "/settings", "/audit"];

// useHostSearch is what a link to a page takes along of the app picked in the
// host.
export function useHostSearch(): (path: string) => { app: string } | undefined {
  const app = useHost()?.app;
  return (path) => (app && byApp.includes(path) ? { app } : undefined);
}
