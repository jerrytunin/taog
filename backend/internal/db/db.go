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
	sql *sql.DB
	ro  *sql.DB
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
		if _, err := conn.Exec(schemaSQL); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("apply schema: %w", err)
		}
		return &Store{sql: conn, ro: conn}, nil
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
	if _, err := conn.Exec(schemaSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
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

	return &Store{sql: conn, ro: ro}, nil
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
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var out Stats
	query := `
		SELECT
			(SELECT COUNT(*) FROM sources),
			(SELECT COUNT(*) FROM files),
			(SELECT COALESCE(SUM(size_bytes), 0) FROM files),
			(SELECT COUNT(*) FROM protected_paths),
			(SELECT COUNT(*) FROM bitrot_events WHERE status != 'healed')
	`
	if err := s.ro.QueryRowContext(ctx, query).Scan(
		&out.SourceCount,
		&out.FileCount,
		&out.TotalBytes,
		&out.ProtectedPathCount,
		&out.BitRotOpenCount,
	); err != nil {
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
