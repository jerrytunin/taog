package dedup

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	xdraw "golang.org/x/image/draw"

	"github.com/jerrytunin/taog/internal/db"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// makeScene paints a deterministic smooth scene of random colored gaussian blobs.
func makeScene(seed int64, w, h int) *image.RGBA {
	rng := rand.New(rand.NewSource(seed))
	type blob struct {
		cx, cy, sigma float64
		r, g, b       float64
	}
	blobs := make([]blob, 12)
	for i := range blobs {
		blobs[i] = blob{
			cx: rng.Float64() * float64(w), cy: rng.Float64() * float64(h),
			sigma: (0.08 + rng.Float64()*0.2) * float64(w),
			r:     rng.Float64()*255 - 90, g: rng.Float64()*255 - 90, b: rng.Float64()*255 - 90,
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b := 110.0, 110.0, 110.0
			for _, bl := range blobs {
				dx, dy := float64(x)-bl.cx, float64(y)-bl.cy
				k := math.Exp(-(dx*dx + dy*dy) / (2 * bl.sigma * bl.sigma))
				r, g, b = r+bl.r*k, g+bl.g*k, b+bl.b*k
			}
			img.SetRGBA(x, y, color.RGBA{clamp8(r), clamp8(g), clamp8(b), 255})
		}
	}
	return img
}

