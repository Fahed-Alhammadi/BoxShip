-- Milestone 6: image update checks, ignored digests, rollbacks and update jobs.
-- From 1.0 on, migrations are additive only within a major version (new
-- tables, new columns with defaults), so a rolled-back server still runs.

CREATE TABLE update_checks (
    host_id        TEXT    NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    image_ref      TEXT    NOT NULL,
    image_id       TEXT    NOT NULL,
    status         TEXT    NOT NULL CHECK (status IN ('current','available','pulled','not-checkable','error','ignored')),
    reason         TEXT    NOT NULL DEFAULT '',
    local_digest   TEXT    NOT NULL DEFAULT '',
    remote_digest  TEXT    NOT NULL DEFAULT '',
    source         TEXT    NOT NULL DEFAULT '',
    checked_at     INTEGER NOT NULL,           -- unix seconds
    last_ok_at     INTEGER,
    PRIMARY KEY (host_id, image_ref, image_id)
) WITHOUT ROWID;

CREATE TABLE update_ignores (
    host_id     TEXT    NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    image_ref   TEXT    NOT NULL,
    digest      TEXT    NOT NULL,
    created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (host_id, image_ref, digest)
) WITHOUT ROWID;

CREATE TABLE update_rollbacks (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    host_id       TEXT    NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    kind          TEXT    NOT NULL CHECK (kind IN ('container','stack','server','agent')),
    target        TEXT    NOT NULL,            -- container name | stack name | "boxship"
    service       TEXT    NOT NULL DEFAULT '', -- stack service
    image_ref     TEXT    NOT NULL,
    old_image_id  TEXT    NOT NULL,
    new_image_id  TEXT    NOT NULL,
    new_digest    TEXT    NOT NULL,
    rollback_tag  TEXT    NOT NULL,
    created_at    INTEGER NOT NULL,
    UNIQUE (host_id, kind, target, service)
);

CREATE TABLE update_jobs (
    id          TEXT    PRIMARY KEY,
    kind        TEXT    NOT NULL,
    host_id     TEXT    REFERENCES hosts(id) ON DELETE CASCADE,  -- NULL for agents-all
    target      TEXT    NOT NULL DEFAULT '',
    status      TEXT    NOT NULL CHECK (status IN ('running','done','failed','rolled-back','handed-over','interrupted')),
    error       TEXT    NOT NULL DEFAULT '',
    detail      TEXT    NOT NULL DEFAULT '{}',  -- JSON {steps, items}, at most 256 KiB
    started_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    started_at  INTEGER NOT NULL,
    ended_at    INTEGER
);
CREATE INDEX update_jobs_host_started ON update_jobs (host_id, started_at);
