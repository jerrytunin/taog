package remediate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"lukechampine.com/blake3"

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/health"
	"github.com/jerrytunin/taog/internal/scanner"
)

const (
	hashBufferSize      = 256 << 10
	quarantineStampFmt  = "20060102-150405"
	linkTempPrefix      = ".taog-link-"
	errorWindowsNotSame = syscall.Errno(17) // ERROR_NOT_SAME_DEVICE
)

// errNoop marks an item that needs no action (already fixed, the keep file itself, listed twice...).
var errNoop = errors.New("nothing to do")

// ItemStatus is the outcome of one remediation item.
type ItemStatus string

const (
	// StatusSucceeded means the action was carried out.
	StatusSucceeded ItemStatus = "succeeded"
	// StatusPlanned means a dry run found every precondition satisfied.
	StatusPlanned ItemStatus = "planned"
	// StatusSkipped means a guard refused the item (protected, keep-forever, already linked) or
	// there was nothing to do.
	StatusSkipped ItemStatus = "skipped"
	// StatusFailed means a precondition or the action itself failed.
	StatusFailed ItemStatus = "failed"
)

// ExecuteRequest describes one remediation batch.
type ExecuteRequest struct {
	Mode ActionMode `json:"mode"`
	// TargetFileIDs and TargetPaths (absolute on-disk paths of indexed files) select the files to act
	// on. For ModeHealBitRot every open bit-rot event of each target is healed.
	TargetFileIDs []int64  `json:"target_file_ids"`
	TargetPaths   []string `json:"target_paths"`
	// KeepFileID is required by ModeHardlink and ModeSymlink. For ModeDelete and ModeQuarantine it
	// is optional; when set, each target must hash identically to it on disk before it is removed.
	KeepFileID int64 `json:"keep_file_id"`
	// BitRotEventIDs lists events to heal (ModeHealBitRot only).
	BitRotEventIDs []int64 `json:"bitrot_event_ids"`
	DryRun         bool    `json:"dry_run"`
}

// ItemResult is the outcome of one target file or bit-rot event.
type ItemResult struct {
	FileID  int64 `json:"file_id,omitempty"`
	EventID int64 `json:"event_id,omitempty"`
	// Path is the target's absolute on-disk path (or the requested path when it did not resolve).
	Path string `json:"path,omitempty"`
	// Destination is the quarantine location, the new name, the keep file linked to, or the
	// symlink's target, depending on the mode.
	Destination    string     `json:"destination,omitempty"`
	Status         ItemStatus `json:"status"`
	BytesReclaimed int64      `json:"bytes_reclaimed"`
	Message        string     `json:"message,omitempty"`
	Error          string     `json:"error,omitempty"`
	// Err is the underlying error, for errors.Is checks by callers.
	Err error `json:"-"`
}

// ExecuteReport summarizes a remediation batch. In a dry run Succeeded counts planned items and
// BytesReclaimed is the projected total. BytesReclaimed counts the bytes removed from the indexed
// library (deleted, quarantined or replaced by a link).
type ExecuteReport struct {
	Mode           ActionMode   `json:"mode"`
	DryRun         bool         `json:"dry_run"`
	Succeeded      int          `json:"succeeded"`
	Skipped        int          `json:"skipped"`
	Failed         int          `json:"failed"`
	BytesReclaimed int64        `json:"bytes_reclaimed"`
	Results        []ItemResult `json:"results"`
}

func (r *ExecuteReport) add(item ItemResult) {
	switch item.Status {
	case StatusSucceeded, StatusPlanned:
		r.Succeeded++
	case StatusSkipped:
		r.Skipped++
	default:
		r.Failed++
	}
	r.BytesReclaimed += item.BytesReclaimed
	r.Results = append(r.Results, item)
}

// fsOps holds the filesystem primitives the engine swaps in tests (e.g. to force the
// cross-device copy fallback).
type fsOps struct {
	link   func(oldname, newname string) error
	rename func(oldpath, newpath string) error
}

// Engine executes remediation batches behind protected-path, keep-forever and integrity guards.
type Engine struct {
	store         *db.Store
	scrubber      *health.Scrubber
	quarantineDir string
	now           func() time.Time
	ops           fsOps
}

// NewEngine builds an engine. scrubber is only needed for ModeHealBitRot and quarantineDir only
// for ModeQuarantine.
func NewEngine(store *db.Store, scrubber *health.Scrubber, quarantineDir string) *Engine {
	return &Engine{
		store:         store,
		scrubber:      scrubber,
		quarantineDir: quarantineDir,
		now:           time.Now,
		ops:           fsOps{link: os.Link, rename: os.Rename},
	}
}

func validMode(m ActionMode) bool {
	switch m {
	case ModeQuarantine, ModeHardlink, ModeSymlink, ModeDelete, ModeFixExt, ModeHealBitRot:
		return true
	}
	return false
}

