package analytics

import (
	"context"
	"fmt"
	"github.com/jerrytunin/taog/internal/db"
	"path"
	"sort"
	"strings"
	"time"
)

type DirTotals struct {
	TotalBytes, FileCount int64
	TierBytes             [4]int64
}

func dominantTier(tb [4]int64) string {
	bestIdx := 3
	var best int64
	for i := 0; i < 4; i++ {
		if tb[i] > best {
			best = tb[i]
			bestIdx = i
		}
	}
	if best <= 0 {
		return "Frozen"
	}
	return tierNames[bestIdx]
}

func relativePath(p string) string {
	p = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(p, "\\", "/")), "/")
	if p == "" {
		return "."
	}
	return p
}

// AggregateDirectoryTotals rolls up directory totals using the current clock for tier heat.
func AggregateDirectoryTotals(files []db.FileAnalyticsRow) map[string]DirTotals {
	return AggregateDirectoryTotalsAt(files, time.Now())
}

// AggregateDirectoryTotalsAt rolls up directory totals and per-tier byte counts relative to now.
func AggregateDirectoryTotalsAt(files []db.FileAnalyticsRow, now time.Time) map[string]DirTotals {
	totals := map[string]DirTotals{".": {}}
	for _, f := range files {
		ti := tierIndex(f.MtimeNS, now)
		for dir := path.Dir(relativePath(f.RelPath)); ; dir = path.Dir(dir) {
			t := totals[dir]
			t.TotalBytes += f.SizeBytes
			t.FileCount++
			t.TierBytes[ti] += f.SizeBytes
			totals[dir] = t
			if dir == "." {
				break
			}
		}
	}
	return totals
}

type TreemapOptions struct {
	SourceID              int64
	RootPath              string
	MaxDepth, MaxChildren int
}

type TreemapEngine struct {
	store *db.Store
	Now   func() time.Time
}

func NewTreemapEngine(store *db.Store) *TreemapEngine {
	return &TreemapEngine{store: store, Now: time.Now}
}

func (e *TreemapEngine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *TreemapEngine) BuildTreemap(ctx context.Context, opts TreemapOptions) (TreemapNode, error) {
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 3
	}
	if opts.MaxChildren <= 0 {
		opts.MaxChildren = 50
	}
	files, err := e.store.ListFilesForAnalytics(ctx, opts.SourceID)
	if err != nil {
		return TreemapNode{}, err
	}
	now := e.now()
	root := relativePath(opts.RootPath)
	totals := map[string]DirTotals{}
	if opts.SourceID != 0 {
		totals = AggregateDirectoryTotalsAt(files, now)
	} else {
		sources, err := e.store.ListSources(ctx)
		if err != nil {
			return TreemapNode{}, err
		}
		grouped := map[int64][]db.FileAnalyticsRow{}
		for _, f := range files {
			grouped[f.SourceID] = append(grouped[f.SourceID], f)
		}
		var all DirTotals
		for _, s := range sources {
			dirs := AggregateDirectoryTotalsAt(grouped[s.ID], now)
			for dir, t := range dirs {
				totals[path.Join("/", s.Name, dir)] = t
			}
			all.TotalBytes += dirs["."].TotalBytes
			all.FileCount += dirs["."].FileCount
			for i := 0; i < 4; i++ {
				all.TierBytes[i] += dirs["."].TierBytes[i]
			}
		}
		totals["/"] = all
		root = path.Join("/", root)
	}
	if _, ok := totals[root]; !ok {
		return TreemapNode{}, fmt.Errorf("unknown treemap directory %q", root)
	}
	children := map[string][]string{}
	for dir := range totals {
		parent := path.Dir(dir)
		if parent != dir {
			children[parent] = append(children[parent], dir)
		}
	}
	var build func(string, int) TreemapNode
	build = func(dir string, depth int) TreemapNode {
		t := totals[dir]
		node := TreemapNode{
			Name:         path.Base(dir),
			Path:         dir,
			TotalBytes:   t.TotalBytes,
			FileCount:    t.FileCount,
			HotBytes:     t.TierBytes[0],
			WarmBytes:    t.TierBytes[1],
			ColdBytes:    t.TierBytes[2],
			FrozenBytes:  t.TierBytes[3],
			DominantTier: dominantTier(t.TierBytes),
		}
		if depth == opts.MaxDepth {
			return node
		}
		dirs := children[dir]
		sort.Slice(dirs, func(i, j int) bool {
			a, b := dirs[i], dirs[j]
			if totals[a].TotalBytes == totals[b].TotalBytes {
				return a < b
			}
			return totals[a].TotalBytes > totals[b].TotalBytes
		})
		visible := len(dirs)
		if visible > opts.MaxChildren {
			visible = opts.MaxChildren - 1
		}
		for _, child := range dirs[:visible] {
			node.Children = append(node.Children, build(child, depth+1))
		}
		if visible < len(dirs) {
			var otherTotals DirTotals
			for _, p := range dirs[visible:] {
				t := totals[p]
				otherTotals.TotalBytes += t.TotalBytes
				otherTotals.FileCount += t.FileCount
				for i := 0; i < 4; i++ {
					otherTotals.TierBytes[i] += t.TierBytes[i]
				}
			}
			node.Children = append(node.Children, TreemapNode{
				Name:         "(other)",
				Path:         path.Join(dir, "(other)"),
				TotalBytes:   otherTotals.TotalBytes,
				FileCount:    otherTotals.FileCount,
				HotBytes:     otherTotals.TierBytes[0],
				WarmBytes:    otherTotals.TierBytes[1],
				ColdBytes:    otherTotals.TierBytes[2],
				FrozenBytes:  otherTotals.TierBytes[3],
				DominantTier: dominantTier(otherTotals.TierBytes),
			})
		}
		return node
	}
	return build(root, 0), nil
}

// ListDirectFiles returns the largest direct files inside dirPath (or resolves /<sourceName>/...
// when sourceID == 0). The virtual root "/" returns an empty list.
func (e *TreemapEngine) ListDirectFiles(ctx context.Context, sourceID int64, dirPath string, limit int) ([]db.FileRecord, int64, error) {
	if sourceID > 0 {
		return e.store.ListDirectDirectoryFiles(ctx, sourceID, relativePath(dirPath), limit)
	}
	cleaned := relativePath(dirPath)
	if cleaned == "." || strings.Trim(cleaned, "/") == "" {
		return []db.FileRecord{}, 0, nil
	}
	srcName, subDir, _ := strings.Cut(cleaned, "/")
	sources, err := e.store.ListSources(ctx)
	if err != nil {
		return nil, 0, err
	}
	var resolvedID int64
	for _, s := range sources {
		if s.Name == srcName {
			resolvedID = s.ID
			break
		}
	}
	if resolvedID == 0 {
		return nil, 0, db.ErrSourceNotFound
	}
	if subDir == "" {
		subDir = "."
	}
	return e.store.ListDirectDirectoryFiles(ctx, resolvedID, subDir, limit)
}
