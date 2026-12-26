import type { ServerResponse } from "node:http";
import type { Connect, Plugin } from "vite";

import type { App, AppKey, AppSettings, AuditEvent, FileDetail, FileInfo, FileState, Operator, Overview, Purpose, Uploader, UploadDay, WebhookSettings } from "../src/lib/api.ts";

// mock answers as crate's AdminService does, with made-up data, for looking at
// the console without a crate or a ward. Opening and deleting a file are taken
// and forgotten; changes of settings are kept until this ends. The cookie "look"
// shows the console's other states: empty, error, slow, denied, viewer, who may
// only read, admin or settings, who has that one role, calm, with nothing to do,
// none, a crate that serves no app yet, or blocked, where images cannot be had.
// Each state has settings of its own, and so has any other word, such as try1,
// which is otherwise like no state at all.

const at = (days: number, hours = 0) => new Date(Date.now() - (days * 24 + hours) * 3_600_000).toISOString();
const MB = 1024 ** 2;
const GB = 1024 ** 3;

// ward's word on its apps: the first has an icon, and that of the second
// cannot be had.
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const notes = "01a2a202-8d51-76f5-a2d8-edf9261bb394";
const studio = "01a2a202-8d5b-7f81-9894-74224bdb64fe";
const harbor = "01a2a202-8d60-7a76-a67e-cdc8c056fd12";
// lab is an app of ward's that crate does not serve.
export const lab = "01a2a202-8d65-7045-88f4-0e773daed076";
const wardNames: Record<string, string> = { [shop]: "山隅书店", [notes]: "Fieldnotes", [studio]: "拾光影像工作室", [harbor]: "Harbor Logistics Partner Portal", [lab]: "内部实验台" };
const wardApps = (url: URL) => ({ apps: Object.entries(wardNames).map(([app_id, name]) => ({ app_id, name })).filter((a) => url.searchParams.getAll("app_id").includes(a.app_id)).map((a) => ({ ...a, icon_url: `${url.origin}/oauth2/apps/${a.app_id}/icon/look/128.png` })) });
const wardIcon = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#0f766e"/><path d="M12 20l18 5v24l-18-5zM52 20l-18 5v24l18-5z" fill="#fff"/></svg>';

const operator: Operator = { userId: "01a2a202-8d9c-7b10-9f52-6a1c0e7d2b45", name: "林夏", admin: true, settings: true };
const colleague = "01a2a202-8d9e-7c33-8a07-4be19d50f6c8";

const mostly = (max: number, ...types: string[]) => types.map((contentType) => ({ contentType, maxSize: String(max) }));
const docx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document";
const xlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet";
const variants = [{ name: "large", resize: "fit", width: 1600, height: 1600, format: "webp", quality: 82 }, { name: "thumb", resize: "fill", width: 200, height: 200, format: "webp" }];

// The third is turned off, and the settings of the fourth cannot be read, nor
// are there any from before: its files are for purposes that it has not.
const buckets = ["files", "files-archive"];
const apps: App[] = [
  {
    appId: shop,
    enabled: true,
    name: "bookshop",
    limits: { dailyUploads: "300", dailyBytes: String(GB) },
    webhookHost: "shop.example.com",
    purposes: [
      { name: "avatar", uploaders: ["users"], downloads: "DOWNLOADS_APP", types: mostly(10 * MB, "image/jpeg", "image/png", "image/webp"), retentionSeconds: "0", variants: variants.slice(1) },
      { name: "review-photo", uploaders: ["users"], downloads: "DOWNLOADS_APP", types: [...mostly(20 * MB, "image/jpeg", "image/png", "image/webp", "image/heic"), ...mostly(200 * MB, "video/mp4", "video/quicktime")], variants },
      { name: "return-evidence", uploaders: ["users"], downloads: "DOWNLOADS_BACKEND", types: [...mostly(20 * MB, "image/jpeg", "image/png"), ...mostly(500 * MB, "video/mp4")], retentionSeconds: String(180 * 86_400), variants: variants.slice(0, 1) },
      { name: "invoice", uploaders: [], downloads: "DOWNLOADS_BACKEND", types: mostly(50 * MB, "application/pdf"), retentionSeconds: "315360000", keepDeleted: true },
      { name: "support-chat", uploaders: ["users", "machines"], downloads: "DOWNLOADS_BACKEND", types: [...mostly(20 * MB, "image/jpeg", "image/png", "audio/mp4"), ...mostly(100 * MB, "application/pdf", docx, xlsx, "application/zip")], retentionSeconds: String(365 * 86_400) },
    ],
  },
  {
    appId: notes,
    enabled: true,
    limits: { dailyUploads: "1000", dailyBytes: String(5 * GB) },
    purposes: [
      { name: "attachment", uploaders: ["users"], downloads: "DOWNLOADS_BACKEND", types: mostly(2 * GB, "image/jpeg", "image/png", "application/pdf", "audio/mpeg", "video/mp4", "text/csv"), keepDeleted: true },
      { name: "export", uploaders: [], downloads: "DOWNLOADS_BACKEND", types: mostly(20 * GB, "application/zip"), retentionSeconds: String(7 * 86_400) },
    ],
  },
  {
    appId: studio,
    name: "studio",
    limits: { dailyUploads: "50", dailyBytes: String(20 * GB) },
    purposes: [{ name: "proof", uploaders: ["users"], downloads: "DOWNLOADS_APP", types: mostly(80 * MB, "image/jpeg", "image/png"), retentionSeconds: String(30 * 86_400), variants }],
  },
  { appId: harbor, enabled: true, limits: {}, problem: "The stored settings cannot be read. Save them again.", stopped: true },
];