// keepFile is the verified keep file of a batch. Its digest is computed at most once.
type keepFile struct {
	rec    db.FileRecord
	abs    string
	info   os.FileInfo
	digest string
}

type target struct {
	rec  db.FileRecord
	path string // requested path, for display when resolution failed
	err  error
}

// batch carries the per-Execute state.
type batch struct {
	e         *Engine
	ctx       context.Context
	req       ExecuteRequest
	roots     map[int64]string
	sources   []db.Source
	protected []string
	keep      *keepFile
	qdir      string // quarantineDir/<stamp>
}

// Execute runs one remediation batch. Request-level problems (unknown mode, no targets, missing
// keep file, missing quarantine directory or scrubber) return an error before anything is touched;
// per-item problems are reported in the results. A dry run checks every guard and precondition
// (reading, but never modifying, disk or database). If ctx is cancelled the partial report is
// returned with ctx.Err().
//
// Guards: protected paths are reference-only, so every mode that changes a target on disk
// (including fix_extension's rename) refuses them; keep-forever tags refuse the destructive modes.
// heal_bitrot only restores indexed bytes and is allowed under both.
func (e *Engine) Execute(ctx context.Context, req ExecuteRequest) (ExecuteReport, error) {
	report := ExecuteReport{Mode: req.Mode, DryRun: req.DryRun, Results: []ItemResult{}}
	if e == nil || e.store == nil {
		return report, errors.New("remediation engine has no store")
	}
	if !validMode(req.Mode) {
		return report, fmt.Errorf("%w: unsupported mode %q", ErrInvalidRequest, req.Mode)
	}
	if len(req.TargetFileIDs) == 0 && len(req.TargetPaths) == 0 && len(req.BitRotEventIDs) == 0 {
		return report, fmt.Errorf("%w: no targets", ErrInvalidRequest)
	}
	if len(req.BitRotEventIDs) > 0 && req.Mode != ModeHealBitRot {
		return report, fmt.Errorf("%w: bitrot_event_ids are only valid for %s", ErrInvalidRequest, ModeHealBitRot)
	}

	b := &batch{e: e, ctx: ctx, req: req, roots: map[int64]string{}}
	if req.Mode == ModeHealBitRot {
		if e.scrubber == nil {
			return report, fmt.Errorf("%w: no scrubber configured for %s", ErrInvalidRequest, ModeHealBitRot)
		}
		return b.executeHeal(&report)
	}
	if len(req.TargetFileIDs) == 0 && len(req.TargetPaths) == 0 {
		return report, fmt.Errorf("%w: no targets", ErrInvalidRequest)
	}

	pps, err := e.store.ListProtectedPaths(ctx)
	if err != nil {
		return report, fmt.Errorf("list protected paths: %w", err)
	}
	for _, p := range pps {
		b.protected = append(b.protected, p.PathPrefix)
	}

	if req.Mode == ModeQuarantine {
		if strings.TrimSpace(e.quarantineDir) == "" {
			return report, fmt.Errorf("%w: no quarantine directory configured", ErrInvalidRequest)
		}
		qroot, err := filepath.Abs(filepath.Clean(e.quarantineDir))
		if err != nil {
			return report, fmt.Errorf("resolve quarantine directory: %w", err)
		}
		b.qdir = filepath.Join(qroot, e.now().UTC().Format(quarantineStampFmt))
	}

	needsKeep := req.Mode == ModeHardlink || req.Mode == ModeSymlink
	if needsKeep && req.KeepFileID <= 0 {
		return report, fmt.Errorf("%w: keep_file_id is required for %s", ErrMissingKeepFile, req.Mode)
	}
	if req.KeepFileID > 0 && req.Mode != ModeFixExt {
		if b.keep, err = b.loadKeep(req.KeepFileID); err != nil {
			return report, err
		}
	}

	targets := b.resolveTargets()
	seen := map[int64]bool{}
	for _, t := range targets {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if t.err == nil && seen[t.rec.ID] {
			report.add(finish(ItemResult{FileID: t.rec.ID, Path: t.path},
				fmt.Errorf("%w: file %d is listed more than once", errNoop, t.rec.ID), req.DryRun))
			continue
		}
		if t.err == nil {
			seen[t.rec.ID] = true
		}
		report.add(b.process(t))
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	return report, nil
}

// finish sets Status/Error from err.
func finish(res ItemResult, err error, dryRun bool) ItemResult {
	switch {
	case err == nil:
		res.Status = StatusSucceeded
		if dryRun {
			res.Status = StatusPlanned
		}
		return res
	case errors.Is(err, ErrProtectedPath), errors.Is(err, ErrSameInode), errors.Is(err, errNoop),
		errors.Is(err, health.ErrAlreadyHealed):
		res.Status = StatusSkipped
	default:
		res.Status = StatusFailed
	}
	res.BytesReclaimed = 0
	res.Err = err
	res.Error = err.Error()
	return res
}

// persistCtx outlives cancellation: once disk has changed, the index must follow.
func (b *batch) persistCtx() context.Context {
	return context.WithoutCancel(b.ctx)
}

func (b *batch) root(sourceID int64) (string, error) {
	if r, ok := b.roots[sourceID]; ok {
		return r, nil
	}
	src, err := b.e.store.GetSource(b.ctx, sourceID)
	if err != nil {
		return "", fmt.Errorf("load source %d: %w", sourceID, err)
	}
	b.roots[sourceID] = src.RootPath
	return src.RootPath, nil
}

// locate resolves an indexed row to its safe on-disk path and requires a regular file there.
func (b *batch) locate(rec db.FileRecord) (string, os.FileInfo, error) {
	root, err := b.root(rec.SourceID)
	if err != nil {
		return "", nil, err
	}
	abs, err := resolveSafePath(root, rec.RelPath)
	if err != nil {
		return "", nil, err
	}
	info, err := lstatPinned(abs)
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%w: %q is not a regular file", ErrUnsafePath, rec.RelPath)
	}
	return abs, info, nil
}

