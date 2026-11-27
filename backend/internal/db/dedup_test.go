package db

import (
	"context"
	"testing"
)

func dedupRec(src int64, rel string, size int64, hash string) FileRecord {
	r := rec(src, rel, size, 1)
	r.Inode = 0
	r.DeviceID = 0
	r.Blake3Hash = hash
	return r
}

func TestListSizeDuplicateCandidates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	src2, err := store.CreateSource(ctx, CreateSourceInput{Name: "s2", Host: "h", RootPath: "/r2"})
	if err != nil {
		t.Fatal(err)
	}

	corrupt := dedupRec(src.ID, "corrupt.bin", 50, "")
	corrupt.IsCorrupt = true
	recs := []FileRecord{
		dedupRec(src.ID, "b.bin", 100, ""),
		dedupRec(src.ID, "a.bin", 100, ""),
		dedupRec(src2.ID, "c.bin", 100, ""),
		dedupRec(src.ID, "unique.bin", 77, ""),
		dedupRec(src.ID, "empty1", 0, ""),
		dedupRec(src.ID, "empty2", 0, ""),
		dedupRec(src.ID, "big1", 900, ""),
		dedupRec(src2.ID, "big2", 900, ""),
		corrupt,
		dedupRec(src.ID, "other-corrupt-pair", 50, ""),
	}
	if err := store.UpsertFilesBatch(ctx, recs); err != nil {
		t.Fatal(err)
	}

	all, err := store.ListSizeDuplicateCandidates(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range all {
		got = append(got, r.RelPath)
	}
	want := []string{"big1", "big2", "a.bin", "b.bin", "c.bin"}
	if len(got) != len(want) {
		t.Fatalf("all sources: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("all sources order: got %v want %v", got, want)
		}
	}

	one, err := store.ListSizeDuplicateCandidates(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Within source 1 only the two 100-byte files collide (big2 / c.bin live in source 2).
	if len(one) != 2 || one[0].RelPath != "a.bin" || one[1].RelPath != "b.bin" {
		t.Fatalf("source scoped: %+v", one)
	}
}

func TestUpdateHashBatchesAndExactDuplicates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	ids := make([]int64, 0, 5)
	for i, name := range []string{"a", "b", "c", "d", "e"} {
		r := dedupRec(src.ID, name+".txt", 10+int64(i/3), "")
		id, err := store.UpsertFile(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := store.UpdatePartialHashesBatch(ctx, map[int64]string{ids[0]: "p1", ids[1]: "p1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateBLAKE3HashesBatch(ctx, map[int64]string{ids[0]: "h1", ids[1]: "h1", ids[3]: "h2", ids[4]: "h3"}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePartialHashesBatch(ctx, nil); err != nil {
		t.Fatal(err)
	}

	// Other columns, and the FTS index, must be untouched.
	var partial, b3, text string
	if err := store.sql.QueryRowContext(ctx, `SELECT partial_hash, blake3_hash, extracted_text FROM files WHERE id=?`, ids[0]).
		Scan(&partial, &b3, &text); err != nil {
		t.Fatal(err)
	}
	if partial != "p1" || b3 != "h1" || text != "hello a.txt" {
		t.Fatalf("columns: %q %q %q", partial, b3, text)
	}
	hits, err := store.SearchFiles(ctx, "a.txt", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("FTS after update: %v %v", hits, err)
	}

	dups, err := store.ListExactDuplicateFiles(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(dups) != 2 || dups[0].ID != ids[0] || dups[1].ID != ids[1] || dups[0].Blake3Hash != "h1" {
		t.Fatalf("exact dups: %+v", dups)
	}
	scoped, err := store.ListExactDuplicateFiles(ctx, src.ID+100)
	if err != nil || len(scoped) != 0 {
		t.Fatalf("scoped dups: %v %v", scoped, err)
	}
}

func TestListFilesForMerkleAndReplaceDirMerkle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	src2, err := store.CreateSource(ctx, CreateSourceInput{Name: "s2", Host: "h", RootPath: "/r2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertFilesBatch(ctx, []FileRecord{
		dedupRec(src.ID, "d/a.txt", 5, "ha"),
		dedupRec(src2.ID, "z.txt", 6, ""),
	}); err != nil {
		t.Fatal(err)
	}
	all, err := store.ListFilesForMerkle(ctx, 0)
	if err != nil || len(all) != 2 || all[0].Blake3Hash != "ha" || all[0].Filename != "a.txt" || all[0].SizeBytes != 5 {
		t.Fatalf("merkle files: %+v %v", all, err)
	}
	one, err := store.ListFilesForMerkle(ctx, src2.ID)
	if err != nil || len(one) != 1 || one[0].RelPath != "z.txt" {
		t.Fatalf("scoped merkle files: %+v %v", one, err)
	}

	if err := store.ReplaceDirMerkle(ctx, src.ID, []DirMerkleRecord{
		{DirPath: ".", MerkleHash: "m1", FileCount: 1, TotalBytes: 5},
		{DirPath: "d", MerkleHash: "m2", FileCount: 1, TotalBytes: 5},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceDirMerkle(ctx, src2.ID, []DirMerkleRecord{{DirPath: ".", MerkleHash: "m3", FileCount: 1, TotalBytes: 6}}); err != nil {
		t.Fatal(err)
	}
	// Replacing source 1 must not disturb source 2.
	if err := store.ReplaceDirMerkle(ctx, src.ID, []DirMerkleRecord{{DirPath: "d", MerkleHash: "m9", FileCount: 2, TotalBytes: 9}}); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ListDirMerkle(ctx, 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("dir merkle: %+v %v", rows, err)
	}
	if rows[0].SourceID != src.ID || rows[0].MerkleHash != "m9" || rows[0].UpdatedAt == "" || rows[1].MerkleHash != "m3" {
		t.Fatalf("dir merkle rows: %+v", rows)
	}
	only, err := store.ListDirMerkle(ctx, src2.ID)
	if err != nil || len(only) != 1 {
		t.Fatalf("scoped dir merkle: %+v %v", only, err)
	}
	// Duplicate paths in one batch fail atomically (old rows preserved).
	err = store.ReplaceDirMerkle(ctx, src.ID, []DirMerkleRecord{
		{DirPath: "x", MerkleHash: "a"}, {DirPath: "x", MerkleHash: "b"},
	})
	if err == nil {
		t.Fatal("expected unique violation")
	}
	rows, _ = store.ListDirMerkle(ctx, src.ID)
	if len(rows) != 1 || rows[0].MerkleHash != "m9" {
		t.Fatalf("rollback failed: %+v", rows)
	}
}
