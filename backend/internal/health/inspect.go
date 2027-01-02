package health

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	_ "image/gif" // register GIF for image.Decode

	"github.com/bodgit/sevenzip"
	_ "golang.org/x/image/webp" // register WebP for image.Decode

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/scanner"
)

const (
	// maxImagePixels bounds full image decodes (decompression-bomb guard). Larger images get a
	// header-only check and are never flagged corrupt for their size alone.
	maxImagePixels = 100_000_000
	// maxArchiveVerifyBytes caps decompressed bytes read while verifying one archive.
	maxArchiveVerifyBytes = 1 << 30
	maxArchiveEntries     = 100_000
	pdfHeaderWindow       = 1024
	pdfTrailerWindow      = 2048
	inspectBatchSize      = 500
	ffprobeTool           = "ffprobe"
)

var errBudgetExhausted = errors.New("verification budget exhausted")

// Inspector runs magic-byte sniffing plus pure-Go structural checks (and ffprobe for media when
// installed) to find broken files and mismatched extensions.
type Inspector struct {
	store       *db.Store
	runner      scanner.CmdRunner
	concurrency int
}

// NewInspector builds an inspector; runner defaults to the OS runner and concurrency to 2.
func NewInspector(store *db.Store, runner scanner.CmdRunner, concurrency int) *Inspector {
	if runner == nil {
		runner = &scanner.OSCmdRunner{}
	}
	if concurrency <= 0 {
		concurrency = defaultConcurrency
	}
	return &Inspector{store: store, runner: runner, concurrency: concurrency}
}

type structKind int

const (
	kindNone structKind = iota
	kindImage
	kindZip
	kindTar
	kindTarGz
	kindGzip
	kind7z
	kindPDF
	kindMedia
)

var extKinds = map[string]structKind{
	"jpg": kindImage, "jpeg": kindImage, "jpe": kindImage, "jfif": kindImage, "png": kindImage,
	"gif": kindImage, "webp": kindImage,
	"zip": kindZip, "docx": kindZip, "xlsx": kindZip, "pptx": kindZip, "odt": kindZip, "ods": kindZip,
	"odp": kindZip, "epub": kindZip, "jar": kindZip, "apk": kindZip, "cbz": kindZip,
	"tar": kindTar, "tgz": kindTarGz, "gz": kindGzip, "7z": kind7z, "pdf": kindPDF,
	"mp4": kindMedia, "m4v": kindMedia, "mov": kindMedia, "mkv": kindMedia, "webm": kindMedia,
	"avi": kindMedia, "wmv": kindMedia, "flv": kindMedia, "mpg": kindMedia, "mpeg": kindMedia,
	"m2ts": kindMedia, "3gp": kindMedia, "mp3": kindMedia, "flac": kindMedia, "wav": kindMedia,
	"ogg": kindMedia, "oga": kindMedia, "opus": kindMedia, "m4a": kindMedia, "aac": kindMedia,
	"wma": kindMedia,
}

func isTarGzName(lowerName string) bool {
	return strings.HasSuffix(lowerName, ".tar.gz") || strings.HasSuffix(lowerName, ".tgz")
}

// isGenericMIME reports whether a sniffed type is a fallback guess rather than a binary signature.
func isGenericMIME(m string) bool {
	return m == "" || m == "application/octet-stream" || m == "inode/x-empty" || strings.HasPrefix(m, "text/")
}

func kindForMIME(mime, lowerName string) structKind {
	switch mime {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return kindImage
	case "application/zip":
		return kindZip
	case "application/x-tar":
		return kindTar
	case "application/gzip":
		if isTarGzName(lowerName) {
			return kindTarGz
		}
		return kindGzip
	case "application/x-7z-compressed":
		return kind7z
	case "application/pdf":
		return kindPDF
	}
	if strings.HasPrefix(mime, "video/") || strings.HasPrefix(mime, "audio/") {
		return kindMedia
	}
	return kindNone
}

// resolveKind picks the structural check. A confident magic signature always wins (a file whose
// header proves it is HEIC is never checked as the JPEG its name claims). Only when the header is
// unrecognizable does the stored MIME (the header may have been damaged since the scan) and then
// the extension decide, so a .zip or .jpg full of garbage is checked as what it claims to be.
func resolveKind(detected, hint, filename string) structKind {
	name := strings.ToLower(filename)
	if !isGenericMIME(detected) {
		return kindForMIME(detected, name)
	}
	if !isGenericMIME(hint) {
		if k := kindForMIME(hint, name); k != kindNone {
			return k
		}
	}
	if isTarGzName(name) {
		return kindTarGz
	}
	return extKinds[strings.TrimPrefix(filepath.Ext(name), ".")]
}

