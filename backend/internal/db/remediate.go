package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrInvalidRemediationText = errors.New("invalid text")
	// ErrDuplicateProtectedPath is returned when a protected path prefix is already registered.
	ErrDuplicateProtectedPath = errors.New("protected path already exists")
	// ErrDuplicateTag is returned when a tag with the same name (case-insensitive) already exists.
	ErrDuplicateTag = errors.New("tag already exists")
	// ErrProtectedPathNotFound is returned when a protected path id does not exist.
	ErrProtectedPathNotFound = errors.New("protected path not found")
	// ErrTagNotFound is returned when a tag id does not exist.
	ErrTagNotFound = errors.New("tag not found")
)

// DefaultTagColor matches the tags.color column default.
const DefaultTagColor = "#f59e0b"

// ProtectedPathRecord mirrors a row of the protected_paths table.
type ProtectedPathRecord struct {
	ID         int64  `json:"id"`
	PathPrefix string `json:"path_prefix"`
	Reason     string `json:"reason"`
	CreatedAt  string `json:"created_at"`
}

// TagRecord mirrors a row of the tags table.
type TagRecord struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func validText(field, v string) error {
	if strings.TrimSpace(v) == "" {
		return fmt.Errorf("%w: %s is required", ErrInvalidRemediationText, field)
	}
	if strings.ContainsRune(v, 0) {
		return fmt.Errorf("%w: %s must not contain NUL", ErrInvalidRemediationText, field)
	}
	return nil
}

func requireAffected(res sql.Result, notFound error) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Protected paths
// ---------------------------------------------------------------------------

// CreateProtectedPath registers a path prefix that remediation must never modify. The prefix is
// stored trimmed; matching semantics (cleaning, symlink resolution, segment boundaries) belong
// to the remediation guard.
func (s *Store) CreateProtectedPath(ctx context.Context, pathPrefix, reason string) (ProtectedPathRecord, error) {
	pathPrefix = strings.TrimSpace(pathPrefix)
	if err := validText("path prefix", pathPrefix); err != nil {
		return ProtectedPathRecord{}, err
	}
	reason = strings.TrimSpace(reason)
	var out ProtectedPathRecord
	err := s.sql.QueryRowContext(ctx, `
		INSERT INTO protected_paths (path_prefix, reason, created_at) VALUES (?, ?, ?)
		RETURNING id, path_prefix, reason, created_at`,
		pathPrefix, reason, time.Now().UTC().Format(timeLayout),
	).Scan(&out.ID, &out.PathPrefix, &out.Reason, &out.CreatedAt)
	if isUniqueViolation(err) {
		return ProtectedPathRecord{}, ErrDuplicateProtectedPath
	}
	if err != nil {
		return ProtectedPathRecord{}, err
	}
	return out, nil
}

// ListProtectedPaths returns every protected path ordered by prefix.
func (s *Store) ListProtectedPaths(ctx context.Context) ([]ProtectedPathRecord, error) {
	rows, err := s.sql.QueryContext(ctx, `
		SELECT id, path_prefix, reason, created_at FROM protected_paths ORDER BY path_prefix ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ProtectedPathRecord, 0)
	for rows.Next() {
		var r ProtectedPathRecord
		if err := rows.Scan(&r.ID, &r.PathPrefix, &r.Reason, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteProtectedPath removes one protected path or returns ErrProtectedPathNotFound.
func (s *Store) DeleteProtectedPath(ctx context.Context, id int64) error {
	res, err := s.sql.ExecContext(ctx, `DELETE FROM protected_paths WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return requireAffected(res, ErrProtectedPathNotFound)
}

// ---------------------------------------------------------------------------
// Virtual tags
// ---------------------------------------------------------------------------

// CreateTag inserts a tag. Names are unique case-insensitively (so "#Keep-Forever" collides with
// "#keep-forever"); an empty color falls back to DefaultTagColor.
func (s *Store) CreateTag(ctx context.Context, name, color string) (TagRecord, error) {
	name = strings.TrimSpace(name)
	if err := validText("tag name", name); err != nil {
		return TagRecord{}, err
	}
	color = strings.TrimSpace(color)
	if color == "" {
		color = DefaultTagColor
	}

	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return TagRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var one int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM tags WHERE name = ? COLLATE NOCASE LIMIT 1`, name).Scan(&one)
	switch {
	case err == nil:
		return TagRecord{}, ErrDuplicateTag
	case !errors.Is(err, sql.ErrNoRows):
		return TagRecord{}, err
	}

	var out TagRecord
	err = tx.QueryRowContext(ctx, `INSERT INTO tags (name, color) VALUES (?, ?) RETURNING id, name, color`,
		name, color).Scan(&out.ID, &out.Name, &out.Color)
	if isUniqueViolation(err) {
		return TagRecord{}, ErrDuplicateTag
	}
	if err != nil {
		return TagRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return TagRecord{}, err
	}
	return out, nil
}

func scanTags(rows *sql.Rows) ([]TagRecord, error) {
	out := make([]TagRecord, 0)
	for rows.Next() {
		var r TagRecord
		if err := rows.Scan(&r.ID, &r.Name, &r.Color); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListTags returns every tag ordered by name.
func (s *Store) ListTags(ctx context.Context) ([]TagRecord, error) {
	rows, err := s.sql.QueryContext(ctx, `SELECT id, name, color FROM tags ORDER BY name COLLATE NOCASE ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTags(rows)
}

// DeleteTag removes a tag (and, by cascade, every file association) or returns ErrTagNotFound.
func (s *Store) DeleteTag(ctx context.Context, id int64) error {
	res, err := s.sql.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return requireAffected(res, ErrTagNotFound)
}

// requireFileAndTag returns ErrFileNotFound / ErrTagNotFound for ids that do not exist.
func requireFileAndTag(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, fileID, tagID int64) error {
	var one int
	if err := q.QueryRowContext(ctx, `SELECT 1 FROM files WHERE id = ?`, fileID).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrFileNotFound
		}
		return err
	}
	if err := q.QueryRowContext(ctx, `SELECT 1 FROM tags WHERE id = ?`, tagID).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTagNotFound
		}
		return err
	}
	return nil
}

