package remediate

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/health"
)

// ---------------------------------------------------------------------------
// Fixture
// ---------------------------------------------------------------------------

var fixedNow = time.Date(2026, 11, 27, 13, 14, 15, 0, time.UTC)

type fixture struct {
	t         *testing.T
	ctx       context.Context
	store     *db.Store
	src       db.Source
	root      string
	qdir      string
	engine    *Engine
	nextInode int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "taog.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	fx := &fixture{t: t, ctx: context.Background(), store: store, nextInode: 1000}
	fx.root, fx.src = fx.addSource("primary")
	fx.qdir = filepath.Join(t.TempDir(), "quarantine")
	fx.engine = NewEngine(store, health.NewScrubber(store, 1), fx.qdir)
	fx.engine.now = func() time.Time { return fixedNow }
	return fx
}

func (fx *fixture) addSource(name string) (string, db.Source) {
	fx.t.Helper()
	root := fx.t.TempDir()
	src, err := fx.store.CreateSource(fx.ctx, db.CreateSourceInput{Name: name, Host: "local", RootPath: root})
	if err != nil {
		fx.t.Fatalf("CreateSource: %v", err)
	}
	return root, src
}

func writeFile(t *testing.T, root, rel string, data []byte) string {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return abs
}

// index records an existing file the way the scanner + exact dedup would: size, mtime_ns, a unique
// fake (device, inode) and the full BLAKE3 digest.
func (fx *fixture) index(src db.Source, rel string) db.FileRecord {
	fx.t.Helper()
	abs := filepath.Join(src.RootPath, filepath.FromSlash(rel))
	info, err := os.Stat(abs)
	if err != nil {
		fx.t.Fatal(err)
	}
	digest, _, err := hashPath(fx.ctx, abs)
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.nextInode++
	id, err := fx.store.UpsertFile(fx.ctx, db.FileRecord{
		SourceID: src.ID, RelPath: rel, Filename: filepath.Base(rel),
		Ext:       strings.TrimPrefix(filepath.Ext(rel), "."),
		SizeBytes: info.Size(), MtimeNS: info.ModTime().UnixNano(), DeviceID: 7, Inode: fx.nextInode,
		MagicMime: "application/octet-stream", Blake3Hash: digest,
	})
	if err != nil {
		fx.t.Fatal(err)
	}
	return fx.get(id)
}

func (fx *fixture) addIn(src db.Source, rel string, data []byte) db.FileRecord {
	fx.t.Helper()
	writeFile(fx.t, src.RootPath, rel, data)
	return fx.index(src, rel)
}

func (fx *fixture) add(rel string, data []byte) db.FileRecord {
	fx.t.Helper()
	return fx.addIn(fx.src, rel, data)
}

func (fx *fixture) get(id int64) db.FileRecord {
	fx.t.Helper()
	f, err := fx.store.GetFileByID(fx.ctx, id)
	if err != nil {
		fx.t.Fatal(err)
	}
	return f
}

func (fx *fixture) gone(id int64) {
	fx.t.Helper()
	if _, err := fx.store.GetFileByID(fx.ctx, id); !errors.Is(err, db.ErrFileNotFound) {
		fx.t.Fatalf("expected row %d to be deleted, got %v", id, err)
	}
}

func (fx *fixture) abs(rel string) string {
	return filepath.Join(fx.root, filepath.FromSlash(rel))
}

func (fx *fixture) tag(fileID int64, name string) {
	fx.t.Helper()
	tg, err := fx.store.CreateTag(fx.ctx, name, "")
	if errors.Is(err, db.ErrDuplicateTag) {
		tags, _ := fx.store.ListTags(fx.ctx)
		for _, x := range tags {
			if strings.EqualFold(x.Name, name) {
				tg = x
			}
		}
	} else if err != nil {
		fx.t.Fatal(err)
	}
	if err := fx.store.AttachFileTag(fx.ctx, fileID, tg.ID); err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *fixture) protect(prefix string) {
	fx.t.Helper()
	if _, err := fx.store.CreateProtectedPath(fx.ctx, prefix, "test"); err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *fixture) exec(req ExecuteRequest) ExecuteReport {
	fx.t.Helper()
	rep, err := fx.engine.Execute(fx.ctx, req)
	if err != nil {
		fx.t.Fatalf("Execute(%+v): %v", req, err)
	}
	return rep
}

func single(t *testing.T, rep ExecuteReport) ItemResult {
	t.Helper()
	if len(rep.Results) != 1 {
		t.Fatalf("expected 1 result, got %+v", rep.Results)
	}
	return rep.Results[0]
}

