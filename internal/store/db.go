package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

//go:embed migrations/001_initial.sql
var initialSchema string

//go:embed migrations/002_status.sql
var statusSchema string

//go:embed migrations/003_listings.sql
var listingsSchema string

//go:embed migrations/004_abooklink_api.sql
var abooklinkAPISchema string

type DB struct {
	db   *sql.DB
	path string
}

func Open(ctx context.Context, path string) (*DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := protectDatabase(path); err != nil {
		return nil, err
	}
	// SQLite reads a Windows path in a URI as /C:/Users/..., with forward
	// slashes and a slash before the drive letter.
	uriPath := filepath.ToSlash(path)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	dsn := url.URL{
		Scheme: "file",
		Path:   uriPath,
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

// ponytail: serialize the initial file creation in this process. Use a
// per-path lock if concurrent opens of multiple profiles become contended.
// Close the new file before SQLite can lock it in
// another goroutine. Opening and closing an existing database through a
// separate descriptor could reset SQLite's process-associated POSIX locks.
var databaseCreation sync.Mutex

func protectDatabase(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !ownedByUser(info) || info.Mode().Perm()&dirExposed != 0 {
		return fmt.Errorf("%s must be owned and writable only by the current user", dir)
	}
	databaseCreation.Lock()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		err = f.Close()
	} else if errors.Is(err, os.ErrExist) {
		err = nil
	}
	databaseCreation.Unlock()
	if err != nil {
		return err
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := protectDatabaseFile(path + suffix); err != nil && (suffix == "" || !errors.Is(err, os.ErrNotExist)) {
			return fmt.Errorf("protect Yorkie database file %s: %w", path+suffix, err)
		}
	}
	return nil
}

func protectDatabaseFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !ownedByUser(info) {
		return errors.New("expected a regular file owned by the current user")
	}
	if info.Mode().Perm()&fileExposed != 0 {
		return os.Chmod(path, 0600)
	}
	return nil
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
	migrations := []string{initialSchema, statusSchema, listingsSchema, abooklinkAPISchema}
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
