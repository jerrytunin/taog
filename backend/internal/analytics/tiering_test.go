package analytics

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestTierEdgesAndReport(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	s := analyticsStore(t)
	id := source(t, s, "s")
	other := source(t, s, "other")
	e := NewTieringEngine(s)
	e.Now = func() time.Time { return now }
	rows := []struct {
		mtime int64
		tier  string
	}{{now.Add(day).UnixNano(), "Hot"}, {now.Add(-30*day + 1).UnixNano(), "Hot"}, {now.Add(-30 * day).UnixNano(), "Warm"}, {now.Add(-180*day + 1).UnixNano(), "Warm"}, {now.Add(-180 * day).UnixNano(), "Cold"}, {now.Add(-730*day + 1).UnixNano(), "Cold"}, {now.Add(-730 * day).UnixNano(), "Frozen"}, {0, "Frozen"}, {-1, "Frozen"}}
	for i, r := range rows {
		if got := ClassifyTier(r.mtime, now); got != r.tier {
			t.Errorf("mtime %d: got %s, want %s", r.mtime, got, r.tier)
		}
		file(t, s, id, fmt.Sprint(i), 2, r.mtime)
	}
	for _, tc := range []struct{ id, count int64 }{{id, 9}, {other, 0}, {0, 9}} {
		report, err := e.ComputeTiers(t.Context(), tc.id)
		if err != nil || report.TotalFiles != tc.count || report.TotalBytes != 2*tc.count {
			t.Fatal(report, err)
		}
		want := []TierBucket{{Tier: "Hot"}, {Tier: "Warm"}, {Tier: "Cold"}, {Tier: "Frozen"}}
		if tc.count != 0 {
			for i, n := range []int64{2, 2, 2, 3} {
				want[i].FileCount = n
				want[i].TotalBytes = n * 2
			}
		}
		if !reflect.DeepEqual(report.Buckets, want) {
			t.Fatal(report.Buckets, want)
		}
	}
}
