package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrFileNotFound is returned when a file id does not exist.
var ErrFileNotFound = errors.New("file not found")

// ErrBitRotEventNotFound is returned when a bit-rot event id does not exist.
var ErrBitRotEventNotFound = errors.New("bit-rot event not found")

// Bit-rot event lifecycle states stored in bitrot_events.status.
const (
	BitRotStatusDetected = "detected"
	BitRotStatusHealed   = "healed"
	// BitRotStatusOpen is a ListBitRotEvents filter matching every status except healed.
	BitRotStatusOpen = "open"
)

// BitRotEventRecord mirrors a row of the bitrot_events table.
type BitRotEventRecord struct {
	ID               int64   `json:"id"`
	FileID           int64   `json:"file_id"`
	ExpectedBLAKE3   string  `json:"expected_blake3"`
	ActualBLAKE3     string  `json:"actual_blake3"`
	DetectedAt       string  `json:"detected_at"`
	HealedAt         *string `json:"healed_at"`
	HealedFromFileID *int64  `json:"healed_from_file_id"`
	Status           string  `json:"status"`
}

// FileInspection is one file's re-sniffed content type and structural verdict.
type FileInspection struct {
	FileID      int64
	MagicMime   string
	ExtMismatch bool
	IsCorrupt   bool
}

// healthFileColumns is fileRecordColumns with extracted_text blanked: integrity passes walk every
// row of a source and never need the (potentially large) extracted text.
const healthFileColumns = `id, source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode,
	magic_mime, ext_mismatch, is_corrupt, partial_hash, blake3_hash, phash, thumb_path, '' AS extracted_text, updated_at`

const bitRotColumns = `id, file_id, expected_blake3, actual_blake3, detected_at, healed_at, healed_from_file_id, status`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanBitRot(row rowScanner) (BitRotEventRecord, error) {
	var r BitRotEventRecord
	var healedAt sql.NullString
	var healedFrom sql.NullInt64
	if err := row.Scan(&r.ID, &r.FileID, &r.ExpectedBLAKE3, &r.ActualBLAKE3, &r.DetectedAt,
		&healedAt, &healedFrom, &r.Status); err != nil {
		return BitRotEventRecord{}, err
	}
	if healedAt.Valid {
		v := healedAt.String
		r.HealedAt = &v
	}
	if healedFrom.Valid {
		v := healedFrom.Int64
		r.HealedFromFileID = &v
	}
	return r, nil
}

func (s *Store) queryHealthFiles(ctx context.Context, where string, sourceID int64, order string, args ...any) ([]FileRecord, error) {
	query := `SELECT ` + healthFileColumns + ` FROM files WHERE ` + where
	if sourceID > 0 {
		query += ` AND source_id = ?`
		args = append(args, sourceID)
	}
	query += ` ORDER BY ` + order
	rows, err := s.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDedupFileRows(rows)
}

// GetFileByID returns one full file row or ErrFileNotFound.
func (s *Store) GetFileByID(ctx context.Context, fileID int64) (FileRecord, error) {
	rows, err := s.sql.QueryContext(ctx, `SELECT `+fileRecordColumns+` FROM files WHERE id = ?`, fileID)
	if err != nil {
		return FileRecord{}, err
	}
	defer rows.Close()
	recs, err := scanDedupFileRows(rows)
	if err != nil {
		return FileRecord{}, err
	}
	if len(recs) == 0 {
		return FileRecord{}, ErrFileNotFound
	}
	return recs[0], nil
}

// ListHashedFilesForScrub returns every non-corrupt file with a stored full BLAKE3 digest, i.e. the
// rows a bit-rot scrub can verify. sourceID > 0 restricts the result to one source.
func (s *Store) ListHashedFilesForScrub(ctx context.Context, sourceID int64) ([]FileRecord, error) {
	return s.queryHealthFiles(ctx, `is_corrupt = 0 AND blake3_hash != ''`, sourceID, `source_id ASC, rel_path ASC`)
}

// ListFilesForInspection returns every indexed file (extracted_text omitted) for a structural
// health pass. sourceID > 0 restricts the result to one source.
func (s *Store) ListFilesForInspection(ctx context.Context, sourceID int64) ([]FileRecord, error) {
	return s.queryHealthFiles(ctx, `1 = 1`, sourceID, `source_id ASC, rel_path ASC`)
}

// FindHealthyDuplicates returns the non-corrupt files (other than excludeFileID) whose stored
// blake3_hash equals expectedBLAKE3: candidate donors for self-healing. The stored hash is only a
// claim; callers must re-verify a donor's bytes on disk before trusting it.
func (s *Store) FindHealthyDuplicates(ctx context.Context, expectedBLAKE3 string, excludeFileID int64) ([]FileRecord, error) {
	if expectedBLAKE3 == "" {
		return []FileRecord{}, nil
	}
	return s.queryHealthFiles(ctx, `blake3_hash = ? AND id != ? AND is_corrupt = 0`, 0,
		`source_id ASC, id ASC`, expectedBLAKE3, excludeFileID)
}

