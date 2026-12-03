-- 1.6: the address (IP or domain name) people reach a host's published
-- ports at, set by an admin in Host settings. Additive only (see 0005):
-- one new column with a default. Empty = not set.
ALTER TABLE hosts ADD COLUMN address TEXT NOT NULL DEFAULT '';
