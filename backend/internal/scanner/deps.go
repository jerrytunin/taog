package scanner

// Blank imports pin the pure-Go (CGO-free) T3 dependencies in go.mod/go.sum so
// `go mod tidy` keeps them until the extractors/previewers that use them land.
// Remove each line once a real import exists elsewhere in the package.
import (
	_ "github.com/KarpelesLab/gowebp"
	_ "github.com/bodgit/sevenzip"
	_ "golang.org/x/image/draw"
	_ "golang.org/x/sys/cpu"
)
