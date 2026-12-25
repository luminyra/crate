# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- **Breaking:** `0001_init.sql` changes in place: `files` gains six indexes for the lists of operators, and `purpose_totals`, `upload_days` and the tables of the audit log, `crate_audit` and `crate_audit_heads`, are new. A database made by an earlier version fails cask's checksum check. Use a new one, or stop crate, back the database up and run this, with a console or without one. It reads all of `files` once and counts what is there: the days before the upgrade lack the uploads whose files were deleted since. The indexes take about three times as much space on the disk as before.

  ```sql
  BEGIN;
  CREATE INDEX files_created ON files (app_id, created_at DESC, key DESC);
  CREATE INDEX files_created_uploader ON files (app_id, uploader, created_at DESC, key DESC);
  CREATE INDEX files_created_purpose ON files (app_id, purpose, created_at DESC, key DESC);
  CREATE INDEX files_created_family ON files (app_id, split_part(content_type, '/', 1), created_at DESC, key DESC);
  CREATE INDEX files_created_status ON files (app_id, status, created_at DESC, key DESC) WHERE status <> 'ready';
  CREATE INDEX files_largest ON files (app_id, size DESC, key DESC);
  CREATE TABLE purpose_totals (
  	app_id  TEXT     NOT NULL,
  	purpose TEXT     NOT NULL,
  	slot    SMALLINT NOT NULL,
  	files   BIGINT   NOT NULL,
  	bytes   BIGINT   NOT NULL,
  	PRIMARY KEY (app_id, purpose, slot)
  );

  CREATE TABLE upload_days (
  	app_id          TEXT     NOT NULL,
  	day             DATE     NOT NULL,
  	purpose         TEXT     NOT NULL,
  	slot            SMALLINT NOT NULL,
  	uploads         BIGINT   NOT NULL DEFAULT 0,
  	completed       BIGINT   NOT NULL DEFAULT 0,
  	abandoned       BIGINT   NOT NULL DEFAULT 0,
  	completed_bytes BIGINT   NOT NULL DEFAULT 0,
  	PRIMARY KEY (app_id, day, purpose, slot)
  );
  INSERT INTO purpose_totals (app_id, purpose, slot, files, bytes)
  	SELECT app_id, purpose, ascii(right(key, 1)) % 8 AS slot, count(*), sum(size) FROM files WHERE status = 'ready' GROUP BY app_id, purpose, slot;
  INSERT INTO upload_days (app_id, day, purpose, slot, uploads, completed, abandoned, completed_bytes)
  	SELECT app_id, (created_at AT TIME ZONE 'UTC')::date AS day, purpose, ascii(right(key, 1)) % 8 AS slot, count(*), count(completed_at),
  		count(*) FILTER (WHERE status = 'deleted' AND completed_at IS NULL), COALESCE(sum(size) FILTER (WHERE completed_at IS NOT NULL), 0)
  	FROM files WHERE created_at >= now() - interval '90 days' GROUP BY app_id, day, purpose, slot;
  CREATE TABLE IF NOT EXISTS crate_audit (
  	id uuid PRIMARY KEY,
  	stream text NOT NULL,
  	seq bigint NOT NULL DEFAULT 0,
  	occurred_at timestamptz NOT NULL,
  	recorded_at timestamptz NOT NULL,
  	actor_kind text NOT NULL,
  	actor_id text NOT NULL,
  	on_behalf_of_kind text NOT NULL DEFAULT '',
  	on_behalf_of_id text NOT NULL DEFAULT '',
  	action text NOT NULL,
  	resource_type text NOT NULL,
  	resource_id text NOT NULL DEFAULT '',
  	parent_type text NOT NULL DEFAULT '',
  	parent_id text NOT NULL DEFAULT '',
  	outcome text NOT NULL,
  	reason text NOT NULL DEFAULT '',
  	request_id text NOT NULL DEFAULT '',
  	trace_id text NOT NULL DEFAULT '',
  	client_ip text NOT NULL DEFAULT '',
  	user_agent text NOT NULL DEFAULT '',
  	attrs json NOT NULL DEFAULT '{}',
  	prev_hash text NOT NULL DEFAULT '',
  	hash text NOT NULL DEFAULT ''
  );

  CREATE UNIQUE INDEX IF NOT EXISTS crate_audit_chain ON crate_audit (stream, seq) WHERE seq > 0;

  CREATE INDEX IF NOT EXISTS crate_audit_stream ON crate_audit (stream, occurred_at, id);

  CREATE INDEX IF NOT EXISTS crate_audit_time ON crate_audit (occurred_at, id);

  CREATE INDEX IF NOT EXISTS crate_audit_actor ON crate_audit (actor_id, occurred_at, id);

  CREATE INDEX IF NOT EXISTS crate_audit_resource ON crate_audit (resource_type, resource_id, occurred_at, id);

  CREATE INDEX IF NOT EXISTS crate_audit_request ON crate_audit (request_id) WHERE request_id <> '';

  CREATE INDEX IF NOT EXISTS crate_audit_trace ON crate_audit (trace_id) WHERE trace_id <> '';

  CREATE TABLE IF NOT EXISTS crate_audit_heads (
  	stream text PRIMARY KEY,
  	seq bigint NOT NULL,
  	hash text NOT NULL,
  	purged_seq bigint NOT NULL DEFAULT 0,
  	purged_hash text NOT NULL DEFAULT ''
  );

  CREATE OR REPLACE FUNCTION crate_audit_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
  BEGIN
  	RAISE EXCEPTION 'wake: % is append-only', TG_TABLE_NAME;
  END
  $$;

  CREATE OR REPLACE TRIGGER crate_audit_append_only BEFORE UPDATE ON crate_audit
  	FOR EACH ROW EXECUTE FUNCTION crate_audit_append_only();
  UPDATE cask_migrations SET checksum = '090dd34cdfbc89d45a36e73763e3b72caaf8004fe955ed0f0e0706cecafb684d' WHERE version = 1;
  COMMIT;
  ```
