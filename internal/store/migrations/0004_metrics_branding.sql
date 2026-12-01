-- Milestone 5: metrics history and branding images.

-- One row per host per tick. ts = unix seconds, aligned to the interval by the server's clock.
CREATE TABLE metric_host (
    host_id     TEXT    NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    ts          INTEGER NOT NULL,
    cpu         REAL,                  -- % of all CPUs
    load1       REAL,
    mem_used    INTEGER,
    mem_total   INTEGER,
    swap_used   INTEGER,
    swap_total  INTEGER,
    net_rx      REAL,                  -- bytes/s
    net_tx      REAL,
    disk_used   INTEGER,               -- Docker data root's file system, last helper result
    disk_total  INTEGER,
    running     INTEGER,
    PRIMARY KEY (host_id, ts)
) WITHOUT ROWID;

-- A container series is keyed by name, so history survives recreate and updates.
CREATE TABLE metric_containers (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    host_id       TEXT    NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    name          TEXT    NOT NULL,
    container_id  TEXT    NOT NULL,    -- last seen
    last_seen     INTEGER NOT NULL,    -- unix seconds
    UNIQUE (host_id, name)
);

CREATE TABLE metric_container_samples (
    series_id  INTEGER NOT NULL REFERENCES metric_containers(id) ON DELETE CASCADE,
    ts         INTEGER NOT NULL,
    cpu        REAL,                   -- 100 = one CPU
    mem_used   INTEGER,
    mem_limit  INTEGER,
    net_rx     REAL,
    net_tx     REAL,
    blk_read   REAL,
    blk_write  REAL,
    PRIMARY KEY (series_id, ts)
) WITHOUT ROWID;

CREATE TABLE brand_assets (
    kind        TEXT    PRIMARY KEY CHECK (kind IN ('logo', 'favicon')),
    data        BLOB    NOT NULL,      -- PNG, re-encoded by the server
    sha256      TEXT    NOT NULL,      -- hex; the ?v= cache key
    width       INTEGER NOT NULL,
    height      INTEGER NOT NULL,
    updated_at  TEXT    NOT NULL,
    updated_by  INTEGER REFERENCES users(id) ON DELETE SET NULL
);
