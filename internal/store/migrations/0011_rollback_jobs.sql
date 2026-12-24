-- The update job that made a rollback record, so "Roll back" on a stack
-- takes back exactly one update. Additive only (see 0005): '' = made
-- before this column existed.
ALTER TABLE update_rollbacks ADD COLUMN job_id TEXT NOT NULL DEFAULT '';
