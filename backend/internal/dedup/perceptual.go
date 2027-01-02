package dedup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "image/gif"
	_ "image/jpeg"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/scanner"
)

const (
	maxImagePixels        = 100_000_000
	defaultMaxDistance    = 8
	defaultAudioTolerance = 2.0
	defaultPerceptualConc = 4
	phashBatchSize        = 500

	dctSize  = 32
	dctLow   = 8
	videoFrs = 4
)

// ErrImageTooLarge is returned when an image exceeds the decompression-bomb pixel budget.
var ErrImageTooLarge = errors.New("image exceeds maximum pixel count")

// ---------------------------------------------------------------------------
// Image hashing
// ---------------------------------------------------------------------------

// scaleGray resamples img to w x h grayscale. Large sources are first halved repeatedly
// (an exact 2x2 box average with ApproxBiLinear) so the final resample does not alias,
// which keeps hashes stable across resized copies.
func scaleGray(img image.Image, w, h int) *image.Gray {
	cur := img
	for {
		b := cur.Bounds()
		cw, ch := b.Dx(), b.Dy()
		nw, nh := cw, ch
		if cw >= 2*w {
			nw = cw / 2
		}
		if ch >= 2*h {
			nh = ch / 2
		}
		if nw == cw && nh == ch {
			break
		}
		dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), cur, b, xdraw.Src, nil)
		cur = dst
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(rgba, rgba.Bounds(), cur, cur.Bounds(), xdraw.Src, nil)
	out := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.SetGray(x, y, color.GrayModel.Convert(rgba.RGBAAt(x, y)).(color.Gray))
		}
	}
	return out
}

var dctCos = func() [dctLow][dctSize]float64 {
	var t [dctLow][dctSize]float64
	for u := 0; u < dctLow; u++ {
		for x := 0; x < dctSize; x++ {
			t[u][x] = math.Cos(float64(2*x+1) * float64(u) * math.Pi / (2 * dctSize))
		}
	}
	return t
}()

// ComputePHash returns a 64-bit DCT perceptual hash: the image is reduced to 32x32 luminance,
// transformed with a separable 2D type-II DCT, and the low-frequency 8x8 block is thresholded
// against the median of its 63 AC coefficients. Bit 63 is coefficient [0][0].
func ComputePHash(img image.Image) uint64 {
	if img == nil || img.Bounds().Empty() {
		return 0
	}
	g := scaleGray(img, dctSize, dctSize)

	// Row pass: only the first dctLow horizontal frequencies are needed.
	var tmp [dctSize][dctLow]float64
	for y := 0; y < dctSize; y++ {
		for u := 0; u < dctLow; u++ {
			var sum float64
			for x := 0; x < dctSize; x++ {
				sum += float64(g.Pix[y*g.Stride+x]) * dctCos[u][x]
			}
			tmp[y][u] = sum
		}
	}
	// Column pass.
	var coef [dctLow * dctLow]float64
	for v := 0; v < dctLow; v++ {
		for u := 0; u < dctLow; u++ {
			var sum float64
			for y := 0; y < dctSize; y++ {
				sum += tmp[y][u] * dctCos[v][y]
			}
			if math.Abs(sum) < 1e-6 {
				sum = 0
			}
			coef[v*dctLow+u] = sum
		}
	}

	ac := make([]float64, 0, len(coef)-1)
	ac = append(ac, coef[1:]...)
	sort.Float64s(ac)
	median := ac[len(ac)/2]

	var hash uint64
	for i, c := range coef {
		if c > median {
			hash |= 1 << uint(63-i)
		}
	}
	return hash
}

// ComputeDHash returns a 64-bit difference hash from a 9x8 grayscale reduction: each bit is
// set when a pixel is brighter than its right neighbour.
func ComputeDHash(img image.Image) uint64 {
	if img == nil || img.Bounds().Empty() {
		return 0
	}
	g := scaleGray(img, 9, 8)
	var hash uint64
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			hash <<= 1
			if g.GrayAt(x, y).Y > g.GrayAt(x+1, y).Y {
				hash |= 1
			}
		}
	}
	return hash
}

// HammingDistance counts differing bits between two 64-bit hashes.
func HammingDistance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

