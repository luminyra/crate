# @luminyra/crate-upload

Browser upload SDK for Crate. The application backend creates an upload session and validates business permissions. This package only transfers the Blob to the short-lived storage addresses, reports progress, retries transient failures, and confirms completion.

```ts
import { CrateUploadClient } from "@luminyra/crate-upload";

const crate = new CrateUploadClient({ baseUrl: "/api" });
const file = await crate.upload(blob, { purpose: "avatar", name: "avatar.png" }, {
  onProgress: ({ uploadedBytes, totalBytes }) => console.log(uploadedBytes / totalBytes),
});
```

A previously created `UploadSession` can be persisted and passed back in `upload` to resume a browser upload. `AbortController` cancels transfer. The SDK never accepts or stores a Crate service key.
