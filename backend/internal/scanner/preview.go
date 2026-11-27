package scanner

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/KarpelesLab/gowebp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	defaultThumbMaxDim  = 320
	defaultThumbQuality = 75
	maxDecodePixels     = 100_000_000 // refuse to decode absurdly large images
)

var cacheKeyRe = regexp.MustCompile(`^[A-Za-z0-9]{2,128}$`)

// MediaPreviewer implements Previewer: pure-Go WebP thumbnails for images and
// 4-frame filmstrips for videos (ffmpeg/ffprobe, skipped when absent).
type MediaPreviewer struct {
	runner  CmdRunner
	MaxDim  int     // default 320
	Quality float32 // default 75
}

// NewMediaPreviewer builds a previewer. A nil runner uses OSCmdRunner.
func NewMediaPreviewer(runner CmdRunner) *MediaPreviewer {
	if runner == nil {
		runner = &OSCmdRunner{}
	}
	return &MediaPreviewer{runner: runner, MaxDim: defaultThumbMaxDim, Quality: defaultThumbQuality}
}

var _ Previewer = (*MediaPreviewer)(nil)

func (p *MediaPreviewer) maxDim() int {
	if p.MaxDim <= 0 {
		return defaultThumbMaxDim
	}
	return p.MaxDim
}

func (p *MediaPreviewer) quality() float32 {
	if p.Quality <= 0 || p.Quality > 100 {
		return defaultThumbQuality
	}
	return p.Quality
}

// validCacheKey reports whether key is a safe alphanumeric/hex cache key.
func validCacheKey(key string) bool {
	if !cacheKeyRe.MatchString(key) {
		return false
	}
	return !strings.Contains(key, "..")
}

// Generate implements Previewer.
func (p *MediaPreviewer) Generate(ctx context.Context, absPath string, mimeType string, ext string, thumbDir string, cacheKey string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if !validCacheKey(cacheKey) {
		return "", false, fmt.Errorf("preview: invalid cache key %q", cacheKey)
	}
	if thumbDir == "" {
		return "", false, errors.New("preview: empty thumb dir")
	}
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if i := strings.IndexByte(mimeType, ';'); i >= 0 {
		mimeType = strings.TrimSpace(mimeType[:i])
	}

	if mimeType == "" || mimeType == "application/octet-stream" {
		if t := mime.TypeByExtension(normExt(ext)); t != "" {
			mimeType = strings.ToLower(t)
			if i := strings.IndexByte(mimeType, ';'); i >= 0 {
				mimeType = strings.TrimSpace(mimeType[:i])
			}
		}
	}

	shard := cacheKey[:2]
	var name string
	switch {
	case isThumbableImage(mimeType):
		name = cacheKey + ".webp"
	case strings.HasPrefix(mimeType, "video/"):
		name = cacheKey + "_filmstrip.webp"
	default:
		return "", false, nil
	}
	rel := shard + "/" + name
	outPath := filepath.Join(thumbDir, shard, name)

	if fi, err := os.Stat(outPath); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
		return rel, false, nil
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", false, err
	}

	if strings.HasPrefix(mimeType, "video/") {
		ok, corrupt, err := p.generateFilmstrip(ctx, absPath, outPath)
		if err != nil || !ok {
			return "", corrupt, err
		}
		return rel, false, nil
	}

	corrupt, err := p.generateImageThumb(absPath, outPath)
	if errors.Is(err, errImageTooLarge) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if corrupt {
		return "", true, nil
	}
	return rel, false, nil
}

func isThumbableImage(mime string) bool {
	switch mime {
	case "image/jpeg", "image/jpg", "image/pjpeg", "image/png", "image/gif", "image/webp":
		return true
	}
	return false
}

// errImageTooLarge marks a valid image that exceeds maxDecodePixels (skipped, not corrupt).
var errImageTooLarge = errors.New("image exceeds maximum decode size")

