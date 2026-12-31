# @luminyra/crate-upload

Browser upload SDK for Crate. The application backend creates an upload session and validates business permissions. This package only transfers the Blob to the short-lived storage addresses, reports progress, retries transient failures, and confirms completion.

```sh
npm install @luminyra/crate-upload
```

```ts
import { CrateUploadClient } from "@luminyra/crate-upload";

const crate = new CrateUploadClient({ baseUrl: "/api" });
const file = await crate.upload(blob, { purpose: "avatar", name: "avatar.png" }, {
  onProgress: ({ uploadedBytes, totalBytes }) => console.log(uploadedBytes / totalBytes),
});
```

Passing a pending session to `upload` reuses its key and retransmits the Blob
from the start. It does not skip previously uploaded parts. Cancel with an
`AbortSignal`. Never put a Crate service key in the browser.

## Application-managed sessions

When the application owns the session, use `sendSession` for storage transfer.
The application authenticates creation, refresh, completion and revocation.
Keep the application session ID separate from the Crate file key.

```ts
import { parseUploadSession, parseUploadParts, uploadSha256 } from "@luminyra/crate-upload";

const result = await app.createUploadSession({
  ...input, size: String(blob.size), checksum: await uploadSha256(blob, signal),
});
const session = parseUploadSession(result);
await crate.sendSession(blob, session, {
  signal,
  onProgress,
  getPartAddresses: async numbers =>
    parseUploadParts(await app.getPartAddresses(result.id, numbers)),
});
await app.finalizeUploadSession(result.id);
```

The parsers accept proto JSON size and offset strings and an omitted zero
offset. `uploadSha256` returns standard Base64. Crate checks this digest for
single-part uploads only. The helper reads the entire Blob into memory.

The callback replaces Crate address requests for missing or expired parts.
It receives up to 100 one-based numbers and must return addresses in request
order. Each transfer can refresh once on expiration or a storage 401/403.
Storage requests use the signed headers without cookies or API credentials.
Only finalize after transfer succeeds. Revoke abandoned sessions via the
application API.
