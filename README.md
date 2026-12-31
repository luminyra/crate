<img align="right" src="https://images.luminyra.dev/luminyra/github/crate/logo-v5.webp" alt="An open wooden shipping crate holds a teal cloth bundle tied with coral cord." width="96" height="96">

# crate

crate is the file service of the Luminyra platform. An app's users and backends upload files straight to S3-compatible storage and download them from there, at addresses that crate signs, so no file ever passes through crate or your services. crate decides who may upload what, keeps what is known of each file, tells your backends of files that arrive and go, and cleans up after everything that was abandoned, deleted or has expired. It is named after the crate that goods are packed in.

- **Direct.** Clients send files to the storage and fetch them from it: Amazon S3, Cloudflare R2, SeaweedFS, RustFS, MinIO or any other that speaks S3, through [silo](https://github.com/luminyra/silo). The address of an upload fixes the size, the type and, if given, the checksum, which the storage enforces.
- **Purposes.** An app names what it takes files for, such as `avatar` or `document`: which types, how large, from whom, for how long, and who may read them. Files that can run script in a browser, such as SVG and HTML, are never taken.
- **One flow for every size.** A small file goes with one request and a large one, up to 5 TiB, in parts. Clients do the same for both.
- **Variants of pictures.** With an [imgproxy](https://imgproxy.net), a purpose names smaller versions of its images, and clients ask for them by name. They cannot choose a transformation of their own.
- **Apps kept apart.** Everything belongs to one [ward](https://github.com/luminyra/ward) app: files, limits, keys and events. Apps that share a pool of users never see each other's files.
- **Limits and usage.** Each user has a daily number of uploads and bytes, counted right when many arrive at once. Backends read how much a user, or the whole app, holds.
- **Clean.** Uploads that were never completed go, with their parts, and so do files past their retention, those of users whom ward deleted, unless the purpose keeps them, and everything of an app that ward deleted.
- **Events.** `file.completed` and `file.deleted`, with the reason, go to NATS JetStream and, if the app asks, to its webhook. They are staged in the transaction of the change, so none is lost.
- **A console for operators.** In [Deck](https://github.com/luminyra/deck), operators sign in at ward to see what each app stores, find a file, open it and delete it, and set up the apps, with an audit log.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/crate/cover-v2.webp" alt="Colored brushstrokes surround a wooden shipping crate holding a teal bundle on a low platform." width="640"></p>

**Client SDKs** · [TypeScript](sdk/typescript) · [Swift](sdk/swift) · [Kotlin](sdk/kotlin) · [Browser upload helper](sdk/typescript/web)

Use these clients for multipart uploads, downloads and file management. Keep application secrets on the backend with the [Go SDK](sdk/go).

## Contents

- [Status](#status) · [Quick start](#quick-start) · [Uploading](#uploading) · [Downloading](#downloading) · [Who may download](#who-may-download) · [Purposes](#purposes) · [Variants](#variants)
- [Deleting and cleaning up](#deleting-and-cleaning-up) · [Events](#events) · [The console](#the-console) · [Apps](#apps) · [Secrets](#secrets) · [Behind quay, with ward](#behind-quay-with-ward) · [The bucket](#the-bucket) · [API](#api) · [Go SDK](#go-sdk) · [Configuration](#configuration) · [Operating crate](#operating-crate) · [Limitations](#limitations) · [Development](#development)

## Status

Released as v0.x. The configuration, the API and the error codes may still change before 1.0.

| Module | What it is |
|---|---|
| `github.com/luminyra/crate` | The service |
| [`github.com/luminyra/crate/api`](api) | The protobuf API and its Go bindings |
| [`github.com/luminyra/crate/event`](event) | The events crate sends, for services that decode them without the SDK or gRPC |
| [`github.com/luminyra/crate/sdk/go`](sdk/go) | The Go client and event receivers for backends, package `crate` |

## Quick start

crate needs PostgreSQL, a bucket, a ward to sign users in, and NATS with JetStream for its events. `make dev` runs crate, PostgreSQL, NATS, [SeaweedFS](https://github.com/seaweedfs/seaweedfs) with a bucket, and imgproxy with Compose. The first time, it writes `deploy/crate.local.toml` from [deploy/crate.toml](deploy/crate.toml) with fresh secrets. Name the ward app that operators sign in to first:

```sh
make dev                         # Writes deploy/crate.local.toml and stops
$EDITOR deploy/crate.local.toml  # console.app
make dev                         # crate on :8080 (HTTP), :9090 (gRPC) and :9100 (metrics, probes, ward's webhook)
```

Add your app of ward, give it a purpose, and make a key for its backend. An operator with the role `crate.settings` does so in [the console](#the-console), or with their access token:

```sh
admin=(-H "Authorization: Bearer $OPERATOR_TOKEN" -H "Content-Type: application/json")
curl -s localhost:8080/v1/admin/apps "${admin[@]}" -d "{\"appId\": \"$APP_ID\"}"
# {"app":{"appId":"…","name":"Shop","limits":{"dailyUploads":"300","dailyBytes":"1073741824"},"enabled":true},"revision":"2",…}
curl -s -X PUT "localhost:8080/v1/admin/apps/$APP_ID" "${admin[@]}" -d '{"revision": "2", "enabled": true,
  "limits": {"dailyUploads": "300", "dailyBytes": "1073741824"},
  "purposes": [{"name": "document", "uploaders": ["users"], "downloads": "DOWNLOADS_BACKEND",
    "types": [{"contentType": "application/pdf", "maxSize": "1073741824"}], "keepDeleted": true}]}'
curl -s "localhost:8080/v1/admin/apps/$APP_ID/keys" "${admin[@]}" -d '{"name": "backend"}'
# {"key":{"keyId":"01a2…","name":"backend","hint":"••••Q7KD",…},"secret":"crate_sk_…"}   the key, shown this once
```

Then upload a file for the app itself, with its key:

```sh
curl -s localhost:8080/v1/backend/files/uploads -H "Authorization: Bearer $CRATE_KEY" -H "Content-Type: application/json" \
  -d "{\"purpose\": \"document\", \"contentType\": \"application/pdf\", \"size\": $(wc -c < report.pdf)}"
# {"file":{"key":"backend/T2K…","status":"FILE_STATUS_PENDING",…},"partCount":1,"parts":[{"number":1,"method":"PUT","url":"http://localhost:8333/…","headers":{…}}]}
curl -T report.pdf -H "Content-Type: application/pdf" "http://localhost:8333/…"
curl -s -X POST localhost:8080/v1/backend/files/backend/T2K…:complete -H "Authorization: Bearer $CRATE_KEY"
curl -s localhost:8080/v1/backend/files/downloads -H "Authorization: Bearer $CRATE_KEY" -H "Content-Type: application/json" -d '{"keys": ["backend/T2K…"]}'
```

<a href="https://images.luminyra.dev/luminyra/github/crate/demo-v2.webp"><img src="https://images.luminyra.dev/luminyra/github/crate/demo-v2.webp" alt="Ada gets a signed PUT URL from crate and uploads directly to S3. Before Ada confirms the upload, the file has no download URL. After she confirms it, Bob in the same app gets a signed GET URL and downloads from S3." width="960"></a>

## Uploading

Three steps, the same for every client and every size:

1. **`CreateUpload`** names the `purpose`, the `contentType` and the exact `size` in bytes, and optionally the file's `name` and its Base64 `sha256`. crate checks them against the purpose and the caller's daily limits, and returns the file's `key` and the addresses of its `parts`.
2. **Send each part.** Make the request that the part describes, `method`, `url` and `headers`, with the `size` bytes from `offset` as its body. Any order will do, also several at once. A file up to `upload.single_up_to`, 64 MiB, has one part, which is the whole file.
3. **`CompleteUpload`** with the key. crate looks at the storage, and the file is there for others from then on. Calling it again changes nothing.

```js
const { file, parts } = await api("POST", "/v1/files/uploads", { purpose: "avatar", contentType: blob.type, size: blob.size });
for (const p of parts) {
  const { "Content-Length": _, ...headers } = p.headers ?? {}; // the browser sets it
  const at = Number(p.offset ?? 0);
  await fetch(p.url, { method: p.method, headers, body: blob.slice(at, at + Number(p.size)) });
}
await api("POST", `/v1/files/${file.key}:complete`, {});
```

`CreateUpload` returns the addresses of the first 100 parts. When `partCount` is higher, or an address has expired after `upload.ttl`, 15 minutes, **`GetPartAddresses`** returns more, up to 100 at a time, as long as the upload may be completed: `upload.complete_within`, a day. A part that failed is simply sent again. Clients keep no ETags: crate asks the storage which parts it has, and answers `CRATE_NOT_UPLOADED` while one is missing or of another size.

**Keys** are `<uploader>/<random>`, where the uploader is the ID of the ward user or machine, or `backend` for a file of the app itself. A service that receives a key, such as with a chat message or a profile, can so tell whose file it is without asking crate. The random part has 130 bits. Store the key, never an address.

**Backends** upload for themselves or on behalf of a user or machine, whom they name in `uploader`, for any purpose. They have no daily limits. They may also open an upload and give the addresses to a browser, which sends the parts; the backend or the uploader then completes it.

**Daily limits.** `apps[].limits` bound what each user and machine uploads in a day, which starts at midnight UTC. An upload counts when it is allowed, whether or not it is completed, and deleting a file gives nothing back.

## Downloading

`GetDownloadURLs` takes up to 100 keys and returns, for each file that is there and that the caller may read, its address and when it expires. Keys of other files are left out, without saying why. A file whose [bucket](#the-bucket) is out of reach is in `unavailableKeys`, and holds back no other.

- An address works for at least `download.lifetime`, an hour. A file keeps the same address for `download.window`, another hour, so that browsers and CDNs can cache it.
- The storage answers with the content type that crate recorded. Browsers show images, sounds and videos, and save everything else, under the file's `name` if it has one.
- An address is all it takes to read the file. Do not log addresses.

## Who may download

**crate cannot know who may see a file.** Whether someone is in the chat that a picture was posted to, or works at the company that a contract belongs to, is your app's business. crate offers each purpose one of two rules, `downloads`:

| `downloads` | Who gets the address |
|---|---|
| `"app"` | **Every signed-in user and machine of the app who holds the key.** The key cannot be guessed, so whoever your app shows it to can read the file, and whoever they pass it on to as well. Right for avatars and public posts. |
| `"backend"` | **Only the app's backend**, with its `crate_sk_` key. It checks for itself who asks, and gives them the address. Right for documents, private messages and whatever someone may lose access to. |

The uploader can always read their own files, whatever the rule, and the backend can read every file of its app. Nobody can read a file of another app. An address that was given out works until it expires, also for someone who has lost access meanwhile; shorten `download.lifetime` and `download.window` if that matters.

A change of `downloads` applies to every file of the purpose, also those uploaded before. From `"app"` to `"backend"` it can always change. From `"backend"` to `"app"` it cannot while the purpose has files: whoever holds the key of a private document could read it at once. Make another purpose for files that the app may read. Files of a purpose that the app no longer has are treated as `"backend"`.

## Purposes

An app takes files for its purposes, up to 50, which operators set with [`UpdateApp`](#apps):

| Setting | Meaning |
|---|---|
| `name` | What an upload names. crate knows nothing of what it means. |
| `uploaders` | `users`, `machines` or both; none for neither. The app's backend always may. |
| `downloads` | `DOWNLOADS_APP` or `DOWNLOADS_BACKEND`: see [above](#who-may-download). |
| `types` | The content types taken, with the largest size of each in bytes. |
| `retentionSeconds` | Optional: how long after its completion a file is deleted. `expireTime` of the file says when. |
| `keepDeleted` | Whether the files stay of a user or machine whom ward deleted, as what outlives an employee does. |
| `variants` | Optional: [smaller versions](#variants) of its images. |
| `bucket` | Optional: one of [the buckets](#the-bucket) in place of the default one. |
| `closed` | Takes no more files. |

**A change never takes away a file that is there.** `types`, `uploaders`, `bucket` and `retentionSeconds` are for the files to come: those of before can be downloaded as before, stay in the bucket that they were uploaded to, and expire when they were to. An upload that was allowed is completed as it began. `downloads`, `keepDeleted` and `variants` hold for old files too. A purpose that has files can be neither removed nor renamed, which would hide them from the app, nor [opened to the app](#who-may-download): `CRATE_PURPOSE_IN_USE`, with their names. Close it instead. This holds too when the settings could not be read and are saved anew.

crate refuses types whose files can run script in a browser, or that hold parts of any type: SVG and all other XML, HTML, JavaScript, `multipart/*` and `message/*`. crate does not look into files, so a file may not be what its type says. The storage serves it under the type that was announced, so a browser does not run it either way.

## Variants

With `[imgproxy]`, a purpose may have up to 10 variants of its images. `GetDownloadURLs` with `variants: ["thumb"]` then returns their addresses in `variantUrls`, next to that of the original and working as long. A variant that a file's purpose does not have, or of a file that is no image, is left out; a name that no purpose of the app has is an error.

| Setting | Meaning |
|---|---|
| `resize` | `fill` covers `width` × `height` and cuts off the rest around the center. `fit` keeps the whole image within them, and one of them may be 0. Images are never enlarged. |
| `width`, `height` | In pixels, up to 8192. |
| `format` | `webp`, `avif`, `jpg` or `png`. |
| `quality` | 1 to 100; left out, imgproxy's own. |

Clients cannot choose anything else: each address is signed with imgproxy's key and salt, and names the file, the variant and when it expires. Variants never carry metadata, such as where a photo was taken; the original has whatever its uploader left in it.

Run imgproxy with the same key and salt, access to the buckets, and to nothing else:

```sh
IMGPROXY_KEY=<hex of 32 random bytes>    # imgproxy.key
IMGPROXY_SALT=<hex of 32 random bytes>   # imgproxy.salt
IMGPROXY_USE_S3=true
IMGPROXY_S3_ENDPOINT=http://storage:8333 # as storage.endpoint; none for Amazon S3
IMGPROXY_S3_REGION=us-east-1
IMGPROXY_ALLOWED_SOURCES=s3://files/     # each bucket, with the slash and commas between them
AWS_ACCESS_KEY_ID=… AWS_SECRET_ACCESS_KEY=…   # may read the buckets
```

Its `IMGPROXY_SIGNATURE_SIZE` must stay at 32, the default. imgproxy makes a variant anew for each request, so put a CDN in front of it. Without `[imgproxy]` there are no variants, and a purpose with some is refused.

## Deleting and cleaning up

`DeleteFile` deletes a file, completed or not: users and machines their own, and the backend any of the app. From then on nobody gets an address of it, and within `clean_up.interval`, 30 seconds, it is gone from the storage. Copies in the caches of browsers and CDNs last up to `download.lifetime`.

crate deletes by itself, with the same job:

- uploads not completed within `upload.complete_within`, with the parts that were sent;
- files whose purpose has a `retention`, once it ends;
- the files of users and machines whom ward deleted, except of purposes that `keep` them. Whoever was deleted uploads no more, even while their last token still works.

A file is always deleted in the database first, and removed from the storage after that has committed. A `CompleteUpload` at the same moment either wins, and the file stays, or finds it gone. While an address of its upload might still work, crate remembers the file, and removes it once more at the end. When the storage is away, files wait and are tried again every five minutes. Replicas share the work.

An upload that begins in the second before a purpose is removed may leave a file without one. Such a file is kept when its uploader is deleted, with a warning in the log, since crate cannot know any more whether to keep it.

### Files that something else refers to

crate knows who uploaded a file and what for, but not where its key went: into a post, a chat message or a profile. Before your backend stores a key that a client sent, it should ask crate for the file (`File` in the SDK) and check three things: it is `FILE_STATUS_READY`, its `uploader` is who sent the key, and its `purpose` is the right one. And it should delete a file once nothing refers to it any more; crate deletes files by itself only for the reasons above.

[An example](https://github.com/luminyra/quay/blob/main/examples/chain/cmd/app/posts.go) does so for posts at [murmur](https://github.com/luminyra/murmur): a file may be in several posts, posts change, and events come twice or late. [How it works](https://github.com/luminyra/quay/tree/main/examples/chain#files-in-posts). To rely on this, give users no route to delete a file, or a post may lose one.

## Events

| Type | When | Data |
|---|---|---|
| `file.completed` | An upload was completed | The file |
| `file.deleted` | A completed file was deleted | The file, `deleteTime` and `reason`: `uploader`, `backend`, `operator` (in [the console](#the-console)), `expired` (its retention) or `uploader_deleted` |

Nothing tells of an upload that was never completed. With `events.enabled`, crate publishes them to NATS JetStream on `crate.events.<app>.<type>` in the `CRATE_EVENTS` stream, which it creates. Each message has the headers `Crate-Event-Type`, `Crate-App-Id` and `Crate-Uploader` besides dove's `Dove-Id`, the event's ID, and `Dove-Key`, which keeps the events of a file in order. An app's `webhook` gets them signed as [Standard Webhooks](https://www.standardwebhooks.com), all or those in `webhook.events`, and tried again for `webhooks.lifetime`. An event may arrive twice, with the same ID. The types are in [`github.com/luminyra/crate/event`](event), and the [SDK](sdk/go) receives both ways.

## The console

[Deck](https://github.com/luminyra/deck#deploy) calls `crate.admin.v1.AdminService` under `/v1/admin/` to show storage per app, manage files and settings, and read the audit log. Set `CRATE_SERVER` in Deck to crate's HTTP service root and `CRATE_FILES` to the space-separated origins serving file previews. The API is off until `console.app` names Deck's ward app.

```toml
[console]
app = "01J9ZQ4M3V6B7N8P9R0S1T2U3W"        # the console's ward app, which crate cannot serve
admin_roles = ["crate.admin"]             # the default
settings_roles = ["crate.settings"]       # the default
viewer_roles = ["crate.viewer"]           # the default
cors_origins = ["https://console.example.com"]
```

- **Who may do what.** The browser calls with ward's access token of `console.app`, whose roles crate checks at each call. A viewer sees everything that crate knows of files, their names and keys included, and how the apps are set up, without secrets. Only an admin opens or deletes a file, and only who has a settings role changes [apps](#apps). Neither of the two includes the other: give both to who does both. Neither an app's keys, nor its users' tokens, nor a machine's work here, and an operator's token works nowhere else in crate. An operator sees all of crate's apps.
- **Opening a file** gives addresses of it and its variants that work for five minutes and that no cache keeps. The audit log records who asked for which file before the address is given out.
- **Deleting a file** needs a reason and does what the app's backend can do: the file is gone at once, the storage is cleaned up after it, and the app gets `file.deleted`, with the reason `operator`. What the operator wrote stays in the audit log.
- **The overview** costs the same however many files there are. crate counts what each purpose holds, and the uploads of each day, in the transaction that changes them, console or not. An upload counts for the day, in UTC, that it was allowed on: as completed, as abandoned when it was deleted before, or as pending. The days are kept for 90 days.
- **The list of files** is read from an index by app and one of uploader, purpose, type and state, over any range of time. With several of them, a page looks at 5,000 files at most, so it may be short, or empty, while `nextPageToken` says that there are more. The largest files can be listed for an app, but not for one uploader.
- **The audit log** keeps the operator's ward user ID, what they did, the file's key, uploader, purpose, type and size, but not its name, and the reason, in the same transaction as a deletion, in a table whose rows cannot be updated ([wake](https://github.com/luminyra/wake)), for `console.audit_retention`.

The key of a file whose `downloads` is `"app"` is all that a user of that app needs to read it. A viewer who also has an account in the app could therefore read such a file through `FileService`, unrecorded; give the role accordingly.

## Apps

Which apps of ward crate serves, and how, is in the database. Operators change it in [the console](#the-console), or with `AdminService`, while crate runs, and a change holds for every replica within about a second.

| Of an app | Calls | What it is |
|---|---|---|
| Itself | `CreateApp`, `UpdateApp`, `DeleteApp` | Its ID at ward, and whether it is on. crate asks ward for its name and icon |
| [Purposes](#purposes) and limits | `UpdateApp` | What it takes files for, and what each user and machine may upload in a day, which starts at midnight UTC |
| Keys | `CreateAppKey`, `RevokeAppKey` | Up to 20 `crate_sk_` keys of its backends. crate keeps the SHA-256 of each; the key is in the answer that makes it, and nowhere after |
| Webhook | `SaveWebhook`, `DeleteWebhook` | Where its [events](#events) go. The setting `events`, such as `file.deleted`, or all without it; the secrets `url`, `secret` (`whsec_…`) and `previous_secret`, which signs too while the receiver moves from it |
| Ward key | `SetWardKey` | One of its secret keys at ward, for `crate user delete`. An `rk_` key, which only reads, is enough |

- **Who may change it.** An operator with one of `console.settings_roles`. Every operator may read it, without secrets. Give the role with care: who has it can make a key for an app's backend, and read and delete any file of the app with it, unrecorded.
- **Two at a time.** What was read has a `revision`, which a save gives back. When somebody saved meanwhile, it fails with `CRATE_SETTINGS_CHANGED`: read it again. A revision never comes back, not even when something was deleted and set up anew.
- **Turned off,** an app's backends and users are refused with `CRATE_UNKNOWN_APP`, and its webhook gets nothing, not even later. Its files stay, are cleaned up, and go with those who uploaded them. An address of a file that was given out before works until it expires, as [when someone loses access](#who-may-download). Here, only an app that nobody ever uploaded to can be deleted; [when ward deletes an app](#behind-quay-with-ward), everything of it goes.
- **What cannot be used,** as after a change of the database by hand, holds back nothing else. An app or a webhook goes on as it was, and the answers say so in `problem`. A crate that starts with it has nothing from before: it refuses the app with `CRATE_APP_UNUSABLE` (503), deletes no files of its deleted users until it knows which stay, and keeps the events of a webhook until it can send them. Saving again repairs it.
- **Internal networks are out of reach.** crate posts webhooks only to public addresses, and checks the address that a name resolves to when it connects. For an app on a network of your own, list that network in the configuration file, which operators cannot change: `webhooks.allow_networks = ["10.1.2.0/24"]`.
- **The storage stays in the file.** Its address and credentials are not for operators: with others, no file could be read, and the credentials may open more than crate's buckets. The file lists the buckets, and operators choose among them.
- **The audit log** has each change with the names of what was changed, such as `purposes.avatar`, and no value: `app.create`, `app.update`, `app.ward_key`, `app.delete`, `key.create`, `key.revoke`, `webhook.save` and `webhook.delete`.

## Secrets

The URLs and secrets of webhooks and the apps' ward keys are sealed in the database with a key that is in the configuration:

```toml
[secrets]
key_file = "/run/secrets/crate-key"   # or key = "…": 32 bytes in base64, from crate keygen
```

They can be used and replaced, but not read back: an answer has the end of one, if it is long enough, and the host of a URL. Each is bound to its app, its revision and the settings beside it, so that nobody who can only write to the database has it used elsewhere.

- **Keep a copy** apart from the database's backups. Without the key, crate starts and says which secrets must be entered again.
- **To replace it**, make a new one with `crate keygen`, set it as `key` with another `key_id`, move the old one to `previous = { "1" = "…" }`, and restart every replica. At its start crate seals everything with the new key. A replica that still ran with the old key may have saved something meanwhile, so once all have the new one, restart one more time: when its log says `every stored secret is sealed with the current key`, the old one can go.

## Behind quay, with ward

**In ward**, crate needs no client, and a secret key only for `crate user delete`. It reads ward's public keys, from `<auth.issuer>/.well-known/jwks.json` or `auth.jwks_url`; with `[discovery]`, `disc:///ward-http/.well-known/jwks.json` finds ward in Consul. [Add each ward app](#apps) by its ID. Then let crate hear of deleted users and machines, in one of two ways:

- **NATS.** ward publishes to the `WARD_EVENTS` stream when its `nats.url` is set. Point it at crate's NATS and set `ward.events.enabled = true`. crate's replicas share three durable consumers of `ward.events.*.user.deleted`, `ward.events.*.machine.deleted` and `ward.events.*.app.deleted`. An event whose handling fails is delivered again until it succeeds.
- **Webhook.** Add a webhook to the app in ward for `user.deleted` and `machine.deleted`, at `http://<crate>:9100/hooks/ward` on the internal listener, and list its secret in `ward.webhook.secrets`, or in `ward.webhook.app_secrets` for one app. A change of these secrets takes effect without a restart.

Without either, crate says so in the log at start, and the files of deleted users stay.

**When ward deletes an app**, with `app.deleted`, crate asks ward whether the app is gone, and then deletes everything of it: first the app with its keys, webhook and settings, so that from then on nothing of it is served, and then every file, those of purposes with `keepDeleted` too, which the clean-up removes from the storage. No event tells of them, as the app has no backend left. The audit log has it as `app.delete` by `ward`. The event comes over NATS, and to a webhook of ward's own configuration, whose secret goes in `ward.webhook.secrets`; the app's own webhook at ward cannot hear of it. crate may also have missed the event, as when it was down for longer than ward's stream keeps it, 7 days, or hears of none: every hour, each replica asks ward which of the apps it still has, and one that is missing for 24 checks in a row, about a day, goes in the same way. The first miss is logged as a warning with the app, and a restart starts the count again. While ward does not answer, nothing counts, and when most apps are missing, or the console's own app, nothing is removed and the log has an error each time: ward may then be the wrong one, or run on old data.

**Deletions that crate missed**, as in an outage longer than ward keeps its events or because crate is newer than the deletion, `crate user delete` finds, also while crate runs:

```sh
crate user delete APP -config crate.toml                # says who would go, and what of them
crate user delete APP -yes -config crate.toml           # looks again, and deletes it for good
crate user delete APP ID... [-yes] -config crate.toml   # only these; the flags come after the IDs
```

It asks ward about every user and machine that crate has something of, with the app's [ward key](#apps), and does what the event would have done. It asks ward's HTTP side beside `auth.jwks_url`, when that ends with `/.well-known/jwks.json`, else at `auth.issuer`. bell, till, coffer and mast share [the rules](https://github.com/luminyra/ward/tree/main/sdk#users-deleted-unheard): whoever ward gives no clear answer about is left alone, an ID that ward does not make is skipped, and **do not use `-yes` after ward was restored from a backup** before you compared the lines. It ends with 0 when all was listed or deleted, 1 when somebody was left unsettled, and 2 for a mistake in the arguments or the configuration.

**In quay**, route `FileService` and nothing else. [deploy/quay.toml](deploy/quay.toml) has the whole fragment; these are the routes:

```toml
[[routes]]
name = "crate"
match = { hosts = ["api.example.com"], prefix = "/v1/files" }
cluster = "crate-http"
timeout = "5m"
plugins.auth.providers = ["ward"]

[[routes]]
name = "crate-grpc"
match = { hosts = ["api.example.com"], prefix = "/crate.v1.FileService" }
cluster = "crate-grpc"
stream_timeout = "5m"
plugins.auth.providers = ["ward"]
```

`BackendService` is under `/v1/backend` and `/crate.v1.BackendService`, which neither route matches: keep it inside your network. A route for all of `/v1` would expose it, though it answers nobody without a `crate_sk_` key. `AdminService`, under `/v1/admin`, is reached by operators' browsers: give it a route of its own, on a host or a network for them, that passes the `Authorization` header on.

quay checks ward's token and passes the caller on in `Identity-*` headers that it signs. List quay's `auth.identity` secret in crate's `auth.gateway_secrets`; without it, crate checks the token that quay forwards. Files themselves do not go through quay: clients must reach `storage.endpoint`, or `storage.public_endpoint` when crate reaches the storage at another address than they do, and `imgproxy.url`.

## The bucket

- **Keep it private.** crate's addresses are what lets someone read a file. The file with the key `K` of the app `A` is the object `A/K`.
- **The access key** needs to get, put and delete objects of this bucket alone, and to create, list the parts of and abort multipart uploads. On Amazon S3 these are `s3:GetObject`, `s3:PutObject`, `s3:DeleteObject`, `s3:ListMultipartUploadParts` and `s3:AbortMultipartUpload`, and `s3:ListBucket`, without which a missing object is reported as a refusal.
- **More than one.** `storage.buckets` lists more buckets of the same service and access key, which a [purpose](#purposes) may use in place of `storage.bucket`, such as one with cheaper storage. Each needs what is said here. crate remembers the bucket of each file. Take none off the list that still has files, those that wait to be removed among them: crate does not start then, and says which bucket and how many files. Replicas that run meanwhile keep working for every other file. The same goes for another name in `storage.bucket`.
- **Behind a gateway.** `storage.public_url` is the bucket's address at a gateway that passes clients on to `storage.endpoint`, for storage that only the inside of your network reaches. The addresses are signed for `storage.endpoint`: the gateway sends its `Host`, with the bucket unless `path_style` is on, drops the path of `public_url` and leaves the query and the signed headers alone. With [quay](https://github.com/luminyra/quay), use a public route with `rewrite`. It answers CORS itself. It takes neither `public_endpoint` nor `buckets`.
- **CORS**, for browsers. List every origin of your web apps:

  ```json
  [{"AllowedOrigins": ["https://app.example.com"], "AllowedMethods": ["GET", "PUT"],
    "AllowedHeaders": ["content-type", "x-amz-checksum-sha256"], "MaxAgeSeconds": 3600}]
  ```

- **A lifecycle rule that aborts incomplete multipart uploads**, some days after `upload.complete_within`. crate aborts those that it knows, and this catches the rare one that the storage started while crate was stopped before it could note its name.

On Cloudflare R2, the addresses work on the account's endpoint alone, not on a custom domain of the bucket.

## API

gRPC on `grpc.addr` and HTTP/JSON on `http.addr`, from [api/proto/crate/v1](api/proto/crate/v1) and [api/proto/crate/admin/v1](api/proto/crate/admin/v1):

| `FileService`, for signed-in users and machines | HTTP |
|---|---|
| `CreateUpload` | `POST /v1/files/uploads` |
| `GetPartAddresses` | `POST /v1/files/{key}:partAddresses` |
| `CompleteUpload` | `POST /v1/files/{key}:complete` |
| `GetDownloadURLs` | `POST /v1/files/downloads` |
| `ListFiles`, the caller's own | `GET /v1/files?purpose=&page_size=&page_token=` |
| `DeleteFile` | `DELETE /v1/files/{key}` |

| `BackendService`, with a `crate_sk_` key | HTTP |
|---|---|
| `CreateUpload`, with an `uploader` | `POST /v1/backend/files/uploads` |
| `GetPartAddresses`, `CompleteUpload` | `POST /v1/backend/files/{key}:partAddresses`, `:complete` |
| `GetFile` | `GET /v1/backend/files/{key}` |
| `ListFiles`, of one `uploader` or the app | `GET /v1/backend/files?uploader=&purpose=&page_size=&page_token=` |
| `GetDownloadURLs` | `POST /v1/backend/files/downloads` |
| `DeleteFile` | `DELETE /v1/backend/files/{key}` |
| `GetUsage`, of one `uploader` or the app | `GET /v1/backend/usage?uploader=` |

| `AdminService`, for [operators](#the-console) | HTTP |
|---|---|
| `GetOperator`, who is calling | `GET /v1/admin/operator` |
| `ListApps`, with their purposes and limits | `GET /v1/admin/apps` |
| `GetOverview`, of one app or all | `GET /v1/admin/overview?app_id=` |
| `ListFiles`, in every state, the last created first | `GET /v1/admin/apps/{app_id}/files?uploader=&purpose=&type_family=&state=&since=&until=&order=&page_size=&page_token=` |
| `GetFile` | `GET /v1/admin/apps/{app_id}/files/{key}` |
| `OpenFile`, for admins | `POST /v1/admin/apps/{app_id}/files/{key}:open` |
| `DeleteFile`, for admins | `POST /v1/admin/apps/{app_id}/files/{key}:delete` |
| `GetUser`, what one holds and uploaded today | `GET /v1/admin/apps/{app_id}/users/{user_id}` |
| `CreateApp`; `GetApp`, `UpdateApp`, `DeleteApp`; `SetWardKey` | `POST /v1/admin/apps`; `GET`, `PUT`, `DELETE /v1/admin/apps/{app_id}`; `POST /v1/admin/apps/{app_id}:setWardKey` |
| `ListAppKeys`, `CreateAppKey`; `RevokeAppKey` | `GET`, `POST /v1/admin/apps/{app_id}/keys`; `DELETE …/keys/{key_id}` |
| `GetWebhook`, `SaveWebhook`, `DeleteWebhook` | `GET`, `PUT`, `DELETE /v1/admin/apps/{app_id}/webhook` |
| `ListAuditEvents` | `GET /v1/admin/audit?app_id=&actor_id=&action=&resource_id=&since=&until=&page_size=&page_token=` |

No service takes another's callers. The lists of the first two have the last completed first, up to 200 to a page. Errors carry a `google.rpc.ErrorInfo` with the domain `crate.luminyra.dev` and a reason:

| Reason | gRPC code | Meaning |
|---|---|---|
| `CRATE_INVALID_ARGUMENT` | `INVALID_ARGUMENT` | A field is malformed |
| `CRATE_UNKNOWN_PURPOSE` | `INVALID_ARGUMENT` | The app has no such purpose |
| `CRATE_TYPE_NOT_ALLOWED`, `CRATE_TOO_LARGE` | `INVALID_ARGUMENT` | The purpose does not take the file |
| `CRATE_PURPOSE_FORBIDDEN` | `PERMISSION_DENIED` | The purpose takes no files from the caller |
| `CRATE_PURPOSE_CLOSED` | `FAILED_PRECONDITION` | The purpose takes no more files |
| `CRATE_NOT_YOURS` | `PERMISSION_DENIED` | The file is someone else's |
| `CRATE_DAILY_LIMIT` | `RESOURCE_EXHAUSTED` | The caller's limit of the day is used up |
| `CRATE_NOT_UPLOADED` | `FAILED_PRECONDITION` | The storage does not have the announced file, or all of its parts |
| `CRATE_ALREADY_COMPLETED` | `FAILED_PRECONDITION` | There is nothing more to upload |
| `CRATE_UPLOADER_DELETED` | `FAILED_PRECONDITION` | ward deleted the uploader |
| `CRATE_NOT_FOUND` | `NOT_FOUND` | No such file in the caller's app |
| `CRATE_STORAGE_UNAVAILABLE` | `UNAVAILABLE` | The storage does not answer; try again |
| `CRATE_FORBIDDEN`, `CRATE_UNKNOWN_APP` | `PERMISSION_DENIED` | The credential is for another service, has no role that allows the call, or is for no app of crate's |
| `CRATE_UNKNOWN_APP` | `NOT_FOUND` | An operator named an app that crate does not serve |
| `CRATE_UNAUTHENTICATED` | `UNAUTHENTICATED` | The key is not one of crate's |
| `CRATE_APP_UNUSABLE` | `UNAVAILABLE` | The [settings](#apps) of the app cannot be read |
| `CRATE_SETTINGS_CHANGED` | `ABORTED` | Somebody saved the settings meanwhile |
| `CRATE_APP_EXISTS`, `CRATE_UNKNOWN_KEY`, `CRATE_NO_WEBHOOK` | `ALREADY_EXISTS`, `NOT_FOUND` | crate serves the app already; the app has no such key, or no webhook |
| `CRATE_APP_IN_USE`, `CRATE_PURPOSE_IN_USE` | `FAILED_PRECONDITION` | See [Apps](#apps) and [Purposes](#purposes) |
| `CRATE_INTERNAL_ADDRESS` | `INVALID_ARGUMENT` | The address of a webhook is in a network that is not listed |
| `CRATE_WARD_UNAVAILABLE` | `UNAVAILABLE` | ward did not answer whether it has the app, or whether the key is the app's |

## Go SDK

```go
import crate "github.com/luminyra/crate/sdk/go"

client, err := crate.Dial(crate.ClientConfig{Address: "crate.internal:9090", Key: os.Getenv("CRATE_KEY")})
f, err := client.Upload(ctx, crate.Upload{
	Uploader: userID, Purpose: "document", ContentType: "application/pdf", Name: "Q3 report.pdf",
}, report) // an io.Reader; a large file goes in parts
d, err := client.DownloadURL(ctx, f.GetKey())

handler, err := crate.Webhook{Secrets: []string{secret}, Events: crate.Events{
	FileDeleted: func(ctx context.Context, m event.Message[event.FileDeletedData]) error { … },
}}.Handler()
```

See [sdk](sdk/go).

## Configuration

Every setting is in [deploy/crate.toml](deploy/crate.toml), and can also be set with a `CRATE_` variable, or with the file that a `CRATE_…_FILE` variable names; `crate -h` lists them. With `CRATE_CONSUL_KEY`, the configuration comes from Consul. `crate check -config crate.toml` validates it. The apps are [in the database](#apps).

| Section | What it sets |
|---|---|
| `secrets` | The key that seals [secrets](#secrets) in the database: `key` or `key_file`, `key_id`, `previous` |
| `auth` | ward's `issuer`, `jwks_url`, `jwks`, `leeway`, and quay's `gateway_secrets` |
| `ward` | How crate hears of deleted users and machines: `events` or `webhook` |
| `storage` | [The buckets](#the-bucket): `endpoint`, `public_endpoint` or `public_url`, `region`, `bucket`, `buckets`, `access_key_id`, `secret_access_key`, `path_style`, and the `timeout` of crate's own requests |
| `upload` | `ttl` (`15m`) of an address, `single_up_to` (64 MiB), `part_size` (16 MiB) and `complete_within` (`24h`) |
| `download` | `lifetime` (`1h`) and `window` (`1h`) |
| `imgproxy` | `url`, `key` and `salt`; off without a `url` |
| `console` | The API of [the console](#the-console), off until `app` names its ward app: `admin_roles`, `settings_roles`, `viewer_roles`, `cors_origins` and `audit_retention` (`8760h`; `0s` keeps the audit log for good) |
| `clean_up` | `interval` (`30s`) and `batch` (`100`) |
| `database`, `nats`, `events` | Storage and events, as in [bell](https://github.com/luminyra/bell) |
| `webhooks` | `allow_networks`: the internal networks that webhooks may be in; how long they are tried |
| `http`, `grpc`, `internal`, `log`, `telemetry`, `lifecycle` | Listeners, observability through [obs](https://github.com/luminyra/obs), and shutdown |
| `discovery` | Registers crate's gRPC `address` in Consul as `crate` while it is ready, and finds ward for `auth.jwks_url`, through [disc](https://github.com/luminyra/disc) |
| `identity` | crate's identity among the platform's services ([seal/workload](https://github.com/luminyra/seal/tree/main/workload)): both listeners serve mutual TLS as `spiffe://<trust_domain>/crate`, and crate reads ward's keys with its certificate |

crate reads the configuration again on `SIGHUP`, and when the Consul key changes. The secrets of `ward.webhook` take effect at once; a change of anything else is logged and waits for a restart. A configuration that is not valid is logged and ignored.

### Moving apps out of the file

Up to v0.1.0 the apps were in the configuration file as `[[apps]]`. Keep that file as `old.toml`. Write `crate.toml` with `[secrets]` and without `[[apps]]`, `ward.secret_keys` and `webhooks.allow_private_networks`. The import also creates the tables of an empty database.

**To keep a v0.1.0 database**, upgrade to v0.4.0 first, with the script and [the instructions of that version](https://github.com/luminyra/crate/blob/v0.4.0/README.md#moving-apps-out-of-the-file), then install the current version. crate no longer has the script, and refuses to start on a v0.1.0 database.

Import the apps once, before starting crate. Check the preview against the old apps and the purposes still in use.

```sh
crate import old.toml -config crate.toml        # Says what it would move, and changes nothing
crate import old.toml -yes -config crate.toml   # Moves it, all or nothing
```

The keys of backends go on working. Names stay behind, since crate shows what ward calls an app. If the import fails, fix the configuration and run it again.

There is one kind of key. Whatever a backend may do with files, every backend of the app may do; run separate ward apps if that is too much.

## Operating crate

- **Replicas** share the database and need nothing else in common. The schema is migrated at start.
- **Readiness**, `/readyz` on `internal.addr`, asks PostgreSQL. A storage that is away does not take crate out of service: it still lists and deletes files, and signs addresses.
- **NATS** may be away, also when crate starts: crate connects in the background and stays ready, its events wait in the database, and ward's wait in their stream. The log says `not connected to NATS yet`, `connected to NATS`, `disconnected from NATS` and `reconnected to NATS`, and `messaging.client.connected` (in Prometheus `messaging_client_connected{messaging_system="nats"}`) is 1 or 0: alert on it.
- **Metrics**, `/metrics` on `internal.addr`: `crate.uploads.created` and `crate.files.completed` by app and purpose, `crate.files.stored`, the bytes, `crate.uploads.refused` by app and reason, and `crate.files.deleted` by app, purpose and reason, besides those of the calls, the database, the jobs and the storage. No label holds an ID or a key.
- **A database restored from a backup** may know files that the storage no longer has, whose addresses then answer 404, or lack files that the storage has, which nothing removes. Compare the two by the objects' names if it matters. It also has the files again of the users that ward deleted since, and ward does not tell of them again by itself. Stop crate, restore, delete its consumers of the stream, whose names start with `ward.events.group`, and start it: it then hears every deletion the stream still holds, 7 days of them unless ward keeps them for another time, and hearing of one twice does no harm. `nats consumer ls WARD_EVENTS` and `nats consumer rm WARD_EVENTS <name>` do it. Deletions older than that, and those told by webhook, have to be sent again to `ward.webhook`.

## Limitations

- crate does not look into files: it neither scans for viruses nor checks that an image is one.
- Until the address of an upload expires, at most `upload.ttl`, whoever holds it can replace the file, even a completed one, with another of the same size and type. With a `sha256`, only with the same content.
- A file sent in several parts has no `sha256`: storages do not check one for the whole file, so crate drops it rather than claim it.
- Daily limits bound what is uploaded, not what is held. A backend that wants a quota on storage reads `GetUsage` and does not hand out uploads.
- An address cannot be withdrawn from someone, other than by deleting the file.
- A purpose cannot be renamed: files keep the name they were uploaded with.
- Whoever ward deleted from an app can never upload to it again under the same ID. ward does not reuse IDs.
- Variants are of images alone, not of videos or documents.
- With `[identity]`, crate's listeners ask for a client certificate, which a browser has not: a console then needs a gateway in front of `/v1/admin/`.

## Development

crate needs Go 1.27 and builds against the other Luminyra modules through the workspace's `go.work`, which the Makefile finds by itself.

```sh
make check        # Formatting, module, vet, go fix and caskvet checks; race tests with coverage
make integration  # Integration and end-to-end tests against a disposable PostgreSQL
make lint         # golangci-lint with .golangci.yml
make generate     # Regenerate the API bindings with buf
make run          # Run crate with deploy/crate.local.toml, or CONFIG=<file>
make image        # The crate:dev image, built from the workspace root
```

The use cases in `internal/application/files`, and what operators read in `internal/application/console`, are [writ](https://github.com/luminyra/writ) commands and queries, traced by otelwrit and logged by `writ.Log`. A command that writes runs in one transaction, in which `writsql.CommitTo` hands its domain events to the outbox for NATS and to [hail](https://github.com/luminyra/hail)'s queue for the app's webhook. The storage is only ever asked outside a transaction: `CompleteUpload` looks at it first and then records what it saw, guarded by the file's version.

The integration tests use an S3 server in the test's process, `internal/adapter/storage/s3test`, which checks presigned requests as a real one does. The end-to-end tests run crate in process with ward's tokens, an embedded NATS server and the SDK. To run them against a real storage, name an empty bucket in `CRATE_TEST_S3_ENDPOINT`, `_BUCKET`, `_ACCESS_KEY_ID` and `_SECRET_ACCESS_KEY`, and to include the variants, an imgproxy that reads it in `CRATE_TEST_IMGPROXY_URL`, `_KEY` and `_SALT`.

## License

[MIT](LICENSE)