func (b *batch) loadKeep(id int64) (*keepFile, error) {
	rec, err := b.e.store.GetFileByID(b.ctx, id)
	if err != nil {
		return nil, fmt.Errorf("%w: keep file %d: %w", ErrMissingKeepFile, id, err)
	}
	abs, info, err := b.locate(rec)
	if err != nil {
		return nil, fmt.Errorf("%w: keep file %d: %w", ErrMissingKeepFile, id, err)
	}
	return &keepFile{rec: rec, abs: abs, info: info}, nil
}

// keepDigest hashes the keep file once per batch, requiring it to stay unchanged while hashed.
func (b *batch) keepDigest() (string, error) {
	k := b.keep
	if k.digest != "" {
		if err := stillSame(k.abs, k.info); err != nil {
			return "", fmt.Errorf("%w: keep file changed during the batch: %w", ErrHashMismatch, err)
		}
		return k.digest, nil
	}
	digest, n, err := hashPath(b.ctx, k.abs)
	if err != nil {
		return "", fmt.Errorf("hash keep file: %w", err)
	}
	if err := stillSame(k.abs, k.info); err != nil || n != k.info.Size() {
		return "", fmt.Errorf("%w: keep file changed while hashing", ErrHashMismatch)
	}
	k.digest = digest
	return digest, nil
}

// resolveTargets loads TargetFileIDs then TargetPaths, preserving request order.
func (b *batch) resolveTargets() []target {
	out := make([]target, 0, len(b.req.TargetFileIDs)+len(b.req.TargetPaths))
	for _, id := range b.req.TargetFileIDs {
		rec, err := b.e.store.GetFileByID(b.ctx, id)
		if err != nil {
			rec = db.FileRecord{ID: id}
		}
		out = append(out, target{rec: rec, err: err})
	}
	for _, p := range b.req.TargetPaths {
		rec, err := b.lookupPath(p)
		out = append(out, target{rec: rec, path: p, err: err})
	}
	return out
}

// lookupPath maps an absolute path to the indexed row of the deepest source root containing it,
// comparing both the lexical and the symlink-resolved spellings.
func (b *batch) lookupPath(p string) (db.FileRecord, error) {
	if strings.TrimSpace(p) == "" || strings.ContainsRune(p, 0) || !isRooted(p) {
		return db.FileRecord{}, fmt.Errorf("%w: target path %q must be absolute", ErrUnsafePath, p)
	}
	if b.sources == nil {
		srcs, err := b.e.store.ListSources(b.ctx)
		if err != nil {
			return db.FileRecord{}, fmt.Errorf("list sources: %w", err)
		}
		b.sources = srcs
	}
	forms := canonicalForms(p)
	type match struct {
		sourceID int64
		rootLen  int
		rel      string
	}
	var matches []match
	for _, src := range b.sources {
		for _, root := range canonicalForms(src.RootPath) {
			found := false
			for _, f := range forms {
				if !within(root, f) {
					continue
				}
				rel, err := filepath.Rel(root, f)
				if err != nil || rel == "." {
					continue
				}
				matches = append(matches, match{src.ID, len(root), filepath.ToSlash(rel)})
				found = true
				break
			}
			if found {
				break
			}
		}
	}
	if len(matches) == 0 {
		return db.FileRecord{}, fmt.Errorf("%w: %q is not inside any source root", ErrUnsafePath, p)
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].rootLen > matches[j].rootLen })
	for _, m := range matches {
		rec, err := b.e.store.GetFileByRelPath(b.ctx, m.sourceID, m.rel)
		if err == nil {
			return rec, nil
		}
		if !errors.Is(err, db.ErrFileNotFound) {
			return db.FileRecord{}, err
		}
	}
	return db.FileRecord{}, fmt.Errorf("%q is not indexed: %w", p, db.ErrFileNotFound)
}

