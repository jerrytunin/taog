package health

// BitRotEvent describes silent checksum drift detected while size and mtime stayed intact.
type BitRotEvent struct {
	ID               int64   `json:"id"`
	FileID           int64   `json:"file_id"`
	ExpectedBLAKE3   string  `json:"expected_blake3"`
	ActualBLAKE3     string  `json:"actual_blake3"`
	DetectedAt       string  `json:"detected_at"`
	HealedAt         *string `json:"healed_at"`
	HealedFromFileID *int64  `json:"healed_from_file_id"`
	Status           string  `json:"status"`
}

// HealthIssue represents a broken file or mismatched magic-byte extension.
type HealthIssue struct {
	FileID       int64  `json:"file_id"`
	RelPath      string `json:"rel_path"`
	IsCorrupt    bool   `json:"is_corrupt"`
	ExtMismatch  bool   `json:"ext_mismatch"`
	DetectedMIME string `json:"detected_mime"`
}
