package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

const perceptualFileColumns = `id, source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode,
	magic_mime, ext_mismatch, is_corrupt, partial_hash, blake3_hash, phash,
	thumb_path, '' AS extracted_text, updated_at`

// queryPerceptualFileRecords runs a SELECT that returns perceptualFileColumns and scans every row.
func (s *Store) queryPerceptualFileRecords(ctx context.Context, query string, args ...any) ([]FileRecord, error) {
	rows, err := s.ro.QueryContext(ctx, query, args...)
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

// ListMediaFilesNeedingPHash returns non-corrupt image/* and video/* files without a perceptual
// hash yet. sourceID <= 0 means all sources.
func (s *Store) ListMediaFilesNeedingPHash(ctx context.Context, sourceID int64) ([]FileRecord, error) {
	q := `SELECT ` + perceptualFileColumns + ` FROM files
		WHERE is_corrupt = 0 AND phash IS NULL
		  AND (magic_mime LIKE 'image/%' OR magic_mime LIKE 'video/%')`
	var args []any
	if sourceID > 0 {
		q += ` AND source_id = ?`
		args = append(args, sourceID)
	}
	q += ` ORDER BY id`
	return s.queryPerceptualFileRecords(ctx, q, args...)
}

// UpdatePHashesBatch persists perceptual hashes (file id -> hash bits) in a single transaction.
func (s *Store) UpdatePHashesBatch(ctx context.Context, hashes map[int64]int64) error {
	if len(hashes) == 0 {
		return nil
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `UPDATE files SET phash = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for id, h := range hashes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, h, id); err != nil {
			return fmt.Errorf("update phash for file %d: %w", id, err)
		}
	}
	return tx.Commit()
}

// ListMediaFilesWithPHash returns non-corrupt files that already have a perceptual hash.
// mediaType is "image", "video", or "" for both. sourceID <= 0 means all sources.
func (s *Store) ListMediaFilesWithPHash(ctx context.Context, mediaType string, sourceID int64) ([]FileRecord, error) {
	q := `SELECT ` + perceptualFileColumns + ` FROM files WHERE is_corrupt = 0 AND phash IS NOT NULL`
	var args []any
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image":
		q += ` AND magic_mime LIKE 'image/%'`
	case "video":
		q += ` AND magic_mime LIKE 'video/%'`
	case "":
		q += ` AND (magic_mime LIKE 'image/%' OR magic_mime LIKE 'video/%')`
	default:
		return nil, fmt.Errorf("unsupported media type %q", mediaType)
	}
	if sourceID > 0 {
		q += ` AND source_id = ?`
		args = append(args, sourceID)
	}
	q += ` ORDER BY id`
	return s.queryPerceptualFileRecords(ctx, q, args...)
}

// ListAudioFiles returns non-corrupt audio/* files. sourceID <= 0 means all sources.
func (s *Store) ListAudioFiles(ctx context.Context, sourceID int64) ([]FileRecord, error) {
	q := `SELECT ` + perceptualFileColumns + ` FROM files WHERE is_corrupt = 0 AND magic_mime LIKE 'audio/%'`
	var args []any
	if sourceID > 0 {
		q += ` AND source_id = ?`
		args = append(args, sourceID)
	}
	q += ` ORDER BY id`
	return s.queryPerceptualFileRecords(ctx, q, args...)
}

// ListAudioFilesLimited selects up to limit audio file IDs using partial index idx_files_audio,
// then hydrates metadata without extracted_text via GetFilesByIDs.
func (s *Store) ListAudioFilesLimited(ctx context.Context, sourceID int64, limit int) ([]FileRecord, error) {
	if limit <= 0 {
		limit = 500
	}
	q := `SELECT id FROM files WHERE is_corrupt = 0 AND magic_mime LIKE 'audio/%'`
	var args []any
	if sourceID > 0 {
		q += ` AND source_id = ?`
		args = append(args, sourceID)
	}
	q += ` ORDER BY id LIMIT ?`
	args = append(args, limit)
	rows, err := s.ro.QueryContext(ctx, q, args...)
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
