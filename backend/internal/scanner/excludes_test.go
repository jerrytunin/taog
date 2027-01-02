package scanner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jerrytunin/taog/internal/db"
)

func TestDefaultExcludesAndPruning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	store, err := db.Open(filepath.Join(t.TempDir(), "ex.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("keep/readme.txt", "kept content")
	write("node_modules/pkg/index.js", "skip me")
	write(".git/config", "skip me")
	write(".Trash-1000/expunged/old.txt", "skip me")
	write("keep/.DS_Store", "skip me")
	write("keep/.taog-heal-12345", "skip me")
	write("keep/.tmp-abc.webp", "skip me")

	src, err := store.CreateSource(ctx, db.CreateSourceInput{Name: "ex", Host: "local", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}

	// Pre-populate 600 stale rows under node_modules to verify multi-batch pruning.
	stale := make([]db.FileRecord, 0, 600)
	for i := 0; i < 600; i++ {
		stale = append(stale, db.FileRecord{
			SourceID: src.ID,
			RelPath:  fmt.Sprintf("node_modules/stale/f%04d.js", i),
			Filename: fmt.Sprintf("f%04d.js", i),
			Ext:      "js",
		})
	}
	if err := store.UpsertFilesBatch(ctx, stale); err != nil {
		t.Fatal(err)
	}

	engine := NewDefaultEngine(store, t.TempDir(), 2)
	var last ScanProgress
	if err := engine.Scan(ctx, ScanOptions{SourceID: src.ID}, func(p ScanProgress) { last = p }); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if last.FilesIndexed != 1 || last.FilesDeleted != 600 {
		t.Fatalf("got indexed=%d deleted=%d, want 1/600", last.FilesIndexed, last.FilesDeleted)
	}
	fps, err := store.ListFileFingerprints(ctx, src.ID)
	if err != nil || len(fps) != 1 {
		t.Fatalf("expected only keep/readme.txt, got %+v err=%v", fps, err)
	}
	if _, ok := fps["keep/readme.txt"]; !ok {
		t.Fatalf("missing keep/readme.txt in %+v", fps)
	}

	// "none" disables directory excludes (transient .taog-* files remain excluded).
	if err := engine.Scan(ctx, ScanOptions{SourceID: src.ID, ExcludePatterns: []string{"none"}}, func(p ScanProgress) { last = p }); err != nil {
		t.Fatalf("Scan none: %v", err)
	}
	fps, _ = store.ListFileFingerprints(ctx, src.ID)
	if _, ok := fps["node_modules/pkg/index.js"]; !ok {
		t.Fatalf("expected node_modules indexed when excludes=none, got %+v", fps)
	}
	if _, ok := fps["keep/.taog-heal-12345"]; ok {
		t.Fatalf("expected transient .taog-heal-* still skipped")
	}
}

func TestProtectFailedSubtrees(t *testing.T) {
	t.Parallel()
	known := map[string]db.FileFingerprint{
		"ok/a.txt":        {},
		"bad/sub/b.txt":   {},
		"bad/c.txt":       {},
		"bad2/d.txt":      {},
		"single-file.txt": {},
	}
	seen := map[string]struct{}{"ok/a.txt": {}}
	protectFailedSubtrees([]string{"bad", "single-file.txt"}, known, seen)
	for _, want := range []string{"ok/a.txt", "bad/sub/b.txt", "bad/c.txt", "single-file.txt"} {
		if _, ok := seen[want]; !ok {
			t.Fatalf("expected %q protected", want)
		}
	}
	if _, ok := seen["bad2/d.txt"]; ok {
		t.Fatalf("bad2/d.txt must not be protected by prefix 'bad'")
	}
}
