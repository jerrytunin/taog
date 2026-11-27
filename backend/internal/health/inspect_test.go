package health

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jerrytunin/taog/internal/scanner"
)

// fakeRunner is a scanner.CmdRunner serving canned ffprobe responses.
type fakeRunner struct {
	mu    sync.Mutex
	tools map[string]bool
	run   func(name string, args []string) ([]byte, []byte, error)
	calls [][]string
}

func (f *fakeRunner) LookPath(file string) (string, error) {
	if f.tools[file] {
		return "/usr/bin/" + file, nil
	}
	return "", errors.New("executable file not found in $PATH")
}

func (f *fakeRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, append([]string{name}, args...))
	f.mu.Unlock()
	if f.run == nil {
		return nil, nil, errors.New("unexpected call")
	}
	return f.run(name, args)
}

var _ scanner.CmdRunner = (*fakeRunner)(nil)

func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 3), uint8(y * 5), uint8((x ^ y) * 7), 255})
		}
	}
	return img
}

func jpegBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gradient(96, 64), &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, gradient(64, 48)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gifBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, gradient(32, 32), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// oversizedPNG returns a PNG whose IHDR claims 20000x10000 (200 MP) with a correct CRC; its pixel
// data is far too short, which only a full decode would notice.
func oversizedPNG(t *testing.T) []byte {
	t.Helper()
	b := append([]byte(nil), pngBytes(t)...)
	// signature(8) + length(4) + "IHDR"(4) => width at 16, height at 20, CRC at 29.
	binary.BigEndian.PutUint32(b[16:], 20000)
	binary.BigEndian.PutUint32(b[20:], 10000)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

func flipAt(data []byte, off int) []byte {
	out := append([]byte(nil), data...)
	out[off] ^= 0xFF
	return out
}

func zipBytes(t *testing.T, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "data.bin", Method: zip.Deflate})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func tarBytes(t *testing.T, gz bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	var tw *tar.Writer
	var gw *gzip.Writer
	if gz {
		gw = gzip.NewWriter(&buf)
		tw = tar.NewWriter(gw)
	} else {
		tw = tar.NewWriter(&buf)
	}
	for i, name := range []string{"a.bin", "b.bin"} {
		body := randomBytes(int64(50+i), 4096)
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if gz {
		if err := gw.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

func gzipBytes(t *testing.T, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sevenZipT1 is t1.7z from the github.com/bodgit/sevenzip test suite (BSD-3-Clause): a tiny
// archive with LZMA header compression holding two small text files.
const sevenZipT1 = "N3q8ryccAARTpfDIYgAAAAAAAAAgAAAAAAAAAMDMhcxiYXIKZm9vCgAAgTMHrjGYapZFTXUTjwzctMaE+1oPqd0uzZmXHJ6j4QB74vYCpg9q7Ktujb3oJ3hy4W538W7Jb5vgkQYVBSEqe1ACMsErIekjytgvhTh7gy6cjpHQfsAAABcGCAEJWgAHCwEAASMDAQEFXQAQAAAMZgoB3ZHz8QAA"

func sevenZipBytes(t *testing.T) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(sevenZipT1)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const validPDF = "%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n"

// fakeMP4 has a real ftyp box so it sniffs as video/mp4.
func fakeMP4() []byte {
	b := []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2")
	return append(b, bytes.Repeat([]byte{0}, 256)...)
}

type inspectCase struct {
	name         string
	file         string
	data         []byte
	hint         string
	wantCorrupt  bool
	wantMismatch bool
	wantMIME     string
	wantDetail   string
}

func runInspectCases(t *testing.T, in *Inspector, cases []inspectCase) {
	t.Helper()
	dir := t.TempDir()
	for _, c := range cases {
		path := writeFile(t, dir, c.name+"/"+c.file, c.data)
		corrupt, mismatch, mime, detail := in.InspectFile(context.Background(), path, c.file, c.hint)
		if corrupt != c.wantCorrupt || mismatch != c.wantMismatch {
			t.Errorf("%s: corrupt=%v mismatch=%v (want %v/%v) mime=%q detail=%q",
				c.name, corrupt, mismatch, c.wantCorrupt, c.wantMismatch, mime, detail)
			continue
		}
		if c.wantMIME != "" && mime != c.wantMIME {
			t.Errorf("%s: mime=%q want %q", c.name, mime, c.wantMIME)
		}
		if c.wantDetail != "" && !strings.Contains(detail, c.wantDetail) {
			t.Errorf("%s: detail %q lacks %q", c.name, detail, c.wantDetail)
		}
	}
}

func TestInspectFileImages(t *testing.T) {
	t.Parallel()
	in := NewInspector(nil, &fakeRunner{}, 1)
	jpg, pngData := jpegBytes(t), pngBytes(t)
	idat := bytes.Index(pngData, []byte("IDAT"))
	if idat < 0 {
		t.Fatal("fixture: no IDAT chunk")
	}
	runInspectCases(t, in, []inspectCase{
		{name: "jpeg-ok", file: "a.jpg", data: jpg, wantMIME: "image/jpeg", wantDetail: "96x64 decoded"},
		{name: "png-ok", file: "a.png", data: pngData, wantMIME: "image/png"},
		{name: "gif-ok", file: "a.gif", data: gifBytes(t), wantMIME: "image/gif"},
		{name: "jpeg-truncated", file: "a.jpg", data: jpg[:len(jpg)/2], wantCorrupt: true, wantMIME: "image/jpeg", wantDetail: "jpeg decode"},
		{name: "png-truncated", file: "a.png", data: pngData[:idat+20], wantCorrupt: true},
		{name: "png-bitflip", file: "a.png", data: flipAt(pngData, idat+12), wantCorrupt: true, wantDetail: "png decode"},
		{name: "jpg-garbage", file: "photo.jpg", data: []byte("this is not a jpeg at all"), wantCorrupt: true, wantMIME: "text/plain"},
		{name: "jpg-empty", file: "empty.jpg", data: []byte{}, wantCorrupt: true, wantMIME: "inode/x-empty"},
		// Valid PNG content behind a .jpg name: a mismatch, not corruption.
		{name: "png-as-jpg", file: "renamed.jpg", data: pngData, wantMismatch: true, wantMIME: "image/png", wantDetail: "expected .png"},
		// The header was destroyed after the scan; the stored MIME still routes the image check.
		{name: "damaged-signature", file: "blob.dat", data: flipAt(pngData, 0), hint: "image/png", wantCorrupt: true},
		// Header-only verdict for >100 MP: never flagged corrupt for size alone.
		{name: "oversized", file: "huge.png", data: oversizedPNG(t), wantMIME: "image/png", wantDetail: "full decode skipped"},
	})
}

func TestInspectFileArchives(t *testing.T) {
	t.Parallel()
	in := NewInspector(nil, &fakeRunner{}, 1)
	zipData := zipBytes(t, randomBytes(9, 8192))
	tarData, tgzData := tarBytes(t, false), tarBytes(t, true)
	gzData := gzipBytes(t, randomBytes(10, 5000))
	sz := sevenZipBytes(t)

	runInspectCases(t, in, []inspectCase{
		{name: "zip-ok", file: "a.zip", data: zipData, wantMIME: "application/zip", wantDetail: "1 entries verified"},
		{name: "zip-truncated", file: "a.zip", data: zipData[:len(zipData)/2], wantCorrupt: true},
		// Byte flipped inside the stored deflate payload: the central directory is intact, only
		// streaming the entry (CRC-32) catches it.
		{name: "zip-bitflip", file: "a.zip", data: flipAt(zipData, 200), wantCorrupt: true, wantDetail: "data.bin"},
		{name: "zip-garbage", file: "a.zip", data: []byte("PK but not really a zip archive"), wantCorrupt: true},
		{name: "tar-ok", file: "a.tar", data: tarData, wantMIME: "application/x-tar", wantDetail: "2 entries verified"},
		{name: "tar-truncated", file: "a.tar", data: tarData[:1500], wantCorrupt: true},
		{name: "tgz-ok", file: "a.tar.gz", data: tgzData, wantMIME: "application/gzip", wantDetail: "tar.gz: 2 entries"},
		{name: "tgz-truncated", file: "a.tgz", data: tgzData[:len(tgzData)/2], wantCorrupt: true},
		{name: "tgz-crc", file: "a.tar.gz", data: flipAt(tgzData, len(tgzData)-8), wantCorrupt: true},
		{name: "gz-ok", file: "a.bin.gz", data: gzData, wantDetail: "CRC verified"},
		{name: "gz-crc", file: "a.bin.gz", data: flipAt(gzData, len(gzData)-6), wantCorrupt: true},
		{name: "7z-ok", file: "a.7z", data: sz, wantMIME: "application/x-7z-compressed", wantDetail: "7z: 2 entries verified"},
		{name: "7z-truncated", file: "a.7z", data: sz[:len(sz)/2], wantCorrupt: true},
		{name: "7z-garbage", file: "a.7z", data: append([]byte("7z\xBC\xAF\x27\x1C"), bytes.Repeat([]byte{0xAB}, 64)...), wantCorrupt: true},
	})
}

func TestInspectFilePDF(t *testing.T) {
	t.Parallel()
	in := NewInspector(nil, &fakeRunner{}, 1)
	padded := validPDF + strings.Repeat("\x00", 1000) // trailing junk after %%EOF is tolerated
	runInspectCases(t, in, []inspectCase{
		{name: "pdf-ok", file: "a.pdf", data: []byte(validPDF), wantMIME: "application/pdf"},
		{name: "pdf-padded", file: "a.pdf", data: []byte(padded)},
		{name: "pdf-truncated", file: "a.pdf", data: []byte(validPDF[:len(validPDF)-10] + strings.Repeat("x", 3000)), wantCorrupt: true, wantDetail: "%%EOF"},
		{name: "pdf-html", file: "invoice.pdf", data: []byte("<html><body>404 not found</body></html>"), wantCorrupt: true, wantDetail: "missing %PDF- header"},
		{name: "pdf-tiny", file: "a.pdf", data: []byte("%PD"), wantCorrupt: true},
		// Plain text with no claimed structure is left alone.
		{name: "txt", file: "notes.txt", data: []byte("hello"), wantDetail: "no structural check"},
	})
}

func TestInspectFileMediaWithMockFFprobe(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{tools: map[string]bool{"ffprobe": true}}
	runner.run = func(name string, args []string) ([]byte, []byte, error) {
		path := filepath.Base(args[len(args)-1])
		switch {
		case strings.Contains(path, "good"):
			return []byte(`{"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"12.500000"}}`), nil, nil
		case strings.Contains(path, "noformat"):
			return []byte(`{}`), nil, nil
		case strings.Contains(path, "slow"):
			return nil, nil, context.DeadlineExceeded
		default:
			return nil, []byte(path + ": moov atom not found\nInvalid data found when processing input\n"), errors.New("exit status 1")
		}
	}
	in := NewInspector(nil, runner, 1)
	media := fakeMP4()
	runInspectCases(t, in, []inspectCase{
		{name: "good", file: "good.mp4", data: media, wantMIME: "video/mp4", wantDetail: "duration 12.500000s"},
		{name: "broken", file: "broken.mp4", data: media, wantCorrupt: true, wantDetail: "moov atom not found"},
		{name: "noformat", file: "noformat.mp4", data: media, wantCorrupt: true, wantDetail: "no container format"},
		{name: "slow", file: "slow.mp4", data: media, wantDetail: "inconclusive"},
		// Zeroed header: the .mp3 extension still routes it to ffprobe.
		{name: "zeroed", file: "zeroed.mp3", data: make([]byte, 512), wantCorrupt: true},
	})

	runner.mu.Lock()
	defer runner.mu.Unlock()
	if len(runner.calls) != 5 {
		t.Fatalf("ffprobe calls = %d", len(runner.calls))
	}
	want := []string{"ffprobe", "-v", "error", "-show_entries", "format=format_name,duration", "-of", "json"}
	for i, a := range want {
		if runner.calls[0][i] != a {
			t.Fatalf("ffprobe args = %v", runner.calls[0])
		}
	}
}

func TestInspectFileMediaMissingFFprobeSkipsGracefully(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{} // no tools installed
	in := NewInspector(nil, runner, 1)
	runInspectCases(t, in, []inspectCase{
		{name: "video", file: "clip.mp4", data: fakeMP4(), wantMIME: "video/mp4", wantDetail: "ffprobe not installed"},
		{name: "audio", file: "song.mp3", data: append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), make([]byte, 64)...), wantMIME: "audio/mpeg", wantDetail: "ffprobe not installed"},
	})
	if len(runner.calls) != 0 {
		t.Fatalf("no command should run without ffprobe, got %v", runner.calls)
	}
}

func TestInspectFileUnreadableAndCanceled(t *testing.T) {
	t.Parallel()
	in := NewInspector(nil, nil, 0)
	if _, ok := in.runner.(*scanner.OSCmdRunner); !ok || in.concurrency != defaultConcurrency {
		t.Fatalf("defaults not applied: %T %d", in.runner, in.concurrency)
	}
	corrupt, _, mime, detail := in.InspectFile(context.Background(), t.TempDir()+"/missing.jpg", "", "image/jpeg")
	if corrupt || mime != "image/jpeg" || !strings.Contains(detail, "sniff failed") {
		t.Fatalf("missing file must not be corrupt: %v %q %q", corrupt, mime, detail)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	path := writeFile(t, t.TempDir(), "a.jpg", []byte("garbage"))
	if corrupt, _, _, detail := in.InspectFile(ctx, path, "a.jpg", ""); corrupt || !strings.Contains(detail, "canceled") {
		t.Fatalf("canceled inspection must not be corrupt: %v %q", corrupt, detail)
	}
}

func TestInspectSourcePersistsIssues(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	jpg, pngData := jpegBytes(t), pngBytes(t)

	writeFile(t, fx.root, "ok/photo.jpg", jpg)
	good := fx.index(fx.src, "ok/photo.jpg", "image/jpeg")
	writeFile(t, fx.root, "bad/broken.png", pngData[:len(pngData)/2])
	broken := fx.index(fx.src, "bad/broken.png", "image/png")
	writeFile(t, fx.root, "odd/renamed.jpg", pngData)
	renamed := fx.index(fx.src, "odd/renamed.jpg", "") // scanned before MIME sniffing existed
	writeFile(t, fx.root, "rot/fine.png", pngData)
	rotted := fx.index(fx.src, "rot/fine.png", "image/png")
	writeFile(t, fx.root, "stale/changed.zip", []byte("not a zip"))
	stale := fx.index(fx.src, "stale/changed.zip", "application/octet-stream")

	// rotted carries an open bit-rot flag; a passing structural check must not clear it.
	if err := fx.store.UpdateFileCorruptFlags(fx.ctx, map[int64]bool{rotted.ID: true}); err != nil {
		t.Fatal(err)
	}
	// stale's index no longer matches disk, so it is left for the next scan.
	stale.SizeBytes++
	if _, err := fx.store.UpsertFile(fx.ctx, stale); err != nil {
		t.Fatal(err)
	}

	in := NewInspector(fx.store, &fakeRunner{}, 3)
	issues, err := in.InspectSource(fx.ctx, fx.src.ID)
	if err != nil {
		t.Fatalf("InspectSource: %v", err)
	}
	byID := make(map[int64]HealthIssue)
	for _, is := range issues {
		byID[is.FileID] = is
	}
	if len(issues) != 3 {
		t.Fatalf("issues = %+v", issues)
	}
	if is := byID[broken.ID]; !is.IsCorrupt || is.ExtMismatch || is.RelPath != "bad/broken.png" || is.DetectedMIME != "image/png" {
		t.Fatalf("broken issue = %+v", is)
	}
	if is := byID[renamed.ID]; is.IsCorrupt || !is.ExtMismatch || is.DetectedMIME != "image/png" {
		t.Fatalf("renamed issue = %+v", is)
	}
	if is := byID[rotted.ID]; !is.IsCorrupt {
		t.Fatalf("bit-rot flag was cleared: %+v", is)
	}
	if _, ok := byID[good.ID]; ok {
		t.Fatal("healthy file reported as an issue")
	}
	if _, ok := byID[stale.ID]; ok || fx.get(stale.ID).IsCorrupt {
		t.Fatal("stale row must not be judged against changed disk content")
	}

	listed, err := in.ListIssues(fx.ctx, 0)
	if err != nil || len(listed) != 3 {
		t.Fatalf("ListIssues: %+v %v", listed, err)
	}
	// A second pass is a no-op.
	again, err := in.InspectSource(fx.ctx, 0)
	if err != nil || len(again) != 3 {
		t.Fatalf("second pass: %+v %v", again, err)
	}
}

func TestArchiveInputBoundsRepeatedMetadataReads(t *testing.T) {
	input := archiveInput{ReaderAt: strings.NewReader("archive"), remaining: 4}
	buf := make([]byte, 3)
	if n, err := input.ReadAt(buf, 0); n != 3 || err != nil {
		t.Fatalf("first read: %d %v", n, err)
	}
	if n, err := input.ReadAt(buf, 0); n != 0 || !errors.Is(err, errBudgetExhausted) {
		t.Fatalf("second read: %d %v", n, err)
	}
	if corrupt, _ := archiveReadVerdict(t.Context(), "zip", errBudgetExhausted); corrupt {
		t.Fatal("budget exhaustion marked corrupt")
	}
}