func (b *batch) isKeepForever(fileID int64) (bool, error) {
	tags, err := b.e.store.ListFileTags(b.ctx, fileID)
	if err != nil {
		return false, fmt.Errorf("list tags: %w", err)
	}
	return HasKeepForeverTag(tags), nil
}

// process runs the guards shared by every file mode, then the mode itself.
func (b *batch) process(t target) ItemResult {
	res := ItemResult{FileID: t.rec.ID, Path: t.path}
	if t.err != nil {
		return finish(res, t.err, b.req.DryRun)
	}
	rec := t.rec
	root, err := b.root(rec.SourceID)
	if err != nil {
		return finish(res, err, b.req.DryRun)
	}
	lexical, err := joinRel(root, rec.RelPath)
	if err != nil {
		return finish(res, err, b.req.DryRun)
	}
	res.Path = lexical

	// Guards first, so a protected file reports as protected even when it is missing on disk.
	if hit, prefix := IsProtected(lexical, b.protected); hit {
		return finish(res, fmt.Errorf("%w: under protected path %q", ErrProtectedPath, prefix), b.req.DryRun)
	}
	if b.req.Mode.IsDestructive() {
		kf, err := b.isKeepForever(rec.ID)
		if err != nil {
			return finish(res, err, b.req.DryRun)
		}
		if kf {
			return finish(res, fmt.Errorf("%w: file is tagged #%s", ErrProtectedPath, KeepForeverTag), b.req.DryRun)
		}
	}
	if b.keep != nil && rec.ID == b.keep.rec.ID {
		return finish(res, fmt.Errorf("%w: target is the keep file", errNoop), b.req.DryRun)
	}

	abs, info, err := b.locate(rec)
	if err != nil {
		return finish(res, err, b.req.DryRun)
	}
	res.Path = abs

	switch b.req.Mode {
	case ModeDelete:
		err = b.doDelete(&res, rec, abs, info)
	case ModeQuarantine:
		err = b.doQuarantine(&res, rec, abs, info)
	case ModeHardlink:
		err = b.doHardlink(&res, rec, abs, info)
	case ModeSymlink:
		err = b.doSymlink(&res, rec, abs, info)
	case ModeFixExt:
		err = b.doFixExt(&res, rec, abs, info)
	}
	return finish(res, err, b.req.DryRun)
}

// ---------------------------------------------------------------------------
// Shared verification
// ---------------------------------------------------------------------------

// lstatPinned is os.Lstat with the file identity captured immediately. On Windows os.Lstat defers
// reading the file ID until the first os.SameFile call, which would otherwise compare against
// whatever occupies the path at that later moment (e.g. after a replacement).
func lstatPinned(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	_ = os.SameFile(info, info)
	return info, nil
}

// matchesIndex reports whether an on-disk file still has the size and mtime recorded at scan time.
func matchesIndex(fi os.FileInfo, rec db.FileRecord) bool {
	return fi.Size() == rec.SizeBytes && fi.ModTime().UnixNano() == rec.MtimeNS
}

// stillSame verifies that path is still the same regular file, with the same size and mtime, as
// when info was captured.
func stillSame(path string, info os.FileInfo) error {
	cur, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTargetChanged, err)
	}
	if !cur.Mode().IsRegular() || !os.SameFile(cur, info) || cur.Size() != info.Size() ||
		!cur.ModTime().Equal(info.ModTime()) {
		return fmt.Errorf("%w: %s", ErrTargetChanged, path)
	}
	return nil
}

