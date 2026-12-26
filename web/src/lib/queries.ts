import type { Cursor } from "@luminyra/console/data-table/data-table";
import { readPart } from "@luminyra/console/lib/pages";
import { infiniteQueryOptions, queryOptions, useInfiniteQuery } from "@tanstack/react-query";

import { api, type AppKey, appPath, type AppSettings, type AuditEvent, type FileDetail, type FileInfo, filePath, type Overview, type Query, served, type Uploader, type WebhookSettings } from "@/lib/api";
import { qk } from "@/lib/query-keys";

// How many rows a page of a table has, which is one page of the API.
export const pageSize = 25;

// crate's lists come in pages, each with the token of the next. With several
// filters a page of files may be empty and go on.
function pages<T>(key: readonly unknown[], path: string, name: string, query: Query) {
  return infiniteQueryOptions({
    queryKey: key,
    queryFn: ({ pageParam }) =>
      readPart<T>(async (token) => {
        const r = await api.get<Record<string, unknown>>(path, { ...query, page_size: pageSize, page_token: token });
        return { items: (r[name] ?? []) as T[], next: String(r.nextPageToken ?? "") };
      }, pageParam),
    initialPageParam: "",
    getNextPageParam: (last) => last.next || undefined,
  });
}

// usePages reads such a list as a table's cursor.
export function usePages<T>(options: ReturnType<typeof pages<T>>): { cursor: Cursor<T>; error: Error | null; loading: boolean } {
  const q = useInfiniteQuery(options);
  return {
    cursor: { pages: q.data?.pages.map((p) => p.items) ?? [], hasMore: q.hasNextPage, loading: q.isFetching, load: () => q.fetchNextPage() },
    error: q.error,
    loading: q.isPending,
  };
}

export const servedQuery = queryOptions({ queryKey: qk.apps(), queryFn: served });
export const appSettingsQuery = (app: string) => queryOptions({ queryKey: qk.appSettings(app), queryFn: () => api.get<AppSettings>(appPath(app)) });
export const appKeysQuery = (app: string) => queryOptions({ queryKey: qk.appKeys(app), queryFn: () => api.get<{ keys?: AppKey[] }>(appPath(app, "keys")).then((r) => r.keys ?? []) });
export const webhookQuery = (app: string) => queryOptions({ queryKey: qk.webhook(app), queryFn: () => api.get<WebhookSettings>(appPath(app, "webhook")) });

export const overviewQuery = (app = "") => queryOptions({ queryKey: qk.overview(app), queryFn: () => api.get<Overview>("overview", { app_id: app }) });

export const filesQuery = (app: string, filter: Record<string, string | undefined>) => pages<FileInfo>(qk.files(app, filter), appPath(app, "files"), "files", filter);
export const fileQuery = (app: string, key: string) => queryOptions({ queryKey: qk.file(app, key), queryFn: () => api.get<FileDetail>(filePath(app, key)) });

// The newest few, for a glance at one user or one file.
const few = 5;
export const latestFilesQuery = (app: string, uploader: string) =>
  queryOptions({ queryKey: qk.latestFiles(app, uploader), queryFn: () => api.get<{ files?: FileInfo[] }>(appPath(app, "files"), { uploader, page_size: few }).then((r) => r.files ?? []) });
export const fileAuditQuery = (app: string, key: string) =>
  queryOptions({ queryKey: qk.fileAudit(app, key), queryFn: () => api.get<{ events?: AuditEvent[]; nextPageToken?: string }>("audit", { app_id: app, resource_id: key, page_size: few }).then((r) => ({ events: r.events ?? [], more: !!r.nextPageToken })) });

export const uploaderQuery = (app: string, id: string) => queryOptions({ queryKey: qk.uploader(app, id), queryFn: () => api.get<Uploader>(appPath(app, `users/${encodeURIComponent(id)}`)) });

export const auditQuery = (filter: Record<string, string | undefined>) => pages<AuditEvent>(qk.audit(filter), "audit", "events", filter);
