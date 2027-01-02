package analytics

import "github.com/jerrytunin/taog/internal/db"

// TreemapNode represents a hierarchical directory node for storage visualization.
type TreemapNode struct {
	Name         string        `json:"name"`
	Path         string        `json:"path"`
	TotalBytes   int64         `json:"total_bytes"`
	FileCount    int64         `json:"file_count"`
	HotBytes     int64         `json:"hot_bytes"`
	WarmBytes    int64         `json:"warm_bytes"`
	ColdBytes    int64         `json:"cold_bytes"`
	FrozenBytes  int64         `json:"frozen_bytes"`
	DominantTier string        `json:"dominant_tier,omitempty"`
	Children     []TreemapNode `json:"children,omitempty"`
}

// GrowthDelta summarizes directory size changes between two scan snapshots.
type GrowthDelta struct {
	DirPath    string `json:"dir_path"`
	Window     string `json:"window"`
	DeltaBytes int64  `json:"delta_bytes"`
	DeltaFiles int64  `json:"delta_files"`
}

// TierBucket aggregates files into Hot, Warm, Cold, or Frozen age brackets.
type TierBucket struct {
	Tier       string `json:"tier"`
	FileCount  int64  `json:"file_count"`
	TotalBytes int64  `json:"total_bytes"`
}

// SizeBucket aggregates files within a single logarithmic size bracket.
type SizeBucket struct {
	Label      string `json:"label"`
	MinBytes   int64  `json:"min_bytes"`
	MaxBytes   *int64 `json:"max_bytes"`
	FileCount  int64  `json:"file_count"`
	TotalBytes int64  `json:"total_bytes"`
}

// SizeDistributionReport combines logarithmic size brackets with the largest matching files.
type SizeDistributionReport struct {
	Buckets      []SizeBucket    `json:"buckets"`
	TotalBytes   int64           `json:"total_bytes"`
	TotalFiles   int64           `json:"total_files"`
	LargestFiles []db.FileRecord `json:"largest_files"`
}

// CategoryBucket aggregates file counts and bytes for a broad storage category.
type CategoryBucket struct {
	Category   string `json:"category"`
	FileCount  int64  `json:"file_count"`
	TotalBytes int64  `json:"total_bytes"`
}

// ExtensionBucket aggregates file counts and bytes for one normalized file extension.
type ExtensionBucket struct {
	Ext        string `json:"ext"`
	Category   string `json:"category"`
	FileCount  int64  `json:"file_count"`
	TotalBytes int64  `json:"total_bytes"`
}

// FileTypeReport summarizes storage categories and the top extensions across the index.
type FileTypeReport struct {
	Categories []CategoryBucket  `json:"categories"`
	Extensions []ExtensionBucket `json:"extensions"`
	TotalBytes int64             `json:"total_bytes"`
	TotalFiles int64             `json:"total_files"`
}
