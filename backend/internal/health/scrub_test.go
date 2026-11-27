package health

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/dedup"
)

// fixture is a store plus one on-disk source root.
type fixture struct {
	t         *testing.T
	ctx       context.Context
	store     *db.Store
	root      string
	src       db.Source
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

// writeFile writes data under root and returns its absolute path.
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

// index records an existing file exactly as the scanner + exact dedup would: size, mtime_ns, a
// unique fake (device, inode) and the full BLAKE3 digest.
func (fx *fixture) index(src db.Source, rel string, mime string) db.FileRecord {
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
		MagicMime: mime, Blake3Hash: digest,
	})
	if err != nil {
		fx.t.Fatal(err)
	}
	return fx.get(id)
}

func (fx *fixture) add(src db.Source, rel string, data []byte) db.FileRecord {
	fx.t.Helper()
	writeFile(fx.t, src.RootPath, rel, data)
	return fx.index(src, rel, "application/octet-stream")
}

func (fx *fixture) get(id int64) db.FileRecord {
	fx.t.Helper()
	f, err := fx.store.GetFileByID(fx.ctx, id)
	if err != nil {
		fx.t.Fatal(err)
	}
	return f
}

func (fx *fixture) abs(src db.Source, rel string) string {
	return filepath.Join(src.RootPath, filepath.FromSlash(rel))
}

