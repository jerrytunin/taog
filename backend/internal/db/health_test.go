package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

func healthRec(src int64, rel, hash string, corrupt, mismatch bool) FileRecord {
	r := rec(src, rel, 64, 7)
	r.Blake3Hash = hash
	r.IsCorrupt = corrupt
	r.ExtMismatch = mismatch
	return r
}

func mustUpsert(t *testing.T, store *Store, r FileRecord) int64 {
	t.Helper()
	id, err := store.UpsertFile(context.Background(), r)
	if err != nil {
		t.Fatalf("UpsertFile %q: %v", r.RelPath, err)
	}
	return id
}

func idsOf(recs []FileRecord) []int64 {
	out := make([]int64, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.ID)
	}
	return out
}

func sameIDs(got []int64, want ...int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestGetFileByID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)

	id := mustUpsert(t, store, healthRec(src.ID, "dir/a.txt", "h1", false, false))
	got, err := store.GetFileByID(ctx, id)
	if err != nil {
		t.Fatalf("GetFileByID: %v", err)
	}
	if got.ID != id || got.RelPath != "dir/a.txt" || got.Blake3Hash != "h1" || got.ExtractedText != "hello dir/a.txt" {
		t.Fatalf("unexpected record %+v", got)
	}
	if _, err := store.GetFileByID(ctx, id+1000); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}
}

func TestListHashedFilesForScrubAndInspection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	src2, err := store.CreateSource(ctx, CreateSourceInput{Name: "s2", Host: "h", RootPath: "/r2"})
	if err != nil {
		t.Fatal(err)
	}

	b := mustUpsert(t, store, healthRec(src.ID, "b.txt", "hb", false, false))
	a := mustUpsert(t, store, healthRec(src.ID, "a.txt", "ha", false, false))
	unhashed := mustUpsert(t, store, healthRec(src.ID, "c.txt", "", false, false))
	corrupt := mustUpsert(t, store, healthRec(src.ID, "d.txt", "hd", true, false))
	other := mustUpsert(t, store, healthRec(src2.ID, "e.txt", "he", false, false))

	got, err := store.ListHashedFilesForScrub(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !sameIDs(idsOf(got), a, b) {
		t.Fatalf("source scrub list = %v, want [%d %d]", idsOf(got), a, b)
	}
	if got[0].ExtractedText != "" {
		t.Fatalf("scrub projection should omit extracted_text, got %q", got[0].ExtractedText)
	}

	all, err := store.ListHashedFilesForScrub(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !sameIDs(idsOf(all), a, b, other) {
		t.Fatalf("all-source scrub list = %v", idsOf(all))
	}

	insp, err := store.ListFilesForInspection(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !sameIDs(idsOf(insp), a, b, unhashed, corrupt) {
		t.Fatalf("inspection list = %v", idsOf(insp))
	}
}

func TestFindHealthyDuplicates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	src2, err := store.CreateSource(ctx, CreateSourceInput{Name: "s2", Host: "h", RootPath: "/r2"})
	if err != nil {
		t.Fatal(err)
	}

	target := mustUpsert(t, store, healthRec(src.ID, "t.bin", "same", true, false))
	d1 := mustUpsert(t, store, healthRec(src.ID, "d1.bin", "same", false, false))
	_ = mustUpsert(t, store, healthRec(src.ID, "bad.bin", "same", true, false))
	_ = mustUpsert(t, store, healthRec(src.ID, "diff.bin", "other", false, false))
	d2 := mustUpsert(t, store, healthRec(src2.ID, "d2.bin", "same", false, false))

	got, err := store.FindHealthyDuplicates(ctx, "same", target)
	if err != nil {
		t.Fatal(err)
	}
	if !sameIDs(idsOf(got), d1, d2) {
		t.Fatalf("donors = %v, want [%d %d]", idsOf(got), d1, d2)
	}
	if got, err := store.FindHealthyDuplicates(ctx, "", target); err != nil || len(got) != 0 {
		t.Fatalf("empty hash must yield no donors: %v %v", got, err)
	}
}

func TestCreateBitRotEventIdempotent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	fid := mustUpsert(t, store, healthRec(src.ID, "f.bin", "exp", false, false))

	ev, err := store.CreateBitRotEvent(ctx, fid, "exp", "act")
	if err != nil {
		t.Fatalf("CreateBitRotEvent: %v", err)
	}
	if ev.ID == 0 || ev.FileID != fid || ev.ExpectedBLAKE3 != "exp" || ev.ActualBLAKE3 != "act" ||
		ev.Status != BitRotStatusDetected || ev.HealedAt != nil || ev.HealedFromFileID != nil || ev.DetectedAt == "" {
		t.Fatalf("unexpected event %+v", ev)
	}

	again, err := store.CreateBitRotEvent(ctx, fid, "exp", "act")
	if err != nil || again.ID != ev.ID {
		t.Fatalf("expected idempotent event %d, got %+v (%v)", ev.ID, again, err)
	}
	// A different actual digest (rot progressed) is a new event.
	other, err := store.CreateBitRotEvent(ctx, fid, "exp", "act2")
	if err != nil || other.ID == ev.ID {
		t.Fatalf("expected new event for different actual digest, got %+v (%v)", other, err)
	}

	if _, err := store.CreateBitRotEvent(ctx, fid+999, "exp", "act"); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}
	if _, err := store.CreateBitRotEvent(ctx, fid, "", "act"); err == nil {
		t.Fatal("expected error for empty expected digest")
	}

	// Once healed, the same mismatch reappearing opens a fresh event.
	if err := store.MarkBitRotHealed(ctx, ev.ID, 0, time.Now()); err != nil {
		t.Fatal(err)
	}
	fresh, err := store.CreateBitRotEvent(ctx, fid, "exp", "act")
	if err != nil || fresh.ID == ev.ID || fresh.Status != BitRotStatusDetected {
		t.Fatalf("expected fresh event after heal, got %+v (%v)", fresh, err)
	}

	stats, err := store.Stats(ctx)
	if err != nil || stats.BitRotOpenCount != 2 {
		t.Fatalf("open bit-rot count = %d (%v), want 2", stats.BitRotOpenCount, err)
	}
}

func TestGetAndListBitRotEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	f1 := mustUpsert(t, store, healthRec(src.ID, "1.bin", "e1", false, false))
	f2 := mustUpsert(t, store, healthRec(src.ID, "2.bin", "e2", false, false))

	ev1, err := store.CreateBitRotEvent(ctx, f1, "e1", "a1")
	if err != nil {
		t.Fatal(err)
	}
	ev2, err := store.CreateBitRotEvent(ctx, f2, "e2", "a2")
	if err != nil {
		t.Fatal(err)
	}

	got, err := store.GetBitRotEvent(ctx, ev1.ID)
	if err != nil || got != ev1 {
		t.Fatalf("GetBitRotEvent = %+v (%v), want %+v", got, err, ev1)
	}
	if _, err := store.GetBitRotEvent(ctx, ev2.ID+100); !errors.Is(err, ErrBitRotEventNotFound) {
		t.Fatalf("expected ErrBitRotEventNotFound, got %v", err)
	}

	if err := store.MarkBitRotHealed(ctx, ev1.ID, f2, time.Now()); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		status string
		want   []int64
	}{
		{"", []int64{ev2.ID, ev1.ID}},
		{BitRotStatusOpen, []int64{ev2.ID}},
		{BitRotStatusHealed, []int64{ev1.ID}},
		{BitRotStatusDetected, []int64{ev2.ID}},
		{"bogus", nil},
	}
	for _, c := range cases {
		evs, err := store.ListBitRotEvents(ctx, c.status)
		if err != nil {
			t.Fatalf("ListBitRotEvents(%q): %v", c.status, err)
		}
		ids := make([]int64, 0, len(evs))
		for _, e := range evs {
			ids = append(ids, e.ID)
		}
		if !sameIDs(ids, c.want...) {
			t.Fatalf("ListBitRotEvents(%q) = %v, want %v", c.status, ids, c.want)
		}
	}
}

