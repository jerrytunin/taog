package analytics

import (
	"testing"
	"time"
)

func TestDistributionAndSemanticTreemap(t *testing.T) {
	s := analyticsStore(t)
	a := source(t, s, "alpha")
	b := source(t, s, "beta")

	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour

	file(t, s, a, "movies/clip.MKV", 5_000_000_000, now.Add(-5*day).UnixNano())
	file(t, s, a, "movies/poster.jpg", 200_000, now.Add(-60*day).UnixNano())
	file(t, s, a, "docs/manual.pdf", 1_500_000, now.Add(-300*day).UnixNano())
	file(t, s, a, "src/main.go", 4000, now.Add(-5*day).UnixNano())
	file(t, s, a, "src/app.ts", 4000, now.Add(-5*day).UnixNano())
	file(t, s, a, "captures/stream.ts", 50_000_000, now.Add(-5*day).UnixNano())
	file(t, s, a, "empty", 0, 0)
	file(t, s, b, "backup/disk.iso", 12_000_000_000, now.Add(-900*day).UnixNano())

	dist := NewDistributionEngine(s)
	sizeRep, err := dist.ComputeSizeDistribution(t.Context(), 0, nil, nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	if sizeRep.TotalFiles != 8 || len(sizeRep.Buckets) != 9 {
		t.Fatalf("unexpected sizeRep totals: %+v", sizeRep)
	}
	if len(sizeRep.LargestFiles) != 2 || sizeRep.LargestFiles[0].RelPath != "backup/disk.iso" {
		t.Fatalf("unexpected largest files: %+v", sizeRep.LargestFiles)
	}
	if sizeRep.Buckets[0].FileCount != 1 || sizeRep.Buckets[8].FileCount != 1 || sizeRep.Buckets[7].FileCount != 1 {
		t.Fatalf("unexpected brackets: %+v", sizeRep.Buckets)
	}

	typesRep, err := dist.ComputeFileTypes(t.Context(), 0, 4)
	if err != nil {
		t.Fatal(err)
	}
	if typesRep.TotalFiles != 8 || len(typesRep.Categories) != 7 || len(typesRep.Extensions) != 4 {
		t.Fatalf("unexpected typesRep: %+v", typesRep)
	}
	if typesRep.Categories[0].Category != "Archives" || typesRep.Categories[1].Category != "Video" {
		t.Fatalf("unexpected category ordering: %+v", typesRep.Categories)
	}
	// Video gets clip.MKV + stream.ts (>= 1 MiB); Code/Text gets main.go + app.ts (< 1 MiB).
	if typesRep.Categories[1].TotalBytes != 5_050_000_000 {
		t.Fatalf("unexpected Video bytes: %+v", typesRep.Categories[1])
	}
	for _, cat := range typesRep.Categories {
		if cat.Category == "Code/Text" && (cat.FileCount != 2 || cat.TotalBytes != 8000) {
			t.Fatalf("unexpected Code/Text bucket: %+v", cat)
		}
	}
	if typesRep.Extensions[0].Ext != "iso" || typesRep.Extensions[1].Ext != "mkv" || typesRep.Extensions[2].Ext != "ts" || typesRep.Extensions[2].Category != "Video" {
		t.Fatalf("unexpected extensions ordering: %+v", typesRep.Extensions)
	}

	// Verify semantic tier fields on TreemapNode and virtual ListDirectFiles.
	tm := NewTreemapEngine(s)
	tm.Now = func() time.Time { return now }
	tree, err := tm.BuildTreemap(t.Context(), TreemapOptions{MaxDepth: 3})
	if err != nil {
		t.Fatal(err)
	}
	if tree.DominantTier != "Frozen" || tree.FrozenBytes != 12_000_000_000 || tree.HotBytes != 5_050_008_000 {
		t.Fatalf("unexpected root tier rollup: %+v", tree)
	}
	rootFiles, totalRoot, err := tm.ListDirectFiles(t.Context(), 0, "/", 10)
	if err != nil || totalRoot != 0 || len(rootFiles) != 0 {
		t.Fatalf("virtual root direct files: total=%d files=%+v err=%v", totalRoot, rootFiles, err)
	}
	alphaMovies, totalMovies, err := tm.ListDirectFiles(t.Context(), 0, "/alpha/movies", 10)
	if err != nil || totalMovies != 2 || len(alphaMovies) != 2 || alphaMovies[0].RelPath != "movies/clip.MKV" {
		t.Fatalf("virtual alpha/movies direct files: total=%d files=%+v err=%v", totalMovies, alphaMovies, err)
	}
}
