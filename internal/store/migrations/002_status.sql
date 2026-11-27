CREATE TABLE source_status (
    source TEXT PRIMARY KEY NOT NULL,
    checked_at INTEGER NOT NULL,
    error TEXT NOT NULL
);
CREATE TABLE queue_snapshots (
    scope TEXT PRIMARY KEY NOT NULL,
    observed_at INTEGER NOT NULL,
    items_json BLOB NOT NULL
);
ALTER TABLE downloads ADD COLUMN backend_scope TEXT NOT NULL DEFAULT '';
