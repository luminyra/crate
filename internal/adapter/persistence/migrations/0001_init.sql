-- crate's schema. Until 1.0 this file changes in place.

-- The apps of ward that crate serves. What ward calls an app is asked of ward,
-- not kept here. settings is a JSON object of the app's purposes and limits.
-- private lists the purposes whose files are for the backend alone, apart from
-- settings, so that it is known also when those cannot be read.
-- ward_key is one of the app's secret keys at ward, sealed with the key of
-- crate's [secrets] and bound to the app, and ward_key_hint its end. revision is
-- that of settings_revision when the row was changed last, here and below.
CREATE TABLE apps (
	app_id        TEXT        PRIMARY KEY,
	enabled       BOOLEAN     NOT NULL,
	settings      JSONB       NOT NULL,
	private       JSONB       NOT NULL,
	ward_key      TEXT        NOT NULL DEFAULT '',
	ward_key_hint TEXT        NOT NULL DEFAULT '',
	revision      BIGINT      NOT NULL,
	created_at    TIMESTAMPTZ NOT NULL,
	updated_at    TIMESTAMPTZ NOT NULL
);

-- The crate_sk_ keys of the apps' backends, of which only the SHA-256 is kept,
-- in hex, and the end, to tell them apart.
CREATE TABLE app_keys (
	id         TEXT        PRIMARY KEY,
	app_id     TEXT        NOT NULL REFERENCES apps (app_id) ON DELETE CASCADE,
	name       TEXT        NOT NULL,
	digest     TEXT        NOT NULL UNIQUE,
	hint       TEXT        NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	created_by TEXT        NOT NULL DEFAULT ''
);

CREATE INDEX app_keys_app ON app_keys (app_id, created_at, id);

-- Where the events of an app go. settings is a JSON object of the names and
-- values that are no secret. secrets is one of those that are, sealed with the
-- key of crate's [secrets] and bound to the app, the revision and settings, so
-- that it opens in no other row and beside no other settings. hints says of each
-- by name what may be shown of it, such as its end.
CREATE TABLE app_webhooks (
	app_id     TEXT        PRIMARY KEY REFERENCES apps (app_id) ON DELETE CASCADE,
	enabled    BOOLEAN     NOT NULL,
	settings   JSONB       NOT NULL,
	secrets    TEXT        NOT NULL DEFAULT '',
	hints      JSONB       NOT NULL DEFAULT '{}',
	revision   BIGINT      NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);

-- One row, which every change of the three tables above counts up, so that the
-- replicas see that there is one. Its lock lets one change at a time happen.
CREATE TABLE settings_revision (
	id       BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
	revision BIGINT  NOT NULL
);

INSERT INTO settings_revision (revision) VALUES (1);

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
	-- The bucket that holds it, whatever its purpose uses since.
	bucket       TEXT        NOT NULL,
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

-- Which buckets have files, for the start to compare with the configuration.
CREATE INDEX files_bucket ON files (bucket);
CREATE INDEX files_due ON files (due_at) WHERE due_at IS NOT NULL;
-- The files of an uploader who is deleted, pending ones included.
CREATE INDEX files_uploader ON files (app_id, uploader) WHERE status <> 'deleted';
-- The lists, the last completed first.
CREATE INDEX files_listed ON files (app_id, completed_at DESC, key DESC) WHERE status = 'ready';
CREATE INDEX files_listed_uploader ON files (app_id, uploader, completed_at DESC, key DESC) WHERE status = 'ready';
-- The operators' lists, of files in every state: the last created first, of
-- an app or by one filter each, and the largest first.
CREATE INDEX files_created ON files (app_id, created_at DESC, key DESC);
CREATE INDEX files_created_uploader ON files (app_id, uploader, created_at DESC, key DESC);
CREATE INDEX files_created_purpose ON files (app_id, purpose, created_at DESC, key DESC);
CREATE INDEX files_created_family ON files (app_id, split_part(content_type, '/', 1), created_at DESC, key DESC);
CREATE INDEX files_created_status ON files (app_id, status, created_at DESC, key DESC) WHERE status <> 'ready';
CREATE INDEX files_largest ON files (app_id, size DESC, key DESC);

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

-- What the completed files of each purpose hold, and what became of the uploads
-- of each day, in UTC, that they were allowed on. They are counted with each
-- change, in its transaction, so that nobody has to scan the files. Everybody
-- who uploads for a purpose changes the same counters, so each is kept in 8
-- slots, of which the last character of the file's key picks one, and is
-- their sum.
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
	-- Deleted before they were completed.
	abandoned       BIGINT   NOT NULL DEFAULT 0,
	completed_bytes BIGINT   NOT NULL DEFAULT 0,
	PRIMARY KEY (app_id, day, purpose, slot)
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

-- wake: the audit log of what operators did.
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
