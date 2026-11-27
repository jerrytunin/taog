package scanner

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KarpelesLab/gowebp"
	_ "golang.org/x/image/webp"
)

func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 128, 255})
		}
	}
	return img
}

func encodeImg(t *testing.T, format string, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&buf, img)
	case "jpeg":
		err = jpeg.Encode(&buf, img, nil)
	case "gif":
		pal := image.NewPaletted(img.Bounds(), color.Palette{color.Black, color.White, color.RGBA{255, 0, 0, 255}})
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				pal.SetColorIndex(x, y, uint8((x/8+y/8)%3))
			}
		}
		err = gif.Encode(&buf, pal, nil)
	case "webp":
		err = gowebp.Encode(&buf, img, &gowebp.Options{Lossy: true, Quality: 80})
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeWebP(t *testing.T, path string) image.Config {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		t.Fatalf("bad RIFF/WEBP header: %q", data[:min(12, len(data))])
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "webp" {
		t.Fatalf("decode config: %v %q", err, format)
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("full decode: %v", err)
	}
	return cfg
}

func TestThumbResizeAllFormats(t *testing.T) {
	p := NewMediaPreviewer(&mockRunner{})
	dir := t.TempDir()
	cases := []struct {
		format, mime string
	}{
		{"png", "image/png"},
		{"jpeg", "image/jpeg"},
		{"gif", "image/gif"},
		{"webp", "image/webp"},
	}
	for i, c := range cases {
		src := writeTemp(t, "src."+c.format, encodeImg(t, c.format, gradient(1000, 500)))
		key := "ab" + string(rune('c'+i)) + "0123"
		rel, corrupt, err := p.Generate(context.Background(), src, c.mime, "."+c.format, dir, key)
		if err != nil || corrupt {
			t.Fatalf("%s: rel=%q corrupt=%v err=%v", c.format, rel, corrupt, err)
		}
		if rel != "ab/"+key+".webp" {
			t.Fatalf("%s: rel=%q", c.format, rel)
		}
		cfg := decodeWebP(t, filepath.Join(dir, filepath.FromSlash(rel)))
		if cfg.Width != 320 || cfg.Height != 160 {
			t.Fatalf("%s: dims %dx%d, want 320x160", c.format, cfg.Width, cfg.Height)
		}
	}
	// no leftover temp files
	ents, _ := os.ReadDir(filepath.Join(dir, "ab"))
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("leftover temp %s", e.Name())
		}
	}
}

func TestThumbPortraitAndNoUpscale(t *testing.T) {
	p := NewMediaPreviewer(&mockRunner{})
	dir := t.TempDir()
	src := writeTemp(t, "tall.png", encodeImg(t, "png", gradient(300, 900)))
	rel, corrupt, err := p.Generate(context.Background(), src, "image/png", ".png", dir, "deadbeef")
	if err != nil || corrupt {
		t.Fatal(rel, corrupt, err)
	}
	cfg := decodeWebP(t, filepath.Join(dir, filepath.FromSlash(rel)))
	if cfg.Width != 107 || cfg.Height != 320 {
		t.Fatalf("dims %dx%d", cfg.Width, cfg.Height)
	}

	small := writeTemp(t, "small.png", encodeImg(t, "png", gradient(100, 60)))
	rel, corrupt, err = p.Generate(context.Background(), small, "image/png", ".png", dir, "cafe0001")
	if err != nil || corrupt {
		t.Fatal(rel, corrupt, err)
	}
	cfg = decodeWebP(t, filepath.Join(dir, filepath.FromSlash(rel)))
	if cfg.Width != 100 || cfg.Height != 60 {
		t.Fatalf("upscaled/changed: %dx%d", cfg.Width, cfg.Height)
	}
}

func TestThumbCacheHit(t *testing.T) {
	p := NewMediaPreviewer(&mockRunner{})
	dir := t.TempDir()
	// Pre-existing non-empty cache file is returned without touching the source.
	existing := filepath.Join(dir, "ff", "ffee11.webp")
	os.MkdirAll(filepath.Dir(existing), 0o755)
	os.WriteFile(existing, []byte("cached"), 0o644)
	rel, corrupt, err := p.Generate(context.Background(), filepath.Join(dir, "missing.png"), "image/png", ".png", dir, "ffee11")
	if err != nil || corrupt || rel != "ff/ffee11.webp" {
		t.Fatalf("rel=%q corrupt=%v err=%v", rel, corrupt, err)
	}
	if b, _ := os.ReadFile(existing); string(b) != "cached" {
		t.Fatal("cache file rewritten")
	}

	// Empty cache file is regenerated.
	src := writeTemp(t, "s.png", encodeImg(t, "png", gradient(64, 64)))
	empty := filepath.Join(dir, "ee", "eeaa22.webp")
	os.MkdirAll(filepath.Dir(empty), 0o755)
	os.WriteFile(empty, nil, 0o644)
	rel, corrupt, err = p.Generate(context.Background(), src, "image/png", ".png", dir, "eeaa22")
	if err != nil || corrupt {
		t.Fatal(rel, corrupt, err)
	}
	decodeWebP(t, empty)
}