type inspection struct {
	sniffed     bool
	corrupt     bool
	extMismatch bool
	mime        string
	detail      string
}

// InspectFile sniffs absPath and runs the structural check matching its content type. magicMIME is
// the MIME recorded at scan time, used as a hint when the header is no longer recognizable.
// Inconclusive checks (missing tool, unsupported codec, encryption, I/O errors) never report
// corruption; detail explains the verdict.
func (in *Inspector) InspectFile(ctx context.Context, absPath, filename, magicMIME string) (isCorrupt bool, extMismatch bool, detectedMIME string, detail string) {
	r := in.inspect(ctx, absPath, filename, magicMIME)
	return r.corrupt, r.extMismatch, r.mime, r.detail
}

func (in *Inspector) inspect(ctx context.Context, absPath, filename, magicMIME string) inspection {
	if filename == "" {
		filename = filepath.Base(absPath)
	}
	if err := ctx.Err(); err != nil {
		return inspection{mime: magicMIME, detail: "inspection canceled: " + err.Error()}
	}
	sr, err := scanner.SniffFile(absPath, filename)
	if err != nil {
		return inspection{mime: magicMIME, detail: "sniff failed: " + err.Error()}
	}
	out := inspection{sniffed: true, mime: sr.MIME, extMismatch: sr.ExtMismatch}
	out.corrupt, out.detail = in.checkStructure(ctx, absPath, resolveKind(sr.MIME, magicMIME, filename))
	if sr.ExtMismatch {
		out.detail += fmt.Sprintf("; extension mismatch: content is %s", sr.MIME)
		if sr.CanonicalExt != "" {
			out.detail += " (expected ." + sr.CanonicalExt + ")"
		}
	}
	return out
}

func (in *Inspector) checkStructure(ctx context.Context, path string, kind structKind) (bool, string) {
	switch kind {
	case kindImage:
		return checkImage(path)
	case kindZip:
		return checkZip(ctx, path)
	case kindTar:
		return checkTar(ctx, path, false)
	case kindTarGz:
		return checkTar(ctx, path, true)
	case kindGzip:
		return checkGzip(ctx, path)
	case kind7z:
		return check7z(ctx, path)
	case kindPDF:
		return checkPDF(path)
	case kindMedia:
		return in.checkMedia(ctx, path)
	}
	return false, "no structural check for this type"
}

// isAccessErr reports OS-level open/read failures, which say nothing about the file's structure.
func isAccessErr(err error) bool {
	var pe *fs.PathError
	return errors.As(err, &pe) || errors.Is(err, errBudgetExhausted)
}

func inconclusive(prefix string, err error) (bool, string) {
	return false, fmt.Sprintf("%s: inconclusive: %v", prefix, err)
}

// ---------------------------------------------------------------------------
// Images
// ---------------------------------------------------------------------------

func isUnsupportedImageErr(err error) bool {
	var ju jpeg.UnsupportedError
	var pu png.UnsupportedError
	return errors.As(err, &ju) || errors.As(err, &pu) || strings.Contains(strings.ToLower(err.Error()), "unsupported")
}

func checkImage(path string) (bool, string) {
	f, err := os.Open(path)
	if err != nil {
		return inconclusive("image", err)
	}
	defer f.Close()

	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		if isAccessErr(err) || isUnsupportedImageErr(err) {
			return inconclusive("image header", err)
		}
		return true, "image header: " + err.Error()
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return true, fmt.Sprintf("%s: empty dimensions %dx%d", format, cfg.Width, cfg.Height)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return false, fmt.Sprintf("%s: header valid, %dx%d exceeds the %d-pixel decode budget; full decode skipped",
			format, cfg.Width, cfg.Height, maxImagePixels)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return inconclusive(format, err)
	}
	if _, _, err := image.Decode(f); err != nil {
		if isAccessErr(err) || isUnsupportedImageErr(err) {
			return inconclusive(format+" decode", err)
		}
		return true, format + " decode: " + err.Error()
	}
	return false, fmt.Sprintf("%s: %dx%d decoded", format, cfg.Width, cfg.Height)
}

// ---------------------------------------------------------------------------
// Archives
// ---------------------------------------------------------------------------

// budgetReader fails with errBudgetExhausted after n bytes so archive bombs stay bounded.
type budgetReader struct {
	r io.Reader
	n int64
}

func (b *budgetReader) Read(p []byte) (int, error) {
	if b.n <= 0 {
		return 0, errBudgetExhausted
	}
	if int64(len(p)) > b.n {
		p = p[:b.n]
	}
	n, err := b.r.Read(p)
	b.n -= int64(n)
	return n, err
}

