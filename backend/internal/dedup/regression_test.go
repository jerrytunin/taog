package dedup

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"

	"github.com/jerrytunin/taog/internal/db"
)

// Regression: a file that grew after the scan must never be hashed as if the indexed size were
// its full content (prefix digest persisted as blake3_hash -> false exact duplicate).
func TestStaleSizeSmallFileIsNotFalseDuplicate(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	root := t.TempDir()
	src := addSource(t, store, "s", root)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("AAAA"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("AAAA-grew-after-scan"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.txt", "b.txt"} {
		if _, err := store.UpsertFile(ctx, db.FileRecord{SourceID: src.ID, RelPath: n, Filename: n, SizeBytes: 4, MtimeNS: 1}); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := NewExactEngine(store, 2).Run(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.TotalWastedBytes != 0 || len(rep.Groups) != 0 {
		t.Fatalf("stale-size file produced duplicate groups: wasted=%d groups=%d", rep.TotalWastedBytes, len(rep.Groups))
	}
}

func TestHashSizeMismatchErrors(t *testing.T) {
	dir := t.TempDir()
	small := filepath.Join(dir, "small")
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(small, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, make([]byte, 20000), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := HashPartialBLAKE3(small, 4); err == nil {
		t.Error("small file grown past indexed size: want error")
	}
	if _, _, err := HashPartialBLAKE3(small, 20); err == nil {
		t.Error("small file shrunk below indexed size: want error")
	}
	if _, _, err := HashPartialBLAKE3(big, 30000); err == nil {
		t.Error("large file with stale size: want error")
	}
	if _, _, err := HashPartialBLAKE3(small, 10); err != nil {
		t.Errorf("exact size must still hash: %v", err)
	}
	if _, err := hashFileBLAKE3Sized(big, 19999); err == nil {
		t.Error("hashFileBLAKE3Sized with stale size: want error")
	}
	got, err := hashFileBLAKE3Sized(big, 20000)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := HashFileBLAKE3(big)
	if got != want {
		t.Errorf("hashFileBLAKE3Sized=%s, HashFileBLAKE3=%s", got, want)
	}
}

// Regression: docs==docs_backup and work==work_backup must not hide docs/taxes==work/taxes.
func TestParentCollapseKeepsCrossGroupClones(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	src := addSource(t, store, "s", t.TempDir())
	for _, top := range []string{"docs", "docs_backup"} {
		indexHashed(t, store, src.ID, top+"/taxes/a.pdf", 1000, "htax")
		indexHashed(t, store, src.ID, top+"/z.txt", 10, "hz")
	}
	for _, top := range []string{"work", "work_backup"} {
		indexHashed(t, store, src.ID, top+"/taxes/a.pdf", 1000, "htax")
		indexHashed(t, store, src.ID, top+"/w.txt", 20, "hw")
	}
	fe := NewFolderEngine(store)
	if _, err := fe.BuildMerkleTrees(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	groups, err := fe.FindFolderCloneGroups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var taxes *FolderCloneGroup
	tops := 0
	for i, g := range groups {
		if path.Base(g.Members[0].DirPath) == "taxes" {
			taxes = &groups[i]
		} else {
			tops++
		}
	}
	if tops != 2 {
		t.Errorf("want 2 top-level groups (docs, work), got %d: %+v", tops, groups)
	}
	if taxes == nil || len(taxes.Members) != 4 {
		t.Fatalf("4-way taxes clone group missing: %+v", groups)
	}
}

// A clone group whose members all sit directly under members of one parent group (same name) is
// still collapsed into that parent.
func TestParentCollapseStillCollapsesImpliedGroup(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	src := addSource(t, store, "s", t.TempDir())
	for _, top := range []string{"a", "b"} {
		indexHashed(t, store, src.ID, top+"/sub/x.bin", 500, "hx")
		indexHashed(t, store, src.ID, top+"/y.bin", 300, "hy")
	}
	fe := NewFolderEngine(store)
	if _, err := fe.BuildMerkleTrees(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	groups, err := fe.FindFolderCloneGroups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Members[0].DirPath != "a" {
		t.Fatalf("want a single top-level a/b group, got %+v", groups)
	}
}

// Regression: a ubiquitous small file must not blow up subset pairing (was ~3M pairs / 1.7 GiB
// for 1000 copies) and the call must honour cancellation.
func TestSubsetFanoutBoundedAndCancellable(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	src := addSource(t, store, "s", t.TempDir())
	const n = 1000
	recs := make([]db.FileRecord, 0, n)
	for i := 0; i < n; i++ {
		rel := fmt.Sprintf("p%d/node_modules/pkg/LICENSE", i)
		recs = append(recs, db.FileRecord{SourceID: src.ID, RelPath: rel, Filename: "LICENSE", SizeBytes: 1067, MtimeNS: 1, Blake3Hash: "hlic"})
	}
	if err := store.UpsertFilesBatch(ctx, recs); err != nil {
		t.Fatal(err)
	}
	fe := NewFolderEngine(store)
	if _, err := fe.BuildMerkleTrees(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, err := fe.FindSubsetFolderClones(ctx, 0.95)
	if err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el > time.Second {
		t.Errorf("FindSubsetFolderClones took %v, want < 1s", el)
	}
	if len(out) > 1000 {
		t.Errorf("%d subset pairs reported for a fan-out hash, want a small bounded number", len(out))
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := fe.FindSubsetFolderClones(cctx, 0.95); err == nil {
		t.Error("cancelled context: want error")
	}
}

// Pairs already covered by an exact clone (same relative path under two members of one clone
// group) are not re-reported as subset clones, even when the fan-out is below the cap.
func TestSubsetSkipsPairsImpliedByExactClone(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	src := addSource(t, store, "s", t.TempDir())
	for _, top := range []string{"a", "b"} {
		indexHashed(t, store, src.ID, top+"/sub/x.bin", 500, "hx")
		indexHashed(t, store, src.ID, top+"/y.bin", 300, "hy")
	}
	fe := NewFolderEngine(store)
	if _, err := fe.BuildMerkleTrees(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	out, err := fe.FindSubsetFolderClones(ctx, 0.95)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range out {
		pair := o.PrimaryDir + "|" + o.MatchedDir
		switch pair {
		case "a|b", "b|a", "a/sub|b/sub", "b/sub|a/sub":
			t.Errorf("pair implied by exact clone a==b reported: %+v", o)
		}
	}
}
