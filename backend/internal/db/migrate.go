package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

// MigrateTextsResult summarizes a legacy inline extracted_text compaction run.
type MigrateTextsResult struct {
	AlreadySplit bool          `json:"already_split"`
	FilesCopied  int64         `json:"files_copied"`
	TextsCopied  int64         `json:"texts_copied"`
	BytesBefore  int64         `json:"bytes_before"`
	BytesAfter   int64         `json:"bytes_after"`
	BackupPath   string        `json:"backup_path,omitempty"`
	Elapsed      time.Duration `json:"elapsed"`
}

func dbFileSizeWithWAL(path string) int64 {
	var total int64
	for _, p := range []string{path, path + "-wal"} {
		if st, err := os.Stat(p); err == nil {
			total += st.Size()
		}
	}
	return total
}

func removeSQLiteFiles(path string) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(path + suffix)
	}
}

func countTableRows(ctx context.Context, conn *sql.DB, qualifiedTable string) (int64, error) {
	var n int64
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+qualifiedTable).Scan(&n); err != nil {
		return 0, fmt.Errorf("count %s: %w", qualifiedTable, err)
	}
	return n, nil
}

// MigrateExtractedText rebuilds a legacy database whose files table stores extracted_text inline
// into a compacted shadow database with extracted_text split into file_texts, verifies parity and
// FTS5 integrity, and atomically swaps the file into place while keeping dbPath.legacy.bak.
func MigrateExtractedText(ctx context.Context, dbPath string) (MigrateTextsResult, error) {
	start := time.Now()
	if dbPath == "" || isMemoryPath(dbPath) {
		return MigrateTextsResult{}, errors.New("a file-backed database path is required")
	}

	bytesBefore := dbFileSizeWithWAL(dbPath)
	legacyConn, err := sql.Open("sqlite", sqliteDSN(dbPath, false))
	if err != nil {
		return MigrateTextsResult{}, fmt.Errorf("open legacy db: %w", err)
	}
	legacyConn.SetMaxOpenConns(1)

	tableExists, colExists, err := hasTableColumn(legacyConn, "files", "extracted_text")
	if err != nil {
		_ = legacyConn.Close()
		return MigrateTextsResult{}, fmt.Errorf("inspect legacy schema: %w", err)
	}
	if !tableExists || !colExists {
		_ = legacyConn.Close()
		return MigrateTextsResult{
			AlreadySplit: true,
			BytesBefore:  bytesBefore,
			BytesAfter:   bytesBefore,
			Elapsed:      time.Since(start),
		}, nil
	}

	log.Printf("migrate-texts: checkpointing WAL on %s", dbPath)
	if _, err := legacyConn.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`); err != nil {
		_ = legacyConn.Close()
		return MigrateTextsResult{}, fmt.Errorf("checkpoint legacy WAL: %w", err)
	}
	if err := legacyConn.Close(); err != nil {
		return MigrateTextsResult{}, fmt.Errorf("close legacy db: %w", err)
	}

	absLegacy, err := filepath.Abs(dbPath)
	if err != nil {
		return MigrateTextsResult{}, fmt.Errorf("resolve db path: %w", err)
	}
	tmpPath := absLegacy + ".split.tmp"
	removeSQLiteFiles(tmpPath)

	tmpConn, err := sql.Open("sqlite", tmpPath)
	if err != nil {
		return MigrateTextsResult{}, fmt.Errorf("open shadow db: %w", err)
	}
	tmpConn.SetMaxOpenConns(1)
	cleanupTmp := func() {
		_ = tmpConn.Close()
		removeSQLiteFiles(tmpPath)
	}

	for _, p := range []string{
		"PRAGMA journal_mode=OFF;",
		"PRAGMA synchronous=OFF;",
		"PRAGMA foreign_keys=OFF;",
		"PRAGMA temp_store=MEMORY;",
		"PRAGMA cache_size=-262144;",
	} {
		if _, err := tmpConn.ExecContext(ctx, p); err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("shadow %s: %w", p, err)
		}
	}

	if _, err := tmpConn.ExecContext(ctx, schemaSQL); err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("init shadow schema: %w", err)
	}

	// Drop secondary indexes and insert triggers during bulk load so SQLite builds indexes once sorted
	// and avoids mutating FTS5 row-by-row before the final rebuild.
	for _, stmt := range []string{
		"DROP INDEX IF EXISTS idx_files_size",
		"DROP INDEX IF EXISTS idx_files_blake3",
		"DROP INDEX IF EXISTS idx_files_dev_inode",
		"DROP INDEX IF EXISTS idx_files_source_mtime",
		"DROP INDEX IF EXISTS idx_files_source_meta",
		"DROP INDEX IF EXISTS idx_files_health_issues",
		"DROP INDEX IF EXISTS idx_files_phash_ready",
		"DROP INDEX IF EXISTS idx_files_audio",
		"DROP INDEX IF EXISTS idx_files_blake3_present",
		"DROP INDEX IF EXISTS idx_files_dedup_size",
		"DROP TRIGGER IF EXISTS files_ai",
		"DROP TRIGGER IF EXISTS file_texts_ai",
	} {
		if _, err := tmpConn.ExecContext(ctx, stmt); err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("drop temp object %q: %w", stmt, err)
		}
	}

	log.Printf("migrate-texts: attaching %s", absLegacy)
	if _, err := tmpConn.ExecContext(ctx, `ATTACH DATABASE ? AS legacy`, absLegacy); err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("attach legacy db: %w", err)
	}

	copies := []struct {
		label string
		sql   string
	}{
		{"sources", `INSERT INTO main.sources (id, name, host, root_path, enabled, io_concurrency, cron_schedule, last_scan_at, created_at)
			SELECT id, name, host, root_path, enabled, io_concurrency, cron_schedule, last_scan_at, created_at FROM legacy.sources ORDER BY id`},
		{"files", `INSERT INTO main.files (id, source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode, magic_mime, ext_mismatch, is_corrupt, partial_hash, blake3_hash, phash, thumb_path, updated_at)
			SELECT id, source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode, magic_mime, ext_mismatch, is_corrupt, partial_hash, blake3_hash, phash, thumb_path, updated_at FROM legacy.files ORDER BY id`},
		{"file_texts", `INSERT INTO main.file_texts (file_id, extracted_text)
			SELECT id, extracted_text FROM legacy.files WHERE extracted_text != '' ORDER BY id`},
		{"dir_merkle", `INSERT INTO main.dir_merkle (id, source_id, dir_path, merkle_hash, file_count, total_bytes, updated_at)
			SELECT id, source_id, dir_path, merkle_hash, file_count, total_bytes, updated_at FROM legacy.dir_merkle ORDER BY id`},
		{"snapshots", `INSERT INTO main.snapshots (id, source_id, dir_path, total_bytes, file_count, captured_at)
			SELECT id, source_id, dir_path, total_bytes, file_count, captured_at FROM legacy.snapshots ORDER BY id`},
		{"tags", `INSERT INTO main.tags (id, name, color)
			SELECT id, name, color FROM legacy.tags ORDER BY id`},
		{"file_tags", `INSERT INTO main.file_tags (file_id, tag_id)
			SELECT file_id, tag_id FROM legacy.file_tags`},
		{"protected_paths", `INSERT INTO main.protected_paths (id, path_prefix, reason, created_at)
			SELECT id, path_prefix, reason, created_at FROM legacy.protected_paths ORDER BY id`},
		{"bitrot_events", `INSERT INTO main.bitrot_events (id, file_id, expected_blake3, actual_blake3, detected_at, healed_at, healed_from_file_id, status)
			SELECT id, file_id, expected_blake3, actual_blake3, detected_at, healed_at, healed_from_file_id, status FROM legacy.bitrot_events ORDER BY id`},
	}

	for _, step := range copies {
		stepStart := time.Now()
		log.Printf("migrate-texts: copying %s", step.label)
		if _, err := tmpConn.ExecContext(ctx, step.sql); err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("copy %s: %w", step.label, err)
		}
		log.Printf("migrate-texts: copied %s in %s", step.label, time.Since(stepStart).Round(time.Millisecond))
	}

	parityTables := []string{"sources", "files", "dir_merkle", "snapshots", "tags", "file_tags", "protected_paths", "bitrot_events"}
	var filesCopied int64
	for _, tbl := range parityTables {
		want, err := countTableRows(ctx, tmpConn, "legacy."+tbl)
		if err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, err
		}
		got, err := countTableRows(ctx, tmpConn, "main."+tbl)
		if err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, err
		}
		if got != want {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("row count mismatch for %s: main=%d legacy=%d", tbl, got, want)
		}
		if tbl == "files" {
			filesCopied = got
		}
	}

	var wantTexts, gotTexts int64
	if err := tmpConn.QueryRowContext(ctx, `SELECT COUNT(*) FROM legacy.files WHERE extracted_text != ''`).Scan(&wantTexts); err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("count legacy non-empty texts: %w", err)
	}
	gotTexts, err = countTableRows(ctx, tmpConn, "main.file_texts")
	if err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, err
	}
	if gotTexts != wantTexts {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("row count mismatch for file_texts: main=%d legacy=%d", gotTexts, wantTexts)
	}

	if _, err := tmpConn.ExecContext(ctx, `DETACH DATABASE legacy`); err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("detach legacy db: %w", err)
	}

	idxStart := time.Now()
	log.Printf("migrate-texts: building indexes and restoring triggers")
	if _, err := tmpConn.ExecContext(ctx, schemaSQL); err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("rebuild shadow indexes/triggers: %w", err)
	}
	log.Printf("migrate-texts: indexes built in %s", time.Since(idxStart).Round(time.Millisecond))

	ftsStart := time.Now()
	log.Printf("migrate-texts: rebuilding FTS5 index")
	if _, err := tmpConn.ExecContext(ctx, `INSERT INTO main.files_fts(files_fts) VALUES('rebuild')`); err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("rebuild FTS5: %w", err)
	}
	log.Printf("migrate-texts: FTS5 rebuilt in %s", time.Since(ftsStart).Round(time.Millisecond))

	log.Printf("migrate-texts: verifying FTS5 and foreign-key integrity")
	if _, err := tmpConn.ExecContext(ctx, `INSERT INTO main.files_fts(files_fts) VALUES('integrity-check')`); err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("FTS5 integrity-check failed: %w", err)
	}
	fkRows, err := tmpConn.QueryContext(ctx, `PRAGMA foreign_key_check;`)
	if err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("foreign_key_check: %w", err)
	}
	hasFKError := fkRows.Next()
	_ = fkRows.Close()
	if hasFKError {
		cleanupTmp()
		return MigrateTextsResult{}, errors.New("foreign_key_check reported violations in shadow db")
	}

	for _, p := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA wal_checkpoint(TRUNCATE);",
	} {
		if _, err := tmpConn.ExecContext(ctx, p); err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("finalize shadow %s: %w", p, err)
		}
	}
	if err := tmpConn.Close(); err != nil {
		removeSQLiteFiles(tmpPath)
		return MigrateTextsResult{}, fmt.Errorf("close shadow db: %w", err)
	}

	bakPath := absLegacy + ".legacy.bak"
	_ = os.Remove(bakPath)
	if err := os.Rename(absLegacy, bakPath); err != nil {
		removeSQLiteFiles(tmpPath)
		return MigrateTextsResult{}, fmt.Errorf("backup legacy db: %w", err)
	}
	_ = os.Remove(absLegacy + "-wal")
	_ = os.Remove(absLegacy + "-shm")
	if err := os.Rename(tmpPath, absLegacy); err != nil {
		_ = os.Rename(bakPath, absLegacy)
		removeSQLiteFiles(tmpPath)
		return MigrateTextsResult{}, fmt.Errorf("swap compacted db into place: %w", err)
	}
	_ = os.Remove(tmpPath + "-wal")
	_ = os.Remove(tmpPath + "-shm")

	bytesAfter := dbFileSizeWithWAL(absLegacy)
	return MigrateTextsResult{
		FilesCopied: filesCopied,
		TextsCopied: gotTexts,
		BytesBefore: bytesBefore,
		BytesAfter:  bytesAfter,
		BackupPath:  bakPath,
		Elapsed:     time.Since(start),
	}, nil
}