func expectItem(t *testing.T, res ItemResult, status ItemStatus, target error) {
	t.Helper()
	if res.Status != status {
		t.Fatalf("expected status %s, got %s (%s)", status, res.Status, res.Error)
	}
	if target != nil && !errors.Is(res.Err, target) {
		t.Fatalf("expected error %v, got %v", target, res.Err)
	}
	failed := status == StatusSkipped || status == StatusFailed
	if failed != (res.Err != nil) || failed != (res.Error != "") {
		t.Fatalf("status %s inconsistent with error %v / %q", status, res.Err, res.Error)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustExist(t *testing.T, path string, want []byte) {
	t.Helper()
	if got := readFile(t, path); !bytes.Equal(got, want) {
		t.Fatalf("%s content changed (%d bytes, want %d)", path, len(got), len(want))
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to be gone, got %v", path, err)
	}
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

func assertNoTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), linkTempPrefix) {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func randomBytes(seed int64, n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// requireSymlinks skips when the platform/user cannot create symlinks (e.g. Windows without
// Developer Mode).
func requireSymlinks(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "t")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "l")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func jpegBytes() []byte {
	return append([]byte("\xFF\xD8\xFF\xE0\x00\x10JFIF\x00"), randomBytes(3, 256)...)
}

// ---------------------------------------------------------------------------
// Guard: IsProtected / tags
// ---------------------------------------------------------------------------

func TestIsProtectedSegmentBoundaries(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	keep := filepath.Join(base, "keep")
	keep2 := filepath.Join(base, "keep2")
	for _, d := range []string{keep, keep2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sep := string(filepath.Separator)
	cases := []struct {
		name     string
		path     string
		prefixes []string
		want     bool
	}{
		{"child", filepath.Join(keep, "a.txt"), []string{keep}, true},
		{"nested missing", filepath.Join(keep, "x", "y", "z.txt"), []string{keep}, true},
		{"exact", keep, []string{keep}, true},
		{"sibling with shared prefix", filepath.Join(keep2, "a.txt"), []string{keep}, false},
		{"trailing separator", filepath.Join(keep, "a.txt"), []string{keep + sep}, true},
		{"uncleaned prefix", filepath.Join(keep, "a.txt"), []string{filepath.Join(base, "other") + sep + ".." + sep + "keep"}, true},
		{"uncleaned path escaping", filepath.Join(keep, "..", "keep2", "a.txt"), []string{keep}, false},
		{"parent is not protected", base, []string{keep}, false},
		{"empty prefixes ignored", filepath.Join(keep, "a.txt"), []string{"", "  "}, false},
		{"posix literal", "/mnt/keep/a.txt", []string{"/mnt/keep"}, true},
		{"posix sibling", "/mnt/keep2/a.txt", []string{"/mnt/keep"}, false},
		{"posix longer name", "/mnt/keeper", []string{"/mnt/keep"}, false},
		{"second prefix matches", "/mnt/keep2/a.txt", []string{"/mnt/keep", "/mnt/keep2"}, true},
	}
	for _, tc := range cases {
		got, prefix := IsProtected(tc.path, tc.prefixes)
		if got != tc.want {
			t.Errorf("%s: IsProtected(%q, %q) = %v (%q), want %v", tc.name, tc.path, tc.prefixes, got, prefix, tc.want)
		}
		if got && prefix == "" {
			t.Errorf("%s: matched without returning the prefix", tc.name)
		}
	}

	if ok, prefix := IsProtected("/mnt/keep2/a.txt", []string{"/mnt/keep", "/mnt/keep2"}); !ok || prefix != "/mnt/keep2" {
		t.Fatalf("expected the matching prefix to be returned, got %v %q", ok, prefix)
	}
	if runtime.GOOS == "windows" {
		if ok, _ := IsProtected(strings.ToUpper(filepath.Join(keep, "a.txt")), []string{keep}); !ok {
			t.Fatal("Windows paths must match case-insensitively")
		}
	}
}

func TestIsProtectedResolvesSymlinks(t *testing.T) {
	t.Parallel()
	requireSymlinks(t)
	base := t.TempDir()
	keep := filepath.Join(base, "keep")
	if err := os.MkdirAll(keep, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, keep, "a.txt", []byte("a"))
	link := filepath.Join(base, "alias")
	if err := os.Symlink(keep, link); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if ok, _ := IsProtected(filepath.Join(link, "a.txt"), []string{keep}); !ok {
		t.Fatal("path reached through a symlinked directory must be protected")
	}
	if ok, _ := IsProtected(filepath.Join(keep, "a.txt"), []string{link}); !ok {
		t.Fatal("a symlinked prefix must protect its real target")
	}
	if ok, _ := IsProtected(filepath.Join(base, "aliased.txt"), []string{link}); ok {
		t.Fatal("segment boundary must hold for symlinked prefixes")
	}
}

func TestKeepForeverTagAndDestructiveModes(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"keep-forever", "#keep-forever", "#KEEP-FOREVER", " Keep-Forever "} {
		if !IsKeepForeverTag(name) {
			t.Errorf("IsKeepForeverTag(%q) = false", name)
		}
	}
	for _, name := range []string{"keep", "#keep-forever2", "##keep-forever", "archive", ""} {
		if IsKeepForeverTag(name) {
			t.Errorf("IsKeepForeverTag(%q) = true", name)
		}
	}
	if !HasKeepForeverTag([]db.TagRecord{{Name: "archive"}, {Name: "#Keep-Forever"}}) || HasKeepForeverTag(nil) {
		t.Fatal("HasKeepForeverTag misbehaves")
	}
	for _, m := range []ActionMode{ModeDelete, ModeQuarantine, ModeHardlink, ModeSymlink} {
		if !m.IsDestructive() {
			t.Errorf("%s should be destructive", m)
		}
	}
	for _, m := range []ActionMode{ModeFixExt, ModeHealBitRot} {
		if m.IsDestructive() {
			t.Errorf("%s should not be destructive", m)
		}
	}
}

// ---------------------------------------------------------------------------
// Smart auto-selection
// ---------------------------------------------------------------------------

func selFiles() []db.FileRecord {
	return []db.FileRecord{
		{ID: 1, SourceID: 1, RelPath: "a/b/c/long.txt", MtimeNS: 300},
		{ID: 2, SourceID: 1, RelPath: "s.txt", MtimeNS: 100},
		{ID: 3, SourceID: 1, RelPath: "x/mid.txt", MtimeNS: 200},
	}
}

func candIDs(c []db.FileRecord) []int64 {
	out := make([]int64, 0, len(c))
	for _, f := range c {
		out = append(out, f.ID)
	}
	return out
}

func equalIDs(got []int64, want ...int64) bool {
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

func TestSelectKeepRules(t *testing.T) {
	t.Parallel()
	cases := []struct {
		rule       string
		priority   []string
		keep       int64
		candidates []int64
	}{
		{RuleKeepNewest, nil, 1, []int64{2, 3}},
		{RuleKeepOldest, nil, 2, []int64{1, 3}},
		{RuleKeepShortestPath, nil, 2, []int64{1, 3}},
		{RuleKeepLongestPath, nil, 1, []int64{2, 3}},
		{RuleKeepPathPriority, []string{"x", "a"}, 3, []int64{1, 2}},
		{RuleKeepPathPriority, []string{"nomatch", "a/b"}, 1, []int64{2, 3}},
		{RuleKeepPathPriority, []string{"x/mi"}, 2, []int64{1, 3}}, // no segment match: falls back to shortest path
		{" KEEP_NEWEST ", nil, 1, []int64{2, 3}},
	}
	for _, tc := range cases {
		keep, cands, err := SelectKeep(selFiles(), tc.rule, tc.priority, nil, nil)
		if err != nil {
			t.Fatalf("%s %v: %v", tc.rule, tc.priority, err)
		}
		if keep.ID != tc.keep || !equalIDs(candIDs(cands), tc.candidates...) {
			t.Errorf("%s %v: keep %d candidates %v, want %d %v", tc.rule, tc.priority, keep.ID, candIDs(cands), tc.keep, tc.candidates)
		}
	}
}

func TestSelectKeepNeverCandidatesProtectedOrKeepForever(t *testing.T) {
	t.Parallel()
	// Protected file is retained even though the rule did not pick it.
	keep, cands, err := SelectKeep(selFiles(), RuleKeepOldest, nil, []string{"a"}, nil)
	if err != nil || keep.ID != 2 || !equalIDs(candIDs(cands), 3) {
		t.Fatalf("protected: keep %d candidates %v err %v", keep.ID, candIDs(cands), err)
	}
	// A protected file can still be the keep.
	keep, cands, _ = SelectKeep(selFiles(), RuleKeepNewest, nil, []string{"a/b"}, nil)
	if keep.ID != 1 || !equalIDs(candIDs(cands), 2, 3) {
		t.Fatalf("protected keep: keep %d candidates %v", keep.ID, candIDs(cands))
	}
	// keep-forever ids are retained.
	keep, cands, _ = SelectKeep(selFiles(), RuleKeepNewest, nil, nil, map[int64]bool{3: true})
	if keep.ID != 1 || !equalIDs(candIDs(cands), 2) {
		t.Fatalf("keep-forever: keep %d candidates %v", keep.ID, candIDs(cands))
	}
	// Segment boundary: "x/mi" does not protect "x/mid.txt".
	_, cands, _ = SelectKeep(selFiles(), RuleKeepNewest, nil, []string{"x/mi"}, nil)
	if !equalIDs(candIDs(cands), 2, 3) {
		t.Fatalf("segment boundary: candidates %v", candIDs(cands))
	}
	// A rooted prefix cannot be compared with source-relative paths: fail closed.
	keep, cands, _ = SelectKeep(selFiles(), RuleKeepNewest, nil, []string{"/mnt/keep"}, nil)
	if keep.ID != 1 || len(cands) != 0 {
		t.Fatalf("fail closed: keep %d candidates %v", keep.ID, candIDs(cands))
	}
	// Rooted rel_paths are matched against rooted prefixes precisely.
	base := t.TempDir()
	files := []db.FileRecord{
		{ID: 10, RelPath: filepath.Join(base, "keep", "a.txt"), MtimeNS: 1},
		{ID: 11, RelPath: filepath.Join(base, "keep2", "a.txt"), MtimeNS: 2},
		{ID: 12, RelPath: filepath.Join(base, "other", "a.txt"), MtimeNS: 3},
	}
	keep, cands, _ = SelectKeep(files, RuleKeepNewest, nil, []string{filepath.Join(base, "keep")}, nil)
	if keep.ID != 12 || !equalIDs(candIDs(cands), 11) {
		t.Fatalf("rooted: keep %d candidates %v", keep.ID, candIDs(cands))
	}
	// A row listed twice is never both keep and candidate.
	dup := append(selFiles(), selFiles()[0])
	keep, cands, _ = SelectKeep(dup, RuleKeepNewest, nil, nil, nil)
	if keep.ID != 1 || !equalIDs(candIDs(cands), 2, 3) {
		t.Fatalf("duplicates: keep %d candidates %v", keep.ID, candIDs(cands))
	}
}

func TestSelectKeepErrors(t *testing.T) {
	t.Parallel()
	if _, _, err := SelectKeep(selFiles(), "keep_biggest", nil, nil, nil); !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule, got %v", err)
	}
	if _, _, err := SelectKeep(selFiles(), RuleKeepPathPriority, []string{" "}, nil, nil); !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule for missing priorities, got %v", err)
	}
	if _, _, err := SelectKeep(nil, RuleKeepNewest, nil, nil, nil); err == nil {
		t.Fatal("expected error for empty input")
	}
	if _, _, err := SelectKeep([]db.FileRecord{{RelPath: "a"}}, RuleKeepNewest, nil, nil, nil); err == nil {
		t.Fatal("expected error for rows without ids")
	}
}

func TestAutoSelectResolvesRootsAndTags(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := []byte("same bytes")
	orig := fx.add("originals/x.txt", data)
	mid := fx.add("mid/x.txt", data)
	newest := fx.add("new/x.txt", data)
	// Make mtimes strictly ordered regardless of filesystem timestamp granularity.
	for i, f := range []db.FileRecord{orig, mid, newest} {
		f.MtimeNS = int64(i + 1)
		if _, err := fx.store.UpsertFile(fx.ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	fx.protect(fx.abs("originals"))

	keep, cands, err := fx.engine.AutoSelect(fx.ctx, []int64{orig.ID, mid.ID, newest.ID}, RuleKeepNewest, nil)
	if err != nil {
		t.Fatalf("AutoSelect: %v", err)
	}
	if keep.ID != newest.ID || !equalIDs(candIDs(cands), mid.ID) {
		t.Fatalf("keep %d candidates %v", keep.ID, candIDs(cands))
	}

	fx.tag(mid.ID, "#Keep-Forever")
	keep, cands, err = fx.engine.AutoSelect(fx.ctx, []int64{orig.ID, mid.ID, newest.ID}, RuleKeepOldest, nil)
	if err != nil || keep.ID != orig.ID || !equalIDs(candIDs(cands), newest.ID) {
		t.Fatalf("keep %d candidates %v err %v", keep.ID, candIDs(cands), err)
	}

	keep, _, err = fx.engine.AutoSelect(fx.ctx, []int64{orig.ID, mid.ID, newest.ID}, RuleKeepPathPriority, []string{fx.abs("mid")})
	if err != nil || keep.ID != mid.ID {
		t.Fatalf("path priority: keep %d err %v", keep.ID, err)
	}
	if _, _, err := fx.engine.AutoSelect(fx.ctx, []int64{9999}, RuleKeepNewest, nil); !errors.Is(err, db.ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Engine: request validation
// ---------------------------------------------------------------------------

func TestExecuteRequestValidation(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	a := fx.add("a.txt", []byte("a"))
	gone := fx.add("gone.txt", []byte("g"))
	if err := os.Remove(fx.abs("gone.txt")); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		engine *Engine
		req    ExecuteRequest
		want   error
	}{
		{"unknown mode", fx.engine, ExecuteRequest{Mode: "shred", TargetFileIDs: []int64{a.ID}}, ErrInvalidRequest},
		{"no targets", fx.engine, ExecuteRequest{Mode: ModeDelete}, ErrInvalidRequest},
		{"events outside heal", fx.engine, ExecuteRequest{Mode: ModeDelete, BitRotEventIDs: []int64{1}}, ErrInvalidRequest},
		{"hardlink without keep", fx.engine, ExecuteRequest{Mode: ModeHardlink, TargetFileIDs: []int64{a.ID}}, ErrMissingKeepFile},
		{"symlink without keep", fx.engine, ExecuteRequest{Mode: ModeSymlink, TargetFileIDs: []int64{a.ID}}, ErrMissingKeepFile},
		{"unknown keep", fx.engine, ExecuteRequest{Mode: ModeHardlink, TargetFileIDs: []int64{a.ID}, KeepFileID: 9999}, ErrMissingKeepFile},
		{"keep missing on disk", fx.engine, ExecuteRequest{Mode: ModeHardlink, TargetFileIDs: []int64{a.ID}, KeepFileID: gone.ID}, ErrMissingKeepFile},
		{"keep missing for delete", fx.engine, ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{a.ID}, KeepFileID: gone.ID}, ErrMissingKeepFile},
		{"no quarantine dir", NewEngine(fx.store, nil, ""), ExecuteRequest{Mode: ModeQuarantine, TargetFileIDs: []int64{a.ID}}, ErrInvalidRequest},
		{"heal without scrubber", NewEngine(fx.store, nil, fx.qdir), ExecuteRequest{Mode: ModeHealBitRot, BitRotEventIDs: []int64{1}}, ErrInvalidRequest},
	}
	for _, tc := range cases {
		rep, err := tc.engine.Execute(fx.ctx, tc.req)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: expected %v, got %v", tc.name, tc.want, err)
		}
		if len(rep.Results) != 0 {
			t.Errorf("%s: no item may be processed, got %+v", tc.name, rep.Results)
		}
	}
	if _, err := fx.engine.Execute(fx.ctx, ExecuteRequest{Mode: ModeHardlink, TargetFileIDs: []int64{a.ID}, KeepFileID: 9999}); !errors.Is(err, db.ErrFileNotFound) {
		t.Fatalf("keep error should wrap the cause: %v", err)
	}
	mustExist(t, fx.abs("a.txt"), []byte("a"))

	ctx, cancel := context.WithCancel(fx.ctx)
	cancel()
	if _, err := fx.engine.Execute(ctx, ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{a.ID}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	mustExist(t, fx.abs("a.txt"), []byte("a"))
}

// ---------------------------------------------------------------------------
// Engine: delete + shared guards
// ---------------------------------------------------------------------------

func TestExecuteDeleteDryRunThenReal(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := []byte("duplicate content")
	f := fx.add("docs/dup.txt", data)

	rep := fx.exec(ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{f.ID}, DryRun: true})
	res := single(t, rep)
	expectItem(t, res, StatusPlanned, nil)
	if !rep.DryRun || rep.Succeeded != 1 || rep.BytesReclaimed != int64(len(data)) || res.Path != fx.abs("docs/dup.txt") {
		t.Fatalf("unexpected dry-run report %+v", rep)
	}
	mustExist(t, fx.abs("docs/dup.txt"), data)
	fx.get(f.ID)

	rep = fx.exec(ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{f.ID}})
	expectItem(t, single(t, rep), StatusSucceeded, nil)
	if rep.Succeeded != 1 || rep.BytesReclaimed != int64(len(data)) {
		t.Fatalf("unexpected report %+v", rep)
	}
	mustNotExist(t, fx.abs("docs/dup.txt"))
	fx.gone(f.ID)
}

func TestExecuteProtectedPathGuard(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := []byte("reference copy")
	keep := fx.add("keep/ref.txt", data)
	sibling := fx.add("keep2/copy.txt", data)
	img := fx.add("keep/photo.png", jpegBytes())
	fx.protect(fx.abs("keep"))

	for _, mode := range []ActionMode{ModeDelete, ModeQuarantine, ModeFixExt} {
		for _, dry := range []bool{true, false} {
			rep := fx.exec(ExecuteRequest{Mode: mode, TargetFileIDs: []int64{keep.ID, img.ID}, DryRun: dry})
			if rep.Skipped != 2 || rep.Succeeded != 0 || rep.BytesReclaimed != 0 {
				t.Fatalf("%s dry=%v: expected both protected files skipped, got %+v", mode, dry, rep)
			}
			for _, r := range rep.Results {
				expectItem(t, r, StatusSkipped, ErrProtectedPath)
			}
		}
	}
	// Linking modes protect the target, not the keep file: a protected keep is fine.
	rep := fx.exec(ExecuteRequest{Mode: ModeHardlink, TargetFileIDs: []int64{keep.ID}, KeepFileID: sibling.ID})
	expectItem(t, single(t, rep), StatusSkipped, ErrProtectedPath)
	rep = fx.exec(ExecuteRequest{Mode: ModeHardlink, TargetFileIDs: []int64{sibling.ID}, KeepFileID: keep.ID})
	expectItem(t, single(t, rep), StatusSucceeded, nil)

	mustExist(t, fx.abs("keep/ref.txt"), data)
	mustExist(t, fx.abs("keep/photo.png"), jpegBytes())
	fx.get(keep.ID)
	fx.get(img.ID)
}

func TestExecuteKeepForeverGuard(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := []byte("cherished")
	keeper := fx.add("a/keeper.txt", data)
	other := fx.add("b/other.txt", data)
	fx.tag(keeper.ID, "#KEEP-FOREVER")

	for _, mode := range []ActionMode{ModeDelete, ModeQuarantine, ModeHardlink, ModeSymlink} {
		rep := fx.exec(ExecuteRequest{Mode: mode, TargetFileIDs: []int64{keeper.ID}, KeepFileID: other.ID})
		expectItem(t, single(t, rep), StatusSkipped, ErrProtectedPath)
	}
	mustExist(t, fx.abs("a/keeper.txt"), data)
	fx.get(keeper.ID)

	// The plain "keep-forever" spelling is honoured too.
	plain := fx.add("c/plain.txt", data)
	fx.tag(plain.ID, "keep-forever")
	rep := fx.exec(ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{plain.ID}})
	expectItem(t, single(t, rep), StatusSkipped, ErrProtectedPath)

	// Fixing an extension keeps the file (and its tags), so it is allowed.
	img := fx.add("c/pic.png", jpegBytes())
	fx.tag(img.ID, "#keep-forever")
	rep = fx.exec(ExecuteRequest{Mode: ModeFixExt, TargetFileIDs: []int64{img.ID}})
	expectItem(t, single(t, rep), StatusSucceeded, nil)
	if tags, _ := fx.store.ListFileTags(fx.ctx, img.ID); !HasKeepForeverTag(tags) {
		t.Fatal("tag lost by fix_extension")
	}
}

