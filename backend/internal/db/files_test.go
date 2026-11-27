package db

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) (*Store, Source) {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "files.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	src, err := store.CreateSource(context.Background(), CreateSourceInput{Name: "s", Host: "h", RootPath: "/r"})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	return store, src
}

func rec(src int64, rel string, size, mtime int64) FileRecord {
	return FileRecord{
		SourceID: src, RelPath: rel, Filename: filepath.Base(rel), Ext: "txt",
		SizeBytes: size, MtimeNS: mtime, DeviceID: 1, Inode: 100 + size,
		MagicMime: "text/plain", ExtractedText: "hello " + rel,
	}
}

func TestGetSourceAndLastScan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	got, err := store.GetSource(ctx, src.ID)
	if err != nil || got.Name != "s" || got.LastScanAt != nil {
		t.Fatalf("GetSource: %+v %v", got, err)
	}
	if _, err := store.GetSource(ctx, 9999); !errors.Is(err, ErrSourceNotFound) {
		t.Fatalf("expected ErrSourceNotFound, got %v", err)
	}

	ts := time.Date(2025, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	if err := store.UpdateSourceLastScan(ctx, src.ID, ts); err != nil {
		t.Fatalf("UpdateSourceLastScan: %v", err)
	}
	got, _ = store.GetSource(ctx, src.ID)
	if got.LastScanAt == nil || *got.LastScanAt != "2025-01-02T02:04:05Z" {
		t.Fatalf("unexpected last_scan_at: %v", got.LastScanAt)
	}
	if err := store.UpdateSourceLastScan(ctx, 9999, ts); !errors.Is(err, ErrSourceNotFound) {
		t.Fatalf("expected ErrSourceNotFound, got %v", err)
	}
}

func TestUpsertFileAndFingerprints(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	id1, err := store.UpsertFile(ctx, rec(src.ID, "a/b.txt", 10, 111))
	if err != nil || id1 == 0 {
		t.Fatalf("UpsertFile: %d %v", id1, err)
	}
	id2, err := store.UpsertFile(ctx, rec(src.ID, "a/b.txt", 10, 111))
	if err != nil || id2 != id1 {
		t.Fatalf("expected same id on conflict, got %d vs %d (%v)", id2, id1, err)
	}

	fps, err := store.ListFileFingerprints(ctx, src.ID)
	if err != nil || len(fps) != 1 {
		t.Fatalf("fingerprints: %v %v", fps, err)
	}
	fp := fps["a/b.txt"]
	if fp.ID != id1 || fp.SizeBytes != 10 || fp.MtimeNS != 111 || fp.DeviceID != 1 || fp.Inode != 110 {
		t.Fatalf("unexpected fingerprint %+v", fp)
	}
}

func TestUpsertClearsHashesOnlyWhenChanged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	r := rec(src.ID, "x.bin", 10, 111)
	id, _ := store.UpsertFile(ctx, r)
	if _, err := store.sql.ExecContext(ctx,
		`UPDATE files SET partial_hash='p', blake3_hash='b', phash=42, thumb_path='t/x.webp' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}

	read := func() (string, string, *int64, string) {
		var ph, bh, tp string
		var phash *int64
		if err := store.sql.QueryRowContext(ctx,
			`SELECT partial_hash, blake3_hash, phash, thumb_path FROM files WHERE id=?`, id).Scan(&ph, &bh, &phash, &tp); err != nil {
			t.Fatal(err)
		}
		return ph, bh, phash, tp
	}

	// Unchanged metadata: hashes preserved, thumb preserved when new thumb empty.
	if _, err := store.UpsertFile(ctx, r); err != nil {
		t.Fatal(err)
	}
	ph, bh, phash, tp := read()
	if ph != "p" || bh != "b" || phash == nil || *phash != 42 || tp != "t/x.webp" {
		t.Fatalf("hashes should be preserved: %q %q %v %q", ph, bh, phash, tp)
	}

	variants := map[string]func(FileRecord) FileRecord{
		"size":   func(x FileRecord) FileRecord { x.SizeBytes++; return x },
		"mtime":  func(x FileRecord) FileRecord { x.MtimeNS++; return x },
		"device": func(x FileRecord) FileRecord { x.DeviceID++; return x },
		"inode":  func(x FileRecord) FileRecord { x.Inode++; return x },
	}
	for name, mutate := range variants {
		if _, err := store.sql.ExecContext(ctx,
			`UPDATE files SET partial_hash='p', blake3_hash='b', phash=42 WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
		var s, m, d, i int64
		_ = store.sql.QueryRowContext(ctx, `SELECT size_bytes, mtime_ns, device_id, inode FROM files WHERE id=?`, id).Scan(&s, &m, &d, &i)
		next := mutate(FileRecord{SourceID: src.ID, RelPath: "x.bin", Filename: "x.bin", SizeBytes: s, MtimeNS: m, DeviceID: d, Inode: i})
		next.ThumbPath = "new/thumb.webp"
		if _, err := store.UpsertFile(ctx, next); err != nil {
			t.Fatal(err)
		}
		ph, bh, phash, tp := read()
		if ph != "" || bh != "" || phash != nil {
			t.Fatalf("%s change should clear hashes: %q %q %v", name, ph, bh, phash)
		}
		if tp != "new/thumb.webp" {
			t.Fatalf("%s: thumb not updated: %q", name, tp)
		}
	}
}

