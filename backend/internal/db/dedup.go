package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// DirMerkleRecord mirrors a row of the dir_merkle table.
type DirMerkleRecord struct {
	ID         int64  `json:"id"`
	SourceID   int64  `json:"source_id"`
	DirPath    string `json:"dir_path"`
	MerkleHash string `json:"merkle_hash"`
	FileCount  int64  `json:"file_count"`
	TotalBytes int64  `json:"total_bytes"`
	UpdatedAt  string `json:"updated_at"`
}

const dedupFileColumns = `id, source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode,
	magic_mime, ext_mismatch, is_corrupt, partial_hash, blake3_hash, phash, thumb_path, '' AS extracted_text, updated_at`

func (s *Store) fullFileColumns(alias string) string {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	textCol := "COALESCE(txt.extracted_text, '') AS extracted_text"
	if s.inlineText {
		textCol = prefix + "extracted_text"
	}
	return prefix + "id, " + prefix + "source_id, " + prefix + "rel_path, " + prefix + "filename, " + prefix + "ext, " +
		prefix + "size_bytes, " + prefix + "mtime_ns, " + prefix + "device_id, " + prefix + "inode, " +
		prefix + "magic_mime, " + prefix + "ext_mismatch, " + prefix + "is_corrupt, " + prefix + "partial_hash, " +
		prefix + "blake3_hash, " + prefix + "phash, " + prefix + "thumb_path, " + textCol + ", " + prefix + "updated_at"
}

func (s *Store) fullFileTextJoin(alias string) string {
	if s.inlineText {
		return ""
	}
	return " LEFT JOIN file_texts txt ON txt.file_id = " + alias + ".id"
}

func scanDedupFileRows(rows *sql.Rows) ([]FileRecord, error) {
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

// ListSizeDuplicateCandidates returns every non-corrupt, non-empty file whose size_bytes is shared
// by at least one other eligible file (Stage 1 of exact dedup). sourceID > 0 restricts both the
// grouping and the result to one source; sourceID == 0 spans all sources.
func (s *Store) ListSizeDuplicateCandidates(ctx context.Context, sourceID int64) ([]FileRecord, error) {
	scope := ""
	var args []any
	if sourceID > 0 {
		scope = " AND source_id = ?"
		args = []any{sourceID, sourceID} // outer filter + grouping subquery
	}
	query := `SELECT ` + dedupFileColumns + ` FROM files
		WHERE is_corrupt = 0 AND size_bytes > 0` + scope + `
		AND size_bytes IN (
			SELECT size_bytes FROM files WHERE is_corrupt = 0 AND size_bytes > 0` + scope + `
			GROUP BY size_bytes HAVING COUNT(*) > 1)
		ORDER BY size_bytes DESC, source_id ASC, rel_path ASC`
	rows, err := s.ro.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDedupFileRows(rows)
}

func (s *Store) updateHashColumnBatch(ctx context.Context, column string, hashes map[int64]string) error {
	if len(hashes) == 0 {
		return nil
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `UPDATE files SET `+column+` = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for id, h := range hashes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, h, id); err != nil {
			return fmt.Errorf("update %s for file %d: %w", column, id, err)
		}
	}
	return tx.Commit()
}

// UpdatePartialHashesBatch sets partial_hash for many files inside a single transaction.
func (s *Store) UpdatePartialHashesBatch(ctx context.Context, hashes map[int64]string) error {
	return s.updateHashColumnBatch(ctx, "partial_hash", hashes)
}

// UpdateBLAKE3HashesBatch sets blake3_hash for many files inside a single transaction.
func (s *Store) UpdateBLAKE3HashesBatch(ctx context.Context, hashes map[int64]string) error {
	return s.updateHashColumnBatch(ctx, "blake3_hash", hashes)
}

// ListExactDuplicateFiles returns every hashed file whose blake3_hash is shared by at least one
// other file. sourceID > 0 restricts grouping and results to that source.
func (s *Store) ListExactDuplicateFiles(ctx context.Context, sourceID int64) ([]FileRecord, error) {
	scope := ""
	var args []any
	if sourceID > 0 {
		scope = " AND source_id = ?"
		args = []any{sourceID, sourceID}
	}
	query := `SELECT ` + dedupFileColumns + ` FROM files
		WHERE blake3_hash != ''` + scope + `
		AND blake3_hash IN (
			SELECT blake3_hash FROM files WHERE blake3_hash != ''` + scope + `
			GROUP BY blake3_hash HAVING COUNT(*) > 1)
		ORDER BY size_bytes DESC, blake3_hash ASC, id ASC`
	rows, err := s.ro.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDedupFileRows(rows)
}

// ListFilesForMerkle returns the lightweight (id, source_id, rel_path, filename, size_bytes,
// blake3_hash) projection used to roll up directory Merkle hashes. sourceID == 0 spans all sources.
func (s *Store) ListFilesForMerkle(ctx context.Context, sourceID int64) ([]FileRecord, error) {
	query := `SELECT id, source_id, rel_path, filename, size_bytes, blake3_hash FROM files`
	var args []any
	if sourceID > 0 {
		query += ` WHERE source_id = ?`
		args = append(args, sourceID)
	}
	query += ` ORDER BY source_id ASC, rel_path ASC`
	rows, err := s.ro.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]FileRecord, 0)
	for rows.Next() {
		var r FileRecord
		if err := rows.Scan(&r.ID, &r.SourceID, &r.RelPath, &r.Filename, &r.SizeBytes, &r.Blake3Hash); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReplaceDirMerkle atomically swaps all dir_merkle rows of a source for records.
func (s *Store) ReplaceDirMerkle(ctx context.Context, sourceID int64, records []DirMerkleRecord) error {
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM dir_merkle WHERE source_id = ?`, sourceID); err != nil {
		return err
	}
	if len(records) > 0 {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO dir_merkle (source_id, dir_path, merkle_hash, file_count, total_bytes, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		now := time.Now().UTC().Format(timeLayout)
		for _, r := range records {
			updated := r.UpdatedAt
			if updated == "" {
				updated = now
			}
			if _, err := stmt.ExecContext(ctx, sourceID, r.DirPath, r.MerkleHash, r.FileCount, r.TotalBytes, updated); err != nil {
				return fmt.Errorf("insert dir_merkle %q: %w", r.DirPath, err)
			}
		}
	}
	return tx.Commit()
}

// ListDirMerkle returns dir_merkle rows ordered by source and path (all sources when sourceID == 0).
func (s *Store) ListDirMerkle(ctx context.Context, sourceID int64) ([]DirMerkleRecord, error) {
	query := `SELECT id, source_id, dir_path, merkle_hash, file_count, total_bytes, updated_at FROM dir_merkle`
	var args []any
	if sourceID > 0 {
		query += ` WHERE source_id = ?`
		args = append(args, sourceID)
	}
	query += ` ORDER BY source_id ASC, dir_path ASC`
	rows, err := s.ro.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]DirMerkleRecord, 0)
	for rows.Next() {
		var r DirMerkleRecord
		if err := rows.Scan(&r.ID, &r.SourceID, &r.DirPath, &r.MerkleHash, &r.FileCount, &r.TotalBytes, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
