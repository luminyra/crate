# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.7.0] - 2026-12-31

Released as `v0.7.0`.

### Dependencies

- Require `silo v0.3.0`.

### Added

- `storage.public_url` is the bucket's address at a gateway, for storage that clients do not reach. The addresses that crate hands out lead there and stay signed for `storage.endpoint`. It takes neither `public_endpoint` nor `buckets`.

## [sdk/typescript 0.1.1, sdk/typescript/web 0.1.1] - 2026-12-31

Released as `sdk/typescript/v0.1.1` and `sdk/typescript/web/v0.1.1`.

### Added

- clients: The TypeScript client is on npm: `npm install @luminyra/crate`. So is `@luminyra/crate-upload`.

## [sdk/kotlin 0.2.0] - 2026-12-31

Released as `sdk/kotlin/v0.2.0`.

### Added

- clients: The Kotlin client is a Kotlin Multiplatform library for the JVM, Android and iOS.

### Changed

- clients: **Breaking** in Kotlin: `httpClient` and `storageClient` are Ktor `HttpClient`s instead of `OkHttpClient`s, network failures are `kotlinx.io.IOException` (still `java.io.IOException` on the JVM and Android), and Android needs API 26.

## [0.6.0] - 2026-12-31

Released as `v0.6.0`.

### Dependencies

- Require `crate/sdk v0.3.0`, `dove v0.7.0`, `ward/sdk v0.15.0`.

### Added

- An app that ward deleted without crate hearing of it goes too, once ward left it out of its answers for a day of hourly checks. Nothing is removed while ward does not answer, or when most apps are missing.

### Changed

- clients: A request takes at most 30 seconds, in Swift 30 seconds without data, plus the wait of a long poll. TypeScript waited without a limit; set `timeoutMs` for another one. Uploads and downloads of file parts keep no limit.

### Fixed

- clients: A response with an enum value newer than the client no longer fails in Swift or loses the value in Kotlin. Swift has `.unknown(String)`, so a `switch` needs a `default`. Kotlin enums are value classes with the same constants, whose `name` is what the server sent: `entries` and `valueOf` are gone, and a `when` needs an `else`.
- clients: Kotlin refuses an enrollment key with a service prefix, such as `berth_enroll_`, as TypeScript and Swift do.

## [sdk 0.3.0] - 2026-12-31

Released as `sdk/v0.3.0`.

### Added

- sdk: `sdk/admin` calls crate's operator API from a trusted backend, with the operator's Ward access token on each call through `AsOperator`.

## [0.5.1] - 2026-12-30

Released as `v0.5.1`.

### Changed

- Use shared Consul configuration and scope console CORS to admin paths.
- Apply operator authentication to admin RPCs with verified Ward users.

## [0.5.0, api 0.2.1, sdk 0.2.1] - 2026-12-29

Released as `v0.5.0`, `api/v0.2.1`, `sdk/v0.2.1`.

### Dependencies

