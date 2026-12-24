-- crate's schema. Until 1.0 this file changes in place; the CHANGELOG has the
-- SQL that moves an existing database.

-- What is known of each file. The file itself is in the storage, at
-- <app_id>/<key>. A row goes once its file is deleted and can no longer come
-- back.
CREATE TABLE files (
	app_id       TEXT        NOT NULL,
	key          TEXT        NOT NULL,
	uploader     TEXT        NOT NULL,
	purpose      TEXT        NOT NULL,
	name         TEXT        NOT NULL DEFAULT '',
	content_type TEXT        NOT NULL,
	size         BIGINT      NOT NULL CHECK (size > 0),
	sha256       TEXT        NOT NULL DEFAULT '',
	status       TEXT        NOT NULL CHECK (status IN ('pending', 'ready', 'deleted')),
	-- Of a multipart upload: the size of its parts, and the storage's name of
	-- it once it was started. Zero and empty for a file sent with one request.
	part_size    BIGINT      NOT NULL DEFAULT 0,
	upload_id    TEXT        NOT NULL DEFAULT '',
	created_at   TIMESTAMPTZ NOT NULL,
	upload_until TIMESTAMPTZ NOT NULL,
	completed_at TIMESTAMPTZ NULL,
	expires_at   TIMESTAMPTZ NULL,
	deleted_at   TIMESTAMPTZ NULL,
	-- When the clean-up looks at the file next; it moves this ahead while it
	-- works on one. NULL for a completed file that does not expire.
	due_at       TIMESTAMPTZ NULL,
	-- Guards each change: completing, deleting and cleaning up may race.
	version      BIGINT      NOT NULL,
	PRIMARY KEY (app_id, key)
);

CREATE INDEX files_due ON files (due_at) WHERE due_at IS NOT NULL;
-- The files of an uploader who is deleted, pending ones included.
CREATE INDEX files_uploader ON files (app_id, uploader) WHERE status <> 'deleted';
-- The lists, the last completed first.
CREATE INDEX files_listed ON files (app_id, completed_at DESC, key DESC) WHERE status = 'ready';
CREATE INDEX files_listed_uploader ON files (app_id, uploader, completed_at DESC, key DESC) WHERE status = 'ready';

-- One row for each uploader of an app: what they uploaded on the last day that
-- they did, in UTC, and what their completed files hold. The row is also the
-- lock under which both are counted. A closed uploader was deleted by ward and
-- uploads no more.
CREATE TABLE uploaders (
	app_id      TEXT    NOT NULL,
	uploader    TEXT    NOT NULL,
	day         DATE    NOT NULL,
	day_uploads BIGINT  NOT NULL DEFAULT 0,
	day_bytes   BIGINT  NOT NULL DEFAULT 0,
	files       BIGINT  NOT NULL DEFAULT 0 CHECK (files >= 0),
	bytes       BIGINT  NOT NULL DEFAULT 0 CHECK (bytes >= 0),
	closed      BOOLEAN NOT NULL DEFAULT false,
	PRIMARY KEY (app_id, uploader)
);

-- The following tables belong to libraries and are their Schema() verbatim.

-- dove/outbox: events for NATS JetStream, with events.enabled.
CREATE TABLE IF NOT EXISTS crate_events_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);

CREATE TABLE IF NOT EXISTS crate_events (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);

CREATE INDEX IF NOT EXISTS crate_events_unsent ON crate_events(lane,seq) WHERE sent IS NULL AND dead IS NULL;

CREATE INDEX IF NOT EXISTS crate_events_sent ON crate_events(sent);

CREATE TABLE IF NOT EXISTS crate_events_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);

-- hail: the webhooks of the apps.
CREATE TABLE IF NOT EXISTS crate_webhooks (
	seq        BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	id         TEXT        NOT NULL,
	tenant     TEXT        NOT NULL,
	order_key  TEXT        NULL,
	event_type TEXT        NOT NULL DEFAULT '',
	headers    JSONB       NOT NULL DEFAULT '{}',
	payload    BYTEA       NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	attempts   INTEGER     NOT NULL DEFAULT 0,
	due_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
	last_error TEXT        NULL,
	-- A failed dead-letter write, retried without sending the event again.
	dead_letter_pending BOOLEAN NOT NULL DEFAULT false
);

CREATE INDEX IF NOT EXISTS crate_webhooks_due ON crate_webhooks (tenant, due_at, seq);

CREATE INDEX IF NOT EXISTS crate_webhooks_key ON crate_webhooks (tenant, order_key, seq);

CREATE TABLE IF NOT EXISTS crate_webhooks_leases (
	tenant     TEXT        PRIMARY KEY,
	owner      TEXT        NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL,
	strikes    INTEGER     NOT NULL DEFAULT 0
);