// CreateBitRotEvent records a checksum mismatch for fileID. It is idempotent: when an open
// 'detected' event already exists for the same (file_id, expected_blake3, actual_blake3) that
// event is returned instead of inserting a duplicate.
func (s *Store) CreateBitRotEvent(ctx context.Context, fileID int64, expectedBLAKE3, actualBLAKE3 string) (BitRotEventRecord, error) {
	if expectedBLAKE3 == "" || actualBLAKE3 == "" {
		return BitRotEventRecord{}, errors.New("expected and actual BLAKE3 digests are required")
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return BitRotEventRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var one int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM files WHERE id = ?`, fileID).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return BitRotEventRecord{}, ErrFileNotFound
		}
		return BitRotEventRecord{}, err
	}

	var id int64
	err = tx.QueryRowContext(ctx, `
		SELECT id FROM bitrot_events
		WHERE file_id = ? AND expected_blake3 = ? AND actual_blake3 = ? AND status = ?
		ORDER BY id ASC LIMIT 1`, fileID, expectedBLAKE3, actualBLAKE3, BitRotStatusDetected).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := tx.ExecContext(ctx, `
			INSERT INTO bitrot_events (file_id, expected_blake3, actual_blake3, detected_at, status)
			VALUES (?, ?, ?, ?, ?)`,
			fileID, expectedBLAKE3, actualBLAKE3, time.Now().UTC().Format(timeLayout), BitRotStatusDetected)
		if err != nil {
			return BitRotEventRecord{}, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return BitRotEventRecord{}, err
		}
	case err != nil:
		return BitRotEventRecord{}, err
	}

	out, err := scanBitRot(tx.QueryRowContext(ctx, `SELECT `+bitRotColumns+` FROM bitrot_events WHERE id = ?`, id))
	if err != nil {
		return BitRotEventRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return BitRotEventRecord{}, err
	}
	return out, nil
}

// GetBitRotEvent returns one bit-rot event or ErrBitRotEventNotFound.
func (s *Store) GetBitRotEvent(ctx context.Context, eventID int64) (BitRotEventRecord, error) {
	out, err := scanBitRot(s.sql.QueryRowContext(ctx,
		`SELECT `+bitRotColumns+` FROM bitrot_events WHERE id = ?`, eventID))
	if errors.Is(err, sql.ErrNoRows) {
		return BitRotEventRecord{}, ErrBitRotEventNotFound
	}
	return out, err
}

// ListBitRotEvents returns events newest first. status "" lists all events, "open" every event
// that is not healed, and any other value matches the status column exactly.
func (s *Store) ListBitRotEvents(ctx context.Context, status string) ([]BitRotEventRecord, error) {
	query := `SELECT ` + bitRotColumns + ` FROM bitrot_events`
	var args []any
	switch status = strings.TrimSpace(status); status {
	case "":
	case BitRotStatusOpen:
		query += ` WHERE status != ?`
		args = append(args, BitRotStatusHealed)
	default:
		query += ` WHERE status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY id DESC`
	rows, err := s.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]BitRotEventRecord, 0)
	for rows.Next() {
		r, err := scanBitRot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkBitRotHealed closes an event as healed from healedFromFileID (<= 0 records no donor) and
// clears is_corrupt on the event's file, atomically in one transaction.
func (s *Store) MarkBitRotHealed(ctx context.Context, eventID, healedFromFileID int64, healedAt time.Time) error {
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var fileID int64
	if err := tx.QueryRowContext(ctx, `SELECT file_id FROM bitrot_events WHERE id = ?`, eventID).Scan(&fileID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrBitRotEventNotFound
		}
		return err
	}
	var donor any
	if healedFromFileID > 0 {
		donor = healedFromFileID
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE bitrot_events SET status = ?, healed_at = ?, healed_from_file_id = ? WHERE id = ?`,
		BitRotStatusHealed, healedAt.UTC().Format(timeLayout), donor, eventID); err != nil {
		return fmt.Errorf("mark event %d healed: %w", eventID, err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE files SET is_corrupt = 0 WHERE id = ?`, fileID); err != nil {
		return fmt.Errorf("clear is_corrupt for file %d: %w", fileID, err)
	}
	return tx.Commit()
}

// ResetFileIdentity zeroes device_id and inode for a file whose on-disk inode was replaced in
// place (e.g. by an atomic heal that preserved size and mtime, which the incremental scanner never
// re-stats). A stale identity could otherwise collapse the row with an unrelated file that later
// reuses the freed inode; zero means "unknown", which every consumer treats as a unique file.
func (s *Store) ResetFileIdentity(ctx context.Context, fileID int64) error {
	res, err := s.sql.ExecContext(ctx, `UPDATE files SET device_id = 0, inode = 0 WHERE id = ?`, fileID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrFileNotFound
	}
	return nil
}

// UpdateFileCorruptFlags sets is_corrupt for many files inside a single transaction.
func (s *Store) UpdateFileCorruptFlags(ctx context.Context, updates map[int64]bool) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `UPDATE files SET is_corrupt = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for id, corrupt := range updates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, boolInt(corrupt), id); err != nil {
			return fmt.Errorf("update is_corrupt for file %d: %w", id, err)
		}
	}
	return tx.Commit()
}

// UpdateFileInspectionsBatch persists structural inspection results in one transaction. magic_mime
// and ext_mismatch are overwritten; is_corrupt is only ever raised (never cleared), so a passing
// structural check cannot mask corruption recorded by the scanner or an open bit-rot event.
func (s *Store) UpdateFileInspectionsBatch(ctx context.Context, updates []FileInspection) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		UPDATE files SET magic_mime = ?, ext_mismatch = ?, is_corrupt = MAX(is_corrupt, ?) WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, u := range updates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, u.MagicMime, boolInt(u.ExtMismatch), boolInt(u.IsCorrupt), u.FileID); err != nil {
			return fmt.Errorf("update inspection for file %d: %w", u.FileID, err)
		}
	}
	return tx.Commit()
}

// ListHealthIssues returns files flagged corrupt or with a magic-byte/extension mismatch.
// sourceID > 0 restricts the result to one source.
func (s *Store) ListHealthIssues(ctx context.Context, sourceID int64) ([]FileRecord, error) {
	return s.queryHealthFiles(ctx, `(is_corrupt = 1 OR ext_mismatch = 1)`, sourceID, `source_id ASC, rel_path ASC`)
}
