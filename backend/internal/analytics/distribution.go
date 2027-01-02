package analytics

import (
	"context"
	"sort"
	"strings"

	"github.com/jerrytunin/taog/internal/db"
)

type sizeBracketDef struct {
	label string
	min   int64
	max   *int64
}

func int64Ptr(v int64) *int64 { return &v }

var sizeBracketDefs = [9]sizeBracketDef{
	{label: "0 B", min: 0, max: int64Ptr(0)},
	{label: "< 10 KiB", min: 1, max: int64Ptr(10239)},
	{label: "10–100 KiB", min: 10240, max: int64Ptr(102399)},
	{label: "100 KiB–1 MiB", min: 102400, max: int64Ptr(1048575)},
	{label: "1–10 MiB", min: 1048576, max: int64Ptr(10485759)},
	{label: "10–100 MiB", min: 10485760, max: int64Ptr(104857599)},
	{label: "100 MiB–1 GiB", min: 104857600, max: int64Ptr(1073741823)},
	{label: "1–10 GiB", min: 1073741824, max: int64Ptr(10737418239)},
	{label: "≥ 10 GiB", min: 10737418240, max: nil},
}

var categoryOrder = []string{
	"Video",
	"Images",
	"Audio",
	"Archives",
	"Documents",
	"Code/Text",
	"Other",
}

const mpegTSMinBytes = 1 << 20 // 1 MiB threshold distinguishing MPEG-TS video from TypeScript source

var extCategories = buildExtCategoryMap()

func buildExtCategoryMap() map[string]string {
	ordered := []struct {
		category string
		exts     []string
	}{
		{
			category: "Video",
			exts: []string{
				"mp4", "mkv", "avi", "mov", "wmv", "flv", "webm", "m4v", "mpg", "mpeg",
				"m2ts", "mts", "vob", "ogv", "3gp", "3g2", "asf", "rmvb", "divx",
			},
		},
		{
			category: "Images",
			exts: []string{
				"jpg", "jpeg", "jpe", "jfif", "png", "gif", "webp", "avif", "heic", "heif",
				"bmp", "tif", "tiff", "svg", "ico", "raw", "cr2", "cr3", "nef", "arw",
				"dng", "orf", "rw2", "psd", "xcf",
			},
		},
		{
			category: "Audio",
			exts: []string{
				"mp3", "flac", "wav", "aac", "m4a", "ogg", "oga", "opus", "wma",
				"aiff", "aif", "alac", "ape", "dsf", "dff", "mid", "midi",
			},
		},
		{
			category: "Archives",
			exts: []string{
				"zip", "7z", "rar", "tar", "gz", "tgz", "bz2", "tbz2", "xz", "txz",
				"zst", "lz4", "cab", "arj", "lzh", "dmg", "iso", "img", "qcow2",
				"vmdk", "vdi", "vhd", "vhdx", "bin", "cue", "nrg", "pak",
			},
		},
		{
			category: "Documents",
			exts: []string{
				"pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "odt", "ods", "odp",
				"rtf", "epub", "mobi", "azw3", "djvu", "pages", "numbers", "key", "tex",
			},
		},
		{
			category: "Code/Text",
			exts: []string{
				"txt", "md", "markdown", "rst", "csv", "tsv", "log", "json", "jsonl",
				"yaml", "yml", "toml", "xml", "ini", "cfg", "conf", "env", "srt", "vtt",
				"ass", "ssa", "nfo", "go", "py", "js", "tsx", "jsx", "mjs", "cjs",
				"rs", "c", "cpp", "cc", "h", "hpp", "cs", "java", "kt", "swift", "rb",
				"php", "pl", "lua", "r", "sql", "sh", "bash", "zsh", "ps1", "bat", "cmd",
				"html", "htm", "css", "scss", "sass", "less", "vue", "svelte",
			},
		},
	}
	out := make(map[string]string, 200)
	for _, group := range ordered {
		for _, ext := range group.exts {
			out[ext] = group.category
		}
	}
	return out
}

func classifyExt(ext string) string {
	if cat, ok := extCategories[ext]; ok {
		return cat
	}
	return "Other"
}

func classifyExtWithSize(ext string, sizeBytes int64) string {
	if ext == "ts" {
		if sizeBytes >= mpegTSMinBytes {
			return "Video"
		}
		return "Code/Text"
	}
	return classifyExt(ext)
}

func extractExt(relPath string) string {
	slash := strings.LastIndexAny(relPath, "/\\")
	base := relPath
	if slash >= 0 {
		base = relPath[slash+1:]
	}
	dot := strings.LastIndexByte(base, '.')
	if dot < 0 || dot == len(base)-1 {
		return ""
	}
	return strings.ToLower(base[dot+1:])
}