// ComputeImagePHashFile decodes an image file and returns its pHash. Images above 100 megapixels
// are rejected before decoding to avoid decompression bombs.
func ComputeImagePHashFile(absPath string) (uint64, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, fmt.Errorf("decode config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, errors.New("image has empty dimensions")
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return 0, ErrImageTooLarge
	}
	if _, err := f.Seek(0, 0); err != nil {
		return 0, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return 0, fmt.Errorf("decode image: %w", err)
	}
	return ComputePHash(img), nil
}

// ---------------------------------------------------------------------------
// Video keyframe hashing
// ---------------------------------------------------------------------------

func frameHash16(img image.Image) uint16 {
	if img == nil || img.Bounds().Empty() {
		return 0
	}
	g := scaleGray(img, 5, 4)
	var h uint16
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			h <<= 1
			if g.GrayAt(x, y).Y > g.GrayAt(x+1, y).Y {
				h |= 1
			}
		}
	}
	return h
}

// ComputeVideoKeyframeHash packs a 16-bit (5x4 -> 4x4 horizontal difference) hash of each of up
// to four frames into 64 bits, first frame in the most significant bits. Missing frames hash to 0.
func ComputeVideoKeyframeHash(frames []image.Image) uint64 {
	var out uint64
	for i := 0; i < videoFrs; i++ {
		var h uint16
		if i < len(frames) {
			h = frameHash16(frames[i])
		}
		out |= uint64(h) << uint(48-16*i)
	}
	return out
}

func parseDuration(raw string) (float64, error) {
	d, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return 0, fmt.Errorf("parse duration %q: %w", strings.TrimSpace(raw), err)
	}
	if math.IsNaN(d) || math.IsInf(d, 0) || d < 0 {
		return 0, fmt.Errorf("invalid duration %v", d)
	}
	return d, nil
}

// ComputeVideoPHash extracts four keyframes (at 20/40/60/80% of the duration, or at 0 for clips
// shorter than one second) with ffmpeg and hashes them. ok is false with a nil error when ffprobe
// or ffmpeg is unavailable so callers can skip gracefully.
func ComputeVideoPHash(ctx context.Context, runner scanner.CmdRunner, absPath string) (hash uint64, ok bool, err error) {
	if runner == nil {
		runner = &scanner.OSCmdRunner{}
	}
	if _, e := runner.LookPath("ffprobe"); e != nil {
		return 0, false, nil
	}
	if _, e := runner.LookPath("ffmpeg"); e != nil {
		return 0, false, nil
	}

	stdout, stderr, runErr := runner.Run(ctx, "ffprobe", "-v", "error", "-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1", absPath)
	if runErr != nil {
		return 0, false, fmt.Errorf("ffprobe: %w: %s", runErr, strings.TrimSpace(string(stderr)))
	}
	dur, err := parseDuration(string(stdout))
	if err != nil {
		return 0, false, err
	}

	frames := make([]image.Image, 0, videoFrs)
	for _, pct := range []float64{0.2, 0.4, 0.6, 0.8} {
		t := 0.0
		if dur >= 1 {
			t = dur * pct
		}
		out, errOut, runErr := runner.Run(ctx, "ffmpeg", "-v", "error", "-ss", strconv.FormatFloat(t, 'f', 3, 64),
			"-i", absPath, "-vf", "scale=256:-2", "-frames:v", "1", "-f", "image2pipe", "-vcodec", "png", "-")
		if runErr != nil {
			return 0, false, fmt.Errorf("ffmpeg frame at %.3fs: %w: %s", t, runErr, strings.TrimSpace(string(errOut)))
		}
		img, decErr := png.Decode(bytes.NewReader(out))
		if decErr != nil {
			return 0, false, fmt.Errorf("decode frame at %.3fs: %w", t, decErr)
		}
		frames = append(frames, img)
	}
	return ComputeVideoKeyframeHash(frames), true, nil
}

// ---------------------------------------------------------------------------
// Audio similarity
// ---------------------------------------------------------------------------