func TestExecuteDeleteRefusesChangedOrMismatchedTargets(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	changed := fx.add("changed.txt", []byte("original"))
	writeFile(t, fx.root, "changed.txt", []byte("edited after the scan"))
	rep := fx.exec(ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{changed.ID}})
	expectItem(t, single(t, rep), StatusFailed, ErrTargetChanged)
	mustExist(t, fx.abs("changed.txt"), []byte("edited after the scan"))

	keep := fx.add("keep.txt", []byte("AAAA"))
	diff := fx.add("diff.txt", []byte("BBBB"))
	rep = fx.exec(ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{diff.ID, keep.ID}, KeepFileID: keep.ID})
	if len(rep.Results) != 2 {
		t.Fatalf("unexpected results %+v", rep.Results)
	}
	expectItem(t, rep.Results[0], StatusFailed, ErrHashMismatch)
	expectItem(t, rep.Results[1], StatusSkipped, nil) // the keep file itself is never a target
	mustExist(t, fx.abs("diff.txt"), []byte("BBBB"))
	mustExist(t, fx.abs("keep.txt"), []byte("AAAA"))

	same := fx.add("same.txt", []byte("AAAA"))
	rep = fx.exec(ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{same.ID}, KeepFileID: keep.ID})
	expectItem(t, single(t, rep), StatusSucceeded, nil)
	mustNotExist(t, fx.abs("same.txt"))
	mustExist(t, fx.abs("keep.txt"), []byte("AAAA"))
}