// The same at every start, so that counts and shares have something to count.
let seed = 7;
const random = () => ((seed = (seed * 16807) % 2147483647) - 1) / 2147483646;
const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
const token = () => Array.from({ length: 26 }, () => letters[Math.floor(random() * 32)]).join("");
// The people of ward's mock in bridge; the first has bought and sent the most.
const uid = (n: number) => `01a2a202-8db2-72e1-b280-${(0x2527dc3780 + n * 7919).toString(16).padStart(12, "0")}`;
const buyer = uid(0);
const machine = "m_5kq2v8xw3n7r";

type Row = [name: string, type: string, purpose: string, size: number, uploader: string];
const named: Row[] = [
  ["书架一角.jpg", "image/jpeg", "review-photo", 4.6 * MB, buyer],
  ["2026年12月电子发票-山隅书店-订单88213.pdf", "application/pdf", "invoice", 0.21 * MB, "backend"],
  ["到货开箱全过程（外箱破损，书脊有明显压痕，请客服核实）.mp4", "video/mp4", "return-evidence", 218 * MB, uid(3)],
  ["", "image/webp", "avatar", 0.18 * MB, uid(1)],
  ["封面折痕特写.png", "image/png", "return-evidence", 7.9 * MB, uid(3)],
  ["团购书单_第三中学图书馆.xlsx", xlsx, "support-chat", 0.34 * MB, uid(4)],
  ["语音留言 0:42.m4a", "audio/mp4", "support-chat", 0.68 * MB, buyer],
  ["冬日阅读角.heic", "image/heic", "review-photo", 3.1 * MB, uid(5)],
  ["客服会话归档-20261220.zip", "application/zip", "support-chat", 64 * MB, machine],
  ["签名版扉页.jpg", "image/jpeg", "review-photo", 5.2 * MB, uid(2)],
  ["采购合同（盖章版）-第三中学-2026学年下学期教辅及课外读物-修订稿3.docx", docx, "support-chat", 1.4 * MB, uid(4)],
  ["翻页短片.mov", "video/quicktime", "review-photo", 92 * MB, uid(5)],
  ["avatar.png", "image/png", "avatar", 0.42 * MB, buyer],
  ["雨天窗边.jpg", "image/jpeg", "review-photo", 6.3 * MB, buyer],
];
const more: [string, string, string, number][] = [["评价晒图", "image/jpeg", "review-photo", 4], ["电子发票-订单", "application/pdf", "invoice", 0.2], ["头像", "image/webp", "avatar", 0.2], ["退货凭证", "image/jpeg", "return-evidence", 3], ["聊天截图", "image/png", "support-chat", 1.1]];
const endings: Record<string, string> = { "image/jpeg": "jpg", "image/webp": "webp", "image/png": "png", "application/pdf": "pdf" };

function file(app: string, [name, contentType, purpose, size, uploader]: Row, days: number, state: FileState = "FILE_STATE_READY"): FileInfo {
  const p = apps.find((a) => a.appId === app)!.purposes!.find((p) => p.name === purpose);
  const kept = Number(p?.retentionSeconds ?? 0) / 86_400;
  return {
    appId: app, key: `${uploader}/${token()}`, uploader, uploaderKind: uploader === "backend" ? "UPLOADER_KIND_BACKEND" : uploader === machine ? "UPLOADER_KIND_MACHINE" : "UPLOADER_KIND_USER",
    purpose, name, contentType, size: String(Math.round(size)), state, createTime: at(days, 0.02),
    ...(state === "FILE_STATE_PENDING" ? { expireTime: at(days - 1, 0.02) } : { completeTime: at(days) }),
    ...(state === "FILE_STATE_READY" && kept ? { expireTime: at(days - kept) } : {}),
    ...(state === "FILE_STATE_DELETED" ? { deleteTime: at(days / 8) } : {}),
  };
}