// verifyAgainstKeep requires the target to be a different inode from the keep file with an
// identical live BLAKE3 digest. The target must stay unchanged while hashed.
func (b *batch) verifyAgainstKeep(abs string, info os.FileInfo) error {
	k := b.keep
	if os.SameFile(k.info, info) {
		return fmt.Errorf("%w: %s", ErrSameInode, abs)
	}
	if info.Size() != k.info.Size() {
		return fmt.Errorf("%w: target is %d bytes, keep file is %d", ErrHashMismatch, info.Size(), k.info.Size())
	}
	keepDigest, err := b.keepDigest()
	if err != nil {
		return err
	}
	digest, n, err := hashPath(b.ctx, abs)
	if err != nil {
		return fmt.Errorf("hash target: %w", err)
	}
	if err := stillSame(abs, info); err != nil {
		return err
	}
	if n != info.Size() || !strings.EqualFold(digest, keepDigest) {
		return fmt.Errorf("%w: target %s, keep file %s", ErrHashMismatch, digest, keepDigest)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Delete / Quarantine
// ---------------------------------------------------------------------------

func (b *batch) doDelete(res *ItemResult, rec db.FileRecord, abs string, info os.FileInfo) error {
	if !matchesIndex(info, rec) {
		return fmt.Errorf("%w: size or mtime differ from the index", ErrTargetChanged)
	}
	if b.keep != nil {
		if err := b.verifyAgainstKeep(abs, info); err != nil {
			return err
		}
	}
	res.BytesReclaimed = info.Size()
	if b.req.DryRun {
		res.Message = "would delete"
		return nil
	}
	if err := stillSame(abs, info); err != nil {
		return err
	}
	if err := os.Remove(abs); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	if err := b.e.store.DeleteFileByID(b.persistCtx(), rec.ID); err != nil {
		return fmt.Errorf("file deleted from disk, but removing its index row failed (a rescan will reconcile): %w", err)
	}
	res.Message = "deleted"
	return nil
}

func (b *batch) doQuarantine(res *ItemResult, rec db.FileRecord, abs string, info os.FileInfo) error {
	if !matchesIndex(info, rec) {
		return fmt.Errorf("%w: size or mtime differ from the index", ErrTargetChanged)
	}
	if b.keep != nil {
		if err := b.verifyAgainstKeep(abs, info); err != nil {
			return err
		}
	}
	dest := filepath.Join(b.qdir, strconv.FormatInt(rec.SourceID, 10), filepath.FromSlash(rec.RelPath))
	if !within(b.qdir, dest) {
		return fmt.Errorf("%w: quarantine destination escapes %s", ErrUnsafePath, b.qdir)
	}
	res.Destination = dest
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%w: %s", ErrDestinationExists, dest)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat quarantine destination: %w", err)
	}
	res.BytesReclaimed = info.Size()
	if b.req.DryRun {
		res.Message = "would quarantine"
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("create quarantine directory: %w", err)
	}
	if err := stillSame(abs, info); err != nil {
		return err
	}
	copied, err := b.moveFile(abs, dest, info)
	if err != nil {
		return fmt.Errorf("quarantine: %w", err)
	}
	if err := b.e.store.DeleteFileByID(b.persistCtx(), rec.ID); err != nil {
		return fmt.Errorf("file moved to %s, but removing its index row failed (a rescan will reconcile): %w", dest, err)
	}
	res.Message = "quarantined"
	if copied {
		res.Message = "quarantined (copied across volumes, BLAKE3-verified, original removed)"
	}
	return nil
}

// isCrossDevice reports whether err is a "cannot move/link across filesystems" error.
func isCrossDevice(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == syscall.EXDEV || (runtime.GOOS == "windows" && errno == errorWindowsNotSame)
}