func TestExecuteRejectsUnsafePaths(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	outsideDir := t.TempDir()
	writeFile(t, outsideDir, "victim.txt", []byte("outside"))

	id, err := fx.store.UpsertFile(fx.ctx, db.FileRecord{SourceID: fx.src.ID, RelPath: "../victim.txt", Filename: "victim.txt"})
	if err != nil {
		t.Fatal(err)
	}
	rep := fx.exec(ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{id}})
	expectItem(t, single(t, rep), StatusFailed, ErrUnsafePath)

	missing, err := fx.store.UpsertFile(fx.ctx, db.FileRecord{SourceID: fx.src.ID, RelPath: "nowhere.txt", Filename: "nowhere.txt"})
	if err != nil {
		t.Fatal(err)
	}
	rep = fx.exec(ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{missing, 424242}})
	if rep.Failed != 2 {
		t.Fatalf("expected both to fail, got %+v", rep)
	}
	expectItem(t, rep.Results[1], StatusFailed, db.ErrFileNotFound)

	if err := os.Symlink(filepath.Join(outsideDir, "victim.txt"), fx.abs("escape.txt")); err == nil {
		esc, err := fx.store.UpsertFile(fx.ctx, db.FileRecord{SourceID: fx.src.ID, RelPath: "escape.txt", Filename: "escape.txt"})
		if err != nil {
			t.Fatal(err)
		}
		rep = fx.exec(ExecuteRequest{Mode: ModeDelete, TargetFileIDs: []int64{esc}})
		expectItem(t, single(t, rep), StatusFailed, ErrUnsafePath)
	}
	mustExist(t, filepath.Join(outsideDir, "victim.txt"), []byte("outside"))
}

