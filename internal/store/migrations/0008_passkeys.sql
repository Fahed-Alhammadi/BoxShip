-- 1.5: passkeys (WebAuthn) as a way to sign in. Additive only (see 0005):
-- one new table and one new nullable column. Only public keys are stored;
-- the private key never leaves the user's authenticator.

-- The user handle authenticators store with a passkey: 32 random bytes,
-- set at the user's first registration and never changed (not the numeric
-- id and not the user name, so it says nothing about the account).
ALTER TABLE users ADD COLUMN passkey_handle BLOB;

CREATE UNIQUE INDEX users_passkey_handle ON users(passkey_handle) WHERE passkey_handle IS NOT NULL;

CREATE TABLE passkeys (
    id              INTEGER PRIMARY KEY,
    user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id   BLOB    NOT NULL UNIQUE,
    public_key      BLOB    NOT NULL,            -- COSE key
    sign_count      INTEGER NOT NULL DEFAULT 0,  -- the authenticator's signature counter
    aaguid          BLOB    NOT NULL,            -- authenticator model, 16 bytes (zeros = not said)
    transports      TEXT    NOT NULL DEFAULT '', -- comma separated: internal, hybrid, usb, …
    backup_eligible INTEGER NOT NULL DEFAULT 0,  -- may be synced between devices
    backup_state    INTEGER NOT NULL DEFAULT 0,  -- is synced now
    name            TEXT    NOT NULL,
    created_at      INTEGER NOT NULL,            -- unix seconds
    last_used_at    INTEGER                      -- unix seconds, NULL = never
);

CREATE INDEX passkeys_user ON passkeys(user_id);
