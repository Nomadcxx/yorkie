package store

import (
	"context"
	"time"
)

// SaveQueueSnapshot replaces a downloader's last successful queue for one
// scope. The latest write wins, so a clock stepped backwards cannot freeze it.
func (db *DB) SaveQueueSnapshot(ctx context.Context, scope string, observed time.Time, data []byte) error {
	_, err := db.db.ExecContext(ctx, `INSERT INTO queue_snapshots(scope,observed_at,items_json) VALUES(?,?,?)
		ON CONFLICT(scope) DO UPDATE SET observed_at=excluded.observed_at,items_json=excluded.items_json`, scope, observed.UnixMilli(), data)
	return err
}

// QueueSnapshot returns sql.ErrNoRows when the scope has never been observed.
func (db *DB) QueueSnapshot(ctx context.Context, scope string) (time.Time, []byte, error) {
	var observed int64
	var data []byte
	err := db.db.QueryRowContext(ctx, "SELECT observed_at,items_json FROM queue_snapshots WHERE scope=?", scope).Scan(&observed, &data)
	return time.UnixMilli(observed).UTC(), data, err
}