func TestExecuteTargetPathsAndDuplicates(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	f := fx.add("dir/file.txt", []byte("x"))
	writeFile(t, fx.root, "dir/unindexed.txt", []byte("u"))

	rep := fx.exec(ExecuteRequest{
		Mode:          ModeDelete,
		DryRun:        true,
		TargetFileIDs: []int64{f.ID},
		TargetPaths: []string{
			fx.abs("dir/file.txt"),
			fx.abs("dir/unindexed.txt"),
			filepath.Join(t.TempDir(), "elsewhere.txt"),
			"relative/path.txt",
		},
	})
	if len(rep.Results) != 5 {
		t.Fatalf("unexpected results %+v", rep.Results)
	}
	expectItem(t, rep.Results[0], StatusPlanned, nil)
	expectItem(t, rep.Results[1], StatusSkipped, nil) // same file via its path: listed twice
	if rep.Results[1].FileID != f.ID {
		t.Fatalf("path did not resolve to file %d: %+v", f.ID, rep.Results[1])
	}
	expectItem(t, rep.Results[2], StatusFailed, db.ErrFileNotFound)
	expectItem(t, rep.Results[3], StatusFailed, ErrUnsafePath)
	expectItem(t, rep.Results[4], StatusFailed, ErrUnsafePath)

	rep = fx.exec(ExecuteRequest{Mode: ModeDelete, TargetPaths: []string{fx.abs("dir/file.txt")}})
	expectItem(t, single(t, rep), StatusSucceeded, nil)
	fx.gone(f.ID)
}

