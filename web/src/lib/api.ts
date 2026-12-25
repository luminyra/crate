import type { Connection } from "@luminyra/console/embed";
import { shareLook } from "@luminyra/console/lib/look";
import { serverURL } from "@luminyra/console/lib/server";
import { SessionOver, type WardProvider } from "@luminyra/console/lib/ward";

import { problem } from "./problem";
import { i18n } from "./text";
import { ward } from "./ward";

// ApiError is a refusal of crate's: its HTTP status, its reason, such as
// CRATE_NOT_FOUND, and what the console says of it; detail is crate's own
// words, in English.
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly reason: string,
    message: string,
    readonly detail = "",
  ) {
    super(message);
  }
}

// ConsoleConfig is config.json, beside index.html: the ward to sign in at,
// the console's app there, and where crate's API is. A server is resolved
// against the console's own address, so "/" is its own origin, as behind one
// reverse proxy.
export interface ConsoleConfig extends WardProvider {
  server: string;
}

let settings: ConsoleConfig = { issuer: "", client_id: "", server: "" };
let bearer = ward.bearer;

// settled is the configuration in force.
export const settled = () => settings;

// connect takes the place of config.json and of signing in at ward, in a page
// that this console is embedded in.
export function connect(to: Connection) {
  settings = { ...to.ward, server: to.server };
  bearer = to.bearer;
}

export async function config(): Promise<ConsoleConfig> {
  const res = await fetch(new URL("config.json", document.baseURI), { cache: "no-store" });
  // A host that answers every path with index.html, as single-page hosts
  // and the dev server do, has no config.json either.
  const json = res.headers.get("content-type")?.includes("json") ?? false;
  if (!res.ok && res.status !== 404) throw new ApiError(res.status, "", res.statusText);
  const cfg: Partial<ConsoleConfig & { look_domain: string }> = res.ok && json ? await res.json() : {};
  shareLook(cfg.look_domain);
  if (!cfg.issuer || !cfg.client_id || !cfg.server) throw new Error(i18n.t("login.unconfigured"));
  settings = { issuer: cfg.issuer, client_id: cfg.client_id, server: serverURL(cfg.server, window.location.href).href };
  return settings;
}

export type Query = Record<string, string | number | undefined>;

// request calls crate's AdminService as the signed-in operator.
async function request<T>(method: string, path: string, { body, query }: { body?: unknown; query?: Query } = {}): Promise<T> {
  let token: string;
  try {
    token = await bearer();
  } catch (e) {
    throw e instanceof SessionOver ? new ApiError(401, "", e.message) : e;
  }
  const url = new URL(`v1/admin/${path}`, settings.server);
  for (const [k, v] of Object.entries(query ?? {})) if (v !== undefined && v !== "") url.searchParams.set(k, String(v));
  const headers: Record<string, string> = { Authorization: `Bearer ${token}` };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await reach(url, { method, headers, credentials: "omit", body: body === undefined ? undefined : JSON.stringify(body) });
  const text = await res.text();
  if (!res.ok) throw refusal(res.status, text || res.statusText);
  return (text ? JSON.parse(text) : {}) as T;
}

// reach fetches from crate. Browsers say only that they failed to, each in
// words of its own; the console says it in its language. The error has no
// status, as whether crate got the request is not known.
async function reach(url: URL, init: RequestInit): Promise<Response> {
  try {
    return await fetch(url, init);
  } catch (e) {
    throw new Error(i18n.t("errors.unreachable"), { cause: e });
  }
}

// refusal words an error in the console's language, by its reason or else by
// its status, and keeps crate's words, which are in English and may tell more.
function refusal(status: number, text: string): ApiError {
  const { message, reason } = problem(text);
  const detail = message || String(status);
  const known = reason && i18n.exists(`errors.${reason}`) ? `errors.${reason}` : i18n.language?.startsWith("zh") ? (status >= 500 ? "errors.server" : status === 429 ? "errors.busy" : "errors.request") : "";
  return new ApiError(status, reason, known ? i18n.t(known as "errors.CRATE_NOT_FOUND") : detail, detail);
}

