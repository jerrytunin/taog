package analytics

import (
	"context"
	"fmt"
	"github.com/jerrytunin/taog/internal/db"
	"path"
	"sort"
	"strings"
)

type DirTotals struct{ TotalBytes, FileCount int64 }

func relativePath(p string) string {
	p = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(p, "\\", "/")), "/")
	if p == "" {
		return "."
	}
	return p
}
func AggregateDirectoryTotals(files []db.FileAnalyticsRow) map[string]DirTotals {
	totals := map[string]DirTotals{".": {}}
	for _, f := range files {
		for dir := path.Dir(relativePath(f.RelPath)); ; dir = path.Dir(dir) {
			t := totals[dir]
			t.TotalBytes += f.SizeBytes
			t.FileCount++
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
type TreemapEngine struct{ store *db.Store }

func NewTreemapEngine(store *db.Store) *TreemapEngine { return &TreemapEngine{store} }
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
	root := relativePath(opts.RootPath)
	totals := map[string]DirTotals{}
	if opts.SourceID != 0 {
		totals = AggregateDirectoryTotals(files)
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
			dirs := AggregateDirectoryTotals(grouped[s.ID])
			for dir, t := range dirs {
				totals[path.Join("/", s.Name, dir)] = t
			}
			all.TotalBytes += dirs["."].TotalBytes
			all.FileCount += dirs["."].FileCount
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
		node := TreemapNode{Name: path.Base(dir), Path: dir, TotalBytes: t.TotalBytes, FileCount: t.FileCount}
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
			other := TreemapNode{Name: "(other)", Path: path.Join(dir, "(other)")}
			for _, p := range dirs[visible:] {
				other.TotalBytes += totals[p].TotalBytes
				other.FileCount += totals[p].FileCount
			}
			node.Children = append(node.Children, other)
		}
		return node
	}
	return build(root, 0), nil
}
