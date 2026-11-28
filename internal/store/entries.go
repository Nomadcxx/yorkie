package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
)

const entryColumns = `source, source_id, kind, title, author, narrator, description,
	cover_url, source_url, categories_json, format, size_bytes, published_at, updated_at,
	first_seen_at, last_seen_at, seen_at, downloaded_at, details_fetched_at`

const mergedCategories = `(
	SELECT json_group_array(value) FROM (
		SELECT value FROM json_each(entries.categories_json)
		UNION SELECT value FROM json_each(excluded.categories_json)
		ORDER BY value
	)
)`

func (db *DB) UpsertSummary(ctx context.Context, e catalog.Entry, now time.Time) error {
	if e.Categories == nil {
		e.Categories = []catalog.Category{}
	}
	categories, err := json.Marshal(e.Categories)
	if err != nil {
		return err
	}
	_, err = db.db.ExecContext(ctx, `
		INSERT INTO entries(source, source_id, kind, title, author, narrator, cover_url, source_url,
			categories_json, format, size_bytes, published_at, updated_at, first_seen_at, last_seen_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(source, source_id) DO UPDATE SET
			title = CASE WHEN details_fetched_at IS NULL THEN excluded.title ELSE entries.title END,
			author = COALESCE(NULLIF(entries.author,''), excluded.author),
			narrator = COALESCE(NULLIF(entries.narrator,''), excluded.narrator),
			cover_url = COALESCE(NULLIF(entries.cover_url,''), excluded.cover_url),
			source_url = COALESCE(NULLIF(excluded.source_url,''), entries.source_url),
			categories_json = `+mergedCategories+`,
			format = COALESCE(NULLIF(entries.format,''), excluded.format),
			size_bytes = COALESCE(NULLIF(entries.size_bytes,0), excluded.size_bytes),
			published_at = COALESCE(entries.published_at, excluded.published_at),
			updated_at = COALESCE(excluded.updated_at, entries.updated_at),
			last_seen_at = MAX(entries.last_seen_at, excluded.last_seen_at)
	`, e.Source, e.SourceID, e.Kind, e.Title, e.Author, e.Narrator, e.CoverURL, e.SourceURL,
		string(categories), e.Format, e.SizeBytes, unix(e.PublishedAt), unix(e.UpdatedAt), now.Unix(), now.Unix())
	return err
}

// OpenEntry stores fetched details and records the first successful open.
func (db *DB) OpenEntry(ctx context.Context, e catalog.Entry, now time.Time) error {
	res, err := db.db.ExecContext(ctx, `
		UPDATE entries SET
			title = COALESCE(NULLIF(?,''), title), author = COALESCE(NULLIF(?,''), author),
			narrator = COALESCE(NULLIF(?,''), narrator), description = COALESCE(NULLIF(?,''), description),
			cover_url = COALESCE(NULLIF(?,''), cover_url), format = COALESCE(NULLIF(?,''), format),
			size_bytes = COALESCE(NULLIF(?,0), size_bytes), published_at = COALESCE(?, published_at),
			updated_at = COALESCE(?, updated_at), seen_at = COALESCE(seen_at, ?), details_fetched_at = ?
		WHERE source = ? AND source_id = ?
	`, e.Title, e.Author, e.Narrator, e.Description, e.CoverURL, e.Format, e.SizeBytes,
		unix(e.PublishedAt), unix(e.UpdatedAt), now.Unix(), now.Unix(), e.Source, e.SourceID)
	return requireRow(res, err)
}

func (db *DB) Entry(ctx context.Context, id catalog.Identity) (catalog.Entry, error) {
	return scanEntry(db.db.QueryRowContext(ctx, "SELECT "+entryColumns+" FROM entries WHERE source = ? AND source_id = ?", id.Source, id.SourceID))
}

