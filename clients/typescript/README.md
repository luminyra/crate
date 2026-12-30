# @luminyra/crate

File metadata, upload sessions, multipart addresses, completion, downloads and deletion.
Browser ES modules with TypeScript declarations and no runtime dependencies.

## Install from source

With Node 22 or later, run `npm ci`, `npm test` and `npm pack` in
`clients/typescript`. In your application install the resulting archive.

```sh
npm install /path/to/luminyra-crate-0.1.0.tgz
```

## Usage

```ts
import { CrateClient } from '@luminyra/crate'

import { CrateUploadClient, parseUploadSession, parseUploadParts, uploadSha256 } from '@luminyra/crate-upload'

const baseUrl = '/crate'
const crate = new CrateClient({ baseUrl, accessToken })
const transfer = new CrateUploadClient({ baseUrl })
const session = parseUploadSession(await crate.createUpload({
  purpose: 'avatar', contentType: blob.type, size: String(blob.size),
  sha256: await uploadSha256(blob, signal),
}, signal))
const key = session.file.key
await transfer.sendSession(blob, session, {
  signal,
  getPartAddresses: async numbers =>
    parseUploadParts((await crate.getPartAddresses({ key, numbers }, signal)).parts ?? []),
})
const file = await crate.completeUpload({ key }, signal)
```

Install the separate [@luminyra/crate-upload](../../sdk/web/README.md)
package for Blob transfer, progress and retries. Pass the whole two-part
`app/file` key to Crate. Signed storage URLs are short-lived secrets. Never
send a bearer token to storage. Complete only after transfer succeeds.
For app-managed sessions use the application's authorization flow instead.

Use the service's HTTPS base URL including any gateway prefix. The sample
paths assume a same-origin gateway. HTTP is allowed only on localhost.
Supply the user's short-lived `accessToken` as a string or a callback
returning the latest token, optionally async. Never ship machine credentials.
You can inject `fetch` for testing.

HTTP failures throw `HttpError` with `status`, `code`, `message`, `details`
and `retryAfter`. Pass an optional `AbortSignal` last to cancel a request.
Fetch and abort errors propagate directly. Writes are never retried automatically.
A request takes at most 30 seconds, plus the wait of a long poll. Set `timeoutMs` for
another limit, or 0 for none but your signal.

## Contracts

The `Crate` type namespace follows ProtoJSON with lowerCamelCase,
decimal strings for 64-bit integers, Base64 bytes, enum names and timestamp
strings. Path fields are required. The server enforces business rules.

Review access and HTTP bindings before changing the shared user method
list in [clients/rpc.json](../rpc.json). Run `npm run generate` after
changing this list or the service's [protobuf contracts](../../api/proto).
The [generator](tool/generate.mjs) is the same file in every service.
Change it in [luminyra/.github](https://github.com/luminyra/.github/blob/main/clients/generate.mjs)
and copy it over. Check in the generated source. `npm test` checks for drift, compiles the
package and its typed consumer, and runs mock transport tests.

## Resume interrupted uploads

```ts
import { uploadResumable } from '@luminyra/crate'
import { CrateUploadClient, uploadSha256 } from '@luminyra/crate-upload'

const uploader = new CrateUploadClient({ baseUrl: '/crate' })
const file = await uploadResumable(crate, {
  sha256: uploadSha256, sendSession: uploader.sendSession.bind(uploader),
}, blob, {
  purpose: 'doc', signal, checkpoint: savedCheckpoint,
  onCheckpoint: saveSnapshot, onProgress: ({ uploadedBytes, totalBytes }) => render(uploadedBytes, totalBytes),
})
clearSnapshot()
```

Use the existing [browser transfer package](../../sdk/web) for signed PUTs and retries. Scope the saved checkpoint to the app, user and draft. Persist snapshots synchronously and clear after completion. They contain the file key, metadata, SHA-256, part layout and completed part numbers only. Re-select the same file after interruption. The adapter verifies the digest and layout, skips finished parts, obtains new addresses for gaps and retries only completion when all parts are present. Progress counts confirmed bytes, including restored parts. Abort leaves the checkpoint intact. Start over if the server has expired the pending file. The supplied SHA-256 helper buffers the Blob. For large files provide a streaming implementation returning the same Base64 digest.
