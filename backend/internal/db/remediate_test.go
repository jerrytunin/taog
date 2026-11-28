package db

import (
	"context"
	"errors"
	"testing"
)

func TestProtectedPathsCRUD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := newTestStore(t)

	b, err := store.CreateProtectedPath(ctx, "  /mnt/keep/b  ", " originals ")
	if err != nil {
		t.Fatalf("CreateProtectedPath: %v", err)
	}
	if b.ID == 0 || b.PathPrefix != "/mnt/keep/b" || b.Reason != "originals" || b.CreatedAt == "" {
		t.Fatalf("unexpected record %+v", b)
	}
	a, err := store.CreateProtectedPath(ctx, "/mnt/keep/a", "")
	if err != nil {
		t.Fatalf("CreateProtectedPath: %v", err)
	}
	if _, err := store.CreateProtectedPath(ctx, "/mnt/keep/a", "again"); !errors.Is(err, ErrDuplicateProtectedPath) {
		t.Fatalf("expected ErrDuplicateProtectedPath, got %v", err)
	}
	if _, err := store.CreateProtectedPath(ctx, "   ", ""); err == nil {
		t.Fatal("expected error for empty prefix")
	}
	if _, err := store.CreateProtectedPath(ctx, "/a\x00b", ""); err == nil {
		t.Fatal("expected error for NUL prefix")
	}

	list, err := store.ListProtectedPaths(ctx)
	if err != nil {
		t.Fatalf("ListProtectedPaths: %v", err)
	}
	if len(list) != 2 || list[0].ID != a.ID || list[1].ID != b.ID {
		t.Fatalf("unexpected list %+v", list)
	}
	stats, err := store.Stats(ctx)
	if err != nil || stats.ProtectedPathCount != 2 {
		t.Fatalf("Stats: %+v %v", stats, err)
	}

	if err := store.DeleteProtectedPath(ctx, a.ID); err != nil {
		t.Fatalf("DeleteProtectedPath: %v", err)
	}
	if err := store.DeleteProtectedPath(ctx, a.ID); !errors.Is(err, ErrProtectedPathNotFound) {
		t.Fatalf("expected ErrProtectedPathNotFound, got %v", err)
	}
	list, _ = store.ListProtectedPaths(ctx)
	if len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("unexpected list after delete %+v", list)
	}
}

func TestTagsCRUD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := newTestStore(t)

	kf, err := store.CreateTag(ctx, " #keep-forever ", "")
	if err != nil {
		t.Fatalf("CreateTag: %v", err)
	}
	if kf.Name != "#keep-forever" || kf.Color != DefaultTagColor {
		t.Fatalf("unexpected tag %+v", kf)
	}
	arch, err := store.CreateTag(ctx, "Archive", "#10b981")
	if err != nil || arch.Color != "#10b981" {
		t.Fatalf("CreateTag: %+v %v", arch, err)
	}
	for _, dup := range []string{"#keep-forever", "#KEEP-FOREVER", "archive"} {
		if _, err := store.CreateTag(ctx, dup, ""); !errors.Is(err, ErrDuplicateTag) {
			t.Fatalf("CreateTag(%q): expected ErrDuplicateTag, got %v", dup, err)
		}
	}
	if _, err := store.CreateTag(ctx, " ", ""); err == nil {
		t.Fatal("expected error for empty tag name")
	}

	tags, err := store.ListTags(ctx)
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(tags) != 2 || tags[0].ID != kf.ID || tags[1].ID != arch.ID {
		t.Fatalf("unexpected tags %+v", tags)
	}

	if err := store.DeleteTag(ctx, arch.ID); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if err := store.DeleteTag(ctx, arch.ID); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("expected ErrTagNotFound, got %v", err)
	}
}

func TestFileTagAssociations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	f1 := mustUpsert(t, store, rec(src.ID, "a/one.txt", 10, 1))
	f2 := mustUpsert(t, store, rec(src.ID, "b/two.txt", 20, 2))
	f3 := mustUpsert(t, store, rec(src.ID, "c/three.txt", 30, 3))
	kf, _ := store.CreateTag(ctx, "#keep-forever", "")
	arch, _ := store.CreateTag(ctx, "archive", "")

	for _, pair := range [][2]int64{{f2, kf.ID}, {f1, kf.ID}, {f1, arch.ID}, {f1, arch.ID}} {
		if err := store.AttachFileTag(ctx, pair[0], pair[1]); err != nil {
			t.Fatalf("AttachFileTag(%v): %v", pair, err)
		}
	}
	if err := store.AttachFileTag(ctx, 9999, kf.ID); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}
	if err := store.AttachFileTag(ctx, f1, 9999); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("expected ErrTagNotFound, got %v", err)
	}

	tags, err := store.ListFileTags(ctx, f1)
	if err != nil {
		t.Fatalf("ListFileTags: %v", err)
	}
	if len(tags) != 2 || tags[0].ID != kf.ID || tags[1].ID != arch.ID {
		t.Fatalf("unexpected file tags %+v", tags)
	}
	if tags, err := store.ListFileTags(ctx, f3); err != nil || len(tags) != 0 {
		t.Fatalf("expected no tags for f3: %+v %v", tags, err)
	}
	if _, err := store.ListFileTags(ctx, 9999); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}

	files, err := store.ListFilesByTag(ctx, "#KEEP-forever")
	if err != nil {
		t.Fatalf("ListFilesByTag: %v", err)
	}
	if !sameIDs(idsOf(files), f1, f2) || files[0].ExtractedText != "hello a/one.txt" {
		t.Fatalf("unexpected tagged files %+v", files)
	}
	if files, err := store.ListFilesByTag(ctx, "missing"); err != nil || len(files) != 0 {
		t.Fatalf("expected empty result for unknown tag: %+v %v", files, err)
	}

	if err := store.DetachFileTag(ctx, f1, kf.ID); err != nil {
		t.Fatalf("DetachFileTag: %v", err)
	}
	if err := store.DetachFileTag(ctx, f1, kf.ID); err != nil {
		t.Fatalf("DetachFileTag should be idempotent: %v", err)
	}
	if err := store.DetachFileTag(ctx, f1, 9999); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("expected ErrTagNotFound, got %v", err)
	}
	files, _ = store.ListFilesByTag(ctx, "#keep-forever")
	if !sameIDs(idsOf(files), f2) {
		t.Fatalf("unexpected tagged files after detach %+v", idsOf(files))
	}

	// Deleting a tag cascades its associations; deleting a file cascades its own.
	if err := store.DeleteTag(ctx, arch.ID); err != nil {
		t.Fatal(err)
	}
	if tags, _ := store.ListFileTags(ctx, f1); len(tags) != 0 {
		t.Fatalf("expected tag cascade, got %+v", tags)
	}
	if err := store.DeleteFileByID(ctx, f2); err != nil {
		t.Fatal(err)
	}
	if files, _ := store.ListFilesByTag(ctx, "#keep-forever"); len(files) != 0 {
		t.Fatalf("expected file cascade, got %+v", idsOf(files))
	}
}

