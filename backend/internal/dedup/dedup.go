package dedup

import (
	"encoding/hex"
	"io"

	"lukechampine.com/blake3"
)

// DuplicateGroup represents exact BLAKE3 matches sharing identical bytes.
type DuplicateGroup struct {
	BLAKE3Hash  string  `json:"blake3_hash"`
	SizeBytes   int64   `json:"size_bytes"`
	WastedBytes int64   `json:"wasted_bytes"`
	FileIDs     []int64 `json:"file_ids"`
}

// FolderClone groups directory trees sharing the same rolled-up Merkle hash.
type FolderClone struct {
	MerkleHash string   `json:"merkle_hash"`
	FileCount  int64    `json:"file_count"`
	TotalBytes int64    `json:"total_bytes"`
	DirPaths   []string `json:"dir_paths"`
}

// PerceptualCluster groups visually or aurally similar media files within a distance threshold.
type PerceptualCluster struct {
	MediaType       string  `json:"media_type"`
	AnchorFileID    int64   `json:"anchor_file_id"`
	HammingDistance int     `json:"hamming_distance"`
	FileIDs         []int64 `json:"file_ids"`
}

// HashBLAKE3 computes the hex-encoded 256-bit BLAKE3 digest of a stream.
func HashBLAKE3(r io.Reader) (string, error) {
	h := blake3.New(32, nil)
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