func randomBytes(seed int64, n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// flipBytesSilently simulates bit-rot: it inverts bytes in place, then restores the original mtime
// so size and mtime are exactly what the index recorded.
func flipBytesSilently(t *testing.T, path string, offsets ...int64) {
	t.Helper()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range offsets {
		var b [1]byte
		if _, err := f.ReadAt(b[:], off); err != nil {
			t.Fatal(err)
		}
		b[0] ^= 0xFF
		if _, err := f.WriteAt(b[:], off); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() || after.ModTime().UnixNano() != before.ModTime().UnixNano() {
		t.Fatalf("bit-rot simulation changed size/mtime: %v/%v -> %v/%v",
			before.Size(), before.ModTime(), after.Size(), after.ModTime())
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

func assertNoHealTemps(t *testing.T, dir string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".taog-heal-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("leftover heal temp files: %v", matches)
	}
}

func TestScrubDetectsSilentBitRotAndHealEventRestores(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	_, backup := fx.addSource("backup")

	payload := randomBytes(1, 300_000)
	target := fx.add(fx.src, "photos/2024/img.raw", payload)
	donor := fx.add(backup, "mirror/img.raw", payload)
	other := fx.add(fx.src, "docs/notes.txt", []byte("unrelated healthy file"))

	targetAbs := fx.abs(fx.src, target.RelPath)
	flipBytesSilently(t, targetAbs, 10, 150_000, 299_999)

	// A distinctive mode must survive the heal; on Windows (where only the read-only bit exists)
	// this also exercises replacing a read-only target.
	mode := os.FileMode(0o640)
	if runtime.GOOS == "windows" {
		mode = 0o444
		t.Cleanup(func() { _ = os.Chmod(targetAbs, 0o666) })
	}
	if err := os.Chmod(targetAbs, mode); err != nil {
		t.Fatal(err)
	}
	origInfo := mustStat(t, targetAbs)
	wantMode := origInfo.Mode().Perm()

	s := NewScrubber(fx.store, 3)
	report, err := s.Scrub(fx.ctx, 0)
	if err != nil {
		t.Fatalf("Scrub: %v", err)
	}
	if report.FilesChecked != 3 || report.FilesHealthy != 2 || report.BitRotDetected != 1 ||
		report.FilesSkippedChanged != 0 || report.FilesMissing != 0 || report.FilesUnreadable != 0 {
		t.Fatalf("unexpected report %+v", report)
	}
	if len(report.Events) != 1 {
		t.Fatalf("events = %+v", report.Events)
	}
	ev := report.Events[0]
	if ev.FileID != target.ID || ev.ExpectedBLAKE3 != target.Blake3Hash || ev.ActualBLAKE3 == target.Blake3Hash ||
		ev.Status != db.BitRotStatusDetected || len(ev.ActualBLAKE3) != 64 {
		t.Fatalf("unexpected event %+v", ev)
	}
	if !fx.get(target.ID).IsCorrupt || fx.get(donor.ID).IsCorrupt || fx.get(other.ID).IsCorrupt {
		t.Fatal("only the rotted file should be flagged corrupt")
	}

	// A second scrub neither re-reports nor duplicates the open event.
	again, err := s.Scrub(fx.ctx, fx.src.ID)
	if err != nil || again.BitRotDetected != 0 || again.FilesChecked != 1 {
		t.Fatalf("rescrub: %+v %v", again, err)
	}
	open, _ := s.ListEvents(fx.ctx, db.BitRotStatusOpen)
	if len(open) != 1 || open[0].ID != ev.ID {
		t.Fatalf("open events = %+v", open)
	}

	res, err := s.HealEvent(fx.ctx, ev.ID)
	if err != nil {
		t.Fatalf("HealEvent: %v", err)
	}
	if res.EventID != ev.ID || res.FileID != target.ID || res.HealedFromFileID != donor.ID ||
		res.RestoredBytes != int64(len(payload)) || res.VerifiedBLAKE3 != target.Blake3Hash {
		t.Fatalf("unexpected heal result %+v", res)
	}
	if !bytes.Equal(readFile(t, targetAbs), payload) {
		t.Fatal("target bytes were not restored")
	}
	healedInfo := mustStat(t, targetAbs)
	if healedInfo.ModTime().UnixNano() != origInfo.ModTime().UnixNano() {
		t.Fatalf("mtime not preserved: %v -> %v", origInfo.ModTime(), healedInfo.ModTime())
	}
	if healedInfo.Mode().Perm() != wantMode {
		t.Fatalf("mode not preserved: %v -> %v", wantMode, healedInfo.Mode().Perm())
	}
	assertNoHealTemps(t, filepath.Dir(targetAbs))

	got, err := fx.store.GetBitRotEvent(fx.ctx, ev.ID)
	if err != nil || got.Status != db.BitRotStatusHealed || got.HealedAt == nil ||
		got.HealedFromFileID == nil || *got.HealedFromFileID != donor.ID {
		t.Fatalf("event not marked healed: %+v %v", got, err)
	}
	healed := fx.get(target.ID)
	if healed.IsCorrupt || healed.Inode != 0 || healed.DeviceID != 0 || healed.Blake3Hash != target.Blake3Hash {
		t.Fatalf("unexpected healed row %+v", healed)
	}

	// The healed file matches the index again, so the next scrub is fully clean.
	final, err := s.Scrub(fx.ctx, 0)
	if err != nil || final.FilesChecked != 3 || final.FilesHealthy != 3 || final.BitRotDetected != 0 {
		t.Fatalf("post-heal scrub: %+v %v", final, err)
	}
	if _, err := s.HealEvent(fx.ctx, ev.ID); !errors.Is(err, ErrAlreadyHealed) {
		t.Fatalf("expected ErrAlreadyHealed, got %v", err)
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

func TestScrubSkipsLegitimatelyModifiedFiles(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	edited := fx.add(fx.src, "edited.txt", []byte("version one of the document"))
	grown := fx.add(fx.src, "grown.txt", []byte("short"))
	touched := fx.add(fx.src, "touched.txt", []byte("same bytes, new mtime"))

	later := time.Unix(0, edited.MtimeNS).Add(90 * time.Second)

	// Same size, new content, new mtime: a normal save, not rot.
	p := fx.abs(fx.src, edited.RelPath)
	writeFile(t, fx.root, edited.RelPath, []byte("version TWO of the document"))
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	// Different size, mtime forced back to the indexed value.
	p = fx.abs(fx.src, grown.RelPath)
	writeFile(t, fx.root, grown.RelPath, []byte("much longer content now"))
	if err := os.Chtimes(p, time.Unix(0, grown.MtimeNS), time.Unix(0, grown.MtimeNS)); err != nil {
		t.Fatal(err)
	}
	// Identical bytes, only the mtime moved.
	p = fx.abs(fx.src, touched.RelPath)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}

	report, err := NewScrubber(fx.store, 2).Scrub(fx.ctx, fx.src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if report.FilesSkippedChanged != 3 || report.FilesChecked != 0 || report.BitRotDetected != 0 || len(report.Events) != 0 {
		t.Fatalf("modified files must be skipped, not flagged: %+v", report)
	}
	evs, _ := fx.store.ListBitRotEvents(fx.ctx, "")
	if len(evs) != 0 || fx.get(edited.ID).IsCorrupt {
		t.Fatalf("no events or corrupt flags expected, got %+v", evs)
	}
}

func TestScrubMissingSymlinkAndUnsafeRows(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	gone := fx.add(fx.src, "gone.bin", []byte("soon deleted"))
	_ = fx.add(fx.src, "ok.bin", []byte("healthy"))
	if err := os.Remove(fx.abs(fx.src, gone.RelPath)); err != nil {
		t.Fatal(err)
	}

	// Rows that point outside the root must never be opened.
	outside := writeFile(t, t.TempDir(), "secret.bin", []byte("outside the source"))
	for _, rel := range []string{"../escape.bin", "a/../../escape.bin", "/abs/path.bin", `\abs\win.bin`} {
		if _, err := fx.store.UpsertFile(fx.ctx, db.FileRecord{
			SourceID: fx.src.ID, RelPath: rel, Filename: "x.bin", SizeBytes: 18, MtimeNS: 1, Blake3Hash: "deadbeef",
		}); err != nil {
			t.Fatal(err)
		}
	}
	wantMissing := 5

	// A symlink (in-root or escaping) is skipped, never followed.
	if err := os.Symlink(outside, fx.abs(fx.src, "link.bin")); err == nil {
		info, _ := os.Lstat(fx.abs(fx.src, "link.bin"))
		if _, err := fx.store.UpsertFile(fx.ctx, db.FileRecord{
			SourceID: fx.src.ID, RelPath: "link.bin", Filename: "link.bin", SizeBytes: info.Size(),
			MtimeNS: info.ModTime().UnixNano(), Blake3Hash: "deadbeef",
		}); err != nil {
			t.Fatal(err)
		}
		wantMissing++
	} else {
		t.Logf("symlink case skipped: %v", err)
	}

	report, err := NewScrubber(fx.store, 2).Scrub(fx.ctx, fx.src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if report.FilesMissing != wantMissing || report.FilesChecked != 1 || report.FilesHealthy != 1 || report.BitRotDetected != 0 {
		t.Fatalf("unexpected report %+v (want %d missing)", report, wantMissing)
	}
}

func TestResolveSafePath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "a/b.txt", []byte("x"))

	if got, err := resolveSafePath(root, "a/b.txt"); err != nil || got != filepath.Join(root, "a", "b.txt") {
		t.Fatalf("valid path: %q %v", got, err)
	}
	for _, rel := range []string{"", "../x", "a/../../x", "a/..", "/etc/passwd", `\x`, "a\x00b", `a\..\..\x`} {
		if _, err := resolveSafePath(root, rel); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("rel %q: expected ErrUnsafePath, got %v", rel, err)
		}
	}
	if runtime.GOOS == "windows" {
		for _, rel := range []string{`C:\Windows\x`, `C:x`, `\\server\share\x`} {
			if _, err := resolveSafePath(root, rel); !errors.Is(err, ErrUnsafePath) {
				t.Errorf("rel %q: expected ErrUnsafePath, got %v", rel, err)
			}
		}
	}
	if _, err := resolveSafePath("", "a/b.txt"); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("empty root: %v", err)
	}
	if _, err := resolveSafePath(root, "missing.txt"); err == nil || errors.Is(err, ErrUnsafePath) {
		t.Errorf("missing file should be a plain resolve error, got %v", err)
	}

	// A directory symlink that escapes the root is rejected even though the lexical path is inside.
	outside := t.TempDir()
	writeFile(t, outside, "leak.txt", []byte("secret"))
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Logf("symlink case skipped: %v", err)
		return
	}
	if _, err := resolveSafePath(root, "escape/leak.txt"); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("symlink escape: expected ErrUnsafePath, got %v", err)
	}
}