// drainEntry reads one archive member to EOF (triggering its CRC check) within the remaining
// budget. exhausted reports that the budget ran out before EOF.
func drainEntry(ctx context.Context, r io.Reader, remaining *int64) (exhausted bool, err error) {
	n, err := io.Copy(io.Discard, ctxReader{ctx: ctx, r: io.LimitReader(r, *remaining+1)})
	*remaining -= n
	if err != nil {
		return false, err
	}
	return *remaining < 0, nil
}

// archiveReadVerdict classifies an error from reading archive data.
func archiveReadVerdict(ctx context.Context, prefix string, err error) (bool, string) {
	if ctx.Err() != nil {
		return false, prefix + ": inspection canceled"
	}
	if isAccessErr(err) {
		return inconclusive(prefix, err)
	}
	return true, prefix + ": " + err.Error()
}

// Archive parsers read directory metadata before returning their entry lists.
type archiveInput struct {
	io.ReaderAt
	remaining int64
}

func (a *archiveInput) ReadAt(p []byte, off int64) (int, error) {
	if int64(len(p)) > a.remaining {
		return 0, errBudgetExhausted
	}
	n, err := a.ReaderAt.ReadAt(p, off)
	a.remaining -= int64(n)
	return n, err
}

func openArchive[T any](path string, parse func(io.ReaderAt, int64) (*T, error)) (*T, *os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	input := &archiveInput{ReaderAt: f, remaining: 8 << 20}
	r, err := parse(input, st.Size())
	if err != nil && !(r != nil && errors.Is(err, zip.ErrInsecurePath)) {
		f.Close()
		return nil, nil, err
	}
	input.remaining = maxArchiveVerifyBytes
	return r, f, nil
}

func checkZip(ctx context.Context, path string) (bool, string) {
	zr, file, err := openArchive(path, zip.NewReader)
	if err != nil {
		if isAccessErr(err) {
			return inconclusive("zip", err)
		}
		return true, "zip: " + err.Error()
	}
	defer file.Close()

	remaining := int64(maxArchiveVerifyBytes)
	skipped := 0
	for i, f := range zr.File {
		if ctx.Err() != nil {
			return false, "zip: inspection canceled"
		}
		if i >= maxArchiveEntries {
			return false, fmt.Sprintf("zip: first %d entries verified (entry cap reached)", i)
		}
		if f.Flags&0x1 != 0 { // encrypted: CRC cannot be checked without the password
			skipped++
			continue
		}
		rc, err := f.Open()
		if err != nil {
			if errors.Is(err, zip.ErrAlgorithm) {
				skipped++
				continue
			}
			return archiveReadVerdict(ctx, fmt.Sprintf("zip entry %q", f.Name), err)
		}
		exhausted, err := drainEntry(ctx, rc, &remaining)
		_ = rc.Close()
		if err != nil {
			return archiveReadVerdict(ctx, fmt.Sprintf("zip entry %q", f.Name), err)
		}
		if exhausted {
			return false, fmt.Sprintf("zip: %d entries verified before the decompression budget ran out", i)
		}
	}
	return false, fmt.Sprintf("zip: %d entries verified (%d encrypted/unsupported skipped)", len(zr.File)-skipped, skipped)
}

func checkTar(ctx context.Context, path string, gz bool) (bool, string) {
	f, err := os.Open(path)
	if err != nil {
		return inconclusive("tar", err)
	}
	defer f.Close()

	var r io.Reader = f
	prefix := "tar"
	if gz {
		prefix = "tar.gz"
		gr, err := gzip.NewReader(&budgetReader{r: f, n: maxArchiveVerifyBytes})
		if err != nil {
			return archiveReadVerdict(ctx, prefix+" gzip header", err)
		}
		defer gr.Close()
		r = gr
	}
	br := &budgetReader{r: ctxReader{ctx: ctx, r: r}, n: maxArchiveVerifyBytes}
	tr := tar.NewReader(br)
	entries := 0
	for {
		if _, err := tr.Next(); err != nil {
			if err == io.EOF {
				break
			}
			if errors.Is(err, errBudgetExhausted) {
				return false, fmt.Sprintf("%s: %d entries verified before the decompression budget ran out", prefix, entries)
			}
			return archiveReadVerdict(ctx, prefix, err)
		}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			if errors.Is(err, errBudgetExhausted) {
				return false, fmt.Sprintf("%s: %d entries verified before the decompression budget ran out", prefix, entries)
			}
			return archiveReadVerdict(ctx, prefix, err)
		}
		entries++
		if entries >= maxArchiveEntries {
			return false, fmt.Sprintf("%s: first %d entries verified (entry cap reached)", prefix, entries)
		}
	}
	if gz {
		// Drain past the end-of-archive blocks so the gzip CRC-32/size trailer is verified.
		if _, err := io.Copy(io.Discard, br); err != nil && !errors.Is(err, errBudgetExhausted) {
			return archiveReadVerdict(ctx, prefix+" gzip stream", err)
		}
	}
	return false, fmt.Sprintf("%s: %d entries verified", prefix, entries)
}

