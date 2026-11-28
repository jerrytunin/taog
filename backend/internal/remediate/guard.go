package remediate

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/health"
)

var (
	// ErrProtectedPath is returned when a target lies under a protected path prefix, or carries the
	// keep-forever tag and the mode is destructive.
	ErrProtectedPath = errors.New("target is protected")
	// ErrDestinationExists is returned instead of overwriting an existing file.
	ErrDestinationExists = errors.New("destination already exists")
	// ErrSameInode is returned when a target is already the keep file's inode (a hardlink of it, or
	// the very same file reached through another path): there is nothing to reclaim, and replacing
	// or deleting it could destroy the keep file itself.
	ErrSameInode = errors.New("target is the same inode as the keep file")
	// ErrHashMismatch is returned when the live on-disk BLAKE3 digests of the target and the keep
	// file differ, or a copy fails verification.
	ErrHashMismatch = errors.New("on-disk BLAKE3 digests differ")
	// ErrMissingKeepFile is returned when a mode needs a keep file and none was given, or the given
	// keep file is not indexed, unsafe or missing on disk.
	ErrMissingKeepFile = errors.New("keep file is missing")
	// ErrTargetChanged is returned when a target's size, mtime or identity no longer match what was
	// indexed or verified, so acting on it could destroy content the user never reviewed.
	ErrTargetChanged = errors.New("target changed on disk since it was indexed or verified")
	// ErrUnsafePath is returned for rel_paths that are absolute, contain NUL or "..", resolve
	// outside their source root, or name something other than a regular file. It is the same
	// sentinel as health.ErrUnsafePath.
	ErrUnsafePath = health.ErrUnsafePath
	// ErrInvalidRequest is returned for malformed execute requests (unknown mode, no targets, ...).
	ErrInvalidRequest = errors.New("invalid remediation request")
	// ErrInvalidRule is returned for an unknown auto-selection rule or missing rule parameters.
	ErrInvalidRule = errors.New("invalid keep rule")
)

// KeepForeverTag is the virtual tag that shields a file from destructive modes. It matches
// case-insensitively, with or without a leading '#'.
const KeepForeverTag = "keep-forever"

// IsKeepForeverTag reports whether a tag name is keep-forever or #keep-forever (any case).
func IsKeepForeverTag(name string) bool {
	return strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(name), "#"), KeepForeverTag)
}

// HasKeepForeverTag reports whether any tag in tags is the keep-forever tag.
func HasKeepForeverTag(tags []db.TagRecord) bool {
	for _, t := range tags {
		if IsKeepForeverTag(t.Name) {
			return true
		}
	}
	return false
}

