ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN totp_secret  BLOB;
ALTER TABLE users ADD COLUMN totp_pending BLOB;
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

CREATE TABLE recovery_codes (
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash BLOB NOT NULL,
    used_at   TEXT,
    PRIMARY KEY (user_id, code_hash)
);

CREATE TABLE teams (
    id         INTEGER PRIMARY KEY AUTOINCREMENT, -- never reuse a deleted team's id
    name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
    created_at TEXT NOT NULL
);

CREATE TABLE team_members (
    team_id INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (team_id, user_id)
);

CREATE TABLE hosts (
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL UNIQUE COLLATE NOCASE,
    kind                  TEXT NOT NULL CHECK (kind IN ('local', 'agent')),
    created_at            TEXT NOT NULL,
    join_token_hash       BLOB UNIQUE,
    join_token_expires_at TEXT,
    agent_public_key      BLOB UNIQUE,
    agent_enrolled_at     TEXT,
    agent_version         TEXT,
    agent_hostname        TEXT,
    first_addr            TEXT,
    last_addr             TEXT,
    last_seen_at          TEXT,
    last_error            TEXT
);

INSERT INTO hosts (id, name, kind, created_at)
    VALUES ('local', 'local', 'local', strftime('%Y-%m-%dT%H:%M:%f', 'now') || '000000Z');

CREATE TABLE host_users (
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (host_id, user_id)
);

CREATE TABLE host_teams (
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    team_id INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    PRIMARY KEY (host_id, team_id)
);

CREATE INDEX team_members_user ON team_members(user_id);
CREATE INDEX host_users_user ON host_users(user_id);