func checkGzip(ctx context.Context, path string) (bool, string) {
	f, err := os.Open(path)
	if err != nil {
		return inconclusive("gzip", err)
	}
	defer f.Close()
	gr, err := gzip.NewReader(&budgetReader{r: f, n: maxArchiveVerifyBytes})
	if err != nil {
		return archiveReadVerdict(ctx, "gzip header", err)
	}
	defer gr.Close()
	if _, err := io.Copy(io.Discard, &budgetReader{r: ctxReader{ctx: ctx, r: gr}, n: maxArchiveVerifyBytes}); err != nil {
		if errors.Is(err, errBudgetExhausted) {
			return false, "gzip: stream valid up to the decompression budget"
		}
		return archiveReadVerdict(ctx, "gzip", err)
	}
	return false, "gzip: stream and CRC verified"
}

func is7zEncrypted(err error) bool {
	var rp *sevenzip.ReadError
	var rv sevenzip.ReadError
	return (errors.As(err, &rp) && rp.Encrypted) || (errors.As(err, &rv) && rv.Encrypted)
}

func check7z(ctx context.Context, path string) (bool, string) {
	rc, file, err := openArchive(path, sevenzip.NewReader)
	if err != nil {
		if isAccessErr(err) || is7zEncrypted(err) {
			return inconclusive("7z", err)
		}
		return true, "7z: " + err.Error()
	}
	defer file.Close()

	remaining := int64(maxArchiveVerifyBytes)
	for i, f := range rc.File {
		if ctx.Err() != nil {
			return false, "7z: inspection canceled"
		}
		if i >= maxArchiveEntries {
			return false, fmt.Sprintf("7z: first %d entries verified (entry cap reached)", i)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		r, err := f.Open()
		if err != nil {
			if is7zEncrypted(err) {
				return inconclusive("7z", err)
			}
			return archiveReadVerdict(ctx, fmt.Sprintf("7z entry %q", f.Name), err)
		}
		exhausted, err := drainEntry(ctx, r, &remaining)
		_ = r.Close()
		if err != nil {
			if is7zEncrypted(err) {
				return inconclusive("7z", err)
			}
			return archiveReadVerdict(ctx, fmt.Sprintf("7z entry %q", f.Name), err)
		}
		if exhausted {
			return false, fmt.Sprintf("7z: %d entries verified before the decompression budget ran out", i)
		}
	}
	return false, fmt.Sprintf("7z: %d entries verified", len(rc.File))
}

// ---------------------------------------------------------------------------
// PDF
// ---------------------------------------------------------------------------

func checkPDF(path string) (bool, string) {
	f, err := os.Open(path)
	if err != nil {
		return inconclusive("pdf", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return inconclusive("pdf", err)
	}
	size := st.Size()
	if size < int64(len("%PDF-")) {
		return true, fmt.Sprintf("pdf: only %d bytes", size)
	}

	head := make([]byte, min(size, pdfHeaderWindow))
	if n, err := f.ReadAt(head, 0); n < len(head) {
		return inconclusive("pdf header", err)
	}
	if !bytes.Contains(head, []byte("%PDF-")) {
		return true, "pdf: missing %PDF- header"
	}
	tail := make([]byte, min(size, pdfTrailerWindow))
	if n, err := f.ReadAt(tail, size-int64(len(tail))); n < len(tail) {
		return inconclusive("pdf trailer", err)
	}
	if !bytes.Contains(tail, []byte("%%EOF")) {
		return true, fmt.Sprintf("pdf: no %%%%EOF marker in the last %d bytes (truncated?)", len(tail))
	}
	return false, "pdf: header and %%EOF trailer present"
}

// ---------------------------------------------------------------------------
// Media (ffprobe)
// ---------------------------------------------------------------------------

type ffprobeFormat struct {
	Format *struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
	} `json:"format"`
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return s
}

func (in *Inspector) checkMedia(ctx context.Context, path string) (bool, string) {
	if _, err := in.runner.LookPath(ffprobeTool); err != nil {
		return false, "media: ffprobe not installed; container check skipped"
	}
	stdout, stderr, err := in.runner.Run(ctx, ffprobeTool, "-v", "error",
		"-show_entries", "format=format_name,duration", "-of", "json", path)
	if err != nil {
		var execErr *exec.Error
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
			errors.As(err, &execErr) {
			return inconclusive("ffprobe", err)
		}
		msg := firstLine(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return true, "ffprobe: " + msg
	}
	var parsed ffprobeFormat
	if err := json.Unmarshal(stdout, &parsed); err != nil {
		return true, "ffprobe: unparseable output: " + err.Error()
	}
	if parsed.Format == nil || parsed.Format.FormatName == "" {
		return true, "ffprobe: no container format detected"
	}
	detail := "ffprobe: format " + parsed.Format.FormatName
	if parsed.Format.Duration != "" {
		detail += ", duration " + parsed.Format.Duration + "s"
	}
	return false, detail
}

// ---------------------------------------------------------------------------
// Source passes
// ---------------------------------------------------------------------------

type inspectResult struct {
	rec db.FileRecord
	ok  bool
	res inspection
}

// InspectSource re-inspects every file of sourceID (all sources when 0) whose size and mtime still
// match the index, persists the re-sniffed MIME, extension mismatch and any newly found corruption
// (is_corrupt is only ever raised, so open bit-rot or scanner findings are never masked), and
// returns the resulting issue list.
func (in *Inspector) InspectSource(ctx context.Context, sourceID int64) ([]HealthIssue, error) {
	roots, err := sourceRoots(ctx, in.store, sourceID)
	if err != nil {
		return nil, err
	}
	files, err := in.store.ListFilesForInspection(ctx, sourceID)
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	persistCtx := context.WithoutCancel(ctx) // keep partial progress on cancellation
	pending := make([]db.FileInspection, 0, inspectBatchSize)
	var flushErr error
	flush := func() {
		if len(pending) == 0 || flushErr != nil {
			return
		}
		if err := in.store.UpdateFileInspectionsBatch(persistCtx, pending); err != nil {
			flushErr = fmt.Errorf("persist inspections: %w", err)
			cancel()
		}
		pending = pending[:0]
	}

	runPool(runCtx, files, in.concurrency,
		func(rec db.FileRecord) inspectResult {
			out := inspectResult{rec: rec}
			root, ok := roots[rec.SourceID]
			if !ok {
				return out
			}
			abs, err := resolveSafePath(root, rec.RelPath)
			if err != nil {
				return out
			}
			li, err := os.Lstat(abs)
			if err != nil || !li.Mode().IsRegular() || !matchesIndex(li, rec) {
				return out // missing, symlink or modified since the scan: the next scan re-sniffs it
			}
			out.res = in.inspect(runCtx, abs, rec.Filename, rec.MagicMime)
			out.ok = runCtx.Err() == nil
			return out
		},
		func(r inspectResult) {
			if !r.ok || !r.res.sniffed {
				return
			}
			if r.res.mime == r.rec.MagicMime && r.res.extMismatch == r.rec.ExtMismatch && (!r.res.corrupt || r.rec.IsCorrupt) {
				return // nothing new
			}
			pending = append(pending, db.FileInspection{
				FileID: r.rec.ID, MagicMime: r.res.mime, ExtMismatch: r.res.extMismatch, IsCorrupt: r.res.corrupt,
			})
			if len(pending) >= inspectBatchSize {
				flush()
			}
		})
	flush()

	if flushErr != nil {
		return nil, flushErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return in.ListIssues(ctx, sourceID)
}

// ListIssues returns the persisted corrupt / extension-mismatch files of sourceID (all when 0).
func (in *Inspector) ListIssues(ctx context.Context, sourceID int64) ([]HealthIssue, error) {
	issues, _, err := in.ListIssuesPage(ctx, sourceID, "", 0, 0)
	return issues, err
}

// ListIssuesPage returns corrupt / extension-mismatch files with optional kind filtering and pagination.
func (in *Inspector) ListIssuesPage(ctx context.Context, sourceID int64, kind string, limit, offset int) ([]HealthIssue, int64, error) {
	recs, total, err := in.store.ListHealthIssuesPage(ctx, sourceID, kind, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	out := make([]HealthIssue, 0, len(recs))
	for _, r := range recs {
		out = append(out, HealthIssue{
			FileID:       r.ID,
			RelPath:      r.RelPath,
			IsCorrupt:    r.IsCorrupt,
			ExtMismatch:  r.ExtMismatch,
			DetectedMIME: r.MagicMime,
		})
	}
	return out, total, nil
}
