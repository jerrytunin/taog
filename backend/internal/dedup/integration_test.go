package dedup

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/scanner"
)

// integrationBytes returns n deterministic pseudo-random bytes for a seed.
func integrationBytes(seed int64, n int) []byte {
	b := make([]byte, n)
	_, _ = rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// integrationPattern renders a resolution-independent pattern (soft blobs on a diagonal
// gradient) so a downscaled, re-encoded copy keeps the same perceptual hash.
func integrationPattern(size int, variant int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)/float64(size), float64(y)/float64(size)
			var v float64
			if variant == 0 {
				v = 0.5*fx + 0.3*fy + 0.45*math.Exp(-((fx-0.3)*(fx-0.3)+(fy-0.3)*(fy-0.3))/0.02)
			} else {
				v = 1.0 - fx*0.8 + 0.5*math.Sin(fy*18) + 0.4*math.Exp(-((fx-0.75)*(fx-0.75)+(fy-0.7)*(fy-0.7))/0.01)
			}
			g := uint8(math.Max(0, math.Min(1, v)) * 255)
			img.Set(x, y, color.RGBA{R: g, G: g, B: g, A: 255})
		}
	}
	return img
}

func downscale(src *image.RGBA, size int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	ratio := src.Bounds().Dx() / size
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, n uint32
			for dy := 0; dy < ratio; dy++ {
				for dx := 0; dx < ratio; dx++ {
					c := src.RGBAAt(x*ratio+dx, y*ratio+dy)
					r += uint32(c.R)
					g += uint32(c.G)
					b += uint32(c.B)
					n++
				}
			}
			dst.SetRGBA(x, y, color.RGBA{R: uint8(r / n), G: uint8(g / n), B: uint8(b / n), A: 255})
		}
	}
	return dst
}