// AttachFileTag tags a file. It is idempotent; unknown ids yield ErrFileNotFound or ErrTagNotFound.
func (s *Store) AttachFileTag(ctx context.Context, fileID, tagID int64) error {
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := requireFileAndTag(ctx, tx, fileID, tagID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO file_tags (file_id, tag_id) VALUES (?, ?)`, fileID, tagID); err != nil {
		return err
	}
	return tx.Commit()
}

// DetachFileTag removes a tag from a file. Detaching a tag that is not attached is a no-op;
// unknown ids yield ErrFileNotFound or ErrTagNotFound.
func (s *Store) DetachFileTag(ctx context.Context, fileID, tagID int64) error {
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := requireFileAndTag(ctx, tx, fileID, tagID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM file_tags WHERE file_id = ? AND tag_id = ?`, fileID, tagID); err != nil {
		return err
	}
	return tx.Commit()
}

// ListFileTags returns the tags attached to a file ordered by name, or ErrFileNotFound.
func (s *Store) ListFileTags(ctx context.Context, fileID int64) ([]TagRecord, error) {
	var one int
	if err := s.sql.QueryRowContext(ctx, `SELECT 1 FROM files WHERE id = ?`, fileID).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFileNotFound
		}
		return nil, err
	}
	rows, err := s.sql.QueryContext(ctx, `
		SELECT t.id, t.name, t.color FROM file_tags ft
		JOIN tags t ON t.id = ft.tag_id
		WHERE ft.file_id = ?
		ORDER BY t.name COLLATE NOCASE ASC, t.id ASC`, fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTags(rows)
}

// ListFilesByTag returns every file carrying the named tag (matched case-insensitively), ordered
// by source and rel_path. An unknown tag yields an empty slice.
func (s *Store) ListFilesByTag(ctx context.Context, tagName string) ([]FileRecord, error) {
	tagName = strings.TrimSpace(tagName)
	if tagName == "" {
		return []FileRecord{}, nil
	}
	rows, err := s.sql.QueryContext(ctx, `
		SELECT DISTINCT `+qualifiedFileColumns("f")+` FROM files f
		JOIN file_tags ft ON ft.file_id = f.id
		JOIN tags t ON t.id = ft.tag_id
		WHERE t.name = ? COLLATE NOCASE
		ORDER BY f.source_id ASC, f.rel_path ASC, f.id ASC`, tagName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDedupFileRows(rows)
}

func qualifiedFileColumns(alias string) string {
	cols := strings.Split(fileRecordColumns, ",")
	for i, c := range cols {
		cols[i] = alias + "." + strings.TrimSpace(c)
	}
	return strings.Join(cols, ", ")
}

// ---------------------------------------------------------------------------
// Remediation bookkeeping
// ---------------------------------------------------------------------------

// GetFileByRelPath returns the file indexed at (sourceID, POSIX relPath) or ErrFileNotFound.
func (s *Store) GetFileByRelPath(ctx context.Context, sourceID int64, relPath string) (FileRecord, error) {
	rows, err := s.sql.QueryContext(ctx,
		`SELECT `+fileRecordColumns+` FROM files WHERE source_id = ? AND rel_path = ?`, sourceID, relPath)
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

// DeleteFileByID removes one file row (FTS5, tags and bit-rot events follow via trigger and
// cascade) or returns ErrFileNotFound.
func (s *Store) DeleteFileByID(ctx context.Context, fileID int64) error {
	res, err := s.sql.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, fileID)
	if err != nil {
		return err
	}
	return requireAffected(res, ErrFileNotFound)
}

// UpdateFilePathAfterRename records an on-disk rename of a file within its source: rel_path,
// filename and ext are replaced, ext_mismatch is cleared and updated_at stamped. The files_au
// trigger keeps files_fts in sync. A different row already indexed at newRelPath in the same
// source is reported as an error rather than overwritten.
func (s *Store) UpdateFilePathAfterRename(ctx context.Context, fileID int64, newRelPath, newFilename, newExt string) error {
	if err := validText("new rel_path", newRelPath); err != nil {
		return err
	}
	if err := validText("new filename", newFilename); err != nil {
		return err
	}
	if strings.ContainsRune(newExt, 0) {
		return errors.New("new ext must not contain NUL")
	}
	res, err := s.sql.ExecContext(ctx, `
		UPDATE files SET rel_path = ?, filename = ?, ext = ?, ext_mismatch = 0, updated_at = ?
		WHERE id = ?`,
		newRelPath, newFilename, newExt, time.Now().UTC().Format(timeLayout), fileID)
	if isUniqueViolation(err) {
		return fmt.Errorf("another file is already indexed at %q in this source", newRelPath)
	}
	if err != nil {
		return err
	}
	return requireAffected(res, ErrFileNotFound)
}