// DistributionEngine computes size-Pareto distributions and category/extension breakdowns
// strictly from covering indexes without scanning inline extracted_text blobs.
type DistributionEngine struct {
	store *db.Store
}

// NewDistributionEngine constructs a DistributionEngine backed by store.
func NewDistributionEngine(store *db.Store) *DistributionEngine {
	return &DistributionEngine{store: store}
}

// ComputeSizeDistribution returns the 9 logarithmic size brackets plus the largest files matching
// the optional [minSize, maxSize] bounds.
func (e *DistributionEngine) ComputeSizeDistribution(ctx context.Context, sourceID int64, minSize, maxSize *int64, topLimit int) (SizeDistributionReport, error) {
	totalFiles, totalBytes, counts, bytes, err := e.store.ComputeSizeBrackets(ctx, sourceID)
	if err != nil {
		return SizeDistributionReport{}, err
	}
	largest, err := e.store.ListTopSizedFiles(ctx, sourceID, minSize, maxSize, topLimit)
	if err != nil {
		return SizeDistributionReport{}, err
	}
	buckets := make([]SizeBucket, len(sizeBracketDefs))
	for i, def := range sizeBracketDefs {
		buckets[i] = SizeBucket{
			Label:      def.label,
			MinBytes:   def.min,
			MaxBytes:   def.max,
			FileCount:  counts[i],
			TotalBytes: bytes[i],
		}
	}
	return SizeDistributionReport{
		Buckets:      buckets,
		TotalBytes:   totalBytes,
		TotalFiles:   totalFiles,
		LargestFiles: largest,
	}, nil
}

// ComputeFileTypes streams (rel_path, size_bytes) from idx_files_source_meta to aggregate
// all 7 storage categories and the top limit extensions by total bytes.
func (e *DistributionEngine) ComputeFileTypes(ctx context.Context, sourceID int64, limit int) (FileTypeReport, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	type accum struct {
		count int64
		bytes int64
	}
	catStats := make(map[string]accum, len(categoryOrder))
	extStats := make(map[string]accum, 128)
	var totalFiles, totalBytes int64
	var tsVideoBytes, tsCodeBytes int64

	err := e.store.StreamFilePathsAndSizes(ctx, sourceID, func(relPath string, sizeBytes int64) {
		ext := extractExt(relPath)
		cat := classifyExtWithSize(ext, sizeBytes)
		if ext == "ts" {
			if cat == "Video" {
				tsVideoBytes += sizeBytes
			} else {
				tsCodeBytes += sizeBytes
			}
		}
		displayExt := ext
		if displayExt == "" {
			displayExt = "(no ext)"
		}
		cs := catStats[cat]
		cs.count++
		cs.bytes += sizeBytes
		catStats[cat] = cs

		es := extStats[displayExt]
		es.count++
		es.bytes += sizeBytes
		extStats[displayExt] = es

		totalFiles++
		totalBytes += sizeBytes
	})
	if err != nil {
		return FileTypeReport{}, err
	}

	orderIdx := make(map[string]int, len(categoryOrder))
	categories := make([]CategoryBucket, len(categoryOrder))
	for i, cat := range categoryOrder {
		orderIdx[cat] = i
		st := catStats[cat]
		categories[i] = CategoryBucket{
			Category:   cat,
			FileCount:  st.count,
			TotalBytes: st.bytes,
		}
	}
	sort.Slice(categories, func(i, j int) bool {
		if categories[i].TotalBytes != categories[j].TotalBytes {
			return categories[i].TotalBytes > categories[j].TotalBytes
		}
		return orderIdx[categories[i].Category] < orderIdx[categories[j].Category]
	})

	extensions := make([]ExtensionBucket, 0, len(extStats))
	for ext, st := range extStats {
		cat := "Other"
		switch ext {
		case "(no ext)":
			cat = "Other"
		case "ts":
			if tsVideoBytes >= tsCodeBytes && tsVideoBytes > 0 {
				cat = "Video"
			} else {
				cat = "Code/Text"
			}
		default:
			cat = classifyExt(ext)
		}
		extensions = append(extensions, ExtensionBucket{
			Ext:        ext,
			Category:   cat,
			FileCount:  st.count,
			TotalBytes: st.bytes,
		})
	}
	sort.Slice(extensions, func(i, j int) bool {
		if extensions[i].TotalBytes != extensions[j].TotalBytes {
			return extensions[i].TotalBytes > extensions[j].TotalBytes
		}
		if extensions[i].FileCount != extensions[j].FileCount {
			return extensions[i].FileCount > extensions[j].FileCount
		}
		return extensions[i].Ext < extensions[j].Ext
	})
	if len(extensions) > limit {
		extensions = extensions[:limit]
	}

	return FileTypeReport{
		Categories: categories,
		Extensions: extensions,
		TotalBytes: totalBytes,
		TotalFiles: totalFiles,
	}, nil
}
