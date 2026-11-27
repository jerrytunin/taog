package dedup

import (
	"context"
	"fmt"
	"path"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/jerrytunin/taog/internal/db"
)

func indexHashed(t *testing.T, store *db.Store, srcID int64, rel string, size int64, hash string) {
	t.Helper()
	if _, err := store.UpsertFile(context.Background(), db.FileRecord{
		SourceID: srcID, RelPath: rel, Filename: path.Base(rel), SizeBytes: size, MtimeNS: 1, Blake3Hash: hash,
	}); err != nil {
		t.Fatal(err)
	}
}

func dirRecords(t *testing.T, store *db.Store, srcID int64) map[string]db.DirMerkleRecord {
	t.Helper()
	recs, err := store.ListDirMerkle(context.Background(), srcID)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]db.DirMerkleRecord, len(recs))
	for _, r := range recs {
		out[r.DirPath] = r
	}
	return out
}

func TestBuildMerkleTreesStructure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	src := addSource(t, store, "s", t.TempDir())
	indexHashed(t, store, src.ID, "top.txt", 10, "ht")
	indexHashed(t, store, src.ID, "a/b/c/deep.txt", 30, "hd")
	indexHashed(t, store, src.ID, "a/x.txt", 5, "hx")
	indexHashed(t, store, src.ID, "a/b/y.txt", 7, "hy")

	n, err := NewFolderEngine(store).BuildMerkleTrees(ctx, src.ID)
	if err != nil || n != 4 {
		t.Fatalf("BuildMerkleTrees: %d %v", n, err)
	}
	recs := dirRecords(t, store, src.ID)
	for _, dir := range []string{".", "a", "a/b", "a/b/c"} {
		if _, ok := recs[dir]; !ok {
			t.Fatalf("missing dir %q in %v", dir, recs)
		}
	}
	if r := recs["."]; r.FileCount != 4 || r.TotalBytes != 52 {
		t.Errorf("root: %+v", r)
	}
	if r := recs["a/b"]; r.FileCount != 2 || r.TotalBytes != 37 {
		t.Errorf("a/b: %+v", r)
	}
	if r := recs["a/b/c"]; r.FileCount != 1 || r.TotalBytes != 30 {
		t.Errorf("a/b/c: %+v", r)
	}

	// Rebuilding is deterministic and replaces rows.
	before := recs["."].MerkleHash
	if n2, err := NewFolderEngine(store).BuildMerkleTrees(ctx, src.ID); err != nil || n2 != 4 {
		t.Fatalf("rebuild: %d %v", n2, err)
	}
	if after := dirRecords(t, store, src.ID)["."].MerkleHash; after != before {
		t.Fatal("merkle hash not deterministic")
	}

	// Changing a deep file's content bubbles up to the root.
	// (a size change resets the stored hash, so the file falls back to its unique id identity)
	indexHashed(t, store, src.ID, "a/b/c/deep.txt", 31, "hd2")
	if _, err := NewFolderEngine(store).BuildMerkleTrees(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	changed := dirRecords(t, store, src.ID)
	if changed["."].MerkleHash == before || changed["a"].MerkleHash == recs["a"].MerkleHash || changed["a/b/c"].MerkleHash == recs["a/b/c"].MerkleHash {
		t.Fatal("content change must alter every ancestor hash")
	}
}

func TestBuildMerkleTreesAllSourcesClearsStale(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	a := addSource(t, store, "a", t.TempDir())
	b := addSource(t, store, "b", t.TempDir())
	indexHashed(t, store, a.ID, "f.txt", 3, "h")
	indexHashed(t, store, b.ID, "f.txt", 3, "h")
	eng := NewFolderEngine(store)
	if n, err := eng.BuildMerkleTrees(ctx, 0); err != nil || n != 2 {
		t.Fatalf("all sources: %d %v", n, err)
	}
	if _, err := store.DeleteMissingFiles(ctx, b.ID, map[string]struct{}{}); err != nil {
		t.Fatal(err)
	}
	if n, err := eng.BuildMerkleTrees(ctx, 0); err != nil || n != 1 {
		t.Fatalf("after delete: %d %v", n, err)
	}
	if recs, _ := store.ListDirMerkle(ctx, b.ID); len(recs) != 0 {
		t.Fatalf("stale rows left: %+v", recs)
	}
}

