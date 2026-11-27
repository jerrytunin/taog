package analytics

// TreemapNode represents a hierarchical directory node for storage visualization.
type TreemapNode struct {
	Name       string         `json:"name"`
	Path       string         `json:"path"`
	TotalBytes int64          `json:"total_bytes"`
	FileCount  int64          `json:"file_count"`
	Children   []TreemapNode  `json:"children,omitempty"`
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
