package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jerrytunin/taog/internal/config"
	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/scanner"
)

func TestParseCronSchedule(t *testing.T) {
	t.Parallel()
	cases := []struct {
		expr string
		at   time.Time
		want bool
	}{
		{"0 2 * * *", time.Date(2027, 1, 2, 2, 0, 0, 0, time.UTC), true},
		{"0 2 * * *", time.Date(2027, 1, 2, 2, 1, 0, 0, time.UTC), false},
		{"*/15 9-17 * * 1-5", time.Date(2027, 1, 4, 9, 30, 0, 0, time.UTC), true},  // Monday
		{"*/15 9-17 * * 1-5", time.Date(2027, 1, 3, 9, 30, 0, 0, time.UTC), false}, // Sunday
		{"0 0 * * 7", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC), true},           // 7 == Sunday
		{"0 0 15 * 5", time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), true},         // DOM matches (Wednesday)
		{"0 0 15 * 5", time.Date(2027, 1, 8, 0, 0, 0, 0, time.UTC), true},          // DOW matches (Friday)
		{"0 0 15 * 5", time.Date(2027, 1, 7, 0, 0, 0, 0, time.UTC), false},
		{"@daily", time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), true},
		{"@hourly", time.Date(2027, 1, 2, 5, 0, 0, 0, time.UTC), true},
		{"@weekly", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC), true},
		{"@monthly", time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC), true},
		{"@yearly", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), true},
		{"10-20/5 * * * *", time.Date(2027, 1, 1, 0, 15, 0, 0, time.UTC), true},
		{"10-20/5 * * * *", time.Date(2027, 1, 1, 0, 25, 0, 0, time.UTC), false},
	}
	for _, tc := range cases {
		sched, err := ParseCronSchedule(tc.expr)
		if err != nil {
			t.Fatalf("ParseCronSchedule(%q) failed: %v", tc.expr, err)
		}
		if got := sched.Matches(tc.at); got != tc.want {
			t.Fatalf("schedule %q at %v = %v, want %v", tc.expr, tc.at, got, tc.want)
		}
	}
	for _, bad := range []string{"", "* * *", "60 * * * *", "* 24 * * *", "*/0 * * * *", "5-2 * * * *", "1,,2 * * * *", "abc * * * *"} {
		if _, err := ParseCronSchedule(bad); err == nil {
			t.Fatalf("expected error for invalid cron %q", bad)
		}
	}
}

type noopScanner struct {
	started chan int64
}

func (n noopScanner) Scan(_ context.Context, opts scanner.ScanOptions, _ func(scanner.ScanProgress)) error {
	select {
	case n.started <- opts.SourceID:
	default:
	}
	return nil
}

