package dedup

import (
	"context"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"lukechampine.com/blake3"

	"github.com/jerrytunin/taog/internal/db"
)

// DefaultSubsetOverlap is the minimum overlap ratio for FindSubsetFolderClones.
const DefaultSubsetOverlap = 0.95

// SubsetFolderClone describes two directories whose subtrees share (almost) all of the content of
// the smaller one, without being exact Merkle clones.
//
// PrimaryDir is the larger directory and MatchedDir the smaller (the subset candidate).
// TotalBytes is the byte size of the smaller directory, so OverlapRatio == SharedBytes/TotalBytes.
type SubsetFolderClone struct {
	PrimaryDir      string  `json:"primary_dir"`
	MatchedDir      string  `json:"matched_dir"`
	PrimarySourceID int64   `json:"primary_source_id"`
	MatchedSourceID int64   `json:"matched_source_id"`
	SharedBytes     int64   `json:"shared_bytes"`
	TotalBytes      int64   `json:"total_bytes"`
	OverlapRatio    float64 `json:"overlap_ratio"`
	SharedFiles     int64   `json:"shared_files"`
}

// FolderCloneMember locates one directory of an exact folder clone group.
type FolderCloneMember struct {
	SourceID int64  `json:"source_id"`
	DirPath  string `json:"dir_path"`
}

// FolderCloneGroup is a FolderClone with source-aware members.
type FolderCloneGroup struct {
	MerkleHash string              `json:"merkle_hash"`
	FileCount  int64               `json:"file_count"`
	TotalBytes int64               `json:"total_bytes"`
	Members    []FolderCloneMember `json:"members"`
}

// FolderEngine builds Merkle directory hashes and detects cloned folder trees.
type FolderEngine struct {
	store *db.Store
}

// NewFolderEngine creates a folder clone engine over store.
func NewFolderEngine(store *db.Store) *FolderEngine {
	return &FolderEngine{store: store}
}

type merkleNode struct {
	files      []string // sorted entries "F:name:size:hashOrID"
	children   map[string]struct{}
	fileCount  int64
	totalBytes int64
}

func merkleDepth(dir string) int {
	if dir == "." {
		return 0
	}
	return strings.Count(dir, "/") + 1
}

