package health

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"lukechampine.com/blake3"

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/dedup"
)

const (
	defaultConcurrency = 2
	hashBufferSize     = 256 << 10
	healTempPattern    = ".taog-heal-*"
)

var (
	// ErrNoHealthyDuplicate is returned when no duplicate verifies on disk to the expected digest.
	ErrNoHealthyDuplicate = errors.New("no verified healthy duplicate available")
	// ErrAlreadyHealed is returned when healing an event that is already closed.
	ErrAlreadyHealed = errors.New("bit-rot event is already healed")
	// ErrTargetChanged is returned when the corrupted file was legitimately modified (size, mtime
	// or indexed digest differ) after detection; healing would overwrite newer user content.
	ErrTargetChanged = errors.New("target file changed since bit-rot was detected")
	// ErrUnsafePath is returned for rel_paths that are absolute, contain NUL or "..", or resolve
	// (lexically or through symlinks) outside their source root.
	ErrUnsafePath = errors.New("unsafe path")

	errDonorRejected = errors.New("donor rejected")
)

// ScrubReport summarizes one bit-rot scrub pass.
type ScrubReport struct {
	// FilesChecked counts files fully re-hashed and compared (FilesHealthy + BitRotDetected).
	FilesChecked int `json:"files_checked"`
	FilesHealthy int `json:"files_healthy"`
	// FilesSkippedChanged counts files whose size or mtime differ from the index: legitimate
	// modifications awaiting a rescan, never bit-rot.
	FilesSkippedChanged int `json:"files_skipped_changed"`
	// FilesMissing counts rows whose path is gone, unsafe, a symlink or not a regular file.
	FilesMissing int `json:"files_missing"`
	// FilesUnreadable counts files that exist but could not be opened or read to the end.
	FilesUnreadable int           `json:"files_unreadable"`
	BitRotDetected  int           `json:"bit_rot_detected"`
	Events          []BitRotEvent `json:"events"`
}

// HealResult describes a completed self-heal.
type HealResult struct {
	EventID int64 `json:"event_id"`
	FileID  int64 `json:"file_id"`
	// HealedFromFileID is 0 when the target already verified healthy and nothing was copied.
	HealedFromFileID int64  `json:"healed_from_file_id"`
	RestoredBytes    int64  `json:"restored_bytes"`
	VerifiedBLAKE3   string `json:"verified_blake3"`
}

// Scrubber re-verifies stored BLAKE3 digests against disk and heals rot from verified duplicates.
type Scrubber struct {
	store       *db.Store
	concurrency int
}

// NewScrubber builds a scrubber bounding concurrent disk hashing to concurrency (default 2).
func NewScrubber(store *db.Store, concurrency int) *Scrubber {
	if concurrency <= 0 {
		concurrency = defaultConcurrency
	}
	return &Scrubber{store: store, concurrency: concurrency}
}

func toBitRotEvent(r db.BitRotEventRecord) BitRotEvent {
	return BitRotEvent(r)
}

// ListEvents returns bit-rot events filtered like db.Store.ListBitRotEvents ("", "open", status).
func (s *Scrubber) ListEvents(ctx context.Context, status string) ([]BitRotEvent, error) {
	recs, err := s.store.ListBitRotEvents(ctx, status)
	if err != nil {
		return nil, err
	}
	out := make([]BitRotEvent, 0, len(recs))
	for _, r := range recs {
		out = append(out, toBitRotEvent(r))
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

// resolveSafePath joins a POSIX rel_path to a source root. It rejects empty, NUL-containing,
// absolute and ".."-bearing paths, and requires the symlink-resolved file to stay inside the
// symlink-resolved root. The returned path is the unresolved join, so callers can Lstat it to
// refuse a final-component symlink.
func resolveSafePath(root, rel string) (string, error) {
	if root == "" || strings.ContainsRune(root, 0) {
		return "", fmt.Errorf("%w: invalid source root %q", ErrUnsafePath, root)
	}
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("%w: invalid rel_path %q", ErrUnsafePath, rel)
	}
	native := filepath.FromSlash(rel)
	if filepath.IsAbs(native) || filepath.VolumeName(native) != "" ||
		strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", fmt.Errorf("%w: rel_path %q is absolute", ErrUnsafePath, rel)
	}
	for _, part := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return "", fmt.Errorf("%w: rel_path %q escapes the source root", ErrUnsafePath, rel)
		}
	}
	cleanRoot := filepath.Clean(root)
	abs := filepath.Join(cleanRoot, native)
	if !within(cleanRoot, abs) {
		return "", fmt.Errorf("%w: rel_path %q escapes the source root", ErrUnsafePath, rel)
	}
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", fmt.Errorf("resolve source root: %w", err)
	}
	realFile, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", rel, err)
	}
	if !within(realRoot, realFile) {
		return "", fmt.Errorf("%w: %q resolves outside the source root via a symlink", ErrUnsafePath, rel)
	}
	return abs, nil
}