func clamp8(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func resize(src image.Image, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

func jpegBytes(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pngBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeJPEG(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

type call struct {
	name string
	args []string
}

// mockRunner is a scanner.CmdRunner whose installed tools and outputs are scripted.
type mockRunner struct {
	mu      sync.Mutex
	tools   map[string]bool
	handler func(name string, args []string) ([]byte, []byte, error)
	calls   []call
}

func (m *mockRunner) LookPath(file string) (string, error) {
	if m.tools[file] {
		return "/usr/bin/" + file, nil
	}
	return "", exec.ErrNotFound
}

func (m *mockRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	m.mu.Lock()
	m.calls = append(m.calls, call{name, append([]string(nil), args...)})
	m.mu.Unlock()
	if m.handler == nil {
		return nil, nil, errors.New("no handler")
	}
	return m.handler(name, args)
}

func (m *mockRunner) callsTo(name string) []call {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []call
	for _, c := range m.calls {
		if c.name == name {
			out = append(out, c)
		}
	}
	return out
}

func argAfter(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// image hashing
// ---------------------------------------------------------------------------

func TestHammingDistance(t *testing.T) {
	t.Parallel()
	if HammingDistance(0, 0) != 0 || HammingDistance(0, math.MaxUint64) != 64 || HammingDistance(0b1010, 0b0110) != 2 {
		t.Fatal("unexpected hamming distances")
	}
}

func TestPHashResizedAndRecompressedImagesAreClose(t *testing.T) {
	t.Parallel()
	for seed := int64(1); seed <= 6; seed++ {
		orig := makeScene(seed, 640, 480)
		variants := map[string]image.Image{
			"half":       resize(orig, 320, 240),
			"small":      resize(orig, 160, 120),
			"jpeg-q30":   decodeJPEG(t, jpegBytes(t, orig, 30)),
			"small-q25":  decodeJPEG(t, jpegBytes(t, resize(orig, 256, 192), 25)),
			"odd-resize": resize(orig, 333, 251),
		}
		base := ComputePHash(orig)
		for name, v := range variants {
			if d := HammingDistance(base, ComputePHash(v)); d > 8 {
				t.Errorf("seed %d %s: pHash distance %d > 8", seed, name, d)
			}
		}
		baseD := ComputeDHash(orig)
		if d := HammingDistance(baseD, ComputeDHash(variants["jpeg-q30"])); d > 10 {
			t.Errorf("seed %d dHash jpeg distance %d", seed, d)
		}
	}
}

func TestPHashDistinctImagesAreFar(t *testing.T) {
	t.Parallel()
	hashes := make([]uint64, 8)
	for i := range hashes {
		hashes[i] = ComputePHash(makeScene(int64(100+i), 400, 300))
	}
	for i := range hashes {
		for j := i + 1; j < len(hashes); j++ {
			if d := HammingDistance(hashes[i], hashes[j]); d <= 8 {
				t.Errorf("distinct scenes %d/%d too close: %d", i, j, d)
			}
		}
	}
}

func TestPHashEdgeCases(t *testing.T) {
	t.Parallel()
	if ComputePHash(nil) != 0 || ComputeDHash(nil) != 0 {
		t.Fatal("nil image should hash to 0")
	}
	if ComputePHash(image.NewRGBA(image.Rect(0, 0, 0, 0))) != 0 {
		t.Fatal("empty image should hash to 0")
	}
	// Tiny and flat images must not panic and must be deterministic.
	tiny := image.NewGray(image.Rect(0, 0, 3, 2))
	if ComputePHash(tiny) != ComputePHash(tiny) {
		t.Fatal("non-deterministic")
	}
	solid := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for i := range solid.Pix {
		solid.Pix[i] = 200
	}
	if ComputePHash(solid) != ComputePHash(resize(solid, 50, 50)) {
		t.Fatal("flat images of different sizes should hash identically")
	}
	// Images with non-zero origin bounds.
	sub := makeScene(3, 200, 200).SubImage(image.Rect(50, 50, 150, 150))
	_ = ComputePHash(sub)
}

func TestComputeImagePHashFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	orig := makeScene(7, 500, 400)
	jp := filepath.Join(dir, "a.jpg")
	pn := filepath.Join(dir, "a.png")
	if err := os.WriteFile(jp, jpegBytes(t, orig, 40), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pn, pngBytes(t, resize(orig, 200, 160)), 0o644); err != nil {
		t.Fatal(err)
	}
	h1, err := ComputeImagePHashFile(jp)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := ComputeImagePHashFile(pn)
	if err != nil {
		t.Fatal(err)
	}
	if d := HammingDistance(h1, h2); d > 8 {
		t.Fatalf("file hashes distance %d", d)
	}

	if _, err := ComputeImagePHashFile(filepath.Join(dir, "missing.jpg")); err == nil {
		t.Fatal("expected error for missing file")
	}
	bad := filepath.Join(dir, "bad.jpg")
	_ = os.WriteFile(bad, []byte("not an image"), 0o644)
	if _, err := ComputeImagePHashFile(bad); err == nil {
		t.Fatal("expected decode error")
	}

	// Decompression bomb: a PNG header declaring 20000x20000 pixels (400 MP) is rejected from
	// the config alone, before any pixel decoding.
	bomb := filepath.Join(dir, "bomb.png")
	_ = os.WriteFile(bomb, bombPNGHeader(20000, 20000), 0o644)
	if _, err := ComputeImagePHashFile(bomb); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("bomb err = %v, want ErrImageTooLarge", err)
	}
}

func bombPNGHeader(w, h uint32) []byte {
	var b bytes.Buffer
	b.Write([]byte("\x89PNG\r\n\x1a\n"))
	ihdr := make([]byte, 13)
	putU32 := func(off int, v uint32) {
		ihdr[off], ihdr[off+1], ihdr[off+2], ihdr[off+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	}
	putU32(0, w)
	putU32(4, h)
	ihdr[8], ihdr[9] = 8, 0 // 8-bit grayscale
	writeChunk := func(typ string, data []byte) {
		l := make([]byte, 4)
		l[0], l[1], l[2], l[3] = byte(len(data)>>24), byte(len(data)>>16), byte(len(data)>>8), byte(len(data))
		b.Write(l)
		b.WriteString(typ)
		b.Write(data)
		crc := crc32IEEE(append([]byte(typ), data...))
		b.Write([]byte{byte(crc >> 24), byte(crc >> 16), byte(crc >> 8), byte(crc)})
	}
	writeChunk("IHDR", ihdr)
	return b.Bytes()
}

func crc32IEEE(data []byte) uint32 {
	crc := uint32(0xFFFFFFFF)
	for _, by := range data {
		crc ^= uint32(by)
		for i := 0; i < 8; i++ {
			if crc&1 == 1 {
				crc = (crc >> 1) ^ 0xEDB88320
			} else {
				crc >>= 1
			}
		}
	}
	return ^crc
}

// ---------------------------------------------------------------------------
// video keyframes
// ---------------------------------------------------------------------------

func sceneFrames(seeds [4]int64, w, h int) []image.Image {
	out := make([]image.Image, 4)
	for i, s := range seeds {
		out[i] = makeScene(s, w, h)
	}
	return out
}

func TestVideoKeyframeHashResizedRecompressed(t *testing.T) {
	t.Parallel()
	for base := int64(1); base <= 5; base++ {
		seeds := [4]int64{base * 10, base*10 + 1, base*10 + 2, base*10 + 3}
		orig := sceneFrames(seeds, 480, 270)
		degraded := make([]image.Image, 4)
		for i, f := range orig {
			degraded[i] = decodeJPEG(t, jpegBytes(t, resize(f, 240, 135), 30))
		}
		a, b := ComputeVideoKeyframeHash(orig), ComputeVideoKeyframeHash(degraded)
		if d := HammingDistance(a, b); d > 8 {
			t.Errorf("base %d: video hash distance %d > 8", base, d)
		}
	}
	// Different videos are far apart and frame slots do not overlap.
	a := ComputeVideoKeyframeHash(sceneFrames([4]int64{1, 2, 3, 4}, 320, 180))
	b := ComputeVideoKeyframeHash(sceneFrames([4]int64{91, 92, 93, 94}, 320, 180))
	if d := HammingDistance(a, b); d <= 8 {
		t.Errorf("distinct videos distance %d <= 8", d)
	}
	if ComputeVideoKeyframeHash(nil) != 0 {
		t.Error("no frames should give zero hash")
	}
	f0 := makeScene(5, 100, 100)
	only := ComputeVideoKeyframeHash([]image.Image{f0})
	if only>>48 != uint64(frameHash16(f0)) || only&((1<<48)-1) != 0 {
		t.Errorf("packing wrong: %016x", only)
	}
}

// videoMock serves ffprobe/ffmpeg for synthetic "videos" keyed by path.
func videoMock(t *testing.T, duration string, framesByPath map[string][4][]byte) *mockRunner {
	t.Helper()
	m := &mockRunner{tools: map[string]bool{"ffprobe": true, "ffmpeg": true}}
	m.handler = func(name string, args []string) ([]byte, []byte, error) {
		switch name {
		case "ffprobe":
			return []byte(duration + "\n"), nil, nil
		case "ffmpeg":
			ss, err := strconv.ParseFloat(argAfter(args, "-ss"), 64)
			if err != nil {
				return nil, nil, err
			}
			dur, _ := strconv.ParseFloat(duration, 64)
			idx := 0
			if dur >= 1 {
				idx = int(math.Round(ss/dur*5)) - 1 // 0.2,0.4,0.6,0.8 -> 0..3
			}
			frames, ok := framesByPath[argAfter(args, "-i")]
			if !ok {
				return nil, []byte("no such file"), errors.New("exit 1")
			}
			return frames[idx], nil, nil
		}
		return nil, nil, errors.New("unexpected " + name)
	}
	return m
}

func TestComputeVideoPHashMock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	orig := sceneFrames([4]int64{11, 12, 13, 14}, 320, 180)
	var origPNG, degPNG [4][]byte
	for i, f := range orig {
		origPNG[i] = pngBytes(t, f)
		degPNG[i] = pngBytes(t, decodeJPEG(t, jpegBytes(t, resize(f, 160, 90), 30)))
	}
	m := videoMock(t, "100.0", map[string][4][]byte{"/v/a.mp4": origPNG, "/v/b.mp4": degPNG})

	ha, ok, err := ComputeVideoPHash(ctx, m, "/v/a.mp4")
	if err != nil || !ok {
		t.Fatalf("a: ok=%v err=%v", ok, err)
	}
	hb, ok, err := ComputeVideoPHash(ctx, m, "/v/b.mp4")
	if err != nil || !ok {
		t.Fatalf("b: ok=%v err=%v", ok, err)
	}
	if d := HammingDistance(ha, hb); d > 8 {
		t.Fatalf("distance %d", d)
	}
	if want := ComputeVideoKeyframeHash(orig); HammingDistance(ha, want) > 2 {
		t.Fatalf("mock pipeline hash %016x differs from direct %016x", ha, want)
	}

	// 1 ffprobe + 4 ffmpeg per video, with the documented seek points.
	if n := len(m.callsTo("ffprobe")); n != 2 {
		t.Fatalf("ffprobe calls = %d", n)
	}
	ff := m.callsTo("ffmpeg")
	if len(ff) != 8 {
		t.Fatalf("ffmpeg calls = %d", len(ff))
	}
	var seeks []string
	for _, c := range ff[:4] {
		seeks = append(seeks, argAfter(c.args, "-ss"))
		if argAfter(c.args, "-frames:v") != "1" || argAfter(c.args, "-f") != "image2pipe" || argAfter(c.args, "-vcodec") != "png" {
			t.Fatalf("bad ffmpeg args %v", c.args)
		}
	}
	if strings.Join(seeks, ",") != "20.000,40.000,60.000,80.000" {
		t.Fatalf("seeks = %v", seeks)
	}
	p := m.callsTo("ffprobe")[0].args
	if strings.Join(p[:4], " ") != "-v error -show_entries format=duration" {
		t.Fatalf("ffprobe args %v", p)
	}
}

func TestComputeVideoPHashShortClipSeeksZero(t *testing.T) {
	t.Parallel()
	frame := pngBytes(t, makeScene(1, 64, 64))
	m := videoMock(t, "0.5", map[string][4][]byte{"/v/s.mp4": {frame, frame, frame, frame}})
	_, ok, err := ComputeVideoPHash(context.Background(), m, "/v/s.mp4")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	for _, c := range m.callsTo("ffmpeg") {
		if argAfter(c.args, "-ss") != "0.000" {
			t.Fatalf("short clip seek = %s", argAfter(c.args, "-ss"))
		}
	}
}

func TestComputeVideoPHashMissingToolsAndErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tools := range []map[string]bool{{}, {"ffprobe": true}, {"ffmpeg": true}} {
		m := &mockRunner{tools: tools}
		h, ok, err := ComputeVideoPHash(ctx, m, "/x.mp4")
		if h != 0 || ok || err != nil {
			t.Fatalf("tools %v: got %d,%v,%v want 0,false,nil", tools, h, ok, err)
		}
		if len(m.calls) != 0 {
			t.Fatalf("no commands should run when tools are missing: %v", m.calls)
		}
	}

	// ffprobe failure, bad duration, garbage frame data.
	m := &mockRunner{tools: map[string]bool{"ffprobe": true, "ffmpeg": true},
		handler: func(string, []string) ([]byte, []byte, error) { return nil, []byte("boom"), errors.New("exit 1") }}
	if _, ok, err := ComputeVideoPHash(ctx, m, "/x.mp4"); err == nil || ok {
		t.Fatalf("ffprobe failure: ok=%v err=%v", ok, err)
	}
	m.handler = func(string, []string) ([]byte, []byte, error) { return []byte("N/A\n"), nil, nil }
	if _, ok, err := ComputeVideoPHash(ctx, m, "/x.mp4"); err == nil || ok {
		t.Fatalf("bad duration: ok=%v err=%v", ok, err)
	}
	m.handler = func(name string, _ []string) ([]byte, []byte, error) {
		if name == "ffprobe" {
			return []byte("10\n"), nil, nil
		}
		return []byte("not a png"), nil, nil
	}
	if _, ok, err := ComputeVideoPHash(ctx, m, "/x.mp4"); err == nil || ok {
		t.Fatalf("garbage frame: ok=%v err=%v", ok, err)
	}
}

// ---------------------------------------------------------------------------
// audio
// ---------------------------------------------------------------------------

func audioMock(meta map[string]string, fp map[string]string) *mockRunner {
	tools := map[string]bool{"ffprobe": true}
	if fp != nil {
		tools["fpcalc"] = true
	}
	m := &mockRunner{tools: tools}
	m.handler = func(name string, args []string) ([]byte, []byte, error) {
		path := args[len(args)-1]
		switch name {
		case "ffprobe":
			j, ok := meta[path]
			if !ok {
				return nil, []byte("invalid data"), errors.New("exit 1")
			}
			return []byte(j), nil, nil
		case "fpcalc":
			if f, ok := fp[path]; ok {
				return []byte(f + "\n"), nil, nil
			}
			return nil, nil, errors.New("fpcalc failed")
		}
		return nil, nil, errors.New("unexpected")
	}
	return m
}

func TestProbeAudioSignature(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := audioMock(
		map[string]string{"/a.mp3": `{"format":{"duration":"215.43","tags":{"TITLE":"Song","Artist":"The Band","album":"LP"}}}`,
			"/b.mp3": `{"format":{}}`},
		map[string]string{"/a.mp3": "AQAAEEmUaEkSRUnC"},
	)
	sig, ok, err := ProbeAudioSignature(ctx, m, 5, "/a.mp3")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := AudioSignature{FileID: 5, DurationSec: 215.43, Title: "Song", Artist: "The Band", Album: "LP", Fingerprint: "AQAAEEmUaEkSRUnC"}
	if sig != want {
		t.Fatalf("sig = %+v want %+v", sig, want)
	}
	if c := m.callsTo("fpcalc"); len(c) != 1 || c[0].args[0] != "-plain" {
		t.Fatalf("fpcalc calls %v", c)
	}
	args := m.callsTo("ffprobe")[0].args
	if argAfter(args, "-show_entries") != "format=duration:format_tags=title,artist,album" || argAfter(args, "-of") != "json" {
		t.Fatalf("ffprobe args %v", args)
	}

	// No tags, fpcalc errors -> still ok with empty fields.
	sig, ok, err = ProbeAudioSignature(ctx, m, 6, "/b.mp3")
	if err != nil || !ok || sig.Title != "" || sig.Fingerprint != "" || sig.DurationSec != 0 {
		t.Fatalf("b: %+v ok=%v err=%v", sig, ok, err)
	}

	// Without fpcalc installed it is never invoked.
	m2 := audioMock(map[string]string{"/a.mp3": `{"format":{"duration":"1"}}`}, nil)
	sig, ok, _ = ProbeAudioSignature(ctx, m2, 1, "/a.mp3")
	if !ok || sig.Fingerprint != "" || len(m2.callsTo("fpcalc")) != 0 {
		t.Fatalf("fpcalc should be skipped: %+v", sig)
	}

	// ffprobe missing => (false, nil); ffprobe failure => error; bad JSON => error.
	if _, ok, err := ProbeAudioSignature(ctx, &mockRunner{tools: map[string]bool{"fpcalc": true}}, 1, "/a.mp3"); ok || err != nil {
		t.Fatalf("missing ffprobe: ok=%v err=%v", ok, err)
	}
	if _, ok, err := ProbeAudioSignature(ctx, m, 1, "/unknown.mp3"); ok || err == nil {
		t.Fatalf("ffprobe failure: ok=%v err=%v", ok, err)
	}
	m3 := audioMock(map[string]string{"/j.mp3": "not json"}, nil)
	if _, ok, err := ProbeAudioSignature(ctx, m3, 1, "/j.mp3"); ok || err == nil {
		t.Fatalf("bad json: ok=%v err=%v", ok, err)
	}
}

func TestClusterAudio(t *testing.T) {
	t.Parallel()
	sigs := []AudioSignature{
		{FileID: 1, DurationSec: 200, Title: "Hello, World!", Artist: "Artist A"},
		{FileID: 2, DurationSec: 201.5, Title: "hello world", Artist: "ARTIST a"}, // same, within 2s
		{FileID: 3, DurationSec: 260, Title: "Hello World", Artist: "Artist A"},   // same tags, too long
		{FileID: 4, DurationSec: 200, Title: "Hello World", Artist: "Artist B"},   // other artist
		{FileID: 5, DurationSec: 10, Fingerprint: "FP1"},                          // fingerprint match
		{FileID: 6, DurationSec: 99, Fingerprint: "FP1"},                          // even w/o tags
		{FileID: 7, DurationSec: 10, Fingerprint: "FP2", Title: "x", Artist: "y"}, // lone fp
		{FileID: 8, DurationSec: 10},                                              // nothing
		{FileID: 9, DurationSec: 10},                                              // nothing (empty title never matches)
		{FileID: 10, DurationSec: 50, Title: "Chain", Artist: ""},                 // chained durations
		{FileID: 11, DurationSec: 51.8, Title: "chain", Artist: ""},
		{FileID: 12, DurationSec: 53.6, Title: "CHAIN", Artist: ""},
		{FileID: 13, DurationSec: 120, Title: "!!!", Artist: "z"}, // normalizes to empty title
		{FileID: 14, DurationSec: 120, Title: "???", Artist: "z"},
	}
	got := ClusterAudio(sigs, 0)
	var summary []string
	for _, c := range got {
		if c.MediaType != "audio" || c.HammingDistance != 0 {
			t.Fatalf("bad cluster %+v", c)
		}
		ids := make([]string, len(c.FileIDs))
		for i, id := range c.FileIDs {
			ids[i] = strconv.FormatInt(id, 10)
		}
		summary = append(summary, strconv.FormatInt(c.AnchorFileID, 10)+":"+strings.Join(ids, ","))
	}
	want := []string{"1:1,2", "5:5,6", "10:10,11,12"}
	if strings.Join(summary, "|") != strings.Join(want, "|") {
		t.Fatalf("clusters = %v want %v", summary, want)
	}

	// Wider tolerance merges the long version too.
	wide := ClusterAudio(sigs, 100)
	found := false
	for _, c := range wide {
		if c.AnchorFileID == 1 && len(c.FileIDs) == 3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("wide tolerance clusters = %+v", wide)
	}
	if len(ClusterAudio(nil, 2)) != 0 {
		t.Fatal("empty input should give no clusters")
	}
}

// ---------------------------------------------------------------------------
// clustering
// ---------------------------------------------------------------------------

func flipBits(h uint64, positions ...int) uint64 {
	for _, p := range positions {
		h ^= 1 << uint(p)
	}
	return h
}

func TestClusterByPHash(t *testing.T) {
	t.Parallel()
	base := uint64(0xF0F0_1234_ABCD_9876)
	items := []HashedMedia{
		{FileID: 1, SizeBytes: 100, PHash: base, MediaType: "image"},
		{FileID: 2, SizeBytes: 900, PHash: flipBits(base, 0, 1, 2, 3, 4, 5), MediaType: "image"},                     // d=6 from 1
		{FileID: 3, SizeBytes: 900, PHash: flipBits(base, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11), MediaType: "image"}, // chain: d=6 from 2, d=12 from 1
		{FileID: 4, SizeBytes: 50, PHash: ^base, MediaType: "image"},
		{FileID: 5, SizeBytes: 50, PHash: flipBits(^base, 63), MediaType: "image"},
		{FileID: 6, SizeBytes: 10, PHash: 0x1111_1111_1111_1111, MediaType: "image"}, // singleton
		{FileID: 7, SizeBytes: 10, PHash: base, MediaType: "video"},
		{FileID: 8, SizeBytes: 10, PHash: base, MediaType: "video"},
	}
	// Add enough unique noise hashes to push the pigeonhole path.
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 200; i++ {
		items = append(items, HashedMedia{FileID: int64(1000 + i), SizeBytes: 1, PHash: rng.Uint64(), MediaType: "image"})
	}

	got := ClusterByPHash("image", items, 8)
	if len(got) != 2 {
		t.Fatalf("image clusters = %+v", got)
	}
	c1, c2 := got[0], got[1]
	if c1.MediaType != "image" || c1.AnchorFileID != 2 || len(c1.FileIDs) != 3 || c1.FileIDs[0] != 1 || c1.FileIDs[2] != 3 {
		t.Fatalf("cluster1 = %+v", c1)
	}
	if c1.HammingDistance != 6 { // members 1,2,3 vs anchor 2 (largest size, lowest id)
		t.Fatalf("cluster1 distance = %d", c1.HammingDistance)
	}
	if c2.AnchorFileID != 4 || len(c2.FileIDs) != 2 || c2.HammingDistance != 1 {
		t.Fatalf("cluster2 = %+v", c2)
	}

	both := ClusterByPHash("", items, 0) // default distance 8, images and videos kept apart
	var types []string
	for _, c := range both {
		types = append(types, c.MediaType)
	}
	if strings.Join(types, ",") != "image,image,video" {
		t.Fatalf("types = %v", types)
	}
	if vids := ClusterByPHash("video", items, 8); len(vids) != 1 || vids[0].HammingDistance != 0 || vids[0].AnchorFileID != 7 {
		t.Fatalf("video clusters = %+v", vids)
	}

	// Strict threshold splits the chain; brute-force and indexed paths must agree.
	strict := ClusterByPHash("image", items, 3)
	if len(strict) != 1 || strict[0].AnchorFileID != 4 {
		t.Fatalf("strict = %+v", strict)
	}
	if len(ClusterByPHash("image", items[:1], 8)) != 0 || ClusterByPHash("image", nil, 8) == nil {
		t.Fatal("degenerate inputs")
	}

	e := NewPerceptualEngine(nil, nil, 0)
	if e.concurrency != 4 || e.runner == nil {
		t.Fatalf("engine defaults = %+v", e)
	}
	if len(e.ClusterByPHash("image", items, 8)) != 2 {
		t.Fatal("method form differs")
	}
}

func TestClusterByPHashIndexedMatchesBruteForce(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(42))
	var items []HashedMedia
	for g := 0; g < 40; g++ {
		seed := rng.Uint64()
		for k := 0; k < 1+rng.Intn(4); k++ {
			h := seed
			for f := 0; f < rng.Intn(7); f++ {
				h ^= 1 << uint(rng.Intn(64))
			}
			items = append(items, HashedMedia{FileID: int64(len(items) + 1), SizeBytes: int64(rng.Intn(50)), PHash: h, MediaType: "image"})
		}
	}
	for _, d := range []int{2, 5, 8, 12} {
		got := ClusterByPHash("image", items, d)
		uf := newUnionFind(len(items))
		for i := range items {
			for j := i + 1; j < len(items); j++ {
				if HammingDistance(items[i].PHash, items[j].PHash) <= d {
					uf.union(i, j)
				}
			}
		}
		comp := map[int]int{}
		for i := range items {
			comp[uf.find(i)]++
		}
		want := 0
		for _, n := range comp {
			if n >= 2 {
				want++
			}
		}
		if len(got) != want {
			t.Fatalf("d=%d: %d clusters, brute force %d", d, len(got), want)
		}
	}
}

// ---------------------------------------------------------------------------
// end-to-end with SQLite + files on disk
// ---------------------------------------------------------------------------

type e2eEnv struct {
	store *db.Store
	root  string
	src   db.Source
}

func newE2E(t *testing.T) *e2eEnv {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	root := filepath.Join(t.TempDir(), "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := store.CreateSource(context.Background(), db.CreateSourceInput{Name: "media", Host: "local", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}
	return &e2eEnv{store: store, root: root, src: src}
}

func (e *e2eEnv) add(t *testing.T, rel, mime string, data []byte, corrupt bool) int64 {
	t.Helper()
	if data != nil {
		p := filepath.Join(e.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	id, err := e.store.UpsertFile(context.Background(), db.FileRecord{
		SourceID: e.src.ID, RelPath: rel, Filename: filepath.Base(rel), SizeBytes: int64(len(data)),
		MtimeNS: 1, DeviceID: 1, Inode: int64(len(rel)), MagicMime: mime, IsCorrupt: corrupt,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPerceptualEngineImagesEndToEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newE2E(t)

	orig := makeScene(21, 600, 450)
	big := jpegBytes(t, orig, 92)
	idBig := env.add(t, "photos/orig.jpg", "image/jpeg", big, false)
	idSmall := env.add(t, "photos/resized.jpg", "image/jpeg", jpegBytes(t, resize(orig, 200, 150), 30), false)
	idPNG := env.add(t, "photos/copy.png", "image/png", pngBytes(t, resize(orig, 300, 225)), false)
	idOther := env.add(t, "photos/other.jpg", "image/jpeg", jpegBytes(t, makeScene(22, 600, 450), 90), false)
	idOther2 := env.add(t, "photos/other2.jpg", "image/jpeg", jpegBytes(t, makeScene(23, 600, 450), 90), false)
	idBad := env.add(t, "photos/broken.jpg", "image/jpeg", []byte("garbage"), false)
	_ = env.add(t, "photos/corrupt.jpg", "image/jpeg", jpegBytes(t, orig, 90), true) // flagged corrupt: ignored
	_ = env.add(t, "docs/readme.txt", "text/plain", []byte("hi"), false)
	idMissing := env.add(t, "photos/gone.jpg", "image/jpeg", nil, false)              // not on disk
	idEscape := env.add(t, "../escape.jpg", "image/jpeg", nil, false)                 // path traversal
	_ = os.WriteFile(filepath.Join(filepath.Dir(env.root), "escape.jpg"), big, 0o644) // exists outside root
	idVideo := env.add(t, "clips/a.mp4", "video/mp4", []byte("fakevideo"), false)

	noTools := &mockRunner{tools: map[string]bool{}}
	eng := NewPerceptualEngine(env.store, noTools, 3)

	indexed, skipped, err := eng.IndexMediaHashes(ctx, env.src.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 5 good images indexed; broken, missing, escape, video (no ffmpeg) skipped.
	if indexed != 5 || skipped != 4 {
		t.Fatalf("indexed=%d skipped=%d want 5/4", indexed, skipped)
	}
	need, _ := env.store.ListMediaFilesNeedingPHash(ctx, 0)
	left := map[int64]bool{}
	for _, f := range need {
		left[f.ID] = true
	}
	for _, id := range []int64{idBad, idMissing, idEscape, idVideo} {
		if !left[id] {
			t.Fatalf("file %d should still need a hash", id)
		}
	}
	if len(left) != 4 {
		t.Fatalf("still needing %v", left)
	}

	// Re-running only retries the unresolved files.
	indexed, skipped, err = eng.IndexMediaHashes(ctx, 0)
	if err != nil || indexed != 0 || skipped != 4 {
		t.Fatalf("rerun indexed=%d skipped=%d err=%v", indexed, skipped, err)
	}

	clusters, err := eng.FindSimilarMedia(ctx, "image", env.src.ID, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(clusters) != 1 {
		t.Fatalf("clusters = %+v", clusters)
	}
	c := clusters[0]
	wantIDs := []int64{idBig, idSmall, idPNG}
	if c.MediaType != "image" || c.AnchorFileID != idPNG || !equalIDs(c.FileIDs, wantIDs) || c.HammingDistance > 8 {
		t.Fatalf("cluster = %+v want ids %v anchor %d", c, wantIDs, idPNG)
	}
	for _, id := range []int64{idOther, idOther2} {
		for _, m := range c.FileIDs {
			if m == id {
				t.Fatalf("distinct image %d clustered", id)
			}
		}
	}

	// "" (both) and "video" views, and an unknown type.
	both, err := eng.FindSimilarMedia(ctx, "", 0, 0)
	if err != nil || len(both) != 1 {
		t.Fatalf("both = %+v err=%v", both, err)
	}
	if vids, err := eng.FindSimilarMedia(ctx, "video", 0, 8); err != nil || len(vids) != 0 {
		t.Fatalf("videos = %+v err=%v", vids, err)
	}
	if _, err := eng.FindSimilarMedia(ctx, "bogus", 0, 8); err == nil {
		t.Fatal("expected error for unknown media type")
	}
}

func equalIDs(a, b []int64) bool {
	x := append([]int64(nil), a...)
	y := append([]int64(nil), b...)
	sort.Slice(x, func(i, j int) bool { return x[i] < x[j] })
	sort.Slice(y, func(i, j int) bool { return y[i] < y[j] })
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

func TestPerceptualEngineVideosEndToEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newE2E(t)

	frames := sceneFrames([4]int64{31, 32, 33, 34}, 320, 180)
	var origPNG, degPNG, otherPNG [4][]byte
	other := sceneFrames([4]int64{81, 82, 83, 84}, 320, 180)
	for i, f := range frames {
		origPNG[i] = pngBytes(t, f)
		degPNG[i] = pngBytes(t, decodeJPEG(t, jpegBytes(t, resize(f, 160, 90), 30)))
		otherPNG[i] = pngBytes(t, other[i])
	}
	pa := filepath.Join(env.root, "v", "a.mp4")
	pb := filepath.Join(env.root, "v", "b.mp4")
	pc := filepath.Join(env.root, "v", "c.mp4")
	idA := env.add(t, "v/a.mp4", "video/mp4", bytes.Repeat([]byte("a"), 5000), false)
	idB := env.add(t, "v/b.mp4", "video/mp4", bytes.Repeat([]byte("b"), 2000), false)
	idC := env.add(t, "v/c.mp4", "video/mp4", bytes.Repeat([]byte("c"), 3000), false)

	m := videoMock(t, "60", map[string][4][]byte{pa: origPNG, pb: degPNG, pc: otherPNG})
	eng := NewPerceptualEngine(env.store, m, 2)
	indexed, skipped, err := eng.IndexMediaHashes(ctx, 0)
	if err != nil || indexed != 3 || skipped != 0 {
		t.Fatalf("indexed=%d skipped=%d err=%v", indexed, skipped, err)
	}
	clusters, err := eng.FindSimilarMedia(ctx, "video", 0, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(clusters) != 1 || clusters[0].MediaType != "video" || clusters[0].AnchorFileID != idA ||
		!equalIDs(clusters[0].FileIDs, []int64{idA, idB}) {
		t.Fatalf("clusters = %+v (idC=%d)", clusters, idC)
	}
}

func TestPerceptualEngineAudioEndToEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newE2E(t)
	a := env.add(t, "m/a.mp3", "audio/mpeg", []byte("1"), false)
	b := env.add(t, "m/b.flac", "audio/flac", []byte("2"), false)
	c := env.add(t, "m/c.mp3", "audio/mpeg", []byte("3"), false)
	_ = env.add(t, "m/d.mp3", "audio/mpeg", []byte("4"), true) // corrupt, ignored

	p := func(rel string) string { return filepath.Join(env.root, filepath.FromSlash(rel)) }
	m := audioMock(map[string]string{
		p("m/a.mp3"):  `{"format":{"duration":"180.2","tags":{"title":"Same Song","artist":"X"}}}`,
		p("m/b.flac"): `{"format":{"duration":"180.9","tags":{"TITLE":"same song","ARTIST":"x"}}}`,
		p("m/c.mp3"):  `{"format":{"duration":"180.5","tags":{"title":"Other","artist":"X"}}}`,
	}, nil)
	eng := NewPerceptualEngine(env.store, m, 2)
	clusters, err := eng.FindSimilarMedia(ctx, "audio", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(clusters) != 1 || clusters[0].MediaType != "audio" || !equalIDs(clusters[0].FileIDs, []int64{a, b}) {
		t.Fatalf("clusters = %+v (c=%d)", clusters, c)
	}

	// Without ffprobe nothing can be probed: graceful empty result.
	none := NewPerceptualEngine(env.store, &mockRunner{tools: map[string]bool{}}, 2)
	clusters, err = none.FindSimilarMedia(ctx, "audio", 0, 0)
	if err != nil || len(clusters) != 0 {
		t.Fatalf("no tools: %+v err=%v", clusters, err)
	}
}

func TestIndexMediaHashesCancelledContext(t *testing.T) {
	t.Parallel()
	env := newE2E(t)
	env.add(t, "a.jpg", "image/jpeg", jpegBytes(t, makeScene(1, 100, 100), 90), false)
	env.add(t, "b.jpg", "image/jpeg", jpegBytes(t, makeScene(2, 100, 100), 90), false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	eng := NewPerceptualEngine(env.store, &mockRunner{tools: map[string]bool{}}, 2)
	if _, _, err := eng.IndexMediaHashes(ctx, 0); err == nil {
		t.Fatal("expected context error")
	}
}

func TestSafeJoin(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "ok.txt"), []byte("x"), 0o644)
	if p, ok := safeJoin(root, "ok.txt"); !ok || p != filepath.Join(root, "ok.txt") {
		t.Fatalf("ok.txt: %q %v", p, ok)
	}
	for _, rel := range []string{"../x", "a/../../x", "missing.txt", ""} {
		if _, ok := safeJoin(root, rel); ok {
			t.Fatalf("%q should be rejected", rel)
		}
	}
}
