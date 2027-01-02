package db

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// ErrDuplicateSource is returned when creating a source with an already registered name.
var ErrDuplicateSource = errors.New("source name already exists")

// Store wraps the SQLite WAL + FTS5 database handles (single writer + pooled read-only readers).
type Store struct {
	sql        *sql.DB
	ro         *sql.DB
	inlineText bool
}

// HasInlineExtractedText reports whether the opened DB still uses the legacy inline files.extracted_text column.
func (s *Store) HasInlineExtractedText() bool {
	return s != nil && s.inlineText
}

// Source represents a configured storage root (NAS share or mounted host path).
type Source struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Host          string  `json:"host"`
	RootPath      string  `json:"root_path"`
	Enabled       bool    `json:"enabled"`
	IOConcurrency int     `json:"io_concurrency"`
	CronSchedule  string  `json:"cron_schedule"`
	LastScanAt    *string `json:"last_scan_at"`
	CreatedAt     string  `json:"created_at"`
}

// CreateSourceInput defines parameters to register a new scan source.
type CreateSourceInput struct {
	Name          string `json:"name"`
	Host          string `json:"host"`
	RootPath      string `json:"root_path"`
	IOConcurrency int    `json:"io_concurrency"`
	CronSchedule  string `json:"cron_schedule"`
}

// UpdateSourceInput defines mutable fields for an existing scan source.
type UpdateSourceInput struct {
	Name          *string `json:"name"`
	Host          *string `json:"host"`
	RootPath      *string `json:"root_path"`
	Enabled       *bool   `json:"enabled"`
	IOConcurrency *int    `json:"io_concurrency"`
	CronSchedule  *string `json:"cron_schedule"`
}

// Stats summarizes indexed storage counts and integrity health.
type Stats struct {
	SourceCount        int64 `json:"source_count"`
	FileCount          int64 `json:"file_count"`
	TotalBytes         int64 `json:"total_bytes"`
	ProtectedPathCount int64 `json:"protected_path_count"`
	BitRotOpenCount    int64 `json:"bitrot_open_count"`
}

func isMemoryPath(path string) bool {
	return path == ":memory:" || strings.HasPrefix(path, "file::memory:")
}

func sqliteDSN(path string, readOnly bool) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	if readOnly {
		return path + sep + "_busy_timeout=30000&_query_only=1&_pragma=temp_store(MEMORY)&_pragma=cache_size(-32768)"
	}
	return path + sep + "_busy_timeout=30000&_journal_mode=WAL&_synchronous=NORMAL&_foreign_keys=ON&_pragma=temp_store(MEMORY)&_pragma=cache_size(-65536)"
}

// Open initializes the SQLite database in WAL mode and ensures all schema tables exist.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("database path is required")
	}
	if isMemoryPath(path) {
		conn, err := sql.Open("sqlite", path)
		if err != nil {
			return nil, fmt.Errorf("open sqlite: %w", err)
		}
		conn.SetMaxOpenConns(1)
		if err := configurePragmas(conn); err != nil {
			_ = conn.Close()
			return nil, err
		}
		inlineText, err := initSchema(conn)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		return &Store{sql: conn, ro: conn, inlineText: inlineText}, nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create db directory: %w", err)
	}

	conn, err := sql.Open("sqlite", sqliteDSN(path, false))
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single writer connection prevents SQLITE_BUSY across concurrent writes in SQLite WAL.
	conn.SetMaxOpenConns(1)

	if err := configurePragmas(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	inlineText, err := initSchema(conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	ro, err := sql.Open("sqlite", sqliteDSN(path, true))
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("open sqlite reader: %w", err)
	}
	ro.SetMaxOpenConns(16)
	ro.SetMaxIdleConns(4)
	if err := ro.Ping(); err != nil {
		_ = ro.Close()
		_ = conn.Close()
		return nil, fmt.Errorf("ping sqlite reader: %w", err)
	}

	return &Store{sql: conn, ro: ro, inlineText: inlineText}, nil
}

