/**
 * Browser-side upload client for Crate.
 *
 * Crate only authorizes an upload and returns short-lived storage addresses.
 * This client never receives a service key and does not decide application
 * ownership or permissions.
 */

export interface UploadRequest {
  purpose: string;
  contentType: string;
  size: number;
  name?: string;
  sha256?: string;
}

export interface UploadFile {
  key: string;
  name?: string;
  contentType?: string;
  size?: number;
}

export interface UploadPart {
  number: number;
  offset: number;
  size: number;
  method: string;
  url: string;
  headers?: Record<string, string>;
  expireTime?: string;
  expiresAt?: string;
}

export interface UploadSession {
  file: UploadFile;
  parts: UploadPart[];
  partCount: number;
  partSize?: number;
}

export interface UploadProgress {
  uploadedBytes: number;
  totalBytes: number;
  partNumber?: number;
}

export interface UploadOptions {
  signal?: AbortSignal;
  concurrency?: number;
  retries?: number;
  onProgress?: (progress: UploadProgress) => void;
  session?: UploadSession;
  /** Request signed addresses through the application that owns this session. */
  getPartAddresses?: (numbers: number[]) => Promise<UploadPart[]>;
}

export interface CrateUploadClientOptions {
  baseUrl: string;
  fetch?: typeof globalThis.fetch;
  headers?: HeadersInit;
  /** Use the backend routes only when the caller is an authorized backend. */
  backend?: boolean;
}

export class CrateUploadError extends Error {
  readonly status?: number;
  readonly code?: string;

  constructor(message: string, options: { status?: number; code?: string } = {}) {
    super(message);
    this.name = "CrateUploadError";
    this.status = options.status;
    this.code = options.code;
  }
}

const DEFAULT_RETRIES = 3;
const DEFAULT_CONCURRENCY = 3;
const TRANSIENT_STATUSES = new Set([408, 425, 429, 500, 502, 503, 504]);

function record(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) {
    throw new CrateUploadError("Invalid upload response");
  }
  return value as Record<string, unknown>;
}

function integer(value: unknown): number {
  const n = typeof value === "string" && /^\d+$/.test(value) ? Number(value) : value;
  if (typeof n !== "number" || !Number.isSafeInteger(n) || n < 0) {
    throw new CrateUploadError("Invalid upload integer");
  }
  return n;
}

function parseFile(value: unknown): UploadFile {
  const file = record(value);
  if (typeof file.key !== "string" || !file.key) throw new CrateUploadError("Missing upload key");
  return { ...file, key: file.key, ...(file.size != null ? { size: integer(file.size) } : {}) };
}

/** Decode a proto JSON PartAddress list or GetPartAddressesResponse. */
export function parseUploadParts(value: unknown): UploadPart[] {
  const parts: unknown = Array.isArray(value) ? value : record(value).parts;
  if (!Array.isArray(parts)) throw new CrateUploadError("Missing upload parts");
  return parts.map((item: unknown) => {
    const part = record(item);
    const number = integer(part.number);
    if (!number || typeof part.url !== "string" || !part.url) {
      throw new CrateUploadError("Invalid upload address");
    }
    const headers: Record<string, string> = {};
    for (const [key, val] of Object.entries(record(part.headers ?? {}))) {
      if (typeof val !== "string") throw new CrateUploadError("Invalid upload header");
      headers[key] = val;
    }
    const expireTime = part.expireTime ?? part.expiresAt;
    if (expireTime != null && (typeof expireTime !== "string" || !Number.isFinite(Date.parse(expireTime)))) {
      throw new CrateUploadError("Invalid address expiration");
    }
    return {
      number, offset: integer(part.offset ?? 0), size: integer(part.size ?? 0),
      method: typeof part.method === "string" && part.method ? part.method : "PUT",
      url: part.url, headers, ...(expireTime != null ? { expireTime } : {}),
    };
  });
}

/** Normalize proto JSON int64 strings before computing Blob byte ranges. */
export function parseUploadSession(value: unknown): UploadSession {
  const session = record(value);
  const partCount = integer(session.partCount);
  if (!partCount || partCount > 10_000) throw new CrateUploadError("Invalid upload part count");
  return {
    file: parseFile(session.file), partCount, parts: parseUploadParts(session.parts ?? []),
    ...(session.partSize != null ? { partSize: integer(session.partSize) } : {}),
  };
}

