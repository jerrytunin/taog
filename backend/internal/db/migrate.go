package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"
)

const (
	prefetchBufferBytes = 16 << 20  // 16 MiB sequential read chunks
	prefetchLogInterval = 4 << 30   // log every 4 GiB
	prefetchLogMinBytes = 64 << 20  // skip noisy prefetch logs for small test DBs
	streamBatchSize     = 10000     // commit every 10k rows during single-pass stream
	streamLogInterval   = 50000     // log every 50k streamed rows
	fullFTSCheckMaxSize = 256 << 20 // full FTS5 integrity-check up to 256 MiB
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

func prefetchToPageCache(ctx context.Context, path string, totalBytes int64) {
	f, err := os.Open(path)
	if err != nil {
		log.Printf("migrate-texts: warning: prefetch open failed: %v", err)
		return
	}
	defer f.Close()

	start := time.Now()
	buf := make([]byte, prefetchBufferBytes)
	var readTotal int64
	nextLog := int64(prefetchLogInterval)
	shouldLog := totalBytes >= prefetchLogMinBytes

	for {
		if err := ctx.Err(); err != nil {
			return
		}
		n, rerr := f.Read(buf)
		readTotal += int64(n)
		if shouldLog && readTotal >= nextLog {
			log.Printf("migrate-texts: prefetched %.1f / %.1f GiB into OS page cache",
				float64(readTotal)/(1<<30), float64(totalBytes)/(1<<30))
			nextLog += prefetchLogInterval
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			log.Printf("migrate-texts: warning: prefetch read error at %d bytes: %v", readTotal, rerr)
			return
		}
	}
	if shouldLog {
		elapsed := time.Since(start)
		mbps := 0.0
		if elapsed > 0 {
			mbps = (float64(readTotal) / (1 << 20)) / elapsed.Seconds()
		}
		log.Printf("migrate-texts: prefetched %.1f GiB in %s (%.0f MiB/s)",
			float64(readTotal)/(1<<30), elapsed.Round(time.Millisecond), mbps)
	}
}

func copyFTSShadowTables(ctx context.Context, conn *sql.DB) bool {
	start := time.Now()
	log.Printf("migrate-texts: copying FTS5 shadow tables")
	stmts := []string{
		`DELETE FROM main.files_fts_data`,
		`DELETE FROM main.files_fts_idx`,
		`DELETE FROM main.files_fts_docsize`,
		`DELETE FROM main.files_fts_config`,
		`INSERT INTO main.files_fts_config (k, v) SELECT k, v FROM legacy.files_fts_config`,
		`INSERT INTO main.files_fts_data (id, block) SELECT id, block FROM legacy.files_fts_data ORDER BY id`,
		`INSERT INTO main.files_fts_idx (segid, term, pgno) SELECT segid, term, pgno FROM legacy.files_fts_idx`,
		`INSERT INTO main.files_fts_docsize (id, sz) SELECT id, sz FROM legacy.files_fts_docsize ORDER BY id`,
	}
	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			log.Printf("migrate-texts: warning: FTS5 shadow copy failed (%v); will rebuild FTS5", err)
			return false
		}
	}
	for _, tbl := range []string{"files_fts_data", "files_fts_docsize"} {
		want, err := countTableRows(ctx, conn, "legacy."+tbl)
		if err != nil {
			log.Printf("migrate-texts: warning: count legacy.%s failed (%v); will rebuild FTS5", tbl, err)
			return false
		}
		got, err := countTableRows(ctx, conn, "main."+tbl)
		if err != nil || got != want {
			log.Printf("migrate-texts: warning: FTS5 shadow count mismatch for %s (main=%d legacy=%d err=%v); will rebuild FTS5", tbl, got, want, err)
			return false
		}
	}
	log.Printf("migrate-texts: copied FTS5 shadow tables in %s", time.Since(start).Round(time.Millisecond))
	return true
}