// renameNoReplace renames src to dst without ever overwriting dst. It hard-links dst to src (which
// fails atomically if dst exists) and removes src; on filesystems without hard links, or when src
// cannot be unlinked (e.g. read-only on Windows), it falls back to check-then-rename. A
// cross-device error is returned unchanged so callers can copy instead.
func (e *Engine) renameNoReplace(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%w: %s", ErrDestinationExists, dst)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	err := e.ops.link(src, dst)
	switch {
	case err == nil:
		if rmErr := os.Remove(src); rmErr == nil {
			return nil
		}
		if rmErr := os.Remove(dst); rmErr != nil {
			return fmt.Errorf("undo temporary link %s: %w", dst, rmErr)
		}
	case errors.Is(err, fs.ErrExist):
		return fmt.Errorf("%w: %s", ErrDestinationExists, dst)
	case isCrossDevice(err):
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%w: %s", ErrDestinationExists, dst)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return e.ops.rename(src, dst)
}

// moveFile moves src to dst (which must not exist). Across volumes it copies, verifies the copy's
// BLAKE3 against the bytes read, and only then removes src. copied reports the fallback.
func (b *batch) moveFile(src, dst string, info os.FileInfo) (copied bool, err error) {
	err = b.e.renameNoReplace(src, dst)
	if err == nil || !isCrossDevice(err) {
		return false, err
	}
	return true, copyVerifyRemove(b.ctx, src, dst, info)
}

func copyVerifyRemove(ctx context.Context, src, dst string, info os.FileInfo) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(opened, info) {
		return fmt.Errorf("%w: %s was replaced", ErrTargetChanged, src)
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s", ErrDestinationExists, dst)
		}
		return err
	}
	defer func() {
		if out != nil {
			_ = out.Close()
		}
		if err != nil {
			_ = os.Remove(dst) // never leave a partial or unverified copy behind
		}
	}()

	h := blake3.New(32, nil)
	n, err := io.CopyBuffer(io.MultiWriter(out, h), ctxReader{ctx: ctx, r: in}, make([]byte, hashBufferSize))
	if err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	if n != info.Size() {
		return fmt.Errorf("%w: copied %d of %d bytes", ErrTargetChanged, n, info.Size())
	}
	srcDigest := hex.EncodeToString(h.Sum(nil))
	if err = out.Sync(); err != nil {
		return fmt.Errorf("sync copy: %w", err)
	}
	err = out.Close()
	out = nil // closed before re-reading and renaming (required on Windows)
	if err != nil {
		return fmt.Errorf("close copy: %w", err)
	}

	dstDigest, dn, err := hashPath(ctx, dst)
	if err != nil {
		return fmt.Errorf("verify copy: %w", err)
	}
	if dn != n || !strings.EqualFold(dstDigest, srcDigest) {
		return fmt.Errorf("%w: copy hashes to %s, source to %s", ErrHashMismatch, dstDigest, srcDigest)
	}
	if err = stillSame(src, info); err != nil {
		return err
	}
	if err = os.Chtimes(dst, time.Time{}, info.ModTime()); err != nil {
		return fmt.Errorf("preserve mtime: %w", err)
	}
	if err = os.Chmod(dst, info.Mode().Perm()); err != nil {
		return fmt.Errorf("preserve mode: %w", err)
	}
	_ = in.Close() // Windows cannot delete a file with an open handle
	if err = os.Remove(src); err != nil {
		return fmt.Errorf("remove original after verified copy: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Hardlink / Symlink
// ---------------------------------------------------------------------------

// tempSibling creates a unique temp name beside target by calling create until it does not
// collide with an existing entry.
func tempSibling(target string, create func(tmp string) error) (string, error) {
	dir := filepath.Dir(target)
	for i := 0; i < 16; i++ {
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return "", err
		}
		tmp := filepath.Join(dir, linkTempPrefix+hex.EncodeToString(rnd[:]))
		err := create(tmp)
		if err == nil {
			return tmp, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("could not allocate a temporary name")
}

// replaceAtomically renames tmp over abs after re-checking that the target and the keep file are
// unchanged; tmp is removed if anything fails.
func (b *batch) replaceAtomically(tmp, abs string, info os.FileInfo) (err error) {
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if err = stillSame(b.keep.abs, b.keep.info); err != nil {
		return fmt.Errorf("%w: keep file changed: %w", ErrHashMismatch, err)
	}
	if err = stillSame(abs, info); err != nil {
		return err
	}
	if err = b.e.ops.rename(tmp, abs); err != nil {
		return fmt.Errorf("replace target: %w", err)
	}
	return nil
}

func (b *batch) doHardlink(res *ItemResult, rec db.FileRecord, abs string, info os.FileInfo) error {
	if err := b.verifyAgainstKeep(abs, info); err != nil {
		return err
	}
	res.Destination = b.keep.abs
	res.BytesReclaimed = info.Size()
	if b.req.DryRun {
		res.Message = "would replace with a hardlink to the keep file"
		return nil
	}
	tmp, err := tempSibling(abs, func(tmp string) error { return b.e.ops.link(b.keep.abs, tmp) })
	if err != nil {
		return fmt.Errorf("create temporary hardlink: %w", err)
	}
	if err := b.replaceAtomically(tmp, abs, info); err != nil {
		return err
	}
	if cur, err := os.Lstat(abs); err != nil || !os.SameFile(cur, b.keep.info) {
		return errors.New("target does not resolve to the keep file after linking")
	}
	// The row's inode changed while size and mtime may not; zero identity marks it unknown so the
	// next scan re-stats and re-hashes it.
	if err := b.e.store.ResetFileIdentity(b.persistCtx(), rec.ID); err != nil {
		return fmt.Errorf("target linked, but updating its index row failed (a rescan will reconcile): %w", err)
	}
	res.Message = "replaced with a hardlink to the keep file"
	return nil
}

// symlinkTarget points at the keep file: relative (between symlink-resolved directories) when it
// lives in the same source, so the link survives a remount of the whole source; absolute otherwise.
func (b *batch) symlinkTarget(rec db.FileRecord, abs string) (string, error) {
	realKeep, err := filepath.EvalSymlinks(b.keep.abs)
	if err != nil {
		return "", fmt.Errorf("resolve keep file: %w", err)
	}
	if rec.SourceID != b.keep.rec.SourceID {
		return realKeep, nil
	}
	realDir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", fmt.Errorf("resolve target directory: %w", err)
	}
	rel, err := filepath.Rel(realDir, realKeep)
	if err != nil {
		return realKeep, nil
	}
	return rel, nil
}

func (b *batch) doSymlink(res *ItemResult, rec db.FileRecord, abs string, info os.FileInfo) error {
	if err := b.verifyAgainstKeep(abs, info); err != nil {
		return err
	}
	linkTarget, err := b.symlinkTarget(rec, abs)
	if err != nil {
		return err
	}
	res.Destination = linkTarget
	res.BytesReclaimed = info.Size()
	if b.req.DryRun {
		res.Message = "would replace with a symlink to the keep file"
		return nil
	}
	tmp, err := tempSibling(abs, func(tmp string) error { return os.Symlink(linkTarget, tmp) })
	if err != nil {
		return fmt.Errorf("create temporary symlink: %w", err)
	}
	// Prove the link resolves to the keep file before it replaces anything.
	if st, err := os.Stat(tmp); err != nil || !os.SameFile(st, b.keep.info) {
		_ = os.Remove(tmp)
		return errors.New("temporary symlink does not resolve to the keep file")
	}
	if err := b.replaceAtomically(tmp, abs, info); err != nil {
		return err
	}
	lst, lerr := os.Lstat(abs)
	st, serr := os.Stat(abs)
	if lerr != nil || serr != nil || lst.Mode()&fs.ModeSymlink == 0 || !os.SameFile(st, b.keep.info) {
		return fmt.Errorf("target does not resolve to the keep file after linking")
	}
	// The scanner never indexes symlinks, so the row goes now rather than at the next rescan.
	if err := b.e.store.DeleteFileByID(b.persistCtx(), rec.ID); err != nil {
		return fmt.Errorf("target symlinked, but removing its index row failed (a rescan will reconcile): %w", err)
	}
	res.Message = "replaced with a symlink to the keep file"
	return nil
}

// ---------------------------------------------------------------------------
// Fix extension
// ---------------------------------------------------------------------------

func (b *batch) doFixExt(res *ItemResult, rec db.FileRecord, abs string, info os.FileInfo) error {
	name := path.Base(rec.RelPath)
	sniff, err := scanner.SniffFile(abs, name)
	if err != nil {
		return fmt.Errorf("sniff: %w", err)
	}
	canonical := strings.ToLower(strings.TrimSpace(sniff.CanonicalExt))
	if canonical == "" {
		return fmt.Errorf("%w: no confident canonical extension for %s content (%s)", errNoop, sniff.MIME, name)
	}
	oldExt := filepath.Ext(name)
	if strings.EqualFold(strings.TrimPrefix(oldExt, "."), canonical) {
		return fmt.Errorf("%w: extension already matches %s", errNoop, canonical)
	}
	base := strings.TrimSuffix(name, oldExt)
	if base == "" || base == "." {
		return fmt.Errorf("%w: cannot derive a new name from %q", errNoop, name)
	}
	newName := base + "." + canonical
	newRel := path.Join(path.Dir(rec.RelPath), newName)
	dest := filepath.Join(filepath.Dir(abs), newName)
	res.Destination = dest

	if hit, prefix := IsProtected(dest, b.protected); hit {
		return fmt.Errorf("%w: destination under protected path %q", ErrProtectedPath, prefix)
	}
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%w: %s", ErrDestinationExists, dest)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat destination: %w", err)
	}
	if b.req.DryRun {
		res.Message = fmt.Sprintf("would rename %s to %s (%s)", name, newName, sniff.MIME)
		return nil
	}

	if err := stillSame(abs, info); err != nil {
		return err
	}
	if err := b.e.renameNoReplace(abs, dest); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	if err := b.e.store.UpdateFilePathAfterRename(b.persistCtx(), rec.ID, newRel, newName, canonical); err != nil {
		if rbErr := b.e.renameNoReplace(dest, abs); rbErr != nil {
			return fmt.Errorf("index update failed (%v) and rolling back the rename failed: %w", err, rbErr)
		}
		return fmt.Errorf("index update failed, rename rolled back: %w", err)
	}
	res.Message = fmt.Sprintf("renamed %s to %s (%s)", name, newName, sniff.MIME)
	return nil
}

