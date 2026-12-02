-- 1.2: containers and stacks an administrator chose to update automatically.
-- Additive only (see 0005). failed_key remembers the image version whose
-- automatic update failed, so it is not tried again until a newer one appears.

CREATE TABLE update_auto (
    host_id     TEXT    NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    kind        TEXT    NOT NULL CHECK (kind IN ('container','stack')),
    target      TEXT    NOT NULL,            -- container name | stack name
    failed_key  TEXT    NOT NULL DEFAULT '', -- digest(s) of the version that failed
    failed_at   INTEGER,                     -- unix seconds
    created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (host_id, kind, target)
) WITHOUT ROWID;
