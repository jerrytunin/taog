package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrSourceNotFound is returned when a source id does not exist.
var ErrSourceNotFound = errors.New("source not found")

const (
	timeLayout        = "2006-01-02T15:04:05Z"
	defaultSearchSize = 50
	maxSearchSize     = 500
	deleteBatchSize   = 500
)

// FileRecord mirrors a row of the files table.
type FileRecord struct {
	ID            int64  `json:"id"`
	SourceID      int64  `json:"source_id"`
	RelPath       string `json:"rel_path"`
	Filename      string `json:"filename"`
	Ext           string `json:"ext"`
	SizeBytes     int64  `json:"size_bytes"`
	MtimeNS       int64  `json:"mtime_ns"`
	DeviceID      int64  `json:"device_id"`
	Inode         int64  `json:"inode"`
	MagicMime     string `json:"magic_mime"`
	ExtMismatch   bool   `json:"ext_mismatch"`
	IsCorrupt     bool   `json:"is_corrupt"`
	PartialHash   string `json:"partial_hash"`
	Blake3Hash    string `json:"blake3_hash"`
	PHash         *int64 `json:"phash"`
	ThumbPath     string `json:"thumb_path"`
	ExtractedText string `json:"extracted_text"`
	UpdatedAt     string `json:"updated_at"`
}

// FileFingerprint is the minimal change-detection tuple for an indexed file.
type FileFingerprint struct {
	ID        int64
	RelPath   string
	SizeBytes int64
	MtimeNS   int64
	DeviceID  int64
	Inode     int64
}

const upsertSQL = `
INSERT INTO files (
	source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode,
	magic_mime, ext_mismatch, is_corrupt, partial_hash, blake3_hash, phash, thumb_path, extracted_text, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(source_id, rel_path) DO UPDATE SET
	filename = excluded.filename,
	ext = excluded.ext,
	size_bytes = excluded.size_bytes,
	mtime_ns = excluded.mtime_ns,
	device_id = excluded.device_id,
	inode = excluded.inode,
	magic_mime = excluded.magic_mime,
	ext_mismatch = excluded.ext_mismatch,
	is_corrupt = excluded.is_corrupt,
	thumb_path = CASE WHEN excluded.thumb_path != '' THEN excluded.thumb_path ELSE files.thumb_path END,
	extracted_text = excluded.extracted_text,
	updated_at = excluded.updated_at,
	partial_hash = CASE WHEN files.size_bytes != excluded.size_bytes OR files.mtime_ns != excluded.mtime_ns
		OR files.device_id != excluded.device_id OR files.inode != excluded.inode
		THEN '' ELSE files.partial_hash END,
	blake3_hash = CASE WHEN files.size_bytes != excluded.size_bytes OR files.mtime_ns != excluded.mtime_ns
		OR files.device_id != excluded.device_id OR files.inode != excluded.inode
		THEN '' ELSE files.blake3_hash END,
	phash = CASE WHEN files.size_bytes != excluded.size_bytes OR files.mtime_ns != excluded.mtime_ns
		OR files.device_id != excluded.device_id OR files.inode != excluded.inode
		THEN NULL ELSE files.phash END
RETURNING id`

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func upsertArgs(rec FileRecord) []any {
	updated := rec.UpdatedAt
	if updated == "" {
		updated = time.Now().UTC().Format(timeLayout)
	}
	var phash any
	if rec.PHash != nil {
		phash = *rec.PHash
	}
	return []any{
		rec.SourceID, rec.RelPath, rec.Filename, rec.Ext, rec.SizeBytes, rec.MtimeNS, rec.DeviceID, rec.Inode,
		rec.MagicMime, boolInt(rec.ExtMismatch), boolInt(rec.IsCorrupt), rec.PartialHash, rec.Blake3Hash, phash,
		rec.ThumbPath, rec.ExtractedText, updated,
	}
}

// GetSource returns one source by id or ErrSourceNotFound.
func (s *Store) GetSource(ctx context.Context, id int64) (Source, error) {
	var out Source
	var enabled int
	err := s.sql.QueryRowContext(ctx, `
		SELECT id, name, host, root_path, enabled, io_concurrency, cron_schedule, last_scan_at, created_at
		FROM sources WHERE id = ?`, id).Scan(
		&out.ID, &out.Name, &out.Host, &out.RootPath, &enabled, &out.IOConcurrency,
		&out.CronSchedule, &out.LastScanAt, &out.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, ErrSourceNotFound
	}
	if err != nil {
		return Source{}, err
	}
	out.Enabled = enabled == 1
	return out, nil
}

// UpdateSourceLastScan stamps last_scan_at (UTC RFC3339) for a source.
func (s *Store) UpdateSourceLastScan(ctx context.Context, sourceID int64, scannedAt time.Time) error {
	res, err := s.sql.ExecContext(ctx, `UPDATE sources SET last_scan_at = ? WHERE id = ?`,
		scannedAt.UTC().Format(timeLayout), sourceID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrSourceNotFound
	}
	return nil
}