const files: FileInfo[] = [
  file(shop, ["毕业典礼合影-全班-原图未压缩.jpg", "image/jpeg", "review-photo", 18.7 * MB, uid(2)], 0.02, "FILE_STATE_PENDING"),
  ...named.map((row, i) => file(shop, row, 0.06 + i * 0.31)),
  file(shop, ["广告二维码勿扫.png", "image/png", "review-photo", 0.9 * MB, uid(6)], 0.9, "FILE_STATE_DELETED"),
  ...Array.from({ length: 46 }, (_, i) => {
    const [name, type, purpose, size] = more[Math.floor(random() * more.length)];
    const who = purpose === "invoice" ? "backend" : uid(Math.floor(random() * 9));
    return file(shop, [purpose === "avatar" && random() < 0.5 ? "" : `${name}${88_190 - i * 7}.${endings[type]}`, type, purpose, size * MB * (0.4 + random() * 1.6), who], 4.6 + i * 0.83);
  }),
  ...Array.from({ length: 3 }, (_, i) => file(shop, [`2025双十一首页横幅-第${i + 1}屏.png`, "image/png", "home-banner", (2 + i) * MB, "backend"], 410 + i)),
  file(notes, ["Lakeside survey, winter transect 14.mp4", "video/mp4", "attachment", 1.3 * GB, uid(1)], 0.4),
  file(notes, ["湖畔观鸟记录 2026-12.csv", "text/csv", "attachment", 0.06 * MB, buyer], 0.8),
  file(notes, ["Fieldnotes export 2026-12-23.zip", "application/zip", "export", 3.8 * GB, "backend"], 2.2),
  file(notes, ["Heron call, dusk.mp3", "audio/mpeg", "attachment", 6.2 * MB, uid(1)], 5),
  file(notes, ["样方照片 B7.jpg", "image/jpeg", "attachment", 8.1 * MB, uid(2)], 9),
].sort((a, b) => b.createTime.localeCompare(a.createTime));

export const first = files.find((f) => f.name === "书架一角.jpg")!;
// Files out of the ordinary, for the tests to open.
export const others = {
  pending: files.find((f) => f.state === "FILE_STATE_PENDING")!,
  deleted: files.find((f) => f.state === "FILE_STATE_DELETED")!,
  leftover: files.find((f) => f.purpose === "home-banner")!,
};

function detail(f: FileInfo, apps: App[]): FileDetail {
  const p = apps.find((a) => a.appId === f.appId)!.purposes!.find((p) => p.name === f.purpose);
  const size = Number(f.size);
  const parts = size > 64 * MB ? Math.ceil(size / (16 * MB)) : 1;
  return {
    file: f, object: `${f.appId}/${f.key}`, partCount: parts, partSize: String(parts > 1 ? 16 * MB : size), uploadUntil: new Date(Date.parse(f.createTime) + 86_400_000).toISOString(),
    downloads: p?.downloads ?? "DOWNLOADS_BACKEND", purposeConfigured: !!p, uploaderDeleted: f.uploader === uid(6), bucket: "files",
    ...(f.contentType.startsWith("image/") && p?.variants ? { variants: p.variants } : {}),
    ...(f === first ? { sha256: "n4bQgYhMfWWaL+qgxVrQFaO/TxsrC4Is0V1sFbDwCgg=" } : {}),
    ...(parts > 1 ? { uploadId: "2~nR8xVq0Zc3tY7mKfLw1sPbHd6uJgEoA" } : {}),
  };
}

const did = (n: number, days: number, action: string, f: FileInfo, reason = "", actorId = operator.userId): AuditEvent => ({
  id: `01a2a3${String(n).padStart(2, "0")}-0000-7000-8000-000000000000`, appId: f.appId, time: at(days), actorKind: "user", actorId, action, resourceType: "file", resourceId: f.key, outcome: "success", reason,
  attributes: { uploader: f.uploader, purpose: f.purpose, content_type: f.contentType, size: f.size!, state: "ready" }, clientIp: "203.0.113.8",
});
const called = (name: string) => files.find((f) => f.name === name)!;
const set = (n: number, days: number, action: string, resourceType: string, attributes: Record<string, string>, more: Partial<AuditEvent> = {}): AuditEvent => ({
  id: `01a2a3${String(n).padStart(2, "0")}-0000-7000-8000-000000000000`, appId: shop, time: at(days), actorKind: "user", actorId: operator.userId, action, resourceType, resourceId: shop, outcome: "success", attributes, clientIp: "203.0.113.8", ...more,
});
const audit: AuditEvent[] = [
  did(1, 0.03, "file.open", first, "核实用户举报：照片里有他人的家庭住址"),
  did(2, 0.11, "file.delete", called("广告二维码勿扫.png"), "多名用户举报的广告图片，已核实，按社区规范第 4 条处理"),
  did(3, 0.12, "file.open", called("广告二维码勿扫.png"), "核实举报", colleague),
  did(4, 0.8, "file.open", called("到货开箱全过程（外箱破损，书脊有明显压痕，请客服核实）.mp4"), "", colleague),
  did(5, 2.4, "file.open", first, "", colleague),
  did(6, 3.1, "file.open", called("Lakeside survey, winter transect 14.mp4"), "The owner asked why it does not play"),
  set(7, 6, "app.update", "app", { fields: "purposes.review-photo, limits", enabled: "true" }),
  set(8, 6.2, "webhook.save", "webhook", { fields: "url, secret", enabled: "true" }, { actorId: colleague }),
  set(9, 9, "key.create", "key", { name: "shop-api" }),
  set(10, 30, "app.create", "app", {}, { actorKind: "system", actorId: "import" }),
];