- **Breaking:** crate reads ward's events on the subjects of a ward that puts the app in them, `ward.events.*.user.deleted` and `ward.events.*.machine.deleted`, through two new durable consumers. To miss none of its events: replace ward first; wait until ward has sent all it had staged before (`SELECT count(*) FROM event_outbox WHERE sent IS NULL AND dead IS NULL` in ward's database was 0 once since the new ward started); let the old crate handle what waits on its old durables; and replace crate then, within the time that ward's stream keeps events, 7 days by default. The new durables begin at the start of the stream. Delete the old ones, whose filters lack the app, afterwards.
- An app ID may have a dot with events on: the app is one token of the subject, with such a byte as `%XX`.

### Added

- `crate user delete APP [ID...] [-yes]` finds the users and machines whom ward deleted without crate hearing of it, and with `-yes` deletes what crate keeps of them, as the event would have. It asks ward with the new `ward.secret_keys`.
- `crate.admin.v1.AdminService`, the API of a web console for the people who operate crate, under `/v1/admin/`, served only when `console.app` names the ward app that they sign in to: an overview of files and uploads, an app's files in every state, a file and its variants, what a user holds, how the apps are configured, and the audit log. `console.viewer_roles`, `crate.viewer` unless set, may read; `console.admin_roles`, `crate.admin`, may also open and delete files, each of which is recorded. `console.cors_origins` are the origins of the console, and `console.audit_retention` is how long the audit log is kept.
- `web/`, the web console of that API, in English and Chinese: what each app and purpose stores and the uploads of the last 30 days, an app's files with filters, everything about one, opening, downloading and deleting it with a warning and a reason, how the apps are configured, in words, and the audit log. It is a static site with an nginx image of its own, whose `CRATE_FILES` names the origins that images are shown from, and [bridge](https://github.com/luminyra/bridge) can embed it.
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