func TestThumbCorruptImage(t *testing.T) {
	p := NewMediaPreviewer(&mockRunner{})
	dir := t.TempDir()
	good := encodeImg(t, "png", gradient(200, 200))
	cases := map[string][]byte{
		"garbage.png":   []byte("definitely not a png"),
		"truncated.png": good[:len(good)/2],
		"empty.png":     nil,
	}
	i := 0
	for name, data := range cases {
		i++
		src := writeTemp(t, name, data)
		key := "c0" + strings.Repeat("a", i)
		rel, corrupt, err := p.Generate(context.Background(), src, "image/png", ".png", dir, key)
		if err != nil || rel != "" || !corrupt {
			t.Errorf("%s: rel=%q corrupt=%v err=%v", name, rel, corrupt, err)
		}
		if _, serr := os.Stat(filepath.Join(dir, "c0", key+".webp")); !os.IsNotExist(serr) {
			t.Errorf("%s: output should not exist", name)
		}
	}
}

func TestThumbUnsupportedMIMESkipped(t *testing.T) {
	p := NewMediaPreviewer(&mockRunner{})
	for _, mime := range []string{"application/pdf", "text/plain", "image/svg+xml", "image/heic"} {
		rel, corrupt, err := p.Generate(context.Background(), "x", mime, "", t.TempDir(), "abcd")
		if rel != "" || corrupt || err != nil {
			t.Errorf("%s: %q %v %v", mime, rel, corrupt, err)
		}
	}
}

func TestMIMEFromExtensionFallback(t *testing.T) {
	p := NewMediaPreviewer(&mockRunner{})
	dir := t.TempDir()
	src := writeTemp(t, "a.png", encodeImg(t, "png", gradient(50, 50)))
	rel, corrupt, err := p.Generate(context.Background(), src, "", ".png", dir, "abab12")
	if err != nil || corrupt || rel == "" {
		t.Fatal(rel, corrupt, err)
	}
}

func TestCacheKeyValidation(t *testing.T) {
	p := NewMediaPreviewer(&mockRunner{})
	dir := t.TempDir()
	src := writeTemp(t, "a.png", encodeImg(t, "png", gradient(50, 50)))
	bad := []string{"", "a", "../evil", "ab/../../x", "ab/cd", `ab\cd`, "..", "ab..cd", "ab.cd", "ab cd", "ab\x00cd", "/abs", "C:evil", strings.Repeat("a", 200)}
	for _, k := range bad {
		rel, corrupt, err := p.Generate(context.Background(), src, "image/png", ".png", dir, k)
		if err == nil || rel != "" || corrupt {
			t.Errorf("key %q accepted: rel=%q corrupt=%v err=%v", k, rel, corrupt, err)
		}
	}
	// nothing escaped or was created
	ents, _ := os.ReadDir(dir)
	if len(ents) != 0 {
		t.Fatalf("thumb dir should be empty, has %d entries", len(ents))
	}
	for _, k := range []string{"ab", "0123456789abcdef", "XYZ99"} {
		if !validCacheKey(k) {
			t.Errorf("key %q rejected", k)
		}
	}
}

// filmstripRunner mocks ffprobe/ffmpeg and records the arguments.
func filmstripRunner(duration string, ffmpegErr error) *mockRunner {
	mr := &mockRunner{have: map[string]bool{"ffprobe": true, "ffmpeg": true}}
	mr.handler = func(name string, args []string) ([]byte, error) {
		switch name {
		case "ffprobe":
			return []byte(duration + "\r\n"), nil
		case "ffmpeg":
			if ffmpegErr != nil {
				return nil, ffmpegErr
			}
			return nil, os.WriteFile(args[len(args)-1], []byte("RIFF\x00\x00\x00\x00WEBPfake"), 0o644)
		}
		return nil, errors.New("unexpected " + name)
	}
	return mr
}

