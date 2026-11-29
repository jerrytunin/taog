package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/jerrytunin/taog/internal/analytics"
	"github.com/jerrytunin/taog/internal/config"
	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/dedup"
	"github.com/jerrytunin/taog/internal/health"
	"github.com/jerrytunin/taog/internal/scanner"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestT8Workflow(t *testing.T) {
	s := newTestServer(t)
	s.cfg.ThumbDir = t.TempDir()
	ts := httptest.NewServer(s)
	defer ts.Close()
	client := &http.Client{Timeout: 15 * time.Second}
	request := func(method, path string, body any, status int) []byte {
		t.Helper()
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, ts.URL+path, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s %s: %d %s %v", method, path, resp.StatusCode, data, err)
		}
		return data
	}
	api := func(method, path string) []byte { return request(method, "/api/v1"+path, nil, 200) }
	root := t.TempDir()
	put := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(root, "one", "needle.txt")
	put(target, "original")
	put(filepath.Join(root, "one", "nested", "inside.txt"), "nested fixture")
	put(filepath.Join(root, "two", "nested", "inside.txt"), "nested fixture")
	put(filepath.Join(root, "two", "needle.txt"), "original")
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	put(filepath.Join(root, "one", "photo.png"), picture.String())
	put(filepath.Join(root, "two", "photo.png"), picture.String())
	created := request("POST", "/api/v1/sources", object{"host": "local", "name": "test", "root_path": root}, 201)
	var src struct{ ID int64 }
	if err := json.Unmarshal(created, &src); err != nil {
		t.Fatal(err)
	}
	stream, err := client.Get(ts.URL + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	api("POST", fmt.Sprintf("/sources/%d/scan?sync=true", src.ID))
	reader := bufio.NewScanner(stream.Body)
	progress, complete := false, false
	for reader.Scan() {
		switch reader.Text() {
		case "event: scan_progress":
			progress = true
		case "event: scan_complete":
			complete = true
		}
		if complete {
			break
		}
	}
	if !progress || !complete {
		t.Fatalf("missing scan events: %v", reader.Err())
	}
	if !bytes.Contains(api("GET", "/search?q=needle&limit=1"), []byte("needle.txt")) {
		t.Fatal("missing indexed file")
	}
	put(filepath.Join(s.cfg.ThumbDir, "ab", "sample.webp"), "fixture")
	if string(api("GET", "/thumbs/ab/sample.webp")) != "fixture" {
		t.Fatal("wrong thumbnail")
	}
	request("GET", "/api/v1/thumbs/ab/%2e%2e/private.webp", nil, 400)
	request("GET", "/api/v1/thumbs/ab/missing.webp", nil, 404)
	api("POST", "/dedup/exact/run")
	if !bytes.Contains(api("GET", "/dedup/exact"), []byte(`"wasted_bytes":8`)) {
		t.Fatal("missing exact duplicates")
	}
	api("POST", "/dedup/folders/run")
	if !bytes.Contains(api("GET", "/dedup/folders?min_overlap=0.95"), []byte("one")) {
		t.Fatal("missing folder clone")
	}
	api("POST", "/media/similar/run")
	var similar struct {
		Clusters []dedup.PerceptualCluster
		Files    map[int64]db.FileRecord
	}
	if err := json.Unmarshal(api("GET", "/media/similar?type=image&max_distance=8"), &similar); err != nil || len(similar.Clusters) == 0 {
		t.Fatalf("missing image cluster: %v", err)
	}
	for _, group := range similar.Clusters {
		for _, id := range append([]int64{group.AnchorFileID}, group.FileIDs...) {
			if file := similar.Files[id]; file.ID != id || file.Filename != "photo.png" {
				t.Fatalf("missing cluster file %d: %+v", id, file)
			}
		}
	}
	var file db.FileRecord
	id := similar.Clusters[0].AnchorFileID
	if err := json.Unmarshal(api("GET", fmt.Sprintf("/files/%d", id)), &file); err != nil || file.ID != id || file.Filename != "photo.png" {
		t.Fatalf("unexpected file: %+v, %v", file, err)
	}
	for _, invalid := range []string{"0", "-1", "abc"} {
		request("GET", "/api/v1/files/"+invalid, nil, 400)
	}
	if b := request("GET", "/api/v1/files/9999999", nil, 404); !bytes.Contains(b, []byte("file not found")) {
		t.Fatalf("unexpected missing file response: %s", b)
	}
	st, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	put(target, "modified")
	if err = os.Chtimes(target, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	api("POST", "/integrity/scrub")
	var events struct {
		Events []health.BitRotEvent
		Files  map[int64]db.FileRecord
	}
	if err := json.Unmarshal(api("GET", "/integrity/bitrot?status=open"), &events); err != nil || len(events.Events) != 1 {
		t.Fatalf("events %+v, %v", events, err)
	}
	if file := events.Files[events.Events[0].FileID]; file.Filename != "needle.txt" {
		t.Fatalf("missing open bitrot file: %+v", file)
	}
	api("POST", fmt.Sprintf("/integrity/bitrot/%d/heal", events.Events[0].ID))
	events.Files = nil
	events.Events = nil
	if err := json.Unmarshal(api("GET", "/integrity/bitrot?status=healed"), &events); err != nil || len(events.Events) != 1 || events.Events[0].HealedFromFileID == nil {
		t.Fatalf("healed events %+v, %v", events, err)
	}
	for _, id := range []int64{events.Events[0].FileID, *events.Events[0].HealedFromFileID} {
		if file := events.Files[id]; file.ID != id || file.Filename != "needle.txt" {
			t.Fatalf("missing bitrot file %d: %+v", id, file)
		}
	}
	b, err := os.ReadFile(target)
	if err != nil || string(b) != "original" {
		t.Fatal("heal did not restore bytes")
	}
	api("POST", "/integrity/inspect")
	api("GET", "/integrity/issues")
	api("GET", "/analytics/treemap")
	var tree analytics.TreemapNode
	if err := json.Unmarshal(api("GET", "/analytics/treemap?root_path=test&max_depth=1"), &tree); err != nil || tree.Path != "/test" || len(tree.Children) != 2 {
		t.Fatalf("unexpected scoped tree: %+v, %v", tree, err)
	}
	for _, child := range tree.Children {
		if len(child.Children) != 0 {
			t.Fatalf("max_depth exceeded: %+v", child)
		}
	}
	for _, invalid := range []string{"", "0", "9", "abc"} {
		request("GET", "/api/v1/analytics/treemap?max_depth="+invalid, nil, 400)
	}
	api("POST", "/analytics/snapshots")
	api("GET", "/analytics/growth?window=7d")
	api("GET", "/analytics/tiers")
	for _, name := range strings.Fields("taog_search_files taog_storage_growth taog_reclaimable_summary taog_bitrot_status taog_storage_tiers") {
		args := object{}
		if name == "taog_search_files" {
			args["query"] = "needle"
		}
		b := request("POST", "/mcp", object{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": object{"name": name, "arguments": args}}, 200)
		var rpc struct {
			Result struct{ Content []struct{ Type, Text string } }
		}
		if err := json.Unmarshal(b, &rpc); err != nil || len(rpc.Result.Content) != 1 || rpc.Result.Content[0].Type != "text" || !json.Valid([]byte(rpc.Result.Content[0].Text)) {
			t.Fatalf("%s: %s", name, b)
		}
	}
}

type gatedScanner struct{ release chan struct{} }

func (g gatedScanner) Scan(ctx context.Context, _ scanner.ScanOptions, _ func(scanner.ScanProgress)) error {
	select {
	case <-g.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestAsyncScanConflictAndWebhook(t *testing.T) {
	received := make(chan string, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Event string }
		if r.Method != "POST" || r.Header.Get("Title") != "Taog scan_complete" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid webhook")
		}
		received <- body.Event
	}))
	defer hook.Close()
	t.Setenv("TAOG_WEBHOOK_URL", hook.URL)
	t.Setenv("TAOG_QUARANTINE_DIR", "")
	cfg := config.Load()
	if cfg.QuarantineDir != "./data/quarantine" || cfg.WebhookURL != hook.URL {
		t.Fatal("unexpected config")
	}
	s := newTestServer(t)
	s.cfg.WebhookURL = cfg.WebhookURL
	g := gatedScanner{make(chan struct{})}
	s.scanner = g
	post := func(path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return w
	}
	if w := post("/api/v1/sources", `{"name":"test","host":"local","root_path":"."}`); w.Code != 201 {
		t.Fatal(w.Body)
	}
	if w := post("/api/v1/sources/1/scan", ""); w.Code != 202 {
		t.Fatal(w.Code)
	}
	conflict := post("/api/v1/sources/1/scan?sync=true", "")
	close(g.release)
	if conflict.Code != 409 {
		t.Fatal(conflict.Code)
	}
	select {
	case ev := <-received:
		if ev != "scan_complete" {
			t.Fatal(ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing webhook")
	}
}