func cloneKeys(t *testing.T, groups []FolderClone) []string {
	t.Helper()
	var out []string
	for _, g := range groups {
		out = append(out, strings.Join(g.DirPaths, "|"))
	}
	return out
}

func TestFindFolderClonesParentCollapse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	src := addSource(t, store, "s", t.TempDir())

	for _, root := range []string{"p", "q"} {
		indexHashed(t, store, src.ID, root+"/x/1.bin", 100, "h1")
		indexHashed(t, store, src.ID, root+"/x/2.bin", 200, "h2")
		indexHashed(t, store, src.ID, root+"/y/3.bin", 300, "h3")
	}
	// r/x clones p/x and q/x but r itself is not a clone of p.
	indexHashed(t, store, src.ID, "r/x/1.bin", 100, "h1")
	indexHashed(t, store, src.ID, "r/x/2.bin", 200, "h2")
	// Same names but one differing hash: not a clone.
	indexHashed(t, store, src.ID, "s/x/1.bin", 100, "h1")
	indexHashed(t, store, src.ID, "s/x/2.bin", 200, "hDIFF")
	// Unhashed files never match one another.
	indexHashed(t, store, src.ID, "u1/f.bin", 50, "")
	indexHashed(t, store, src.ID, "u2/f.bin", 50, "")
	// Zero-byte clones are ignored.
	indexHashed(t, store, src.ID, "z1/e.bin", 0, "he")
	indexHashed(t, store, src.ID, "z2/e.bin", 0, "he")

	eng := NewFolderEngine(store)
	if _, err := eng.BuildMerkleTrees(ctx, 0); err != nil {
		t.Fatal(err)
	}
	clones, err := eng.FindFolderClones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprint(src.ID)
	want := []string{
		id + ":p|" + id + ":q",                    // 600 bytes, collapsed top-level clone
		id + ":p/x|" + id + ":q/x|" + id + ":r/x", // 300 bytes, survives: r/x has no cloned ancestor
	}
	got := cloneKeys(t, clones)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("clones:\n got %v\nwant %v", got, want)
	}
	if clones[0].TotalBytes != 600 || clones[0].FileCount != 3 || clones[1].TotalBytes != 300 || clones[1].FileCount != 2 {
		t.Fatalf("totals: %+v", clones)
	}

	groups, err := eng.FindFolderCloneGroups(ctx)
	if err != nil || len(groups) != 2 || len(groups[0].Members) != 2 || groups[0].Members[0].DirPath != "p" || groups[0].Members[0].SourceID != src.ID {
		t.Fatalf("structured groups: %+v %v", groups, err)
	}
}

func TestFindFolderClonesAcrossSourcesRootCollapse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	a := addSource(t, store, "a", t.TempDir())
	b := addSource(t, store, "b", t.TempDir())
	for _, s := range []int64{a.ID, b.ID} {
		indexHashed(t, store, s, "docs/one.txt", 10, "h1")
		indexHashed(t, store, s, "docs/sub/two.txt", 20, "h2")
	}
	eng := NewFolderEngine(store)
	if _, err := eng.BuildMerkleTrees(ctx, 0); err != nil {
		t.Fatal(err)
	}
	clones, err := eng.FindFolderClones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// "." (root) of both sources is the sole top-level clone: docs and docs/sub collapse into it.
	if len(clones) != 1 || !reflect.DeepEqual(clones[0].DirPaths, []string{fmt.Sprint(a.ID) + ":.", fmt.Sprint(b.ID) + ":."}) {
		t.Fatalf("clones: %+v", clones)
	}
	if clones[0].FileCount != 2 || clones[0].TotalBytes != 30 {
		t.Fatalf("totals: %+v", clones[0])
	}
}

