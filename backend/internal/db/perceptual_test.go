package db

import (
	"context"
	"path/filepath"
	"testing"
)

func perceptualTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "perceptual.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func perceptualSource(t *testing.T, store *Store, name string) Source {
	t.Helper()
	src, err := store.CreateSource(context.Background(), CreateSourceInput{Name: name, Host: "h", RootPath: "/" + name})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	return src
}

func perceptualFile(t *testing.T, store *Store, src int64, rel, mime string, corrupt bool, phash *int64) int64 {
	t.Helper()
	id, err := store.UpsertFile(context.Background(), FileRecord{
		SourceID: src, RelPath: rel, Filename: filepath.Base(rel), SizeBytes: 10, MtimeNS: 1,
		DeviceID: 1, Inode: int64(len(rel)), MagicMime: mime, IsCorrupt: corrupt, PHash: phash,
	})
	if err != nil {
		t.Fatalf("UpsertFile %s: %v", rel, err)
	}
	return id
}

func perceptualIDSet(recs []FileRecord) map[int64]bool {
	m := make(map[int64]bool, len(recs))
	for _, r := range recs {
		m[r.ID] = true
	}
	return m
}

func TestPerceptualListingAndBatchUpdate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := perceptualTestStore(t)
	a := perceptualSource(t, store, "a")
	b := perceptualSource(t, store, "b")

	img1 := perceptualFile(t, store, a.ID, "x/1.jpg", "image/jpeg", false, nil)
	vid1 := perceptualFile(t, store, a.ID, "x/2.mp4", "video/mp4", false, nil)
	_ = perceptualFile(t, store, a.ID, "x/bad.jpg", "image/jpeg", true, nil)
	_ = perceptualFile(t, store, a.ID, "x/doc.txt", "text/plain", false, nil)
	aud1 := perceptualFile(t, store, a.ID, "x/s.mp3", "audio/mpeg", false, nil)
	_ = perceptualFile(t, store, a.ID, "x/bad.mp3", "audio/mpeg", true, nil)
	img2 := perceptualFile(t, store, b.ID, "y/1.png", "image/png", false, nil)
	seed := int64(-42)
	hashedImg := perceptualFile(t, store, b.ID, "y/2.png", "image/png", false, &seed)

	need, err := store.ListMediaFilesNeedingPHash(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := perceptualIDSet(need)
	if len(need) != 3 || !got[img1] || !got[vid1] || !got[img2] {
		t.Fatalf("needing phash (all) = %v", got)
	}
	need, err = store.ListMediaFilesNeedingPHash(ctx, a.ID)
	if err != nil || len(need) != 2 {
		t.Fatalf("needing phash (a) = %v, %v", need, err)
	}

	if err := store.UpdatePHashesBatch(ctx, map[int64]int64{img1: 7, vid1: -9223372036854775808, img2: 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePHashesBatch(ctx, nil); err != nil {
		t.Fatalf("empty batch: %v", err)
	}
	need, _ = store.ListMediaFilesNeedingPHash(ctx, 0)
	if len(need) != 0 {
		t.Fatalf("still needing: %v", need)
	}

	all, err := store.ListMediaFilesWithPHash(ctx, "", 0)
	if err != nil || len(all) != 4 {
		t.Fatalf("with phash both = %d, %v", len(all), err)
	}
	for _, r := range all {
		if r.PHash == nil {
			t.Fatalf("nil phash on %d", r.ID)
		}
		if r.ID == vid1 && *r.PHash != -9223372036854775808 {
			t.Fatalf("vid phash = %d", *r.PHash)
		}
		if r.ID == hashedImg && *r.PHash != -42 {
			t.Fatalf("seed phash = %d", *r.PHash)
		}
	}
	imgs, _ := store.ListMediaFilesWithPHash(ctx, "image", 0)
	if len(imgs) != 3 {
		t.Fatalf("images = %d", len(imgs))
	}
	vids, _ := store.ListMediaFilesWithPHash(ctx, "video", 0)
	if len(vids) != 1 || vids[0].ID != vid1 {
		t.Fatalf("videos = %v", vids)
	}
	imgsA, _ := store.ListMediaFilesWithPHash(ctx, "image", a.ID)
	if len(imgsA) != 1 || imgsA[0].ID != img1 {
		t.Fatalf("images in a = %v", imgsA)
	}
	if _, err := store.ListMediaFilesWithPHash(ctx, "audio", 0); err == nil {
		t.Fatal("expected error for unsupported media type")
	}

	auds, err := store.ListAudioFiles(ctx, 0)
	if err != nil || len(auds) != 1 || auds[0].ID != aud1 {
		t.Fatalf("audio = %v, %v", auds, err)
	}
	auds, _ = store.ListAudioFiles(ctx, b.ID)
	if len(auds) != 0 {
		t.Fatalf("audio in b = %v", auds)
	}
}
