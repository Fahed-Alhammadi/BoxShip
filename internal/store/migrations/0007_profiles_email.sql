-- 1.5: names and an email address on users, and password reset links sent
-- by email. Additive only (see 0005): new columns with defaults, one new
-- table. Only the SHA-256 of a reset token is stored, never the token.

ALTER TABLE users ADD COLUMN first_name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN last_name  TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN email      TEXT NOT NULL DEFAULT '';

CREATE TABLE password_resets (
    token_hash  BLOB    PRIMARY KEY,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at  INTEGER NOT NULL,            -- unix seconds
    created_at  INTEGER NOT NULL             -- unix seconds
) WITHOUT ROWID;

CREATE INDEX password_resets_user ON password_resets(user_id);