// ListFileFingerprints returns change-detection fingerprints keyed by POSIX rel_path.
func (s *Store) ListFileFingerprints(ctx context.Context, sourceID int64) (map[string]FileFingerprint, error) {
	rows, err := s.sql.QueryContext(ctx, `
		SELECT id, rel_path, size_bytes, mtime_ns, device_id, inode FROM files WHERE source_id = ?`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]FileFingerprint)
	for rows.Next() {
		var fp FileFingerprint
		if err := rows.Scan(&fp.ID, &fp.RelPath, &fp.SizeBytes, &fp.MtimeNS, &fp.DeviceID, &fp.Inode); err != nil {
			return nil, err
		}
		out[fp.RelPath] = fp
	}
	return out, rows.Err()
}

// UpsertFile inserts or updates one file row and returns its id.
func (s *Store) UpsertFile(ctx context.Context, rec FileRecord) (int64, error) {
	var id int64
	if err := s.sql.QueryRowContext(ctx, upsertSQL, upsertArgs(rec)...).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// UpsertFilesBatch upserts many rows inside a single transaction with one prepared statement.
func (s *Store) UpsertFilesBatch(ctx context.Context, records []FileRecord) error {
	if len(records) == 0 {
		return nil
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, upsertSQL)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, rec := range records {
		var id int64
		if err := stmt.QueryRowContext(ctx, upsertArgs(rec)...).Scan(&id); err != nil {
			return fmt.Errorf("upsert %q: %w", rec.RelPath, err)
		}
	}
	return tx.Commit()
}

// DeleteMissingFiles removes rows of the source whose rel_path is absent from seen.
// Deletion fires the files_ad trigger so the FTS5 index stays consistent.
func (s *Store) DeleteMissingFiles(ctx context.Context, sourceID int64, seen map[string]struct{}) (int64, error) {
	rows, err := s.sql.QueryContext(ctx, `SELECT id, rel_path FROM files WHERE source_id = ?`, sourceID)
	if err != nil {
		return 0, err
	}
	var missing []int64
	for rows.Next() {
		var id int64
		var rel string
		if err := rows.Scan(&id, &rel); err != nil {
			rows.Close()
			return 0, err
		}
		if _, ok := seen[rel]; !ok {
			missing = append(missing, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(missing) == 0 {
		return 0, nil
	}

	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `DELETE FROM files WHERE id = ? AND source_id = ?`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	var deleted int64
	for start := 0; start < len(missing); start += deleteBatchSize {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		end := start + deleteBatchSize
		if end > len(missing) {
			end = len(missing)
		}
		for _, id := range missing[start:end] {
			res, err := stmt.ExecContext(ctx, id, sourceID)
			if err != nil {
				return 0, err
			}
			n, _ := res.RowsAffected()
			deleted += n
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

// SearchFiles runs a parameterized FTS5 MATCH ranked by bm25. If the raw query is not
// valid FTS5 syntax it retries once as a quoted phrase.
func (s *Store) SearchFiles(ctx context.Context, query string, limit int) ([]FileRecord, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []FileRecord{}, nil
	}
	if limit <= 0 {
		limit = defaultSearchSize
	}
	if limit > maxSearchSize {
		limit = maxSearchSize
	}

	out, err := s.searchFTS(ctx, query, limit)
	if err != nil && ctx.Err() == nil {
		quoted := `"` + strings.ReplaceAll(query, `"`, `""`) + `"`
		out, err = s.searchFTS(ctx, quoted, limit)
	}
	return out, err
}

func (s *Store) searchFTS(ctx context.Context, match string, limit int) ([]FileRecord, error) {
	rows, err := s.sql.QueryContext(ctx, `
		SELECT f.id, f.source_id, f.rel_path, f.filename, f.ext, f.size_bytes, f.mtime_ns, f.device_id, f.inode,
			f.magic_mime, f.ext_mismatch, f.is_corrupt, f.partial_hash, f.blake3_hash, f.phash,
			f.thumb_path, f.extracted_text, f.updated_at
		FROM files_fts
		JOIN files f ON f.id = files_fts.rowid
		WHERE files_fts MATCH ?
		ORDER BY bm25(files_fts), f.id
		LIMIT ?`, match, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]FileRecord, 0)
	for rows.Next() {
		var r FileRecord
		var mismatch, corrupt int
		var phash sql.NullInt64
		if err := rows.Scan(&r.ID, &r.SourceID, &r.RelPath, &r.Filename, &r.Ext, &r.SizeBytes, &r.MtimeNS,
			&r.DeviceID, &r.Inode, &r.MagicMime, &mismatch, &corrupt, &r.PartialHash, &r.Blake3Hash,
			&phash, &r.ThumbPath, &r.ExtractedText, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.ExtMismatch = mismatch != 0
		r.IsCorrupt = corrupt != 0
		if phash.Valid {
			v := phash.Int64
			r.PHash = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
