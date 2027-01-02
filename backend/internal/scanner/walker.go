package scanner

import (
	"context"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jerrytunin/taog/internal/db"
	"lukechampine.com/blake3"
)

const (
	fallbackConcurrency = 2
	defaultBatchSize    = 100
	progressInterval    = 200 * time.Millisecond
	batchFlushInterval  = time.Second
	batchFlushTimeout   = 5 * time.Minute
	maxErrorSamples     = 10
)

var _ Scanner = (*Engine)(nil)

// Option customizes an Engine.
type Option func(*Engine)

// WithExtractor installs a text extractor.
func WithExtractor(x Extractor) Option { return func(e *Engine) { e.extractor = x } }

// WithPreviewer installs a thumbnail/preview generator.
func WithPreviewer(p Previewer) Option { return func(e *Engine) { e.previewer = p } }

// WithThumbDir sets the default thumbnail cache directory.
func WithThumbDir(dir string) Option { return func(e *Engine) { e.thumbDir = dir } }

// WithDefaultConcurrency sets the per-mount I/O concurrency used when neither the
// scan options nor the source specify one.
func WithDefaultConcurrency(n int) Option { return func(e *Engine) { e.defaultConcurrency = n } }

// WithBatchSize sets how many records the writer accumulates per transaction.
func WithBatchSize(n int) Option { return func(e *Engine) { e.batchSize = n } }

// WithExcludePatterns sets the default directory exclude patterns for scans.
func WithExcludePatterns(patterns []string) Option {
	return func(e *Engine) {
		e.defaultExcludes = append([]string(nil), patterns...)
	}
}

// WithStatFileID overrides the (device_id, inode) lookup function used during scans (primarily for tests).
func WithStatFileID(fn func(string, fs.FileInfo) (int64, int64)) Option {
	return func(e *Engine) {
		if fn != nil {
			e.statID = fn
		}
	}
}

// Engine is the incremental filesystem scanner.
type Engine struct {
	store              *db.Store
	extractor          Extractor
	previewer          Previewer
	thumbDir           string
	defaultConcurrency int
	batchSize          int
	defaultExcludes    []string
	statID             func(string, fs.FileInfo) (int64, int64)

	mounts sync.Map // cleaned root path -> *mountLimiter
}

// NewEngine builds a scanner backed by store.
func NewEngine(store *db.Store, opts ...Option) *Engine {
	e := &Engine{store: store, batchSize: defaultBatchSize, statID: statFileID}
	for _, o := range opts {
		if o != nil {
			o(e)
		}
	}
	if e.statID == nil {
		e.statID = statFileID
	}
	if e.batchSize < 1 {
		e.batchSize = defaultBatchSize
	}
	return e
}

func (e *Engine) fileID(path string, info fs.FileInfo) (int64, int64) {
	if e.statID != nil {
		return e.statID(path, info)
	}
	return statFileID(path, info)
}

// establishedMountDevice detects when a CIFS/SMB mount's kernel st_dev changed across a remount or
// reboot (including sources with mixed historical device IDs from interrupted post-reboot scans)
// and returns the dominant non-zero device ID so unchanged files keep their hashes.
func establishedMountDevice(known map[string]db.FileFingerprint, rootDev int64) int64 {
	if rootDev == 0 || len(known) == 0 {
		return rootDev
	}
	counts := make(map[int64]int)
	for _, fp := range known {
		if fp.DeviceID != 0 {
			counts[fp.DeviceID]++
		}
	}
	if len(counts) == 0 {
		return rootDev
	}
	var bestDev int64
	bestCount := -1
	for dev, n := range counts {
		if n > bestCount || (n == bestCount && (dev == rootDev || (bestDev != rootDev && dev < bestDev))) {
			bestDev = dev
			bestCount = n
		}
	}
	return bestDev
}

func normalizeDeviceID(dev, rootDev, canonicalRootDev int64) int64 {
	if dev != 0 && dev == rootDev && canonicalRootDev != 0 {
		return canonicalRootDev
	}
	return dev
}

// NewDefaultEngine builds an Engine wired with the production content extractor
// (text, archives, subtitles, PDF/OCR via external tools when present) and the
// WebP/filmstrip previewer, writing thumbnails under thumbDir.
func NewDefaultEngine(store *db.Store, thumbDir string, defaultConcurrency int) *Engine {
	return NewEngine(store,
		WithExtractor(NewContentExtractor(nil)),
		WithPreviewer(NewMediaPreviewer(nil)),
		WithThumbDir(thumbDir),
		WithDefaultConcurrency(defaultConcurrency),
		WithExcludePatterns(DefaultExcludeDirs),
	)
}