- [`crate`](https://github.com/luminyra/crate/compare/v0.4.0...v0.5.0) updates its Go module dependencies, including `obs/otelcask v0.1.6`, `veto v0.4.1`, `wake v0.4.0`.
- [`api`](https://github.com/luminyra/crate/compare/api/v0.2.0...api/v0.2.1) updates its Go module dependencies, including `trans/rest v0.7.1`.
- [`sdk`](https://github.com/luminyra/crate/compare/sdk/v0.2.0...sdk/v0.2.1) updates its Go module dependencies, including `resil v0.8.1`.

### Removed

- **Breaking:** `scripts/upgrade-v0.1.0.sql`, which converted a v0.1.0 database once. v0.4.0 is the last version with it: to keep a v0.1.0 database, upgrade to v0.4.0 first, by [its instructions](https://github.com/luminyra/crate/blob/v0.4.0/README.md#moving-apps-out-of-the-file), then to this version. `crate import`, the migrations and databases of v0.4.0 are unchanged.

## [0.4.0] - 2026-12-28

Released as `v0.4.0`.

### Added

- The [one-time upgrade](https://github.com/luminyra/crate/blob/v0.4.0/README.md#moving-apps-out-of-the-file) keeps files and upload records from v0.1.0. Verify the original bucket before running it.
- **When ward deletes an app, crate deletes everything of it**: its settings and keys at once, and then every file, those that outlive a deleted uploader too, from the storage as well. It hears of it over NATS with `ward.events`, through a new durable consumer of `ward.events.*.app.deleted`, or by a webhook of ward's configuration, and needs a ward that sends the event. NATS permissions that name crate's consumers need the new one. No configuration or database change is needed; apps deleted before are not found by it.

### Changed

- The standalone `web/` directory has been removed. Use the [crate management pages in Deck](https://github.com/luminyra/deck/tree/main/modules/crate).

## [0.3.0] - 2026-12-27

Released as `v0.3.0`.

### Changed

- Web console: the settings of an app are called App settings, and stand in the order that every console has: its status, what the service does for it, its webhook, the keys for its backends, its key at ward, and deleting it. An app is set up rather than added, as it is made at ward.
- Web console: a file and a purpose open in a dialog over the list, each with an address of its own. The list keeps its filters and its place. What was typed there and not saved is asked about before it is lost.

## [0.2.0] - 2026-12-27

Released as `v0.2.0`.

### Changed

- **Breaking:** this version needs a new database. `0001_init.sql` changes in place, and a database made by v0.1.0 fails cask's checksum check. `crate import` moves the apps of the old configuration file into the new one.
- **Breaking:** the apps are in the database, and operators change them through `AdminService` while crate runs: `[[apps]]` and `ward.secret_keys` are refused in the configuration, and `[secrets]`, with a key from `crate keygen`, is required. Move them with `crate import old.toml -yes -config crate.toml`. crate shows the names and icons that ward has of the apps. `crate key` is gone: `CreateAppKey` makes keys.
- **Breaking:** `webhooks.allow_networks`, a list of networks, takes the place of `webhooks.allow_private_networks`. crate checks the address that it connects to, and calls internal networks only when they are listed.
- `ListApps` and `GetOverview` have the apps by ID, those that are turned off among them.
- **Breaking:** crate reads ward's events on the subjects of a ward that puts the app in them, `ward.events.*.user.deleted` and `ward.events.*.machine.deleted`, through two new durable consumers. To miss none of its events: replace ward first; wait until ward has sent all it had staged before (`SELECT count(*) FROM event_outbox WHERE sent IS NULL AND dead IS NULL` in ward's database was 0 once since the new ward started); let the old crate handle what waits on its old durables; and replace crate then, within the time that ward's stream keeps events, 7 days by default. The new durables begin at the start of the stream. Delete the old ones, whose filters lack the app, afterwards.
- An app ID may have a dot with events on: the app is one token of the subject, with such a byte as `%XX`.

### Added

- `AdminService` adds, changes, turns off and deletes apps: `CreateApp`, `GetApp`, `UpdateApp`, `DeleteApp`, `SetWardKey`, `ListAppKeys`, `CreateAppKey`, `RevokeAppKey`, `GetWebhook`, `SaveWebhook` and `DeleteWebhook`. Changing needs a role of its own, `console.settings_roles`, `crate.settings` by default, which neither includes `crate.admin` nor is part of it; every operator may read. A change holds for every replica within about a second. Secrets are sealed in the database and never shown, and the audit log has the names of what was changed.
- A purpose can be closed, and takes no more files then (`CRATE_PURPOSE_CLOSED`). One that has files can be neither removed nor renamed. Files of before stay readable when the types, sizes, uploaders, retention or bucket of their purpose change.
- `storage.buckets`: more buckets, of which a purpose may use one in place of the default. crate remembers the bucket of each file, and `FileDetail` has it.
- `crate import` and `crate keygen`. The import replaces `${VAR}` in the old file, as crate did.
- A purpose whose files only the backend could give out does not change to `DOWNLOADS_APP` while it has files (`CRATE_PURPOSE_IN_USE`).
- crate does not start while files are in a bucket that the configuration does not list, and names the bucket and the number of files. `GetDownloadURLs` has files that are out of reach in `unavailable_keys`, and the SDK fails with `ErrUnavailable` for one of them.
- `crate user delete APP [ID...] [-yes]` finds the users and machines whom ward deleted without crate hearing of it, and with `-yes` deletes what crate keeps of them, as the event would have. It asks ward with the app's ward key, which `SetWardKey` sets.
- `crate.admin.v1.AdminService`, the API of a web console for the people who operate crate, under `/v1/admin/`, served only when `console.app` names the ward app that they sign in to: an overview of files and uploads, an app's files in every state, a file and its variants, what a user holds, how the apps are configured, and the audit log. `console.viewer_roles`, `crate.viewer` unless set, may read; `console.admin_roles`, `crate.admin`, may also open and delete files, each of which is recorded. `console.cors_origins` are the origins of the console, and `console.audit_retention` is how long the audit log is kept.
- `web/`, the web console of that API, in English and Chinese: what each app and purpose stores and the uploads of the last 30 days, an app's files with filters, everything about one, opening, downloading and deleting it with a warning and a reason, how the apps are set up, in words, and the audit log. It is a static site with an nginx image of its own, whose `CRATE_FILES` names the origins that images are shown from, and [deck](https://github.com/luminyra/deck) can embed it.
- The console adds, changes, turns off and deletes apps, for operators with one of `console.settings_roles`: a page `Settings` for the status of an app, its webhook, its ward key and the keys of its backends, and an editor for each purpose, with the daily limits, on `Purposes and limits`. It asks before a change that cannot be taken back or that deletes files, repairs settings that cannot be read, and puts back purposes that have files. The audit log shows changes of settings too.
- The reason `operator` of `file.deleted`, for a file that an operator deleted. It comes only from the console's API; a receiver that acts on certain reasons may want to know it.
- `Events.AppID` of the SDK: a receiver that serves one app names it, and events of any other are logged and dropped.
- `data.userId` in every event, under the name that all services' events share: whose file it is. It is absent for a file of the app itself.
- The README says what is left to the app when something else refers to a file, such as a post, with an example.

### Fixed

- crate starts while NATS is down, and connects in the background: its events stay in the outbox until they are published. NATS is no longer a condition of `/readyz`, so an outage does not take crate out of discovery; the metric `messaging.client.connected` and the log tell of it.
- After a restart of PostgreSQL the first requests no longer fail with an internal error: crate does not use a pooled connection that the server has closed, with the driver of `cask/postgres`, and begins a transaction again when its connection is lost meanwhile.

### Security

- An error about the configuration no longer quotes a value that is malformed or lacks its quotation marks, which may be a secret, and one about `nats.url` does not quote the address, which may hold a password.
- **Breaking:** `telemetry.otlp_endpoint` must be `host:port` or a gRPC target such as `dns:///collector:4317`; one with `http://`, `https://` or a password is refused at the start, without quoting it. A `nats.url` needs a scheme or a port, as in `nats://nats` or `nats:4222`: a password in its place was looked up as the name of a server, and the log told it.
- `crate check` finds a malformed `nats.url`, such as a host name alone, and so does the start, before it connects to anything. Until now only the attempt to connect did.

## [sdk 0.2.0] - 2026-12-27

Released as `sdk/v0.2.0`.

### Added

- sdk: `Events.AppID`: a receiver that serves one app names it, and events of any other are logged and dropped.

### Changed

- sdk: requires api v0.2.0, event v0.2.0 and dove/envelope v0.2.0.

## [event 0.2.0, api 0.2.0] - 2026-12-27

Released as `event/v0.2.0`, `api/v0.2.0`.

### Added

- event: `userId` in the data, and the reason `ByOperator`.
- api: `crate.admin.v1.AdminService`, for the operators of crate.

### Changed

- event: requires dove/envelope v0.2.0.

## [0.1.0] - 2026-12-24

Released as `v0.1.0`.

### Added

- The file service: uploads straight to S3-compatible storage and downloads from there, at addresses that crate signs, with one request up to `upload.single_up_to` and in parts above it, in the same three steps for clients.
- `FileService` for the users and machines of ward apps, with ward's access tokens or quay's signed identity, and `BackendService` for the apps' backends, with `crate_sk_` keys, over gRPC and HTTP/JSON.
- Purposes: the types and sizes an app takes, from whom, who may download, an optional retention, whether files outlive their uploader, and variants of images through an optional imgproxy.
- Daily limits per user and machine, and usage per uploader and app.
- A clean-up of abandoned uploads with their parts, expired and deleted files, and the files of users and machines that ward deleted, heard of over NATS or by webhook.
- `file.completed` and `file.deleted` events over NATS JetStream and signed webhooks.
- Discovery through Consul, workload identity, telemetry, `crate check` and `crate key`.

## [sdk 0.1.0] - 2026-12-24

Released as `sdk/v0.1.0`.

### Added

- sdk: the module `sdk`, package `crate`.

## [event 0.1.0, api 0.1.0] - 2026-12-24

Released as `event/v0.1.0`, `api/v0.1.0`.

### Added

- api: the package `crate.v1`.
- event: the types, subjects and bodies of the events.