func TestUpsertFilesBatchAndFTSSearch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	if err := store.UpsertFilesBatch(ctx, nil); err != nil {
		t.Fatalf("empty batch: %v", err)
	}

	recs := make([]FileRecord, 0, 250)
	for i := 0; i < 250; i++ {
		r := rec(src.ID, fmt.Sprintf("d/f%03d.txt", i), int64(i), int64(i))
		r.ExtractedText = "common"
		if i == 7 {
			r.ExtractedText = "ignition timing special-token"
		}
		recs = append(recs, r)
	}
	if err := store.UpsertFilesBatch(ctx, recs); err != nil {
		t.Fatalf("batch: %v", err)
	}
	// Re-upsert is idempotent.
	if err := store.UpsertFilesBatch(ctx, recs); err != nil {
		t.Fatalf("batch repeat: %v", err)
	}
	fps, _ := store.ListFileFingerprints(ctx, src.ID)
	if len(fps) != 250 {
		t.Fatalf("expected 250 rows, got %d", len(fps))
	}

	hits, err := store.SearchFiles(ctx, "ignition", 0)
	if err != nil || len(hits) != 1 || hits[0].RelPath != "d/f007.txt" {
		t.Fatalf("search ignition: %+v %v", hits, err)
	}
	if hits[0].MagicMime != "text/plain" || hits[0].PHash != nil {
		t.Fatalf("unexpected hit fields: %+v", hits[0])
	}

	// limit cap and clamp
	hits, err = store.SearchFiles(ctx, "common", 5)
	if err != nil || len(hits) != 5 {
		t.Fatalf("limit 5: %d %v", len(hits), err)
	}
	hits, err = store.SearchFiles(ctx, "common", 100000)
	if err != nil || len(hits) != 249 {
		t.Fatalf("max limit: %d %v", len(hits), err)
	}
	hits, err = store.SearchFiles(ctx, "   ", 10)
	if err != nil || len(hits) != 0 {
		t.Fatalf("blank: %d %v", len(hits), err)
	}

	// Updating text re-syncs FTS.
	r := recs[7]
	r.ExtractedText = "different"
	if _, err := store.UpsertFile(ctx, r); err != nil {
		t.Fatal(err)
	}
	if hits, _ = store.SearchFiles(ctx, "ignition", 10); len(hits) != 0 {
		t.Fatalf("stale FTS entry: %+v", hits)
	}
}

func TestSearchFilesSyntaxFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	r := rec(src.ID, "docs/readme.txt", 5, 5)
	r.ExtractedText = "the quick brown fox"
	if _, err := store.UpsertFile(ctx, r); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`quick AND`, `"quick`, `quick (brown`, `fox*`, `quick brown`} {
		if _, err := store.SearchFiles(ctx, q, 10); err != nil {
			t.Fatalf("query %q should not error: %v", q, err)
		}
	}
	hits, err := store.SearchFiles(ctx, `quick brown`, 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("multi-word: %v %v", hits, err)
	}
	// Quoted fallback phrase: "quick AND" is raw syntax error -> phrase "quick AND" -> no match but no error.
	hits, err = store.SearchFiles(ctx, `readme.txt`, 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("punctuated query should fall back to phrase: %v %v", hits, err)
	}
}

func TestDeleteMissingFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	other, err := store.CreateSource(ctx, CreateSourceInput{Name: "o", Host: "h", RootPath: "/o"})
	if err != nil {
		t.Fatal(err)
	}

	var recs []FileRecord
	seen := map[string]struct{}{}
	for i := 0; i < 1200; i++ {
		r := rec(src.ID, fmt.Sprintf("f%04d.txt", i), int64(i), 1)
		r.ExtractedText = "gone"
		recs = append(recs, r)
		if i < 5 {
			seen[r.RelPath] = struct{}{}
		}
	}
	otherRec := rec(other.ID, "keep.txt", 1, 1)
	otherRec.ExtractedText = "gone"
	recs = append(recs, otherRec)
	if err := store.UpsertFilesBatch(ctx, recs); err != nil {
		t.Fatal(err)
	}

	n, err := store.DeleteMissingFiles(ctx, src.ID, seen)
	if err != nil || n != 1195 {
		t.Fatalf("deleted %d err %v", n, err)
	}
	fps, _ := store.ListFileFingerprints(ctx, src.ID)
	if len(fps) != 5 {
		t.Fatalf("expected 5 remaining, got %d", len(fps))
	}
	ofps, _ := store.ListFileFingerprints(ctx, other.ID)
	if len(ofps) != 1 {
		t.Fatalf("other source must be untouched, got %d", len(ofps))
	}
	// FTS entries for deleted rows are gone (files_ad trigger); the 5 + 1 remain.
	hits, err := store.SearchFiles(ctx, "gone", 500)
	if err != nil || len(hits) != 6 {
		t.Fatalf("FTS after delete: %d %v", len(hits), err)
	}
	if n, err = store.DeleteMissingFiles(ctx, src.ID, seen); err != nil || n != 0 {
		t.Fatalf("second delete: %d %v", n, err)
	}
}
