package analytics

import (
	"context"
	"errors"
	"github.com/jerrytunin/taog/internal/db"
	"path"
	"sort"
	"time"
)

var ErrInvalidWindow = errors.New("growth window must be 24h, 7d, or 30d")

func ParseWindow(window string) (time.Duration, error) {
	switch window {
	case "24h":
		return 24 * time.Hour, nil
	case "7d":
		return 7 * 24 * time.Hour, nil
	case "30d":
		return 30 * 24 * time.Hour, nil
	}
	return 0, ErrInvalidWindow
}

type GrowthEngine struct {
	store *db.Store
	Now   func() time.Time
}

func NewGrowthEngine(store *db.Store) *GrowthEngine { return &GrowthEngine{store, time.Now} }
func (e *GrowthEngine) CaptureSnapshot(ctx context.Context, sourceID int64, capturedAt time.Time) (int, error) {
	if capturedAt.IsZero() {
		capturedAt = e.Now()
	}
	ids := []int64{sourceID}
	if sourceID == 0 {
		sources, err := e.store.ListSources(ctx)
		if err != nil {
			return 0, err
		}
		ids = nil
		for _, s := range sources {
			ids = append(ids, s.ID)
		}
	}
	var records []db.SnapshotRecord
	for _, id := range ids {
		files, err := e.store.ListFilesForAnalytics(ctx, id)
		if err != nil {
			return 0, err
		}
		totals := AggregateDirectoryTotals(files)
		// Record a transition to zero when the last file in a directory disappears.
		prior, err := e.store.ListSnapshotsAtOrBefore(ctx, id, capturedAt)
		if err != nil {
			return 0, err
		}
		for _, r := range prior {
			if _, ok := totals[r.DirPath]; !ok && (r.FileCount != 0 || r.TotalBytes != 0) {
				totals[r.DirPath] = DirTotals{}
			}
		}
		for dir, t := range totals {
			records = append(records, db.SnapshotRecord{SourceID: id, DirPath: dir, TotalBytes: t.TotalBytes, FileCount: t.FileCount, CapturedAt: capturedAt})
		}
	}
	if err := e.store.InsertSnapshotsBatch(ctx, records); err != nil {
		return 0, err
	}
	return len(records), nil
}
func (e *GrowthEngine) ComputeGrowthDeltas(ctx context.Context, sourceID int64, window string, limit int) ([]GrowthDelta, error) {
	duration, err := ParseWindow(window)
	if err != nil {
		return nil, err
	}
	latest, err := e.store.ListLatestSnapshots(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	baseline, err := e.store.ListSnapshotsAtOrBefore(ctx, sourceID, e.Now().Add(-duration))
	if err != nil {
		return nil, err
	}
	type key struct {
		source int64
		dir    string
	}
	before := map[key]db.SnapshotRecord{}
	covered := map[int64]bool{}
	for _, r := range baseline {
		before[key{r.SourceID, r.DirPath}] = r
		covered[r.SourceID] = true
	}
	first := map[int64]time.Time{}
	for _, r := range latest {
		if covered[r.SourceID] {
			continue
		}
		earliest, err := e.store.ListEarliestSnapshots(ctx, r.SourceID)
		if err != nil {
			return nil, err
		}
		for _, b := range earliest {
			if first[r.SourceID].IsZero() || b.CapturedAt.Before(first[r.SourceID]) {
				first[r.SourceID] = b.CapturedAt
			}
		}
		for _, b := range earliest {
			if b.CapturedAt.Equal(first[r.SourceID]) {
				before[key{b.SourceID, b.DirPath}] = b
			}
		}
		covered[r.SourceID] = true
	}
	names := map[int64]string{}
	if sourceID == 0 {
		sources, err := e.store.ListSources(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range sources {
			names[s.ID] = s.Name
		}
	}
	out := []GrowthDelta{}
	for _, r := range latest {
		b := before[key{r.SourceID, r.DirPath}]
		if start, ok := first[r.SourceID]; ok && !r.CapturedAt.After(start) {
			continue
		}
		d := GrowthDelta{DirPath: r.DirPath, Window: window, DeltaBytes: r.TotalBytes - b.TotalBytes, DeltaFiles: r.FileCount - b.FileCount}
		if sourceID == 0 {
			d.DirPath = path.Join("/", names[r.SourceID], r.DirPath)
		}
		if d.DeltaBytes != 0 || d.DeltaFiles != 0 {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := magnitude(out[i].DeltaBytes), magnitude(out[j].DeltaBytes)
		if a == b {
			return out[i].DirPath < out[j].DirPath
		}
		return a > b
	})
	if limit <= 0 {
		limit = 50
	}
	return out[:min(len(out), limit, 500)], nil
}
func magnitude(n int64) uint64 {
	if n < 0 {
		return uint64(-n)
	}
	return uint64(n)
}
