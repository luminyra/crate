import type { Crate, CrateClient } from './crate.js'

export interface UploadCheckpoint {
  key: string
  purpose: string
  contentType: string
  sha256: string
  size: number
  partCount: number
  partSize: number
  completed: readonly number[]
}

type Part = { number: number; offset: number; size: number; method: string; url: string; headers?: Record<string, string>; expireTime?: string }
type Progress = { uploadedBytes: number; totalBytes: number; partNumber?: number }

/** Structural adapter for @luminyra/crate-upload. */
export interface UploadTransfer {
  sha256(blob: Blob, signal?: AbortSignal): Promise<string>
  sendSession(
    blob: Blob,
    session: { file: { key: string; size: number }; parts: Part[]; partCount: number; partSize: number },
    options: {
      signal?: AbortSignal; retries?: number; concurrency?: number
      getPartAddresses(numbers: number[]): Promise<Part[]>
      onProgress(progress: Progress): void
    },
  ): Promise<void>
}

export interface ResumableOptions {
  purpose: string
  contentType?: string
  name?: string
  signal?: AbortSignal
  concurrency?: number
  retries?: number
  checkpoint?: UploadCheckpoint
  onCheckpoint?(checkpoint: UploadCheckpoint): void
  onProgress?(progress: Progress): void
}

type UploadClient = Pick<CrateClient, 'createUpload' | 'getPartAddresses' | 'completeUpload'>

export async function uploadResumable(
  client: UploadClient, transfer: UploadTransfer, blob: Blob, options: ResumableOptions,
): Promise<Crate.File> {
  const { purpose, contentType = blob.type, name, signal, checkpoint, concurrency, retries } = options
  const size = blob.size
  signal?.throwIfAborted()
  if (!purpose || !contentType || !Number.isSafeInteger(size)) throw new TypeError('Expected upload purpose, content type and safe size')
  const sha256 = await transfer.sha256(blob, signal)
  signal?.throwIfAborted()
  if (!/^[A-Za-z0-9+/]{43}=$/.test(sha256)) throw new TypeError('Expected a Base64 SHA-256 digest')
  if (checkpoint && (checkpoint.sha256 !== sha256 || checkpoint.size !== size || checkpoint.purpose !== purpose ||
      checkpoint.contentType !== contentType || !Array.isArray(checkpoint.completed))) {
    throw new Error('Upload checkpoint does not match this file')
  }
  const created = checkpoint ? undefined : await client.createUpload({ purpose, contentType, size: String(size), sha256, name }, signal)
  signal?.throwIfAborted()
  const key = checkpoint ? checkpoint.key : created?.file?.key
  const partCount = checkpoint ? checkpoint.partCount : created?.partCount
  const partSize = checkpoint ? checkpoint.partSize : Number(created?.partSize ?? 0)
  if (!key || !partCount || !Number.isSafeInteger(partCount) || partCount < 1 || partCount > 10_000 ||
      !Number.isSafeInteger(partSize) || partSize < 0 || (size > 0 ? Math.ceil(size / partSize) !== partCount : partCount !== 1) ||
      (created?.file?.size !== undefined && Number(created.file.size) !== size)) {
    throw new Error('Invalid upload layout')
  }
  const completed = new Set(checkpoint?.completed)
  const length = (n: number) => Math.min(partSize, size - (n - 1) * partSize)
  let uploadedBytes = 0
  for (const n of completed) {
    if (!Number.isInteger(n) || n < 1 || n > partCount) throw new Error('Invalid completed part')
    uploadedBytes += length(n)
  }
  const publish = (partNumber?: number) => {
    options.onCheckpoint?.({ key, purpose, contentType, size, sha256, partCount, partSize, completed: [...completed] })
    options.onProgress?.({ uploadedBytes, totalBytes: size, partNumber })
  }
  publish()
  // Transfer each contiguous gap as a smaller session, translating local part
  // coordinates to the original signed storage ranges and vice versa.
  for (let first = 1; first <= partCount;) {
    signal?.throwIfAborted()
    if (completed.has(first)) { first++; continue }
    let end = first
    while (end <= partCount && !completed.has(end)) end++
    const base = first - 1
    const count = end - first
    const slice = blob.slice(base * partSize, (end - 1) * partSize)
    const translate = (part: Crate.PartAddress, n: number): Part => {
      if (part.number !== n || n < first || n >= end || !part.url || Number(part.offset ?? 0) !== (n - 1) * partSize ||
          Number(part.size ?? 0) !== length(n)) throw new Error('Unexpected signed part range')
      return { number: n - base, offset: (n - first) * partSize, size: length(n), method: part.method || 'PUT',
        url: part.url, headers: part.headers, expireTime: part.expireTime }
    }
    const parts = (created?.parts ?? []).map((part, index) => translate(part, index + 1))
    await transfer.sendSession(slice, { file: { key, size: slice.size }, partCount: count, partSize, parts }, {
      signal, concurrency, retries,
      async getPartAddresses(numbers) {
        signal?.throwIfAborted()
        const original = numbers.map(n => n + base)
        const fresh = await client.getPartAddresses({ key, numbers: original }, signal)
        signal?.throwIfAborted()
        if (fresh.parts?.length !== numbers.length) throw new Error('Missing signed parts')
        return fresh.parts.map((part, index) => translate(part, original[index]))
      },
      onProgress({ partNumber }) {
        signal?.throwIfAborted()
        if (!partNumber || !Number.isInteger(partNumber) || partNumber < 1 || partNumber > count) throw new Error('Invalid part progress')
        const n = base + partNumber
        if (!completed.has(n)) {
          completed.add(n)
          uploadedBytes += length(n)
          publish(n)
        }
      },
    })
    first = end
  }
  signal?.throwIfAborted()
  if (completed.size !== partCount) throw new Error('Incomplete transfer')
  return client.completeUpload({ key }, signal)
}