func TestSchedulerTickAndSourceCRUDAndAPIKey(t *testing.T) {
	s := newTestServer(t)
	s.cfg.APIKey = "secret-key"
	started := make(chan int64, 4)
	s.scanner = noopScanner{started: started}

	do := func(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}

	// Health stays open and reports auth_required=true.
	hw := do(http.MethodGet, "/api/v1/health", "", nil)
	if hw.Code != http.StatusOK || !bytes.Contains(hw.Body.Bytes(), []byte(`"auth_required":true`)) {
		t.Fatalf("unexpected health response: %d %s", hw.Code, hw.Body.String())
	}

	// GET reads stay open; mutating routes and /mcp require auth.
	if w := do(http.MethodGet, "/api/v1/sources", "", nil); w.Code != http.StatusOK {
		t.Fatalf("expected GET /sources open, got %d", w.Code)
	}
	if w := do(http.MethodPost, "/api/v1/sources", `{"name":"a","host":"h","root_path":"/r"}`, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on POST /sources, got %d", w.Code)
	}
	if w := do(http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /mcp without key, got %d", w.Code)
	}
	if w := do(http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, map[string]string{"X-API-Key": "secret-key"}); w.Code != http.StatusOK {
		t.Fatalf("expected 200 on /mcp with X-API-Key, got %d", w.Code)
	}

	auth := map[string]string{"Authorization": "Bearer secret-key"}

	// Invalid cron_schedule rejected on create.
	if w := do(http.MethodPost, "/api/v1/sources", `{"name":"bad","host":"h","root_path":"/r","cron_schedule":"nope"}`, auth); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid cron, got %d %s", w.Code, w.Body.String())
	}

	// Create two sources (one enabled @ 02:00, one disabled @ 02:00).
	cw1 := do(http.MethodPost, "/api/v1/sources", `{"name":"s1","host":"h","root_path":"/r1","cron_schedule":"0 2 * * *"}`, auth)
	if cw1.Code != http.StatusCreated {
		t.Fatalf("create s1 failed: %d %s", cw1.Code, cw1.Body.String())
	}
	var s1 db.Source
	_ = json.Unmarshal(cw1.Body.Bytes(), &s1)

	cw2 := do(http.MethodPost, "/api/v1/sources", `{"name":"s2","host":"h","root_path":"/r2","cron_schedule":"0 2 * * *"}`, auth)
	var s2 db.Source
	_ = json.Unmarshal(cw2.Body.Bytes(), &s2)

	// PATCH disables s2 and updates concurrency on s1.
	if w := do(http.MethodPatch, "/api/v1/sources/2", `{"enabled":false}`, auth); w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"enabled":false`)) {
		t.Fatalf("patch s2 failed: %d %s", w.Code, w.Body.String())
	}
	if w := do(http.MethodPatch, "/api/v1/sources/1", `{"io_concurrency":6}`, auth); w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"io_concurrency":6`)) {
		t.Fatalf("patch s1 failed: %d %s", w.Code, w.Body.String())
	}
	if w := do(http.MethodPatch, "/api/v1/sources/1", `{"io_concurrency":0}`, auth); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for io_concurrency=0, got %d", w.Code)
	}

	// TickScheduler fires s1 once at 02:00 UTC and deduplicates repeat ticks in the same minute.
	at := time.Date(2027, 1, 2, 2, 0, 10, 0, time.UTC)
	if n := s.TickScheduler(at); n != 1 {
		t.Fatalf("expected 1 cron trigger, got %d", n)
	}
	if n := s.TickScheduler(at.Add(20 * time.Second)); n != 0 {
		t.Fatalf("expected 0 duplicate triggers in same minute, got %d", n)
	}
	select {
	case id := <-started:
		if id != s1.ID {
			t.Fatalf("expected source %d started, got %d", s1.ID, id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("scheduled scan did not invoke scanner")
	}
	_ = s.Shutdown(2 * time.Second)

	// Seed a file on s2 and verify DELETE removes both files and source cleanly.
	if _, err := s.store.UpsertFile(t.Context(), db.FileRecord{SourceID: s2.ID, RelPath: "x.txt", Filename: "x.txt", Ext: "txt", SizeBytes: 12}); err != nil {
		t.Fatal(err)
	}
	if w := do(http.MethodDelete, "/api/v1/sources/2", "", auth); w.Code != http.StatusOK {
		t.Fatalf("delete s2 failed: %d %s", w.Code, w.Body.String())
	}
	if w := do(http.MethodDelete, "/api/v1/sources/2", "", auth); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting missing source, got %d", w.Code)
	}

	// Deleting a source while a job is running returns 409.
	gate := gatedScanner{release: make(chan struct{})}
	s2Srv := newTestServer(t)
	s2Srv.scanner = gate
	src, _ := s2Srv.store.CreateSource(t.Context(), db.CreateSourceInput{Name: "busy", Host: "h", RootPath: "."})
	scanReq := httptest.NewRequest(http.MethodPost, "/api/v1/sources/1/scan", nil)
	scanW := httptest.NewRecorder()
	s2Srv.ServeHTTP(scanW, scanReq)
	delW := httptest.NewRecorder()
	s2Srv.ServeHTTP(delW, httptest.NewRequest(http.MethodDelete, "/api/v1/sources/1", nil))
	close(gate.release)
	_ = s2Srv.Shutdown(2 * time.Second)
	if delW.Code != http.StatusConflict || src.ID != 1 {
		t.Fatalf("expected 409 deleting busy source, got %d %s", delW.Code, delW.Body.String())
	}

	// Ensure config.Load trims TAOG_API_KEY.
	t.Setenv("TAOG_API_KEY", "  abc123  ")
	if got := config.Load().APIKey; got != "abc123" {
		t.Fatalf("config.Load().APIKey = %q", got)
	}
}
