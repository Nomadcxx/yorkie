package store

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

//go:embed migrations/001_initial.sql
var initialSchema string

//go:embed migrations/002_status.sql
var statusSchema string

//go:embed migrations/003_listings.sql
var listingsSchema string

type DB struct {
	db   *sql.DB
	path string
}

func Open(ctx context.Context, path string) (*DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	dsn := url.URL{
		Scheme: "file",
		Path:   path,
		RawQuery: url.Values{
			"_pragma": {"busy_timeout(5000)", "foreign_keys(1)", "journal_mode(WAL)"},
			"_txlock": {"immediate"},
		}.Encode(),
	}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize Yorkie database: %w", err)
	}
	return &DB{db: db, path: path}, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	migrations := []string{initialSchema, statusSchema, listingsSchema}
	if version < 0 || version > len(migrations) {
		return fmt.Errorf("unsupported database schema version %d", version)
	}
	for index, schema := range migrations[version:] {
		if _, err := tx.ExecContext(ctx, schema); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version+index+1)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) Close() error { return db.db.Close() }