export class CrateUploadClient {
  private readonly baseUrl: string;
  private readonly request: typeof globalThis.fetch;
  private readonly headers: Headers;
  private readonly uploadPrefix: string;

  constructor(options: CrateUploadClientOptions) {
    this.baseUrl = options.baseUrl.replace(/\/$/, "");
    this.request = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.headers = new Headers(options.headers);
    this.uploadPrefix = options.backend ? "/v1/backend/files" : "/v1/files";
  }

  async createUpload(input: UploadRequest, signal?: AbortSignal): Promise<UploadSession> {
    if (!Number.isSafeInteger(input.size) || input.size < 0) {
      throw new CrateUploadError("Upload size must be a non-negative safe integer");
    }
    return this.json<unknown>(`${this.uploadPrefix}/uploads`, {
      method: "POST",
      body: JSON.stringify(input),
      signal,
    }).then(parseUploadSession);
  }

  async getPartAddresses(key: string, numbers: number[], signal?: AbortSignal): Promise<UploadPart[]> {
    return this.json<unknown>(
      `${this.uploadPrefix}/${encodeKey(key)}:partAddresses`,
      { method: "POST", body: JSON.stringify({ key, numbers }), signal },
    ).then(parseUploadParts);
  }

  async completeUpload(key: string, signal?: AbortSignal): Promise<UploadFile> {
    return this.json<unknown>(`${this.uploadPrefix}/${encodeKey(key)}:complete`, {
      method: "POST",
      body: JSON.stringify({ key }),
      signal,
    }).then(parseFile);
  }

  /** Create, transfer and confirm a Blob or File upload. */
  async upload(blob: Blob, input: Omit<UploadRequest, "size" | "contentType"> & Partial<Pick<UploadRequest, "contentType" | "size">>, options: UploadOptions = {}): Promise<UploadFile> {
    const contentType = input.contentType || blob.type || "application/octet-stream";
    const request: UploadRequest = {
      ...input,
      contentType,
      size: input.size ?? blob.size,
      ...(input.name ? { name: input.name } : blob instanceof File ? { name: blob.name } : {}),
    };
    if (request.size !== blob.size) {
      throw new CrateUploadError("Upload size does not match the Blob");
    }
    if (!options.session && !request.sha256) request.sha256 = await uploadSha256(blob, options.signal);

    const session = options.session ?? await this.createUpload(request, options.signal);
    await this.sendSession(blob, session, options);
    return this.completeUpload(session.file.key, options.signal);
  }

  /** Transfer only. The session owner is responsible for completion. */
  async sendSession(blob: Blob, session: UploadSession, options: UploadOptions = {}): Promise<void> {
    const { file, parts, partCount, partSize } = parseUploadSession(session);
    if (file.size !== undefined && blob.size !== file.size) {
      throw new CrateUploadError("Upload size does not match the session");
    }
    const { retries = DEFAULT_RETRIES, concurrency = DEFAULT_CONCURRENCY } = options;
    const controller = new AbortController();
    const signal = options.signal ? AbortSignal.any([controller.signal, options.signal]) : controller.signal;
    signal.throwIfAborted();
    if (!Number.isSafeInteger(retries) || retries < 0) throw new CrateUploadError("Invalid retry count");
    if (!Number.isSafeInteger(concurrency) || concurrency < 1) throw new CrateUploadError("Invalid concurrency");
    const addresses = new Map(parts.map(part => [part.number, part]));
    if (addresses.size !== parts.length || parts.some(part => part.number > partCount)) {
      throw new CrateUploadError("Invalid upload part numbers");
    }
    const refresh = async (numbers: number[]) => {
      signal?.throwIfAborted();
      const fresh = options.getPartAddresses
        ? parseUploadParts(await options.getPartAddresses(numbers))
        : await this.getPartAddresses(file.key, numbers, signal);
      for (const [index, number] of numbers.entries()) {
        const part = fresh[index];
        if (!part || part.number !== number) throw new CrateUploadError(`Missing address for part ${number}`);
        addresses.set(number, part);
      }
    };
    for (let first = 1; first <= partCount; first += 100) {
      const missing: number[] = [];
      for (let number = first; number < first + 100 && number <= partCount; number++) {
        if (!addresses.has(number)) missing.push(number);
      }
      if (missing.length) await refresh(missing);
    }

    const width = partSize ?? addresses.get(1)?.size;
    if (width === undefined || (partCount > 1 && (partCount - 1) * width >= blob.size) || partCount * width < blob.size) {
      throw new CrateUploadError("Invalid upload part size");
    }
    const transfer = async (number: number) => {
      const part = addresses.get(number);
      const offset = (number - 1) * width;
      if (!part || part.offset !== offset || part.size !== Math.min(width, blob.size - offset)) {
        throw new CrateUploadError(`Invalid byte range for part ${number}`);
      }
      await this.sendPart(blob, part, retries, signal);
      return part.size;
    };
    let next = 1;
    let uploadedBytes = 0;
    const worker = async (): Promise<void> => {
      while (next <= partCount) {
        const number = next++;
        let size: number;
        try {
          size = await transfer(number);
        } catch (error) {
          if (!(error instanceof CrateUploadError) ||
              (error.code !== "UPLOAD_SESSION_EXPIRED" && error.status !== 401 && error.status !== 403)) throw error;
          await refresh([number]);
          size = await transfer(number);
        }
        signal.throwIfAborted();
        uploadedBytes += size;
        options.onProgress?.({ uploadedBytes, totalBytes: blob.size, partNumber: number });
      }
    };
    try {
      await Promise.all(Array.from({ length: Math.min(concurrency, partCount) }, worker));
    } catch (error) {
      controller.abort(error);
      throw error;
    }
  }