func (e *Engine) excludePatterns(opts ScanOptions) []string {
	if len(opts.ExcludePatterns) > 0 {
		return opts.ExcludePatterns
	}
	return e.defaultExcludes
}

// mountLimiter bounds concurrent file I/O against one mount root across all scans.
type mountLimiter struct {
	mu    sync.Mutex
	inUse int
	wake  chan struct{}
}

func (m *mountLimiter) acquire(ctx context.Context, limit int) error {
	for {
		m.mu.Lock()
		if m.inUse < limit {
			m.inUse++
			m.mu.Unlock()
			return nil
		}
		w := m.wake
		m.mu.Unlock()
		select {
		case <-w:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (m *mountLimiter) release() {
	m.mu.Lock()
	m.inUse--
	close(m.wake)
	m.wake = make(chan struct{})
	m.mu.Unlock()
}

func (e *Engine) limiterFor(root string) *mountLimiter {
	if v, ok := e.mounts.Load(root); ok {
		return v.(*mountLimiter)
	}
	v, _ := e.mounts.LoadOrStore(root, &mountLimiter{wake: make(chan struct{})})
	return v.(*mountLimiter)
}

func (e *Engine) concurrency(opts ScanOptions, src db.Source) int {
	switch {
	case opts.IOConcurrency > 0:
		return opts.IOConcurrency
	case src.IOConcurrency > 0:
		return src.IOConcurrency
	case e.defaultConcurrency > 0:
		return e.defaultConcurrency
	}
	return fallbackConcurrency
}

type fileJob struct {
	absPath string
	relPath string
	info    fs.FileInfo
}

type counters struct {
	visited, bytes, indexed, skipped, deleted, errs atomic.Int64
	errMu                                           sync.Mutex
	errSamples                                      []string
}

func (c *counters) recordError(path string, err error) {
	c.errs.Add(1)
	c.errMu.Lock()
	defer c.errMu.Unlock()
	if len(c.errSamples) < maxErrorSamples {
		c.errSamples = append(c.errSamples, fmt.Sprintf("%s: %v", path, err))
	}
}

func (c *counters) errorSamples() []string {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return append([]string(nil), c.errSamples...)
}

type progressEmitter struct {
	mu       sync.Mutex
	cb       func(ScanProgress)
	sourceID int64
	c        *counters
	current  string
	last     time.Time
}

func (p *progressEmitter) emit(current string, force bool) {
	if p.cb == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if current != "" {
		p.current = current
	}
	now := time.Now()
	if !force && now.Sub(p.last) < progressInterval {
		return
	}
	p.last = now
	p.cb(ScanProgress{
		SourceID:     p.sourceID,
		FilesVisited: p.c.visited.Load(),
		BytesVisited: p.c.bytes.Load(),
		CurrentPath:  p.current,
		FilesIndexed: p.c.indexed.Load(),
		FilesSkipped: p.c.skipped.Load(),
		FilesDeleted: p.c.deleted.Load(),
		Errors:       p.c.errs.Load(),
	})
}

// Scan performs one incremental pass over the source's root.
func (e *Engine) Scan(ctx context.Context, opts ScanOptions, onProgress func(ScanProgress)) error {
	src, err := e.store.GetSource(ctx, opts.SourceID)
	if err != nil {
		return err
	}
	root := filepath.Clean(src.RootPath)
	walkRoot := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		walkRoot = resolved
	}
	st, err := os.Stat(walkRoot)
	if err != nil {
		return fmt.Errorf("stat source root: %w", err)
	}
	if !st.IsDir() {
		return fmt.Errorf("source root %q is not a directory", src.RootPath)
	}

	known, err := e.store.ListFileFingerprints(ctx, src.ID)
	if err != nil {
		return err
	}
	rootDev, _ := e.fileID(walkRoot, st)
	canonicalRootDev := establishedMountDevice(known, rootDev)

	limit := e.concurrency(opts, src)
	limiter := e.limiterFor(root)

	var cnt counters
	prog := &progressEmitter{cb: onProgress, sourceID: src.ID, c: &cnt}

	pctx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan fileJob, limit*2)
	results := make(chan db.FileRecord, limit*2)

	// Single batch-writer goroutine.
	var writerErr error
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		writerErr = e.writeBatches(pctx, results, &cnt, prog, cancel)
	}()

	// Bounded worker pool.
	var wg sync.WaitGroup
	for i := 0; i < limit; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if pctx.Err() != nil {
					continue // drain
				}
				rec, ok := e.processFile(pctx, src, opts, limiter, limit, rootDev, canonicalRootDev, job, &cnt)
				if !ok {
					continue
				}
				select {
				case results <- rec:
				case <-pctx.Done():
				}
			}
		}()
	}

	seen := make(map[string]struct{}, len(known))
	var failedDirs []string
	excludes := e.excludePatterns(opts)

	walkErr := filepath.WalkDir(walkRoot, func(path string, d fs.DirEntry, werr error) error {
		if pctx.Err() != nil {
			return pctx.Err()
		}
		rel, rerr := filepath.Rel(walkRoot, path)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		relPath := filepath.ToSlash(rel)
		if werr != nil {
			if path == walkRoot {
				return werr
			}
			// Unreadable entry: count it, and protect anything indexed beneath it from pruning.
			cnt.recordError(relPath, werr)
			failedDirs = append(failedDirs, relPath)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != walkRoot && shouldExcludeDir(d.Name(), relPath, excludes) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		if shouldExcludeFile(d.Name()) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			cnt.recordError(relPath, ierr)
			failedDirs = append(failedDirs, relPath)
			return nil
		}

		seen[relPath] = struct{}{}
		cnt.visited.Add(1)
		cnt.bytes.Add(info.Size())

		if fp, ok := known[relPath]; ok && fp.SizeBytes == info.Size() && fp.MtimeNS == info.ModTime().UnixNano() {
			rawDev, ino := e.fileID(path, info)
			dev := normalizeDeviceID(rawDev, rootDev, canonicalRootDev)
			sameIdentity := (fp.DeviceID == dev && fp.Inode == ino) ||
				(rawDev != 0 && rawDev == rootDev && ino != 0 && fp.Inode == ino)
			if sameIdentity {
				cnt.skipped.Add(1)
				prog.emit(relPath, false)
				return nil
			}
		}

		prog.emit(relPath, false)
		select {
		case jobs <- fileJob{absPath: path, relPath: relPath, info: info}:
		case <-pctx.Done():
			return pctx.Err()
		}
		return nil
	})

	close(jobs)
	wg.Wait()
	close(results)
	<-writerDone

	if writerErr != nil {
		return writerErr
	}
	if err := ctx.Err(); err != nil {
		prog.emit("", true)
		return err
	}
	if walkErr != nil {
		return walkErr
	}

	// Protect index entries beneath directories/files we failed to read.
	protectFailedSubtrees(failedDirs, known, seen)
	deleted, err := e.store.DeleteMissingFiles(ctx, src.ID, seen)
	if err != nil {
		return err
	}
	cnt.deleted.Store(deleted)
	if err := e.store.UpdateSourceLastScan(ctx, src.ID, time.Now()); err != nil {
		return err
	}
	if n := cnt.errs.Load(); n > 0 {
		slog.Warn("scan completed with file errors", "source_id", src.ID, "errors", n, "samples", cnt.errorSamples())
	}
	prog.emit("", true)
	return nil
}