// ---------------------------------------------------------------------------
// Engine: quarantine
// ---------------------------------------------------------------------------

func TestExecuteQuarantine(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := randomBytes(1, 4096)
	f := fx.add("docs/sub/dup.bin", data)
	want := filepath.Join(fx.qdir, "20261127-131415", strconv.FormatInt(fx.src.ID, 10), "docs", "sub", "dup.bin")

	rep := fx.exec(ExecuteRequest{Mode: ModeQuarantine, TargetFileIDs: []int64{f.ID}, DryRun: true})
	res := single(t, rep)
	expectItem(t, res, StatusPlanned, nil)
	if res.Destination != want {
		t.Fatalf("destination %q, want %q", res.Destination, want)
	}
	mustNotExist(t, fx.qdir)

	rep = fx.exec(ExecuteRequest{Mode: ModeQuarantine, TargetFileIDs: []int64{f.ID}})
	res = single(t, rep)
	expectItem(t, res, StatusSucceeded, nil)
	if res.Destination != want || rep.BytesReclaimed != int64(len(data)) {
		t.Fatalf("unexpected report %+v", rep)
	}
	mustExist(t, want, data)
	mustNotExist(t, fx.abs("docs/sub/dup.bin"))
	fx.gone(f.ID)
}

func TestExecuteQuarantineCrossVolumeFallback(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := randomBytes(2, 300_000)
	f := fx.add("big.bin", data)
	before := mustStat(t, fx.abs("big.bin"))

	exdev := func(op string) func(a, b string) error {
		return func(a, b string) error { return &os.LinkError{Op: op, Old: a, New: b, Err: syscall.EXDEV} }
	}
	fx.engine.ops = fsOps{link: exdev("link"), rename: exdev("rename")}

	rep := fx.exec(ExecuteRequest{Mode: ModeQuarantine, TargetFileIDs: []int64{f.ID}})
	res := single(t, rep)
	expectItem(t, res, StatusSucceeded, nil)
	if !strings.Contains(res.Message, "copied") {
		t.Fatalf("expected the copy fallback, got %q", res.Message)
	}
	mustExist(t, res.Destination, data)
	if after := mustStat(t, res.Destination); !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("mtime not preserved: %v vs %v", after.ModTime(), before.ModTime())
	}
	mustNotExist(t, fx.abs("big.bin"))
	fx.gone(f.ID)
}

func TestExecuteQuarantineRefusesOverwrite(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	f := fx.add("x.txt", []byte("source"))
	dest := filepath.Join(fx.qdir, "20261127-131415", strconv.FormatInt(fx.src.ID, 10), "x.txt")
	writeFile(t, filepath.Dir(dest), "x.txt", []byte("already quarantined"))

	for _, dry := range []bool{true, false} {
		rep := fx.exec(ExecuteRequest{Mode: ModeQuarantine, TargetFileIDs: []int64{f.ID}, DryRun: dry})
		expectItem(t, single(t, rep), StatusFailed, ErrDestinationExists)
	}
	mustExist(t, dest, []byte("already quarantined"))
	mustExist(t, fx.abs("x.txt"), []byte("source"))
	fx.get(f.ID)
}

// ---------------------------------------------------------------------------
// Engine: hardlink / symlink
// ---------------------------------------------------------------------------

func TestExecuteHardlink(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := randomBytes(4, 8192)
	keep := fx.add("keep/master.bin", data)
	dup := fx.add("copies/dup.bin", data)
	other := fx.add("copies/other.bin", randomBytes(5, 8192))

	rep := fx.exec(ExecuteRequest{Mode: ModeHardlink, KeepFileID: keep.ID, TargetFileIDs: []int64{dup.ID, other.ID}, DryRun: true})
	expectItem(t, rep.Results[0], StatusPlanned, nil)
	expectItem(t, rep.Results[1], StatusFailed, ErrHashMismatch)
	if os.SameFile(mustStat(t, fx.abs("copies/dup.bin")), mustStat(t, fx.abs("keep/master.bin"))) {
		t.Fatal("dry run must not link")
	}

	rep = fx.exec(ExecuteRequest{Mode: ModeHardlink, KeepFileID: keep.ID, TargetFileIDs: []int64{dup.ID, other.ID, keep.ID}})
	if len(rep.Results) != 3 {
		t.Fatalf("unexpected results %+v", rep.Results)
	}
	expectItem(t, rep.Results[0], StatusSucceeded, nil)
	expectItem(t, rep.Results[1], StatusFailed, ErrHashMismatch)
	expectItem(t, rep.Results[2], StatusSkipped, nil)
	if rep.BytesReclaimed != int64(len(data)) {
		t.Fatalf("bytes reclaimed %d", rep.BytesReclaimed)
	}
	if !os.SameFile(mustStat(t, fx.abs("copies/dup.bin")), mustStat(t, fx.abs("keep/master.bin"))) {
		t.Fatal("target is not a hardlink of the keep file")
	}
	mustExist(t, fx.abs("copies/dup.bin"), data)
	mustExist(t, fx.abs("copies/other.bin"), randomBytes(5, 8192))
	assertNoTemps(t, fx.abs("copies"))
	if got := fx.get(dup.ID); got.Inode != 0 || got.DeviceID != 0 {
		t.Fatalf("stale identity kept on the linked row: %+v", got)
	}

	rep = fx.exec(ExecuteRequest{Mode: ModeHardlink, KeepFileID: keep.ID, TargetFileIDs: []int64{dup.ID}})
	expectItem(t, single(t, rep), StatusSkipped, ErrSameInode)
}