// ---------------------------------------------------------------------------
// Heal bit-rot
// ---------------------------------------------------------------------------

func (b *batch) executeHeal(report *ExecuteReport) (ExecuteReport, error) {
	type item struct {
		eventID int64
		res     ItemResult
		err     error
	}
	var items []item
	seen := map[int64]bool{}
	addEvent := func(id int64, res ItemResult) {
		if seen[id] {
			return
		}
		seen[id] = true
		res.EventID = id
		items = append(items, item{eventID: id, res: res})
	}
	for _, id := range b.req.BitRotEventIDs {
		addEvent(id, ItemResult{})
	}

	if len(b.req.TargetFileIDs) > 0 || len(b.req.TargetPaths) > 0 {
		open, err := b.e.store.ListBitRotEvents(b.ctx, db.BitRotStatusOpen)
		if err != nil {
			return *report, fmt.Errorf("list open bit-rot events: %w", err)
		}
		byFile := map[int64][]int64{}
		for _, ev := range open {
			byFile[ev.FileID] = append(byFile[ev.FileID], ev.ID)
		}
		for _, t := range b.resolveTargets() {
			res := ItemResult{FileID: t.rec.ID, Path: t.path}
			if t.err != nil {
				items = append(items, item{res: res, err: t.err})
				continue
			}
			ids := byFile[t.rec.ID]
			if len(ids) == 0 {
				items = append(items, item{res: res, err: fmt.Errorf("%w: file %d has no open bit-rot events", errNoop, t.rec.ID)})
				continue
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			for _, id := range ids {
				addEvent(id, res)
			}
		}
	}

	for _, it := range items {
		if err := b.ctx.Err(); err != nil {
			return *report, err
		}
		if it.err != nil {
			report.add(finish(it.res, it.err, b.req.DryRun))
			continue
		}
		report.add(b.healOne(it.eventID, it.res))
	}
	if err := b.ctx.Err(); err != nil {
		return *report, err
	}
	return *report, nil
}

// healOne heals one event. Healing restores indexed bytes rather than removing anything, so it is
// allowed under protected paths and on keep-forever files.
func (b *batch) healOne(eventID int64, res ItemResult) ItemResult {
	ev, err := b.e.store.GetBitRotEvent(b.ctx, eventID)
	if err != nil {
		return finish(res, err, b.req.DryRun)
	}
	res.FileID = ev.FileID
	if ev.Status == db.BitRotStatusHealed {
		return finish(res, health.ErrAlreadyHealed, b.req.DryRun)
	}
	rec, err := b.e.store.GetFileByID(b.ctx, ev.FileID)
	if err != nil {
		return finish(res, fmt.Errorf("load target file %d: %w", ev.FileID, err), b.req.DryRun)
	}
	abs, _, err := b.locate(rec)
	if err != nil {
		return finish(res, err, b.req.DryRun)
	}
	res.Path = abs
	if b.req.DryRun {
		res.Message = "would heal from a verified duplicate"
		return finish(res, nil, true)
	}

	hr, err := b.e.scrubber.HealEvent(b.ctx, eventID)
	if err != nil {
		return finish(res, err, false)
	}
	if hr.HealedFromFileID > 0 {
		res.Message = fmt.Sprintf("restored %d bytes from file %d", hr.RestoredBytes, hr.HealedFromFileID)
	} else {
		res.Message = "target re-verified healthy; nothing copied"
	}
	return finish(res, nil, false)
}

// ---------------------------------------------------------------------------
// Auto-selection with resolved paths
// ---------------------------------------------------------------------------

// AutoSelect loads fileIDs, resolves their absolute paths, the protected paths and keep-forever
// tags from the store, and applies SelectKeep's rules with rooted prefixes matched precisely.
func (e *Engine) AutoSelect(ctx context.Context, fileIDs []int64, rule string, priorityPrefixes []string) (db.FileRecord, []db.FileRecord, error) {
	pps, err := e.store.ListProtectedPaths(ctx)
	if err != nil {
		return db.FileRecord{}, nil, fmt.Errorf("list protected paths: %w", err)
	}
	protected := make([]string, 0, len(pps))
	for _, p := range pps {
		protected = append(protected, p.PathPrefix)
	}

	b := &batch{e: e, ctx: ctx, roots: map[int64]string{}}
	items := make([]selItem, 0, len(fileIDs))
	keepForever := map[int64]bool{}
	for _, id := range fileIDs {
		rec, err := e.store.GetFileByID(ctx, id)
		if err != nil {
			return db.FileRecord{}, nil, fmt.Errorf("load file %d: %w", id, err)
		}
		it := selItem{rec: rec}
		if root, err := b.root(rec.SourceID); err == nil {
			if abs, err := joinRel(root, rec.RelPath); err == nil {
				it.abs = abs
			}
		}
		if it.abs == "" {
			// Unresolvable paths can never be proven unprotected.
			keepForever[rec.ID] = true
		}
		kf, err := b.isKeepForever(rec.ID)
		if err != nil {
			return db.FileRecord{}, nil, err
		}
		if kf {
			keepForever[rec.ID] = true
		}
		items = append(items, it)
	}
	return selectKeep(items, rule, priorityPrefixes, protected, keepForever)
}

// ---------------------------------------------------------------------------
// Hashing
// ---------------------------------------------------------------------------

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

// hashPath returns the hex BLAKE3-256 digest of the file at path and the bytes read.
func hashPath(ctx context.Context, path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := blake3.New(32, nil)
	n, err := io.CopyBuffer(h, ctxReader{ctx: ctx, r: f}, make([]byte, hashBufferSize))
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
