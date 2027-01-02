package db

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type SnapshotRecord struct {
	ID, SourceID          int64
	DirPath               string
	TotalBytes, FileCount int64
	CapturedAt            time.Time
}
type FileAnalyticsRow struct {
	ID, SourceID       int64
	RelPath            string
	SizeBytes, MtimeNS int64
}

func (s *Store) ListFilesForAnalytics(ctx context.Context, sourceID int64) ([]FileAnalyticsRow, error) {
	query := "SELECT id, source_id, rel_path, size_bytes, mtime_ns FROM files"
	var args []any
	if sourceID != 0 {
		query += " WHERE source_id=?"
		args = append(args, sourceID)
	}
	rows, err := s.ro.QueryContext(ctx, query+" ORDER BY source_id, rel_path", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileAnalyticsRow{}
	for rows.Next() {
		var r FileAnalyticsRow
		if err := rows.Scan(&r.ID, &r.SourceID, &r.RelPath, &r.SizeBytes, &r.MtimeNS); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ComputeTierAggregates computes Hot/Warm/Cold/Frozen file counts and bytes in a single
// covering-index pass (idx_files_source_meta) without loading file rows into memory.
// Boundaries match analytics.tierIndex: mtime <= 0 or mtime <= coldCutNS is Frozen,
// mtime > hotCutNS is Hot, mtime > warmCutNS is Warm, mtime > coldCutNS is Cold.
func (s *Store) ComputeTierAggregates(ctx context.Context, sourceID int64, hotCutNS, warmCutNS, coldCutNS int64) (totalFiles, totalBytes int64, counts [4]int64, bytes [4]int64, err error) {
	query := `SELECT
		COUNT(*),
		COALESCE(SUM(size_bytes), 0),
		COALESCE(SUM(CASE WHEN mtime_ns > 0 AND mtime_ns > ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN mtime_ns > 0 AND mtime_ns > ? THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN mtime_ns > 0 AND mtime_ns <= ? AND mtime_ns > ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN mtime_ns > 0 AND mtime_ns <= ? AND mtime_ns > ? THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN mtime_ns > 0 AND mtime_ns <= ? AND mtime_ns > ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN mtime_ns > 0 AND mtime_ns <= ? AND mtime_ns > ? THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN mtime_ns <= 0 OR mtime_ns <= ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN mtime_ns <= 0 OR mtime_ns <= ? THEN size_bytes ELSE 0 END), 0)
		FROM files`
	args := []any{
		hotCutNS, hotCutNS,
		hotCutNS, warmCutNS, hotCutNS, warmCutNS,
		warmCutNS, coldCutNS, warmCutNS, coldCutNS,
		coldCutNS, coldCutNS,
	}
	if sourceID > 0 {
		query += ` WHERE source_id = ?`
		args = append(args, sourceID)
	}
	err = s.ro.QueryRowContext(ctx, query, args...).Scan(
		&totalFiles, &totalBytes,
		&counts[0], &bytes[0],
		&counts[1], &bytes[1],
		&counts[2], &bytes[2],
		&counts[3], &bytes[3],
	)
	return totalFiles, totalBytes, counts, bytes, err
}

// ComputeSizeBrackets aggregates counts and byte totals across 9 logarithmic size brackets
// using covering index idx_files_size (all sources) or idx_files_source_meta (single source).
func (s *Store) ComputeSizeBrackets(ctx context.Context, sourceID int64) (totalFiles, totalBytes int64, counts [9]int64, bytes [9]int64, err error) {
	query := `SELECT
		COUNT(*),
		COALESCE(SUM(size_bytes), 0),
		COALESCE(SUM(CASE WHEN size_bytes <= 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes <= 0 THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 1 AND size_bytes < 10240 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 1 AND size_bytes < 10240 THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 10240 AND size_bytes < 102400 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 10240 AND size_bytes < 102400 THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 102400 AND size_bytes < 1048576 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 102400 AND size_bytes < 1048576 THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 1048576 AND size_bytes < 10485760 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 1048576 AND size_bytes < 10485760 THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 10485760 AND size_bytes < 104857600 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 10485760 AND size_bytes < 104857600 THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 104857600 AND size_bytes < 1073741824 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 104857600 AND size_bytes < 1073741824 THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 1073741824 AND size_bytes < 10737418240 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 1073741824 AND size_bytes < 10737418240 THEN size_bytes ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 10737418240 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN size_bytes >= 10737418240 THEN size_bytes ELSE 0 END), 0)
		FROM files`
	var args []any
	if sourceID > 0 {
		query += ` WHERE source_id = ?`
		args = append(args, sourceID)
	}
	err = s.ro.QueryRowContext(ctx, query, args...).Scan(
		&totalFiles, &totalBytes,
		&counts[0], &bytes[0],
		&counts[1], &bytes[1],
		&counts[2], &bytes[2],
		&counts[3], &bytes[3],
		&counts[4], &bytes[4],
		&counts[5], &bytes[5],
		&counts[6], &bytes[6],
		&counts[7], &bytes[7],
		&counts[8], &bytes[8],
	)
	return totalFiles, totalBytes, counts, bytes, err
}

// ListTopSizedFiles selects the largest file IDs from the covering index, then hydrates
// metadata without extracted_text via GetFilesByIDs.
func (s *Store) ListTopSizedFiles(ctx context.Context, sourceID int64, minSize, maxSize *int64, limit int) ([]FileRecord, error) {
	if limit <= 0 {
		limit = 15
	}
	if limit > 200 {
		limit = 200
	}
	var b strings.Builder
	var args []any
	b.WriteString(`SELECT id FROM files WHERE 1=1`)
	if sourceID > 0 {
		b.WriteString(` AND source_id = ?`)
		args = append(args, sourceID)
	}
	if minSize != nil {
		b.WriteString(` AND size_bytes >= ?`)
		args = append(args, *minSize)
	}
	if maxSize != nil {
		b.WriteString(` AND size_bytes <= ?`)
		args = append(args, *maxSize)
	}
	b.WriteString(` ORDER BY size_bytes DESC, id DESC LIMIT ?`)
	args = append(args, limit)

	rows, err := s.ro.QueryContext(ctx, b.String(), args...)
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

// StreamFilePathsAndSizes streams (rel_path, size_bytes) directly from covering index
// idx_files_source_meta without buffering all rows in memory.
func (s *Store) StreamFilePathsAndSizes(ctx context.Context, sourceID int64, fn func(relPath string, sizeBytes int64)) error {
	query := `SELECT rel_path, size_bytes FROM files`
	var args []any
	if sourceID > 0 {
		query += ` WHERE source_id = ?`
		args = append(args, sourceID)
	}
	rows, err := s.ro.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var relPath string
		var sizeBytes int64
		if err := rows.Scan(&relPath, &sizeBytes); err != nil {
			return err
		}
		fn(relPath, sizeBytes)
	}
	return rows.Err()
}

// ListDirectDirectoryFiles returns the largest direct child files inside (sourceID, dirPath)
// along with the total direct file count. Uses covering index idx_files_source_meta.
func (s *Store) ListDirectDirectoryFiles(ctx context.Context, sourceID int64, dirPath string, limit int) ([]FileRecord, int64, error) {
	if sourceID <= 0 {
		return nil, 0, errors.New("source_id must be positive")
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	dir := strings.Trim(strings.ReplaceAll(dirPath, "\\", "/"), "/")
	var rows *sql.Rows
	var err error
	if dir == "" || dir == "." {
		rows, err = s.ro.QueryContext(ctx,
			`SELECT id, size_bytes FROM files WHERE source_id = ? AND instr(rel_path, '/') = 0`,
			sourceID)
	} else {
		prefix := dir + "/"
		upper := dir + "0" // ASCII '/' + 1 == '0'
		charOffset := utf8.RuneCountInString(prefix) + 1
		rows, err = s.ro.QueryContext(ctx,
			`SELECT id, size_bytes FROM files WHERE source_id = ? AND rel_path >= ? AND rel_path < ? AND instr(substr(rel_path, ?), '/') = 0`,
			sourceID, prefix, upper, charOffset)
	}
	if err != nil {
		return nil, 0, err
	}
	type sizedID struct {
		id   int64
		size int64
	}
	var matches []sizedID
	for rows.Next() {
		var item sizedID
		if err := rows.Scan(&item.id, &item.size); err != nil {
			_ = rows.Close()
			return nil, 0, err
		}
		matches = append(matches, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, 0, err
	}
	_ = rows.Close()

	total := int64(len(matches))
	if total == 0 {
		return []FileRecord{}, 0, nil
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].size != matches[j].size {
			return matches[i].size > matches[j].size
		}
		return matches[i].id > matches[j].id
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	ids := make([]int64, len(matches))
	for i, m := range matches {
		ids[i] = m.id
	}
	byID, err := s.GetFilesByIDs(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	out := make([]FileRecord, 0, len(ids))
	for _, id := range ids {
		if rec, ok := byID[id]; ok {
			out = append(out, rec)
		}
	}
	return out, total, nil
}

const captureLayout = "2006-01-02T15:04:05.000000000Z"

func (s *Store) InsertSnapshotsBatch(ctx context.Context, records []SnapshotRecord) error {
	if len(records) == 0 {
		return nil
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO snapshots(source_id,dir_path,total_bytes,file_count,captured_at) VALUES(?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range records {
		if _, err := stmt.ExecContext(ctx, r.SourceID, r.DirPath, r.TotalBytes, r.FileCount, r.CapturedAt.UTC().Format(captureLayout)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Normalize whole-second timestamps produced by the schema default before comparing text.
const snapshotSource = `WITH history AS (SELECT id,source_id,dir_path,total_bytes,file_count,
 CASE WHEN length(captured_at)=20 THEN substr(captured_at,1,19)||'.000000000Z' ELSE captured_at END AS captured_at
 FROM snapshots WHERE (?=0 OR source_id=?)) `
const snapshotColumns = "id,source_id,dir_path,total_bytes,file_count,captured_at"

func (s *Store) snapshotRows(ctx context.Context, query string, args ...any) ([]SnapshotRecord, error) {
	rows, err := s.ro.QueryContext(ctx, snapshotSource+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotRecord{}
	for rows.Next() {
		var r SnapshotRecord
		var stamp string
		if err := rows.Scan(&r.ID, &r.SourceID, &r.DirPath, &r.TotalBytes, &r.FileCount, &stamp); err != nil {
			return nil, err
		}
		r.CapturedAt, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) ListSnapshots(ctx context.Context, sourceID int64, since time.Time) ([]SnapshotRecord, error) {
	return s.snapshotRows(ctx, "SELECT "+snapshotColumns+" FROM history WHERE captured_at>=? ORDER BY captured_at,id", sourceID, sourceID, since.UTC().Format(captureLayout))
}
func (s *Store) LatestSnapshotTime(ctx context.Context, sourceID int64) (time.Time, bool, error) {
	var stamp sql.NullString
	err := s.ro.QueryRowContext(ctx, snapshotSource+"SELECT MAX(captured_at) FROM history", sourceID, sourceID).Scan(&stamp)
	if err != nil || !stamp.Valid {
		return time.Time{}, false, err
	}
	t, err := time.Parse(time.RFC3339Nano, stamp.String)
	return t, err == nil, err
}
func (s *Store) rankedSnapshots(ctx context.Context, sourceID int64, order string, target *time.Time) ([]SnapshotRecord, error) {
	args := []any{sourceID, sourceID}
	filter := ""
	if target != nil {
		filter = " WHERE captured_at<=?"
		args = append(args, target.UTC().Format(captureLayout))
	}
	return s.snapshotRows(ctx, "SELECT "+snapshotColumns+" FROM (SELECT history.*, ROW_NUMBER() OVER (PARTITION BY source_id, dir_path ORDER BY "+order+") AS rn FROM history"+filter+") WHERE rn=1 ORDER BY source_id,dir_path", args...)
}
func (s *Store) ListLatestSnapshots(ctx context.Context, sourceID int64) ([]SnapshotRecord, error) {
	return s.rankedSnapshots(ctx, sourceID, "captured_at DESC,id DESC", nil)
}
func (s *Store) ListSnapshotsAtOrBefore(ctx context.Context, sourceID int64, target time.Time) ([]SnapshotRecord, error) {
	return s.rankedSnapshots(ctx, sourceID, "captured_at DESC,id DESC", &target)
}
func (s *Store) ListEarliestSnapshots(ctx context.Context, sourceID int64) ([]SnapshotRecord, error) {
	return s.rankedSnapshots(ctx, sourceID, "captured_at ASC,id ASC", nil)
}