func streamLegacyFiles(ctx context.Context, legacyPath string, dst *sql.DB, wantFiles int64) (filesCopied, textsCopied int64, err error) {
	readConn, err := sql.Open("sqlite", sqliteDSN(legacyPath, true))
	if err != nil {
		return 0, 0, fmt.Errorf("open legacy db read-only: %w", err)
	}
	readConn.SetMaxOpenConns(1)
	defer readConn.Close()

	start := time.Now()
	log.Printf("migrate-texts: streaming %d files in single pass", wantFiles)

	rows, err := readConn.QueryContext(ctx, `
		SELECT id, source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode,
		       magic_mime, ext_mismatch, is_corrupt, partial_hash, blake3_hash, phash, thumb_path,
		       extracted_text, updated_at
		FROM files
		ORDER BY id`)
	if err != nil {
		return 0, 0, fmt.Errorf("query legacy files: %w", err)
	}
	defer rows.Close()

	const insertFileSQL = `
		INSERT INTO files (
			id, source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode,
			magic_mime, ext_mismatch, is_corrupt, partial_hash, blake3_hash, phash, thumb_path, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	const insertTextSQL = `INSERT INTO file_texts (file_id, extracted_text) VALUES (?, ?)`

	var tx *sql.Tx
	var fileStmt, textStmt *sql.Stmt
	inBatch := 0

	beginBatch := func() error {
		var berr error
		tx, berr = dst.BeginTx(ctx, nil)
		if berr != nil {
			return berr
		}
		fileStmt, berr = tx.PrepareContext(ctx, insertFileSQL)
		if berr != nil {
			_ = tx.Rollback()
			tx = nil
			return berr
		}
		textStmt, berr = tx.PrepareContext(ctx, insertTextSQL)
		if berr != nil {
			_ = fileStmt.Close()
			fileStmt = nil
			_ = tx.Rollback()
			tx = nil
			return berr
		}
		inBatch = 0
		return nil
	}
	commitBatch := func() error {
		if tx == nil {
			return nil
		}
		_ = fileStmt.Close()
		fileStmt = nil
		_ = textStmt.Close()
		textStmt = nil
		cerr := tx.Commit()
		tx = nil
		inBatch = 0
		return cerr
	}
	defer func() {
		if fileStmt != nil {
			_ = fileStmt.Close()
		}
		if textStmt != nil {
			_ = textStmt.Close()
		}
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	if err := beginBatch(); err != nil {
		return 0, 0, fmt.Errorf("begin batch: %w", err)
	}

	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return filesCopied, textsCopied, err
		}
		var (
			id, sourceID, sizeBytes, mtimeNS, deviceID, inode int64
			extMismatch, isCorrupt                            int
			phash                                             sql.NullInt64
			relPath, filename, ext, magicMime                 string
			partialHash, blake3Hash, thumbPath                string
			extractedText, updatedAt                          string
		)
		if err := rows.Scan(
			&id, &sourceID, &relPath, &filename, &ext, &sizeBytes, &mtimeNS, &deviceID, &inode,
			&magicMime, &extMismatch, &isCorrupt, &partialHash, &blake3Hash, &phash, &thumbPath,
			&extractedText, &updatedAt,
		); err != nil {
			return filesCopied, textsCopied, fmt.Errorf("scan legacy file %d: %w", id, err)
		}
		var phashArg any
		if phash.Valid {
			phashArg = phash.Int64
		}
		if _, err := fileStmt.ExecContext(ctx,
			id, sourceID, relPath, filename, ext, sizeBytes, mtimeNS, deviceID, inode,
			magicMime, extMismatch, isCorrupt, partialHash, blake3Hash, phashArg, thumbPath, updatedAt,
		); err != nil {
			return filesCopied, textsCopied, fmt.Errorf("insert file %d: %w", id, err)
		}
		filesCopied++
		if extractedText != "" {
			if _, err := textStmt.ExecContext(ctx, id, extractedText); err != nil {
				return filesCopied, textsCopied, fmt.Errorf("insert file_text %d: %w", id, err)
			}
			textsCopied++
		}
		inBatch++
		if inBatch >= streamBatchSize {
			if err := commitBatch(); err != nil {
				return filesCopied, textsCopied, fmt.Errorf("commit batch at %d: %w", filesCopied, err)
			}
			if err := beginBatch(); err != nil {
				return filesCopied, textsCopied, fmt.Errorf("begin next batch at %d: %w", filesCopied, err)
			}
		}
		if filesCopied%streamLogInterval == 0 {
			elapsed := time.Since(start)
			rate := 0.0
			if elapsed > 0 {
				rate = float64(filesCopied) / elapsed.Seconds()
			}
			log.Printf("migrate-texts: streamed %d / %d files (%d with text) in %s (%.0f rows/s)",
				filesCopied, wantFiles, textsCopied, elapsed.Round(time.Millisecond), rate)
		}
	}
	if err := rows.Err(); err != nil {
		return filesCopied, textsCopied, fmt.Errorf("iterate legacy files: %w", err)
	}
	if err := commitBatch(); err != nil {
		return filesCopied, textsCopied, fmt.Errorf("commit final batch: %w", err)
	}
	log.Printf("migrate-texts: streamed %d files (%d with text) in %s",
		filesCopied, textsCopied, time.Since(start).Round(time.Millisecond))
	return filesCopied, textsCopied, nil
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

	// Sequential read warms the Linux page cache at ~360 MB/s so single-pass overflow reads hit RAM.
	prefetchToPageCache(ctx, absLegacy, bytesBefore)
	if err := ctx.Err(); err != nil {
		return MigrateTextsResult{}, err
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
		"PRAGMA cache_size=-131072;",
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
	// and avoids mutating FTS5 row-by-row.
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

	smallCopies := []struct {
		label string
		sql   string
	}{
		{"sources", `INSERT INTO main.sources (id, name, host, root_path, enabled, io_concurrency, cron_schedule, last_scan_at, created_at)
			SELECT id, name, host, root_path, enabled, io_concurrency, cron_schedule, last_scan_at, created_at FROM legacy.sources ORDER BY id`},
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

	for _, step := range smallCopies {
		stepStart := time.Now()
		log.Printf("migrate-texts: copying %s", step.label)
		if _, err := tmpConn.ExecContext(ctx, step.sql); err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("copy %s: %w", step.label, err)
		}
		want, err := countTableRows(ctx, tmpConn, "legacy."+step.label)
		if err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, err
		}
		got, err := countTableRows(ctx, tmpConn, "main."+step.label)
		if err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, err
		}
		if got != want {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("row count mismatch for %s: main=%d legacy=%d", step.label, got, want)
		}
		log.Printf("migrate-texts: copied %s (%d rows) in %s", step.label, got, time.Since(stepStart).Round(time.Millisecond))
	}

	wantFiles, err := countTableRows(ctx, tmpConn, "legacy.files")
	if err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, err
	}

	needFTSRebuild := !copyFTSShadowTables(ctx, tmpConn)

	if _, err := tmpConn.ExecContext(ctx, `DETACH DATABASE legacy`); err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("detach legacy db: %w", err)
	}

	filesCopied, textsCopied, err := streamLegacyFiles(ctx, absLegacy, tmpConn, wantFiles)
	if err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, err
	}
	if filesCopied != wantFiles {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("streamed file count mismatch: streamed=%d expected=%d", filesCopied, wantFiles)
	}
	mainFiles, err := countTableRows(ctx, tmpConn, "main.files")
	if err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, err
	}
	if mainFiles != wantFiles {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("row count mismatch for files: main=%d legacy=%d", mainFiles, wantFiles)
	}
	mainTexts, err := countTableRows(ctx, tmpConn, "main.file_texts")
	if err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, err
	}
	if mainTexts != textsCopied {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("row count mismatch for file_texts: main=%d streamed=%d", mainTexts, textsCopied)
	}

	idxStart := time.Now()
	log.Printf("migrate-texts: building indexes and restoring triggers")
	if _, err := tmpConn.ExecContext(ctx, schemaSQL); err != nil {
		cleanupTmp()
		return MigrateTextsResult{}, fmt.Errorf("rebuild shadow indexes/triggers: %w", err)
	}
	log.Printf("migrate-texts: indexes built in %s", time.Since(idxStart).Round(time.Millisecond))

	if needFTSRebuild {
		ftsStart := time.Now()
		log.Printf("migrate-texts: rebuilding FTS5 index (fallback)")
		if _, err := tmpConn.ExecContext(ctx, `INSERT INTO main.files_fts(files_fts) VALUES('rebuild')`); err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("rebuild FTS5: %w", err)
		}
		log.Printf("migrate-texts: FTS5 rebuilt in %s", time.Since(ftsStart).Round(time.Millisecond))
	}

	log.Printf("migrate-texts: verifying FTS5 and foreign-key integrity")
	if bytesBefore <= fullFTSCheckMaxSize {
		if _, err := tmpConn.ExecContext(ctx, `INSERT INTO main.files_fts(files_fts) VALUES('integrity-check')`); err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("FTS5 integrity-check failed: %w", err)
		}
	} else {
		smokeRows, err := tmpConn.QueryContext(ctx, `
			SELECT rowid, snippet(files_fts, 2, '', '', '…', 8)
			FROM main.files_fts
			WHERE files_fts MATCH 'a* OR e* OR i* OR o* OR u* OR 0* OR 1*'
			LIMIT 5`)
		if err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("FTS5 smoke query failed: %w", err)
		}
		var smokeCount int
		for smokeRows.Next() {
			var id int64
			var snip string
			if err := smokeRows.Scan(&id, &snip); err != nil {
				_ = smokeRows.Close()
				cleanupTmp()
				return MigrateTextsResult{}, fmt.Errorf("FTS5 smoke scan failed: %w", err)
			}
			smokeCount++
		}
		err = smokeRows.Err()
		_ = smokeRows.Close()
		if err != nil {
			cleanupTmp()
			return MigrateTextsResult{}, fmt.Errorf("FTS5 smoke rows error: %w", err)
		}
		log.Printf("migrate-texts: FTS5 smoke query returned %d sample hits", smokeCount)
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
		TextsCopied: mainTexts,
		BytesBefore: bytesBefore,
		BytesAfter:  bytesAfter,
		BackupPath:  bakPath,
		Elapsed:     time.Since(start),
	}, nil
}