func TestDeleteFileByID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	r := healthRec(src.ID, "docs/report.txt", "h1", false, false)
	id := mustUpsert(t, store, r)
	if _, err := store.CreateBitRotEvent(ctx, id, "h1", "h2"); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.SearchFiles(ctx, "report", 10); len(got) != 1 {
		t.Fatalf("expected FTS hit before delete, got %d", len(got))
	}

	if err := store.DeleteFileByID(ctx, id); err != nil {
		t.Fatalf("DeleteFileByID: %v", err)
	}
	if err := store.DeleteFileByID(ctx, id); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}
	if _, err := store.GetFileByID(ctx, id); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("row still present: %v", err)
	}
	if got, _ := store.SearchFiles(ctx, "report", 10); len(got) != 0 {
		t.Fatalf("FTS still returns deleted row: %+v", got)
	}
	if evs, _ := store.ListBitRotEvents(ctx, ""); len(evs) != 0 {
		t.Fatalf("bit-rot events not cascaded: %+v", evs)
	}
}

func TestGetFileByRelPath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	id := mustUpsert(t, store, rec(src.ID, "x/y.txt", 5, 1))
	got, err := store.GetFileByRelPath(ctx, src.ID, "x/y.txt")
	if err != nil || got.ID != id {
		t.Fatalf("GetFileByRelPath: %+v %v", got, err)
	}
	if _, err := store.GetFileByRelPath(ctx, src.ID, "x/z.txt"); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}
	if _, err := store.GetFileByRelPath(ctx, src.ID+100, "x/y.txt"); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound for other source, got %v", err)
	}
}

func TestUpdateFilePathAfterRename(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	r := rec(src.ID, "pics/holiday.png", 64, 9)
	r.Ext = "png"
	r.ExtMismatch = true
	r.MagicMime = "image/jpeg"
	r.ExtractedText = "" // the fixture text embeds the old rel_path, which would still match
	r.UpdatedAt = "2000-01-01T00:00:00Z"
	id := mustUpsert(t, store, r)
	other := mustUpsert(t, store, rec(src.ID, "pics/taken.jpg", 65, 9))

	if err := store.UpdateFilePathAfterRename(ctx, id, "pics/holiday.jpg", "holiday.jpg", "jpg"); err != nil {
		t.Fatalf("UpdateFilePathAfterRename: %v", err)
	}
	got, err := store.GetFileByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.RelPath != "pics/holiday.jpg" || got.Filename != "holiday.jpg" || got.Ext != "jpg" ||
		got.ExtMismatch || got.MagicMime != "image/jpeg" || got.UpdatedAt == "2000-01-01T00:00:00Z" {
		t.Fatalf("unexpected record after rename %+v", got)
	}

	// files_fts follows the rename through the files_au trigger.
	hits, err := store.SearchFiles(ctx, "holiday.jpg", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != id {
		t.Fatalf("FTS did not pick up the new name: %+v %v", hits, err)
	}
	if hits, _ := store.SearchFiles(ctx, "holiday.png", 10); len(hits) != 0 {
		t.Fatalf("FTS still matches the old name: %+v", hits)
	}

	if err := store.UpdateFilePathAfterRename(ctx, id, "pics/taken.jpg", "taken.jpg", "jpg"); err == nil {
		t.Fatal("expected error when renaming onto another indexed row")
	}
	if got, _ := store.GetFileByID(ctx, other); got.RelPath != "pics/taken.jpg" {
		t.Fatalf("conflicting row was modified: %+v", got)
	}
	if err := store.UpdateFilePathAfterRename(ctx, 9999, "a.jpg", "a.jpg", "jpg"); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}
	if err := store.UpdateFilePathAfterRename(ctx, id, "", "a.jpg", "jpg"); err == nil {
		t.Fatal("expected error for empty rel_path")
	}
}