func TestFilmstrip(t *testing.T) {
	mr := filmstripRunner("100.000000", nil)
	p := NewMediaPreviewer(mr)
	dir := t.TempDir()
	rel, corrupt, err := p.Generate(context.Background(), "/v/clip.mp4", "video/mp4", ".mp4", dir, "1234abcd")
	if err != nil || corrupt {
		t.Fatalf("rel=%q corrupt=%v err=%v", rel, corrupt, err)
	}
	if rel != "12/1234abcd_filmstrip.webp" {
		t.Fatalf("rel=%q", rel)
	}
	if _, err := os.Stat(filepath.Join(dir, "12", "1234abcd_filmstrip.webp")); err != nil {
		t.Fatal(err)
	}
	if mr.calls[0].Name != "ffprobe" || mr.calls[1].Name != "ffmpeg" || len(mr.calls) != 2 {
		t.Fatalf("calls: %v", mr.calls)
	}
	a := mr.calls[1].Args
	joined := strings.Join(a, " ")
	for _, want := range []string{
		"-ss 10.000 -i /v/clip.mp4", "-ss 35.000 -i /v/clip.mp4", "-ss 65.000 -i /v/clip.mp4", "-ss 85.000 -i /v/clip.mp4",
		"-filter_complex [0:v]scale=320:-2[v0];[1:v]scale=320:-2[v1];[2:v]scale=320:-2[v2];[3:v]scale=320:-2[v3];[v0][v1][v2][v3]hstack=inputs=4",
		"-frames:v 1 -c:v libwebp -q:v 75 -y ",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args missing %q in %q", want, joined)
		}
	}
	if strings.Count(joined, "-ss ") != 4 || strings.Count(joined, " -i ") != 4 {
		t.Errorf("want 4 seeks/inputs: %q", joined)
	}
	// tmp output should have been renamed away
	ents, _ := os.ReadDir(filepath.Join(dir, "12"))
	if len(ents) != 1 {
		t.Fatalf("expected only final file, got %d entries", len(ents))
	}

	// cache hit: no more tool calls
	rel2, _, err := p.Generate(context.Background(), "/v/clip.mp4", "video/mp4", ".mp4", dir, "1234abcd")
	if err != nil || rel2 != rel || len(mr.calls) != 2 {
		t.Fatalf("cache: %q %v %v", rel2, err, mr.calls)
	}
}

func TestFilmstripShortClipFallback(t *testing.T) {
	for _, dur := range []string{"0.400000", "N/A", "garbage"} {
		mr := filmstripRunner(dur, nil)
		p := NewMediaPreviewer(mr)
		rel, corrupt, err := p.Generate(context.Background(), "/v/s.mp4", "video/mp4", ".mp4", t.TempDir(), "5566aabb")
		if err != nil || corrupt || rel == "" {
			t.Fatalf("%s: %q %v %v", dur, rel, corrupt, err)
		}
		if n := strings.Count(strings.Join(mr.calls[1].Args, " "), "-ss 0.000 "); n != 4 {
			t.Fatalf("%s: want four zero seeks, got %d: %v", dur, n, mr.calls[1].Args)
		}
	}
}

func TestFilmstripGraceful(t *testing.T) {
	dir := t.TempDir()
	for _, have := range []map[string]bool{{}, {"ffmpeg": true}, {"ffprobe": true}} {
		mr := &mockRunner{have: have}
		rel, corrupt, err := NewMediaPreviewer(mr).Generate(context.Background(), "/v/a.mp4", "video/mp4", ".mp4", dir, "aabbcc")
		if rel != "" || corrupt || err != nil || len(mr.calls) != 0 {
			t.Fatalf("have=%v: %q %v %v %v", have, rel, corrupt, err, mr.calls)
		}
	}
	// ffmpeg fails: skipped, not corrupt, no leftovers
	mr := filmstripRunner("60", errors.New("exit status 1"))
	rel, corrupt, err := NewMediaPreviewer(mr).Generate(context.Background(), "/v/a.mp4", "video/mp4", ".mp4", dir, "aabbcc")
	if rel != "" || corrupt || err != nil {
		t.Fatalf("%q %v %v", rel, corrupt, err)
	}
	if ents, _ := os.ReadDir(filepath.Join(dir, "aa")); len(ents) != 0 {
		t.Fatalf("leftover files: %d", len(ents))
	}
	// ffprobe fails: unreadable container => corrupt
	mr = &mockRunner{have: map[string]bool{"ffprobe": true, "ffmpeg": true}, handler: func(string, []string) ([]byte, error) {
		return nil, errors.New("exit status 1")
	}}
	rel, corrupt, err = NewMediaPreviewer(mr).Generate(context.Background(), "/v/a.mp4", "video/mp4", ".mp4", dir, "aabbcc")
	if rel != "" || !corrupt || err != nil {
		t.Fatalf("%q %v %v", rel, corrupt, err)
	}
}

// hugePNGHeader returns a PNG signature + IHDR claiming w x h pixels (no pixel data).
func hugePNGHeader(w, h uint32) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 2 // 8-bit RGB
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(ihdr)))
	b.Write(l[:])
	chunk := append([]byte("IHDR"), ihdr...)
	b.Write(chunk)
	var crc [4]byte
	binary.BigEndian.PutUint32(crc[:], crc32.ChecksumIEEE(chunk))
	b.Write(crc[:])
	return b.Bytes()
}

func TestThumbOversizeImageNotCorrupt(t *testing.T) {
	p := NewMediaPreviewer(&mockRunner{})
	dir := t.TempDir()
	src := writeTemp(t, "panorama.png", hugePNGHeader(20000, 20000)) // 400MP > maxDecodePixels
	rel, corrupt, err := p.Generate(context.Background(), src, "image/png", ".png", dir, "d0aa")
	if err != nil || rel != "" || corrupt {
		t.Fatalf("oversize image: rel=%q corrupt=%v err=%v, want empty/false/nil", rel, corrupt, err)
	}
	if _, serr := os.Stat(filepath.Join(dir, "d0", "d0aa.webp")); !os.IsNotExist(serr) {
		t.Fatal("oversize image should not produce a thumbnail")
	}
}
