package scanner

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bodgit/sevenzip"
)

const (
	defaultMaxTextBytes   = 256 << 10
	maxArchiveEntries     = 5000
	maxPDFOCRPages        = 5
	maxTarDecompressBytes = 1 << 30 // stop scanning tar streams after 1 GiB decompressed
)

// ContentExtractor implements Extractor using pure-Go parsers plus optional
// external tools (pdftotext, pdftoppm, tesseract, ffmpeg) that are skipped
// gracefully when not installed.
type ContentExtractor struct {
	runner CmdRunner
}

// NewContentExtractor builds an extractor. A nil runner uses OSCmdRunner.
func NewContentExtractor(runner CmdRunner) *ContentExtractor {
	if runner == nil {
		runner = &OSCmdRunner{}
	}
	return &ContentExtractor{runner: runner}
}

var _ Extractor = (*ContentExtractor)(nil)

var textExts = map[string]bool{
	".txt": true, ".text": true, ".md": true, ".markdown": true, ".rst": true, ".log": true,
	".csv": true, ".tsv": true, ".json": true, ".jsonl": true, ".ndjson": true,
	".yaml": true, ".yml": true, ".toml": true, ".ini": true, ".cfg": true, ".conf": true,
	".env": true, ".properties": true, ".xml": true, ".html": true, ".htm": true, ".css": true,
	".scss": true, ".less": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true,
	".tsx": true, ".jsx": true, ".go": true, ".py": true, ".rs": true, ".java": true,
	".kt": true, ".scala": true, ".c": true, ".h": true, ".cc": true, ".cpp": true,
	".hpp": true, ".cs": true, ".rb": true, ".php": true, ".sh": true, ".bash": true,
	".zsh": true, ".ps1": true, ".bat": true, ".cmd": true, ".sql": true, ".lua": true,
	".swift": true, ".tex": true, ".gradle": true, ".mod": true, ".sum": true,
	".proto": true, ".graphql": true, ".vue": true, ".svelte": true, ".r": true,
	".pl": true, ".dart": true, ".tf": true, ".dockerfile": true, ".gitignore": true,
	".nfo": true, ".diff": true, ".patch": true,
}

var textMIMEs = map[string]bool{
	"application/json":       true,
	"application/xml":        true,
	"application/javascript": true,
	"application/x-yaml":     true,
	"application/yaml":       true,
	"application/toml":       true,
	"application/x-sh":       true,
	"application/sql":        true,
	"application/x-ndjson":   true,
}

// Extract implements Extractor.
func (e *ContentExtractor) Extract(ctx context.Context, absPath string, mimeType string, ext string, opts ExtractOptions) (ExtractResult, error) {
	if err := ctx.Err(); err != nil {
		return ExtractResult{}, err
	}
	maxText := opts.MaxTextBytes
	if maxText <= 0 {
		maxText = defaultMaxTextBytes
	}
	ext = normExt(ext)
	if ext == "" {
		ext = normExt(filepath.Ext(absPath))
	}
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if i := strings.IndexByte(mimeType, ';'); i >= 0 {
		mimeType = strings.TrimSpace(mimeType[:i])
	}
	lowerPath := strings.ToLower(absPath)

	if opts.MaxFileSize > 0 {
		if fi, err := os.Stat(absPath); err == nil && fi.Size() > opts.MaxFileSize {
			return ExtractResult{}, nil
		}
	}

	switch {
	case ext == ".srt" || ext == ".vtt" || ext == ".ass" || ext == ".ssa":
		return e.extractSubtitleFile(absPath, ext, maxText)
	case strings.HasSuffix(lowerPath, ".tar.gz") || ext == ".tgz":
		return listTar(ctx, absPath, true, maxText)
	case ext == ".tar":
		return listTar(ctx, absPath, false, maxText)
	case ext == ".zip":
		return listZip(absPath, maxText)
	case ext == ".7z":
		return list7z(absPath, maxText)
	case ext == ".pdf" || mimeType == "application/pdf":
		return e.extractPDF(ctx, absPath, opts, maxText)
	case strings.HasPrefix(mimeType, "image/"):
		return e.extractImageOCR(ctx, absPath, opts, maxText)
	case strings.HasPrefix(mimeType, "video/"):
		return e.extractVideoSubtitles(ctx, absPath, maxText)
	case strings.HasPrefix(mimeType, "text/") || textMIMEs[mimeType] || strings.HasSuffix(mimeType, "+xml") || strings.HasSuffix(mimeType, "+json") || textExts[ext]:
		return e.extractPlain(absPath, maxText)
	}
	return ExtractResult{}, nil
}

func normExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext != "" && !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return ext
}

// ---------- plain text ----------

func readCapped(path string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(limit)))
}