// AudioSignature carries the metadata and optional Chromaprint fingerprint of one audio file.
type AudioSignature struct {
	FileID      int64   `json:"file_id"`
	DurationSec float64 `json:"duration_sec"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	Album       string  `json:"album"`
	Fingerprint string  `json:"fingerprint"`
}

type ffprobeAudio struct {
	Format struct {
		Duration string            `json:"duration"`
		Tags     map[string]string `json:"tags"`
	} `json:"format"`
}

// ProbeAudioSignature reads duration and tags with ffprobe and, when fpcalc is installed, a
// Chromaprint fingerprint. ok is false with a nil error when ffprobe is unavailable.
func ProbeAudioSignature(ctx context.Context, runner scanner.CmdRunner, fileID int64, absPath string) (AudioSignature, bool, error) {
	sig := AudioSignature{FileID: fileID}
	if runner == nil {
		runner = &scanner.OSCmdRunner{}
	}
	if _, e := runner.LookPath("ffprobe"); e != nil {
		return sig, false, nil
	}
	stdout, stderr, err := runner.Run(ctx, "ffprobe", "-v", "error", "-show_entries",
		"format=duration:format_tags=title,artist,album", "-of", "json", absPath)
	if err != nil {
		return sig, false, fmt.Errorf("ffprobe: %w: %s", err, strings.TrimSpace(string(stderr)))
	}
	var parsed ffprobeAudio
	if err := json.Unmarshal(stdout, &parsed); err != nil {
		return sig, false, fmt.Errorf("parse ffprobe json: %w", err)
	}
	if strings.TrimSpace(parsed.Format.Duration) != "" {
		if d, err := parseDuration(parsed.Format.Duration); err == nil {
			sig.DurationSec = d
		}
	}
	for k, v := range parsed.Format.Tags {
		switch strings.ToLower(k) {
		case "title":
			sig.Title = strings.TrimSpace(v)
		case "artist":
			sig.Artist = strings.TrimSpace(v)
		case "album":
			sig.Album = strings.TrimSpace(v)
		}
	}

	if _, e := runner.LookPath("fpcalc"); e == nil {
		if out, _, runErr := runner.Run(ctx, "fpcalc", "-plain", absPath); runErr == nil {
			sig.Fingerprint = strings.TrimSpace(string(out))
		}
	}
	return sig, true, nil
}

func normalizeTag(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type unionFind struct{ parent []int }

func newUnionFind(n int) *unionFind {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return &unionFind{parent: p}
}

func (u *unionFind) find(x int) int {
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]]
		x = u.parent[x]
	}
	return x
}

func (u *unionFind) union(a, b int) {
	ra, rb := u.find(a), u.find(b)
	if ra != rb {
		u.parent[rb] = ra
	}
}

// ClusterAudio groups audio files that share an identical non-empty fingerprint, or share a
// normalized (title, artist) pair with durations chained within durationToleranceSec
// (default 2s when <= 0). Only clusters of two or more files are returned.
func ClusterAudio(sigs []AudioSignature, durationToleranceSec float64) []PerceptualCluster {
	if durationToleranceSec <= 0 {
		durationToleranceSec = defaultAudioTolerance
	}
	uf := newUnionFind(len(sigs))

	byFP := make(map[string]int)
	byMeta := make(map[string][]int)
	for i, s := range sigs {
		if s.Fingerprint != "" {
			if j, ok := byFP[s.Fingerprint]; ok {
				uf.union(j, i)
			} else {
				byFP[s.Fingerprint] = i
			}
		}
		title := normalizeTag(s.Title)
		if title == "" {
			continue
		}
		key := title + "\x00" + normalizeTag(s.Artist)
		byMeta[key] = append(byMeta[key], i)
	}
	for _, idxs := range byMeta {
		sort.Slice(idxs, func(a, b int) bool { return sigs[idxs[a]].DurationSec < sigs[idxs[b]].DurationSec })
		for k := 1; k < len(idxs); k++ {
			if sigs[idxs[k]].DurationSec-sigs[idxs[k-1]].DurationSec <= durationToleranceSec {
				uf.union(idxs[k-1], idxs[k])
			}
		}
	}

	groups := make(map[int][]int64)
	for i, s := range sigs {
		r := uf.find(i)
		groups[r] = append(groups[r], s.FileID)
	}
	out := make([]PerceptualCluster, 0)
	for _, ids := range groups {
		if len(ids) < 2 {
			continue
		}
		sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
		out = append(out, PerceptualCluster{MediaType: "audio", AnchorFileID: ids[0], HammingDistance: 0, FileIDs: ids})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].AnchorFileID < out[b].AnchorFileID })
	return out
}

// ---------------------------------------------------------------------------
// Clustering engine
// ---------------------------------------------------------------------------

// HashedMedia is one file's perceptual hash prepared for clustering.
type HashedMedia struct {
	FileID    int64
	SizeBytes int64
	PHash     uint64
	MediaType string
}

// PerceptualEngine indexes perceptual hashes and clusters visually / aurally similar media.
type PerceptualEngine struct {
	store       *db.Store
	runner      scanner.CmdRunner
	concurrency int
}

// NewPerceptualEngine builds an engine; runner defaults to the OS runner and concurrency to 4.
func NewPerceptualEngine(store *db.Store, runner scanner.CmdRunner, concurrency int) *PerceptualEngine {
	if runner == nil {
		runner = &scanner.OSCmdRunner{}
	}
	if concurrency <= 0 {
		concurrency = defaultPerceptualConc
	}
	return &PerceptualEngine{store: store, runner: runner, concurrency: concurrency}
}

// resolvePaths maps source id -> a safe absolute-path resolver.
func (e *PerceptualEngine) resolvePaths(ctx context.Context) (map[int64]string, error) {
	sources, err := e.store.ListSources(ctx)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	roots := make(map[int64]string, len(sources))
	for _, s := range sources {
		roots[s.ID] = s.RootPath
	}
	return roots, nil
}

// safeJoin joins root and a POSIX rel_path, refusing anything that resolves outside root
// (lexically or through symlinks).
func safeJoin(root, rel string) (string, bool) {
	if root == "" || rel == "" {
		return "", false
	}
	cleanRoot := filepath.Clean(root)
	abs := filepath.Join(cleanRoot, filepath.FromSlash(rel))
	if !within(cleanRoot, abs) {
		return "", false
	}
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", false
	}
	realFile, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	if !within(realRoot, realFile) {
		return "", false
	}
	return abs, true
}

func within(root, target string) bool {
	r, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}

func mediaTypeOfMime(mime string) string {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return "image"
	case strings.HasPrefix(mime, "video/"):
		return "video"
	case strings.HasPrefix(mime, "audio/"):
		return "audio"
	}
	return ""
}

type perceptualHashJob struct {
	id   int64
	path string
	kind string
}

type perceptualHashResult struct {
	id   int64
	hash uint64
	ok   bool
}

// IndexMediaHashes computes and stores pHashes for non-corrupt images and videos that lack one.
// sourceID <= 0 covers all sources. Files that cannot be hashed (unsupported format, missing
// ffmpeg, unreadable) are counted as skipped and retried on later runs. If ctx is cancelled the
// hashes computed so far are still persisted and ctx.Err() is returned.
func (e *PerceptualEngine) IndexMediaHashes(ctx context.Context, sourceID int64) (indexed int, skipped int, err error) {
	files, err := e.store.ListMediaFilesNeedingPHash(ctx, sourceID)
	if err != nil {
		return 0, 0, err
	}
	if len(files) == 0 {
		return 0, 0, nil
	}
	roots, err := e.resolvePaths(ctx)
	if err != nil {
		return 0, 0, err
	}

	jobs := make(chan perceptualHashJob)
	results := make(chan perceptualHashResult)
	var wg sync.WaitGroup
	for i := 0; i < e.concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				r := perceptualHashResult{id: j.id}
				if ctx.Err() == nil {
					switch j.kind {
					case "image":
						if h, herr := ComputeImagePHashFile(j.path); herr == nil {
							r.hash, r.ok = h, true
						}
					case "video":
						if h, ok, herr := ComputeVideoPHash(ctx, e.runner, j.path); herr == nil && ok {
							r.hash, r.ok = h, true
						}
					}
				}
				results <- r
			}
		}()
	}

	go func() {
		defer close(jobs)
		for _, f := range files {
			var job perceptualHashJob
			path, ok := "", false
			if root, has := roots[f.SourceID]; has {
				path, ok = safeJoin(root, f.RelPath)
			}
			kind := mediaTypeOfMime(f.MagicMime)
			if ok && (kind == "image" || kind == "video") {
				job = perceptualHashJob{id: f.ID, path: path, kind: kind}
			} else {
				job = perceptualHashJob{id: f.ID}
			}
			select {
			case jobs <- job:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	pending := make(map[int64]int64, phashBatchSize)
	var flushErr error
	flush := func() {
		if len(pending) == 0 || flushErr != nil {
			return
		}
		// Persist with a fresh context so partial progress survives cancellation.
		flushErr = e.store.UpdatePHashesBatch(context.WithoutCancel(ctx), pending)
		if flushErr == nil {
			indexed += len(pending)
		}
		pending = make(map[int64]int64, phashBatchSize)
	}
	processed := 0
	for r := range results {
		processed++
		if r.ok {
			pending[r.id] = int64(r.hash)
			if len(pending) >= phashBatchSize {
				flush()
			}
		} else if ctx.Err() == nil {
			skipped++
		}
	}
	flush()

	if flushErr != nil {
		return indexed, skipped, flushErr
	}
	if cerr := ctx.Err(); cerr != nil {
		return indexed, skipped, cerr
	}
	return indexed, skipped, nil
}

// ClusterByPHash groups items whose hashes are linked by Hamming distance <= maxDistance
// (single-linkage connected components; maxDistance <= 0 means 8). When mediaType is non-empty
// only items of that type are clustered; when empty, images and videos are clustered separately.
// The anchor is the largest file (lowest FileID on ties) and HammingDistance is the largest
// distance between a member and the anchor. Only clusters of two or more files are returned.
func (e *PerceptualEngine) ClusterByPHash(mediaType string, items []HashedMedia, maxDistance int) []PerceptualCluster {
	return ClusterByPHash(mediaType, items, maxDistance)
}

// ClusterByPHash is the engine-independent implementation of PerceptualEngine.ClusterByPHash.
func ClusterByPHash(mediaType string, items []HashedMedia, maxDistance int) []PerceptualCluster {
	if maxDistance <= 0 {
		maxDistance = defaultMaxDistance
	}
	if maxDistance > 64 {
		maxDistance = 64
	}
	partitions := make(map[string][]HashedMedia)
	for _, it := range items {
		t := it.MediaType
		if t == "" {
			t = mediaType
		}
		if mediaType != "" && t != mediaType {
			continue
		}
		partitions[t] = append(partitions[t], it)
	}
	types := make([]string, 0, len(partitions))
	for t := range partitions {
		types = append(types, t)
	}
	sort.Strings(types)

	out := make([]PerceptualCluster, 0)
	for _, t := range types {
		out = append(out, clusterPartition(t, partitions[t], maxDistance)...)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].MediaType != out[b].MediaType {
			return out[a].MediaType < out[b].MediaType
		}
		return out[a].AnchorFileID < out[b].AnchorFileID
	})
	return out
}

func clusterPartition(mediaType string, items []HashedMedia, maxDistance int) []PerceptualCluster {
	if len(items) < 2 {
		return nil
	}
	uf := newUnionFind(len(items))

	// Collapse identical hashes first; compare only unique hashes below.
	firstByHash := make(map[uint64]int)
	var uniq []int
	for i, it := range items {
		if j, ok := firstByHash[it.PHash]; ok {
			uf.union(j, i)
		} else {
			firstByHash[it.PHash] = i
			uniq = append(uniq, i)
		}
	}

	link := func(a, b int) {
		if HammingDistance(items[a].PHash, items[b].PHash) <= maxDistance {
			uf.union(a, b)
		}
	}
	if maxDistance >= 32 || len(uniq) < 64 {
		for x := 0; x < len(uniq); x++ {
			for y := x + 1; y < len(uniq); y++ {
				link(uniq[x], uniq[y])
			}
		}
	} else {
		// Pigeonhole multi-index: hashes within d bits must agree exactly on at least one of
		// d+1 disjoint chunks, so only same-chunk candidates need a full comparison.
		chunks := maxDistance + 1
		for c := 0; c < chunks; c++ {
			lo := c * 64 / chunks
			hi := (c + 1) * 64 / chunks
			mask := (uint64(1)<<uint(hi-lo) - 1) << uint(lo)
			buckets := make(map[uint64][]int)
			for _, i := range uniq {
				k := items[i].PHash & mask
				for _, j := range buckets[k] {
					link(j, i)
				}
				buckets[k] = append(buckets[k], i)
			}
		}
	}

	groups := make(map[int][]int)
	for i := range items {
		r := uf.find(i)
		groups[r] = append(groups[r], i)
	}
	out := make([]PerceptualCluster, 0)
	for _, members := range groups {
		if len(members) < 2 {
			continue
		}
		anchor := members[0]
		for _, m := range members[1:] {
			a, b := items[m], items[anchor]
			if a.SizeBytes > b.SizeBytes || (a.SizeBytes == b.SizeBytes && a.FileID < b.FileID) {
				anchor = m
			}
		}
		ids := make([]int64, 0, len(members))
		maxD := 0
		for _, m := range members {
			ids = append(ids, items[m].FileID)
			if d := HammingDistance(items[m].PHash, items[anchor].PHash); d > maxD {
				maxD = d
			}
		}
		sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
		out = append(out, PerceptualCluster{
			MediaType: mediaType, AnchorFileID: items[anchor].FileID, HammingDistance: maxD, FileIDs: ids,
		})
	}
	return out
}

// FindSimilarMedia clusters already-hashed media of the given type ("image", "video", or "" for
// both; maxDistance <= 0 means 8). mediaType "audio" instead probes audio files with
// ffprobe/fpcalc and clusters by fingerprint or (title, artist, duration); maxDistance is
// ignored there. sourceID <= 0 covers all sources.
func (e *PerceptualEngine) FindSimilarMedia(ctx context.Context, mediaType string, sourceID int64, maxDistance int) ([]PerceptualCluster, error) {
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if mediaType == "audio" {
		return e.findSimilarAudio(ctx, sourceID)
	}
	files, err := e.store.ListMediaFilesWithPHash(ctx, mediaType, sourceID)
	if err != nil {
		return nil, err
	}
	items := make([]HashedMedia, 0, len(files))
	for _, f := range files {
		if f.PHash == nil {
			continue
		}
		items = append(items, HashedMedia{
			FileID: f.ID, SizeBytes: f.SizeBytes, PHash: uint64(*f.PHash), MediaType: mediaTypeOfMime(f.MagicMime),
		})
	}
	return ClusterByPHash(mediaType, items, maxDistance), nil
}

const (
	maxAudioProbeFiles   = 500
	audioProbeTimeBudget = 12 * time.Second
)

func (e *PerceptualEngine) findSimilarAudio(ctx context.Context, sourceID int64) ([]PerceptualCluster, error) {
	files, err := e.store.ListAudioFilesLimited(ctx, sourceID, maxAudioProbeFiles)
	if err != nil {
		return nil, err
	}
	if len(files) < 2 {
		return []PerceptualCluster{}, nil
	}
	roots, err := e.resolvePaths(ctx)
	if err != nil {
		return nil, err
	}

	probeCtx, cancel := context.WithTimeout(ctx, audioProbeTimeBudget)
	defer cancel()

	sigs := make([]AudioSignature, len(files))
	have := make([]bool, len(files))
	sem := make(chan struct{}, e.concurrency)
	var wg sync.WaitGroup
probeLoop:
	for i, f := range files {
		root, has := roots[f.SourceID]
		if !has {
			continue
		}
		path, ok := safeJoin(root, f.RelPath)
		if !ok {
			continue
		}
		if probeCtx.Err() != nil {
			break probeLoop
		}
		select {
		case sem <- struct{}{}:
		case <-probeCtx.Done():
			break probeLoop
		}
		if probeCtx.Err() != nil {
			<-sem
			break probeLoop
		}
		wg.Add(1)
		go func(i int, id int64, path string) {
			defer wg.Done()
			defer func() { <-sem }()
			if sig, ok, perr := ProbeAudioSignature(probeCtx, e.runner, id, path); perr == nil && ok {
				sigs[i], have[i] = sig, true
			}
		}(i, f.ID, path)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	probed := make([]AudioSignature, 0, len(files))
	for i := range sigs {
		if have[i] {
			probed = append(probed, sigs[i])
		}
	}
	return ClusterAudio(probed, defaultAudioTolerance), nil
}
