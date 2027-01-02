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

func assertFTSIntegrity(t *testing.T, store *Store) {
	t.Helper()
	if _, err := store.sql.ExecContext(context.Background(), `INSERT INTO files_fts(files_fts) VALUES('integrity-check')`); err != nil {
		t.Fatalf("FTS5 integrity-check failed: %v", err)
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

	if store.HasInlineExtractedText() {
		t.Fatal("expected fresh DB to use split file_texts schema")
	}

	src, err := store.CreateSource(ctx, CreateSourceInput{
		Name:     "manuals",
		Host:     "docker-vm.local",
		RootPath: "/mnt/nas/manuals",
	})
	if err != nil {
		t.Fatalf("CreateSource() failed: %v", err)
	}

	res, err := store.sql.ExecContext(ctx, `
		INSERT INTO files (source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode)
		VALUES (?, 'ecu/bosch_me7.pdf', 'bosch_me7.pdf', 'pdf', 4096, 1700000000, 1, 9001)
	`, src.ID)
	if err != nil {
		t.Fatalf("insert file failed: %v", err)
	}
	fileID, _ := res.LastInsertId()
	assertFTSIntegrity(t, store)

	if _, err := store.sql.ExecContext(ctx, `
		INSERT INTO file_texts (file_id, extracted_text) VALUES (?, 'ignition timing map checksum')
	`, fileID); err != nil {
		t.Fatalf("insert file_texts failed: %v", err)
	}
	assertFTSIntegrity(t, store)

	var matched int
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'checksum'`).Scan(&matched); err != nil {
		t.Fatalf("FTS5 match after insert failed: %v", err)
	}
	if matched != 1 {
		t.Fatalf("expected 1 FTS5 match after insert, got %d", matched)
	}

	// Non-FTS column updates (hashes, flags) must keep FTS5 intact.
	if _, err := store.sql.ExecContext(ctx, `UPDATE files SET blake3_hash = 'abc123', partial_hash = 'p1', phash = 99 WHERE id = ?`, fileID); err != nil {
		t.Fatalf("update hash columns failed: %v", err)
	}
	assertFTSIntegrity(t, store)
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'checksum'`).Scan(&matched); err != nil || matched != 1 {
		t.Fatalf("FTS5 lost match after hash update: matched=%d err=%v", matched, err)
	}

	// Updating file_texts swaps indexed text cleanly.
	if _, err := store.sql.ExecContext(ctx, `UPDATE file_texts SET extracted_text = 'fuel rail calibration' WHERE file_id = ?`, fileID); err != nil {
		t.Fatalf("update file_texts failed: %v", err)
	}
	assertFTSIntegrity(t, store)
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'checksum'`).Scan(&matched); err != nil || matched != 0 {
		t.Fatalf("expected 0 FTS5 matches for old token after text update, got %d (err=%v)", matched, err)
	}
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'calibration'`).Scan(&matched); err != nil || matched != 1 {
		t.Fatalf("expected 1 FTS5 match for new token after text update, got %d (err=%v)", matched, err)
	}

	// Renaming updates filename/rel_path while preserving file_texts tokens.
	if _, err := store.sql.ExecContext(ctx, `UPDATE files SET filename = 'simos18.pdf', rel_path = 'ecu/simos18.pdf' WHERE id = ?`, fileID); err != nil {
		t.Fatalf("rename file failed: %v", err)
	}
	assertFTSIntegrity(t, store)
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'simos18'`).Scan(&matched); err != nil || matched != 1 {
		t.Fatalf("expected rename match for simos18, got %d (err=%v)", matched, err)
	}
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'bosch_me7'`).Scan(&matched); err != nil || matched != 0 {
		t.Fatalf("expected old filename removed from FTS5, got %d (err=%v)", matched, err)
	}
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'calibration'`).Scan(&matched); err != nil || matched != 1 {
		t.Fatalf("expected text token kept after rename, got %d (err=%v)", matched, err)
	}

	// Deleting from file_texts removes text tokens while keeping filename searchable.
	if _, err := store.sql.ExecContext(ctx, `DELETE FROM file_texts WHERE file_id = ?`, fileID); err != nil {
		t.Fatalf("delete file_texts failed: %v", err)
	}
	assertFTSIntegrity(t, store)
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'calibration'`).Scan(&matched); err != nil || matched != 0 {
		t.Fatalf("expected text token cleared after file_texts delete, got %d (err=%v)", matched, err)
	}
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'simos18'`).Scan(&matched); err != nil || matched != 1 {
		t.Fatalf("expected filename to stay searchable after file_texts delete, got %d (err=%v)", matched, err)
	}

	// Re-insert text then delete the parent file row: files_bd must run before ON DELETE CASCADE.
	if _, err := store.sql.ExecContext(ctx, `INSERT INTO file_texts (file_id, extracted_text) VALUES (?, 'boost target table')`, fileID); err != nil {
		t.Fatalf("re-insert file_texts failed: %v", err)
	}
	if _, err := store.sql.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, fileID); err != nil {
		t.Fatalf("delete file failed: %v", err)
	}
	assertFTSIntegrity(t, store)
	if err := store.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM files_fts WHERE files_fts MATCH 'boost'`).Scan(&matched); err != nil || matched != 0 {
		t.Fatalf("expected 0 FTS5 matches after file delete, got %d (err=%v)", matched, err)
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
		{
			name: "tiers_all",
			sql: `SELECT COUNT(*), COALESCE(SUM(size_bytes), 0),
				COALESCE(SUM(CASE WHEN mtime_ns > 0 AND mtime_ns > 100 THEN 1 ELSE 0 END), 0)
				FROM files`,
			want: "COVERING INDEX idx_files_source_meta",
		},
		{
			name: "tiers_source",
			sql: `SELECT COUNT(*), COALESCE(SUM(size_bytes), 0),
				COALESCE(SUM(CASE WHEN mtime_ns > 0 AND mtime_ns > 100 THEN 1 ELSE 0 END), 0)
				FROM files WHERE source_id = 1`,
			want: "COVERING INDEX idx_files_source_meta",
		},
		{
			name: "size_brackets_all",
			sql: `SELECT COUNT(*), COALESCE(SUM(size_bytes), 0),
				COALESCE(SUM(CASE WHEN size_bytes <= 0 THEN 1 ELSE 0 END), 0)
				FROM files`,
			want: "COVERING INDEX idx_files_size",
		},
		{
			name: "size_brackets_source",
			sql: `SELECT COUNT(*), COALESCE(SUM(size_bytes), 0),
				COALESCE(SUM(CASE WHEN size_bytes <= 0 THEN 1 ELSE 0 END), 0)
				FROM files WHERE source_id = 1`,
			want: "COVERING INDEX idx_files_source_meta",
		},
		{
			name: "file_types_all",
			sql:  `SELECT rel_path, size_bytes FROM files`,
			want: "COVERING INDEX idx_files_source_meta",
		},
		{
			name: "file_types_source",
			sql:  `SELECT rel_path, size_bytes FROM files WHERE source_id = 1`,
			want: "COVERING INDEX idx_files_source_meta",
		},
		{
			name: "dir_files_range",
			sql:  `SELECT id, size_bytes FROM files WHERE source_id = 1 AND rel_path >= 'a/' AND rel_path < 'a0' AND instr(substr(rel_path, 3), '/') = 0`,
			want: "COVERING INDEX idx_files_source_meta",
		},
		{
			name: "stats_files",
			sql:  `SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM files`,
			want: "COVERING INDEX idx_files_size",
		},
		{
			name: "dedup_size",
			sql:  `SELECT size_bytes FROM files WHERE is_corrupt = 0 AND size_bytes > 0 GROUP BY size_bytes HAVING COUNT(*) > 1`,
			want: "COVERING INDEX idx_files_dedup_size",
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

func TestWave2DBQueries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, err := Open(filepath.Join(t.TempDir(), "wave2.db"))
	if err != nil {
		t.Fatalf("Open() failed: %v", err)
	}
	defer store.Close()

	s1, err := store.CreateSource(ctx, CreateSourceInput{Name: "s1", Host: "h", RootPath: "/r1"})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := store.CreateSource(ctx, CreateSourceInput{Name: "s2", Host: "h", RootPath: "/r2"})
	if err != nil {
		t.Fatal(err)
	}

	rows := []FileRecord{
		{SourceID: s1.ID, RelPath: "root.txt", Filename: "root.txt", Ext: "txt", SizeBytes: 0, MtimeNS: 0, ExtractedText: "secret"},
		{SourceID: s1.ID, RelPath: "a/one.bin", Filename: "one.bin", Ext: "bin", SizeBytes: 500, MtimeNS: 1000, IsCorrupt: true},
		{SourceID: s1.ID, RelPath: "a/two.jpg", Filename: "two.jpg", Ext: "jpg", SizeBytes: 50000, MtimeNS: 500, ExtMismatch: true},
		{SourceID: s1.ID, RelPath: "a/sub/deep.mkv", Filename: "deep.mkv", Ext: "mkv", SizeBytes: 2_000_000_000, MtimeNS: 200},
		{SourceID: s1.ID, RelPath: "ab/other.bin", Filename: "other.bin", Ext: "bin", SizeBytes: 12000, MtimeNS: 100},
		{SourceID: s1.ID, RelPath: "café/song.mp3", Filename: "song.mp3", Ext: "mp3", SizeBytes: 5_000_000, MtimeNS: 800, MagicMime: "audio/mpeg"},
		{SourceID: s1.ID, RelPath: "café/sub/track.mp3", Filename: "track.mp3", Ext: "mp3", SizeBytes: 4_000_000, MtimeNS: 800, MagicMime: "audio/mpeg"},
		{SourceID: s2.ID, RelPath: "big.iso", Filename: "big.iso", Ext: "iso", SizeBytes: 12_000_000_000, MtimeNS: 1500},
	}
	if err := store.UpsertFilesBatch(ctx, rows); err != nil {
		t.Fatal(err)
	}

	// GetFilesByIDs omits extracted_text and deduplicates IDs.
	rootRec, err := store.GetFileByRelPath(ctx, s1.ID, "root.txt")
	if err != nil {
		t.Fatal(err)
	}
	byID, err := store.GetFilesByIDs(ctx, []int64{rootRec.ID, rootRec.ID, 0, -5, 999999})
	if err != nil || len(byID) != 1 || byID[rootRec.ID].ExtractedText != "" {
		t.Fatalf("GetFilesByIDs unexpected: %+v err=%v", byID, err)
	}

	// ComputeTierAggregates boundary parity: >hotCut is Hot, ==hotCut is Warm, <=0 is Frozen.
	tf, tb, tCounts, tBytes, err := store.ComputeTierAggregates(ctx, s1.ID, 1000, 500, 200)
	if err != nil || tf != 7 || tb != (500+50000+2_000_000_000+12000+5_000_000+4_000_000) {
		t.Fatalf("ComputeTierAggregates s1: tf=%d tb=%d err=%v", tf, tb, err)
	}
	if tCounts != [4]int64{0, 3, 1, 3} {
		t.Fatalf("ComputeTierAggregates counts = %v, want [0 3 1 3]", tCounts)
	}
	if tBytes[1] != 500+5_000_000+4_000_000 {
		t.Fatalf("ComputeTierAggregates warm bytes = %d", tBytes[1])
	}

	// ComputeSizeBrackets covers all 9 brackets accurately.
	sf, sb, sCounts, _, err := store.ComputeSizeBrackets(ctx, 0)
	if err != nil || sf != 8 || sb <= 0 {
		t.Fatalf("ComputeSizeBrackets: sf=%d sb=%d err=%v", sf, sb, err)
	}
	// 0B:1, <10KiB:1, 10-100KiB:2, 100KiB-1MiB:0, 1-10MiB:2, 10-100MiB:0, 100MiB-1GiB:0, 1-10GiB:1, >=10GiB:1
	wantBrackets := [9]int64{1, 1, 2, 0, 2, 0, 0, 1, 1}
	if sCounts != wantBrackets {
		t.Fatalf("ComputeSizeBrackets counts = %v, want %v", sCounts, wantBrackets)
	}

	// ListTopSizedFiles preserves DESC order and honours bounds.
	top, err := store.ListTopSizedFiles(ctx, 0, nil, nil, 2)
	if err != nil || len(top) != 2 || top[0].Filename != "big.iso" || top[1].Filename != "deep.mkv" {
		t.Fatalf("ListTopSizedFiles: %+v err=%v", top, err)
	}
	minB, maxB := int64(10000), int64(100000)
	bounded, err := store.ListTopSizedFiles(ctx, s1.ID, &minB, &maxB, 10)
	if err != nil || len(bounded) != 2 || bounded[0].Filename != "two.jpg" || bounded[1].Filename != "other.bin" {
		t.Fatalf("ListTopSizedFiles bounded: %+v err=%v", bounded, err)
	}

	// ListDirectDirectoryFiles excludes sibling prefixes (ab/) and nested subdirs (a/sub/), and handles UTF-8.
	directA, totalA, err := store.ListDirectDirectoryFiles(ctx, s1.ID, "a", 1)
	if err != nil || totalA != 2 || len(directA) != 1 || directA[0].Filename != "two.jpg" {
		t.Fatalf("ListDirectDirectoryFiles(a): total=%d recs=%+v err=%v", totalA, directA, err)
	}
	directRoot, totalRoot, err := store.ListDirectDirectoryFiles(ctx, s1.ID, ".", 10)
	if err != nil || totalRoot != 1 || len(directRoot) != 1 || directRoot[0].Filename != "root.txt" {
		t.Fatalf("ListDirectDirectoryFiles(.): total=%d recs=%+v err=%v", totalRoot, directRoot, err)
	}
	directUTF8, totalUTF8, err := store.ListDirectDirectoryFiles(ctx, s1.ID, "café", 10)
	if err != nil || totalUTF8 != 1 || len(directUTF8) != 1 || directUTF8[0].Filename != "song.mp3" {
		t.Fatalf("ListDirectDirectoryFiles(café): total=%d recs=%+v err=%v", totalUTF8, directUTF8, err)
	}

	// ListHealthIssuesPage filters kind and paginates accurately.
	pageAll, totalIssues, err := store.ListHealthIssuesPage(ctx, 0, "all", 1, 1)
	if err != nil || totalIssues != 2 || len(pageAll) != 1 || pageAll[0].Filename != "two.jpg" {
		t.Fatalf("ListHealthIssuesPage(all,1,1): total=%d recs=%+v err=%v", totalIssues, pageAll, err)
	}
	pageCorrupt, totalCorrupt, err := store.ListHealthIssuesPage(ctx, s1.ID, "corrupt", 10, 0)
	if err != nil || totalCorrupt != 1 || len(pageCorrupt) != 1 || pageCorrupt[0].Filename != "one.bin" {
		t.Fatalf("ListHealthIssuesPage(corrupt): total=%d recs=%+v err=%v", totalCorrupt, pageCorrupt, err)
	}

	// ListAudioFilesLimited caps audio query results.
	audio, err := store.ListAudioFilesLimited(ctx, s1.ID, 1)
	if err != nil || len(audio) != 1 {
		t.Fatalf("ListAudioFilesLimited: %+v err=%v", audio, err)
	}
}