func (e *ContentExtractor) extractPlain(path string, maxText int) (ExtractResult, error) {
	data, err := readCapped(path, maxText*2+utf8.UTFMax)
	if err != nil {
		return ExtractResult{}, err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	return ExtractResult{Text: normalizeText(string(data), maxText)}, nil
}

// normalizeText strips NULs/control chars, repairs UTF-8, collapses whitespace
// runs and caps the result at max bytes (on a rune boundary).
func normalizeText(s string, max int) string {
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || unicode.IsSpace(r) {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)

	var b strings.Builder
	blank := false
	for _, line := range strings.Split(s, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			blank = true
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
			if blank {
				b.WriteByte('\n')
			}
		}
		blank = false
		b.WriteString(line)
		if max > 0 && b.Len() > max+utf8.UTFMax {
			break
		}
	}
	return truncateUTF8(b.String(), max)
}

func truncateUTF8(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

// ---------- subtitles ----------

var (
	htmlTagRe = regexp.MustCompile(`<[^>]*>`)
	assTagRe  = regexp.MustCompile(`\{[^}]*\}`)
)

func (e *ContentExtractor) extractSubtitleFile(path, ext string, maxText int) (ExtractResult, error) {
	data, err := readCapped(path, maxText*8+utf8.UTFMax)
	if err != nil {
		return ExtractResult{}, err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	text := string(data)
	var out string
	if ext == ".ass" || ext == ".ssa" {
		out = parseASS(text)
	} else {
		out = parseSRTVTT(text)
	}
	return ExtractResult{Text: normalizeText(out, maxText)}, nil
}

func parseSRTVTT(text string) string {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	var out []string
	skipBlock := false
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			skipBlock = false
			continue
		}
		if skipBlock {
			continue
		}
		upper := strings.ToUpper(line)
		if i == 0 || (len(out) == 0 && strings.HasPrefix(upper, "WEBVTT")) {
			if strings.HasPrefix(upper, "WEBVTT") {
				skipBlock = true // header block runs until the first blank line
				continue
			}
		}
		if strings.HasPrefix(upper, "NOTE") || upper == "STYLE" || upper == "REGION" {
			skipBlock = true
			continue
		}
		if strings.Contains(line, "-->") {
			continue
		}
		// cue identifier (numeric or otherwise): directly precedes a timing line
		if i+1 < len(lines) && strings.Contains(lines[i+1], "-->") {
			continue
		}
		line = htmlTagRe.ReplaceAllString(line, "")
		line = assTagRe.ReplaceAllString(line, "")
		line = strings.TrimSpace(html.UnescapeString(line))
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func parseASS(text string) string {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Dialogue:") {
			continue
		}
		parts := strings.SplitN(strings.TrimSpace(strings.TrimPrefix(line, "Dialogue:")), ",", 10)
		if len(parts) < 10 {
			continue
		}
		t := assTagRe.ReplaceAllString(parts[9], "")
		t = strings.NewReplacer(`\N`, " ", `\n`, " ", `\h`, " ").Replace(t)
		t = strings.TrimSpace(t)
		if t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

func (e *ContentExtractor) extractVideoSubtitles(ctx context.Context, path string, maxText int) (ExtractResult, error) {
	ffmpeg, err := e.runner.LookPath("ffmpeg")
	if err != nil {
		return ExtractResult{}, nil
	}
	stdout, _, err := e.runner.Run(ctx, ffmpeg, "-v", "error", "-i", path, "-map", "0:s:0", "-f", "srt", "-")
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return ExtractResult{}, cerr
		}
		return ExtractResult{}, nil // no subtitle track / unreadable: not fatal
	}
	return ExtractResult{Text: normalizeText(parseSRTVTT(string(stdout)), maxText)}, nil
}

// ---------- OCR / PDF ----------

func (e *ContentExtractor) runTesseract(ctx context.Context, tesseract, imgPath string) (string, error) {
	stdout, _, err := e.runner.Run(ctx, tesseract, imgPath, "stdout", "--psm", "3")
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return "", cerr
		}
		return "", nil
	}
	return string(stdout), nil
}

func (e *ContentExtractor) extractImageOCR(ctx context.Context, path string, opts ExtractOptions, maxText int) (ExtractResult, error) {
	if !opts.EnableOCR {
		return ExtractResult{}, nil
	}
	tesseract, err := e.runner.LookPath("tesseract")
	if err != nil {
		return ExtractResult{}, nil
	}
	txt, err := e.runTesseract(ctx, tesseract, path)
	if err != nil {
		return ExtractResult{}, err
	}
	return ExtractResult{Text: normalizeText(txt, maxText)}, nil
}

