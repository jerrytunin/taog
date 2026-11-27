package scanner

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func magicPad(b []byte, n int) []byte {
	out := make([]byte, n)
	copy(out, b)
	return out
}

func magicFtyp(brand string, compat ...string) []byte {
	size := 16 + 4*len(compat)
	b := make([]byte, size)
	binary.BigEndian.PutUint32(b[0:4], uint32(size))
	copy(b[4:8], "ftyp")
	copy(b[8:12], brand)
	for i, c := range compat {
		copy(b[16+4*i:], c)
	}
	return magicPad(b, 64)
}

func magicRiff(kind string) []byte {
	b := []byte("RIFF\x24\x00\x00\x00" + kind)
	return magicPad(b, 64)
}

func magicPE() []byte {
	b := make([]byte, 128)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3C:], 0x80-0x10)
	copy(b[0x70:], "PE\x00\x00")
	return b
}

func magicTar() []byte {
	b := make([]byte, 512)
	copy(b, "file.txt")
	copy(b[257:], "ustar\x0000")
	return b
}

func magicBMP() []byte {
	b := make([]byte, 64)
	copy(b, "BM")
	binary.LittleEndian.PutUint32(b[14:], 40)
	return b
}

func TestSniffBytesSignatures(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		header []byte
		file   string
		mime   string
	}{
		{"jpeg", magicPad([]byte("\xFF\xD8\xFF\xE0"), 32), "a.jpg", "image/jpeg"},
		{"png", magicPad([]byte("\x89PNG\r\n\x1a\n"), 32), "a.png", "image/png"},
		{"gif87", magicPad([]byte("GIF87a"), 32), "a.gif", "image/gif"},
		{"gif89", magicPad([]byte("GIF89a"), 32), "a.gif", "image/gif"},
		{"webp", magicRiff("WEBPVP8 "), "a.webp", "image/webp"},
		{"bmp", magicBMP(), "a.bmp", "image/bmp"},
		{"tiff-le", magicPad([]byte("II*\x00"), 32), "a.tif", "image/tiff"},
		{"tiff-be", magicPad([]byte("MM\x00*"), 32), "a.tiff", "image/tiff"},
		{"pdf", magicPad([]byte("%PDF-1.7\n"), 32), "a.pdf", "application/pdf"},
		{"zip", magicPad([]byte("PK\x03\x04"), 32), "a.zip", "application/zip"},
		{"gzip", magicPad([]byte("\x1f\x8b\x08"), 32), "a.gz", "application/gzip"},
		{"7z", magicPad([]byte("7z\xBC\xAF\x27\x1C"), 32), "a.7z", "application/x-7z-compressed"},
		{"rar", magicPad([]byte("Rar!\x1a\x07\x01\x00"), 32), "a.rar", "application/vnd.rar"},
		{"xz", magicPad([]byte("\xFD7zXZ\x00"), 32), "a.xz", "application/x-xz"},
		{"bzip2", magicPad([]byte("BZh9"), 32), "a.bz2", "application/x-bzip2"},
		{"zstd", magicPad([]byte("\x28\xB5\x2F\xFD"), 32), "a.zst", "application/zstd"},
		{"tar", magicTar(), "a.tar", "application/x-tar"},
		{"mp4", magicFtyp("isom", "mp42"), "a.mp4", "video/mp4"},
		{"mov", magicFtyp("qt  "), "a.mov", "video/quicktime"},
		{"m4a", magicFtyp("M4A "), "a.m4a", "audio/mp4"},
		{"3gp", magicFtyp("3gp5"), "a.3gp", "video/3gpp"},
		{"heic", magicFtyp("heic", "mif1"), "a.heic", "image/heic"},
		{"avif", magicFtyp("avif"), "a.avif", "image/avif"},
		{"avif-compat", magicFtyp("mif1", "avif"), "a.avif", "image/avif"},
		{"mkv", magicPad([]byte("\x1A\x45\xDF\xA3\x01\x00\x00\x00matroska"), 64), "a.mkv", "video/x-matroska"},
		{"webm", magicPad([]byte("\x1A\x45\xDF\xA3\x01\x00\x00\x00\x42\x82\x84webm"), 64), "a.webm", "video/webm"},
		{"avi", magicRiff("AVI LIST"), "a.avi", "video/x-msvideo"},
		{"wav", magicRiff("WAVEfmt "), "a.wav", "audio/wav"},
		{"flac", magicPad([]byte("fLaC"), 32), "a.flac", "audio/flac"},
		{"ogg", magicPad([]byte("OggS\x00"), 32), "a.ogg", "audio/ogg"},
		{"mp3-id3", magicPad([]byte("ID3\x03\x00"), 32), "a.mp3", "audio/mpeg"},
		{"mp3-frame", magicPad([]byte{0xFF, 0xFB, 0x90, 0x64}, 32), "a.mp3", "audio/mpeg"},
		{"sqlite", magicPad([]byte("SQLite format 3\x00"), 100), "a.db", "application/vnd.sqlite3"},
		{"elf", magicPad([]byte("\x7fELF\x02\x01\x01"), 64), "a.so", "application/x-elf"},
		{"pe", magicPE(), "a.exe", "application/vnd.microsoft.portable-executable"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SniffBytes(tc.header, tc.file)
			if got.MIME != tc.mime {
				t.Fatalf("MIME = %q, want %q", got.MIME, tc.mime)
			}
			if got.ExtMismatch || got.CanonicalExt != "" {
				t.Fatalf("unexpected mismatch for matching extension: %+v", got)
			}
		})
	}
}

