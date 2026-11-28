package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/remediate"
	"lukechampine.com/blake3"
)

func TestRemediationHTTP(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	q := s.cfg.QuarantineDir
	root := t.TempDir()
	source, err := s.store.CreateSource(ctx, db.CreateSourceInput{Name: "library", Host: "local", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	add := func(name string) int64 {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		id, err := s.store.UpsertFile(ctx, db.FileRecord{SourceID: source.ID, RelPath: name, Filename: name, SizeBytes: st.Size(), MtimeNS: st.ModTime().UnixNano(), Blake3Hash: fmt.Sprintf("%x", blake3.Sum256(data.Bytes()))})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	keep := add("original.png")
	dup := add("duplicate.png")
	call := func(method, path string, in any, status int, out any) {
		t.Helper()
		body, err := json.Marshal(in)
		if raw, ok := in.(string); ok {
			body = []byte(raw)
		}
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(body)))
		if w.Code != status || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var protection db.ProtectedPathRecord
	call("POST", "/protected-paths", "{", 400, nil)
	call("POST", "/protected-paths", object{"path_prefix": root}, 201, &protection)
	call("POST", "/protected-paths", object{"path_prefix": root}, 409, nil)
	var paths struct {
		Paths []db.ProtectedPathRecord `json:"protected_paths"`
	}
	call("GET", "/protected-paths", nil, 200, &paths)
	if len(paths.Paths) != 1 || paths.Paths[0] != protection {
		t.Fatal(paths)
	}
	run := func(mode string, id int64, dry bool, want remediate.ItemStatus) remediate.ExecuteReport {
		t.Helper()
		var report remediate.ExecuteReport
		call("POST", "/remediate", object{"mode": mode, "target_file_ids": []int64{id}, "keep_file_id": keep, "dry_run": dry}, 200, &report)
		if len(report.Results) != 1 || report.Results[0].Status != want {
			t.Fatalf("%+v", report)
		}
		return report
	}
	for _, m := range []string{"delete", "quarantine"} {
		run(m, dup, false, remediate.StatusSkipped)
	}
	path := fmt.Sprintf("/protected-paths/%d", protection.ID)
	call("DELETE", path, nil, 200, nil)
	call("DELETE", path, nil, 404, nil)
	var tag db.TagRecord
	call("POST", "/tags", object{"name": "#keep-forever"}, 201, &tag)
	call("POST", "/tags", object{"name": "#KEEP-FOREVER"}, 409, nil)
	var tags struct{ Tags []db.TagRecord }
	call("GET", "/tags", nil, 200, &tags)
	if len(tags.Tags) != 1 || tags.Tags[0] != tag {
		t.Fatal(tags)
	}
	fileTags := fmt.Sprintf("/files/%d/tags", dup)
	attachment := object{"tag_id": tag.ID}
	call("POST", fileTags, attachment, 200, nil)
	call("GET", fileTags, nil, 200, &tags)
	if len(tags.Tags) != 1 || tags.Tags[0] != tag {
		t.Fatal(tags)
	}
	for _, m := range []string{"delete", "quarantine", "hardlink", "symlink"} {
		run(m, dup, false, remediate.StatusSkipped)
	}
	call("DELETE", fmt.Sprintf("%s/%d", fileTags, tag.ID), nil, 200, nil)
	call("GET", fileTags, nil, 200, &tags)
	if len(tags.Tags) != 0 {
		t.Fatal(tags)
	}
	call("POST", fileTags, object{"tag_id": 9999}, 404, nil)
	call("POST", "/files/9999/tags", attachment, 404, nil)
	call("GET", "/files/9999/tags", nil, 404, nil)
	call("DELETE", fileTags+"/9999", nil, 404, nil)
	path = fmt.Sprintf("/tags/%d", tag.ID)
	call("DELETE", path, nil, 200, nil)
	call("DELETE", path, nil, 404, nil)
	ts := httptest.NewServer(s)
	defer ts.Close()
	client := http.Client{Timeout: 10 * time.Second}
	stream, err := client.Get(ts.URL + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	reader := bufio.NewScanner(stream.Body)
	event := func(name string) {
		t.Helper()
		for reader.Scan() {
			if reader.Text() == "event: "+name {
				return
			}
		}
		t.Fatalf("missing event %s: %v", name, reader.Err())
	}
	run("quarantine", dup, true, remediate.StatusPlanned)
	event("remediation_dry_run")
	original := filepath.Join(root, "duplicate.png")
	if _, err := os.Stat(original); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.GetFileByID(ctx, dup); err != nil {
		t.Fatal(err)
	}
	report := run("quarantine", dup, false, remediate.StatusSucceeded)
	event("remediation_complete")
	dest := report.Results[0].Destination
	rel, err := filepath.Rel(q, dest)
	if err != nil || !filepath.IsLocal(rel) || report.BytesReclaimed != int64(data.Len()) {
		t.Fatal(report, err)
	}
	moved, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(moved, data.Bytes()) {
		t.Fatal("quarantine copy", err)
	}
	if _, err := os.Stat(original); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("source still present", err)
	}
	if _, err := s.store.GetFileByID(ctx, dup); !errors.Is(err, db.ErrFileNotFound) {
		t.Fatal("index after move", err)
	}
	run("delete", add("remove.png"), false, remediate.StatusSucceeded)
	id := add("rename.bin")
	run("fix_extension", id, false, remediate.StatusSucceeded)
	row, err := s.store.GetFileByID(ctx, id)
	if err != nil || row.RelPath != "rename.png" {
		t.Fatal(row, err)
	}
	if _, err := os.Stat(filepath.Join(root, row.RelPath)); err != nil {
		t.Fatal(err)
	}
	call("POST", "/remediate", object{"mode": "unknown", "target_file_ids": []int64{keep}}, 400, nil)
	damagedID := add("damaged.png")
	damagedPath := filepath.Join(root, "damaged.png")
	indexed, err := os.Stat(damagedPath)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Clone(data.Bytes())
	corrupt[0] ^= 1
	if err := os.WriteFile(damagedPath, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(damagedPath, indexed.ModTime(), indexed.ModTime()); err != nil {
		t.Fatal(err)
	}
	incident, err := s.store.CreateBitRotEvent(ctx, damagedID, fmt.Sprintf("%x", blake3.Sum256(data.Bytes())), fmt.Sprintf("%x", blake3.Sum256(corrupt)))
	if err != nil {
		t.Fatal(err)
	}
	var heal remediate.ExecuteReport
	call("POST", "/remediate", object{"mode": "heal_bitrot", "bitrot_event_ids": []int64{incident.ID}}, 200, &heal)
	restored, err := os.ReadFile(damagedPath)
	if err != nil || heal.Succeeded != 1 || !bytes.Equal(restored, data.Bytes()) {
		t.Fatal(heal, err)
	}
}