func TestMarkBitRotHealed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	target := mustUpsert(t, store, healthRec(src.ID, "t.bin", "exp", false, false))
	donor := mustUpsert(t, store, healthRec(src.ID, "d.bin", "exp", false, false))

	ev, err := store.CreateBitRotEvent(ctx, target, "exp", "act")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateFileCorruptFlags(ctx, map[int64]bool{target: true}); err != nil {
		t.Fatal(err)
	}

	when := time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("x", 7200))
	if err := store.MarkBitRotHealed(ctx, ev.ID, donor, when); err != nil {
		t.Fatalf("MarkBitRotHealed: %v", err)
	}
	got, err := store.GetBitRotEvent(ctx, ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != BitRotStatusHealed || got.HealedAt == nil || *got.HealedAt != "2026-03-04T03:06:07Z" ||
		got.HealedFromFileID == nil || *got.HealedFromFileID != donor {
		t.Fatalf("unexpected healed event %+v", got)
	}
	f, err := store.GetFileByID(ctx, target)
	if err != nil || f.IsCorrupt {
		t.Fatalf("target is_corrupt should be cleared: %+v (%v)", f, err)
	}

	if err := store.MarkBitRotHealed(ctx, ev.ID+50, donor, when); !errors.Is(err, ErrBitRotEventNotFound) {
		t.Fatalf("expected ErrBitRotEventNotFound, got %v", err)
	}

	// A healed_from of 0 stores NULL.
	ev2, err := store.CreateBitRotEvent(ctx, target, "exp", "act3")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkBitRotHealed(ctx, ev2.ID, 0, when); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetBitRotEvent(ctx, ev2.ID); got.HealedFromFileID != nil {
		t.Fatalf("expected NULL healed_from_file_id, got %v", *got.HealedFromFileID)
	}

	// Deleting the donor nulls the reference (ON DELETE SET NULL) rather than failing.
	if _, err := store.DeleteMissingFiles(ctx, src.ID, map[string]struct{}{"t.bin": {}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetBitRotEvent(ctx, ev.ID); got.HealedFromFileID != nil {
		t.Fatalf("expected donor reference cleared after donor deletion, got %v", *got.HealedFromFileID)
	}
}

func TestUpdateFileCorruptFlagsAndHealthIssues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	src2, err := store.CreateSource(ctx, CreateSourceInput{Name: "s2", Host: "h", RootPath: "/r2"})
	if err != nil {
		t.Fatal(err)
	}
	a := mustUpsert(t, store, healthRec(src.ID, "a.jpg", "", false, false))
	b := mustUpsert(t, store, healthRec(src.ID, "b.png", "", true, false))
	c := mustUpsert(t, store, healthRec(src.ID, "c.pdf", "", false, true))
	d := mustUpsert(t, store, healthRec(src2.ID, "d.zip", "", false, false))

	if err := store.UpdateFileCorruptFlags(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateFileCorruptFlags(ctx, map[int64]bool{a: true, b: false, d: true}); err != nil {
		t.Fatal(err)
	}

	issues, err := store.ListHealthIssues(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !sameIDs(idsOf(issues), a, c) {
		t.Fatalf("source issues = %v, want [%d %d]", idsOf(issues), a, c)
	}
	if !issues[0].IsCorrupt || !issues[1].ExtMismatch {
		t.Fatalf("unexpected issue flags %+v", issues)
	}
	all, err := store.ListHealthIssues(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !sameIDs(idsOf(all), a, c, d) {
		t.Fatalf("all issues = %v", idsOf(all))
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := store.UpdateFileCorruptFlags(cancelled, map[int64]bool{c: true}); err == nil {
		t.Fatal("expected error on cancelled context")
	}
}

func TestResetFileIdentity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	id := mustUpsert(t, store, healthRec(src.ID, "a.bin", "h", false, false))

	if err := store.ResetFileIdentity(ctx, id); err != nil {
		t.Fatal(err)
	}
	f, err := store.GetFileByID(ctx, id)
	if err != nil || f.DeviceID != 0 || f.Inode != 0 || f.Blake3Hash != "h" {
		t.Fatalf("identity not reset or hash lost: %+v (%v)", f, err)
	}
	if err := store.ResetFileIdentity(ctx, id+77); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}
}

func TestUpdateFileInspectionsBatchNeverClearsCorrupt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, src := newTestStore(t)
	a := mustUpsert(t, store, healthRec(src.ID, "a.jpg", "", true, false))
	b := mustUpsert(t, store, healthRec(src.ID, "b.jpg", "", false, false))

	if err := store.UpdateFileInspectionsBatch(ctx, []FileInspection{
		{FileID: a, MagicMime: "image/png", ExtMismatch: true, IsCorrupt: false},
		{FileID: b, MagicMime: "image/jpeg", ExtMismatch: false, IsCorrupt: true},
	}); err != nil {
		t.Fatal(err)
	}
	fa, _ := store.GetFileByID(ctx, a)
	fb, _ := store.GetFileByID(ctx, b)
	if !fa.IsCorrupt || !fa.ExtMismatch || fa.MagicMime != "image/png" {
		t.Fatalf("a should stay corrupt and gain mismatch: %+v", fa)
	}
	if !fb.IsCorrupt || fb.ExtMismatch || fb.MagicMime != "image/jpeg" {
		t.Fatalf("b should become corrupt: %+v", fb)
	}
}
