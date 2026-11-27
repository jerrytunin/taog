package db

import (
	"context"
	"database/sql"
	"time"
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
	rows, err := s.sql.QueryContext(ctx, query+" ORDER BY source_id, rel_path", args...)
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
	rows, err := s.sql.QueryContext(ctx, snapshotSource+query, args...)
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
	err := s.sql.QueryRowContext(ctx, snapshotSource+"SELECT MAX(captured_at) FROM history", sourceID, sourceID).Scan(&stamp)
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
