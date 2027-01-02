package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jerrytunin/taog/internal/db"
)

var walkPNGMagic = []byte("\x89PNG\r\n\x1a\n")

type walkMockExtractor struct {
	calls   atomic.Int32
	cur     atomic.Int32
	max     atomic.Int32
	delay   time.Duration
	onCall  func(path string)
	corrupt bool
}

func (m *walkMockExtractor) Extract(ctx context.Context, absPath, mime, ext string, opts ExtractOptions) (ExtractResult, error) {
	m.calls.Add(1)
	c := m.cur.Add(1)
	defer m.cur.Add(-1)
	for {
		old := m.max.Load()
		if c <= old || m.max.CompareAndSwap(old, c) {
			break
		}
	}
	if m.onCall != nil {
		m.onCall(absPath)
	}
	if m.delay > 0 {
		select {
		case <-time.After(m.delay):
		case <-ctx.Done():
			return ExtractResult{}, ctx.Err()
		}
	}
	return ExtractResult{Text: walkToken(filepath.Base(absPath)), IsCorrupt: m.corrupt}, nil
}

// token turns "alpha.txt" into the unique FTS token "tokalphatxt".
func walkToken(name string) string {
	return "tok" + regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(name, "")
}

type walkMockPreviewer struct {
	mu   sync.Mutex
	keys []string
	dirs []string
}

func (m *walkMockPreviewer) Generate(ctx context.Context, absPath, mime, ext, thumbDir, cacheKey string) (string, bool, error) {
	m.mu.Lock()
	m.keys = append(m.keys, cacheKey)
	m.dirs = append(m.dirs, thumbDir)
	m.mu.Unlock()
	return cacheKey[:2] + "/" + cacheKey + ".webp", false, nil
}

type walkFixture struct {
	t     *testing.T
	store *db.Store
	src   db.Source
	root  string
}

func newWalkFixture(t *testing.T, ioConc int) *walkFixture {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "scan.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	root := filepath.Join(t.TempDir(), "mount")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := store.CreateSource(context.Background(), db.CreateSourceInput{
		Name: "t", Host: "h", RootPath: root, IOConcurrency: ioConc,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &walkFixture{t: t, store: store, src: src, root: root}
}