// Thirty days of uploads: fewer at the end of the week, and one app whose
// uploads fail more often of late. Nobody uploads to the others.
const days = (app: string, calm: boolean): UploadDay[] =>
  Array.from({ length: 30 }, (_, i) => {
    const back = 29 - i;
    const day = at(back).slice(0, 10);
    const wave = [0.7, 1.1, 1.05, 1, 1.1, 1.2, 0.8][new Date(day).getUTCDay()] * (0.9 + ((i * 7919) % 23) / 100) * (app === shop ? 1 : app === notes ? 0.14 : 0) * (back ? 1 : 0.55);
    const all = Math.round(290 * wave);
    const abandoned = Math.round(all * (!calm && app === shop && back < 5 ? 0.21 : 0.032));
    const pending = back ? 0 : Math.round(all * 0.06);
    const completed = all - abandoned - pending;
    return { day, uploads: String(all), completed: String(completed), abandoned: String(abandoned), pending: String(pending), completedBytes: String(Math.round(completed * (app === shop ? 5.4 : 61) * MB * (0.8 + ((i * 31) % 17) / 40))) };
  });

const keys = ["uploads", "completed", "abandoned", "pending", "completedBytes"] as const;
const added = (list: UploadDay[]): UploadDay => Object.fromEntries(keys.map((k) => [k, String(list.reduce((n, d) => n + Number(d[k]), 0))]));

function overview(app: string, calm: boolean, apps: App[]): Overview {
  const held: Record<string, [string, number, number, boolean][]> = {
    [shop]: [["avatar", 18_204, 3.4 * GB, true], ["review-photo", 21_377, 148 * GB, true], ["return-evidence", 1_962, 61 * GB, true], ["invoice", 40_118, 8.2 * GB, true], ["support-chat", 6_540, 19 * GB, true], ...(calm ? [] : [["home-banner", 37, 0.21 * GB, false] as [string, number, number, boolean]])],
    [notes]: [["attachment", 5_208, 412 * GB, true], ["export", 6, 21 * GB, true]],
    [harbor]: [["delivery-note", 612, 0.4 * GB, false], ["shipment-photo", 1_840, 5.1 * GB, false]],
  };
  // What the settings have, and any other that has files.
  const holds = (a: App): [string, number, number, boolean][] => [
    ...(a.purposes ?? []).map(({ name }): [string, number, number, boolean] => [...(held[a.appId]?.find((h) => h[0] === name)?.slice(0, 3) ?? [name, 0, 0]), true] as [string, number, number, boolean]),
    ...(held[a.appId] ?? []).filter(([name]) => !a.purposes?.some((p) => p.name === name)),
  ];
  const of = apps.filter((a) => !app || a.appId === app);
  const each = of.map((a) => days(a.appId, calm));
  const range = days("", calm).map((d, i) => ({ ...added(each.map((x) => x[i])), day: d.day }));
  return {
    apps: of.map((a) => ({
      appId: a.appId, files: String(holds(a).reduce((n, [, f]) => n + f, 0)), bytes: String(Math.round(holds(a).reduce((n, [, , b]) => n + b, 0))),
      purposes: holds(a).map(([purpose, f, b, configured]) => ({ purpose, files: String(f), bytes: String(Math.round(b)), configured })),
    })),
    days: range, total: { ...added(range), day: "" },
  };
}

// How many files a page looks at with several filters: few, so that pages are
// short, or empty, and go on, as crate's are among many files.
const scan = 10;

function list(app: string, q: URLSearchParams) {
  const size = Number(q.get("page_size") || 50), skip = Number(q.get("page_token") || 0);
  const [since, until] = ["since", "until"].map((k) => Date.parse(q.get(k) ?? ""));
  const filters: ((f: FileInfo) => boolean)[] = [];
  for (const [k, of] of [["uploader", (f: FileInfo) => f.uploader], ["purpose", (f: FileInfo) => f.purpose], ["type_family", (f: FileInfo) => f.contentType.split("/")[0]], ["state", (f: FileInfo) => f.state]] as const) if (q.get(k)) filters.push((f) => of(f) === q.get(k));
  const all = files.filter((f) => f.appId === app && !(Date.parse(f.createTime) < since) && !(Date.parse(f.createTime) >= until));
  if (q.get("order") === "FILE_ORDER_LARGEST") all.sort((a, b) => Number(b.size) - Number(a.size));
  const matches = (f: FileInfo) => filters.every((x) => x(f));
  const [from, end] = filters.length > 1 ? [all.slice(skip, skip + scan).filter(matches), skip + scan < all.length] : [all.filter(matches).slice(skip, skip + size), all.filter(matches).length > skip + size];
  return { files: from, nextPageToken: end ? String(skip + (filters.length > 1 ? scan : size)) : "" };
}

