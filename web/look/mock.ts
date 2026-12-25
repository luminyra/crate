import type { ServerResponse } from "node:http";
import type { Connect, Plugin } from "vite";

import type { App, AuditEvent, FileDetail, FileInfo, FileState, Operator, Overview, Uploader, UploadDay } from "../src/lib/api.ts";

// mock answers as crate's AdminService does, with made-up data, for looking at
// the console without a crate or a ward. Opening and deleting a file are taken
// and forgotten. The cookie "look" shows the console's other states: empty,
// error, slow, denied, viewer, who may only read, calm, with nothing to do, or
// blocked, where images cannot be had.

const at = (days: number, hours = 0) => new Date(Date.now() - (days * 24 + hours) * 3_600_000).toISOString();
const MB = 1024 ** 2;
const GB = 1024 ** 3;

// ward's word on its apps: the first has an icon, and that of the second
// cannot be had.
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const notes = "01a2a202-8d51-76f5-a2d8-edf9261bb394";
const wardApps = (url: URL) => ({ apps: [{ app_id: shop, name: "山隅书店" }, { app_id: notes, name: "Fieldnotes" }].filter((a) => url.searchParams.getAll("app_id").includes(a.app_id)).map((a) => ({ ...a, icon_url: `${url.origin}/oauth2/apps/${a.app_id}/icon/look/128.png` })) });
const wardIcon = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#0f766e"/><path d="M12 20l18 5v24l-18-5zM52 20l-18 5v24l18-5z" fill="#fff"/></svg>';

const operator: Operator = { userId: "01a2a202-8d9c-7b10-9f52-6a1c0e7d2b45", name: "林夏", admin: true };
const colleague = "01a2a202-8d9e-7c33-8a07-4be19d50f6c8";

const mostly = (max: number, ...types: string[]) => types.map((contentType) => ({ contentType, maxSize: String(max) }));
const docx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document";
const xlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet";
const variants = [{ name: "large", resize: "fit", width: 1600, height: 1600, format: "webp", quality: 82 }, { name: "thumb", resize: "fill", width: 200, height: 200, format: "webp" }];

