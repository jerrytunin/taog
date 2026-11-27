package db

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenWALAndSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, err := Open(filepath.Join(t.TempDir(), "taog.db"))
	if err != nil {
		t.Fatalf("Open() failed: %v", err)
	}
	defer store.Close()

	mode, err := store.JournalMode(ctx)
	if err != nil {
		t.Fatalf("JournalMode() failed: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("expected WAL journal mode, got %q", mode)
	}

	created, err := store.CreateSource(ctx, CreateSourceInput{
		Name:         "unraid-isos",
		Host:         "unraid.lan",
		RootPath:     "/mnt/isos",
		CronSchedule: "0 2 * * *",
	})
	if err != nil {
		t.Fatalf("CreateSource() failed: %v", err)
	}
	if created.ID == 0 || !created.Enabled || created.IOConcurrency != 2 {
		t.Fatalf("unexpected source fields: %+v", created)
	}

	if _, err := store.CreateSource(ctx, CreateSourceInput{
		Name:     "unraid-isos",
		Host:     "unraid.lan",
		RootPath: "/mnt/isos",
	}); !errors.Is(err, ErrDuplicateSource) {
		t.Fatalf("expected ErrDuplicateSource, got %v", err)
	}

	list, err := store.ListSources(ctx)
	if err != nil {
		t.Fatalf("ListSources() failed: %v", err)
	}
	if len(list) != 1 || list[0].Name != "unraid-isos" {
		t.Fatalf("unexpected source list: %+v", list)
	}
}

func TestFTS5TriggerSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, err := Open(filepath.Join(t.TempDir(), "fts.db"))
	if err != nil {
		t.Fatalf("Open() failed: %v", err)
	}
	defer store.Close()

	src, err := store.CreateSource(ctx, CreateSourceInput{
		Name:     "manuals",
		Host:     "docker-vm.local",
		RootPath: "/mnt/nas/manuals",
	})
	if err != nil {
		t.Fatalf("CreateSource() failed: %v", err)
	}

	res, err := store.sql.ExecContext(ctx, `
		INSERT INTO files (source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode, extracted_text)
		VALUES (?, 'ecu/bosch_me7.pdf', 'bosch_me7.pdf', 'pdf', 4096, 1700000000, 1, 9001, 'ignition timing map checksum')
	`, src.ID)
	if err != nil {
		t.Fatalf("insert file failed: %v", err)
	}
	fileID, _ := res.LastInsertId()

	var matched int
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'checksum'`).Scan(&matched); err != nil {
		t.Fatalf("FTS5 match after insert failed: %v", err)
	}
	if matched != 1 {
		t.Fatalf("expected 1 FTS5 match after insert, got %d", matched)
	}

	if _, err := store.sql.ExecContext(ctx, `UPDATE files SET extracted_text = 'fuel rail calibration' WHERE id = ?`, fileID); err != nil {
		t.Fatalf("update file failed: %v", err)
	}
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'checksum'`).Scan(&matched); err != nil {
		t.Fatalf("FTS5 match old token failed: %v", err)
	}
	if matched != 0 {
		t.Fatalf("expected 0 FTS5 matches for old token after update, got %d", matched)
	}
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'calibration'`).Scan(&matched); err != nil {
		t.Fatalf("FTS5 match new token failed: %v", err)
	}
	if matched != 1 {
		t.Fatalf("expected 1 FTS5 match for new token after update, got %d", matched)
	}

	if _, err := store.sql.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, fileID); err != nil {
		t.Fatalf("delete file failed: %v", err)
	}
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'calibration'`).Scan(&matched); err != nil {
		t.Fatalf("FTS5 match after delete failed: %v", err)
	}
	if matched != 0 {
		t.Fatalf("expected 0 FTS5 matches after delete, got %d", matched)
	}

	stats, err := store.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.SourceCount != 1 || stats.FileCount != 0 {
		t.Fatalf("unexpected stats after delete: %+v", stats)
	}
}