func TestDedupPipelineIntegration(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(filepath.Join(t.TempDir(), "dedup-int.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	root := filepath.Join(t.TempDir(), "mount")
	thumbDir := filepath.Join(t.TempDir(), "thumbs")
	write := func(rel string, data []byte) string {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// 1) exact duplicates (>8 KB, different paths).
	dupData := integrationBytes(1, 12*1024)
	write("dups/alpha.bin", dupData)
	write("elsewhere/beta.bin", dupData)

	// 2) hardlinked pair (same inode, different names).
	hlOrig := write("hl/original.bin", integrationBytes(2, 20*1024))
	if err := os.Link(hlOrig, filepath.Join(root, "hl", "linked.bin")); err != nil {
		t.Skipf("os.Link unsupported on this filesystem: %v", err)
	}

	// 3) cloned subfolder trees.
	for _, c := range []string{"clone_a", "clone_b"} {
		write(c+"/nested/one.bin", integrationBytes(3, 9*1024))
		write(c+"/nested/two.bin", integrationBytes(4, 10*1024))
		write(c+"/top.bin", integrationBytes(5, 11*1024))
	}

	// 4) visually similar images (+ one unrelated image).
	big := integrationPattern(256, 0)
	var pngBuf, jpgBuf, otherBuf bytes.Buffer
	if err := png.Encode(&pngBuf, big); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpgBuf, downscale(big, 128), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&otherBuf, integrationPattern(256, 1)); err != nil {
		t.Fatal(err)
	}
	write("pics/original.png", pngBuf.Bytes())
	write("pics/resized.jpg", jpgBuf.Bytes())
	write("pics/unrelated.png", otherBuf.Bytes())

	src, err := store.CreateSource(ctx, db.CreateSourceInput{Name: "dedup-int", Host: "h", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}

	// --- Scan ---
	var last scanner.ScanProgress
	engine := scanner.NewDefaultEngine(store, thumbDir, 2)
	if err := engine.Scan(ctx, scanner.ScanOptions{SourceID: src.ID}, func(p scanner.ScanProgress) { last = p }); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	const wantFiles = 2 + 2 + 6 + 3
	if last.FilesIndexed != wantFiles || last.Errors != 0 {
		t.Fatalf("scan indexed=%d errors=%d, want %d/0", last.FilesIndexed, last.Errors, wantFiles)
	}

	hits, err := store.ListFileFingerprints(ctx, src.ID)
	if err != nil || len(hits) != wantFiles {
		t.Fatalf("ListFileFingerprints: %d rows, err=%v", len(hits), err)
	}

	// Hardlink identity must be captured by the scanner (device_id + inode, incl. Windows).
	exact := NewExactEngine(store, 2)
	rep, err := exact.Run(ctx, src.ID)
	if err != nil {
		t.Fatalf("ExactEngine.Run: %v", err)
	}

	findGroup := func(rels ...string) *ExactGroup {
		for i := range rep.Groups {
			g := &rep.Groups[i]
			got := map[string]bool{}
			for _, f := range g.Files {
				got[f.RelPath] = true
			}
			ok := len(got) == len(rels)
			for _, r := range rels {
				ok = ok && got[r]
			}
			if ok {
				return g
			}
		}
		return nil
	}

	// Exact duplicate group: 2 physical copies, 1 file's worth wasted.
	dg := findGroup("dups/alpha.bin", "elsewhere/beta.bin")
	if dg == nil {
		t.Fatalf("exact duplicate group alpha/beta not found in %d groups", len(rep.Groups))
	}
	if dg.AlreadyHardlinked || dg.PhysicalCopies != 2 || dg.WastedBytes != int64(len(dupData)) || dg.SizeBytes != int64(len(dupData)) {
		t.Fatalf("alpha/beta group: hardlinked=%v copies=%d wasted=%d size=%d, want false/2/%d/%d",
			dg.AlreadyHardlinked, dg.PhysicalCopies, dg.WastedBytes, dg.SizeBytes, len(dupData), len(dupData))
	}

	// Hardlink pair: already hardlinked, zero wasted bytes.
	hg := findGroup("hl/original.bin", "hl/linked.bin")
	if hg == nil {
		t.Fatalf("hardlink group not found in %d groups", len(rep.Groups))
	}
	if !hg.AlreadyHardlinked || hg.WastedBytes != 0 || hg.PhysicalCopies != 1 {
		t.Fatalf("hardlink group: already=%v wasted=%d copies=%d (files: %+v), want true/0/1",
			hg.AlreadyHardlinked, hg.WastedBytes, hg.PhysicalCopies, hg.Files)
	}
	if hg.Files[0].Inode == 0 || hg.Files[0].Inode != hg.Files[1].Inode || hg.Files[0].DeviceID != hg.Files[1].DeviceID {
		t.Fatalf("scanner did not record identical (device_id, inode) for hardlinks: %+v", hg.Files)
	}
	if rep.HardlinkOnlyGroups < 1 {
		t.Fatalf("HardlinkOnlyGroups=%d, want >= 1", rep.HardlinkOnlyGroups)
	}
	// The hardlink must contribute nothing to total waste; the clone files (3 pairs) and
	// alpha/beta do.
	wantWaste := int64(len(dupData)) + 9*1024 + 10*1024 + 11*1024
	if rep.TotalWastedBytes != wantWaste {
		t.Fatalf("TotalWastedBytes=%d, want %d", rep.TotalWastedBytes, wantWaste)
	}

	// --- Folder clones ---
	fe := NewFolderEngine(store)
	if n, err := fe.BuildMerkleTrees(ctx, src.ID); err != nil || n == 0 {
		t.Fatalf("BuildMerkleTrees: n=%d err=%v", n, err)
	}
	groups, err := fe.FindFolderCloneGroups(ctx)
	if err != nil {
		t.Fatalf("FindFolderCloneGroups: %v", err)
	}
	var clone *FolderCloneGroup
	for i := range groups {
		g := &groups[i]
		if len(g.Members) == 2 && g.Members[0].DirPath == "clone_a" && g.Members[1].DirPath == "clone_b" {
			clone = g
		}
		// Nested subfolders are collapsed into their cloned parent.
		for _, m := range g.Members {
			if m.DirPath == "clone_a/nested" || m.DirPath == "clone_b/nested" {
				t.Fatalf("nested clone %q was not collapsed into the top-level clone", m.DirPath)
			}
		}
	}
	if clone == nil {
		t.Fatalf("top-level clone_a/clone_b folder clone not found in %+v", groups)
	}
	if clone.FileCount != 3 || clone.TotalBytes != (9+10+11)*1024 {
		t.Fatalf("clone group: files=%d bytes=%d, want 3/%d", clone.FileCount, clone.TotalBytes, (9+10+11)*1024)
	}
	flat, err := fe.FindFolderClones(ctx)
	if err != nil || len(flat) != len(groups) {
		t.Fatalf("FindFolderClones: %d groups (want %d), err=%v", len(flat), len(groups), err)
	}

	// --- Perceptual ---
	pe := NewPerceptualEngine(store, &scanner.OSCmdRunner{}, 2)
	indexed, _, err := pe.IndexMediaHashes(ctx, src.ID)
	if err != nil || indexed != 3 {
		t.Fatalf("IndexMediaHashes: indexed=%d err=%v, want 3", indexed, err)
	}
	clusters, err := pe.FindSimilarMedia(ctx, "image", src.ID, 8)
	if err != nil {
		t.Fatalf("FindSimilarMedia: %v", err)
	}
	idOf := func(rel string) int64 {
		t.Helper()
		recs, err := store.SearchFiles(ctx, filepath.Base(rel), 20)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range recs {
			if r.RelPath == rel {
				return r.ID
			}
		}
		t.Fatalf("file %q not found", rel)
		return 0
	}
	origID, resizedID, otherID := idOf("pics/original.png"), idOf("pics/resized.jpg"), idOf("pics/unrelated.png")
	var found bool
	for _, c := range clusters {
		has := map[int64]bool{}
		for _, id := range c.FileIDs {
			has[id] = true
		}
		if has[origID] && has[resizedID] {
			found = true
			if has[otherID] {
				t.Fatalf("unrelated image clustered with original: %+v", c)
			}
			if c.HammingDistance > 8 || c.MediaType != "image" {
				t.Fatalf("cluster hamming=%d type=%q, want <=8/image", c.HammingDistance, c.MediaType)
			}
		}
	}
	if !found {
		t.Fatalf("original.png and resized.jpg did not cluster together: %+v", clusters)
	}
}