// generateImageThumb decodes absPath, downsizes it and writes a lossy WebP.
func (p *MediaPreviewer) generateImageThumb(absPath, outPath string) (corrupt bool, err error) {
	f, err := os.Open(absPath)
	if err != nil {
		return false, err
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return true, nil
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return true, nil
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxDecodePixels {
		// A valid but huge image (panorama, scan) is not corrupt; just skip the thumbnail.
		return false, errImageTooLarge
	}
	if _, err := f.Seek(0, 0); err != nil {
		return false, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return true, nil
	}

	img = p.downscale(img)
	return false, writeWebPAtomic(outPath, img, p.quality())
}

func (p *MediaPreviewer) downscale(src image.Image) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	max := p.maxDim()
	if w <= max && h <= max {
		return flattenToRGBA(src)
	}
	var nw, nh int
	if w >= h {
		nw = max
		nh = int(float64(h)*float64(max)/float64(w) + 0.5)
	} else {
		nh = max
		nw = int(float64(w)*float64(max)/float64(h) + 0.5)
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	return dst
}

// flattenToRGBA converts to a zero-origin RGBA so the encoder sees a simple image.
func flattenToRGBA(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func writeWebPAtomic(outPath string, img image.Image, quality float32) error {
	tmp, err := os.CreateTemp(filepath.Dir(outPath), ".tmp-*.webp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }

	if err := gowebp.Encode(tmp, img, &gowebp.Options{Lossy: true, Quality: quality, Method: 3}); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		cleanup()
		return err
	}
	return nil
}

// generateFilmstrip builds a 4-frame horizontal strip with ffprobe+ffmpeg.
// ok=false with corrupt=false means "skipped" (tool missing / ffmpeg failure).
func (p *MediaPreviewer) generateFilmstrip(ctx context.Context, absPath, outPath string) (ok bool, corrupt bool, err error) {
	ffprobe, perr := p.runner.LookPath("ffprobe")
	if perr != nil {
		return false, false, nil
	}
	ffmpeg, ferr := p.runner.LookPath("ffmpeg")
	if ferr != nil {
		return false, false, nil
	}

	stdout, _, rerr := p.runner.Run(ctx, ffprobe, "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", absPath)
	if rerr != nil {
		if cerr := ctx.Err(); cerr != nil {
			return false, false, cerr
		}
		return false, true, nil // ffprobe cannot read the container
	}
	dur, perr := strconv.ParseFloat(strings.TrimSpace(firstLine(string(stdout))), 64)
	if perr != nil || dur < 0 || math.IsNaN(dur) || math.IsInf(dur, 0) {
		dur = 0 // unknown duration (e.g. "N/A"): fall back to the first frame
	}

	fractions := []float64{0.10, 0.35, 0.65, 0.85}
	times := make([]string, len(fractions))
	for i, fr := range fractions {
		t := 0.0
		if dur >= 1 {
			t = dur * fr
		}
		times[i] = strconv.FormatFloat(t, 'f', 3, 64)
	}

	dim := p.maxDim()
	var fc strings.Builder
	for i := range fractions {
		fmt.Fprintf(&fc, "[%d:v]scale=%d:-2[v%d];", i, dim, i)
	}
	fc.WriteString("[v0][v1][v2][v3]hstack=inputs=4")

	tmp, terr := os.CreateTemp(filepath.Dir(outPath), ".tmp-*.webp")
	if terr != nil {
		return false, false, terr
	}
	tmpName := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpName)

	args := []string{"-v", "error"}
	for _, t := range times {
		args = append(args, "-ss", t, "-i", absPath)
	}
	args = append(args,
		"-filter_complex", fc.String(),
		"-frames:v", "1",
		"-c:v", "libwebp",
		"-q:v", strconv.Itoa(int(p.quality())),
		"-y", tmpName,
	)
	if _, _, rerr := p.runner.Run(ctx, ffmpeg, args...); rerr != nil {
		if cerr := ctx.Err(); cerr != nil {
			return false, false, cerr
		}
		return false, false, nil
	}
	if fi, serr := os.Stat(tmpName); serr != nil || fi.Size() == 0 {
		return false, false, nil
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		return false, false, err
	}
	return true, false, nil
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}