func TestExecuteHardlinkCleansUpOnFailure(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := randomBytes(6, 1024)
	keep := fx.add("keep.bin", data)
	dup := fx.add("sub/dup.bin", data)
	fx.engine.ops.rename = func(string, string) error { return errors.New("injected rename failure") }

	rep := fx.exec(ExecuteRequest{Mode: ModeHardlink, KeepFileID: keep.ID, TargetFileIDs: []int64{dup.ID}})
	expectItem(t, single(t, rep), StatusFailed, nil)
	assertNoTemps(t, fx.abs("sub"))
	mustExist(t, fx.abs("sub/dup.bin"), data)
	if os.SameFile(mustStat(t, fx.abs("sub/dup.bin")), mustStat(t, fx.abs("keep.bin"))) {
		t.Fatal("target must be untouched after a failed replace")
	}
	if got := fx.get(dup.ID); got.Inode == 0 {
		t.Fatal("index must be untouched after a failed replace")
	}
}

func TestExecuteSymlink(t *testing.T) {
	t.Parallel()
	requireSymlinks(t)
	fx := newFixture(t)
	data := randomBytes(7, 2048)
	keep := fx.add("keep/master.bin", data)
	dup := fx.add("deep/er/dup.bin", data)
	otherRoot, otherSrc := fx.addSource("secondary")
	cross := fx.addIn(otherSrc, "x/dup.bin", data)
	diff := fx.add("deep/diff.bin", randomBytes(8, 2048))

	rep := fx.exec(ExecuteRequest{Mode: ModeSymlink, KeepFileID: keep.ID, TargetFileIDs: []int64{dup.ID, cross.ID, diff.ID}, DryRun: true})
	expectItem(t, rep.Results[0], StatusPlanned, nil)
	expectItem(t, rep.Results[1], StatusPlanned, nil)
	expectItem(t, rep.Results[2], StatusFailed, ErrHashMismatch)
	if filepath.IsAbs(rep.Results[0].Destination) || !filepath.IsAbs(rep.Results[1].Destination) {
		t.Fatalf("expected a relative link within a source and an absolute one across sources: %q %q",
			rep.Results[0].Destination, rep.Results[1].Destination)
	}

	rep = fx.exec(ExecuteRequest{Mode: ModeSymlink, KeepFileID: keep.ID, TargetFileIDs: []int64{dup.ID, cross.ID, diff.ID}})
	expectItem(t, rep.Results[0], StatusSucceeded, nil)
	expectItem(t, rep.Results[1], StatusSucceeded, nil)
	expectItem(t, rep.Results[2], StatusFailed, ErrHashMismatch)
	for _, p := range []string{fx.abs("deep/er/dup.bin"), filepath.Join(otherRoot, "x", "dup.bin")} {
		lst, err := os.Lstat(p)
		if err != nil || lst.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s is not a symlink: %v", p, err)
		}
		if !os.SameFile(mustStat(t, p), mustStat(t, fx.abs("keep/master.bin"))) {
			t.Fatalf("%s does not resolve to the keep file", p)
		}
		mustExist(t, p, data)
		assertNoTemps(t, filepath.Dir(p))
	}
	fx.gone(dup.ID)
	fx.gone(cross.ID)
	fx.get(keep.ID)
	mustExist(t, fx.abs("deep/diff.bin"), randomBytes(8, 2048))
}

// ---------------------------------------------------------------------------
// Engine: fix extension
// ---------------------------------------------------------------------------

func TestExecuteFixExt(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	jpg := jpegBytes()
	f := fx.add("img/photo.png", jpg)
	if err := fx.store.UpdateFileInspectionsBatch(fx.ctx, []db.FileInspection{{FileID: f.ID, MagicMime: "image/jpeg", ExtMismatch: true}}); err != nil {
		t.Fatal(err)
	}
	ok := fx.add("img/fine.jpg", jpegBytes())
	text := fx.add("img/notes.png", []byte("just some text, not an image"))

	rep := fx.exec(ExecuteRequest{Mode: ModeFixExt, TargetFileIDs: []int64{f.ID, ok.ID, text.ID}, DryRun: true})
	expectItem(t, rep.Results[0], StatusPlanned, nil)
	expectItem(t, rep.Results[1], StatusSkipped, nil)
	expectItem(t, rep.Results[2], StatusSkipped, nil)
	if rep.Results[0].Destination != fx.abs("img/photo.jpg") {
		t.Fatalf("destination %q", rep.Results[0].Destination)
	}
	mustExist(t, fx.abs("img/photo.png"), jpg)

	rep = fx.exec(ExecuteRequest{Mode: ModeFixExt, TargetFileIDs: []int64{f.ID}})
	expectItem(t, single(t, rep), StatusSucceeded, nil)
	mustNotExist(t, fx.abs("img/photo.png"))
	mustExist(t, fx.abs("img/photo.jpg"), jpg)
	got := fx.get(f.ID)
	if got.RelPath != "img/photo.jpg" || got.Filename != "photo.jpg" || got.Ext != "jpg" || got.ExtMismatch {
		t.Fatalf("index not updated: %+v", got)
	}
	if hits, err := fx.store.SearchFiles(fx.ctx, "photo.jpg", 10); err != nil || len(hits) != 1 || hits[0].ID != f.ID {
		t.Fatalf("FTS not updated: %+v %v", hits, err)
	}

	rep = fx.exec(ExecuteRequest{Mode: ModeFixExt, TargetFileIDs: []int64{f.ID}})
	expectItem(t, single(t, rep), StatusSkipped, nil)
}