func TestHealRejectsHardlinkIdentityDonor(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	payload := randomBytes(2, 64_000)
	target := fx.add(fx.src, "t/data.bin", payload)
	twin := fx.add(fx.src, "u/data.bin", payload)

	// The index says twin is the same physical inode as target. Even though twin's bytes on disk
	// would verify, a hardlink of a corrupted inode can never heal it.
	twin.DeviceID, twin.Inode = target.DeviceID, target.Inode
	if _, err := fx.store.UpsertFile(fx.ctx, twin); err != nil {
		t.Fatal(err)
	}
	// The upsert drops hashes on an identity change; restore the digest exact dedup would share.
	if err := fx.store.UpdateBLAKE3HashesBatch(fx.ctx, map[int64]string{twin.ID: target.Blake3Hash}); err != nil {
		t.Fatal(err)
	}
	if dedup.PhysicalKeyOf(fx.get(twin.ID)) != dedup.PhysicalKeyOf(target) {
		t.Fatal("fixture: twin should share target's physical key")
	}

	targetAbs := fx.abs(fx.src, target.RelPath)
	flipBytesSilently(t, targetAbs, 5)
	corrupted := readFile(t, targetAbs)

	s := NewScrubber(fx.store, 1)
	report, err := s.Scrub(fx.ctx, fx.src.ID)
	if err != nil || report.BitRotDetected != 1 {
		t.Fatalf("scrub: %+v %v", report, err)
	}
	evID := report.Events[0].ID

	_, err = s.HealEvent(fx.ctx, evID)
	if !errors.Is(err, ErrNoHealthyDuplicate) || !strings.Contains(err.Error(), "hardlink") {
		t.Fatalf("expected ErrNoHealthyDuplicate citing hardlink, got %v", err)
	}
	if !bytes.Equal(readFile(t, targetAbs), corrupted) {
		t.Fatal("target must be untouched when no donor verifies")
	}
	assertNoHealTemps(t, filepath.Dir(targetAbs))

	// An independent copy elsewhere heals it.
	good := fx.add(fx.src, "v/data.bin", payload)
	res, err := s.HealEvent(fx.ctx, evID)
	if err != nil || res.HealedFromFileID != good.ID {
		t.Fatalf("heal from independent copy: %+v %v", res, err)
	}
	if !bytes.Equal(readFile(t, targetAbs), payload) {
		t.Fatal("target not restored")
	}
}

