-- 1.15: security review follow-ups. Additive only (see 0005).
--
-- Sessions get the time they were created, so a session ends after the
-- "sign in again after" setting however often it is used. Sessions that
-- exist already count from when they were last used.
ALTER TABLE sessions ADD COLUMN created_at TEXT NOT NULL DEFAULT '';
UPDATE sessions SET created_at = last_seen_at WHERE created_at = '';

-- User ids are never given out twice: users.id has no AUTOINCREMENT, so
-- SQLite would hand a deleted newest user's id to the next new user. The
-- highest id ever deleted is kept here, and new users are inserted above it.
CREATE TABLE user_id_high (
    one  INTEGER PRIMARY KEY CHECK (one = 1),
    last INTEGER NOT NULL
);

CREATE TRIGGER users_keep_id_high AFTER DELETE ON users
BEGIN
    INSERT INTO user_id_high (one, last) VALUES (1, OLD.id)
    ON CONFLICT (one) DO UPDATE SET last = max(last, excluded.last);
END;
