package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jerrytunin/taog/internal/analytics"
	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/dedup"
	"github.com/jerrytunin/taog/internal/health"
)

func TestWave2EndpointsAndPagination(t *testing.T) {
	s := newTestServer(t)
	now := time.Now().UTC()
	const day = 24 * time.Hour

	src, err := s.store.CreateSource(t.Context(), db.CreateSourceInput{Name: "test", Host: "local", RootPath: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	ph := int64(42)
	records := []db.FileRecord{
		{SourceID: src.ID, RelPath: "one/video.mp4", Filename: "video.mp4", Ext: "mp4", SizeBytes: 2_000_000_000, MtimeNS: now.Add(-2 * day).UnixNano(), MagicMime: "video/mp4", Blake3Hash: "dup-a", IsCorrupt: true},
		{SourceID: src.ID, RelPath: "two/video_copy.mp4", Filename: "video_copy.mp4", Ext: "mp4", SizeBytes: 2_000_000_000, MtimeNS: now.Add(-2 * day).UnixNano(), MagicMime: "video/mp4", Blake3Hash: "dup-a", ExtMismatch: true},
		{SourceID: src.ID, RelPath: "one/photo1.jpg", Filename: "photo1.jpg", Ext: "jpg", SizeBytes: 500_000, MtimeNS: now.Add(-90 * day).UnixNano(), MagicMime: "image/jpeg", Blake3Hash: "dup-b", PHash: &ph},
		{SourceID: src.ID, RelPath: "two/photo2.jpg", Filename: "photo2.jpg", Ext: "jpg", SizeBytes: 500_000, MtimeNS: now.Add(-900 * day).UnixNano(), MagicMime: "image/jpeg", Blake3Hash: "dup-b", PHash: &ph},
		{SourceID: src.ID, RelPath: "one/notes.txt", Filename: "notes.txt", Ext: "txt", SizeBytes: 2048, MtimeNS: now.Add(-2 * day).UnixNano(), MagicMime: "text/plain"},
	}
	if err := s.store.UpsertFilesBatch(t.Context(), records); err != nil {
		t.Fatal(err)
	}

	get := func(path string, want int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Fatalf("GET %s: got %d want %d body=%s", path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}

	// Size distribution
	var sizeRep analytics.SizeDistributionReport
	if err := json.Unmarshal(get("/api/v1/analytics/size-distribution?top_limit=2", 200), &sizeRep); err != nil {
		t.Fatal(err)
	}
	if sizeRep.TotalFiles != 5 || len(sizeRep.Buckets) != 9 || len(sizeRep.LargestFiles) != 2 {
		t.Fatalf("unexpected size distribution: %+v", sizeRep)
	}
	get("/api/v1/analytics/size-distribution?top_limit=0", 400)
	get("/api/v1/analytics/size-distribution?min_size=-1", 400)

	// File types
	var typeRep analytics.FileTypeReport
	if err := json.Unmarshal(get("/api/v1/analytics/file-types?limit=2", 200), &typeRep); err != nil {
		t.Fatal(err)
	}
	if typeRep.TotalFiles != 5 || len(typeRep.Categories) != 7 || len(typeRep.Extensions) != 2 {
		t.Fatalf("unexpected file-types: %+v", typeRep)
	}
	if typeRep.Extensions[0].Ext != "mp4" || typeRep.Categories[0].Category != "Video" {
		t.Fatalf("unexpected top ext/category: %+v %+v", typeRep.Extensions, typeRep.Categories)
	}
	get("/api/v1/analytics/file-types?limit=0", 400)

	// Direct files (both explicit source_id and virtual root path)
	var dirResp struct {
		Files []db.FileRecord `json:"files"`
		Total int64           `json:"total"`
	}
	if err := json.Unmarshal(get("/api/v1/analytics/dir-files?source_id=1&dir_path=one&limit=1", 200), &dirResp); err != nil {
		t.Fatal(err)
	}
	if dirResp.Total != 3 || len(dirResp.Files) != 1 || dirResp.Files[0].Filename != "video.mp4" {
		t.Fatalf("unexpected dir-files: %+v", dirResp)
	}
	dirResp = struct {
		Files []db.FileRecord `json:"files"`
		Total int64           `json:"total"`
	}{}
	if err := json.Unmarshal(get("/api/v1/analytics/dir-files?dir_path=/test/one&limit=10", 200), &dirResp); err != nil {
		t.Fatal(err)
	}
	if dirResp.Total != 3 || len(dirResp.Files) != 3 {
		t.Fatalf("unexpected virtual dir-files: %+v", dirResp)
	}
	get("/api/v1/analytics/dir-files?limit=-2", 400)

	// Treemap carries semantic tier fields
	var tree analytics.TreemapNode
	if err := json.Unmarshal(get("/api/v1/analytics/treemap?max_depth=2", 200), &tree); err != nil {
		t.Fatal(err)
	}
	if tree.DominantTier != "Hot" || tree.HotBytes <= 0 || tree.WarmBytes <= 0 || tree.FrozenBytes <= 0 {
		t.Fatalf("unexpected semantic treemap fields: %+v", tree)
	}

	// Integrity issues pagination & kind filter
	var issuesResp struct {
		Issues []health.HealthIssue `json:"issues"`
		Total  int64                `json:"total"`
		Limit  int                  `json:"limit"`
		Offset int                  `json:"offset"`
	}
	if err := json.Unmarshal(get("/api/v1/integrity/issues?limit=1&offset=1", 200), &issuesResp); err != nil {
		t.Fatal(err)
	}
	if issuesResp.Total != 2 || len(issuesResp.Issues) != 1 || issuesResp.Limit != 1 || issuesResp.Offset != 1 {
		t.Fatalf("unexpected issues page: %+v", issuesResp)
	}
	if err := json.Unmarshal(get("/api/v1/integrity/issues?kind=corrupt&limit=10", 200), &issuesResp); err != nil {
		t.Fatal(err)
	}
	if issuesResp.Total != 1 || len(issuesResp.Issues) != 1 || !issuesResp.Issues[0].IsCorrupt {
		t.Fatalf("unexpected corrupt filter: %+v", issuesResp)
	}
	get("/api/v1/integrity/issues?kind=bogus", 400)
	get("/api/v1/integrity/issues?limit=0", 400)
	get("/api/v1/integrity/issues?offset=-1", 400)

	// Exact dedup pagination
	var dedupResp struct {
		Groups             []dedup.DuplicateGroup `json:"groups"`
		Details            []dedup.ExactGroup     `json:"details"`
		Total              int                    `json:"total"`
		TotalWastedBytes   int64                  `json:"total_wasted_bytes"`
		HardlinkOnlyGroups int                    `json:"hardlink_only_groups"`
	}
	if err := json.Unmarshal(get("/api/v1/dedup/exact?limit=1&offset=0", 200), &dedupResp); err != nil {
		t.Fatal(err)
	}
	if dedupResp.Total != 2 || len(dedupResp.Groups) != 1 || len(dedupResp.Details) != 1 || dedupResp.TotalWastedBytes != 2_000_500_000 {
		t.Fatalf("unexpected dedup page: %+v", dedupResp)
	}
	get("/api/v1/dedup/exact?limit=abc", 400)

	// Media similar pagination
	var mediaResp struct {
		Clusters []dedup.PerceptualCluster `json:"clusters"`
		Files    map[int64]db.FileRecord   `json:"files"`
		Total    int                       `json:"total"`
	}
	if err := json.Unmarshal(get("/api/v1/media/similar?type=image&limit=1&offset=0", 200), &mediaResp); err != nil {
		t.Fatal(err)
	}
	if mediaResp.Total != 1 || len(mediaResp.Clusters) != 1 || len(mediaResp.Files) != 2 {
		t.Fatalf("unexpected media page: %+v", mediaResp)
	}
	mediaResp = struct {
		Clusters []dedup.PerceptualCluster `json:"clusters"`
		Files    map[int64]db.FileRecord   `json:"files"`
		Total    int                       `json:"total"`
	}{}
	if err := json.Unmarshal(get("/api/v1/media/similar?type=image&limit=1&offset=5", 200), &mediaResp); err != nil {
		t.Fatal(err)
	}
	if mediaResp.Total != 1 || len(mediaResp.Clusters) != 0 || len(mediaResp.Files) != 0 {
		t.Fatalf("unexpected empty media page: %+v", mediaResp)
	}
	get("/api/v1/media/similar?offset=-1", 400)
}