func TestExecuteFixExtRefusesOverwrite(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	jpg := jpegBytes()
	f := fx.add("img/photo.png", jpg)
	writeFile(t, fx.root, "img/photo.jpg", []byte("a different file"))

	for _, dry := range []bool{true, false} {
		rep := fx.exec(ExecuteRequest{Mode: ModeFixExt, TargetFileIDs: []int64{f.ID}, DryRun: dry})
		expectItem(t, single(t, rep), StatusFailed, ErrDestinationExists)
	}
	mustExist(t, fx.abs("img/photo.png"), jpg)
	mustExist(t, fx.abs("img/photo.jpg"), []byte("a different file"))
	if got := fx.get(f.ID); got.RelPath != "img/photo.png" {
		t.Fatalf("index changed: %+v", got)
	}
}

func TestExecuteFixExtRollsBackWhenIndexUpdateFails(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	jpg := jpegBytes()
	f := fx.add("img/photo.png", jpg)
	// A stale row (file gone from disk) already claims the destination rel_path.
	if _, err := fx.store.UpsertFile(fx.ctx, db.FileRecord{SourceID: fx.src.ID, RelPath: "img/photo.jpg", Filename: "photo.jpg"}); err != nil {
		t.Fatal(err)
	}
	rep := fx.exec(ExecuteRequest{Mode: ModeFixExt, TargetFileIDs: []int64{f.ID}})
	res := single(t, rep)
	expectItem(t, res, StatusFailed, nil)
	if !strings.Contains(res.Error, "rolled back") {
		t.Fatalf("expected a rollback, got %q", res.Error)
	}
	mustExist(t, fx.abs("img/photo.png"), jpg)
	mustNotExist(t, fx.abs("img/photo.jpg"))
}

// ---------------------------------------------------------------------------
// Engine: heal bit-rot
// ---------------------------------------------------------------------------

// flipBytesSilently simulates bit-rot: bytes change in place while size and mtime stay identical.
func flipBytesSilently(t *testing.T, path string, offsets ...int64) {
	t.Helper()
	before := mustStat(t, path)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range offsets {
		b := make([]byte, 1)
		if _, err := f.ReadAt(b, off); err != nil {
			t.Fatal(err)
		}
		b[0] ^= 0xFF
		if _, err := f.WriteAt(b, off); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteHealBitRot(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := randomBytes(9, 64<<10)
	rotten := fx.add("photos/rotten.bin", data)
	fx.add("backup/rotten.bin", data)
	healthy := fx.add("photos/healthy.bin", randomBytes(10, 128))
	// Protection and keep-forever never block restoring indexed bytes.
	fx.protect(fx.abs("photos"))
	fx.tag(rotten.ID, "#keep-forever")

	flipBytesSilently(t, fx.abs("photos/rotten.bin"), 10, 40000)
	scrubber := health.NewScrubber(fx.store, 1)
	sr, err := scrubber.Scrub(fx.ctx, fx.src.ID)
	if err != nil || sr.BitRotDetected != 1 {
		t.Fatalf("scrub: %+v %v", sr, err)
	}
	evID := sr.Events[0].ID

	rep := fx.exec(ExecuteRequest{Mode: ModeHealBitRot, TargetFileIDs: []int64{rotten.ID, healthy.ID}, DryRun: true})
	if len(rep.Results) != 2 {
		t.Fatalf("unexpected results %+v", rep.Results)
	}
	expectItem(t, rep.Results[0], StatusPlanned, nil)
	if rep.Results[0].EventID != evID || rep.Results[0].FileID != rotten.ID {
		t.Fatalf("event not resolved from the target file: %+v", rep.Results[0])
	}
	expectItem(t, rep.Results[1], StatusSkipped, nil) // no open events
	if ev, _ := fx.store.GetBitRotEvent(fx.ctx, evID); ev.Status != db.BitRotStatusDetected {
		t.Fatalf("dry run healed the event: %+v", ev)
	}
	if bytes.Equal(readFile(t, fx.abs("photos/rotten.bin")), data) {
		t.Fatal("dry run touched the rotten file")
	}

	rep = fx.exec(ExecuteRequest{Mode: ModeHealBitRot, BitRotEventIDs: []int64{evID}, TargetFileIDs: []int64{rotten.ID}})
	res := single(t, rep) // the event named twice is healed once
	expectItem(t, res, StatusSucceeded, nil)
	if !strings.Contains(res.Message, "restored") {
		t.Fatalf("unexpected message %q", res.Message)
	}
	mustExist(t, fx.abs("photos/rotten.bin"), data)
	if ev, _ := fx.store.GetBitRotEvent(fx.ctx, evID); ev.Status != db.BitRotStatusHealed {
		t.Fatalf("event not healed: %+v", ev)
	}

	rep = fx.exec(ExecuteRequest{Mode: ModeHealBitRot, BitRotEventIDs: []int64{evID, 9999}})
	expectItem(t, rep.Results[0], StatusSkipped, health.ErrAlreadyHealed)
	expectItem(t, rep.Results[1], StatusFailed, db.ErrBitRotEventNotFound)
}

func TestExecuteHealBitRotReportsNoDonor(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	data := randomBytes(11, 4096)
	lonely := fx.add("lonely.bin", data)
	flipBytesSilently(t, fx.abs("lonely.bin"), 5)
	sr, err := health.NewScrubber(fx.store, 1).Scrub(fx.ctx, fx.src.ID)
	if err != nil || sr.BitRotDetected != 1 {
		t.Fatalf("scrub: %+v %v", sr, err)
	}
	rep := fx.exec(ExecuteRequest{Mode: ModeHealBitRot, TargetFileIDs: []int64{lonely.ID}})
	expectItem(t, single(t, rep), StatusFailed, health.ErrNoHealthyDuplicate)
}