func within(root, target string) bool {
	r, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}

// matchesIndex reports whether an on-disk file still has the size and mtime recorded at scan time.
func matchesIndex(fi os.FileInfo, rec db.FileRecord) bool {
	return fi.Size() == rec.SizeBytes && fi.ModTime().UnixNano() == rec.MtimeNS
}

func sourceRoots(ctx context.Context, store *db.Store, sourceID int64) (map[int64]string, error) {
	if sourceID > 0 {
		src, err := store.GetSource(ctx, sourceID)
		if err != nil {
			return nil, err
		}
		return map[int64]string{src.ID: src.RootPath}, nil
	}
	sources, err := store.ListSources(ctx)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	roots := make(map[int64]string, len(sources))
	for _, src := range sources {
		roots[src.ID] = src.RootPath
	}
	return roots, nil
}

// ctxReader aborts a long stream as soon as ctx is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// hashStream returns the hex BLAKE3-256 digest of r and the number of bytes consumed.
func hashStream(ctx context.Context, r io.Reader) (string, int64, error) {
	h := blake3.New(32, nil)
	n, err := io.CopyBuffer(h, ctxReader{ctx: ctx, r: r}, make([]byte, hashBufferSize))
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func hashPath(ctx context.Context, path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	return hashStream(ctx, f)
}

// runPool applies fn to every item with at most n workers and hands each result to sink on the
// calling goroutine, so sink needs no locking. Feeding stops once ctx is cancelled.
func runPool[T, R any](ctx context.Context, items []T, n int, fn func(T) R, sink func(R)) {
	jobs := make(chan T)
	results := make(chan R)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range jobs {
				results <- fn(it)
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, it := range items {
			select {
			case jobs <- it:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()
	for r := range results {
		sink(r)
	}
}

// ---------------------------------------------------------------------------
// Scrub
// ---------------------------------------------------------------------------

type scrubOutcome int

const (
	outcomeHealthy scrubOutcome = iota
	outcomeRot
	outcomeChanged
	outcomeMissing
	outcomeUnreadable
	outcomeCanceled
)

type scrubResult struct {
	rec     db.FileRecord
	outcome scrubOutcome
	actual  string
}

// checkFile re-hashes one indexed file. Only a file whose size and mtime match the index before,
// during and after a complete read, and whose identity did not change, can be reported as rot.
func checkFile(ctx context.Context, root string, rec db.FileRecord) scrubResult {
	res := scrubResult{rec: rec}
	abs, err := resolveSafePath(root, rec.RelPath)
	if err != nil {
		res.outcome = outcomeMissing
		return res
	}
	before, err := os.Lstat(abs)
	if err != nil || !before.Mode().IsRegular() { // missing, symlink, directory, device...
		res.outcome = outcomeMissing
		return res
	}
	if !matchesIndex(before, rec) {
		res.outcome = outcomeChanged
		return res
	}

	f, err := os.Open(abs)
	if err != nil {
		res.outcome = outcomeUnreadable
		if errors.Is(err, fs.ErrNotExist) {
			res.outcome = outcomeMissing
		}
		return res
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		res.outcome = outcomeUnreadable
		return res
	}
	if !os.SameFile(before, opened) || !matchesIndex(opened, rec) {
		res.outcome = outcomeChanged // swapped between Lstat and Open
		return res
	}

	digest, n, err := hashStream(ctx, f)
	if err != nil {
		res.outcome = outcomeUnreadable
		if ctx.Err() != nil {
			res.outcome = outcomeCanceled
		}
		return res
	}
	after, err := f.Stat()
	if err != nil {
		res.outcome = outcomeUnreadable
		return res
	}
	if n != rec.SizeBytes || !matchesIndex(after, rec) {
		res.outcome = outcomeChanged // written to while hashing
		return res
	}
	if cur, err := os.Lstat(abs); err != nil || !os.SameFile(cur, opened) || !matchesIndex(cur, rec) {
		res.outcome = outcomeChanged // replaced while hashing
		return res
	}

	if strings.EqualFold(digest, rec.Blake3Hash) {
		res.outcome = outcomeHealthy
		return res
	}
	res.outcome = outcomeRot
	res.actual = digest
	return res
}

// Scrub re-hashes every non-corrupt, hashed file of sourceID (all sources when 0). A file whose
// size and mtime still match the index but whose bytes no longer hash to the stored digest is
// silent bit-rot: an event is recorded (idempotently) and the file is flagged corrupt. Files whose
// size or mtime changed are skipped as legitimate modifications. On cancellation the partial
// report is returned with ctx.Err().
func (s *Scrubber) Scrub(ctx context.Context, sourceID int64) (ScrubReport, error) {
	report := ScrubReport{Events: []BitRotEvent{}}
	roots, err := sourceRoots(ctx, s.store, sourceID)
	if err != nil {
		return report, err
	}
	files, err := s.store.ListHashedFilesForScrub(ctx, sourceID)
	if err != nil {
		return report, fmt.Errorf("list hashed files: %w", err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Detections are persisted even if the scrub is cancelled mid-flight.
	persistCtx := context.WithoutCancel(ctx)
	var persistErr error

	runPool(runCtx, files, s.concurrency,
		func(rec db.FileRecord) scrubResult {
			root, ok := roots[rec.SourceID]
			if !ok {
				return scrubResult{rec: rec, outcome: outcomeMissing}
			}
			return checkFile(runCtx, root, rec)
		},
		func(r scrubResult) {
			switch r.outcome {
			case outcomeHealthy:
				report.FilesChecked++
				report.FilesHealthy++
			case outcomeChanged:
				report.FilesSkippedChanged++
			case outcomeMissing:
				report.FilesMissing++
			case outcomeUnreadable:
				report.FilesUnreadable++
			case outcomeRot:
				report.FilesChecked++
				if persistErr != nil {
					return
				}
				ev, err := s.store.CreateBitRotEvent(persistCtx, r.rec.ID, r.rec.Blake3Hash, r.actual)
				if err == nil {
					err = s.store.UpdateFileCorruptFlags(persistCtx, map[int64]bool{r.rec.ID: true})
				}
				if err != nil {
					persistErr = fmt.Errorf("record bit-rot for file %d: %w", r.rec.ID, err)
					cancel()
					return
				}
				report.BitRotDetected++
				report.Events = append(report.Events, toBitRotEvent(ev))
			}
		})

	sort.Slice(report.Events, func(i, j int) bool { return report.Events[i].ID < report.Events[j].ID })
	if persistErr != nil {
		return report, persistErr
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	return report, nil
}

// ---------------------------------------------------------------------------
// Heal
// ---------------------------------------------------------------------------

func rejectDonor(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errDonorRejected, fmt.Sprintf(format, args...))
}

// donorReader tags read failures so a flaky donor is skipped instead of aborting the heal.
type donorReader struct {
	ctx context.Context
	r   io.Reader
}

func (d donorReader) Read(p []byte) (int, error) {
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := d.r.Read(p)
	if err != nil && err != io.EOF {
		return n, rejectDonor("read donor: %v", err)
	}
	return n, err
}

// HealEvent restores the corrupted file of an open bit-rot event from a duplicate whose bytes
// verify on disk to the event's expected digest. The donor is verified before the target is
// touched, copied to a temp file beside the target that is verified again, given the target's
// mode and mtime, and atomically renamed over the target, which is then re-verified. Hardlinks of
// the target and corrupted donors are rejected; ErrNoHealthyDuplicate means no donor verified.
func (s *Scrubber) HealEvent(ctx context.Context, eventID int64) (HealResult, error) {
	ev, err := s.store.GetBitRotEvent(ctx, eventID)
	if err != nil {
		return HealResult{}, err
	}
	if ev.Status == db.BitRotStatusHealed {
		return HealResult{}, ErrAlreadyHealed
	}
	target, err := s.store.GetFileByID(ctx, ev.FileID)
	if err != nil {
		return HealResult{}, fmt.Errorf("load target file %d: %w", ev.FileID, err)
	}
	if !strings.EqualFold(target.Blake3Hash, ev.ExpectedBLAKE3) {
		return HealResult{}, fmt.Errorf("%w: indexed digest no longer matches the event", ErrTargetChanged)
	}
	src, err := s.store.GetSource(ctx, target.SourceID)
	if err != nil {
		return HealResult{}, fmt.Errorf("load target source: %w", err)
	}
	targetAbs, err := resolveSafePath(src.RootPath, target.RelPath)
	if err != nil {
		return HealResult{}, fmt.Errorf("resolve target: %w", err)
	}
	tInfo, err := os.Lstat(targetAbs)
	if err != nil {
		return HealResult{}, fmt.Errorf("stat target: %w", err)
	}
	if !tInfo.Mode().IsRegular() {
		return HealResult{}, fmt.Errorf("%w: target %q is not a regular file", ErrUnsafePath, target.RelPath)
	}
	if !matchesIndex(tInfo, target) {
		return HealResult{}, fmt.Errorf("%w: size or mtime differ from the index", ErrTargetChanged)
	}

	result := HealResult{EventID: ev.ID, FileID: target.ID, VerifiedBLAKE3: ev.ExpectedBLAKE3}

	// The mismatch may have been transient (flaky read path): nothing to copy if it hashes clean now.
	digest, n, err := hashPath(ctx, targetAbs)
	if err != nil {
		return HealResult{}, fmt.Errorf("read target: %w", err)
	}
	if n == target.SizeBytes && strings.EqualFold(digest, ev.ExpectedBLAKE3) {
		if err := s.store.MarkBitRotHealed(ctx, ev.ID, 0, time.Now()); err != nil {
			return HealResult{}, fmt.Errorf("mark event healed: %w", err)
		}
		return result, nil
	}
	if n != target.SizeBytes || !strings.EqualFold(digest, ev.ActualBLAKE3) {
		return HealResult{}, ErrTargetChanged
	}

	donors, err := s.store.FindHealthyDuplicates(ctx, ev.ExpectedBLAKE3, ev.FileID)
	if err != nil {
		return HealResult{}, fmt.Errorf("find duplicates: %w", err)
	}
	roots := map[int64]string{src.ID: src.RootPath}
	targetKey := dedup.PhysicalKeyOf(target)
	var rejected []string
	for _, d := range donors {
		if err := ctx.Err(); err != nil {
			return HealResult{}, err
		}
		if dedup.PhysicalKeyOf(d) == targetKey {
			rejected = append(rejected, fmt.Sprintf("file %d: hardlink of the corrupted inode", d.ID))
			continue
		}
		if d.SizeBytes != target.SizeBytes {
			rejected = append(rejected, fmt.Sprintf("file %d: indexed size differs", d.ID))
			continue
		}
		root, ok := roots[d.SourceID]
		if !ok {
			dsrc, err := s.store.GetSource(ctx, d.SourceID)
			if err != nil {
				rejected = append(rejected, fmt.Sprintf("file %d: source: %v", d.ID, err))
				continue
			}
			root = dsrc.RootPath
			roots[d.SourceID] = root
		}
		donorAbs, err := resolveSafePath(root, d.RelPath)
		if err != nil {
			rejected = append(rejected, fmt.Sprintf("file %d: %v", d.ID, err))
			continue
		}

		n, err := restoreFromDonor(ctx, targetAbs, tInfo, donorAbs, ev.ExpectedBLAKE3, ev.ActualBLAKE3, target.SizeBytes)
		if errors.Is(err, errDonorRejected) {
			rejected = append(rejected, fmt.Sprintf("file %d: %v", d.ID, err))
			continue
		}
		if err != nil {
			return HealResult{}, err
		}

		// The bytes on disk are healed; persist even if the caller cancels now.
		persistCtx := context.WithoutCancel(ctx)
		if err := s.store.ResetFileIdentity(persistCtx, target.ID); err != nil {
			return HealResult{}, fmt.Errorf("reset target identity: %w", err)
		}
		if err := s.store.MarkBitRotHealed(persistCtx, ev.ID, d.ID, time.Now()); err != nil {
			return HealResult{}, fmt.Errorf("mark event healed: %w", err)
		}
		result.HealedFromFileID = d.ID
		result.RestoredBytes = n
		return result, nil
	}

	detail := "no candidates share the expected digest"
	if len(rejected) > 0 {
		detail = strings.Join(rejected, "; ")
	}
	return HealResult{}, fmt.Errorf("%w for event %d: %s", ErrNoHealthyDuplicate, ev.ID, detail)
}

// restoreFromDonor verifies donorAbs and atomically replaces targetAbs with its bytes. Errors
// wrapping errDonorRejected mean "try the next donor"; any other error aborts the heal.
func restoreFromDonor(ctx context.Context, targetAbs string, tInfo os.FileInfo, donorAbs, expected, observed string, size int64) (int64, error) {
	// 1. Verify the donor on disk before touching anything near the target.
	dInfo, err := os.Lstat(donorAbs)
	if err != nil {
		return 0, rejectDonor("stat donor: %v", err)
	}
	if !dInfo.Mode().IsRegular() {
		return 0, rejectDonor("donor is not a regular file")
	}
	if os.SameFile(dInfo, tInfo) {
		return 0, rejectDonor("donor is a hardlink of the corrupted target")
	}
	if dInfo.Size() != size {
		return 0, rejectDonor("donor size %d differs from %d", dInfo.Size(), size)
	}
	digest, n, err := hashPath(ctx, donorAbs)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, rejectDonor("hash donor: %v", err)
	}
	if n != size || !strings.EqualFold(digest, expected) {
		return 0, rejectDonor("donor bytes hash to %s, not the expected digest (donor is corrupt)", digest)
	}

	// 2. Stream the donor into a temp file in the target directory (same filesystem as the target,
	// so the final rename is atomic), hashing exactly the bytes written.
	tmp, err := os.CreateTemp(filepath.Dir(targetAbs), healTempPattern)
	if err != nil {
		return 0, fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	renamed := false
	defer func() {
		if tmp != nil {
			_ = tmp.Close()
		}
		if !renamed {
			_ = os.Remove(tmpPath)
		}
	}()

	donor, err := os.Open(donorAbs)
	if err != nil {
		return 0, rejectDonor("open donor: %v", err)
	}
	h := blake3.New(32, nil)
	copied, err := io.CopyBuffer(io.MultiWriter(tmp, h), donorReader{ctx: ctx, r: donor}, make([]byte, hashBufferSize))
	_ = donor.Close()
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if errors.Is(err, errDonorRejected) {
			return 0, err
		}
		return 0, fmt.Errorf("write temp file: %w", err)
	}
	if copied != size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), expected) {
		return 0, rejectDonor("donor changed while copying")
	}
	if err := tmp.Sync(); err != nil {
		return 0, fmt.Errorf("sync temp file: %w", err)
	}
	err = tmp.Close()
	tmp = nil // every handle is closed before the rename (required on Windows)
	if err != nil {
		return 0, fmt.Errorf("close temp file: %w", err)
	}

	// 3. Re-read the temp file from disk.
	if digest, n, err := hashPath(ctx, tmpPath); err != nil {
		return 0, fmt.Errorf("verify temp file: %w", err)
	} else if n != size || !strings.EqualFold(digest, expected) {
		return 0, fmt.Errorf("temp copy failed verification (got %s, %d bytes)", digest, n)
	}

	// 4. Preserve the original mtime and mode (mtime first: setting times on a file that is
	// already read-only is not portable).
	if err := os.Chtimes(tmpPath, time.Time{}, tInfo.ModTime()); err != nil {
		return 0, fmt.Errorf("preserve mtime: %w", err)
	}
	if err := os.Chmod(tmpPath, tInfo.Mode().Perm()); err != nil {
		return 0, fmt.Errorf("preserve mode: %w", err)
	}

	// 5. Atomic replace. Windows refuses to replace a read-only destination, so its read-only bit
	// is lifted for the rename and restored if the rename fails.
	digest, n, err = hashPath(ctx, targetAbs)
	if err != nil {
		return 0, fmt.Errorf("recheck target: %w", err)
	}
	cur, err := os.Lstat(targetAbs)
	if err != nil || !os.SameFile(cur, tInfo) || cur.Mode() != tInfo.Mode() ||
		!cur.ModTime().Equal(tInfo.ModTime()) || cur.Size() != size ||
		n != size || !strings.EqualFold(digest, observed) {
		return 0, ErrTargetChanged
	}
	liftedReadOnly := false
	if runtime.GOOS == "windows" && tInfo.Mode().Perm()&0o200 == 0 {
		if err := os.Chmod(targetAbs, tInfo.Mode().Perm()|0o200); err != nil {
			return 0, fmt.Errorf("clear read-only on target: %w", err)
		}
		liftedReadOnly = true
	}
	if err := os.Rename(tmpPath, targetAbs); err != nil {
		if liftedReadOnly {
			_ = os.Chmod(targetAbs, tInfo.Mode().Perm())
		}
		return 0, fmt.Errorf("replace target: %w", err)
	}
	renamed = true

	// 6. Re-verify the target as it now exists on disk.
	digest, n, err = hashPath(ctx, targetAbs)
	if err != nil {
		return 0, fmt.Errorf("verify restored target: %w", err)
	}
	if n != size || !strings.EqualFold(digest, expected) {
		return 0, fmt.Errorf("restored target failed verification (got %s, %d bytes)", digest, n)
	}
	return copied, nil
}
