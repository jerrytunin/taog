package scanner

import "context"

// ScanOptions configures an incremental filesystem indexing pass.
type ScanOptions struct {
	SourceID        int64
	IOConcurrency   int
	ExtractOCR      bool
	Thumbnails      bool
	SkipContent     bool     // skip text extraction and thumbnails (metadata only)
	MaxTextBytes    int      // cap on extracted text stored per file
	MaxExtractSize  int64    // skip content extraction for files larger than this
	ThumbDir        string   // directory where generated thumbnails are cached
	ExcludePatterns []string // directory exclude patterns; overrides engine defaults when non-empty
}

// ScanProgress reports live progress for SSE telemetry.
type ScanProgress struct {
	SourceID     int64  `json:"source_id"`
	FilesVisited int64  `json:"files_visited"`
	BytesVisited int64  `json:"bytes_visited"`
	CurrentPath  string `json:"current_path"`
	FilesIndexed int64  `json:"files_indexed"`
	FilesSkipped int64  `json:"files_skipped"`
	FilesDeleted int64  `json:"files_deleted"`
	Errors       int64  `json:"errors"`
}

// SniffResult describes content-sniffed type information for a file.
type SniffResult struct {
	MIME         string `json:"mime"`
	CanonicalExt string `json:"canonical_ext"`
	ExtMismatch  bool   `json:"ext_mismatch"`
	IsCorrupt    bool   `json:"is_corrupt"`
}

// ExtractOptions controls text extraction for a single file.
type ExtractOptions struct {
	EnableOCR    bool
	MaxTextBytes int
	MaxFileSize  int64
}

// ExtractResult is the output of a text extraction.
type ExtractResult struct {
	Text      string
	IsCorrupt bool
}

// Extractor pulls searchable text out of a file.
type Extractor interface {
	Extract(ctx context.Context, absPath string, mimeType string, ext string, opts ExtractOptions) (ExtractResult, error)
}

// Previewer generates a cached thumbnail/preview for a file.
// relThumbPath is relative to thumbDir.
type Previewer interface {
	Generate(ctx context.Context, absPath string, mimeType string, ext string, thumbDir string, cacheKey string) (relThumbPath string, isCorrupt bool, err error)
}

// CmdRunner abstracts external command execution (pdftotext, tesseract, ffmpeg...)
// so extractors can be tested without the binaries installed.
type CmdRunner interface {
	LookPath(file string) (string, error)
	Run(ctx context.Context, name string, args ...string) (stdout []byte, stderr []byte, err error)
}

// Scanner walks configured mount roots and extracts metadata, text, and previews.
type Scanner interface {
	Scan(ctx context.Context, opts ScanOptions, onProgress func(ScanProgress)) error
}