func TestSniffBytesFallbackAndText(t *testing.T) {
	t.Parallel()
	got := SniffBytes([]byte("hello world, this is plain text\n"), "notes.txt")
	if got.MIME != "text/plain" || got.ExtMismatch {
		t.Fatalf("plain text: %+v", got)
	}
	// text with a "wrong" extension never flags
	got = SniffBytes([]byte("hello world\n"), "notes.png")
	if got.MIME != "text/plain" || got.ExtMismatch || got.CanonicalExt != "" {
		t.Fatalf("text/* must not mismatch: %+v", got)
	}
	got = SniffBytes([]byte("<!DOCTYPE html><html><body>x</body></html>"), "x.html")
	if got.MIME != "text/html" {
		t.Fatalf("html charset stripped: %+v", got)
	}
	got = SniffBytes([]byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06}, "x.png")
	if got.MIME != "application/octet-stream" || got.ExtMismatch {
		t.Fatalf("octet-stream must not mismatch: %+v", got)
	}
}

func TestSniffBytesEmptyAndExtensionless(t *testing.T) {
	t.Parallel()
	got := SniffBytes(nil, "empty.png")
	if got.MIME != "inode/x-empty" || got.ExtMismatch {
		t.Fatalf("empty: %+v", got)
	}
	got = SniffBytes(magicPad([]byte("\xFF\xD8\xFF"), 16), "README")
	if got.MIME != "image/jpeg" || got.ExtMismatch {
		t.Fatalf("extensionless: %+v", got)
	}
}

func TestSniffBytesMismatch(t *testing.T) {
	t.Parallel()
	got := SniffBytes(magicPad([]byte("\xFF\xD8\xFF"), 16), "photo.png")
	if got.MIME != "image/jpeg" || !got.ExtMismatch || got.CanonicalExt != "jpg" {
		t.Fatalf("jpeg-as-png: %+v", got)
	}
	got = SniffBytes(magicPad([]byte("\x89PNG\r\n\x1a\n"), 16), "notes.TXT")
	if !got.ExtMismatch || got.CanonicalExt != "png" {
		t.Fatalf("png-as-txt: %+v", got)
	}
	// case-insensitive match is fine
	got = SniffBytes(magicPad([]byte("\xFF\xD8\xFF"), 16), "PHOTO.JPG")
	if got.ExtMismatch {
		t.Fatalf("uppercase ext flagged: %+v", got)
	}
	got = SniffBytes(magicPad([]byte("%PDF-1.4"), 16), "file.zip")
	if !got.ExtMismatch || got.CanonicalExt != "pdf" {
		t.Fatalf("pdf-as-zip: %+v", got)
	}
}

func TestSniffBytesZipAllowlist(t *testing.T) {
	t.Parallel()
	zip := magicPad([]byte("PK\x03\x04"), 32)
	for _, e := range []string{"zip", "docx", "xlsx", "pptx", "odt", "ods", "odp", "epub", "jar", "apk", "cbz", "vsix"} {
		if got := SniffBytes(zip, "file."+e); got.MIME != "application/zip" || got.ExtMismatch {
			t.Fatalf("%s should be allowed for zip: %+v", e, got)
		}
	}
	got := SniffBytes(zip, "file.jpg")
	if !got.ExtMismatch || got.CanonicalExt != "zip" {
		t.Fatalf("zip-as-jpg: %+v", got)
	}
}

func TestSniffBytesELFVersionedSoAndTruncation(t *testing.T) {
	t.Parallel()
	elf := magicPad([]byte("\x7fELF"), 32)
	if got := SniffBytes(elf, "libc.so.6"); got.ExtMismatch {
		t.Fatalf("versioned .so flagged: %+v", got)
	}
	// header longer than MagicHeaderSize is truncated safely
	big := append(magicPad([]byte("%PDF-"), 16), bytes.Repeat([]byte("x"), 4096)...)
	if got := SniffBytes(big, "a.pdf"); got.MIME != "application/pdf" {
		t.Fatalf("big header: %+v", got)
	}
	// weak 2-byte signatures are not trusted
	if _, _, ok := matchSignature([]byte("BM is not a bitmap")); ok {
		t.Fatal("BM text misdetected by explicit matcher")
	}
	if got := SniffBytes(magicPad([]byte("MZ"), 16), "a.txt"); got.MIME == "application/vnd.microsoft.portable-executable" {
		t.Fatalf("short MZ misdetected: %+v", got)
	}
}

func TestSniffFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	pngPath := filepath.Join(dir, "image.dat")
	if err := os.WriteFile(pngPath, append(magicPad([]byte("\x89PNG\r\n\x1a\n"), 16), bytes.Repeat([]byte{1}, 2000)...), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := SniffFile(pngPath, "image.dat")
	if err != nil || got.MIME != "image/png" || !got.ExtMismatch || got.CanonicalExt != "png" {
		t.Fatalf("SniffFile png: %+v %v", got, err)
	}

	emptyPath := filepath.Join(dir, "empty.bin")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = SniffFile(emptyPath, "empty.bin")
	if err != nil || got.MIME != "inode/x-empty" || got.ExtMismatch {
		t.Fatalf("SniffFile empty: %+v %v", got, err)
	}

	shortPath := filepath.Join(dir, "short.txt")
	if err := os.WriteFile(shortPath, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = SniffFile(shortPath, "short.txt")
	if err != nil || got.MIME != "text/plain" {
		t.Fatalf("SniffFile short: %+v %v", got, err)
	}

	if _, err := SniffFile(filepath.Join(dir, "missing"), "missing"); err == nil {
		t.Fatal("expected error for missing file")
	}
}
