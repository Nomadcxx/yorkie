package store

import (
	"context"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
)

func (db *DB) SaveSourceStatus(ctx context.Context, source string, status catalog.SourceStatus) error {
	_, err := db.db.ExecContext(ctx, `INSERT INTO source_status(source,checked_at,error) VALUES(?,?,?)
		ON CONFLICT(source) DO UPDATE SET checked_at=excluded.checked_at,error=excluded.error
		WHERE excluded.checked_at >= source_status.checked_at`, source, status.CheckedAt.UnixMilli(), status.Error)
	return err
}

func (db *DB) SourceStatuses(ctx context.Context) (map[string]catalog.SourceStatus, error) {
	rows, err := db.db.QueryContext(ctx, "SELECT source,checked_at,error FROM source_status")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]catalog.SourceStatus{}
	for rows.Next() {
		var name, status string
		var checked int64
		if err := rows.Scan(&name, &checked, &status); err != nil {
			return nil, err
		}
		out[name] = catalog.SourceStatus{Error: status, CheckedAt: time.UnixMilli(checked).UTC()}
	}
	return out, rows.Err()
}
