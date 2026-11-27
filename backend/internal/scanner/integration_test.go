package scanner

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/jerrytunin/taog/internal/db"
)

func integrationSearch(t *testing.T, store *db.Store, query, wantRel string) db.FileRecord {
	t.Helper()
	hits, err := store.SearchFiles(context.Background(), query, 20)
	if err != nil {
		t.Fatalf("SearchFiles(%q): %v", query, err)
	}
	for _, h := range hits {
		if h.RelPath == wantRel {
			return h
		}
	}
	t.Fatalf("SearchFiles(%q): %q not found in %d hits", query, wantRel, len(hits))
	return db.FileRecord{}
}

func integrationGradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	return img
}

func TestDefaultEngineEndToEnd(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "e2e.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	root := filepath.Join(t.TempDir(), "mount")
	thumbDir := filepath.Join(t.TempDir(), "thumbs")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel string, data []byte) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1) text/go source
	write("src/notes.txt", []byte("meeting notes about the zebrafinch migration project\n"))
	// 2) zip with inner entry names
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for _, name := range []string{"docs/quokkaledger.md", "docs/readme.md"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	write("archives/bundle.zip", zbuf.Bytes())
	// 3) subtitle file
	write("media/movie.srt", []byte("1\n00:00:01,000 --> 00:00:03,000\nThe pangolin whispers at midnight\n\n2\n00:00:04,000 --> 00:00:06,000\nSecond line here\n"))
	// 4) real PNG -> WebP thumbnail
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, integrationGradient(640, 480)); err != nil {
		t.Fatal(err)
	}
	write("pics/sunrise.png", pngBuf.Bytes())
	// 5) JPEG stored as fake.png
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, integrationGradient(200, 100), nil); err != nil {
		t.Fatal(err)
	}
	write("pics/fake.png", jpgBuf.Bytes())
	// 6) truncated PNG
	write("pics/brokenimg.png", pngBuf.Bytes()[:60])

	src, err := store.CreateSource(context.Background(), db.CreateSourceInput{
		Name: "e2e", Host: "h", RootPath: root,
	})
	if err != nil {
		t.Fatal(err)
	}

	engine := NewDefaultEngine(store, thumbDir, 2)
	opts := ScanOptions{SourceID: src.ID, Thumbnails: true}
	scan := func() ScanProgress {
		t.Helper()
		var last ScanProgress
		if err := engine.Scan(context.Background(), opts, func(p ScanProgress) { last = p }); err != nil {
			t.Fatalf("Scan: %v", err)
		}
		return last
	}

	p1 := scan()
	if p1.FilesIndexed != 6 || p1.FilesSkipped != 0 {
		t.Fatalf("first scan: indexed=%d skipped=%d, want 6/0 (errors=%d)", p1.FilesIndexed, p1.FilesSkipped, p1.Errors)
	}

	// FTS over text, archive entries and subtitle dialogue.
	integrationSearch(t, store, "zebrafinch", "src/notes.txt")
	integrationSearch(t, store, "quokkaledger", "archives/bundle.zip")
	sub := integrationSearch(t, store, "pangolin", "media/movie.srt")
	if bytes.Contains([]byte(sub.ExtractedText), []byte("-->")) || bytes.Contains([]byte(sub.ExtractedText), []byte("00:00")) {
		t.Fatalf("subtitle timestamps not stripped: %q", sub.ExtractedText)
	}

	// WebP thumbnail on disk + persisted.
	sun := integrationSearch(t, store, "sunrise", "pics/sunrise.png")
	if sun.ThumbPath == "" {
		t.Fatal("sunrise.png: thumb_path not persisted")
	}
	thumb, err := os.ReadFile(filepath.Join(thumbDir, filepath.FromSlash(sun.ThumbPath)))
	if err != nil {
		t.Fatalf("read thumb: %v", err)
	}
	if len(thumb) < 12 || string(thumb[0:4]) != "RIFF" || string(thumb[8:12]) != "WEBP" {
		t.Fatalf("thumb is not RIFF/WEBP: % x", thumb[:min(12, len(thumb))])
	}
	if sun.ExtMismatch || sun.IsCorrupt {
		t.Fatalf("sunrise.png unexpectedly flagged: mismatch=%v corrupt=%v", sun.ExtMismatch, sun.IsCorrupt)
	}

	// Misnamed JPEG.
	fake := integrationSearch(t, store, "fake", "pics/fake.png")
	if fake.MagicMime != "image/jpeg" || !fake.ExtMismatch {
		t.Fatalf("fake.png: magic_mime=%q ext_mismatch=%v, want image/jpeg/true", fake.MagicMime, fake.ExtMismatch)
	}

	// Corrupt PNG.
	broken := integrationSearch(t, store, "brokenimg", "pics/brokenimg.png")
	if !broken.IsCorrupt {
		t.Fatalf("brokenimg.png: is_corrupt=false (magic_mime=%q)", broken.MagicMime)
	}

	// Second scan skips everything.
	p2 := scan()
	if p2.FilesSkipped != 6 || p2.FilesIndexed != 0 {
		t.Fatalf("second scan: skipped=%d indexed=%d, want 6/0", p2.FilesSkipped, p2.FilesIndexed)
	}
}