function uploader(appId: string, id: string, apps: App[]): Uploader {
  const own = files.filter((f) => f.appId === appId && f.uploader === id && f.state === "FILE_STATE_READY");
  const now = own.filter((f) => Date.parse(f.createTime) > Date.now() - 86_400_000);
  const sum = (list: FileInfo[]) => String(list.reduce((n, f) => n + Number(f.size), 0));
  const backend = id === "backend";
  return {
    appId, userId: id, kind: backend ? "UPLOADER_KIND_BACKEND" : id === machine ? "UPLOADER_KIND_MACHINE" : "UPLOADER_KIND_USER", files: String(own.length), bytes: sum(own),
    todayUploads: id === uid(3) ? "268" : String(backend ? 0 : now.length), todayBytes: backend ? "0" : sum(now), ...(backend ? {} : { limits: apps.find((a) => a.appId === appId)!.limits }), deleted: id === uid(6),
  };
}

// World is the settings of all apps, which changes write to.
interface World {
  apps: App[];
  revision: number;
  revisions: Map<string, number>;
  wardKeys: Map<string, string>;
  keys: Map<string, AppKey[]>;
  webhooks: Map<string, WebhookSettings>;
  audit: AuditEvent[];
}

const worlds = new Map<string, World>();

function worldOf(state: string): World {
  const there = worlds.get(state);
  if (there) return there;
  const made: World = {
    apps: structuredClone(state === "none" ? [] : state === "calm" ? apps.filter((a) => !a.problem) : apps),
    revision: 41,
    revisions: new Map([[shop, 41], [notes, 28], [studio, 17], [harbor, 9]]),
    wardKeys: new Map([[shop, "••••8d1c"]]),
    keys: new Map([[shop, [{ keyId: "01a2a206-0000-7000-8000-000000000001", name: "shop-api", hint: "••••K7QD", createTime: at(80), createdBy: "import" }, { keyId: "01a2a206-0000-7000-8000-000000000002", name: "invoice-worker", hint: "••••M3XA", createTime: at(9), createdBy: operator.userId }]], [notes, [{ keyId: "01a2a206-0000-7000-8000-000000000003", name: "notes-server", hint: "••••W2ZT", createTime: at(60), createdBy: colleague }]]]),
    webhooks: new Map([
      [shop, { enabled: true, revision: "33", settings: { events: "file.deleted" }, secretHints: { url: "https://shop.example.com/••••", secret: "••••Zk4=" }, updateTime: at(6.2) }],
      [studio, { enabled: true, revision: "12", secretHints: { url: "https://studio.example.com/••••", secret: "••••9aQ=" }, problem: "The secrets cannot be opened with the keys of [secrets] in crate's configuration. Enter them again.", updateTime: at(40) }],
    ]),
    audit: [...audit],
  };
  worlds.set(state, made);
  return made;
}

const refusal = (reason: string, detail: string) => ({ type: `https://crate.luminyra.dev/${reason}`, title: detail, detail });

const invalid = (detail: string): [number, object] => [400, refusal("CRATE_INVALID_ARGUMENT", detail)];
const stale: [number, object] = [409, refusal("CRATE_SETTINGS_CHANGED", "The settings were changed meanwhile. Read them again.")];
const hintOf = (secret: string) => `••••${secret.length >= 16 ? secret.slice(-4) : ""}`;

interface Sent {
  appId?: string;
  revision?: string;
  enabled?: boolean;
  purposes?: Purpose[];
  limits?: App["limits"];
  key?: string;
  name?: string;
  settings?: Record<string, string>;
  secrets?: Record<string, string>;
  keepSecrets?: string[];
}

