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
	files, err := e.store.ListFilesForAnalytics(ctx, sourceID)
	if err != nil {
		return TierReport{}, err
	}
	report := TierReport{}
	for _, name := range tierNames {
		report.Buckets = append(report.Buckets, TierBucket{Tier: name})
	}
	now := e.Now()
	for _, f := range files {
		b := &report.Buckets[tierIndex(f.MtimeNS, now)]
		b.TotalBytes += f.SizeBytes
		b.FileCount++
		report.TotalFiles++
		report.TotalBytes += f.SizeBytes
	}
	return report, nil
}
