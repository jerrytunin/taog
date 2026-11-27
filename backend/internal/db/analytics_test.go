package db

import (
	"testing"
	"time"
)

func TestAnalyticsHistory(t *testing.T) {
	s, a := newTestStore(t)
	ctx := t.Context()
	if _, ok, err := s.LatestSnapshotTime(ctx, a.ID); err != nil || ok {
		t.Fatal(ok, err)
	}
	b, err := s.CreateSource(ctx, CreateSourceInput{Name: "second"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	later := at.Add(time.Nanosecond)
	row := SnapshotRecord{SourceID: a.ID, DirPath: ".", CapturedAt: at, TotalBytes: 1}
	invalid := row
	invalid.SourceID = -1
	if err := s.InsertSnapshotsBatch(ctx, []SnapshotRecord{row, invalid}); err == nil {
		t.Fatal("expected rollback")
	}
	if _, ok, err := s.LatestSnapshotTime(ctx, 0); err != nil || ok {
		t.Fatal(ok, err)
	}
	_, err = s.sql.ExecContext(ctx, "INSERT INTO snapshots(source_id,dir_path,total_bytes,captured_at) VALUES(?,?,?,?)", a.ID, ".", 1, at.Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	row.CapturedAt = later
	row.TotalBytes = 2
	tie := row
	tie.TotalBytes = 3
	other := row
	other.SourceID = b.ID
	if err := s.InsertSnapshotsBatch(ctx, []SnapshotRecord{row, tie, other}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListLatestSnapshots(ctx, 0)
	if err != nil || len(rows) != 2 || rows[0].TotalBytes != 3 || rows[1].SourceID != b.ID {
		t.Fatal(rows, err)
	}
	rows, err = s.ListEarliestSnapshots(ctx, a.ID)
	if err != nil || len(rows) != 1 || rows[0].TotalBytes != 1 {
		t.Fatal(rows, err)
	}
	rows, err = s.ListSnapshotsAtOrBefore(ctx, a.ID, at)
	if err != nil || len(rows) != 1 || !rows[0].CapturedAt.Equal(at) {
		t.Fatal(rows, err)
	}
	rows, err = s.ListSnapshots(ctx, a.ID, later)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	stamp, ok, err := s.LatestSnapshotTime(ctx, a.ID)
	if err != nil || !ok || !stamp.Equal(later) {
		t.Fatal(stamp, ok, err)
	}
}