func (db *DB) ListEntries(ctx context.Context, category catalog.Category, query string) ([]catalog.Entry, error) {
	rows, err := db.db.QueryContext(ctx, "SELECT "+entryColumns+` FROM entries
		WHERE (? = '' OR EXISTS (SELECT 1 FROM json_each(categories_json) WHERE value = ?))
		AND (? = '' OR instr(lower(title || ' ' || author || ' ' || narrator), lower(?)) > 0)
		ORDER BY COALESCE(published_at, first_seen_at) DESC, source, source_id LIMIT 250`, category, category, query, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []catalog.Entry{}
	for rows.Next() {
		entry, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// SaveListing replaces the entries source returned for category.
func (db *DB) SaveListing(ctx context.Context, category catalog.Category, source string, ids []string) error {
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM listings WHERE category = ? AND source = ?", category, source); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO listings(category, source, source_id) VALUES(?,?,?)", category, source, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListedEntries returns the entries of each source's latest listing of category.
func (db *DB) ListedEntries(ctx context.Context, category catalog.Category) ([]catalog.Entry, error) {
	rows, err := db.db.QueryContext(ctx, "SELECT "+entryColumns+` FROM entries
		WHERE (source, source_id) IN (SELECT source, source_id FROM listings WHERE category = ?)`, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []catalog.Entry{}
	for rows.Next() {
		entry, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// CleanIndexerLinks removes credential-bearing URLs saved by older versions.
func (db *DB) CleanIndexerLinks(ctx context.Context, keys map[string]string) error {
	// ponytail: scan indexer links at startup and when settings change. Track
	// completed cleanups per indexer if large libraries make startup slow.
	rows, err := db.db.QueryContext(ctx, `SELECT source, source_id, source_url FROM entries
		WHERE source NOT IN ('audiobookbay', 'abooklink') AND source_url <> ''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type edit struct{ source, id, before, after string }
	var edits []edit
	for rows.Next() {
		var e edit
		if err := rows.Scan(&e.source, &e.id, &e.before); err != nil {
			return err
		}
		if e.after = catalog.IndexerDetailsLink(e.before, keys[e.source]); e.after != e.before {
			edits = append(edits, e)
		}
	}
	if err := rows.Err(); err != nil || len(edits) == 0 {
		return err
	}
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range edits {
		if _, err := tx.ExecContext(ctx, `UPDATE entries SET source_url = ?
			WHERE source = ? AND source_id = ? AND source_url = ?`, e.after, e.source, e.id, e.before); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MoveOrigin points the stored links of source's entries at origin, the
// scheme and host of a new site address such as a replacement mirror. Each
// source URL keeps its path, and a cover hosted on the old address moves with
// it; covers hosted anywhere else stay as they are.
func (db *DB) MoveOrigin(ctx context.Context, source, origin string) error {
	to, err := url.Parse(origin)
	if err != nil || to.Scheme == "" || to.Host == "" {
		return fmt.Errorf("invalid origin %q", origin)
	}
	prefix := to.Scheme + "://" + to.Host + "/"
	rows, err := db.db.QueryContext(ctx, `SELECT source_id, source_url, cover_url FROM entries
		WHERE source = ? AND source_url <> '' AND substr(source_url, 1, length(?)) <> ?`, source, prefix, prefix)
	if err != nil {
		return err
	}
	type move struct{ id, sourceURL, coverURL string }
	var moves []move
	for rows.Next() {
		var m move
		if err := rows.Scan(&m.id, &m.sourceURL, &m.coverURL); err != nil {
			rows.Close()
			return err
		}
		from, err := url.Parse(m.sourceURL)
		if err != nil {
			continue
		}
		if cover, err := url.Parse(m.coverURL); err == nil && cover.Scheme == from.Scheme && strings.EqualFold(cover.Host, from.Host) {
			cover.Scheme, cover.Host = to.Scheme, to.Host
			m.coverURL = cover.String()
		}
		from.Scheme, from.Host = to.Scheme, to.Host
		m.sourceURL = from.String()
		moves = append(moves, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(moves) == 0 {
		return err
	}
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range moves {
		if _, err := tx.ExecContext(ctx, "UPDATE entries SET source_url = ?, cover_url = ? WHERE source = ? AND source_id = ?",
			m.sourceURL, m.coverURL, source, m.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanEntry(row interface{ Scan(...any) error }) (catalog.Entry, error) {
	var e catalog.Entry
	var categories string
	var first, last int64
	var published, updated, seen, downloaded, details sql.NullInt64
	err := row.Scan(
		&e.Source, &e.SourceID, &e.Kind, &e.Title, &e.Author, &e.Narrator, &e.Description,
		&e.CoverURL, &e.SourceURL, &categories, &e.Format, &e.SizeBytes, &published, &updated,
		&first, &last, &seen, &downloaded, &details,
	)
	if err != nil {
		return catalog.Entry{}, err
	}
	e.PublishedAt, e.UpdatedAt = utc(published), utc(updated)
	e.FirstSeenAt, e.LastSeenAt = time.Unix(first, 0).UTC(), time.Unix(last, 0).UTC()
	e.SeenAt, e.DownloadedAt, e.DetailsFetchedAt = utc(seen), utc(downloaded), utc(details)
	if err := json.Unmarshal([]byte(categories), &e.Categories); err != nil {
		return catalog.Entry{}, err
	}
	return e, nil
}

func unix(t *time.Time) sql.NullInt64 {
	if t == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.Unix(), Valid: true}
}

func utc(i sql.NullInt64) *time.Time {
	if !i.Valid {
		return nil
	}
	t := time.Unix(i.Int64, 0).UTC()
	return &t
}

func requireRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}
