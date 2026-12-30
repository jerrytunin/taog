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

func TestReadPoolConcurrencyAndReadOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	mem, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open(:memory:) failed: %v", err)
	}
	if mem.ro != mem.sql {
		t.Fatalf("expected :memory: store to share a single connection")
	}
	_ = mem.Close()

	store, err := Open(filepath.Join(t.TempDir(), "pool.db"))
	if err != nil {
		t.Fatalf("Open() failed: %v", err)
	}
	defer store.Close()

	if store.ro == store.sql {
		t.Fatalf("expected separate reader pool for file-backed store")
	}
	if _, err := store.ro.ExecContext(ctx, `CREATE TABLE forbidden(id INTEGER)`); err == nil {
		t.Fatalf("expected reader pool to reject writes")
	}

	// Open a write transaction on store.sql and verify reader pool stays responsive.
	tx, err := store.sql.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx() failed: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sources (name, host, root_path) VALUES ('pending', 'h', '/p')`); err != nil {
		_ = tx.Rollback()
		t.Fatalf("insert in tx failed: %v", err)
	}

	if err := store.Ping(ctx); err != nil {
		_ = tx.Rollback()
		t.Fatalf("Ping() blocked or failed during open write tx: %v", err)
	}
	if _, err := store.Stats(ctx); err != nil {
		_ = tx.Rollback()
		t.Fatalf("Stats() blocked or failed during open write tx: %v", err)
	}
	if srcs, err := store.ListSources(ctx); err != nil || len(srcs) != 0 {
		_ = tx.Rollback()
		t.Fatalf("ListSources() during open write tx = %+v, err=%v", srcs, err)
	}

	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit() failed: %v", err)
	}
	srcs, err := store.ListSources(ctx)
	if err != nil || len(srcs) != 1 || srcs[0].Name != "pending" {
		t.Fatalf("expected committed source visible to reader pool, got %+v, err=%v", srcs, err)
	}
}

func TestHotQueryPlansUseCoveringAndPartialIndexes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, err := Open(filepath.Join(t.TempDir(), "plans.db"))
	if err != nil {
		t.Fatalf("Open() failed: %v", err)
	}
	defer store.Close()

	cases := []struct {
		name string
		sql  string
		want string
	}{
		{
			name: "analytics_list",
			sql:  `SELECT id, source_id, rel_path, size_bytes, mtime_ns FROM files ORDER BY source_id, rel_path`,
			want: "COVERING INDEX idx_files_source_meta",
		},
		{
			name: "fingerprints",
			sql:  `SELECT id, rel_path, size_bytes, mtime_ns, device_id, inode FROM files WHERE source_id = 1`,
			want: "COVERING INDEX idx_files_source_meta",
		},
		{
			name: "health_issues",
			sql:  `SELECT id FROM files WHERE (is_corrupt = 1 OR ext_mismatch = 1) ORDER BY source_id ASC, rel_path ASC`,
			want: "idx_files_health_issues",
		},
		{
			name: "media_phash",
			sql:  `SELECT id FROM files WHERE is_corrupt = 0 AND phash IS NOT NULL AND magic_mime LIKE 'image/%' ORDER BY id`,
			want: "idx_files_phash_ready",
		},
		{
			name: "media_audio",
			sql:  `SELECT id FROM files WHERE is_corrupt = 0 AND magic_mime LIKE 'audio/%' ORDER BY id`,
			want: "idx_files_audio",
		},
		{
			name: "scrub",
			sql:  `SELECT id FROM files WHERE is_corrupt = 0 AND blake3_hash != '' ORDER BY source_id ASC, rel_path ASC`,
			want: "idx_files_blake3_present",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := store.ro.QueryContext(ctx, "EXPLAIN QUERY PLAN "+tc.sql)
			if err != nil {
				t.Fatalf("EXPLAIN failed: %v", err)
			}
			defer rows.Close()
			var details []string
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					t.Fatalf("scan plan failed: %v", err)
				}
				details = append(details, detail)
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("rows err: %v", err)
			}
			joined := strings.Join(details, " | ")
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("plan %q did not contain %q", joined, tc.want)
			}
		})
	}
}
