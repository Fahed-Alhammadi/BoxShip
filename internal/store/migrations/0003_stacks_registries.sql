-- Milestone 4: stacks (compose files stored in the database, deployed by
-- each host) and saved registry credentials.

CREATE TABLE stacks (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    host_id           TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    name              TEXT NOT NULL,
    compose           TEXT NOT NULL,
    env_sealed        BLOB,                     -- secret.Box, AAD "stack-env:<id>"; NULL = empty
    source_kind       TEXT NOT NULL DEFAULT 'editor'
                      CHECK (source_kind IN ('editor', 'template', 'git', 'adopted')),
    source_ref        TEXT NOT NULL DEFAULT '', -- template title or Git URL, shown only
    created_by        INTEGER REFERENCES users(id) ON DELETE SET NULL,
    updated_by        INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    deployed_at       TEXT,
    deployed_hash     BLOB,                     -- SHA-256 of compose || 0 || env at the last successful deploy
    last_error        TEXT NOT NULL DEFAULT '',
    UNIQUE (host_id, name)
);

CREATE TABLE registries (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL UNIQUE COLLATE NOCASE,
    kind        TEXT NOT NULL CHECK (kind IN ('dockerhub', 'ghcr', 'v2')),
    address     TEXT NOT NULL UNIQUE,           -- normalised; one login per registry
    username    TEXT NOT NULL,
    secret      BLOB NOT NULL,                  -- secret.Box, AAD "registry:<id>|<address>|<username>"
    shared      INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL
);
