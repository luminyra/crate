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
    return this.json<UploadSession>(`${this.uploadPrefix}/uploads`, {
      method: "POST",
      body: JSON.stringify(input),
      signal,
    });
  }

  async getPartAddresses(key: string, numbers: number[], signal?: AbortSignal): Promise<UploadPart[]> {
    return this.json<{ parts: UploadPart[] }>(
      `${this.uploadPrefix}/${encodeKey(key)}:partAddresses`,
      { method: "POST", body: JSON.stringify({ key, numbers }), signal },
    ).then((response) => response.parts ?? []);
  }

  async completeUpload(key: string, signal?: AbortSignal): Promise<UploadFile> {
    return this.json<UploadFile>(`${this.uploadPrefix}/${encodeKey(key)}:complete`, {
      method: "POST",
      body: JSON.stringify({ key }),
      signal,
    });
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
    if (!request.sha256) request.sha256 = await sha256(blob, options.signal);

    const session = options.session ?? await this.createUpload(request, options.signal);
    await this.sendSession(blob, session, options);
    return this.completeUpload(session.file.key, options.signal);
  }

  /** Transfer a previously created session, allowing resume after a reload. */
  async sendSession(blob: Blob, session: UploadSession, options: UploadOptions = {}): Promise<void> {
    if (blob.size !== (session.file.size ?? blob.size)) {
      throw new CrateUploadError("Upload size does not match the session");
    }
    const retries = options.retries ?? DEFAULT_RETRIES;
    const concurrency = Math.max(1, options.concurrency ?? DEFAULT_CONCURRENCY);
    const parts = [...session.parts];
    const known = new Set(parts.map((part) => part.number));
    for (let number = 1; number <= session.partCount; number += 1) {
      if (!known.has(number)) {
        const extra = await this.getPartAddresses(session.file.key, [number], options.signal);
        if (!extra[0]) throw new CrateUploadError(`Crate returned no address for part ${number}`);
        parts.push(extra[0]);
      }
    }
    parts.sort((a, b) => a.number - b.number);

    let next = 0;
    let uploadedBytes = 0;
    const worker = async (): Promise<void> => {
      while (true) {
        const part = parts[next++];
        if (!part) return;
        await this.sendPart(blob, part, retries, options.signal);
        uploadedBytes += part.size;
        options.onProgress?.({ uploadedBytes: Math.min(uploadedBytes, blob.size), totalBytes: blob.size, partNumber: part.number });
      }
    };
    await Promise.all(Array.from({ length: Math.min(concurrency, parts.length) }, worker));
  }

  private async sendPart(blob: Blob, part: UploadPart, retries: number, signal?: AbortSignal): Promise<void> {
    const body = blob.slice(part.offset, part.offset + part.size);
    let attempt = 0;
    while (true) {
      try {
        const headers = new Headers(part.headers);
        headers.delete("Content-Length");
        const response = await this.request(part.url, { method: part.method || "PUT", headers, body, signal });
        if (response.ok) return;
        const error = new CrateUploadError(`Crate storage rejected part ${part.number}`, { status: response.status });
        if (attempt >= retries || !TRANSIENT_STATUSES.has(response.status)) throw error;
      } catch (error) {
        if (isAbortError(error) || (error instanceof CrateUploadError && (attempt >= retries || (error.status !== undefined && !TRANSIENT_STATUSES.has(error.status))))) throw error;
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
    const timer = setTimeout(resolve, milliseconds);
    signal?.addEventListener("abort", () => { clearTimeout(timer); reject(signal.reason ?? new DOMException("The operation was aborted", "AbortError")); }, { once: true });
  });
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

async function sha256(blob: Blob, signal?: AbortSignal): Promise<string> {
  if (signal?.aborted) throw signal.reason ?? new DOMException("The operation was aborted", "AbortError");
  const digest = await crypto.subtle.digest("SHA-256", await blob.arrayBuffer());
  return btoa(String.fromCharCode(...new Uint8Array(digest)));
}