  private async sendPart(blob: Blob, part: UploadPart, retries: number, signal?: AbortSignal): Promise<void> {
    const expiresAt = part.expireTime ? Date.parse(part.expireTime) : undefined;
    const body = blob.slice(part.offset, part.offset + part.size);
    let attempt = 0;
    while (true) {
      signal?.throwIfAborted();
      if (expiresAt !== undefined && (!Number.isFinite(expiresAt) || expiresAt <= Date.now())) {
        throw new CrateUploadError("Upload session has expired", { code: "UPLOAD_SESSION_EXPIRED" });
      }
      try {
        const headers = new Headers(part.headers);
        headers.delete("Content-Length");
        const response = await this.request(part.url, { method: part.method || "PUT", headers, body, signal, credentials: "omit", redirect: "error" });
        if (response.ok) return;
        const error = new CrateUploadError(`Crate storage rejected part ${part.number}`, { status: response.status });
        if (attempt >= retries || !TRANSIENT_STATUSES.has(response.status)) throw error;
      } catch (error) {
        if (signal?.aborted || isAbortError(error) || attempt >= retries || error instanceof CrateUploadError) throw error;
      }
      await delay(backoff(attempt), signal);
      attempt += 1;
    }
  }

  private async json<T>(path: string, init: RequestInit): Promise<T> {
    const headers = new Headers(this.headers);
    headers.set("Accept", "application/json");
    if (init.body) headers.set("Content-Type", "application/json");
    const response = await this.request(`${this.baseUrl}${path}`, { ...init, headers });
    if (!response.ok) {
      let code: string | undefined;
      try { code = (await response.clone().json() as { code?: string }).code; } catch { /* plain error response */ }
      throw new CrateUploadError(`Crate API request failed with ${response.status}`, { status: response.status, code });
    }
    return response.json() as Promise<T>;
  }
}

function encodeKey(key: string): string {
  return key.split("/").map(encodeURIComponent).join("/");
}

function backoff(attempt: number): number {
  return Math.min(5000, 200 * 2 ** attempt);
}

function delay(milliseconds: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason ?? new DOMException("The operation was aborted", "AbortError"));
    const abort = () => {
      clearTimeout(timer);
      reject(signal?.reason ?? new DOMException("The operation was aborted", "AbortError"));
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", abort);
      resolve();
    }, milliseconds);
    signal?.addEventListener("abort", abort, { once: true });
  });
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

export async function uploadSha256(blob: Blob, signal?: AbortSignal): Promise<string> {
  if (signal?.aborted) throw signal.reason ?? new DOMException("The operation was aborted", "AbortError");
  const digest = await crypto.subtle.digest("SHA-256", await blob.arrayBuffer());
  signal?.throwIfAborted();
  return btoa(String.fromCharCode(...new Uint8Array(digest)));
}
