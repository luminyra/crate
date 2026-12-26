import type { RouterPlace } from "@luminyra/console/embed";
import { NotFound } from "@luminyra/console/not-found";
import type { QueryClient } from "@tanstack/react-query";
import { createRootRouteWithContext, createRoute, createRouter, lazyRouteComponent } from "@tanstack/react-router";
import { z } from "zod";

import { AuthenticatedLayout } from "@/components/layout/authenticated-layout";
import type { Session } from "@/context/session";
import { actions } from "@/lib/audit";

interface RouterContext {
  session: Session;
  queryClient: QueryClient;
}

// Routes live in the URL's hash, so any static host serves one file for
// every page and a reload never reaches the API's paths. Each page is its
// own chunk, loaded when the page is first opened.
const root = createRootRouteWithContext<RouterContext>()({ component: AuthenticatedLayout, notFoundComponent: NotFound });
const getParentRoute = () => root;

// The filters of a list are in its address. One that makes no sense, as in
// a link typed by hand, is left out.
const text = z.coerce.string().optional().catch(undefined);
const day = z.iso.date().optional().catch(undefined);

const routeTree = root.addChildren([
  createRoute({ getParentRoute, path: "/", validateSearch: z.object({ app: text }), component: lazyRouteComponent(() => import("@/features/overview"), "OverviewPage") }),
  createRoute({
    getParentRoute,
    path: "/files",
    validateSearch: z.object({ app: text, uploader: text, purpose: text, type: text, state: z.enum(["pending", "ready", "deleted"]).optional().catch(undefined), from: day, to: day, order: z.literal("largest").optional().catch(undefined) }),
    component: lazyRouteComponent(() => import("@/features/files"), "FilesPage"),
  }),
  createRoute({ getParentRoute, path: "/files/$app/$uploader/$name", component: lazyRouteComponent(() => import("@/features/files/file-detail"), "FileDetailPage") }),
  createRoute({ getParentRoute, path: "/purposes", validateSearch: z.object({ app: text }), component: lazyRouteComponent(() => import("@/features/purposes"), "PurposesPage") }),
  // No purpose can have a name with a plus in it.
  createRoute({ getParentRoute, path: "/purposes/$app/+new", validateSearch: z.object({ name: text }), component: lazyRouteComponent(() => import("@/features/purposes/purpose-detail"), "NewPurposePage") }),
  createRoute({ getParentRoute, path: "/purposes/$app/$purpose", component: lazyRouteComponent(() => import("@/features/purposes/purpose-detail"), "PurposeDetailPage") }),
  createRoute({ getParentRoute, path: "/settings", validateSearch: z.object({ app: text }), component: lazyRouteComponent(() => import("@/features/settings"), "SettingsPage") }),
  createRoute({
    getParentRoute,
    path: "/audit",
    validateSearch: z.object({ app: text, operator: text, action: z.enum(actions).optional().catch(undefined), file: text, from: day, to: day }),
    component: lazyRouteComponent(() => import("@/features/audit"), "AuditPage"),
  }),
]);

// makeRouter makes the router of these pages, for a history and the part of the
// address before them.
export const makeRouter = (at: RouterPlace) =>
  createRouter({
    routeTree,
    ...at,
    // Whoever renders the router passes the session and query client.
    context: { session: undefined!, queryClient: undefined! },
    defaultPreload: "intent",
    scrollRestoration: true,
  });

export type Router = ReturnType<typeof makeRouter>;

declare module "@tanstack/react-router" {
  interface Register {
    router: Router;
  }
}