// buildSourceMerkle computes bottom-up Merkle records for the files of one source.
func buildSourceMerkle(files []db.FileRecord) []db.DirMerkleRecord {
	nodes := make(map[string]*merkleNode)
	get := func(dir string) *merkleNode {
		n, ok := nodes[dir]
		if !ok {
			n = &merkleNode{children: make(map[string]struct{})}
			nodes[dir] = n
		}
		return n
	}
	for _, f := range files {
		rel := strings.ReplaceAll(f.RelPath, `\`, "/")
		dir := path.Dir(rel)
		n := get(dir)
		ident := f.Blake3Hash
		if ident == "" {
			ident = "id" + strconv.FormatInt(f.ID, 10) // never equal across directories
		}
		n.files = append(n.files, "F:"+f.Filename+":"+strconv.FormatInt(f.SizeBytes, 10)+":"+ident)
		n.fileCount++
		n.totalBytes += f.SizeBytes
		// register every ancestor chain link
		for d := dir; d != "."; {
			parent := path.Dir(d)
			pn := get(parent)
			pn.children[d] = struct{}{}
			d = parent
		}
	}

	dirs := make([]string, 0, len(nodes))
	for d := range nodes {
		dirs = append(dirs, d)
	}
	sort.Slice(dirs, func(i, j int) bool {
		di, dj := merkleDepth(dirs[i]), merkleDepth(dirs[j])
		if di != dj {
			return di > dj
		}
		return dirs[i] < dirs[j]
	})

	hashes := make(map[string]string, len(nodes))
	out := make([]db.DirMerkleRecord, 0, len(nodes))
	for _, d := range dirs {
		n := nodes[d]
		entries := append([]string(nil), n.files...)
		for child := range n.children {
			cn := nodes[child]
			n.fileCount += cn.fileCount
			n.totalBytes += cn.totalBytes
			entries = append(entries, "D:"+path.Base(child)+":"+hashes[child])
		}
		sort.Strings(entries)
		h := blake3.New(32, nil)
		for _, e := range entries {
			_, _ = h.Write([]byte(e))
			_, _ = h.Write([]byte{0})
		}
		sum := hex.EncodeToString(h.Sum(nil))
		hashes[d] = sum
		out = append(out, db.DirMerkleRecord{
			DirPath: d, MerkleHash: sum, FileCount: n.fileCount, TotalBytes: n.totalBytes,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DirPath < out[j].DirPath })
	return out
}

// BuildMerkleTrees recomputes dir_merkle for sourceID (or every source when 0) and returns the
// number of directory records persisted.
func (e *FolderEngine) BuildMerkleTrees(ctx context.Context, sourceID int64) (int, error) {
	files, err := e.store.ListFilesForMerkle(ctx, sourceID)
	if err != nil {
		return 0, err
	}
	bySource := make(map[int64][]db.FileRecord)
	for _, f := range files {
		bySource[f.SourceID] = append(bySource[f.SourceID], f)
	}

	var sourceIDs []int64
	if sourceID > 0 {
		sourceIDs = []int64{sourceID}
	} else {
		sources, err := e.store.ListSources(ctx)
		if err != nil {
			return 0, err
		}
		for _, s := range sources {
			sourceIDs = append(sourceIDs, s.ID)
		}
	}

	total := 0
	for _, sid := range sourceIDs {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		recs := buildSourceMerkle(bySource[sid])
		if err := e.store.ReplaceDirMerkle(ctx, sid, recs); err != nil {
			return total, fmt.Errorf("persist merkle for source %d: %w", sid, err)
		}
		total += len(recs)
	}
	return total, nil
}

type dirRef struct {
	source int64
	dir    string
}

// isAncestorDir reports whether anc is a proper ancestor of dir (POSIX paths, "." is the root).
func isAncestorDir(anc, dir string) bool {
	if anc == dir {
		return false
	}
	if anc == "." {
		return true
	}
	return strings.HasPrefix(dir, anc+"/")
}

// FindFolderCloneGroups returns source-aware exact folder clone groups with parent collapsing.
func (e *FolderEngine) FindFolderCloneGroups(ctx context.Context) ([]FolderCloneGroup, error) {
	recs, err := e.store.ListDirMerkle(ctx, 0)
	if err != nil {
		return nil, err
	}
	byHash := make(map[string][]db.DirMerkleRecord)
	for _, r := range recs {
		byHash[r.MerkleHash] = append(byHash[r.MerkleHash], r)
	}
	cloned := make(map[dirRef]string) // clone-group member -> its Merkle hash
	candidates := make(map[string][]db.DirMerkleRecord)
	for h, members := range byHash {
		if len(members) < 2 || members[0].FileCount <= 0 || members[0].TotalBytes <= 0 {
			continue
		}
		candidates[h] = members
		for _, m := range members {
			cloned[dirRef{m.SourceID, m.DirPath}] = h
		}
	}

	// A group is implied (and dropped) only when every member sits directly below a clone-group
	// member, all those parents share one Merkle hash, and every member has the same name inside
	// its parent: equal parents then already contain equal children at equal relative paths.
	// Merely having some cloned ancestor is not enough - the ancestors may belong to different
	// groups (docs==docs_backup, work==work_backup, but docs/taxes==work/taxes is a new relation).
	impliedByParent := func(members []db.DirMerkleRecord) bool {
		parentHash, base := "", ""
		for i, m := range members {
			if m.DirPath == "." {
				return false
			}
			ph, ok := cloned[dirRef{m.SourceID, path.Dir(m.DirPath)}]
			if !ok {
				return false
			}
			if i == 0 {
				parentHash, base = ph, path.Base(m.DirPath)
			} else if ph != parentHash || path.Base(m.DirPath) != base {
				return false
			}
		}
		return true
	}

	out := make([]FolderCloneGroup, 0, len(candidates))
	for h, members := range candidates {
		if impliedByParent(members) {
			continue
		}
		g := FolderCloneGroup{MerkleHash: h, FileCount: members[0].FileCount, TotalBytes: members[0].TotalBytes}
		for _, m := range members {
			g.Members = append(g.Members, FolderCloneMember{SourceID: m.SourceID, DirPath: m.DirPath})
		}
		sort.Slice(g.Members, func(i, j int) bool {
			if g.Members[i].SourceID != g.Members[j].SourceID {
				return g.Members[i].SourceID < g.Members[j].SourceID
			}
			return g.Members[i].DirPath < g.Members[j].DirPath
		})
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalBytes != out[j].TotalBytes {
			return out[i].TotalBytes > out[j].TotalBytes
		}
		if out[i].FileCount != out[j].FileCount {
			return out[i].FileCount > out[j].FileCount
		}
		return out[i].MerkleHash < out[j].MerkleHash
	})
	return out, nil
}

// FindFolderClones returns exact whole-folder clones. A group whose every member sits directly
// below members of one parent clone group (same name in each parent) is dropped, so a cloned
// tree is reported once at its top while cross-group clones are still reported. FolderClone.DirPaths entries are formatted "<sourceID>:<dir_path>" because the
// shared FolderClone type has no separate source field; use FindFolderCloneGroups for structured data.
func (e *FolderEngine) FindFolderClones(ctx context.Context) ([]FolderClone, error) {
	groups, err := e.FindFolderCloneGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]FolderClone, 0, len(groups))
	for _, g := range groups {
		fc := FolderClone{MerkleHash: g.MerkleHash, FileCount: g.FileCount, TotalBytes: g.TotalBytes}
		for _, m := range g.Members {
			fc.DirPaths = append(fc.DirPaths, strconv.FormatInt(m.SourceID, 10)+":"+m.DirPath)
		}
		out = append(out, fc)
	}
	return out, nil
}

type subsetEntry struct {
	dir   int
	count int64
}

// maxSubsetHashFanout caps how many directories a single file hash may pair across in
// FindSubsetFolderClones. A hash present in more directories (a LICENSE file, node_modules
// boilerplate, empty-ish templates) would otherwise generate O(k^2) pairs. Such hashes still count
// towards dirBytes (the overlap denominator) but are not used as pairing evidence, so subset
// detection is conservative for ubiquitous files.
const maxSubsetHashFanout = 256

// cloneAnchor records the clone-group member (and relative path below it) a directory sits under.
type cloneAnchor struct {
	member dirRef
	rel    string
}

// FindSubsetFolderClones finds directory pairs where at least minOverlap (default 0.95) of the
// smaller directory's bytes are matched by identical-content files in the other directory.
// Ancestor/descendant pairs on one source, exact Merkle clones and root-vs-nonroot pairs (a source
// root trivially contains every folder under it) are excluded. Only hashed
// files participate in the shared total; unhashed files count against the overlap.
func (e *FolderEngine) FindSubsetFolderClones(ctx context.Context, minOverlap float64) ([]SubsetFolderClone, error) {
	if minOverlap <= 0 {
		minOverlap = DefaultSubsetOverlap
	}
	if minOverlap > 1 {
		minOverlap = 1
	}
	files, err := e.store.ListFilesForMerkle(ctx, 0)
	if err != nil {
		return nil, err
	}
	merkle, err := e.store.ListDirMerkle(ctx, 0)
	if err != nil {
		return nil, err
	}
	merkleOf := make(map[dirRef]string, len(merkle))
	hashMembers := make(map[string]int)
	for _, m := range merkle {
		merkleOf[dirRef{m.SourceID, m.DirPath}] = m.MerkleHash
		if m.FileCount > 0 && m.TotalBytes > 0 {
			hashMembers[m.MerkleHash]++
		}
	}

	dirIdx := make(map[dirRef]int)
	var dirs []dirRef
	var dirBytes []int64
	// per-dir multiset of hashes, and per-hash size
	var dirHashes []map[string]int64
	hashSize := make(map[string]int64)
	idxOf := func(r dirRef) int {
		i, ok := dirIdx[r]
		if !ok {
			i = len(dirs)
			dirIdx[r] = i
			dirs = append(dirs, r)
			dirBytes = append(dirBytes, 0)
			dirHashes = append(dirHashes, make(map[string]int64))
		}
		return i
	}
	for _, f := range files {
		if f.SizeBytes <= 0 {
			continue
		}
		rel := strings.ReplaceAll(f.RelPath, `\`, "/")
		for d := path.Dir(rel); ; d = path.Dir(d) {
			i := idxOf(dirRef{f.SourceID, d})
			dirBytes[i] += f.SizeBytes
			if f.Blake3Hash != "" {
				dirHashes[i][f.Blake3Hash]++
				hashSize[f.Blake3Hash] = f.SizeBytes
			}
			if d == "." {
				break
			}
		}
	}

	index := make(map[string][]subsetEntry)
	for i, hs := range dirHashes {
		for h, c := range hs {
			index[h] = append(index[h], subsetEntry{dir: i, count: c})
		}
	}

	// anchors[i] maps each exact-clone Merkle hash found at or above directory i to the group
	// member it sits under. Two directories that sit under different members of the same clone
	// group at the same relative path are already covered by that exact clone.
	anchors := make([]map[string]cloneAnchor, len(dirs))
	anchorsOf := func(i int) map[string]cloneAnchor {
		if anchors[i] != nil {
			return anchors[i]
		}
		m := make(map[string]cloneAnchor)
		ref := dirs[i]
		for d := ref.dir; ; d = path.Dir(d) {
			if h, ok := merkleOf[dirRef{ref.source, d}]; ok && hashMembers[h] >= 2 {
				rel := ""
				switch {
				case d == ref.dir:
				case d == ".":
					rel = ref.dir
				default:
					rel = strings.TrimPrefix(ref.dir, d+"/")
				}
				m[h] = cloneAnchor{member: dirRef{ref.source, d}, rel: rel}
			}
			if d == "." {
				break
			}
		}
		anchors[i] = m
		return m
	}
	impliedByExactClone := func(i, j int) bool {
		ai, aj := anchorsOf(i), anchorsOf(j)
		for h, x := range ai {
			if y, ok := aj[h]; ok && x.member != y.member && x.rel == y.rel {
				return true
			}
		}
		return false
	}

	type pairKey struct{ a, b int }
	type pairVal struct{ bytes, files int64 }
	pairs := make(map[pairKey]*pairVal)
	for h, entries := range index {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(entries) < 2 || len(entries) > maxSubsetHashFanout {
			continue
		}
		size := hashSize[h]
		for x := 0; x < len(entries); x++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for y := x + 1; y < len(entries); y++ {
				a, b := entries[x], entries[y]
				da, db2 := dirs[a.dir], dirs[b.dir]
				if da.source == db2.source && (isAncestorDir(da.dir, db2.dir) || isAncestorDir(db2.dir, da.dir)) {
					continue
				}
				// A source root trivially contains every other folder of that source; only
				// root-vs-root (mirror) comparisons are meaningful.
				if (da.dir == ".") != (db2.dir == ".") {
					continue
				}
				k := pairKey{a.dir, b.dir}
				if k.a > k.b {
					k.a, k.b = k.b, k.a
				}
				pv := pairs[k]
				if pv == nil && impliedByExactClone(k.a, k.b) {
					continue
				}
				if pv == nil {
					pv = &pairVal{}
					pairs[k] = pv
				}
				shared := a.count
				if b.count < shared {
					shared = b.count
				}
				pv.bytes += shared * size
				pv.files += shared
			}
		}
	}

	out := make([]SubsetFolderClone, 0)
	for k, pv := range pairs {
		if pv.bytes <= 0 {
			continue
		}
		ra, rb := dirs[k.a], dirs[k.b]
		ba, bb := dirBytes[k.a], dirBytes[k.b]
		ma, oka := merkleOf[ra]
		mb, okb := merkleOf[rb]
		if oka && okb && ma == mb {
			continue // exact clone, reported by FindFolderClones
		}
		small := ba
		if bb < small {
			small = bb
		}
		if small <= 0 {
			continue
		}
		ratio := float64(pv.bytes) / float64(small)
		if ratio < minOverlap {
			continue
		}
		primary, matched := ra, rb
		if bb > ba || (bb == ba && lessDirRef(rb, ra)) {
			primary, matched = rb, ra
		}
		out = append(out, SubsetFolderClone{
			PrimaryDir: primary.dir, MatchedDir: matched.dir,
			PrimarySourceID: primary.source, MatchedSourceID: matched.source,
			SharedBytes: pv.bytes, TotalBytes: small, OverlapRatio: ratio, SharedFiles: pv.files,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.SharedBytes != b.SharedBytes {
			return a.SharedBytes > b.SharedBytes
		}
		if a.OverlapRatio != b.OverlapRatio {
			return a.OverlapRatio > b.OverlapRatio
		}
		if a.PrimarySourceID != b.PrimarySourceID {
			return a.PrimarySourceID < b.PrimarySourceID
		}
		if a.PrimaryDir != b.PrimaryDir {
			return a.PrimaryDir < b.PrimaryDir
		}
		if a.MatchedSourceID != b.MatchedSourceID {
			return a.MatchedSourceID < b.MatchedSourceID
		}
		return a.MatchedDir < b.MatchedDir
	})
	return out, nil
}

func lessDirRef(a, b dirRef) bool {
	if a.source != b.source {
		return a.source < b.source
	}
	return a.dir < b.dir
}