const apps: App[] = [
  {
    appId: shop,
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
    limits: { dailyUploads: "1000", dailyBytes: String(5 * GB) },
    purposes: [
      { name: "attachment", uploaders: ["users"], downloads: "DOWNLOADS_BACKEND", types: mostly(2 * GB, "image/jpeg", "image/png", "application/pdf", "audio/mpeg", "video/mp4", "text/csv"), keepDeleted: true },
      { name: "export", uploaders: [], downloads: "DOWNLOADS_BACKEND", types: mostly(20 * GB, "application/zip"), retentionSeconds: String(7 * 86_400) },
    ],
  },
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

function detail(f: FileInfo): FileDetail {
  const p = apps.find((a) => a.appId === f.appId)!.purposes!.find((p) => p.name === f.purpose);
  const size = Number(f.size);
  const parts = size > 64 * MB ? Math.ceil(size / (16 * MB)) : 1;
  return {
    file: f, object: `${f.appId}/${f.key}`, partCount: parts, partSize: String(parts > 1 ? 16 * MB : size), uploadUntil: new Date(Date.parse(f.createTime) + 86_400_000).toISOString(),
    downloads: p?.downloads ?? "DOWNLOADS_BACKEND", purposeConfigured: !!p, uploaderDeleted: f.uploader === uid(6),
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
const audit: AuditEvent[] = [
  did(1, 0.03, "file.open", first, "核实用户举报：照片里有他人的家庭住址"),
  did(2, 0.11, "file.delete", called("广告二维码勿扫.png"), "多名用户举报的广告图片，已核实，按社区规范第 4 条处理"),
  did(3, 0.12, "file.open", called("广告二维码勿扫.png"), "核实举报", colleague),
  did(4, 0.8, "file.open", called("到货开箱全过程（外箱破损，书脊有明显压痕，请客服核实）.mp4"), "", colleague),
  did(5, 2.4, "file.open", first, "", colleague),
  did(6, 3.1, "file.open", called("Lakeside survey, winter transect 14.mp4"), "The owner asked why it does not play"),
];

// Thirty days of uploads: fewer at the end of the week, and one app whose
// uploads fail more often of late.
const days = (app: string, calm: boolean): UploadDay[] =>
  Array.from({ length: 30 }, (_, i) => {
    const back = 29 - i;
    const day = at(back).slice(0, 10);
    const wave = [0.7, 1.1, 1.05, 1, 1.1, 1.2, 0.8][new Date(day).getUTCDay()] * (0.9 + ((i * 7919) % 23) / 100) * (app === shop ? 1 : 0.14) * (back ? 1 : 0.55);
    const all = Math.round(290 * wave);
    const abandoned = Math.round(all * (!calm && app === shop && back < 5 ? 0.21 : 0.032));
    const pending = back ? 0 : Math.round(all * 0.06);
    const completed = all - abandoned - pending;
    return { day, uploads: String(all), completed: String(completed), abandoned: String(abandoned), pending: String(pending), completedBytes: String(Math.round(completed * (app === shop ? 5.4 : 61) * MB * (0.8 + ((i * 31) % 17) / 40))) };
  });

const keys = ["uploads", "completed", "abandoned", "pending", "completedBytes"] as const;
const added = (list: UploadDay[]): UploadDay => Object.fromEntries(keys.map((k) => [k, String(list.reduce((n, d) => n + Number(d[k]), 0))]));

function overview(app: string, calm: boolean): Overview {
  const held: Record<string, [string, number, number, boolean][]> = {
    [shop]: [["avatar", 18_204, 3.4 * GB, true], ["review-photo", 21_377, 148 * GB, true], ["return-evidence", 1_962, 61 * GB, true], ["invoice", 40_118, 8.2 * GB, true], ["support-chat", 6_540, 19 * GB, true], ...(calm ? [] : [["home-banner", 37, 0.21 * GB, false] as [string, number, number, boolean]])],
    [notes]: [["attachment", 5_208, 412 * GB, true], ["export", 6, 21 * GB, true]],
  };
  const of = apps.map((a) => a.appId).filter((id) => !app || id === app);
  const each = of.map((id) => days(id, calm));
  const range = each[0].map((d, i) => ({ ...added(each.map((x) => x[i])), day: d.day }));
  return {
    apps: of.map((appId) => ({
      appId, files: String(held[appId].reduce((n, [, f]) => n + f, 0)), bytes: String(Math.round(held[appId].reduce((n, [, , b]) => n + b, 0))),
      purposes: held[appId].map(([purpose, f, b, configured]) => ({ purpose, files: String(f), bytes: String(Math.round(b)), configured })),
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

function uploader(appId: string, id: string): Uploader {
  const own = files.filter((f) => f.appId === appId && f.uploader === id && f.state === "FILE_STATE_READY");
  const now = own.filter((f) => Date.parse(f.createTime) > Date.now() - 86_400_000);
  const sum = (list: FileInfo[]) => String(list.reduce((n, f) => n + Number(f.size), 0));
  const backend = id === "backend";
  return {
    appId, userId: id, kind: backend ? "UPLOADER_KIND_BACKEND" : id === machine ? "UPLOADER_KIND_MACHINE" : "UPLOADER_KIND_USER", files: String(own.length), bytes: sum(own),
    todayUploads: id === uid(3) ? "268" : String(backend ? 0 : now.length), todayBytes: backend ? "0" : sum(now), ...(backend ? {} : { limits: apps.find((a) => a.appId === appId)!.limits }), deleted: id === uid(6),
  };
}

const refusal = (reason: string, detail: string) => ({ type: `https://crate.luminyra.dev/${reason}`, title: detail, detail });

// answer is the body of an answer, or its status and why it is refused.
function answer(method: string, url: URL, state: string, base: string): object | [number, object] {
  const p = decodeURIComponent(url.pathname).replace(/^\/v1\/admin/, "");
  const q = url.searchParams;
  const calm = state === "calm";
  if (p === "/overview") return overview(q.get("app_id") ?? "", calm);
  if (p === "/audit") {
    const [since, until] = ["since", "until"].map((k) => Date.parse(q.get(k) ?? ""));
    const matches = (e: AuditEvent) => ([["app_id", e.appId], ["actor_id", e.actorId], ["action", e.action], ["resource_id", e.resourceId]] as const).every(([k, v]) => !q.get(k) || q.get(k) === v) && !(Date.parse(e.time) < since) && !(Date.parse(e.time) >= until);
    return { events: audit.filter(matches).slice(0, Number(q.get("page_size") || 50)), nextPageToken: "" };
  }
  const [, app, what, rest] = /^\/apps\/([^/]+)\/(files|users)(?:\/(.+))?$/.exec(p) ?? [];
  if (!apps.some((a) => a.appId === app)) return [404, refusal("CRATE_UNKNOWN_APP", "crate serves no such app.")];
  if (what === "users") return /^[\w.-]+$/.test(rest) ? uploader(app, rest) : [400, refusal("CRATE_INVALID_ARGUMENT", "The user must be an ID.")];
  if (!rest) {
    if (q.get("uploader") && !/^[\w.-]+$/.test(q.get("uploader")!)) return [400, refusal("CRATE_INVALID_ARGUMENT", "The uploader must be an ID of up to 128 letters, digits and ._-.")];
    if (q.get("uploader") && q.get("order")) return [400, refusal("CRATE_INVALID_ARGUMENT", "The files of one uploader are listed by when they were created.")];
    return list(app, q);
  }
  const [key, verb] = rest.split(":");
  const f = files.find((f) => f.appId === app && f.key === key);
  if (!f) return [404, refusal("CRATE_NOT_FOUND", "There is no such file.")];
  if (!verb) return detail(f);
  if (method !== "POST" || state === "viewer") return [403, refusal("CRATE_FORBIDDEN", "This needs an admin role.")];
  if (verb === "delete") return { file: { ...f, state: "FILE_STATE_DELETED", deleteTime: at(0) } };
  const address = (version: string) => `${base}/look-files/${state === "blocked" ? "none" : version}?name=${encodeURIComponent(f.name || f.key)}`;
  return { url: address("original"), expireTime: at(0, -5 / 60), variantUrls: Object.fromEntries((detail(f).variants ?? []).map((v) => [v.name, address(v.name)])) };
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
export const api: Connect.NextHandleFunction = (req, res, next) => {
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
  if (rest === "/v1/admin/operator") return json(res, state === "viewer" ? { ...operator, admin: false } : operator);
  if (rest === "/v1/admin/apps") return json(res, { apps });
  if (state === "slow") return;
  if (state === "error") return json(res, { title: "internal error" }, 500);
  // Where this is asked from: bridge's preview has it under /api/crate.
  const base = (req.originalUrl ?? "").replace(/(\/look-\w+)?\/v1\/admin\/.*$/, "");
  const found = answer(req.method ?? "GET", url, state, base);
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