func TestFindSubsetFolderClones(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	s1 := addSource(t, store, "s1", t.TempDir())
	s2 := addSource(t, store, "s2", t.TempDir())

	hashN := func(i int) string { return fmt.Sprintf("h%02d", i) }
	for i := 1; i <= 21; i++ {
		indexHashed(t, store, s1.ID, fmt.Sprintf("big/f%02d.bin", i), 1000, hashN(i))
	}
	for i := 1; i <= 20; i++ {
		indexHashed(t, store, s1.ID, fmt.Sprintf("small/g%02d.bin", i), 1000, hashN(i))
	}
	// near: 19 shared + 1 unique -> exactly 0.95 against 20-file dirs.
	for i := 1; i <= 19; i++ {
		indexHashed(t, store, s2.ID, fmt.Sprintf("near/n%02d.bin", i), 1000, hashN(i))
	}
	indexHashed(t, store, s2.ID, "near/nX.bin", 1000, "uniqueN")
	// far: 18 shared + 2 unique -> 0.90.
	for i := 1; i <= 18; i++ {
		indexHashed(t, store, s2.ID, fmt.Sprintf("far/m%02d.bin", i), 1000, hashN(i))
	}
	indexHashed(t, store, s2.ID, "far/mX.bin", 1000, "uniqueF1")
	indexHashed(t, store, s2.ID, "far/mY.bin", 1000, "uniqueF2")
	// ancestor/descendant on one source: never reported.
	indexHashed(t, store, s1.ID, "anc/in/x1.bin", 400, "z1")
	indexHashed(t, store, s1.ID, "anc/in/x2.bin", 400, "z2")
	indexHashed(t, store, s1.ID, "anc/y.bin", 400, "z3")
	// exact Merkle clones across sources: never reported as subset clones.
	indexHashed(t, store, s1.ID, "cl/c1.bin", 77, "w1")
	indexHashed(t, store, s2.ID, "cl/c1.bin", 77, "w1")

	eng := NewFolderEngine(store)
	if _, err := eng.BuildMerkleTrees(ctx, 0); err != nil {
		t.Fatal(err)
	}

	got, err := eng.FindSubsetFolderClones(ctx, 0) // default 0.95
	if err != nil {
		t.Fatal(err)
	}
	type pair struct{ p, m string }
	var pairs []pair
	for _, g := range got {
		pairs = append(pairs, pair{fmt.Sprintf("%d:%s", g.PrimarySourceID, g.PrimaryDir), fmt.Sprintf("%d:%s", g.MatchedSourceID, g.MatchedDir)})
		if g.OverlapRatio < 0.95 || g.SharedBytes <= 0 || g.SharedFiles*1000 != g.SharedBytes {
			t.Errorf("bad subset record: %+v", g)
		}
		for _, d := range []string{g.PrimaryDir, g.MatchedDir} {
			if strings.HasPrefix(d, "anc") || d == "cl" {
				t.Errorf("excluded dir reported: %+v", g)
			}
		}
	}
	if len(got) != 3 {
		t.Fatalf("default overlap: got %d pairs %v, want 3 (big~small, big~near, small~near)", len(got), pairs)
	}
	first := got[0]
	if first.PrimaryDir != "big" || first.MatchedDir != "small" || first.SharedBytes != 20000 || first.TotalBytes != 20000 || first.OverlapRatio != 1 || first.SharedFiles != 20 {
		t.Errorf("first: %+v", first)
	}
	if !sort.SliceIsSorted(got, func(i, j int) bool { return got[i].SharedBytes > got[j].SharedBytes }) {
		t.Errorf("not sorted by shared bytes desc")
	}
	var bigNear *SubsetFolderClone
	for i := range got {
		if got[i].PrimaryDir == "big" && got[i].MatchedDir == "near" {
			bigNear = &got[i]
		}
	}
	if bigNear == nil || bigNear.PrimarySourceID != s1.ID || bigNear.MatchedSourceID != s2.ID || bigNear.SharedBytes != 19000 || bigNear.OverlapRatio != 0.95 {
		t.Errorf("big~near: %+v", bigNear)
	}

	loose, err := eng.FindSubsetFolderClones(ctx, 0.85)
	if err != nil {
		t.Fatal(err)
	}
	// 6 folder pairs among big/small/near/far, plus the s1-root ~ s2-root mirror pair (0.925).
	if len(loose) != 7 {
		t.Fatalf("0.85 overlap: got %d want 7: %+v", len(loose), loose)
	}
	strict, err := eng.FindSubsetFolderClones(ctx, 1)
	if err != nil || len(strict) != 1 || strict[0].MatchedDir != "small" {
		t.Fatalf("1.0 overlap: %+v %v", strict, err)
	}
}
