-- One-time upgrade from crate v0.1.0. Stop all replicas and back up first.
-- Run with psql -X -v old_bucket=... on the service schema. Only the old
-- configuration knows which bucket holds these files.
\set ON_ERROR_STOP on
\if :{?old_bucket}
\else
    \set old_bucket ''
\endif
BEGIN;
SELECT current_schema() AS crate_schema \gset
SET LOCAL search_path TO :"crate_schema";
SET LOCAL crate.old_bucket = :'old_bucket';
LOCK TABLE cask_migrations IN EXCLUSIVE MODE;
DO $check$
BEGIN
    IF (SELECT count(*) FROM cask_migrations) <> 1 OR NOT EXISTS (
        SELECT FROM cask_migrations
        WHERE version = 1 AND name = '0001_init.sql' AND finished_at IS NOT NULL
          AND checksum = '5bae8b7f04c2e336b66eb421c00af34cc4ac7caa16f00173aa588d5aa51c6c35'
    ) THEN
        RAISE EXCEPTION 'expected the completed crate v0.1.0 schema';
    END IF;
    IF current_setting('crate.old_bucket') COLLATE "C" !~ '^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$' THEN
        RAISE EXCEPTION 'pass the original storage.bucket with psql -v old_bucket=...';
    END IF;
END
$check$;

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

-- Assign the old bucket to existing files only. New uploads name their bucket.
ALTER TABLE files ADD COLUMN bucket TEXT NOT NULL DEFAULT :'old_bucket';
ALTER TABLE files ALTER COLUMN bucket DROP DEFAULT;
CREATE INDEX files_bucket ON files (bucket);

-- The operators' lists, of files in every state: the last created first, of
-- an app or by one filter each, and the largest first.
CREATE INDEX files_created ON files (app_id, created_at DESC, key DESC);
CREATE INDEX files_created_uploader ON files (app_id, uploader, created_at DESC, key DESC);
CREATE INDEX files_created_purpose ON files (app_id, purpose, created_at DESC, key DESC);
CREATE INDEX files_created_family ON files (app_id, split_part(content_type, '/', 1), created_at DESC, key DESC);
CREATE INDEX files_created_status ON files (app_id, status, created_at DESC, key DESC) WHERE status <> 'ready';
CREATE INDEX files_largest ON files (app_id, size DESC, key DESC);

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

-- Keep the slot used by Store.Count so a later deletion debits the same row.
INSERT INTO purpose_totals (app_id, purpose, slot, files, bytes)
SELECT app_id, purpose, ascii(right(key, 1)) % 8, count(*), sum(size)
FROM files
WHERE status = 'ready'
GROUP BY 1, 2, 3;

-- A completed upload stays on its original UTC day even after deletion.
-- Files already cleaned up left no row from which to recover these counts.
INSERT INTO upload_days (app_id, day, purpose, slot, uploads, completed, abandoned, completed_bytes)
SELECT app_id, (created_at AT TIME ZONE 'UTC')::date, purpose, ascii(right(key, 1)) % 8,
       count(*), count(completed_at),
       count(*) FILTER (WHERE status = 'deleted' AND completed_at IS NULL),
       coalesce(sum(size) FILTER (WHERE completed_at IS NOT NULL), 0)
FROM files
GROUP BY 1, 2, 3, 4;

-- wake: the audit log of what operators did.
CREATE TABLE crate_audit (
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

CREATE UNIQUE INDEX crate_audit_chain ON crate_audit (stream, seq) WHERE seq > 0;

CREATE INDEX crate_audit_stream ON crate_audit (stream, occurred_at, id);

CREATE INDEX crate_audit_time ON crate_audit (occurred_at, id);

CREATE INDEX crate_audit_actor ON crate_audit (actor_id, occurred_at, id);

CREATE INDEX crate_audit_resource ON crate_audit (resource_type, resource_id, occurred_at, id);

CREATE INDEX crate_audit_request ON crate_audit (request_id) WHERE request_id <> '';

CREATE INDEX crate_audit_trace ON crate_audit (trace_id) WHERE trace_id <> '';

CREATE TABLE crate_audit_heads (
	stream text PRIMARY KEY,
	seq bigint NOT NULL,
	hash text NOT NULL,
	purged_seq bigint NOT NULL DEFAULT 0,
	purged_hash text NOT NULL DEFAULT ''
);

CREATE FUNCTION crate_audit_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'wake: % is append-only', TG_TABLE_NAME;
END
$$;

CREATE TRIGGER crate_audit_append_only BEFORE UPDATE ON crate_audit
	FOR EACH ROW EXECUTE FUNCTION crate_audit_append_only();

-- Only record the new baseline if every statement above succeeded.
UPDATE cask_migrations
SET checksum = '7db93f8c23a588dcff2ee3b6e2c2d5f39a086122e384a34b0ef3a82e7e404c6c'
WHERE version = 1;
COMMIT;
