package scanner

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// mockRunner is a scripted CmdRunner shared by extractor and previewer tests.
type mockCall struct {
	Name string
	Args []string
}

type mockRunner struct {
	have  map[string]bool
	calls []mockCall
	// handler produces output for a call; nil handler returns empty output.
	handler func(name string, args []string) ([]byte, error)
}

func (m *mockRunner) LookPath(file string) (string, error) {
	if m.have[file] {
		return file, nil
	}
	return "", errors.New("not found: " + file)
}

func (m *mockRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	m.calls = append(m.calls, mockCall{Name: name, Args: append([]string(nil), args...)})
	if m.handler == nil {
		return nil, nil, nil
	}
	out, err := m.handler(name, args)
	return out, nil, err
}

func (m *mockRunner) called(name string) int {
	n := 0
	for _, c := range m.calls {
		if c.Name == name {
			n++
		}
	}
	return n
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func extract(t *testing.T, e *ContentExtractor, path, mime, ext string, opts ExtractOptions) ExtractResult {
	t.Helper()
	res, err := e.Extract(context.Background(), path, mime, ext, opts)
	if err != nil {
		t.Fatalf("Extract(%s): %v", path, err)
	}
	return res
}

func TestPlainTextNormalize(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	p := writeTemp(t, "a.txt", []byte("\xEF\xBB\xBFhello   \t world\r\n\r\n\r\n\r\n  indented\x00line\x01\n\xff\xfebad"))
	res := extract(t, e, p, "text/plain", ".txt", ExtractOptions{})
	want := "hello world\n\nindentedline\nbad"
	if res.Text != want {
		t.Fatalf("got %q want %q", res.Text, want)
	}
	if !utf8.ValidString(res.Text) || strings.ContainsRune(res.Text, 0) {
		t.Fatalf("invalid output %q", res.Text)
	}
}

func TestPlainTextTruncationRuneBoundary(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	p := writeTemp(t, "big.go", []byte(strings.Repeat("é", 1000)))
	res := extract(t, e, p, "", ".go", ExtractOptions{MaxTextBytes: 101})
	if len(res.Text) > 101 || !utf8.ValidString(res.Text) || len(res.Text) < 99 {
		t.Fatalf("bad truncation len=%d valid=%v", len(res.Text), utf8.ValidString(res.Text))
	}
}

func TestPlainTextDefaultCap(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	var sb strings.Builder
	for i := 0; sb.Len() < 600<<10; i++ {
		fmt.Fprintf(&sb, "line number %d\n", i)
	}
	p := writeTemp(t, "log.txt", []byte(sb.String()))
	res := extract(t, e, p, "text/plain", ".txt", ExtractOptions{})
	if len(res.Text) == 0 || len(res.Text) > 256<<10 {
		t.Fatalf("len=%d", len(res.Text))
	}
}

func TestMaxFileSizeSkips(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	p := writeTemp(t, "a.txt", []byte("some content"))
	res := extract(t, e, p, "text/plain", ".txt", ExtractOptions{MaxFileSize: 3})
	if res.Text != "" {
		t.Fatalf("expected skip, got %q", res.Text)
	}
}

func TestUnknownTypeEmpty(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	p := writeTemp(t, "a.bin", []byte("\x00\x01\x02"))
	res := extract(t, e, p, "application/octet-stream", ".bin", ExtractOptions{})
	if res.Text != "" || res.IsCorrupt {
		t.Fatalf("unexpected %+v", res)
	}
}

func TestMissingFileErrors(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	_, err := e.Extract(context.Background(), filepath.Join(t.TempDir(), "nope.txt"), "text/plain", ".txt", ExtractOptions{})
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestSRT(t *testing.T) {
	src := "\xEF\xBB\xBF1\r\n00:00:01,000 --> 00:00:02,500\r\n<i>Hello</i> there\r\n\r\n2\r\n00:00:03,000 --> 00:00:04,000\r\n{\\an8}General &amp; Kenobi\r\nsecond line\r\n\r\n42\r\n00:00:05,000 --> 00:00:06,000\r\n42\r\n"
	e := NewContentExtractor(&mockRunner{})
	p := writeTemp(t, "a.srt", []byte(src))
	res := extract(t, e, p, "application/x-subrip", ".srt", ExtractOptions{})
	want := "Hello there\nGeneral & Kenobi\nsecond line\n42"
	if res.Text != want {
		t.Fatalf("got %q want %q", res.Text, want)
	}
}

func TestVTT(t *testing.T) {
	src := "WEBVTT - title\nKind: captions\nLanguage: en\n\nNOTE this is a comment\nstill note\n\nSTYLE\n::cue { color: red }\n\nintro\n00:00:01.000 --> 00:00:02.000 align:start\n<v Roger>Hello <b>world</b>\n\n00:00:03.000 --> 00:00:04.000\nSecond cue\n"
	e := NewContentExtractor(&mockRunner{})
	p := writeTemp(t, "a.vtt", []byte(src))
	res := extract(t, e, p, "text/vtt", ".vtt", ExtractOptions{})
	want := "Hello world\nSecond cue"
	if res.Text != want {
		t.Fatalf("got %q want %q", res.Text, want)
	}
}

func TestASS(t *testing.T) {
	src := "[Script Info]\nTitle: x\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,{\\i1}Hello{\\i0}\\Nworld\n" +
		"Dialogue: 0,0:00:03.00,0:00:04.00,Default,,0,0,0,,Commas, are, kept\\nhere\n" +
		"Comment: 0,0:00:03.00,0:00:04.00,Default,,0,0,0,,ignored\n"
	e := NewContentExtractor(&mockRunner{})
	for _, ext := range []string{".ass", ".ssa"} {
		p := writeTemp(t, "a"+ext, []byte(src))
		res := extract(t, e, p, "text/x-ssa", ext, ExtractOptions{})
		want := "Hello world\nCommas, are, kept here"
		if res.Text != want {
			t.Fatalf("%s: got %q want %q", ext, res.Text, want)
		}
	}
}

func TestVideoEmbeddedSubtitles(t *testing.T) {
	mr := &mockRunner{have: map[string]bool{"ffmpeg": true}, handler: func(name string, args []string) ([]byte, error) {
		return []byte("1\n00:00:01,000 --> 00:00:02,000\nembedded <i>sub</i>\n"), nil
	}}
	e := NewContentExtractor(mr)
	res := extract(t, e, "/v/movie.mkv", "video/x-matroska", ".mkv", ExtractOptions{})
	if res.Text != "embedded sub" {
		t.Fatalf("got %q", res.Text)
	}
	if len(mr.calls) != 1 {
		t.Fatalf("calls %v", mr.calls)
	}
	got := strings.Join(mr.calls[0].Args, " ")
	if got != "-v error -i /v/movie.mkv -map 0:s:0 -f srt -" {
		t.Fatalf("args %q", got)
	}
}

func TestVideoSubtitlesGraceful(t *testing.T) {
	// ffmpeg missing
	e := NewContentExtractor(&mockRunner{})
	res := extract(t, e, "/v/movie.mkv", "video/x-matroska", ".mkv", ExtractOptions{})
	if res.Text != "" || res.IsCorrupt {
		t.Fatalf("%+v", res)
	}
	// ffmpeg fails (no subtitle stream)
	mr := &mockRunner{have: map[string]bool{"ffmpeg": true}, handler: func(string, []string) ([]byte, error) {
		return nil, errors.New("exit status 1")
	}}
	res = extract(t, NewContentExtractor(mr), "/v/movie.mkv", "video/mp4", ".mp4", ExtractOptions{})
	if res.Text != "" || res.IsCorrupt {
		t.Fatalf("%+v", res)
	}
}

func makeZip(t *testing.T, names ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte("data of " + n))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTar(t *testing.T, gz bool, names ...string) []byte {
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
	for _, n := range names {
		body := []byte(strings.Repeat("x", 2000) + n)
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		tw.Write(body)
	}
	tw.Close()
	if gw != nil {
		gw.Close()
	}
	return buf.Bytes()
}

func TestZipListing(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	p := writeTemp(t, "a.zip", makeZip(t, "docs/readme.md", "src/main.go", "ünï.txt"))
	res := extract(t, e, p, "application/zip", ".zip", ExtractOptions{})
	if res.IsCorrupt || res.Text != "docs/readme.md\nsrc/main.go\nünï.txt" {
		t.Fatalf("%+v", res)
	}
}

func TestTarAndTarGzListing(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	want := "a/one.txt\na/two.txt"
	cases := []struct {
		file, ext string
		gz        bool
	}{
		{"x.tar", ".tar", false},
		{"x.tar.gz", ".gz", true},
		{"x.tgz", ".tgz", true},
	}
	for _, c := range cases {
		p := writeTemp(t, c.file, makeTar(t, c.gz, "a/one.txt", "a/two.txt"))
		res := extract(t, e, p, "application/octet-stream", c.ext, ExtractOptions{})
		if res.IsCorrupt || res.Text != want {
			t.Fatalf("%s: %+v", c.file, res)
		}
	}
}

func TestArchiveEntryCap(t *testing.T) {
	names := make([]string, 0, 6000)
	for i := 0; i < 6000; i++ {
		names = append(names, fmt.Sprintf("f%05d", i))
	}
	e := NewContentExtractor(&mockRunner{})
	p := writeTemp(t, "many.zip", makeZip(t, names...))
	res := extract(t, e, p, "application/zip", ".zip", ExtractOptions{})
	if n := len(strings.Split(res.Text, "\n")); n != 5000 {
		t.Fatalf("entries=%d", n)
	}
	// byte cap
	res = extract(t, e, p, "application/zip", ".zip", ExtractOptions{MaxTextBytes: 100})
	if len(res.Text) > 100 || len(res.Text) == 0 {
		t.Fatalf("len=%d", len(res.Text))
	}
}

func TestCorruptArchives(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	good := makeZip(t, "a.txt", "b.txt")
	goodTarGz := makeTar(t, true, "a.txt", "b.txt")
	goodTar := makeTar(t, false, "a.txt", "b.txt")
	cases := []struct {
		name, ext string
		data      []byte
	}{
		{"garbage.zip", ".zip", []byte("this is definitely not a zip file")},
		{"trunc.zip", ".zip", good[:len(good)/2]},
		{"garbage.tar.gz", ".gz", []byte("not gzip at all")},
		{"trunc.tar.gz", ".gz", goodTarGz[:len(goodTarGz)/2]},
		{"garbage.tar", ".tar", bytes.Repeat([]byte("zzzz"), 500)},
		{"trunc.tar", ".tar", goodTar[:700]},
		{"garbage.7z", ".7z", []byte("7z? no, just garbage bytes here, long enough to be read")},
		{"empty.7z", ".7z", nil},
		{"sig.7z", ".7z", append([]byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C, 0, 4}, bytes.Repeat([]byte{0xAA}, 64)...)},
	}
	for _, c := range cases {
		p := writeTemp(t, c.name, c.data)
		res, err := e.Extract(context.Background(), p, "application/octet-stream", c.ext, ExtractOptions{})
		if err != nil {
			t.Errorf("%s: unexpected error %v", c.name, err)
		}
		if !res.IsCorrupt {
			t.Errorf("%s: expected IsCorrupt, got %+v", c.name, res)
		}
	}
}

func TestPDFText(t *testing.T) {
	mr := &mockRunner{have: map[string]bool{"pdftotext": true}, handler: func(name string, args []string) ([]byte, error) {
		return []byte("Page   one\n\n\n\nPage two"), nil
	}}
	e := NewContentExtractor(mr)
	res := extract(t, e, "/d/a.pdf", "application/pdf", ".pdf", ExtractOptions{EnableOCR: true})
	if res.Text != "Page one\n\nPage two" {
		t.Fatalf("got %q", res.Text)
	}
	if got := strings.Join(mr.calls[0].Args, " "); got != "-q -enc UTF-8 /d/a.pdf -" {
		t.Fatalf("args %q", got)
	}
	if len(mr.calls) != 1 {
		t.Fatalf("OCR must not run when text exists: %v", mr.calls)
	}
}

func TestPDFMissingToolsGraceful(t *testing.T) {
	e := NewContentExtractor(&mockRunner{})
	res := extract(t, e, "/d/a.pdf", "application/pdf", ".pdf", ExtractOptions{EnableOCR: true})
	if res.Text != "" || res.IsCorrupt {
		t.Fatalf("%+v", res)
	}
	// pdftotext present but empty, OCR enabled but pdftoppm missing
	mr := &mockRunner{have: map[string]bool{"pdftotext": true, "tesseract": true}}
	res = extract(t, NewContentExtractor(mr), "/d/a.pdf", "application/pdf", ".pdf", ExtractOptions{EnableOCR: true})
	if res.Text != "" || mr.called("tesseract") != 0 {
		t.Fatalf("%+v %v", res, mr.calls)
	}
}

func TestScannedPDFOCR(t *testing.T) {
	var tmpDir string
	mr := &mockRunner{have: map[string]bool{"pdftotext": true, "pdftoppm": true, "tesseract": true}}
	mr.handler = func(name string, args []string) ([]byte, error) {
		switch name {
		case "pdftotext":
			return []byte("  \n "), nil
		case "pdftoppm":
			prefix := args[len(args)-1]
			tmpDir = filepath.Dir(prefix)
			if got := strings.Join(args[:7], " "); got != "-f 1 -l 5 -r 150 -png" {
				return nil, fmt.Errorf("bad pdftoppm args %q", got)
			}
			for i := 1; i <= 2; i++ {
				if err := os.WriteFile(fmt.Sprintf("%s-%d.png", prefix, i), []byte("png"), 0o644); err != nil {
					return nil, err
				}
			}
			return nil, nil
		case "tesseract":
			if args[1] != "stdout" || args[2] != "--psm" || args[3] != "3" {
				return nil, fmt.Errorf("bad tesseract args %v", args)
			}
			return []byte("OCR of " + filepath.Base(args[0])), nil
		}
		return nil, errors.New("unexpected " + name)
	}
	e := NewContentExtractor(mr)
	res := extract(t, e, "/d/scan.pdf", "application/pdf", ".pdf", ExtractOptions{EnableOCR: true})
	if res.Text != "OCR of page-1.png\n\nOCR of page-2.png" {
		t.Fatalf("got %q", res.Text)
	}
	if tmpDir == "" {
		t.Fatal("pdftoppm not called")
	}
	if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
		t.Fatalf("temp dir %s not removed (err=%v)", tmpDir, err)
	}

	// OCR disabled: scanned PDF yields nothing and never rasterizes.
	mr2 := &mockRunner{have: mr.have, handler: mr.handler}
	res = extract(t, NewContentExtractor(mr2), "/d/scan.pdf", "application/pdf", ".pdf", ExtractOptions{})
	if res.Text != "" || mr2.called("pdftoppm") != 0 {
		t.Fatalf("%+v %v", res, mr2.calls)
	}
}