func (e *ContentExtractor) extractPDF(ctx context.Context, path string, opts ExtractOptions, maxText int) (ExtractResult, error) {
	if pdftotext, err := e.runner.LookPath("pdftotext"); err == nil {
		stdout, _, rerr := e.runner.Run(ctx, pdftotext, "-q", "-enc", "UTF-8", path, "-")
		if rerr != nil {
			if cerr := ctx.Err(); cerr != nil {
				return ExtractResult{}, cerr
			}
		} else if txt := normalizeText(string(stdout), maxText); txt != "" {
			return ExtractResult{Text: txt}, nil
		}
	}
	if !opts.EnableOCR {
		return ExtractResult{}, nil
	}
	pdftoppm, err1 := e.runner.LookPath("pdftoppm")
	tesseract, err2 := e.runner.LookPath("tesseract")
	if err1 != nil || err2 != nil {
		return ExtractResult{}, nil
	}
	tmp, err := os.MkdirTemp("", "taog-pdfocr-*")
	if err != nil {
		return ExtractResult{}, nil
	}
	defer os.RemoveAll(tmp)

	prefix := filepath.Join(tmp, "page")
	_, _, rerr := e.runner.Run(ctx, pdftoppm, "-f", "1", "-l", fmt.Sprint(maxPDFOCRPages), "-r", "150", "-png", path, prefix)
	if rerr != nil {
		if cerr := ctx.Err(); cerr != nil {
			return ExtractResult{}, cerr
		}
		return ExtractResult{}, nil
	}
	pages, _ := filepath.Glob(prefix + "*.png")
	sort.Strings(pages)
	if len(pages) > maxPDFOCRPages {
		pages = pages[:maxPDFOCRPages]
	}
	var parts []string
	for _, p := range pages {
		txt, err := e.runTesseract(ctx, tesseract, p)
		if err != nil {
			return ExtractResult{}, err
		}
		if txt = strings.TrimSpace(txt); txt != "" {
			parts = append(parts, txt)
		}
	}
	return ExtractResult{Text: normalizeText(strings.Join(parts, "\n\n"), maxText)}, nil
}

// ---------- archives ----------

// nameLister accumulates sanitized entry names under the entry/byte caps.
type nameLister struct {
	b       strings.Builder
	count   int
	maxText int
	full    bool
}

// add returns false once a cap has been reached.
func (l *nameLister) add(name string) bool {
	if l.full {
		return false
	}
	if l.count >= maxArchiveEntries {
		l.full = true
		return false
	}
	name = strings.ToValidUTF8(strings.ReplaceAll(name, "\x00", ""), "")
	name = strings.NewReplacer("\r", " ", "\n", " ").Replace(name)
	if l.b.Len()+len(name)+1 > l.maxText {
		l.full = true
		return false
	}
	l.b.WriteString(name)
	l.b.WriteByte('\n')
	l.count++
	return true
}

func (l *nameLister) text() string { return strings.TrimSpace(l.b.String()) }

func listZip(path string, maxText int) (ExtractResult, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		if os.IsNotExist(err) || os.IsPermission(err) {
			return ExtractResult{}, err
		}
		return ExtractResult{IsCorrupt: true}, nil
	}
	defer zr.Close()
	l := &nameLister{maxText: maxText}
	for _, f := range zr.File {
		if !l.add(f.Name) {
			break
		}
	}
	return ExtractResult{Text: l.text()}, nil
}

var errTarLimit = errors.New("tar decompression limit reached")

type limitedErrReader struct {
	r io.Reader
	n int64
}

func (l *limitedErrReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errTarLimit
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

func listTar(ctx context.Context, path string, gz bool, maxText int) (ExtractResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return ExtractResult{}, err
	}
	defer f.Close()

	var r io.Reader = f
	if gz {
		gr, err := gzip.NewReader(f)
		if err != nil {
			return ExtractResult{IsCorrupt: true}, nil
		}
		defer gr.Close()
		r = gr
	}
	tr := tar.NewReader(&limitedErrReader{r: r, n: maxTarDecompressBytes})
	l := &nameLister{maxText: maxText}
	corrupt := false
	for {
		if ctx.Err() != nil {
			return ExtractResult{}, ctx.Err()
		}
		hdr, err := tr.Next()
		if err == io.EOF || errors.Is(err, errTarLimit) {
			break
		}
		if err != nil {
			corrupt = true
			break
		}
		if !l.add(hdr.Name) {
			break
		}
	}
	return ExtractResult{Text: l.text(), IsCorrupt: corrupt}, nil
}

func list7z(path string, maxText int) (ExtractResult, error) {
	if _, err := os.Stat(path); err != nil {
		return ExtractResult{}, err
	}
	rc, err := sevenzip.OpenReader(path)
	if err != nil {
		return ExtractResult{IsCorrupt: true}, nil
	}
	defer rc.Close()
	l := &nameLister{maxText: maxText}
	for _, f := range rc.File {
		if !l.add(f.Name) {
			break
		}
	}
	return ExtractResult{Text: l.text()}, nil
}
