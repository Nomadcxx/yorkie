package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
)

var (
	ErrAlreadyReserved      = errors.New("download already reserved")
	ErrSubmissionInProgress = errors.New("submission in progress")
)

// LockSubmissions takes a shared lock for submitting or an exclusive lock
// for manual release. Closing the returned file releases the lock.
func (db *DB) LockSubmissions(exclusive bool) (*os.File, error) {
	file, err := os.OpenFile(db.path+".submissions.lock", os.O_CREATE|os.O_RDWR|noFollow, 0600)
	if err != nil {
		return nil, err
	}
	// ponytail: one lock per database, so manual release waits for every
	// submission in that profile. Scope locks to entry IDs if this gets in the way.
	if err := lockFile(file, exclusive); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

type Submission struct {
	Backend, Category, ExpectedRemoteID, RemoteID, Scope string
	ReservedAt                                           time.Time
	SubmittedAt                                          *time.Time
}

func (db *DB) Reserve(ctx context.Context, id catalog.Identity, backend, category, expectedRemoteID, scope string, now time.Time) error {
	res, err := db.db.ExecContext(ctx, `
		INSERT INTO downloads(source, source_id, backend, category, expected_remote_id, reserved_at, backend_scope)
		VALUES(?,?,?,?,NULLIF(?,''),?,?) ON CONFLICT(source, source_id) DO NOTHING
	`, id.Source, id.SourceID, backend, category, expectedRemoteID, now.Unix(), scope)
	err = requireRow(res, err)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAlreadyReserved
	}
	return err
}

// Release removes a reservation after a definitive failure before acceptance.
func (db *DB) Release(ctx context.Context, id catalog.Identity) error {
	res, err := db.db.ExecContext(ctx, "DELETE FROM downloads WHERE source = ? AND source_id = ? AND remote_id IS NULL", id.Source, id.SourceID)
	return requireRow(res, err)
}

// Forget removes an acknowledged submission so the entry can be sent again.
// It names the job it replaces, so a newer send is never dropped.
func (db *DB) Forget(ctx context.Context, id catalog.Identity, remoteID string) error {
	res, err := db.db.ExecContext(ctx, "DELETE FROM downloads WHERE source = ? AND source_id = ? AND remote_id = ?", id.Source, id.SourceID, remoteID)
	return requireRow(res, err)
}

func (db *DB) Acknowledge(ctx context.Context, id catalog.Identity, remoteID string, now time.Time) error {
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
		UPDATE downloads SET remote_id = ?, submitted_at = ?
		WHERE source = ? AND source_id = ? AND remote_id IS NULL
			AND (expected_remote_id IS NULL OR expected_remote_id = ?)
	`, remoteID, now.Unix(), id.Source, id.SourceID, remoteID)
	if err := requireRow(res, err); err != nil {
		return err
	}
	res, err = tx.ExecContext(ctx, `
		UPDATE entries SET downloaded_at = ?
		WHERE source = ? AND source_id = ?
	`, now.Unix(), id.Source, id.SourceID)
	if err := requireRow(res, err); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) Submission(ctx context.Context, id catalog.Identity) (Submission, error) {
	var s Submission
	var reserved int64
	var submitted sql.NullInt64
	err := db.db.QueryRowContext(ctx, `
		SELECT backend, category, COALESCE(expected_remote_id,''), COALESCE(remote_id,''),
			reserved_at, submitted_at, backend_scope FROM downloads
		WHERE source = ? AND source_id = ?
	`, id.Source, id.SourceID).Scan(&s.Backend, &s.Category, &s.ExpectedRemoteID, &s.RemoteID, &reserved, &submitted, &s.Scope)
	if err != nil {
		return Submission{}, err
	}
	s.ReservedAt = time.Unix(reserved, 0).UTC()
	s.SubmittedAt = utc(submitted)
	return s, nil
}

type PendingDownload struct {
	catalog.Identity
	Backend    string    `json:"backend"`
	ReservedAt time.Time `json:"reserved_at"`
}

func (db *DB) PendingDownloads(ctx context.Context) ([]PendingDownload, error) {
	rows, err := db.db.QueryContext(ctx, "SELECT source, source_id, backend, reserved_at FROM downloads WHERE remote_id IS NULL ORDER BY reserved_at")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pending := []PendingDownload{}
	for rows.Next() {
		var row PendingDownload
		var reserved int64
		if err := rows.Scan(&row.Source, &row.SourceID, &row.Backend, &reserved); err != nil {
			return nil, err
		}
		row.ReservedAt = time.Unix(reserved, 0).UTC()
		pending = append(pending, row)
	}
	return pending, rows.Err()
}
