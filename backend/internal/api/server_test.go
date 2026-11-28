package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/jerrytunin/taog/internal/config"
	"github.com/jerrytunin/taog/internal/db"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "api_test.db"))
	if err != nil {
		t.Fatalf("db.Open() failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return NewServer(config.Config{CORSOrigin: "*", QuarantineDir: t.TempDir()}, store)
}

func TestHealthAndStatsEndpoints(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /health, got %d: %s", rec.Code, rec.Body.String())
	}
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health failed: %v", err)
	}
	if health["status"] != "ok" || health["service"] != "taog" || health["db"] != "wal" {
		t.Fatalf("unexpected health response: %+v", health)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /stats, got %d", rec.Code)
	}
	var stats db.Stats
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode stats failed: %v", err)
	}
	if stats.SourceCount != 0 || stats.FileCount != 0 {
		t.Fatalf("expected empty stats initially, got %+v", stats)
	}
}

func TestSourcesCRUD(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)

	// Validation failure returns 400
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(`{"name":"incomplete"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing fields, got %d", rec.Code)
	}

	// Valid creation returns 201
	body := `{"name":"nas-media","host":"unraid.lan","root_path":"/mnt/nas","io_concurrency":4,"cron_schedule":"0 3 * * *"}`
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on create source, got %d: %s", rec.Code, rec.Body.String())
	}

	// Duplicate returns 409
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(body)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate source, got %d", rec.Code)
	}

	// List returns the created source
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/sources", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on list sources, got %d", rec.Code)
	}
	var listed struct {
		Sources []db.Source `json:"sources"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list failed: %v", err)
	}
	if len(listed.Sources) != 1 || listed.Sources[0].Name != "nas-media" {
		t.Fatalf("unexpected listed sources: %+v", listed.Sources)
	}
}

func TestMCPToolsList(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /mcp, got %d", rec.Code)
	}

	var resp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode mcp response failed: %v", err)
	}
	if len(resp.Result.Tools) != 5 {
		t.Fatalf("expected 5 MCP tools, got %d", len(resp.Result.Tools))
	}
}
