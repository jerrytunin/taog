package scanner

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// MagicHeaderSize is the number of leading bytes read for content sniffing.
const MagicHeaderSize = 512

const (
	mimeEmpty  = "inode/x-empty"
	mimeOctet  = "application/octet-stream"
	mimeJPEG   = "image/jpeg"
	mimePNG    = "image/png"
	mimeGIF    = "image/gif"
	mimeWebP   = "image/webp"
	mimeBMP    = "image/bmp"
	mimeTIFF   = "image/tiff"
	mimePDF    = "application/pdf"
	mimeZIP    = "application/zip"
	mimeGZIP   = "application/gzip"
	mime7Z     = "application/x-7z-compressed"
	mimeRAR    = "application/vnd.rar"
	mimeXZ     = "application/x-xz"
	mimeBZip2  = "application/x-bzip2"
	mimeZstd   = "application/zstd"
	mimeTAR    = "application/x-tar"
	mimeMP4    = "video/mp4"
	mimeMOV    = "video/quicktime"
	mimeM4A    = "audio/mp4"
	mime3GP    = "video/3gpp"
	mimeHEIC   = "image/heic"
	mimeAVIF   = "image/avif"
	mimeMKV    = "video/x-matroska"
	mimeWebM   = "video/webm"
	mimeAVI    = "video/x-msvideo"
	mimeWAV    = "audio/wav"
	mimeFLAC   = "audio/flac"
	mimeOGG    = "audio/ogg"
	mimeMP3    = "audio/mpeg"
	mimeSQLite = "application/vnd.sqlite3"
	mimeELF    = "application/x-elf"
	mimePE     = "application/vnd.microsoft.portable-executable"
)

type extSet map[string]struct{}

func exts(list ...string) extSet {
	s := make(extSet, len(list))
	for _, e := range list {
		s[e] = struct{}{}
	}
	return s
}

// allowedExts lists the extensions considered consistent with a confidently
// sniffed MIME type. Anything outside the set is a mismatch.
var allowedExts = map[string]extSet{
	mimeJPEG: exts("jpg", "jpeg", "jpe", "jfif", "jif"),
	mimePNG:  exts("png", "apng"),
	mimeGIF:  exts("gif"),
	mimeWebP: exts("webp"),
	mimeBMP:  exts("bmp", "dib"),
	mimeTIFF: exts("tif", "tiff"),
	mimePDF:  exts("pdf", "ai"),
	mimeZIP: exts("zip", "docx", "xlsx", "pptx", "odt", "ods", "odp", "epub", "jar", "apk", "cbz", "vsix",
		"odg", "odf", "odb", "docm", "xlsm", "pptm", "dotx", "xltx", "potx", "ppsx", "war", "ear", "aar", "aab",
		"xpi", "crx", "whl", "nupkg", "kmz", "ipa", "appx", "msix", "3mf", "sketch", "key", "pages", "numbers",
		"mmap", "xmind", "zipx", "jmod", "egg", "idml", "fbx", "sb3", "mcpack", "mcworld", "love", "xapk"),
	mimeGZIP:  exts("gz", "tgz", "gzip", "svgz", "emz", "wmz", "vgz"),
	mime7Z:    exts("7z"),
	mimeRAR:   exts("rar", "cbr"),
	mimeXZ:    exts("xz", "txz", "lzma"),
	mimeBZip2: exts("bz2", "tbz", "tbz2", "bzip2"),
	mimeZstd:  exts("zst", "zstd", "tzst"),
	mimeTAR:   exts("tar", "cbt", "gem"),
	mimeMP4:   exts("mp4", "m4v", "m4a", "m4b", "m4p", "mov", "3gp", "3g2", "f4v", "mp4v", "mpg4", "qt", "heic", "heif", "avif"),
	mimeMOV:   exts("mov", "qt", "mp4", "m4v"),
	mimeM4A:   exts("m4a", "m4b", "m4p", "mp4", "aac", "m4r", "mov"),
	mime3GP:   exts("3gp", "3g2", "3gpp", "mp4", "mov"),
	mimeHEIC:  exts("heic", "heif", "hif", "heics", "heifs"),
	mimeAVIF:  exts("avif", "avifs", "heif"),
	mimeMKV:   exts("mkv", "mka", "mk3d", "webm"),
	mimeWebM:  exts("webm", "weba", "mkv", "mka"),
	mimeAVI:   exts("avi", "divx"),
	mimeWAV:   exts("wav", "wave", "bwf"),
	mimeFLAC:  exts("flac", "fla"),
	mimeOGG:   exts("ogg", "oga", "ogv", "ogx", "opus", "spx"),
	mimeMP3:   exts("mp3", "mp2", "mpga", "mp1", "aac", "flac", "wav", "aiff", "aif", "ape", "wv", "dsf", "opus"),
	mimeSQLite: exts("db", "sqlite", "sqlite3", "db3", "s3db", "sl3", "sqlitedb", "storedata", "anki2", "anki21",
		"kexi", "sdb", "dat", "cache", "edb", "ldb", "realm"),
	mimeELF: exts("elf", "so", "o", "ko", "bin", "out", "axf", "prx", "mod", "puff", "x86_64", "sh", "a"),
	mimePE: exts("exe", "dll", "sys", "scr", "ocx", "drv", "efi", "cpl", "ax", "mui", "acm", "tsp", "mun",
		"winmd", "node", "pyd", "vxd", "com", "fon", "bin", "mexw64", "dat", "tmp", "rll"),
}