// IsDestructive reports whether the mode removes or replaces the target's own bytes (and is
// therefore refused for keep-forever files).
func (m ActionMode) IsDestructive() bool {
	switch m {
	case ModeDelete, ModeQuarantine, ModeHardlink, ModeSymlink:
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Path canonicalization
// ---------------------------------------------------------------------------

// within reports whether target equals root or lies beneath it on a path-segment boundary. Both
// must be absolute (or both relative). filepath.Rel compares case-insensitively on Windows.
func within(root, target string) bool {
	r, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}

// isRooted reports whether p is absolute on any platform: it has a volume name or starts with a
// separator ("/mnt/keep" is rooted on Windows too, even though filepath.IsAbs disagrees).
func isRooted(p string) bool {
	return filepath.IsAbs(p) || filepath.VolumeName(p) != "" ||
		strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`)
}

// resolveExisting resolves symlinks in the longest existing ancestor of the absolute path p and
// re-appends the components that do not exist (yet).
func resolveExisting(p string) (string, bool) {
	var rest []string
	cur := p
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(append([]string{real}, rest...)...), true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		rest = append([]string{filepath.Base(cur)}, rest...)
		cur = parent
	}
}

// canonicalForms returns the cleaned absolute form of p plus, when different, its
// symlink-resolved form. Matching against every form fails closed: a path is protected if any
// spelling of it lies under any spelling of a prefix.
func canonicalForms(p string) []string {
	clean := filepath.Clean(p)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	forms := []string{clean}
	if real, ok := resolveExisting(clean); ok && real != clean {
		forms = append(forms, real)
	}
	return forms
}

// IsProtected reports whether absPath lies under one of prefixes, returning the matching prefix as
// given. Both sides are cleaned and, where they exist on disk, symlink-resolved; matching is on
// path-segment boundaries, so "/mnt/keep" protects "/mnt/keep/a.txt" but not "/mnt/keep2/a.txt".
func IsProtected(absPath string, prefixes []string) (bool, string) {
	if strings.TrimSpace(absPath) == "" || strings.ContainsRune(absPath, 0) {
		return false, ""
	}
	var paths []string
	for _, prefix := range prefixes {
		p := strings.TrimSpace(prefix)
		if p == "" || strings.ContainsRune(p, 0) {
			continue
		}
		if paths == nil {
			paths = canonicalForms(absPath)
		}
		for _, pf := range canonicalForms(p) {
			for _, cand := range paths {
				if within(pf, cand) {
					return true, prefix
				}
			}
		}
	}
	return false, ""
}

// relWithin matches a source-relative prefix against a POSIX rel_path on segment boundaries.
func relWithin(prefix, rel string) bool {
	norm := func(s string) string {
		s = path.Clean(strings.ReplaceAll(strings.TrimSpace(s), `\`, "/"))
		return strings.TrimPrefix(s, "./")
	}
	p, r := norm(prefix), norm(rel)
	if p == "." || p == "" {
		return false
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p, r = strings.ToLower(p), strings.ToLower(r)
	}
	return r == p || strings.HasPrefix(r, p+"/")
}

// joinRel lexically joins a POSIX rel_path to a source root. It rejects empty, NUL-containing,
// absolute and ".."-bearing rel_paths.
func joinRel(root, rel string) (string, error) {
	if strings.TrimSpace(root) == "" || strings.ContainsRune(root, 0) {
		return "", fmt.Errorf("%w: invalid source root %q", ErrUnsafePath, root)
	}
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("%w: invalid rel_path %q", ErrUnsafePath, rel)
	}
	native := filepath.FromSlash(rel)
	if isRooted(native) || isRooted(rel) {
		return "", fmt.Errorf("%w: rel_path %q is absolute", ErrUnsafePath, rel)
	}
	for _, part := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return "", fmt.Errorf("%w: rel_path %q escapes the source root", ErrUnsafePath, rel)
		}
	}
	cleanRoot := filepath.Clean(root)
	abs := filepath.Join(cleanRoot, native)
	if !within(cleanRoot, abs) || abs == cleanRoot {
		return "", fmt.Errorf("%w: rel_path %q escapes the source root", ErrUnsafePath, rel)
	}
	return abs, nil
}

// resolveSafePath is joinRel plus a symlink check: the resolved file must stay inside the resolved
// root. The returned path is the unresolved join, so callers can Lstat it to refuse a
// final-component symlink.
func resolveSafePath(root, rel string) (string, error) {
	abs, err := joinRel(root, rel)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(filepath.Clean(root))
	if err != nil {
		return "", fmt.Errorf("resolve source root: %w", err)
	}
	realFile, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", rel, err)
	}
	if !within(realRoot, realFile) {
		return "", fmt.Errorf("%w: %q resolves outside the source root via a symlink", ErrUnsafePath, rel)
	}
	return abs, nil
}

// ---------------------------------------------------------------------------
// Smart auto-selection
// ---------------------------------------------------------------------------

// Auto-selection rules accepted by SelectKeep.
const (
	RuleKeepNewest       = "keep_newest"
	RuleKeepOldest       = "keep_oldest"
	RuleKeepShortestPath = "keep_shortest_path"
	RuleKeepLongestPath  = "keep_longest_path"
	RuleKeepPathPriority = "keep_path_priority"
)

// selItem is a file plus its absolute on-disk path when known ("" otherwise).
type selItem struct {
	rec db.FileRecord
	abs string
}

func (it selItem) displayPath() string {
	if it.abs != "" {
		return it.abs
	}
	return filepath.FromSlash(it.rec.RelPath)
}

// matchPrefix reports whether prefix covers the item. Rooted prefixes are compared with the
// absolute path (or a rel_path that is itself rooted), relative prefixes with the source-relative
// rel_path. ok is false when the two cannot be compared.
func (it selItem) matchPrefix(prefix string) (matched, ok bool) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return false, true
	}
	if isRooted(prefix) {
		p := it.abs
		if p == "" && isRooted(it.rec.RelPath) {
			p = it.rec.RelPath
		}
		if p == "" {
			return false, false
		}
		m, _ := IsProtected(p, []string{prefix})
		return m, true
	}
	if it.abs == "" && isRooted(it.rec.RelPath) {
		return false, false
	}
	return relWithin(prefix, it.rec.RelPath), true
}

// retained reports whether the item must never become a removal candidate. A prefix that cannot
// be compared with the item's path fails closed: the item is retained.
func (it selItem) retained(protected []string, keepForever map[int64]bool) bool {
	if keepForever[it.rec.ID] {
		return true
	}
	for _, p := range protected {
		if m, ok := it.matchPrefix(p); m || !ok {
			return true
		}
	}
	return false
}

func priorityRank(it selItem, prefixes []string) int {
	for i, p := range prefixes {
		if m, ok := it.matchPrefix(p); ok && m {
			return i
		}
	}
	return len(prefixes)
}

func normalizeRule(rule string) string {
	return strings.ToLower(strings.TrimSpace(rule))
}

func nonEmpty(list []string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// SelectKeep picks the file to keep from a duplicate set and returns the removal candidates.
//
// rule is one of keep_newest, keep_oldest (by mtime), keep_shortest_path, keep_longest_path or
// keep_path_priority (the file under the earliest matching priorityPrefixes entry wins). Ties
// break on shorter path, then lexical path, then lower id, so the result is deterministic.
//
// Files under protectedPrefixes or listed in keepForeverIDs are ALWAYS retained: they may be
// chosen as keep, but are never returned as candidates. Rooted prefixes ("/mnt/keep") are matched
// against absolute paths, relative prefixes ("photos/originals") against rel_path. Rows carry
// source-relative paths, so a rooted protected prefix cannot be evaluated against them and the
// file is retained (fail closed); Engine.AutoSelect resolves source roots so rooted prefixes
// match precisely.
func SelectKeep(files []db.FileRecord, rule string, priorityPrefixes []string, protectedPrefixes []string, keepForeverIDs map[int64]bool) (keep db.FileRecord, candidates []db.FileRecord, err error) {
	items := make([]selItem, 0, len(files))
	for _, f := range files {
		items = append(items, selItem{rec: f})
	}
	return selectKeep(items, rule, priorityPrefixes, protectedPrefixes, keepForeverIDs)
}

func selectKeep(items []selItem, rule string, priorityPrefixes, protectedPrefixes []string, keepForeverIDs map[int64]bool) (db.FileRecord, []db.FileRecord, error) {
	rule = normalizeRule(rule)
	priorityPrefixes = nonEmpty(priorityPrefixes)
	switch rule {
	case RuleKeepNewest, RuleKeepOldest, RuleKeepShortestPath, RuleKeepLongestPath:
	case RuleKeepPathPriority:
		if len(priorityPrefixes) == 0 {
			return db.FileRecord{}, nil, fmt.Errorf("%w: %s requires at least one priority prefix", ErrInvalidRule, rule)
		}
	default:
		return db.FileRecord{}, nil, fmt.Errorf("%w: %q", ErrInvalidRule, rule)
	}
	if len(items) == 0 {
		return db.FileRecord{}, nil, errors.New("no files to select from")
	}

	// A row listed twice must never be both keep and candidate.
	seen := make(map[int64]bool, len(items))
	unique := make([]selItem, 0, len(items))
	for _, it := range items {
		if it.rec.ID <= 0 {
			return db.FileRecord{}, nil, fmt.Errorf("file %q has no id", it.rec.RelPath)
		}
		if !seen[it.rec.ID] {
			seen[it.rec.ID] = true
			unique = append(unique, it)
		}
	}

	ranked := append([]selItem(nil), unique...)
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		switch rule {
		case RuleKeepNewest:
			if a.rec.MtimeNS != b.rec.MtimeNS {
				return a.rec.MtimeNS > b.rec.MtimeNS
			}
		case RuleKeepOldest:
			if a.rec.MtimeNS != b.rec.MtimeNS {
				return a.rec.MtimeNS < b.rec.MtimeNS
			}
		case RuleKeepLongestPath:
			if la, lb := utf8.RuneCountInString(a.displayPath()), utf8.RuneCountInString(b.displayPath()); la != lb {
				return la > lb
			}
		case RuleKeepPathPriority:
			if ra, rb := priorityRank(a, priorityPrefixes), priorityRank(b, priorityPrefixes); ra != rb {
				return ra < rb
			}
		}
		if la, lb := utf8.RuneCountInString(a.displayPath()), utf8.RuneCountInString(b.displayPath()); la != lb {
			return la < lb
		}
		if pa, pb := a.displayPath(), b.displayPath(); pa != pb {
			return pa < pb
		}
		return a.rec.ID < b.rec.ID
	})
	keep := ranked[0].rec

	candidates := make([]db.FileRecord, 0, len(unique)-1)
	for _, it := range unique {
		if it.rec.ID == keep.ID || it.retained(protectedPrefixes, keepForeverIDs) {
			continue
		}
		candidates = append(candidates, it.rec)
	}
	return keep, candidates, nil
}
