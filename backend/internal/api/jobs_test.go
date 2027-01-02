package api

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAsyncEngineJobsAndScanCancel(t *testing.T) {
	s := newTestServer(t)
	ts := httptest.NewServer(s)
	defer ts.Close()
	client := &http.Client{Timeout: 10 * time.Second}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/sources", strings.NewReader(`{"name":"jobs-src","host":"local","root_path":`+jsonQuote(root)+`}`))
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("create source: %v %v", resp, err)
	}
	resp.Body.Close()

	// Subscribe to SSE to observe job_started and job_complete.
	stream, err := client.Get(ts.URL + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()

	// Async engine job returns 202 and completes.
	resp, err = client.Post(ts.URL+"/api/v1/dedup/exact/run?async=true", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("async dedup status: %v %v", resp, err)
	}
	var started struct{ Job Job }
	if err := json.NewDecoder(resp.Body).Decode(&started); err != nil || started.Job.ID == "" || started.Job.Kind != "dedup_exact" {
		t.Fatalf("decode async job: %+v %v", started, err)
	}
	resp.Body.Close()

	reader := bufio.NewScanner(stream.Body)
	sawStarted, sawComplete := false, false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && reader.Scan() {
		line := reader.Text()
		if line == "event: job_started" {
			sawStarted = true
		}
		if line == "event: job_complete" {
			sawComplete = true
			break
		}
	}
	if !sawStarted || !sawComplete {
		t.Fatalf("missing job SSE events: started=%v complete=%v", sawStarted, sawComplete)
	}

	resp, err = client.Get(ts.URL + "/api/v1/jobs")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("list jobs: %v %v", resp, err)
	}
	var listed struct{ Jobs []Job }
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil || len(listed.Jobs) == 0 || listed.Jobs[0].Status != JobStatusCompleted {
		t.Fatalf("unexpected jobs list: %+v %v", listed, err)
	}
	resp.Body.Close()

	// Cancel a gated running scan cleanly via DELETE /api/v1/sources/1/scan.
	s.scanner = gatedScanner{release: make(chan struct{})}
	resp, err = client.Post(ts.URL+"/api/v1/sources/1/scan", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("start scan: %v %v", resp, err)
	}
	resp.Body.Close()

	delReq, _ := http.NewRequest("DELETE", ts.URL+"/api/v1/sources/1/scan", nil)
	resp, err = client.Do(delReq)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("cancel scan: %v %v", resp, err)
	}
	resp.Body.Close()

	// Wait briefly for job to transition to cancelled.
	cancelled := false
	for i := 0; i < 40; i++ {
		resp, err = client.Get(ts.URL + "/api/v1/jobs")
		if err != nil {
			t.Fatal(err)
		}
		listed.Jobs = nil
		_ = json.NewDecoder(resp.Body).Decode(&listed)
		resp.Body.Close()
		for _, j := range listed.Jobs {
			if j.Kind == "scan" && j.Status == JobStatusCancelled {
				cancelled = true
				break
			}
		}
		if cancelled {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !cancelled {
		t.Fatalf("expected scan job to reach cancelled state, got %+v", listed.Jobs)
	}

	// Search validation checks.
	for _, bad := range []string{
		"/api/v1/search",
		"/api/v1/search?q=a&scope=bogus",
		"/api/v1/search?q=a&offset=-1",
		"/api/v1/search?q=a&min_size=-5",
	} {
		resp, err = client.Get(ts.URL + bad)
		if err != nil || resp.StatusCode != 400 {
			t.Fatalf("%s: expected 400, got %v %v", bad, resp, err)
		}
		resp.Body.Close()
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