// canonicalExts maps a sniffed MIME to its preferred extension.
var canonicalExts = map[string]string{
	mimeJPEG: "jpg", mimePNG: "png", mimeGIF: "gif", mimeWebP: "webp", mimeBMP: "bmp", mimeTIFF: "tiff",
	mimePDF: "pdf", mimeZIP: "zip", mimeGZIP: "gz", mime7Z: "7z", mimeRAR: "rar", mimeXZ: "xz",
	mimeBZip2: "bz2", mimeZstd: "zst", mimeTAR: "tar", mimeMP4: "mp4", mimeMOV: "mov", mimeM4A: "m4a",
	mime3GP: "3gp", mimeHEIC: "heic", mimeAVIF: "avif", mimeMKV: "mkv", mimeWebM: "webm", mimeAVI: "avi",
	mimeWAV: "wav", mimeFLAC: "flac", mimeOGG: "ogg", mimeMP3: "mp3", mimeSQLite: "sqlite",
	mimeELF: "elf", mimePE: "exe",
}

// SniffFile reads up to MagicHeaderSize bytes of absPath and classifies them.
// filename is used only for extension comparison.
func SniffFile(absPath string, filename string) (SniffResult, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return SniffResult{}, err
	}
	defer f.Close()

	buf := make([]byte, MagicHeaderSize)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return SniffResult{}, err
	}
	if filename == "" {
		filename = filepath.Base(absPath)
	}
	return SniffBytes(buf[:n], filename), nil
}

// SniffBytes classifies a header of up to MagicHeaderSize bytes.
func SniffBytes(header []byte, filename string) SniffResult {
	if len(header) > MagicHeaderSize {
		header = header[:MagicHeaderSize]
	}
	if len(header) == 0 {
		return SniffResult{MIME: mimeEmpty}
	}

	ext := fileExt(filename)
	mime, allowed, confident := matchSignature(header)
	if !confident {
		mime = stripMIMEParams(http.DetectContentType(header))
		return SniffResult{MIME: mime}
	}

	res := SniffResult{MIME: mime}
	if ext == "" {
		return res
	}
	if allowed == nil {
		allowed = allowedExts[mime]
	}
	if _, ok := allowed[ext]; ok {
		return res
	}
	if mime == mimeELF && isDigits(ext) { // libfoo.so.1
		return res
	}
	res.ExtMismatch = true
	res.CanonicalExt = canonicalExts[mime]
	return res
}

func fileExt(filename string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func stripMIMEParams(m string) string {
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = m[:i]
	}
	m = strings.TrimSpace(m)
	if m == "" {
		return mimeOctet
	}
	return m
}

