package analytics

import (
	"context"
	"github.com/jerrytunin/taog/internal/db"
	"time"
)

type TierReport struct {
	Buckets    []TierBucket `json:"buckets"`
	TotalBytes int64        `json:"total_bytes"`
	TotalFiles int64        `json:"total_files"`
}
type TieringEngine struct {
	store *db.Store
	Now   func() time.Time
}

func NewTieringEngine(store *db.Store) *TieringEngine { return &TieringEngine{store, time.Now} }

var tierNames = [4]string{"Hot", "Warm", "Cold", "Frozen"}

func tierIndex(mtimeNS int64, now time.Time) int {
	if mtimeNS <= 0 {
		return 3
	}
	age := now.Sub(time.Unix(0, mtimeNS))
	const day = 24 * time.Hour
	switch {
	case age < 30*day:
		return 0
	case age < 180*day:
		return 1
	case age < 730*day:
		return 2
	default:
		return 3
	}
}
func ClassifyTier(mtimeNS int64, now time.Time) string { return tierNames[tierIndex(mtimeNS, now)] }
func (e *TieringEngine) ComputeTiers(ctx context.Context, sourceID int64) (TierReport, error) {
	const day = 24 * time.Hour
	now := e.Now()
	hotCut := now.Add(-30 * day).UnixNano()
	warmCut := now.Add(-180 * day).UnixNano()
	coldCut := now.Add(-730 * day).UnixNano()
	totalFiles, totalBytes, counts, bytes, err := e.store.ComputeTierAggregates(ctx, sourceID, hotCut, warmCut, coldCut)
	if err != nil {
		return TierReport{}, err
	}
	report := TierReport{
		Buckets:    make([]TierBucket, len(tierNames)),
		TotalBytes: totalBytes,
		TotalFiles: totalFiles,
	}
	for i, name := range tierNames {
		report.Buckets[i] = TierBucket{
			Tier:       name,
			FileCount:  counts[i],
			TotalBytes: bytes[i],
		}
	}
	return report, nil
}