func TestHealRejectsOnDiskHardlinkDonor(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	payload := randomBytes(3, 50_000)
	target := fx.add(fx.src, "orig.bin", payload)
	linkAbs := fx.abs(fx.src, "link.bin")
	if err := os.Link(fx.abs(fx.src, target.RelPath), linkAbs); err != nil {
		t.Skipf("hardlinks unsupported here: %v", err)
	}
	// Indexed with a distinct fake inode, so only the on-disk identity check can catch it.
	link := fx.index(fx.src, "link.bin", "application/octet-stream")
	if link.Blake3Hash != target.Blake3Hash {
		t.Fatal("fixture: hardlink should hash identically")
	}

	flipBytesSilently(t, fx.abs(fx.src, target.RelPath), 1000)
	s := NewScrubber(fx.store, 2)
	report, err := s.Scrub(fx.ctx, fx.src.ID)
	if err != nil || report.BitRotDetected != 2 { // both names see the rotted inode
		t.Fatalf("scrub: %+v %v", report, err)
	}
	// Re-open the link row as a would-be donor (as if its own event were dismissed).
	if err := fx.store.UpdateFileCorruptFlags(fx.ctx, map[int64]bool{link.ID: false}); err != nil {
		t.Fatal(err)
	}
	var targetEvent int64
	for _, ev := range report.Events {
		if ev.FileID == target.ID {
			targetEvent = ev.ID
		}
	}
	_, err = s.HealEvent(fx.ctx, targetEvent)
	if !errors.Is(err, ErrNoHealthyDuplicate) || !strings.Contains(err.Error(), "hardlink") {
		t.Fatalf("expected hardlink donor rejection, got %v", err)
	}
}