// matchSignature returns the MIME of an explicit binary signature. allowed may
// override the default extension set for that MIME.
func matchSignature(h []byte) (mime string, allowed extSet, ok bool) {
	has := func(off int, sig string) bool {
		return len(h) >= off+len(sig) && string(h[off:off+len(sig)]) == sig
	}

	switch {
	case has(0, "\xFF\xD8\xFF"):
		return mimeJPEG, nil, true
	case has(0, "\x89PNG\r\n\x1a\n"):
		return mimePNG, nil, true
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return mimeGIF, nil, true
	case has(0, "RIFF") && has(8, "WEBP"):
		return mimeWebP, nil, true
	case has(0, "RIFF") && has(8, "AVI "):
		return mimeAVI, nil, true
	case has(0, "RIFF") && has(8, "WAVE"):
		return mimeWAV, nil, true
	case isBMP(h):
		return mimeBMP, nil, true
	case has(0, "II*\x00"), has(0, "MM\x00*"):
		return mimeTIFF, nil, true
	case has(0, "%PDF-"):
		return mimePDF, nil, true
	case has(0, "PK\x03\x04"), has(0, "PK\x05\x06"), has(0, "PK\x07\x08"):
		return mimeZIP, nil, true
	case has(0, "\x1f\x8b"):
		return mimeGZIP, nil, true
	case has(0, "7z\xBC\xAF\x27\x1C"):
		return mime7Z, nil, true
	case has(0, "Rar!\x1a\x07"):
		return mimeRAR, nil, true
	case has(0, "\xFD7zXZ\x00"):
		return mimeXZ, nil, true
	case has(0, "BZh") && len(h) > 3 && h[3] >= '1' && h[3] <= '9':
		return mimeBZip2, nil, true
	case has(0, "\x28\xB5\x2F\xFD"):
		return mimeZstd, nil, true
	case has(257, "ustar"):
		return mimeTAR, nil, true
	case has(4, "ftyp"):
		m := ftypMIME(h)
		return m, nil, true
	case has(0, "\x1A\x45\xDF\xA3"):
		if bytes.Contains(h[4:min(len(h), 64)], []byte("webm")) {
			return mimeWebM, nil, true
		}
		return mimeMKV, nil, true
	case has(0, "fLaC"):
		return mimeFLAC, nil, true
	case has(0, "OggS"):
		return mimeOGG, nil, true
	case has(0, "ID3"):
		return mimeMP3, nil, true
	case isMP3Frame(h):
		return mimeMP3, exts("mp3", "mp2", "mpga", "mp1"), true
	case has(0, "SQLite format 3\x00"):
		return mimeSQLite, nil, true
	case has(0, "\x7fELF"):
		return mimeELF, nil, true
	case isPE(h):
		return mimePE, nil, true
	}
	return "", nil, false
}

func isBMP(h []byte) bool {
	if len(h) < 18 || h[0] != 'B' || h[1] != 'M' {
		return false
	}
	if h[6] != 0 || h[7] != 0 || h[8] != 0 || h[9] != 0 {
		return false
	}
	switch binary.LittleEndian.Uint32(h[14:18]) {
	case 12, 40, 52, 56, 64, 108, 124:
		return true
	}
	return false
}

func isMP3Frame(h []byte) bool {
	if len(h) < 4 || h[0] != 0xFF || h[1]&0xE0 != 0xE0 {
		return false
	}
	version := (h[1] >> 3) & 3
	layer := (h[1] >> 1) & 3
	bitrate := h[2] >> 4
	sample := (h[2] >> 2) & 3
	return version != 1 && layer != 0 && bitrate != 0x0F && bitrate != 0 && sample != 3
}

func isPE(h []byte) bool {
	if len(h) < 0x40 || h[0] != 'M' || h[1] != 'Z' {
		return false
	}
	lfanew := int(binary.LittleEndian.Uint32(h[0x3C:0x40]))
	if lfanew < 0x40 || lfanew > 1<<20 {
		return false
	}
	if lfanew+4 <= len(h) {
		return string(h[lfanew:lfanew+4]) == "PE\x00\x00"
	}
	return true
}

// ftypMIME classifies an ISO base media file by its major/compatible brands.
func ftypMIME(h []byte) string {
	if len(h) < 12 {
		return mimeMP4
	}
	major := string(h[8:12])
	size := int(binary.BigEndian.Uint32(h[0:4]))
	var compat []string
	if size >= 16 && size <= len(h) {
		for off := 16; off+4 <= size; off += 4 {
			compat = append(compat, string(h[off:off+4]))
		}
	}
	hasBrand := func(b string) bool {
		if major == b {
			return true
		}
		for _, c := range compat {
			if c == b {
				return true
			}
		}
		return false
	}
	switch {
	case major == "avif" || major == "avis":
		return mimeAVIF
	case major == "heic" || major == "heix" || major == "hevc" || major == "hevx" || major == "heim" ||
		major == "heis" || major == "hevm" || major == "hevs":
		return mimeHEIC
	case major == "mif1" || major == "msf1":
		if hasBrand("avif") || hasBrand("avis") {
			return mimeAVIF
		}
		return mimeHEIC
	case major == "qt  ":
		return mimeMOV
	case major == "M4A " || major == "M4B " || major == "M4P ":
		return mimeM4A
	case strings.HasPrefix(major, "3gp") || strings.HasPrefix(major, "3g2"):
		return mime3GP
	}
	return mimeMP4
}