// settings answers what is about the apps themselves, as crate's own checks do,
// or undefined for another path.
function settings(w: World, method: string, p: string, sent: Sent, may: boolean): object | [number, object] | undefined {
  const forbidden: [number, object] = [403, refusal("CRATE_FORBIDDEN", "Changing settings needs one of the console's settings roles, which you do not have.")];
  const note = (app: string, action: string, resourceType: string, attributes: Record<string, string> = {}, resourceId = app) =>
    w.audit.unshift({ id: `01a2a4${String(w.audit.length).padStart(2, "0")}-0000-7000-8000-000000000000`, appId: app, time: new Date().toISOString(), actorKind: "user", actorId: operator.userId, action, resourceType, resourceId, outcome: "success", attributes, clientIp: "203.0.113.8" });
  if (p === "/apps") {
    const id = sent.appId ?? "";
    if (!may) return forbidden;
    if (w.apps.some((a) => a.appId === id)) return [409, refusal("CRATE_APP_EXISTS", "crate serves the app already.")];
    if (!Object.hasOwn(wardNames, id)) return invalid("ward has no app with this ID.");
    w.apps = [...w.apps, { appId: id, name: wardNames[id], enabled: true, limits: { dailyUploads: "300", dailyBytes: String(GB) } }].sort((a, b) => a.appId.localeCompare(b.appId));
    w.revisions.set(id, ++w.revision);
    note(id, "app.create", "app");
    return view(w, id);
  }
  const [, app, rest] = /^\/apps\/([^/:]+)(:setWardKey|\/keys(?:\/.+)?|\/webhook)?$/.exec(p) ?? [];
  if (!app) return undefined;
  const a = w.apps.find((x) => x.appId === app);
  if (!a) return [404, refusal("CRATE_UNKNOWN_APP", "crate serves no app of that ID.")];
  if (method !== "GET" && !may) return forbidden;
  if (rest === ":setWardKey") {
    if (a.problem) return invalid("The settings of the app cannot be read. Save them anew first.");
    if (sent.key?.startsWith("rk_other")) return invalid("ward does not take this as a secret key of the app.");
    if (sent.key) w.wardKeys.set(app, hintOf(sent.key));
    else w.wardKeys.delete(app);
    w.revisions.set(app, ++w.revision);
    note(app, "app.ward_key", "app", { set: String(!!sent.key) });
    return view(w, app);
  }
  if (rest?.startsWith("/keys")) {
    const keys = w.keys.get(app) ?? [];
    if (method === "GET") return { keys };
    if (method === "POST") {
      const key: AppKey = { keyId: `01a2a207-0000-7000-8000-${String(++w.revision).padStart(12, "0")}`, name: sent.name, hint: "••••LOOK", createTime: new Date().toISOString(), createdBy: operator.userId };
      w.keys.set(app, [...keys, key]);
      note(app, "key.create", "key", { name: sent.name ?? "" }, key.keyId);
      return { key, secret: `crate_sk_${letters}${letters.slice(0, 16)}LOOK` };
    }
    const gone = keys.find((k) => rest === `/keys/${k.keyId}`);
    if (!gone) return [404, refusal("CRATE_UNKNOWN_KEY", "The app has no such key.")];
    w.keys.set(app, keys.filter((k) => k !== gone));
    note(app, "key.revoke", "key", { name: gone.name ?? "" }, gone.keyId);
    return {};
  }
  if (rest === "/webhook") {
    const now = w.webhooks.get(app);
    if (method === "GET") return now ?? { revision: "0" };
    if (method === "DELETE") {
      if (!now) return [404, refusal("CRATE_NO_WEBHOOK", "The app has no webhook.")];
      w.webhooks.delete(app);
      a.webhookHost = "";
      note(app, "webhook.delete", "webhook");
      return {};
    }
    if ((sent.revision ?? "0") !== (now?.revision ?? "0")) return stale;
    const { url } = sent.secrets ?? {};
    if (url && /^https?:\/\/(localhost|10\.|127\.|192\.168\.)/.test(url)) return [400, refusal("CRATE_INTERNAL_ADDRESS", "The address is in an internal network, which crate does not call unless webhooks.allow_networks in its configuration lists it.")];
    if (now?.problem && sent.keepSecrets?.length) return invalid("The stored secrets cannot be opened. Enter them again.");
    const secretHints = { ...Object.fromEntries((sent.keepSecrets ?? []).map((k) => [k, now?.secretHints?.[k] ?? ""])), ...Object.fromEntries(Object.entries(sent.secrets ?? {}).map(([k, v]) => [k, k === "url" ? `${new URL(v).origin}/••••` : hintOf(v)])) };
    if (!secretHints.url || !secretHints.secret) return invalid("The webhook lacks its url or its secret.");
    const next: WebhookSettings = { enabled: !!sent.enabled, revision: String(++w.revision), settings: sent.settings, secretHints, updateTime: new Date().toISOString() };
    w.webhooks.set(app, next);
    a.webhookHost = next.enabled ? new URL(secretHints.url).host : "";
    note(app, "webhook.save", "webhook", { fields: Object.keys(sent.secrets ?? {}).join(", "), enabled: String(next.enabled) });
    return next;
  }
  if (method === "GET") return view(w, app);
  const used = overview(app, false, [a]).apps![0].purposes!.filter((x) => Number(x.files) > 0).map((x) => x.purpose);
  if (method === "DELETE") {
    if (used.length) return [400, refusal("CRATE_APP_IN_USE", "The app has uploaded files. Turn it off instead.")];
    w.apps = w.apps.filter((x) => x !== a);
    for (const of of [w.keys, w.webhooks, w.wardKeys]) of.delete(app);
    note(app, "app.delete", "app");
    return {};
  }
  if (sent.revision !== String(w.revisions.get(app))) return stale;
  const next = sent.purposes ?? [];
  const gone = used.filter((name) => !next.some((x) => x.name === name));
  if (gone.length) return [400, refusal("CRATE_PURPOSE_IN_USE", `The purpose ${gone.join(", ")} has files, so it can be neither removed nor renamed. Close it instead: it takes no more files then.`)];
  const opened = next.filter((x) => x.downloads === "DOWNLOADS_APP" && used.includes(x.name) && a.purposes?.some((y) => y.name === x.name && y.downloads !== "DOWNLOADS_APP"));
  if (opened.length) return [400, refusal("CRATE_PURPOSE_IN_USE", `The purpose ${opened[0].name} has files that only the backend could give out, which everyone in the app who holds a key could read then.`)];
  if (next.some((x) => !x.types?.length)) return invalid("List at least one content type and its largest size.");
  if (next.some((x) => x.uploaders?.length) && !(Number(sent.limits?.dailyUploads) && Number(sent.limits?.dailyBytes))) return invalid("Say how many files and bytes each user and machine may upload in a day. Both must be positive.");
  const fields = [...new Set([...next, ...(a.purposes ?? [])].map((x) => x.name))].filter((name) => JSON.stringify(next.find((x) => x.name === name)) !== JSON.stringify(a.purposes?.find((x) => x.name === name))).map((name) => `purposes.${name}`);
  if (JSON.stringify(sent.limits) !== JSON.stringify(a.limits)) fields.push("limits");
  if (!!a.enabled !== !!sent.enabled) fields.push("enabled");
  Object.assign(a, { enabled: !!sent.enabled, purposes: next, limits: sent.limits, problem: undefined, stopped: undefined });
  w.revisions.set(app, ++w.revision);
  note(app, "app.update", "app", { fields: fields.join(", "), enabled: String(a.enabled) });
  return view(w, app);
}