const legacyEnsureIndexesSQL = `
CREATE TABLE IF NOT EXISTS sources (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    host TEXT NOT NULL,
    root_path TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    io_concurrency INTEGER NOT NULL DEFAULT 2,
    cron_schedule TEXT NOT NULL DEFAULT '',
    last_scan_at TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_files_size ON files(size_bytes);
CREATE INDEX IF NOT EXISTS idx_files_blake3 ON files(blake3_hash);
CREATE INDEX IF NOT EXISTS idx_files_dev_inode ON files(device_id, inode);
CREATE INDEX IF NOT EXISTS idx_files_source_mtime ON files(source_id, mtime_ns);
CREATE INDEX IF NOT EXISTS idx_files_source_meta
    ON files(source_id, rel_path, size_bytes, mtime_ns, device_id, inode);
CREATE INDEX IF NOT EXISTS idx_files_health_issues
    ON files(source_id, rel_path)
    WHERE is_corrupt = 1 OR ext_mismatch = 1;
CREATE INDEX IF NOT EXISTS idx_files_phash_ready
    ON files(id, source_id)
    WHERE is_corrupt = 0 AND phash IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_files_audio
    ON files(id, source_id)
    WHERE is_corrupt = 0 AND magic_mime LIKE 'audio/%';
CREATE INDEX IF NOT EXISTS idx_files_blake3_present
    ON files(source_id, rel_path)
    WHERE is_corrupt = 0 AND blake3_hash != '';
CREATE INDEX IF NOT EXISTS idx_files_dedup_size
    ON files(size_bytes, source_id)
    WHERE is_corrupt = 0 AND size_bytes > 0;
CREATE TABLE IF NOT EXISTS dir_merkle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    dir_path TEXT NOT NULL,
    merkle_hash TEXT NOT NULL,
    file_count INTEGER NOT NULL DEFAULT 0,
    total_bytes INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(source_id, dir_path)
);
CREATE INDEX IF NOT EXISTS idx_dir_merkle_hash ON dir_merkle(merkle_hash);
CREATE TABLE IF NOT EXISTS snapshots (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    dir_path TEXT NOT NULL,
    total_bytes INTEGER NOT NULL DEFAULT 0,
    file_count INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_snapshots_source_dir_time ON snapshots(source_id, dir_path, captured_at);
CREATE TABLE IF NOT EXISTS tags (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    color TEXT NOT NULL DEFAULT '#f59e0b'
);
CREATE TABLE IF NOT EXISTS file_tags (
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY(file_id, tag_id)
);
CREATE TABLE IF NOT EXISTS protected_paths (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    path_prefix TEXT NOT NULL UNIQUE,
    reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE TABLE IF NOT EXISTS bitrot_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    expected_blake3 TEXT NOT NULL,
    actual_blake3 TEXT NOT NULL,
    detected_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    healed_at TEXT,
    healed_from_file_id INTEGER REFERENCES files(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'detected'
);
`

func hasTableColumn(conn *sql.DB, table, column string) (tableExists bool, colExists bool, err error) {
	rows, err := conn.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, false, err
	}
	defer rows.Close()

	for rows.Next() {
		tableExists = true
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return false, false, err
		}
		if strings.EqualFold(name, column) {
			colExists = true
		}
	}
	return tableExists, colExists, rows.Err()
}

func initSchema(conn *sql.DB) (bool, error) {
	tableExists, colExists, err := hasTableColumn(conn, "files", "extracted_text")
	if err != nil {
		return false, fmt.Errorf("inspect files table: %w", err)
	}
	if tableExists && colExists {
		// Never run schemaSQL on an unmigrated DB or split triggers would mix with legacy triggers.
		if _, err := conn.Exec(legacyEnsureIndexesSQL); err != nil {
			return false, fmt.Errorf("ensure legacy indexes: %w", err)
		}
		return true, nil
	}
	if _, err := conn.Exec(schemaSQL); err != nil {
		return false, fmt.Errorf("apply schema: %w", err)
	}
	return false, nil
}

func configurePragmas(conn *sql.DB) error {
	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=30000;",
	}
	for _, p := range pragmas {
		if _, err := conn.Exec(p); err != nil {
			return fmt.Errorf("exec %s: %w", p, err)
		}
	}
	return nil
}

// Close releases the underlying SQLite connections.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var roErr, sqlErr error
	if s.ro != nil && s.ro != s.sql {
		roErr = s.ro.Close()
	}
	if s.sql != nil {
		sqlErr = s.sql.Close()
	}
	return errors.Join(roErr, sqlErr)
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	return s.ro.PingContext(ctx)
}

// JournalMode returns the active SQLite journal mode.
func (s *Store) JournalMode(ctx context.Context) (string, error) {
	var mode string
	if err := s.ro.QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&mode); err != nil {
		return "", err
	}
	return mode, nil
}

// Stats returns aggregate counts across sources, files, protected paths, and open bit-rot alerts.
// Uses a single covering-index pass over files (idx_files_size) for COUNT(*) and SUM(size_bytes).
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var out Stats
	if err := s.ro.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM files`).
		Scan(&out.FileCount, &out.TotalBytes); err != nil {
		return Stats{}, err
	}
	if err := s.ro.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM sources),
			(SELECT COUNT(*) FROM protected_paths),
			(SELECT COUNT(*) FROM bitrot_events WHERE status != 'healed')
	`).Scan(&out.SourceCount, &out.ProtectedPathCount, &out.BitRotOpenCount); err != nil {
		return Stats{}, err
	}
	return out, nil
}