func TestHealRejectsCorruptedDonor(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	_, backup := fx.addSource("backup")
	payload := randomBytes(4, 120_000)
	target := fx.add(fx.src, "a.bin", payload)
	badDonor := fx.add(fx.src, "copy/a.bin", payload)

	targetAbs := fx.abs(fx.src, target.RelPath)
	flipBytesSilently(t, targetAbs, 77)
	// The donor rotted too but has not been scrubbed yet, so the index still calls it healthy.
	flipBytesSilently(t, fx.abs(fx.src, badDonor.RelPath), 90_000)
	corrupted := readFile(t, targetAbs)

	s := NewScrubber(fx.store, 2)
	actual, _, err := hashPath(fx.ctx, targetAbs)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := fx.store.CreateBitRotEvent(fx.ctx, target.ID, target.Blake3Hash, actual)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.HealEvent(fx.ctx, ev.ID)
	if !errors.Is(err, ErrNoHealthyDuplicate) || !strings.Contains(err.Error(), "donor is corrupt") {
		t.Fatalf("expected corrupted donor rejection, got %v", err)
	}
	if !bytes.Equal(readFile(t, targetAbs), corrupted) {
		t.Fatal("target must be untouched")
	}
	assertNoHealTemps(t, filepath.Dir(targetAbs))
	if got, _ := fx.store.GetBitRotEvent(fx.ctx, ev.ID); got.Status != db.BitRotStatusDetected {
		t.Fatalf("event should stay open, got %+v", got)
	}

	// A verified copy on another source is used instead.
	good := fx.add(backup, "vault/a.bin", payload)
	res, err := s.HealEvent(fx.ctx, ev.ID)
	if err != nil || res.HealedFromFileID != good.ID {
		t.Fatalf("heal from verified backup: %+v %v", res, err)
	}
	if !bytes.Equal(readFile(t, targetAbs), payload) {
		t.Fatal("target not restored")
	}
}

func TestHealNoDuplicatesAndUnknownEvent(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	target := fx.add(fx.src, "lonely.bin", randomBytes(5, 4096))
	flipBytesSilently(t, fx.abs(fx.src, target.RelPath), 0)

	s := NewScrubber(fx.store, 1)
	report, err := s.Scrub(fx.ctx, 0)
	if err != nil || report.BitRotDetected != 1 {
		t.Fatalf("scrub: %+v %v", report, err)
	}
	if _, err := s.HealEvent(fx.ctx, report.Events[0].ID); !errors.Is(err, ErrNoHealthyDuplicate) {
		t.Fatalf("expected ErrNoHealthyDuplicate, got %v", err)
	}
	if _, err := s.HealEvent(fx.ctx, 424242); !errors.Is(err, db.ErrBitRotEventNotFound) {
		t.Fatalf("expected ErrBitRotEventNotFound, got %v", err)
	}
}