const view = (w: World, app: string): AppSettings => ({ app: w.apps.find((a) => a.appId === app)!, revision: String(w.revisions.get(app)), wardKeyHint: w.wardKeys.get(app) ?? "", createTime: at(80), updateTime: at(6) });

// may says which of the two roles a state has.
const may = (state: string) => ({ admin: state !== "viewer" && state !== "settings", settings: state !== "viewer" && state !== "admin" });

// answer is the body of an answer, or its status and why it is refused.
function answer(method: string, url: URL, state: string, base: string, sent: Sent): object | [number, object] {
  const w = worldOf(state);
  const { apps } = w;
  const p = decodeURIComponent(url.pathname).replace(/^\/v1\/admin/, "");
  const q = url.searchParams;
  const calm = state === "calm";
  if (p === "/overview") return overview(q.get("app_id") ?? "", calm, apps);
  if (p === "/audit") {
    const [since, until] = ["since", "until"].map((k) => Date.parse(q.get(k) ?? ""));
    const matches = (e: AuditEvent) => ([["app_id", e.appId], ["actor_id", e.actorId], ["action", e.action], ["resource_id", e.resourceId]] as const).every(([k, v]) => !q.get(k) || q.get(k) === v) && !(Date.parse(e.time) < since) && !(Date.parse(e.time) >= until);
    return { events: w.audit.filter(matches).slice(0, Number(q.get("page_size") || 50)), nextPageToken: "" };
  }
  const changed = settings(w, method, p, sent, may(state).settings);
  if (changed) return changed;
  const [, app, what, rest] = /^\/apps\/([^/]+)\/(files|users)(?:\/(.+))?$/.exec(p) ?? [];
  if (!apps.some((a) => a.appId === app)) return [404, refusal("CRATE_UNKNOWN_APP", "crate serves no such app.")];
  if (what === "users") return /^[\w.-]+$/.test(rest) ? uploader(app, rest, apps) : [400, refusal("CRATE_INVALID_ARGUMENT", "The user must be an ID.")];
  if (!rest) {
    if (q.get("uploader") && !/^[\w.-]+$/.test(q.get("uploader")!)) return [400, refusal("CRATE_INVALID_ARGUMENT", "The uploader must be an ID of up to 128 letters, digits and ._-.")];
    if (q.get("uploader") && q.get("order")) return [400, refusal("CRATE_INVALID_ARGUMENT", "The files of one uploader are listed by when they were created.")];
    return list(app, q);
  }
  const [key, verb] = rest.split(":");
  const f = files.find((f) => f.appId === app && f.key === key);
  if (!f) return [404, refusal("CRATE_NOT_FOUND", "There is no such file.")];
  if (!verb) return detail(f, apps);
  if (method !== "POST" || !may(state).admin) return [403, refusal("CRATE_FORBIDDEN", "This needs an admin role.")];
  if (verb === "delete") return { file: { ...f, state: "FILE_STATE_DELETED", deleteTime: at(0) } };
  const address = (version: string) => `${base}/look-files/${state === "blocked" ? "none" : version}?name=${encodeURIComponent(f.name || f.key)}`;
  return { url: address("original"), expireTime: at(0, -5 / 60), variantUrls: Object.fromEntries((detail(f, apps).variants ?? []).map((v) => [v.name, address(v.name)])) };
}

