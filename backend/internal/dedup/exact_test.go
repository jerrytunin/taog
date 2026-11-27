package dedup

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lukechampine.com/blake3"

	"github.com/jerrytunin/taog/internal/db"
)

func digest(parts ...[]byte) string {
	h := blake3.New(32, nil)
	for _, p := range parts {
		_, _ = h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func patterned(size int, seed byte) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = seed + byte(i*7%251)
	}
	return b
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// linkTestFile hard-links src to dst, falling back to a copy where the filesystem refuses.
func linkTestFile(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.Link(src, dst); err != nil {
		data, rerr := os.ReadFile(src)
		if rerr != nil {
			t.Fatal(rerr)
		}
		writeTestFile(t, dst, data)
	}
}

func openTestStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "dedup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func addSource(t *testing.T, store *db.Store, name, root string) db.Source {
	t.Helper()
	src, err := store.CreateSource(context.Background(), db.CreateSourceInput{Name: name, Host: "h", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func indexFile(t *testing.T, store *db.Store, srcID int64, rel string, size, device, inode int64) int64 {
	t.Helper()
	id, err := store.UpsertFile(context.Background(), db.FileRecord{
		SourceID: srcID, RelPath: rel, Filename: filepath.Base(rel), SizeBytes: size,
		MtimeNS: 1, DeviceID: device, Inode: inode,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestHashPartialBLAKE3Small(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, size := range []int{0, 1, 100, 2 * PartialEdgeBytes} {
		data := patterned(size, 3)
		p := filepath.Join(dir, "small.bin")
		writeTestFile(t, p, data)
		partial, full, err := HashPartialBLAKE3(p, int64(size))
		if err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		want := digest(data)
		if partial != want || full != want {
			t.Fatalf("size %d: partial=%s full=%s want=%s", size, partial, full, want)
		}
		viaStream, err := HashFileBLAKE3(p)
		if err != nil || viaStream != want {
			t.Fatalf("HashFileBLAKE3 size %d: %s %v", size, viaStream, err)
		}
	}
}

func TestHashPartialBLAKE3Large(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	size := 2*PartialEdgeBytes + 1
	data := patterned(size, 9)
	a := filepath.Join(dir, "a.bin")
	writeTestFile(t, a, data)
	partial, full, err := HashPartialBLAKE3(a, int64(size))
	if err != nil || full != "" {
		t.Fatalf("large: full=%q err=%v", full, err)
	}
	want := digest(data[:PartialEdgeBytes], data[size-PartialEdgeBytes:])
	if partial != want {
		t.Fatalf("partial %s want %s", partial, want)
	}

	// Mutating only the middle keeps the edge hash; mutating the tail changes it.
	mid := append([]byte(nil), data...)
	mid[size/2] ^= 0xff
	b := filepath.Join(dir, "b.bin")
	writeTestFile(t, b, mid)
	if p, _, _ := HashPartialBLAKE3(b, int64(size)); p != partial {
		t.Fatal("middle change must not affect partial hash")
	}
	tail := append([]byte(nil), data...)
	tail[size-1] ^= 0xff
	c := filepath.Join(dir, "c.bin")
	writeTestFile(t, c, tail)
	if p, _, _ := HashPartialBLAKE3(c, int64(size)); p == partial {
		t.Fatal("tail change must affect partial hash")
	}

	if _, _, err := HashPartialBLAKE3(filepath.Join(dir, "missing"), 10); err == nil {
		t.Fatal("expected error for missing file")
	}
	// Truncated relative to the recorded size.
	if _, _, err := HashPartialBLAKE3(a, int64(size)+10000); err == nil {
		t.Fatal("expected error when file is shorter than recorded size")
	}
}

func TestPhysicalKeyOf(t *testing.T) {
	t.Parallel()
	same := func(a, b db.FileRecord) bool { return PhysicalKeyOf(a) == PhysicalKeyOf(b) }
	cases := []struct {
		name string
		a, b db.FileRecord
		want bool
	}{
		{"dev+inode", db.FileRecord{ID: 1, SourceID: 1, DeviceID: 5, Inode: 9}, db.FileRecord{ID: 2, SourceID: 2, DeviceID: 5, Inode: 9}, true},
		{"different device", db.FileRecord{ID: 1, DeviceID: 5, Inode: 9}, db.FileRecord{ID: 2, DeviceID: 6, Inode: 9}, false},
		{"no device same source", db.FileRecord{ID: 1, SourceID: 1, Inode: 9}, db.FileRecord{ID: 2, SourceID: 1, Inode: 9}, true},
		{"no device other source", db.FileRecord{ID: 1, SourceID: 1, Inode: 9}, db.FileRecord{ID: 2, SourceID: 2, Inode: 9}, false},
		{"no inode never collapses", db.FileRecord{ID: 1, SourceID: 1, DeviceID: 5}, db.FileRecord{ID: 2, SourceID: 1, DeviceID: 5}, false},
		{"zero inode zero device", db.FileRecord{ID: 1, SourceID: 1}, db.FileRecord{ID: 2, SourceID: 1}, false},
		{"device-less vs device keyed", db.FileRecord{ID: 1, SourceID: 1, Inode: 9}, db.FileRecord{ID: 2, SourceID: 1, DeviceID: 9, Inode: 9}, false},
		{"same row", db.FileRecord{ID: 3}, db.FileRecord{ID: 3}, true},
	}
	for _, tc := range cases {
		if got := same(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestResolveSourcePath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	ok, err := resolveSourcePath(root, "a/b/c.txt")
	if err != nil || ok != filepath.Join(root, "a", "b", "c.txt") {
		t.Fatalf("valid path: %q %v", ok, err)
	}
	for _, bad := range []string{"../x", "a/../../x", "a/..", "/etc/passwd", `\evil`, `..\x`, "", "a/\x00b"} {
		if _, err := resolveSourcePath(root, bad); err == nil {
			t.Errorf("expected rejection of %q", bad)
		}
	}
	if _, err := resolveSourcePath("", "a"); err == nil {
		t.Error("expected rejection of empty root")
	}
}

type exactFixture struct {
	store *db.Store
	root  string
	src   db.Source
	ids   map[string]int64
}

func newExactFixture(t *testing.T) *exactFixture {
	t.Helper()
	store := openTestStore(t)
	root := t.TempDir()
	fx := &exactFixture{store: store, root: root, src: addSource(t, store, "main", root), ids: map[string]int64{}}
	abs := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	add := func(rel string, data []byte, dev, inode int64) {
		writeTestFile(t, abs(rel), data)
		fx.ids[rel] = indexFile(t, store, fx.src.ID, rel, int64(len(data)), dev, inode)
	}

	// u1/u2: same size and identical edges, different middle -> partial collision, full mismatch.
	uA := patterned(5000, 1)
	uB := append([]byte(nil), uA...)
	uB[2500] ^= 0xff
	add("u/u1.bin", uA, 0, 0)
	add("u/u2.bin", uB, 0, 0)
	// three independent identical copies
	d := patterned(10000, 2)
	add("d/d1.bin", d, 0, 0)
	add("d/d2.bin", d, 0, 0)
	add("d/d3.bin", d, 0, 0)
	// two hardlinks of inode 500 plus one independent copy
	h := patterned(8000, 3)
	add("h/h1.bin", h, 1, 500)
	linkTestFile(t, abs("h/h1.bin"), abs("h/h2.bin"))
	fx.ids["h/h2.bin"] = indexFile(t, store, fx.src.ID, "h/h2.bin", 8000, 1, 500)
	add("h/h3.bin", h, 0, 0)
	// hardlink-only size group
	l := patterned(3000, 4)
	add("l/l1.bin", l, 1, 600)
	linkTestFile(t, abs("l/l1.bin"), abs("l/l2.bin"))
	fx.ids["l/l2.bin"] = indexFile(t, store, fx.src.ID, "l/l2.bin", 3000, 1, 600)
	// tiny identical files (full digest is a by-product of the edge read)
	s := patterned(100, 5)
	add("s/s1.bin", s, 0, 0)
	add("s/s2.bin", s, 0, 0)
	// unique size, empty files
	add("only/one.bin", patterned(777, 6), 0, 0)
	add("empty/e1", nil, 0, 0)
	add("empty/e2", nil, 0, 0)
	return fx
}

func TestExactEngineRunThreeStages(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newExactFixture(t)
	engine := NewExactEngine(fx.store, 4)

	rep, err := engine.Run(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stage1Candidates != 12 {
		t.Errorf("Stage1Candidates=%d want 12", rep.Stage1Candidates)
	}
	if rep.Stage2Hashed != 9 {
		t.Errorf("Stage2Hashed=%d want 9 (hardlink-only group costs nothing, h1/h2 share one read)", rep.Stage2Hashed)
	}
	if rep.Stage3Hashed != 7 {
		t.Errorf("Stage3Hashed=%d want 7 (tiny files reuse stage 2 digest)", rep.Stage3Hashed)
	}
	if rep.Stage3HardlinkReused != 1 {
		t.Errorf("Stage3HardlinkReused=%d want 1", rep.Stage3HardlinkReused)
	}
	if rep.HardlinkOnlyGroups != 1 {
		t.Errorf("HardlinkOnlyGroups=%d want 1", rep.HardlinkOnlyGroups)
	}
	if want := int64(2*10000 + 8000 + 100); rep.TotalWastedBytes != want {
		t.Errorf("TotalWastedBytes=%d want %d", rep.TotalWastedBytes, want)
	}
	if len(rep.Groups) != 4 {
		t.Fatalf("groups=%d want 4: %+v", len(rep.Groups), rep.Groups)
	}

	byHash := map[string]ExactGroup{}
	wantOrder := []int64{10000, 8000, 100, 3000}
	for i, g := range rep.Groups {
		if g.SizeBytes != wantOrder[i] {
			t.Errorf("group %d size=%d want %d", i, g.SizeBytes, wantOrder[i])
		}
		byHash[g.BLAKE3Hash] = g
	}
	d := rep.Groups[0]
	if d.PhysicalCopies != 3 || d.HardlinkCount != 0 || d.AlreadyHardlinked || d.WastedBytes != 20000 || len(d.FileIDs) != 3 {
		t.Errorf("d group: %+v", d.DuplicateGroup)
	}
	h := rep.Groups[1]
	if h.PhysicalCopies != 2 || h.HardlinkCount != 1 || h.AlreadyHardlinked || h.WastedBytes != 8000 || len(h.Files) != 3 {
		t.Errorf("h group (WastedBytes must be 1x size, not 2x): %+v hardlinks=%d copies=%d", h.DuplicateGroup, h.HardlinkCount, h.PhysicalCopies)
	}
	if h.BLAKE3Hash != digest(patterned(8000, 3)) {
		t.Errorf("h hash wrong: %s", h.BLAKE3Hash)
	}
	s := rep.Groups[2]
	if s.PhysicalCopies != 2 || s.WastedBytes != 100 || s.BLAKE3Hash != digest(patterned(100, 5)) {
		t.Errorf("s group: %+v", s)
	}
	l := rep.Groups[3]
	if !l.AlreadyHardlinked || l.PhysicalCopies != 1 || l.HardlinkCount != 1 || l.WastedBytes != 0 {
		t.Errorf("l group: %+v", l)
	}

	// Persisted state: u1/u2 collided on partial but differ in full hash; every collider is hashed.
	files, err := fx.store.ListSizeDuplicateCandidates(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]db.FileRecord{}
	for _, f := range files {
		got[f.RelPath] = f
	}
	if got["u/u1.bin"].Blake3Hash == "" || got["u/u1.bin"].Blake3Hash == got["u/u2.bin"].Blake3Hash {
		t.Errorf("u files must be fully hashed and differ")
	}
	if got["u/u1.bin"].PartialHash != got["u/u2.bin"].PartialHash || got["u/u1.bin"].PartialHash == "" {
		t.Errorf("u files must share partial hash")
	}
	if got["h/h1.bin"].Blake3Hash == "" || got["h/h1.bin"].Blake3Hash != got["h/h2.bin"].Blake3Hash {
		t.Errorf("hardlink hash not propagated: %+v", got["h/h2.bin"])
	}
	if got["l/l1.bin"].PartialHash != "" || got["l/l1.bin"].Blake3Hash != "" {
		t.Errorf("hardlink-only group must stay unhashed (zero disk reads)")
	}

	// A second run reads nothing and reports identically.
	rep2, err := engine.Run(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Stage2Hashed != 0 || rep2.Stage3Hashed != 0 || rep2.TotalWastedBytes != rep.TotalWastedBytes {
		t.Errorf("re-run did disk work or diverged: %+v", rep2)
	}

	// ListExactGroups is a pure DB query: it works with every file deleted from disk.
	if err := os.RemoveAll(fx.root); err != nil {
		t.Fatal(err)
	}
	plain, exact, err := engine.ListExactGroups(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 3 || len(exact) != 3 {
		// the hardlink-only group has no hash, so only the three hashed groups exist
		t.Fatalf("ListExactGroups: %d/%d groups", len(plain), len(exact))
	}
	for i := range plain {
		if plain[i].BLAKE3Hash != exact[i].BLAKE3Hash || plain[i].WastedBytes != exact[i].WastedBytes {
			t.Errorf("plain/exact mismatch at %d", i)
		}
	}
	if exact[0].WastedBytes != 20000 || exact[1].WastedBytes != 8000 || exact[1].HardlinkCount != 1 {
		t.Errorf("ListExactGroups accounting: %+v", exact[1])
	}
}

func TestExactEngineHardlinkOnlyNoDiskReads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	root := t.TempDir() // files intentionally absent: any disk read would fail to hash
	src := addSource(t, store, "main", root)
	for _, rel := range []string{"a", "b", "c"} {
		indexFile(t, store, src.ID, rel, 4096, 7, 42)
	}
	rep, err := NewExactEngine(store, 2).Run(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stage2Hashed != 0 || rep.Stage3Hashed != 0 || rep.HardlinkOnlyGroups != 1 || rep.TotalWastedBytes != 0 {
		t.Fatalf("report: %+v", rep)
	}
	g := rep.Groups[0]
	if !g.AlreadyHardlinked || g.PhysicalCopies != 1 || g.HardlinkCount != 2 || g.WastedBytes != 0 {
		t.Fatalf("group: %+v", g)
	}
}

func TestExactEngineNoInodeNeverCollapses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	root := t.TempDir()
	src := addSource(t, store, "main", root)
	data := patterned(6000, 8)
	for _, rel := range []string{"x1", "x2"} {
		writeTestFile(t, filepath.Join(root, rel), data)
		indexFile(t, store, src.ID, rel, 6000, 9, 0) // device known, inode unknown
	}
	rep, err := NewExactEngine(store, 1).Run(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Groups) != 1 || rep.Groups[0].PhysicalCopies != 2 || rep.Groups[0].WastedBytes != 6000 || rep.HardlinkOnlyGroups != 0 {
		t.Fatalf("report: %+v", rep)
	}
}

func TestExactEngineSkipsEscapingAndMissingPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()
	root := filepath.Join(base, "root")
	data := patterned(5000, 11)
	writeTestFile(t, filepath.Join(root, "inside.bin"), data)
	writeTestFile(t, filepath.Join(base, "outside.bin"), data) // reachable only via ..
	src := addSource(t, store, "main", root)
	indexFile(t, store, src.ID, "inside.bin", 5000, 0, 0)
	escID := indexFile(t, store, src.ID, "../outside.bin", 5000, 0, 0)
	indexFile(t, store, src.ID, "gone.bin", 5000, 0, 0) // not on disk

	rep, err := NewExactEngine(store, 2).Run(ctx, 0)
	if err != nil {
		t.Fatalf("unreadable files must not fail the run: %v", err)
	}
	if len(rep.Groups) != 0 || rep.Stage2Hashed != 1 {
		t.Fatalf("report: %+v", rep)
	}
	files, _ := store.ListSizeDuplicateCandidates(ctx, 0)
	for _, f := range files {
		if f.ID == escID && f.PartialHash != "" {
			t.Fatal("path-escaping file was hashed")
		}
	}
}

func TestExactEngineSourceScopeAndCrossSource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openTestStore(t)
	rootA, rootB := t.TempDir(), t.TempDir()
	a := addSource(t, store, "a", rootA)
	b := addSource(t, store, "b", rootB)
	data := patterned(9000, 12)
	writeTestFile(t, filepath.Join(rootA, "f.bin"), data)
	writeTestFile(t, filepath.Join(rootB, "f.bin"), data)
	indexFile(t, store, a.ID, "f.bin", 9000, 0, 77)
	indexFile(t, store, b.ID, "f.bin", 9000, 0, 77) // same inode number, different source: distinct

	engine := NewExactEngine(store, 0) // clamps to 1
	rep, err := engine.Run(ctx, a.ID)
	if err != nil || len(rep.Groups) != 0 || rep.Stage1Candidates != 0 {
		t.Fatalf("scoped to one source: %+v %v", rep, err)
	}
	rep, err = engine.Run(ctx, 0)
	if err != nil || len(rep.Groups) != 1 || rep.Groups[0].PhysicalCopies != 2 || rep.Groups[0].WastedBytes != 9000 {
		t.Fatalf("cross source: %+v %v", rep, err)
	}
}

func TestExactEngineContextCancelled(t *testing.T) {
	t.Parallel()
	fx := newExactFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewExactEngine(fx.store, 2).Run(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestExactEngineConcurrencyDeterministic(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var firstHashes []string
	for _, c := range []int{1, 16} {
		fx := newExactFixture(t)
		rep, err := NewExactEngine(fx.store, c).Run(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		var hs []string
		for _, g := range rep.Groups {
			hs = append(hs, g.BLAKE3Hash+":"+strings.Repeat("x", g.PhysicalCopies))
		}
		if firstHashes == nil {
			firstHashes = hs
			continue
		}
		if strings.Join(hs, ",") != strings.Join(firstHashes, ",") {
			t.Fatalf("concurrency changed results:\n%v\n%v", firstHashes, hs)
		}
	}
}
