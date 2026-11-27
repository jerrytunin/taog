package analytics

import (
	"github.com/jerrytunin/taog/internal/db"
	"testing"
)

func analyticsStore(t *testing.T) *db.Store {
	t.Helper()
	s, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func source(t *testing.T, s *db.Store, name string) int64 {
	t.Helper()
	src, err := s.CreateSource(t.Context(), db.CreateSourceInput{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return src.ID
}
func file(t *testing.T, s *db.Store, id int64, p string, size, mtime int64) {
	t.Helper()
	_, err := s.UpsertFile(t.Context(), db.FileRecord{SourceID: id, RelPath: p, SizeBytes: size, MtimeNS: mtime})
	if err != nil {
		t.Fatal(err)
	}
}
func TestTreemap(t *testing.T) {
	s := analyticsStore(t)
	a := source(t, s, "alpha")
	b := source(t, s, "beta")
	for p, size := range map[string]int64{"a\\deep/f": 10, "b/f": 3, "c/f": 3, "top": 1} {
		file(t, s, a, p, size, 0)
	}
	file(t, s, b, "f", 2, 0)
	e := NewTreemapEngine(s)
	build := func(o TreemapOptions) TreemapNode {
		t.Helper()
		n, err := e.BuildTreemap(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	root := build(TreemapOptions{SourceID: a, MaxChildren: 2, MaxDepth: 1})
	if root.TotalBytes != 17 || root.FileCount != 4 || len(root.Children) != 2 {
		t.Fatal(root)
	}
	x, y := root.Children[0], root.Children[1]
	if x.Name != "a" || len(x.Children) != 0 || y.Name != "(other)" || y.TotalBytes != 6 || y.FileCount != 2 {
		t.Fatal(root)
	}
	multi := build(TreemapOptions{})
	if multi.Path != "/" || multi.TotalBytes != 19 || len(multi.Children) != 2 || multi.Children[0].Name != "alpha" {
		t.Fatal(multi)
	}
	if kids := multi.Children[0].Children; len(kids) != 3 || kids[1].Name != "b" || kids[2].Name != "c" {
		t.Fatal(kids)
	}
	for _, o := range []TreemapOptions{{SourceID: a, RootPath: "/a/"}, {RootPath: "/alpha/a"}} {
		n := build(o)
		if n.TotalBytes != 10 || len(n.Children) != 1 || n.Children[0].Name != "deep" {
			t.Fatal(n)
		}
	}
}
