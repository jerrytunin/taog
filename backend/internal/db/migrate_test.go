package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const legacyInlineSchemaSQL = `
CREATE TABLE sources (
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
CREATE TABLE files (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    rel_path TEXT NOT NULL,
    filename TEXT NOT NULL,
    ext TEXT NOT NULL DEFAULT '',
    size_bytes INTEGER NOT NULL DEFAULT 0,
    mtime_ns INTEGER NOT NULL DEFAULT 0,
    device_id INTEGER NOT NULL DEFAULT 0,
    inode INTEGER NOT NULL DEFAULT 0,
    magic_mime TEXT NOT NULL DEFAULT '',
    ext_mismatch INTEGER NOT NULL DEFAULT 0,
    is_corrupt INTEGER NOT NULL DEFAULT 0,
    partial_hash TEXT NOT NULL DEFAULT '',
    blake3_hash TEXT NOT NULL DEFAULT '',
    phash INTEGER,
    thumb_path TEXT NOT NULL DEFAULT '',
    extracted_text TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(source_id, rel_path)
);
CREATE VIRTUAL TABLE files_fts USING fts5(
    filename, rel_path, extracted_text, content='files', content_rowid='id'
);
CREATE TRIGGER files_ai AFTER INSERT ON files BEGIN
    INSERT INTO files_fts(rowid, filename, rel_path, extracted_text)
    VALUES (new.id, new.filename, new.rel_path, new.extracted_text);
END;
CREATE TRIGGER files_ad AFTER DELETE ON files BEGIN
    INSERT INTO files_fts(files_fts, rowid, filename, rel_path, extracted_text)
    VALUES ('delete', old.id, old.filename, old.rel_path, old.extracted_text);
END;
CREATE TRIGGER files_au AFTER UPDATE ON files BEGIN
    INSERT INTO files_fts(files_fts, rowid, filename, rel_path, extracted_text)
    VALUES ('delete', old.id, old.filename, old.rel_path, old.extracted_text);
    INSERT INTO files_fts(rowid, filename, rel_path, extracted_text)
    VALUES (new.id, new.filename, new.rel_path, new.extracted_text);
END;
CREATE TABLE dir_merkle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    dir_path TEXT NOT NULL,
    merkle_hash TEXT NOT NULL,
    file_count INTEGER NOT NULL DEFAULT 0,
    total_bytes INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(source_id, dir_path)
);
CREATE TABLE snapshots (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    dir_path TEXT NOT NULL,
    total_bytes INTEGER NOT NULL DEFAULT 0,
    file_count INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE TABLE tags (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    color TEXT NOT NULL DEFAULT '#f59e0b'
);
CREATE TABLE file_tags (
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY(file_id, tag_id)
);
CREATE TABLE protected_paths (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    path_prefix TEXT NOT NULL UNIQUE,
    reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE TABLE bitrot_events (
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

func TestLegacyInlineSchemaCompatibilityAndMigrateExtractedText(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	raw, err := sql.Open("sqlite", sqliteDSN(dbPath, false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, legacyInlineSchemaSQL); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	// Open with current Store: must detect legacy inline column and remain fully functional.
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open legacy db: %v", err)
	}
	if !store.HasInlineExtractedText() {
		t.Fatal("expected HasInlineExtractedText() == true on legacy schema")
	}

	src, err := store.CreateSource(ctx, CreateSourceInput{Name: "nas", Host: "unraid", RootPath: "/mnt/nas"})
	if err != nil {
		t.Fatal(err)
	}
	bigText := strings.Repeat("alldata diagnostic calibration map ", 3000) // ~100 KB
	ph := int64(4242)
	id1, err := store.UpsertFile(ctx, FileRecord{
		SourceID: src.ID, RelPath: "docs/manual.pdf", Filename: "manual.pdf", Ext: "pdf",
		SizeBytes: 102400, MtimeNS: 1000, DeviceID: 1, Inode: 10, MagicMime: "application/pdf",
		PartialHash: "ph1", Blake3Hash: "b3_1", PHash: &ph, ThumbPath: "ab/thumb.webp",
		ExtractedText: bigText,
	})
	if err != nil {
		t.Fatal(err)
	}
	id2, err := store.UpsertFile(ctx, FileRecord{
		SourceID: src.ID, RelPath: "media/clip.mkv", Filename: "clip.mkv", Ext: "mkv",
		SizeBytes: 5000000, MtimeNS: 2000, DeviceID: 1, Inode: 11, MagicMime: "video/x-matroska",
		Blake3Hash: "b3_2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetFileByID(ctx, id1); err != nil || got.ExtractedText != bigText {
		t.Fatalf("legacy GetFileByID failed: len=%d err=%v", len(got.ExtractedText), err)
	}
	if got, err := store.GetFileByRelPath(ctx, src.ID, "media/clip.mkv"); err != nil || got.ID != id2 {
		t.Fatalf("legacy GetFileByRelPath failed: %+v err=%v", got, err)
	}
	tag, err := store.CreateTag(ctx, "#keep-forever", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AttachFileTag(ctx, id1, tag.ID); err != nil {
		t.Fatal(err)
	}
	if tagged, err := store.ListFilesByTag(ctx, "#keep-forever"); err != nil || len(tagged) != 1 || tagged[0].ExtractedText != bigText {
		t.Fatalf("legacy ListFilesByTag failed: len=%d err=%v", len(tagged), err)
	}
	if _, err := store.CreateProtectedPath(ctx, "/mnt/nas/backup", "immutable"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateBitRotEvent(ctx, id1, "b3_1", "bad_b3"); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceDirMerkle(ctx, src.ID, []DirMerkleRecord{{DirPath: "docs", MerkleHash: "m1", FileCount: 1, TotalBytes: 102400}}); err != nil {
		t.Fatal(err)
	}
	if hits, err := store.SearchFilesWithOptions(ctx, SearchOptions{Query: "alldata", Limit: 5}); err != nil || len(hits) != 1 {
		t.Fatalf("legacy SearchFilesWithOptions failed: %+v err=%v", hits, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Add a few extra rows with bulky text so migration size reduction is unambiguous.
	raw, err = sql.Open("sqlite", sqliteDSN(dbPath, false))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if _, err := raw.ExecContext(ctx, `
			INSERT INTO files (source_id, rel_path, filename, ext, size_bytes, mtime_ns, device_id, inode, extracted_text)
			VALUES (?, ?, ?, 'txt', 100, 100, 1, ?, ?)`,
			src.ID, "bulk/f"+string(rune('a'+i))+".txt", "f"+string(rune('a'+i))+".txt", 100+i, bigText); err != nil {
			_ = raw.Close()
			t.Fatal(err)
		}
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO snapshots (source_id, dir_path, total_bytes, file_count) VALUES (?, 'docs', 102400, 1)`, src.ID); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	_ = raw.Close()

	// Run offline shadow-copy compaction.
	res, err := MigrateExtractedText(ctx, dbPath)
	if err != nil {
		t.Fatalf("MigrateExtractedText failed: %v", err)
	}
	if res.AlreadySplit || res.FilesCopied != 12 || res.TextsCopied != 11 {
		t.Fatalf("unexpected migrate result: %+v", res)
	}
	if res.BackupPath == "" {
		t.Fatal("expected BackupPath to be populated")
	}
	if _, err := os.Stat(res.BackupPath); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	if res.BytesAfter <= 0 || res.BytesBefore <= 0 {
		t.Fatalf("expected positive before/after sizes: %+v", res)
	}

	// Re-open compacted DB: must be split schema with zero data loss and healthy FTS5.
	migrated, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	defer migrated.Close()
	if migrated.HasInlineExtractedText() {
		t.Fatal("expected migrated DB to use split schema")
	}
	_, hasInlineCol, err := hasTableColumn(migrated.sql, "files", "extracted_text")
	if err != nil || hasInlineCol {
		t.Fatalf("files table must not contain extracted_text after migration (has=%v err=%v)", hasInlineCol, err)
	}

	got1, err := migrated.GetFileByID(ctx, id1)
	if err != nil || got1.Blake3Hash != "b3_1" || got1.PartialHash != "ph1" || got1.PHash == nil || *got1.PHash != ph || got1.ExtractedText != bigText {
		t.Fatalf("migrated file1 mismatch: hash=%q phash=%v textLen=%d err=%v", got1.Blake3Hash, got1.PHash, len(got1.ExtractedText), err)
	}
	got2, err := migrated.GetFileByRelPath(ctx, src.ID, "media/clip.mkv")
	if err != nil || got2.ID != id2 || got2.ExtractedText != "" || got2.Blake3Hash != "b3_2" {
		t.Fatalf("migrated file2 mismatch: %+v err=%v", got2, err)
	}
	if tagged, err := migrated.ListFilesByTag(ctx, "#keep-forever"); err != nil || len(tagged) != 1 || tagged[0].ID != id1 {
		t.Fatalf("migrated tags mismatch: %+v err=%v", tagged, err)
	}
	if pps, err := migrated.ListProtectedPaths(ctx); err != nil || len(pps) != 1 || pps[0].PathPrefix != "/mnt/nas/backup" {
		t.Fatalf("migrated protected paths mismatch: %+v err=%v", pps, err)
	}
	if evs, err := migrated.ListBitRotEvents(ctx, "open"); err != nil || len(evs) != 1 || evs[0].FileID != id1 {
		t.Fatalf("migrated bitrot events mismatch: %+v err=%v", evs, err)
	}
	if dm, err := migrated.ListDirMerkle(ctx, src.ID); err != nil || len(dm) != 1 || dm[0].MerkleHash != "m1" {
		t.Fatalf("migrated dir_merkle mismatch: %+v err=%v", dm, err)
	}
	if snaps, err := migrated.ListLatestSnapshots(ctx, src.ID); err != nil || len(snaps) != 1 {
		t.Fatalf("migrated snapshots mismatch: %+v err=%v", snaps, err)
	}
	hits, err := migrated.SearchFilesWithOptions(ctx, SearchOptions{Query: "alldata", Limit: 5})
	if err != nil || len(hits) != 5 || !strings.Contains(strings.ToLower(hits[0].ExtractedText), "alldata") {
		t.Fatalf("migrated search failed: count=%d err=%v", len(hits), err)
	}

	// Post-migration writes, rename, and delete must preserve FTS5 integrity.
	id3, err := migrated.UpsertFile(ctx, FileRecord{
		SourceID: src.ID, RelPath: "new/doc.txt", Filename: "doc.txt", Ext: "txt",
		SizeBytes: 50, MtimeNS: 3000, DeviceID: 1, Inode: 999, ExtractedText: "unique_post_migrate_token",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertFTSIntegrity(t, migrated)
	if err := migrated.UpdateFilePathAfterRename(ctx, id3, "new/renamed.txt", "renamed.txt", "txt"); err != nil {
		t.Fatal(err)
	}
	assertFTSIntegrity(t, migrated)
	if hits, err := migrated.SearchFiles(ctx, "unique_post_migrate_token", 5); err != nil || len(hits) != 1 || hits[0].Filename != "renamed.txt" {
		t.Fatalf("post-migration rename search failed: %+v err=%v", hits, err)
	}
	if err := migrated.DeleteFileByID(ctx, id1); err != nil {
		t.Fatal(err)
	}
	assertFTSIntegrity(t, migrated)

	// Second migration call is an idempotent no-op.
	if err := migrated.Close(); err != nil {
		t.Fatal(err)
	}
	res2, err := MigrateExtractedText(ctx, dbPath)
	if err != nil || !res2.AlreadySplit {
		t.Fatalf("expected AlreadySplit=true on second run, got %+v err=%v", res2, err)
	}
}