func protectFailedSubtrees(failedDirs []string, known map[string]db.FileFingerprint, seen map[string]struct{}) {
	if len(failedDirs) == 0 {
		return
	}
	badSet := make(map[string]struct{}, len(failedDirs))
	for _, bad := range failedDirs {
		badSet[bad] = struct{}{}
	}
	for rel := range known {
		if _, ok := seen[rel]; ok {
			continue
		}
		if _, ok := badSet[rel]; ok {
			seen[rel] = struct{}{}
			continue
		}
		for i := strings.IndexByte(rel, '/'); i >= 0; {
			if _, ok := badSet[rel[:i]]; ok {
				seen[rel] = struct{}{}
				break
			}
			next := strings.IndexByte(rel[i+1:], '/')
			if next < 0 {
				break
			}
			i += 1 + next
		}
	}
}

// writeBatches is the sole DB writer: it flushes every batchSize records (and
// periodically) in one transaction each.
func (e *Engine) writeBatches(ctx context.Context, in <-chan db.FileRecord, cnt *counters, prog *progressEmitter, cancel context.CancelFunc) error {
	batch := make([]db.FileRecord, 0, e.batchSize)
	var firstErr error

	flush := func() {
		if len(batch) == 0 {
			return
		}
		if firstErr == nil {
			// Use a non-cancelable ctx so records already processed survive a cancelled scan.
			fctx, fcancel := context.WithTimeout(context.WithoutCancel(ctx), batchFlushTimeout)
			if err := e.store.UpsertFilesBatch(fctx, batch); err != nil {
				slog.Error("scanner batch upsert failed", "source_id", prog.sourceID, "batch_size", len(batch), "err", err)
				firstErr = err
				cancel()
			} else {
				cnt.indexed.Add(int64(len(batch)))
				prog.emit("", false)
			}
			fcancel()
		}
		batch = batch[:0]
	}

	ticker := time.NewTicker(batchFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case rec, ok := <-in:
			if !ok {
				flush()
				return firstErr
			}
			batch = append(batch, rec)
			if len(batch) >= e.batchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (e *Engine) processFile(ctx context.Context, src db.Source, opts ScanOptions, limiter *mountLimiter, limit int, rootDev, canonicalRootDev int64, job fileJob, cnt *counters) (db.FileRecord, bool) {
	if err := limiter.acquire(ctx, limit); err != nil {
		return db.FileRecord{}, false
	}
	defer limiter.release()
	if ctx.Err() != nil {
		return db.FileRecord{}, false
	}

	name := job.info.Name()
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	dev, ino := e.fileID(job.absPath, job.info)
	dev = normalizeDeviceID(dev, rootDev, canonicalRootDev)

	sniff, err := SniffFile(job.absPath, name)
	if err != nil {
		cnt.recordError(job.relPath, err)
		return db.FileRecord{}, false
	}

	rec := db.FileRecord{
		SourceID:    src.ID,
		RelPath:     job.relPath,
		Filename:    name,
		Ext:         ext,
		SizeBytes:   job.info.Size(),
		MtimeNS:     job.info.ModTime().UnixNano(),
		DeviceID:    dev,
		Inode:       ino,
		MagicMime:   sniff.MIME,
		ExtMismatch: sniff.ExtMismatch,
		IsCorrupt:   sniff.IsCorrupt,
		UpdatedAt:   time.Now().UTC().Format("2006-01-02T15:04:05Z"),
	}

	content := !opts.SkipContent && rec.SizeBytes > 0
	if content && e.extractor != nil && (opts.MaxExtractSize <= 0 || rec.SizeBytes <= opts.MaxExtractSize) {
		res, xerr := e.extractor.Extract(ctx, job.absPath, sniff.MIME, ext, ExtractOptions{
			EnableOCR:    opts.ExtractOCR,
			MaxTextBytes: opts.MaxTextBytes,
			MaxFileSize:  opts.MaxExtractSize,
		})
		if xerr != nil {
			if ctx.Err() != nil {
				return db.FileRecord{}, false
			}
			cnt.recordError(job.relPath, xerr)
		} else {
			rec.ExtractedText = res.Text
			rec.IsCorrupt = rec.IsCorrupt || res.IsCorrupt
		}
	}

	thumbDir := opts.ThumbDir
	if thumbDir == "" {
		thumbDir = e.thumbDir
	}
	if content && opts.Thumbnails && e.previewer != nil && thumbDir != "" {
		rel, corrupt, perr := e.previewer.Generate(ctx, job.absPath, sniff.MIME, ext, thumbDir,
			thumbCacheKey(src.ID, job.relPath, rec.SizeBytes, rec.MtimeNS))
		if perr != nil {
			if ctx.Err() != nil {
				return db.FileRecord{}, false
			}
			cnt.recordError(job.relPath, perr)
		} else {
			rec.ThumbPath = rel
			rec.IsCorrupt = rec.IsCorrupt || corrupt
		}
	}
	return rec, true
}

// thumbCacheKey is the first 32 hex chars of BLAKE3("sourceID:relPath:size:mtimeNS").
func thumbCacheKey(sourceID int64, relPath string, size, mtimeNS int64) string {
	sum := blake3.Sum256([]byte(strconv.FormatInt(sourceID, 10) + ":" + relPath + ":" +
		strconv.FormatInt(size, 10) + ":" + strconv.FormatInt(mtimeNS, 10)))
	return hex.EncodeToString(sum[:])[:32]
}
