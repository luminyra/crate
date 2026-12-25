# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- **Breaking:** crate reads ward's events on the subjects of a ward that puts the app in them, `ward.events.*.user.deleted` and `ward.events.*.machine.deleted`, through two new durable consumers. To miss none of its events: replace ward first; wait until ward has sent all it had staged before (`SELECT count(*) FROM event_outbox WHERE sent IS NULL AND dead IS NULL` in ward's database was 0 once since the new ward started); let the old crate handle what waits on its old durables; and replace crate then, within the time that ward's stream keeps events, 7 days by default. The new durables begin at the start of the stream. Delete the old ones, whose filters lack the app, afterwards.
- An app ID may have a dot with events on: the app is one token of the subject, with such a byte as `%XX`.

### Added

- `Events.AppID` of the SDK: a receiver that serves one app names it, and events of any other are logged and dropped.
- `data.userId` in every event, under the name that all services' events share: whose file it is. It is absent for a file of the app itself.
- The README says what is left to the app when something else refers to a file, such as a post, with an example.

### Fixed

- After a restart of PostgreSQL the first requests no longer fail with an internal error: crate does not use a pooled connection that the server has closed, with the driver of `cask/postgres`, and begins a transaction again when its connection is lost meanwhile.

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