func TestImageOCR(t *testing.T) {
	mr := &mockRunner{have: map[string]bool{"tesseract": true}, handler: func(name string, args []string) ([]byte, error) {
		return []byte("Hello   OCR\n\n\n"), nil
	}}
	e := NewContentExtractor(mr)
	res := extract(t, e, "/i/a.png", "image/png", ".png", ExtractOptions{EnableOCR: true})
	if res.Text != "Hello OCR" {
		t.Fatalf("got %q", res.Text)
	}
	if got := strings.Join(mr.calls[0].Args, " "); got != "/i/a.png stdout --psm 3" {
		t.Fatalf("args %q", got)
	}

	// disabled
	mr2 := &mockRunner{have: mr.have, handler: mr.handler}
	res = extract(t, NewContentExtractor(mr2), "/i/a.png", "image/png", ".png", ExtractOptions{})
	if res.Text != "" || len(mr2.calls) != 0 {
		t.Fatalf("OCR ran while disabled: %+v", mr2.calls)
	}
	// tesseract missing
	res = extract(t, NewContentExtractor(&mockRunner{}), "/i/a.png", "image/png", ".png", ExtractOptions{EnableOCR: true})
	if res.Text != "" || res.IsCorrupt {
		t.Fatalf("%+v", res)
	}
}

func TestContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewContentExtractor(&mockRunner{}).Extract(ctx, "x", "text/plain", ".txt", ExtractOptions{})
	if err == nil {
		t.Fatal("expected ctx error")
	}
}

func TestOSCmdRunnerBoundedOutput(t *testing.T) {
	r := &OSCmdRunner{MaxOutputBytes: 100}
	if _, err := r.LookPath("definitely-not-a-real-binary-xyz"); err == nil {
		t.Fatal("expected LookPath error")
	}
	if _, err := os.Stat(os.Args[0]); err != nil {
		t.Skip("no test binary path")
	}
	// Re-exec the test binary as a helper that floods stdout.
	t.Setenv("TAOG_RUNNER_HELPER", "flood")
	out, _, err := r.Run(context.Background(), os.Args[0], "-test.run=TestRunnerHelperProcess")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(out) != 100 {
		t.Fatalf("len(out)=%d, want 100", len(out))
	}
}

func TestRunnerHelperProcess(t *testing.T) {
	if os.Getenv("TAOG_RUNNER_HELPER") != "flood" {
		return
	}
	chunk := bytes.Repeat([]byte("a"), 4096)
	for i := 0; i < 64; i++ {
		os.Stdout.Write(chunk)
	}
	os.Exit(0)
}