func (f *walkFixture) write(rel string, data []byte) string {
	f.t.Helper()
	p := filepath.Join(f.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *walkFixture) fingerprints() map[string]db.FileFingerprint {
	f.t.Helper()
	fps, err := f.store.ListFileFingerprints(context.Background(), f.src.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return fps
}

func (f *walkFixture) record(rel string) (db.FileRecord, bool) {
	f.t.Helper()
	hits, err := f.store.SearchFiles(context.Background(), walkToken(filepath.Base(rel)), 10)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, h := range hits {
		if h.RelPath == rel {
			return h, true
		}
	}
	return db.FileRecord{}, false
}

func (f *walkFixture) scan(e *Engine, opts ScanOptions) (ScanProgress, error) {
	f.t.Helper()
	opts.SourceID = f.src.ID
	var last ScanProgress
	var mu sync.Mutex
	err := e.Scan(context.Background(), opts, func(p ScanProgress) {
		mu.Lock()
		last = p
		mu.Unlock()
	})
	mu.Lock()
	defer mu.Unlock()
	return last, err
}

func TestScanIndexSkipModifyDelete(t *testing.T) {
	f := newWalkFixture(t, 0)
	f.write("alpha.txt", []byte("hello alpha"))
	f.write("sub/beta.png", append(append([]byte{}, walkPNGMagic...), make([]byte, 64)...))
	f.write("sub/deep/gamma.jpg", append(append([]byte{}, walkPNGMagic...), make([]byte, 64)...)) // png disguised as jpg
	f.write("empty.bin", nil)
	if err := os.Symlink(filepath.Join(f.root, "alpha.txt"), filepath.Join(f.root, "link.txt")); err != nil {
		t.Logf("symlink unavailable, skipping symlink assertions: %v", err)
	}

	x := &walkMockExtractor{}
	e := NewEngine(f.store, WithExtractor(x))

	// --- first scan indexes everything except symlinks ---
	p, err := f.scan(e, ScanOptions{})
	if err != nil {
		t.Fatalf("scan 1: %v", err)
	}
	fps := f.fingerprints()
	for _, rel := range []string{"alpha.txt", "sub/beta.png", "sub/deep/gamma.jpg", "empty.bin"} {
		if _, ok := fps[rel]; !ok {
			t.Fatalf("missing %s in %v", rel, fps)
		}
	}
	if len(fps) != 4 {
		t.Fatalf("expected 4 indexed files (symlink skipped), got %d: %v", len(fps), fps)
	}
	if p.FilesVisited != 4 || p.FilesIndexed != 4 || p.FilesSkipped != 0 || p.Errors != 0 {
		t.Fatalf("unexpected progress after scan 1: %+v", p)
	}
	if got := x.calls.Load(); got != 3 { // empty file is not extracted
		t.Fatalf("extractor calls = %d, want 3", got)
	}
	rec, ok := f.record("sub/deep/gamma.jpg")
	if !ok || rec.MagicMime != "image/png" || !rec.ExtMismatch || rec.Ext != "jpg" || rec.Filename != "gamma.jpg" {
		t.Fatalf("gamma record wrong: %+v ok=%v", rec, ok)
	}
	if rec.DeviceID == 0 && rec.Inode == 0 {
		t.Logf("note: statFileID returned (0,0) on this platform")
	}
	if src, _ := f.store.GetSource(context.Background(), f.src.ID); src.LastScanAt == nil {
		t.Fatal("last_scan_at not set")
	}

	// --- second scan: 100% skip, zero extraction ---
	x.calls.Store(0)
	p, err = f.scan(e, ScanOptions{})
	if err != nil {
		t.Fatalf("scan 2: %v", err)
	}
	if p.FilesVisited != 4 || p.FilesSkipped != 4 || p.FilesIndexed != 0 || p.FilesDeleted != 0 {
		t.Fatalf("scan 2 should skip everything: %+v", p)
	}
	if x.calls.Load() != 0 {
		t.Fatalf("extractor called %d times on unchanged scan", x.calls.Load())
	}

	// --- modify (size change) and touch (mtime change) ---
	f.write("alpha.txt", []byte("hello alpha, now longer"))
	beta := filepath.Join(f.root, "sub", "beta.png")
	future := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(beta, future, future); err != nil {
		t.Fatal(err)
	}
	before := fps["alpha.txt"]
	p, err = f.scan(e, ScanOptions{})
	if err != nil {
		t.Fatalf("scan 3: %v", err)
	}
	if p.FilesIndexed != 2 || p.FilesSkipped != 2 || x.calls.Load() != 2 {
		t.Fatalf("scan 3 should re-index exactly 2 files: %+v calls=%d", p, x.calls.Load())
	}
	after := f.fingerprints()
	if after["alpha.txt"].ID != before.ID || after["alpha.txt"].SizeBytes != int64(len("hello alpha, now longer")) {
		t.Fatalf("alpha not updated in place: before=%+v after=%+v", before, after["alpha.txt"])
	}

	// --- delete + new file ---
	if err := os.Remove(filepath.Join(f.root, "sub", "deep", "gamma.jpg")); err != nil {
		t.Fatal(err)
	}
	f.write("delta.txt", []byte("new file"))
	p, err = f.scan(e, ScanOptions{})
	if err != nil {
		t.Fatalf("scan 4: %v", err)
	}
	if p.FilesDeleted != 1 || p.FilesIndexed != 1 {
		t.Fatalf("scan 4 progress: %+v", p)
	}
	fps = f.fingerprints()
	if _, ok := fps["sub/deep/gamma.jpg"]; ok {
		t.Fatal("deleted file still indexed")
	}
	if _, ok := fps["delta.txt"]; !ok || len(fps) != 4 {
		t.Fatalf("unexpected fingerprints after scan 4: %v", fps)
	}
	if _, ok := f.record("sub/deep/gamma.jpg"); ok {
		t.Fatal("deleted file still in FTS")
	}
}

func TestScanSkipContentAndThumbnails(t *testing.T) {
	f := newWalkFixture(t, 2)
	f.write("a.png", append(append([]byte{}, walkPNGMagic...), make([]byte, 32)...))
	f.write("b.txt", []byte("bee"))

	x := &walkMockExtractor{}
	pv := &walkMockPreviewer{}
	thumbDir := t.TempDir()
	e := NewEngine(f.store, WithExtractor(x), WithPreviewer(pv), WithThumbDir(thumbDir))

	if _, err := f.scan(e, ScanOptions{SkipContent: true, Thumbnails: true}); err != nil {
		t.Fatal(err)
	}
	if x.calls.Load() != 0 || len(pv.keys) != 0 {
		t.Fatalf("SkipContent must bypass extractor/previewer: %d %d", x.calls.Load(), len(pv.keys))
	}

	// Modify both so they are re-processed, now with thumbnails enabled.
	f.write("a.png", append(append([]byte{}, walkPNGMagic...), make([]byte, 99)...))
	f.write("b.txt", []byte("bee bee"))
	if _, err := f.scan(e, ScanOptions{Thumbnails: true}); err != nil {
		t.Fatal(err)
	}
	if len(pv.keys) != 2 {
		t.Fatalf("previewer calls = %d", len(pv.keys))
	}
	hex32 := regexp.MustCompile(`^[0-9a-f]{32}$`)
	for i, k := range pv.keys {
		if !hex32.MatchString(k) {
			t.Fatalf("bad cache key %q", k)
		}
		if pv.dirs[i] != thumbDir {
			t.Fatalf("thumbDir = %q", pv.dirs[i])
		}
	}
	rec, ok := f.record("a.png")
	if !ok || !strings.HasSuffix(rec.ThumbPath, ".webp") {
		t.Fatalf("thumb_path not stored: %+v ok=%v", rec, ok)
	}
	if want := thumbCacheKey(f.src.ID, "a.png", rec.SizeBytes, rec.MtimeNS); !strings.Contains(rec.ThumbPath, want) {
		t.Fatalf("cache key mismatch: %s vs %s", rec.ThumbPath, want)
	}

	// Without Thumbnails flag the previewer is not used.
	pv.keys = nil
	f.write("b.txt", []byte("bee bee bee"))
	if _, err := f.scan(e, ScanOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(pv.keys) != 0 {
		t.Fatal("previewer used without Thumbnails")
	}
}

func TestThumbCacheKeyDeterministic(t *testing.T) {
	a := thumbCacheKey(1, "x/y.png", 10, 20)
	if len(a) != 32 || a != thumbCacheKey(1, "x/y.png", 10, 20) {
		t.Fatalf("not deterministic/32 chars: %q", a)
	}
	for _, other := range []string{thumbCacheKey(2, "x/y.png", 10, 20), thumbCacheKey(1, "x/z.png", 10, 20),
		thumbCacheKey(1, "x/y.png", 11, 20), thumbCacheKey(1, "x/y.png", 10, 21)} {
		if other == a {
			t.Fatal("cache key must vary with every input")
		}
	}
}

func TestScanBatchSizeSmall(t *testing.T) {
	f := newWalkFixture(t, 3)
	for i := 0; i < 23; i++ {
		f.write(fmt.Sprintf("d%d/f%02d.txt", i%3, i), []byte(fmt.Sprintf("content %d", i)))
	}
	e := NewEngine(f.store, WithBatchSize(4), WithExtractor(&walkMockExtractor{}))
	p, err := f.scan(e, ScanOptions{})
	if err != nil || p.FilesIndexed != 23 || len(f.fingerprints()) != 23 {
		t.Fatalf("batch scan: %+v err=%v rows=%d", p, err, len(f.fingerprints()))
	}
}

func TestScanPerMountConcurrencyBound(t *testing.T) {
	f := newWalkFixture(t, 0)
	for i := 0; i < 24; i++ {
		f.write(fmt.Sprintf("f%02d.txt", i), []byte(fmt.Sprintf("data %d", i)))
	}
	x := &walkMockExtractor{delay: 15 * time.Millisecond}
	e := NewEngine(f.store, WithExtractor(x))

	// IOConcurrency option wins over source/default.
	if _, err := f.scan(e, ScanOptions{IOConcurrency: 3}); err != nil {
		t.Fatal(err)
	}
	if m := x.max.Load(); m > 3 || m < 2 {
		t.Fatalf("high-water mark %d, want within [2,3]", m)
	}

	// Two simultaneous scans of the same mount share one bound.
	x2 := &walkMockExtractor{delay: 10 * time.Millisecond}
	e2 := NewEngine(f.store, WithExtractor(x2))
	for i := 0; i < 24; i++ {
		f.write(fmt.Sprintf("f%02d.txt", i), []byte(fmt.Sprintf("data changed %d", i)))
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.scan(e2, ScanOptions{IOConcurrency: 2})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if m := x2.max.Load(); m > 2 {
		t.Fatalf("shared mount bound violated: high-water %d > 2", m)
	}
	if x2.calls.Load() < 24 {
		t.Fatalf("expected the files to be processed, calls=%d", x2.calls.Load())
	}
}

func TestConcurrencyPrecedence(t *testing.T) {
	e := NewEngine(nil)
	if got := e.concurrency(ScanOptions{}, db.Source{}); got != 2 {
		t.Fatalf("fallback = %d", got)
	}
	e = NewEngine(nil, WithDefaultConcurrency(5))
	if got := e.concurrency(ScanOptions{}, db.Source{}); got != 5 {
		t.Fatalf("default = %d", got)
	}
	if got := e.concurrency(ScanOptions{}, db.Source{IOConcurrency: 7}); got != 7 {
		t.Fatalf("source = %d", got)
	}
	if got := e.concurrency(ScanOptions{IOConcurrency: 9}, db.Source{IOConcurrency: 7}); got != 9 {
		t.Fatalf("opts = %d", got)
	}
}

func TestScanContextCancellationDoesNotPrune(t *testing.T) {
	f := newWalkFixture(t, 2)
	f.write("keep.txt", []byte("keep"))
	f.write("vanish.txt", []byte("vanish"))
	e := NewEngine(f.store, WithExtractor(&walkMockExtractor{}))
	if _, err := f.scan(e, ScanOptions{}); err != nil {
		t.Fatal(err)
	}
	src, _ := f.store.GetSource(context.Background(), f.src.ID)
	lastScan := *src.LastScanAt

	// Remove one file (would normally be pruned) and add many new ones, then cancel mid-scan.
	if err := os.Remove(filepath.Join(f.root, "vanish.txt")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		f.write(fmt.Sprintf("new%02d.txt", i), []byte("new"))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var once sync.Once
	x := &walkMockExtractor{delay: 50 * time.Millisecond, onCall: func(string) { once.Do(cancel) }}
	e = NewEngine(f.store, WithExtractor(x))

	done := make(chan error, 1)
	go func() {
		done <- e.Scan(ctx, ScanOptions{SourceID: f.src.ID, IOConcurrency: 2}, nil)
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("scan did not stop after cancellation")
	}

	fps := f.fingerprints()
	if _, ok := fps["vanish.txt"]; !ok {
		t.Fatal("cancelled scan must not prune missing files")
	}
	src, _ = f.store.GetSource(context.Background(), f.src.ID)
	if *src.LastScanAt != lastScan {
		t.Fatalf("cancelled scan must not update last_scan_at: %s -> %s", lastScan, *src.LastScanAt)
	}
	if x.calls.Load() >= 30 {
		t.Fatalf("scan kept processing after cancel: %d calls", x.calls.Load())
	}

	// A subsequent full scan completes and prunes.
	if _, err := f.scan(NewEngine(f.store, WithExtractor(&walkMockExtractor{})), ScanOptions{}); err != nil {
		t.Fatal(err)
	}
	fps = f.fingerprints()
	if _, ok := fps["vanish.txt"]; ok || len(fps) != 31 {
		t.Fatalf("expected 31 files and vanish.txt pruned, got %d", len(fps))
	}
}

func TestScanErrors(t *testing.T) {
	f := newWalkFixture(t, 2)
	f.write("a.txt", []byte("a"))
	e := NewEngine(f.store, WithExtractor(&walkMockExtractor{}))
	if _, err := f.scan(e, ScanOptions{}); err != nil {
		t.Fatal(err)
	}

	if err := e.Scan(context.Background(), ScanOptions{SourceID: 424242}, nil); !errors.Is(err, db.ErrSourceNotFound) {
		t.Fatalf("expected ErrSourceNotFound, got %v", err)
	}

	// An unavailable root (unmounted share) must error and must NOT wipe the index.
	if err := os.RemoveAll(f.root); err != nil {
		t.Fatal(err)
	}
	if _, err := f.scan(e, ScanOptions{}); err == nil {
		t.Fatal("expected error for missing root")
	}
	if len(f.fingerprints()) != 1 {
		t.Fatal("index must be preserved when root is unavailable")
	}

	// A root that is a file is rejected.
	filePath := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	src, _ := f.store.CreateSource(context.Background(), db.CreateSourceInput{Name: "file-root", Host: "h", RootPath: filePath})
	if err := e.Scan(context.Background(), ScanOptions{SourceID: src.ID}, nil); err == nil {
		t.Fatal("expected error for non-directory root")
	}
}

func TestScanProgressThrottledAndFinal(t *testing.T) {
	f := newWalkFixture(t, 4)
	for i := 0; i < 50; i++ {
		f.write(fmt.Sprintf("p%02d.txt", i), []byte("x"))
	}
	e := NewEngine(f.store, WithExtractor(&walkMockExtractor{}))
	var n atomic.Int32
	var last ScanProgress
	var mu sync.Mutex
	err := e.Scan(context.Background(), ScanOptions{SourceID: f.src.ID}, func(p ScanProgress) {
		n.Add(1)
		mu.Lock()
		last = p
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	if n.Load() < 1 || n.Load() > 10 {
		t.Fatalf("progress callbacks not throttled sensibly: %d", n.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if last.SourceID != f.src.ID || last.FilesVisited != 50 || last.FilesIndexed != 50 || last.BytesVisited != 50 {
		t.Fatalf("final progress wrong: %+v", last)
	}
}

func TestStatFileID(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	b := filepath.Join(dir, "b")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ia, _ := os.Stat(a)
	ib, _ := os.Stat(b)
	da, na := statFileID(a, ia)
	db2, nb := statFileID(b, ib)
	if da == 0 && na == 0 {
		t.Skip("platform does not expose file identity")
	}
	if da != db2 {
		t.Fatalf("same volume expected same device id: %d vs %d", da, db2)
	}
	if na == nb {
		t.Fatalf("distinct files share inode %d", na)
	}
	if d2, n2 := statFileID(a, ia); d2 != da || n2 != na {
		t.Fatal("identity not stable")
	}
	if d, n := statFileID(filepath.Join(dir, "nope"), nil); d != 0 || n != 0 {
		// Unix with nil info returns (0,0); Windows open failure returns (0,0).
		t.Fatalf("missing file should give (0,0), got (%d,%d)", d, n)
	}
}

func TestScanSurvivesMountDeviceIDShiftAcrossReboots(t *testing.T) {
	f := newWalkFixture(t, 2)
	f.write("a.txt", []byte("alpha"))
	f.write("b.txt", []byte("beta"))
	f.write("c.txt", []byte("gamma"))

	var currentDev atomic.Int64
	currentDev.Store(48)
	var inoMu sync.Mutex
	inodes := map[string]int64{}
	var nextIno int64 = 100
	fakeStat := func(p string, _ fs.FileInfo) (int64, int64) {
		inoMu.Lock()
		defer inoMu.Unlock()
		base := filepath.Base(p)
		ino, ok := inodes[base]
		if !ok {
			nextIno++
			ino = nextIno
			inodes[base] = ino
		}
		return currentDev.Load(), ino
	}

	e := NewEngine(f.store, WithExtractor(&walkMockExtractor{}), WithStatFileID(fakeStat))
	p1, err := f.scan(e, ScanOptions{})
	if err != nil || p1.FilesIndexed != 3 {
		t.Fatalf("scan 1 failed: %+v err=%v", p1, err)
	}
	rec, ok := f.record("a.txt")
	if !ok {
		t.Fatal("missing a.txt")
	}
	ph := int64(77)
	if err := f.store.UpdateBLAKE3HashesBatch(t.Context(), map[int64]string{rec.ID: "hash-a"}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpdatePHashesBatch(t.Context(), map[int64]int64{rec.ID: ph}); err != nil {
		t.Fatal(err)
	}

	// Reboot #1 shifts mount st_dev 48 -> 52; add one new file.
	currentDev.Store(52)
	f.write("d.txt", []byte("delta"))
	p2, err := f.scan(e, ScanOptions{})
	if err != nil {
		t.Fatalf("scan 2 failed: %v", err)
	}
	if p2.FilesSkipped != 3 || p2.FilesIndexed != 1 {
		t.Fatalf("expected 3 skipped and 1 indexed after remount shift, got %+v", p2)
	}
	afterA, err := f.store.GetFileByID(t.Context(), rec.ID)
	if err != nil || afterA.Blake3Hash != "hash-a" || afterA.PHash == nil || *afterA.PHash != ph || afterA.DeviceID != 48 {
		t.Fatalf("hashes or canonical device lost on reboot #1: %+v err=%v", afterA, err)
	}
	afterD, ok := f.record("d.txt")
	if !ok || afterD.DeviceID != 48 {
		t.Fatalf("new file should inherit canonical mount device 48: %+v ok=%v", afterD, ok)
	}

	// Reboot #2 shifts mount st_dev 52 -> 99: all 4 unchanged rows must skip cleanly.
	currentDev.Store(99)
	p3, err := f.scan(e, ScanOptions{})
	if err != nil || p3.FilesSkipped != 4 || p3.FilesIndexed != 0 {
		t.Fatalf("scan 3 after second remount shift: %+v err=%v", p3, err)
	}
}

func TestScanSkipsMixedHistoricalMountDeviceIDs(t *testing.T) {
	f := newWalkFixture(t, 2)
	f.write("a.txt", []byte("alpha"))
	f.write("b.txt", []byte("beta"))
	f.write("c.txt", []byte("gamma"))
	f.write("d.txt", []byte("delta"))

	inodes := map[string]int64{"a.txt": 101, "b.txt": 102, "c.txt": 103, "d.txt": 104}
	devs := map[string]int64{"a.txt": 48, "b.txt": 48, "c.txt": 48, "d.txt": 52}
	var mode atomic.Int32
	fakeStat := func(p string, _ fs.FileInfo) (int64, int64) {
		base := filepath.Base(p)
		ino := inodes[base]
		if mode.Load() == 0 {
			return devs[base], ino
		}
		return 99, ino
	}

	x := &walkMockExtractor{}
	e := NewEngine(f.store, WithExtractor(x), WithStatFileID(fakeStat))
	if _, err := f.scan(e, ScanOptions{}); err != nil {
		t.Fatalf("initial mixed-dev scan failed: %v", err)
	}
	recA, ok := f.record("a.txt")
	if !ok {
		t.Fatal("missing a.txt")
	}
	recD, ok := f.record("d.txt")
	if !ok {
		t.Fatal("missing d.txt")
	}
	if err := f.store.UpdateBLAKE3HashesBatch(t.Context(), map[int64]string{recA.ID: "ha", recD.ID: "hd"}); err != nil {
		t.Fatal(err)
	}

	// Simulate remount to st_dev=99 with one modified file (b.txt).
	mode.Store(1)
	x.calls.Store(0)
	f.write("b.txt", []byte("beta-modified"))
	p, err := f.scan(e, ScanOptions{})
	if err != nil {
		t.Fatalf("mixed remount scan failed: %v", err)
	}
	if p.FilesSkipped != 3 || p.FilesIndexed != 1 || x.calls.Load() != 1 {
		t.Fatalf("expected 3 skipped (both dev 48 and 52) and 1 indexed, got %+v calls=%d", p, x.calls.Load())
	}
	afterA, err := f.store.GetFileByID(t.Context(), recA.ID)
	if err != nil || afterA.Blake3Hash != "ha" {
		t.Fatalf("expected hash preserved for dev 48 file, got %+v err=%v", afterA, err)
	}
	afterD, err := f.store.GetFileByID(t.Context(), recD.ID)
	if err != nil || afterD.Blake3Hash != "hd" {
		t.Fatalf("expected hash preserved for dev 52 file, got %+v err=%v", afterD, err)
	}
}
