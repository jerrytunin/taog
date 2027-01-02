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

const legacyUpsertSQL = `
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

const upsertSplitSQL = `
INSERT INTO files (
	source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode,
	magic_mime, ext_mismatch, is_corrupt, partial_hash, blake3_hash, phash, thumb_path, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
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

const upsertTextSQL = `
INSERT INTO file_texts (file_id, extracted_text) VALUES (?, ?)
ON CONFLICT(file_id) DO UPDATE SET extracted_text = excluded.extracted_text
WHERE file_texts.extracted_text != excluded.extracted_text`

const deleteTextSQL = `DELETE FROM file_texts WHERE file_id = ?`

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func legacyUpsertArgs(rec FileRecord) []any {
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

func upsertSplitArgs(rec FileRecord) []any {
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
		rec.ThumbPath, updated,
	}
}

// GetSource returns one source by id or ErrSourceNotFound.
func (s *Store) GetSource(ctx context.Context, id int64) (Source, error) {
	var out Source
	var enabled int
	err := s.ro.QueryRowContext(ctx, `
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
	rows, err := s.ro.QueryContext(ctx, `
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
	if s.inlineText {
		var id int64
		if err := s.sql.QueryRowContext(ctx, legacyUpsertSQL, legacyUpsertArgs(rec)...).Scan(&id); err != nil {
			return 0, err
		}
		return id, nil
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var id int64
	if err := tx.QueryRowContext(ctx, upsertSplitSQL, upsertSplitArgs(rec)...).Scan(&id); err != nil {
		return 0, err
	}
	if rec.ExtractedText != "" {
		if _, err := tx.ExecContext(ctx, upsertTextSQL, id, rec.ExtractedText); err != nil {
			return 0, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, deleteTextSQL, id); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// UpsertFilesBatch upserts many rows inside a single transaction with prepared statements.
func (s *Store) UpsertFilesBatch(ctx context.Context, records []FileRecord) error {
	if len(records) == 0 {
		return nil
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if s.inlineText {
		stmt, err := tx.PrepareContext(ctx, legacyUpsertSQL)
		if err != nil {
			return err
		}
		defer stmt.Close()

		for _, rec := range records {
			var id int64
			if err := stmt.QueryRowContext(ctx, legacyUpsertArgs(rec)...).Scan(&id); err != nil {
				return fmt.Errorf("upsert %q: %w", rec.RelPath, err)
			}
		}
		return tx.Commit()
	}

	stmt, err := tx.PrepareContext(ctx, upsertSplitSQL)
	if err != nil {
		return err
	}
	defer stmt.Close()

	upTextStmt, err := tx.PrepareContext(ctx, upsertTextSQL)
	if err != nil {
		return err
	}
	defer upTextStmt.Close()

	delTextStmt, err := tx.PrepareContext(ctx, deleteTextSQL)
	if err != nil {
		return err
	}
	defer delTextStmt.Close()

	for _, rec := range records {
		var id int64
		if err := stmt.QueryRowContext(ctx, upsertSplitArgs(rec)...).Scan(&id); err != nil {
			return fmt.Errorf("upsert %q: %w", rec.RelPath, err)
		}
		if rec.ExtractedText != "" {
			if _, err := upTextStmt.ExecContext(ctx, id, rec.ExtractedText); err != nil {
				return fmt.Errorf("upsert text %q: %w", rec.RelPath, err)
			}
		} else {
			if _, err := delTextStmt.ExecContext(ctx, id); err != nil {
				return fmt.Errorf("delete text %q: %w", rec.RelPath, err)
			}
		}
	}
	return tx.Commit()
}

// DeleteMissingFiles removes rows of the source whose rel_path is absent from seen.
// Deletion fires the files_ad trigger so the FTS5 index stays consistent.
func (s *Store) DeleteMissingFiles(ctx context.Context, sourceID int64, seen map[string]struct{}) (int64, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT id, rel_path FROM files WHERE source_id = ?`, sourceID)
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

	var deleted int64
	for start := 0; start < len(missing); start += deleteBatchSize {
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		end := start + deleteBatchSize
		if end > len(missing) {
			end = len(missing)
		}
		n, err := s.deleteFileBatch(ctx, sourceID, missing[start:end])
		deleted += n
		if err != nil {
			return deleted, err
		}
	}
	return deleted, nil
}

func (s *Store) deleteFileBatch(ctx context.Context, sourceID int64, ids []int64) (int64, error) {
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
	for _, id := range ids {
		res, err := stmt.ExecContext(ctx, id, sourceID)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

// SearchOptions configures full-text and metadata-filtered file search.
type SearchOptions struct {
	Query    string
	Scope    string // "" / "all" or "name" (filename + rel_path only)
	SourceID int64
	Ext      string
	Mime     string // MIME prefix ("image/"), category ("image","video","audio","text","document","archive","code"), or exact MIME
	MinSize  *int64
	MaxSize  *int64
	Limit    int
	Offset   int
}

// HasFilters reports whether any non-query metadata filter is set.
func (o SearchOptions) HasFilters() bool {
	return o.SourceID > 0 ||
		strings.TrimSpace(o.Ext) != "" ||
		strings.TrimSpace(o.Mime) != "" ||
		o.MinSize != nil ||
		o.MaxSize != nil
}

// SearchFiles runs a parameterized FTS5 MATCH ranked by weighted bm25 with compact snippets.
func (s *Store) SearchFiles(ctx context.Context, query string, limit int) ([]FileRecord, error) {
	return s.SearchFilesWithOptions(ctx, SearchOptions{Query: query, Limit: limit})
}

// SearchFilesWithOptions runs weighted FTS5 search (or metadata-only browse when Query is empty)
// returning compact 36-token snippets instead of full extracted_text blobs.
func (s *Store) SearchFilesWithOptions(ctx context.Context, opts SearchOptions) ([]FileRecord, error) {
	opts.Query = strings.TrimSpace(opts.Query)
	opts.Scope = strings.ToLower(strings.TrimSpace(opts.Scope))
	opts.Ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(opts.Ext), "."))
	opts.Mime = strings.ToLower(strings.TrimSpace(opts.Mime))
	if opts.Limit <= 0 {
		opts.Limit = defaultSearchSize
	}
	if opts.Limit > maxSearchSize {
		opts.Limit = maxSearchSize
	}
	if opts.Offset < 0 {
		opts.Offset = 0
	}
	if opts.Query == "" && !opts.HasFilters() {
		return []FileRecord{}, nil
	}

	filterSQL, filterArgs := buildSearchFilters(opts)
	if opts.Query == "" {
		useCoveringIDs := opts.Ext == "" && opts.Mime == ""
		return s.searchBrowse(ctx, filterSQL, filterArgs, opts.Limit, opts.Offset, useCoveringIDs)
	}

	match := opts.Query
	if opts.Scope == "name" {
		match = "{filename rel_path} : (" + opts.Query + ")"
	}
	out, err := s.searchFTS(ctx, match, filterSQL, filterArgs, opts.Limit, opts.Offset)
	if err != nil && ctx.Err() == nil {
		quoted := `"` + strings.ReplaceAll(opts.Query, `"`, `""`) + `"`
		if opts.Scope == "name" {
			quoted = "{filename rel_path} : " + quoted
		}
		out, err = s.searchFTS(ctx, quoted, filterSQL, filterArgs, opts.Limit, opts.Offset)
	}
	return out, err
}

func buildSearchFilters(opts SearchOptions) (string, []any) {
	var b strings.Builder
	var args []any
	if opts.SourceID > 0 {
		b.WriteString(" AND f.source_id = ?")
		args = append(args, opts.SourceID)
	}
	if opts.Ext != "" {
		b.WriteString(" AND f.ext = ?")
		args = append(args, opts.Ext)
	}
	if opts.Mime != "" {
		switch {
		case strings.HasSuffix(opts.Mime, "/"):
			b.WriteString(" AND f.magic_mime LIKE ?")
			args = append(args, opts.Mime+"%")
		case opts.Mime == "image", opts.Mime == "video", opts.Mime == "audio", opts.Mime == "text":
			b.WriteString(" AND f.magic_mime LIKE ?")
			args = append(args, opts.Mime+"/%")
		case opts.Mime == "document":
			b.WriteString(" AND (f.magic_mime = 'application/pdf' OR f.ext IN ('pdf','doc','docx','xls','xlsx','ppt','pptx','odt','ods','odp','rtf','txt','md','csv','epub'))")
		case opts.Mime == "archive":
			b.WriteString(" AND (f.magic_mime IN ('application/zip','application/x-7z-compressed','application/gzip','application/x-tar','application/x-rar-compressed','application/vnd.rar','application/x-xz','application/x-bzip2','application/zstd') OR f.ext IN ('zip','7z','rar','tar','gz','tgz','xz','txz','bz2','tbz2','zst'))")
		case opts.Mime == "code":
			b.WriteString(" AND (f.magic_mime LIKE 'text/%' OR f.ext IN ('go','py','js','ts','tsx','jsx','rs','c','cpp','h','hpp','cs','java','kt','rb','php','sh','bash','ps1','sql','json','yaml','yml','toml','xml','html','css','scss','md','ini','cfg','conf'))")
		default:
			b.WriteString(" AND f.magic_mime = ?")
			args = append(args, opts.Mime)
		}
	}
	if opts.MinSize != nil {
		b.WriteString(" AND f.size_bytes >= ?")
		args = append(args, *opts.MinSize)
	}
	if opts.MaxSize != nil {
		b.WriteString(" AND f.size_bytes <= ?")
		args = append(args, *opts.MaxSize)
	}
	return b.String(), args
}

func scanSearchRows(rows *sql.Rows) ([]FileRecord, error) {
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

func (s *Store) searchBrowse(ctx context.Context, filterSQL string, filterArgs []any, limit, offset int, useCoveringIDs bool) ([]FileRecord, error) {
	args := append(append([]any(nil), filterArgs...), limit, offset)
	if useCoveringIDs {
		rows, err := s.ro.QueryContext(ctx, `
			SELECT f.id
			FROM files f
			WHERE 1 = 1`+filterSQL+`
			ORDER BY f.size_bytes DESC, f.id ASC
			LIMIT ? OFFSET ?`, args...)
		if err != nil {
			return nil, err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
		if len(ids) == 0 {
			return []FileRecord{}, nil
		}
		byID, err := s.GetFilesByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		out := make([]FileRecord, 0, len(ids))
		for _, id := range ids {
			if rec, ok := byID[id]; ok {
				out = append(out, rec)
			}
		}
		return out, nil
	}
	rows, err := s.ro.QueryContext(ctx, `
		SELECT f.id, f.source_id, f.rel_path, f.filename, f.ext, f.size_bytes, f.mtime_ns, f.device_id, f.inode,
			f.magic_mime, f.ext_mismatch, f.is_corrupt, f.partial_hash, f.blake3_hash, f.phash,
			f.thumb_path, '' AS extracted_text, f.updated_at
		FROM files f
		WHERE 1 = 1`+filterSQL+`
		ORDER BY f.size_bytes DESC, f.id ASC
		LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSearchRows(rows)
}

func (s *Store) searchFTS(ctx context.Context, match, filterSQL string, filterArgs []any, limit, offset int) ([]FileRecord, error) {
	args := make([]any, 0, len(filterArgs)+3)
	args = append(args, match)
	args = append(args, filterArgs...)
	args = append(args, limit, offset)
	rows, err := s.ro.QueryContext(ctx, `
		SELECT f.id, f.source_id, f.rel_path, f.filename, f.ext, f.size_bytes, f.mtime_ns, f.device_id, f.inode,
			f.magic_mime, f.ext_mismatch, f.is_corrupt, f.partial_hash, f.blake3_hash, f.phash,
			f.thumb_path, snippet(files_fts, 2, '', '', '…', 36) AS extracted_text, f.updated_at
		FROM files_fts
		JOIN files f ON f.id = files_fts.rowid
		WHERE files_fts MATCH ?`+filterSQL+`
		ORDER BY bm25(files_fts, 20.0, 10.0, 1.0), f.id
		LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSearchRows(rows)
}