func TestHealRefusesLegitimatelyChangedTarget(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	payload := randomBytes(6, 10_000)
	target := fx.add(fx.src, "doc.bin", payload)
	_ = fx.add(fx.src, "doc-copy.bin", payload)
	targetAbs := fx.abs(fx.src, target.RelPath)
	flipBytesSilently(t, targetAbs, 42)

	s := NewScrubber(fx.store, 1)
	report, err := s.Scrub(fx.ctx, 0)
	if err != nil || report.BitRotDetected != 1 {
		t.Fatalf("scrub: %+v %v", report, err)
	}

	// A second edit can preserve the indexed size and timestamp.
	flipBytesSilently(t, targetAbs, 76)
	edited := readFile(t, targetAbs)
	if _, err := s.HealEvent(fx.ctx, report.Events[0].ID); !errors.Is(err, ErrTargetChanged) {
		t.Fatalf("expected a changed target digest to block heal, got %v", err)
	}
	if !bytes.Equal(readFile(t, targetAbs), edited) {
		t.Fatal("same-metadata edit was overwritten")
	}

	// The user saves new content before clicking heal: it must not be overwritten.
	newContent := []byte("brand new user content")
	writeFile(t, fx.root, target.RelPath, newContent)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(targetAbs, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HealEvent(fx.ctx, report.Events[0].ID); !errors.Is(err, ErrTargetChanged) {
		t.Fatalf("expected ErrTargetChanged, got %v", err)
	}
	if !bytes.Equal(readFile(t, targetAbs), newContent) {
		t.Fatal("user content was overwritten")
	}
}

func TestHealTransientMismatchMarksHealedWithoutCopy(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	target := fx.add(fx.src, "fine.bin", randomBytes(7, 8192))
	ev, err := fx.store.CreateBitRotEvent(fx.ctx, target.ID, target.Blake3Hash, strings.Repeat("0", 64))
	if err != nil {
		t.Fatal(err)
	}
	res, err := NewScrubber(fx.store, 1).HealEvent(fx.ctx, ev.ID)
	if err != nil || res.HealedFromFileID != 0 || res.RestoredBytes != 0 || res.VerifiedBLAKE3 != target.Blake3Hash {
		t.Fatalf("unexpected result %+v %v", res, err)
	}
	if got, _ := fx.store.GetBitRotEvent(fx.ctx, ev.ID); got.Status != db.BitRotStatusHealed || got.HealedFromFileID != nil {
		t.Fatalf("event should be healed without donor: %+v", got)
	}
	if f := fx.get(target.ID); f.Inode == 0 {
		t.Fatal("identity must be kept when nothing was replaced")
	}
}

func TestScrubManyFilesConcurrently(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	var rotted []db.FileRecord
	for i := 0; i < 40; i++ {
		r := fx.add(fx.src, fmt.Sprintf("bulk/%02d/f%02d.bin", i%7, i), randomBytes(int64(100+i), 2048+i*13))
		if i%13 == 0 {
			rotted = append(rotted, r)
		}
	}
	for _, r := range rotted {
		flipBytesSilently(t, fx.abs(fx.src, r.RelPath), 3)
	}
	report, err := NewScrubber(fx.store, 8).Scrub(fx.ctx, fx.src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if report.FilesChecked != 40 || report.BitRotDetected != len(rotted) || report.FilesHealthy != 40-len(rotted) {
		t.Fatalf("unexpected report %+v", report)
	}
	for i := 1; i < len(report.Events); i++ {
		if report.Events[i-1].ID >= report.Events[i].ID {
			t.Fatalf("events not sorted by id: %+v", report.Events)
		}
	}
}

func TestScrubErrors(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	_ = fx.add(fx.src, "a.bin", []byte("abc"))
	s := NewScrubber(fx.store, 0)
	if s.concurrency != defaultConcurrency {
		t.Fatalf("default concurrency = %d", s.concurrency)
	}
	if _, err := s.Scrub(fx.ctx, 9999); !errors.Is(err, db.ErrSourceNotFound) {
		t.Fatalf("expected ErrSourceNotFound, got %v", err)
	}
	cancelled, cancel := context.WithCancel(fx.ctx)
	cancel()
	if _, err := s.Scrub(cancelled, fx.src.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