// picture is what every made-up file holds: a shelf of books, by its version.
const picture = (version: string) => {
  const [w, h] = version === "thumb" ? [200, 200] : version === "large" ? [1600, 1200] : [2400, 1800];
  const books = ["#0f766e", "#b45309", "#1d4ed8", "#be123c", "#4d7c0f", "#6d28d9", "#0e7490", "#a16207", "#9f1239", "#334155"].map((c, i) => `<rect x="${24 + i * 25}" y="${70 + ((i * 37) % 44)}" width="22" height="${170 - ((i * 37) % 44)}" rx="2" fill="${c}"/>`).join("");
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="${version === "thumb" ? "40 0 300 300" : "0 0 400 300"}" preserveAspectRatio="xMidYMid slice"><rect width="400" height="300" fill="#efe4d2"/>${books}<circle cx="330" cy="150" r="34" fill="#f59e0b"/><rect x="326" y="184" width="8" height="56" fill="#78350f"/><rect y="240" width="400" height="60" fill="#8b5e34"/></svg>`;
};

// empty is what a crate that has just started answers.
function empty(v: object): object {
  if ("days" in v) {
    const o = v as Overview;
    const none = (d: UploadDay): UploadDay => ({ ...d, ...Object.fromEntries(keys.map((k) => [k, "0"])) });
    return { apps: o.apps!.map((a) => ({ ...a, files: "0", bytes: "0", purposes: a.purposes!.filter((p) => p.configured).map((p) => ({ ...p, files: "0", bytes: "0" })) })), days: o.days!.map(none), total: none(o.total!) };
  }
  return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, Array.isArray(x) ? [] : k === "nextPageToken" ? "" : x]));
}

const b64 = (v: object) => Buffer.from(JSON.stringify(v)).toString("base64url");

const json = (res: ServerResponse, v: unknown, status = 200) => {
  res.statusCode = status;
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(v));
};

// api is crate's AdminService alone, and the storage that it gives addresses
// of. A state other than the usual is in the address, as
// /look-error/v1/admin/overview. bridge's preview has it too.
export const api: Connect.NextHandleFunction = async (req, res, next) => {
  const url = new URL(req.url ?? "/", "http://look");
  const [, stored] = /^\/look-files\/(\w+)$/.exec(url.pathname) ?? [];
  if (stored) {
    if (stored === "none") return void res.writeHead(403).end();
    return void res.writeHead(200, { "Content-Type": "image/svg+xml" }).end(picture(stored));
  }
  const [, state = "", rest] = /^(?:\/look-(\w+))?(\/v1\/admin\/.*)$/.exec(url.pathname) ?? [];
  if (!rest) return next();
  url.pathname = rest;
  if (state === "denied") return json(res, refusal("CRATE_FORBIDDEN", "The token has none of the console's roles."), 403);
  if (rest === "/v1/admin/operator") return json(res, { ...operator, ...may(state) });
  if (rest === "/v1/admin/apps" && req.method === "GET") return json(res, { apps: worldOf(state).apps, buckets, variantsAvailable: true });
  if (state === "slow") return;
  if (state === "error") return json(res, { title: "internal error" }, 500);
  let sent = "";
  for await (const chunk of req) sent += chunk;
  // Where this is asked from: bridge's preview has it under /api/crate.
  const base = (req.originalUrl ?? "").replace(/(\/look-\w+)?\/v1\/admin\/.*$/, "");
  const found = answer(req.method ?? "GET", url, state, base, sent ? (JSON.parse(sent) as Sent) : {});
  if (Array.isArray(found)) return json(res, found[1], found[0]);
  json(res, state === "empty" ? empty(found) : found);
};

export function mock(): Plugin {
  const handle: Connect.NextHandleFunction = async (req, res, next) => {
    const url = new URL(req.url ?? "/", `http://${req.headers.host}`);
    // The API's requests carry no cookies: the state goes in their address.
    const picked = /(?:^|; )look=(\w+)/.exec(req.headers.cookie ?? "")?.[1];
    if (url.pathname === "/oauth2/apps") return json(res, wardApps(url));
    if (url.pathname.startsWith(`/oauth2/apps/${shop}/icon/`)) return void res.writeHead(200, { "Content-Type": "image/svg+xml" }).end(wardIcon);
    if (url.pathname.startsWith("/oauth2/apps/")) return void res.writeHead(404).end();
    if (url.pathname === "/config.json") return json(res, { issuer: url.origin, client_id: "look", server: picked ? `/look-${picked}/` : "/" });
    // A ward that lets everyone in at once: the nonce comes back in the code.
    const there = (p: string) => `${url.origin}/oauth2/${p}`;
    if (url.pathname === "/.well-known/openid-configuration") return json(res, { issuer: url.origin, authorization_endpoint: there("authorize"), token_endpoint: there("token"), end_session_endpoint: there("logout") });
    if (url.pathname === "/oauth2/token") {
      let form = "";
      for await (const chunk of req) form += chunk;
      const nonce = Buffer.from(new URLSearchParams(form).get("code") ?? "", "base64url").toString();
      return json(res, { access_token: "look", token_type: "Bearer", expires_in: 86_400, id_token: `${b64({ alg: "none" })}.${b64({ iss: url.origin, aud: "look", nonce, sub: "look", exp: Math.floor(Date.now() / 1000) + 86_400 })}.` });
    }
    if (url.pathname.startsWith("/oauth2/")) {
      const to = new URL(url.searchParams.get("redirect_uri") ?? "/", url.origin);
      if (url.searchParams.has("nonce")) to.searchParams.set("code", Buffer.from(url.searchParams.get("nonce")!).toString("base64url"));
      to.searchParams.set("state", url.searchParams.get("state") ?? "");
      return void res.writeHead(302, { Location: to.href }).end();
    }
    api(req, res, next);
  };
  return {
    name: "crate-mock",
    configureServer: (server) => void server.middlewares.use(handle),
    configurePreviewServer: (server) => void server.middlewares.use(handle),
  };
}