// ListSources returns all configured scan sources ordered by name.
func (s *Store) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := s.ro.QueryContext(ctx, `
		SELECT id, name, host, root_path, enabled, io_concurrency, cron_schedule, last_scan_at, created_at
		FROM sources
		ORDER BY name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	sources := make([]Source, 0)
	for rows.Next() {
		var item Source
		var enabled int
		if err := rows.Scan(
			&item.ID,
			&item.Name,
			&item.Host,
			&item.RootPath,
			&enabled,
			&item.IOConcurrency,
			&item.CronSchedule,
			&item.LastScanAt,
			&item.CreatedAt,
		); err != nil {
			return nil, err
		}
		item.Enabled = enabled == 1
		sources = append(sources, item)
	}
	return sources, rows.Err()
}

// CreateSource inserts a new scan source and returns the persisted record.
func (s *Store) CreateSource(ctx context.Context, input CreateSourceInput) (Source, error) {
	concurrency := input.IOConcurrency
	if concurrency < 1 {
		concurrency = 2
	}

	res, err := s.sql.ExecContext(ctx, `
		INSERT INTO sources (name, host, root_path, io_concurrency, cron_schedule)
		VALUES (?, ?, ?, ?, ?)
	`, input.Name, input.Host, input.RootPath, concurrency, input.CronSchedule)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return Source{}, ErrDuplicateSource
		}
		return Source{}, err
	}

	id, err := res.LastInsertId()
	if err != nil {
		return Source{}, err
	}

	var out Source
	var enabled int
	err = s.sql.QueryRowContext(ctx, `
		SELECT id, name, host, root_path, enabled, io_concurrency, cron_schedule, last_scan_at, created_at
		FROM sources
		WHERE id = ?
	`, id).Scan(
		&out.ID,
		&out.Name,
		&out.Host,
		&out.RootPath,
		&enabled,
		&out.IOConcurrency,
		&out.CronSchedule,
		&out.LastScanAt,
		&out.CreatedAt,
	)
	if err != nil {
		return Source{}, err
	}
	out.Enabled = enabled == 1
	return out, nil
}

// UpdateSource applies partial mutations to an existing source and returns the updated row.
func (s *Store) UpdateSource(ctx context.Context, id int64, input UpdateSourceInput) (Source, error) {
	current, err := s.GetSource(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if input.Name != nil {
		current.Name = strings.TrimSpace(*input.Name)
	}
	if input.Host != nil {
		current.Host = strings.TrimSpace(*input.Host)
	}
	if input.RootPath != nil {
		current.RootPath = strings.TrimSpace(*input.RootPath)
	}
	if input.Enabled != nil {
		current.Enabled = *input.Enabled
	}
	if input.IOConcurrency != nil {
		current.IOConcurrency = *input.IOConcurrency
	}
	if input.CronSchedule != nil {
		current.CronSchedule = strings.TrimSpace(*input.CronSchedule)
	}
	if current.Name == "" || current.Host == "" || current.RootPath == "" {
		return Source{}, errors.New("name, host, and root_path are required")
	}
	if current.IOConcurrency < 1 {
		return Source{}, errors.New("io_concurrency must be at least 1")
	}

	_, err = s.sql.ExecContext(ctx, `
		UPDATE sources
		SET name = ?, host = ?, root_path = ?, enabled = ?, io_concurrency = ?, cron_schedule = ?
		WHERE id = ?
	`, current.Name, current.Host, current.RootPath, boolInt(current.Enabled), current.IOConcurrency, current.CronSchedule, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return Source{}, ErrDuplicateSource
		}
		return Source{}, err
	}
	return s.GetSource(ctx, id)
}

// DeleteSource removes a source and deletes its files in 500-row batches so FTS5 delete triggers
// never hold a long write lock on multi-hundred-thousand-file shares.
func (s *Store) DeleteSource(ctx context.Context, id int64) error {
	if _, err := s.GetSource(ctx, id); err != nil {
		return err
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT id FROM files WHERE source_id = ?`, id)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var fileID int64
		if err := rows.Scan(&fileID); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, fileID)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	for start := 0; start < len(ids); start += deleteBatchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := start + deleteBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		if _, err := s.deleteFileBatch(ctx, id, ids[start:end]); err != nil {
			return err
		}
	}

	res, err := s.sql.ExecContext(ctx, `DELETE FROM sources WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return requireAffected(res, ErrSourceNotFound)
}
