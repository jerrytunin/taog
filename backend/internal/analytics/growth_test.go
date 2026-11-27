package analytics

import (
	"errors"
	"fmt"
	"github.com/jerrytunin/taog/internal/db"
	"reflect"
	"testing"
	"time"
)

func TestGrowthWindows(t *testing.T) {
	s := analyticsStore(t)
	id := source(t, s, "store")
	e := NewGrowthEngine(s)
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	e.Now = func() time.Time { return now }
	capture := func(days int) {
		t.Helper()
		n, err := e.CaptureSnapshot(t.Context(), id, now.Add(-time.Duration(days)*24*time.Hour))
		if err != nil || n < 3 {
			t.Fatal(n, err)
		}
	}
	file(t, s, id, "same/a", 50, 0)
	file(t, s, id, "gone/a", 80, 0)
	for _, days := range []int{30, 7, 1} {
		file(t, s, id, "grow/a", int64(100-days), 0)
		capture(days)
	}
	if _, err := s.DeleteMissingFiles(t.Context(), id, map[string]struct{}{"same/a": {}, "grow/a": {}}); err != nil {
		t.Fatal(err)
	}
	file(t, s, id, "grow/a", 100, 0)
	file(t, s, id, "new/a", 5, 0)
	capture(0)
	for _, tc := range []struct {
		window string
		days   int64
	}{{"24h", 1}, {"7d", 7}, {"30d", 30}} {
		rows, err := e.ComputeGrowthDeltas(t.Context(), id, tc.window, 0)
		if err != nil || len(rows) != 4 {
			t.Fatal(rows, err)
		}
		if rows[0].DirPath != "gone" || rows[0].DeltaFiles != -1 || rows[0].Window != tc.window {
			t.Fatal(rows)
		}
		got := map[string]int64{}
		for _, r := range rows {
			got[r.DirPath] = r.DeltaBytes
		}
		want := map[string]int64{"gone": -80, "grow": tc.days, "new": 5, ".": tc.days - 75}
		if !reflect.DeepEqual(got, want) {
			t.Fatal(got, want)
		}
	}
	if _, err := e.ComputeGrowthDeltas(t.Context(), id, "1d", 5); !errors.Is(err, ErrInvalidWindow) {
		t.Fatal(err)
	}
}
func TestGrowthShortHistory(t *testing.T) {
	s := analyticsStore(t)
	id := source(t, s, "s")
	e := NewGrowthEngine(s)
	now := time.Now().UTC()
	e.Now = func() time.Time { return now }
	file(t, s, id, "x", 4, 0)
	if _, err := e.CaptureSnapshot(t.Context(), id, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	rows, err := e.ComputeGrowthDeltas(t.Context(), id, "7d", 1)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	file(t, s, id, "new/x", 0, 0)
	if _, err := e.CaptureSnapshot(t.Context(), id, time.Time{}); err != nil {
		t.Fatal(err)
	}
	rows, err = e.ComputeGrowthDeltas(t.Context(), id, "7d", 1)
	if err != nil || len(rows) != 1 || rows[0].DirPath != "." || rows[0].DeltaBytes != 0 || rows[0].DeltaFiles != 1 {
		t.Fatal(rows, err)
	}
}
func TestGrowthLimits(t *testing.T) {
	s := analyticsStore(t)
	id := source(t, s, "s")
	now := time.Now()
	e := NewGrowthEngine(s)
	e.Now = func() time.Time { return now }
	records := []db.SnapshotRecord{{SourceID: id, DirPath: ".", CapturedAt: now.Add(-24 * time.Hour)}}
	for i := 0; i < 510; i++ {
		records = append(records, db.SnapshotRecord{SourceID: id, DirPath: fmt.Sprintf("dir%03d", i), CapturedAt: now, TotalBytes: 1})
	}
	if err := s.InsertSnapshotsBatch(t.Context(), records); err != nil {
		t.Fatal(err)
	}
	for limit, want := range map[int]int{0: 50, 800: 500} {
		rows, err := e.ComputeGrowthDeltas(t.Context(), id, "24h", limit)
		if err != nil || len(rows) != want || rows[0].DirPath != "dir000" {
			t.Fatal(len(rows), err)
		}
	}
}
