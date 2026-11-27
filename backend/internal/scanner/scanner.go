package scanner

import "context"

// ScanOptions configures an incremental filesystem indexing pass.
type ScanOptions struct {
	SourceID      int64
	IOConcurrency int
	ExtractOCR    bool
	Thumbnails    bool
}

// ScanProgress reports live progress for SSE telemetry.
type ScanProgress struct {
	SourceID     int64  `json:"source_id"`
	FilesVisited int64  `json:"files_visited"`
	BytesVisited int64  `json:"bytes_visited"`
	CurrentPath  string `json:"current_path"`
}

// Scanner walks configured mount roots and extracts metadata, text, and previews.
type Scanner interface {
	Scan(ctx context.Context, opts ScanOptions, onProgress func(ScanProgress)) error
}