export const api = {
  get: <T>(path: string, query?: Query) => request<T>("GET", path, { query }),
  post: <T>(path: string, body: unknown = {}) => request<T>("POST", path, { body }),
};

const enc = encodeURIComponent;

export const appPath = (app: string, rest: string) => `apps/${enc(app)}/${rest}`;
// A key is <uploader>/<random>, whose slash is one of the path's.
export const filePath = (app: string, key: string, verb = "") => appPath(app, `files/${key.split("/").map(enc).join("/")}${verb}`);

// me is who signed in, what they may do, and the apps that crate serves, which
// every page needs to name what it shows.
export async function me(): Promise<Me> {
  const [operator, { apps = [] }] = await Promise.all([api.get<Operator>("operator"), api.get<{ apps?: App[] }>("apps")]);
  return { id: operator.userId, name: operator.name ?? "", role: operator.admin ? "admin" : "viewer", apps };
}

export interface Me {
  id: string;
  name: string;
  role: "viewer" | "admin";
  apps: App[];
}

// --- shapes of crate's AdminService, as api/proto defines them; its JSON has
// 64-bit numbers as strings, and may leave out what is zero or empty ---

export interface Operator {
  userId: string;
  name?: string;
  admin?: boolean;
}

export interface App {
  appId: string;
  name?: string;
  purposes?: Purpose[];
  limits?: Limits;
  webhookHost?: string;
}

export interface Limits {
  dailyUploads?: string;
  dailyBytes?: string;
}

export type Downloads = "DOWNLOADS_UNSPECIFIED" | "DOWNLOADS_APP" | "DOWNLOADS_BACKEND";

export interface Purpose {
  name: string;
  uploaders?: string[];
  downloads?: Downloads;
  types?: TypeLimit[];
  retentionSeconds?: string;
  keepDeleted?: boolean;
  variants?: Variant[];
}

export interface TypeLimit {
  contentType: string;
  maxSize?: string;
}

export interface Variant {
  name: string;
  resize?: string;
  width?: number;
  height?: number;
  format?: string;
  quality?: number;
}

export interface Overview {
  apps?: AppUsage[];
  days?: UploadDay[];
  total?: UploadDay;
}

export interface AppUsage {
  appId: string;
  files?: string;
  bytes?: string;
  purposes?: PurposeUsage[];
}

export interface PurposeUsage {
  purpose: string;
  files?: string;
  bytes?: string;
  configured?: boolean;
}

export interface UploadDay {
  day?: string;
  uploads?: string;
  completed?: string;
  abandoned?: string;
  pending?: string;
  completedBytes?: string;
}

export type FileState = "FILE_STATE_PENDING" | "FILE_STATE_READY" | "FILE_STATE_DELETED";
export type UploaderKind = "UPLOADER_KIND_USER" | "UPLOADER_KIND_MACHINE" | "UPLOADER_KIND_BACKEND";

export interface FileInfo {
  appId: string;
  key: string;
  uploader: string;
  uploaderKind?: UploaderKind;
  purpose: string;
  name?: string;
  contentType: string;
  size?: string;
  state: FileState;
  createTime: string;
  completeTime?: string;
  expireTime?: string;
  deleteTime?: string;
}

export interface FileDetail {
  file: FileInfo;
  sha256?: string;
  object?: string;
  partCount?: number;
  partSize?: string;
  uploadId?: string;
  uploadUntil?: string;
  downloads?: Downloads;
  purposeConfigured?: boolean;
  variants?: Variant[];
  uploaderDeleted?: boolean;
}

export interface Opened {
  url: string;
  expireTime: string;
  variantUrls?: Record<string, string>;
}

export interface Uploader {
  appId: string;
  userId: string;
  kind?: UploaderKind;
  files?: string;
  bytes?: string;
  todayUploads?: string;
  todayBytes?: string;
  limits?: Limits;
  deleted?: boolean;
}

export interface AuditEvent {
  id: string;
  appId?: string;
  time: string;
  actorKind?: string;
  actorId?: string;
  action: string;
  resourceType?: string;
  resourceId?: string;
  outcome?: string;
  reason?: string;
  attributes?: Record<string, string>;
  clientIp?: string;
}
