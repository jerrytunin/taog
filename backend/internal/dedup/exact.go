package dedup

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"lukechampine.com/blake3"

	"github.com/jerrytunin/taog/internal/db"
)

// PartialEdgeBytes is the number of bytes hashed from each end of a file in Stage 2.
const PartialEdgeBytes = 2048

// HashPartialBLAKE3 computes the Stage 2 edge hash. Files no larger than 2*PartialEdgeBytes are
// read once in full and yield the same digest as both partial and full. Larger files hash only the
// first and last PartialEdgeBytes and return an empty full digest.
func HashPartialBLAKE3(absPath string, sizeBytes int64) (partial string, full string, err error) {
	f, err := os.Open(absPath)
	if err != nil {
		return "", "", err
	}
	defer f.Close()

	// The indexed size can be stale (file rewritten after the scan). Hashing a prefix or a
	// different length as if it were the whole file would persist a wrong blake3_hash, so a size
	// mismatch is an error and the file is skipped until the next scan refreshes it.
	if st, serr := f.Stat(); serr != nil {
		return "", "", fmt.Errorf("stat %q: %w", absPath, serr)
	} else if st.Size() != sizeBytes {
		return "", "", fmt.Errorf("%q: size changed since scan (indexed %d, on disk %d)", absPath, sizeBytes, st.Size())
	}

	if sizeBytes <= 2*PartialEdgeBytes {
		buf := make([]byte, sizeBytes)
		if _, err := io.ReadFull(f, buf); err != nil {
			return "", "", fmt.Errorf("read %q: %w", absPath, err)
		}
		var extra [1]byte
		if n, rerr := f.Read(extra[:]); n != 0 || (rerr != nil && rerr != io.EOF) {
			return "", "", fmt.Errorf("%q: file grew while hashing", absPath)
		}
		h := blake3.New(32, nil)
		_, _ = h.Write(buf)
		d := hex.EncodeToString(h.Sum(nil))
		return d, d, nil
	}

	buf := make([]byte, PartialEdgeBytes)
	h := blake3.New(32, nil)
	if _, err := f.ReadAt(buf, 0); err != nil {
		return "", "", fmt.Errorf("read head of %q: %w", absPath, err)
	}
	_, _ = h.Write(buf)
	if _, err := f.ReadAt(buf, sizeBytes-PartialEdgeBytes); err != nil {
		return "", "", fmt.Errorf("read tail of %q: %w", absPath, err)
	}
	_, _ = h.Write(buf)
	return hex.EncodeToString(h.Sum(nil)), "", nil
}

// HashFileBLAKE3 streams a whole file through HashBLAKE3.
func HashFileBLAKE3(absPath string) (string, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return HashBLAKE3(f)
}

// hashFileBLAKE3Sized is HashFileBLAKE3 for a file whose indexed size is known: it errors when the
// number of bytes hashed differs from sizeBytes, so a stale or concurrently modified file never
// yields a digest that is stored as the full hash of the indexed row.
func hashFileBLAKE3Sized(absPath string, sizeBytes int64) (string, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil {
		return "", err
	} else if st.Size() != sizeBytes {
		return "", fmt.Errorf("%q: size changed since scan (indexed %d, on disk %d)", absPath, sizeBytes, st.Size())
	}
	h := blake3.New(32, nil)
	n, err := io.Copy(h, f)
	if err != nil {
		return "", err
	}
	if n != sizeBytes {
		return "", fmt.Errorf("%q: read %d bytes, indexed size is %d", absPath, n, sizeBytes)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// PhysicalKey identifies the physical storage behind a file row. Hardlinks share a key; rows with
// no usable inode information each get a unique key so they are never falsely collapsed.
type PhysicalKey struct {
	kind     uint8 // 1 = (device, inode), 2 = (source, inode), 3 = unique file id
	scope    int64
	inode    int64
	uniqueID int64
}

// PhysicalKeyOf returns the physical-identity key of a file row.
func PhysicalKeyOf(f db.FileRecord) PhysicalKey {
	switch {
	case f.Inode > 0 && f.DeviceID != 0:
		return PhysicalKey{kind: 1, scope: f.DeviceID, inode: f.Inode}
	case f.Inode > 0:
		return PhysicalKey{kind: 2, scope: f.SourceID, inode: f.Inode}
	default:
		return PhysicalKey{kind: 3, uniqueID: f.ID}
	}
}

// ExactGroup is an exact-duplicate group enriched with hardlink awareness.
type ExactGroup struct {
	DuplicateGroup
	PhysicalCopies    int             `json:"physical_copies"`
	HardlinkCount     int             `json:"hardlink_count"`
	AlreadyHardlinked bool            `json:"already_hardlinked"`
	Files             []db.FileRecord `json:"files"`
}

// ExactReport summarizes a Run of the exact dedup engine.
type ExactReport struct {
	Groups             []ExactGroup `json:"groups"`
	TotalWastedBytes   int64        `json:"total_wasted_bytes"`
	HardlinkOnlyGroups int          `json:"hardlink_only_groups"`
	// Stage1Candidates is the number of files returned by the size-collision query.
	Stage1Candidates int `json:"stage1_candidates"`
	// Stage2Hashed counts files read from disk for an edge (partial) hash.
	Stage2Hashed int `json:"stage2_hashed"`
	// Stage3Hashed counts files read from disk for a full BLAKE3 hash.
	Stage3Hashed int `json:"stage3_hashed"`
	// Stage3HardlinkReused counts file rows that received a hash computed for (or already stored
	// on) another hardlink of the same inode, without any additional disk read.
	Stage3HardlinkReused int `json:"stage3_hardlink_reused"`
}

// ExactEngine runs the hardlink-aware three-stage exact duplicate pipeline.
type ExactEngine struct {
	store       *db.Store
	concurrency int
}

// NewExactEngine builds an engine bounding concurrent disk hashing to concurrency (min 1).
func NewExactEngine(store *db.Store, concurrency int) *ExactEngine {
	if concurrency < 1 {
		concurrency = 1
	}
	return &ExactEngine{store: store, concurrency: concurrency}
}

// physGroup is one physical inode within a candidate group.
type physGroup struct {
	members []int // indexes into the working file slice
}

// resolveSourcePath joins a POSIX rel_path to a source root, rejecting any escape from the root.
func resolveSourcePath(root, rel string) (string, error) {
	if root == "" {
		return "", errors.New("empty source root")
	}
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("invalid rel_path %q", rel)
	}
	native := filepath.FromSlash(rel)
	if filepath.IsAbs(native) || filepath.VolumeName(native) != "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", fmt.Errorf("rel_path %q is absolute", rel)
	}
	for _, part := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return "", fmt.Errorf("rel_path %q escapes source root", rel)
		}
	}
	abs := filepath.Join(root, filepath.Clean(native))
	back, err := filepath.Rel(root, abs)
	if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("rel_path %q escapes source root", rel)
	}
	return abs, nil
}

type hashJob struct {
	key  int // index of the job's physical group
	path string
	size int64
}

type hashResult struct {
	key     int
	partial string
	full    string
	err     error
}

// runHashJobs executes fn for every job with at most e.concurrency in flight.
func (e *ExactEngine) runHashJobs(ctx context.Context, jobs []hashJob, fn func(hashJob) hashResult) ([]hashResult, error) {
	results := make([]hashResult, len(jobs))
	if len(jobs) == 0 {
		return results, nil
	}
	sem := make(chan struct{}, e.concurrency)
	var wg sync.WaitGroup
loop:
	for i := range jobs {
		select {
		case <-ctx.Done():
			break loop
		case sem <- struct{}{}:
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			if ctx.Err() != nil {
				results[i] = hashResult{key: jobs[i].key, err: ctx.Err()}
				return
			}
			results[i] = fn(jobs[i])
		}(i)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func groupByPhysicalKey(files []db.FileRecord, idxs []int) []physGroup {
	byKey := make(map[PhysicalKey]int)
	var out []physGroup
	for _, i := range idxs {
		k := PhysicalKeyOf(files[i])
		gi, ok := byKey[k]
		if !ok {
			gi = len(out)
			byKey[k] = gi
			out = append(out, physGroup{})
		}
		out[gi].members = append(out[gi].members, i)
	}
	return out
}

// Run executes Stage 1 (size), Stage 2 (edge hash) and Stage 3 (full BLAKE3), persisting hashes
// as it goes. sourceID > 0 restricts the run to one source; 0 spans all sources. Files that cannot
// be read (missing, unreadable, unresolvable path) are skipped and stay unhashed.
func (e *ExactEngine) Run(ctx context.Context, sourceID int64) (ExactReport, error) {
	sources, err := e.store.ListSources(ctx)
	if err != nil {
		return ExactReport{}, err
	}
	roots := make(map[int64]string, len(sources))
	for _, s := range sources {
		roots[s.ID] = s.RootPath
	}

	files, err := e.store.ListSizeDuplicateCandidates(ctx, sourceID)
	if err != nil {
		return ExactReport{}, err
	}
	report := ExactReport{Stage1Candidates: len(files)}
	absOf := func(f db.FileRecord) (string, error) {
		root, ok := roots[f.SourceID]
		if !ok {
			return "", fmt.Errorf("unknown source %d", f.SourceID)
		}
		return resolveSourcePath(root, f.RelPath)
	}

	// ---- Stage 1: size groups, collapsing pure-hardlink groups without any disk read.
	var sizeOrder []int64
	bySize := make(map[int64][]int)
	for i, f := range files {
		if _, ok := bySize[f.SizeBytes]; !ok {
			sizeOrder = append(sizeOrder, f.SizeBytes)
		}
		bySize[f.SizeBytes] = append(bySize[f.SizeBytes], i)
	}

	var groups []ExactGroup
	var multi [][]physGroup // size groups with >1 physical copy
	for _, size := range sizeOrder {
		phys := groupByPhysicalKey(files, bySize[size])
		if len(phys) > 1 {
			multi = append(multi, phys)
			continue
		}
		// Single inode: every row is the very same bytes.
		idxs := bySize[size]
		hash := ""
		for _, i := range idxs {
			if files[i].Blake3Hash != "" {
				hash = files[i].Blake3Hash
				break
			}
		}
		sel := make([]db.FileRecord, 0, len(idxs))
		for _, i := range idxs {
			sel = append(sel, files[i])
		}
		groups = append(groups, buildExactGroup(hash, sel))
	}

	// ---- Stage 2: edge hashes, one read per physical inode lacking a partial hash.
	type partialInfo struct {
		partial string
		full    string // only known for small files hashed in this run
	}
	info := make(map[PhysicalKey]*partialInfo)
	var jobs []hashJob
	var jobGroups []physGroup
	var jobKeys []PhysicalKey
	for _, phys := range multi {
		for _, pg := range phys {
			k := PhysicalKeyOf(files[pg.members[0]])
			pi := &partialInfo{}
			for _, m := range pg.members {
				if files[m].PartialHash != "" {
					pi.partial = files[m].PartialHash
					break
				}
			}
			info[k] = pi
			if pi.partial != "" {
				continue
			}
			abs, err := absOf(files[pg.members[0]])
			if err != nil {
				continue
			}
			jobs = append(jobs, hashJob{key: len(jobGroups), path: abs, size: files[pg.members[0]].SizeBytes})
			jobGroups = append(jobGroups, pg)
			jobKeys = append(jobKeys, k)
		}
	}
	results, err := e.runHashJobs(ctx, jobs, func(j hashJob) hashResult {
		p, f, err := HashPartialBLAKE3(j.path, j.size)
		return hashResult{key: j.key, partial: p, full: f, err: err}
	})
	if err != nil {
		return ExactReport{}, err
	}
	partialUpdates := make(map[int64]string)
	for _, r := range results {
		if r.err != nil {
			continue
		}
		report.Stage2Hashed++
		pi := info[jobKeys[r.key]]
		pi.partial, pi.full = r.partial, r.full
		for _, m := range jobGroups[r.key].members {
			files[m].PartialHash = r.partial
			partialUpdates[files[m].ID] = r.partial
		}
	}
	// Members of an inode that already had a partial hash on another row stay consistent.
	for _, phys := range multi {
		for _, pg := range phys {
			pi := info[PhysicalKeyOf(files[pg.members[0]])]
			if pi.partial == "" {
				continue
			}
			for _, m := range pg.members {
				if files[m].PartialHash == "" {
					files[m].PartialHash = pi.partial
					partialUpdates[files[m].ID] = pi.partial
				}
			}
		}
	}
	if err := e.store.UpdatePartialHashesBatch(ctx, partialUpdates); err != nil {
		return ExactReport{}, err
	}

	// ---- Stage 3: full hashes for physical copies that collide on (size, partial).
	var fullJobs []hashJob
	var fullGroups []physGroup
	var fullKeys []PhysicalKey
	fullKnown := make(map[PhysicalKey]string)
	fromStored := make(map[PhysicalKey]bool) // hash already persisted on a sibling row
	blakeUpdates := make(map[int64]string)

	for _, phys := range multi {
		byPartial := make(map[string][]physGroup)
		var order []string
		for _, pg := range phys {
			p := files[pg.members[0]].PartialHash
			if p == "" {
				continue // could not be read in Stage 2
			}
			if _, ok := byPartial[p]; !ok {
				order = append(order, p)
			}
			byPartial[p] = append(byPartial[p], pg)
		}
		for _, p := range order {
			colliding := byPartial[p]
			if len(colliding) < 2 {
				continue
			}
			for _, pg := range colliding {
				k := PhysicalKeyOf(files[pg.members[0]])
				known := ""
				for _, m := range pg.members {
					if files[m].Blake3Hash != "" {
						known = files[m].Blake3Hash
						break
					}
				}
				if known != "" {
					fullKnown[k] = known
					fromStored[k] = true
					continue
				}
				if known = info[k].full; known != "" {
					fullKnown[k] = known // free by-product of the Stage 2 read of a small file
					continue
				}
				abs, err := absOf(files[pg.members[0]])
				if err != nil {
					continue
				}
				fullJobs = append(fullJobs, hashJob{key: len(fullGroups), path: abs, size: files[pg.members[0]].SizeBytes})
				fullGroups = append(fullGroups, pg)
				fullKeys = append(fullKeys, k)
			}
		}
	}
	fullResults, err := e.runHashJobs(ctx, fullJobs, func(j hashJob) hashResult {
		h, err := hashFileBLAKE3Sized(j.path, j.size)
		return hashResult{key: j.key, full: h, err: err}
	})
	if err != nil {
		return ExactReport{}, err
	}
	for _, r := range fullResults {
		if r.err != nil {
			continue
		}
		report.Stage3Hashed++
		k := fullKeys[r.key]
		fullKnown[k] = r.full
	}
	for _, phys := range multi {
		for _, pg := range phys {
			k := PhysicalKeyOf(files[pg.members[0]])
			h, ok := fullKnown[k]
			if !ok {
				continue
			}
			missing := 0
			for _, m := range pg.members {
				if files[m].Blake3Hash == "" {
					files[m].Blake3Hash = h
					blakeUpdates[files[m].ID] = h
					missing++
				}
			}
			if !fromStored[k] {
				missing-- // the representative paid for the hash (disk read or Stage 2 by-product)
			}
			if missing > 0 {
				report.Stage3HardlinkReused += missing
			}
		}
	}
	if err := e.store.UpdateBLAKE3HashesBatch(ctx, blakeUpdates); err != nil {
		return ExactReport{}, err
	}

	// ---- Report: regroup every multi-copy size group by its (now known) full hash.
	byHash := make(map[string][]db.FileRecord)
	for _, phys := range multi {
		for _, pg := range phys {
			for _, m := range pg.members {
				if h := files[m].Blake3Hash; h != "" {
					byHash[h] = append(byHash[h], files[m])
				}
			}
		}
	}
	for h, members := range byHash {
		if len(members) < 2 {
			continue
		}
		groups = append(groups, buildExactGroup(h, members))
	}

	sortExactGroups(groups)
	for _, g := range groups {
		report.TotalWastedBytes += g.WastedBytes
		if g.AlreadyHardlinked {
			report.HardlinkOnlyGroups++
		}
	}
	report.Groups = groups
	if report.Groups == nil {
		report.Groups = []ExactGroup{}
	}
	return report, nil
}

// ListExactGroups reads exact duplicate groups straight from the database without touching disk.
// It returns the plain DuplicateGroup view alongside the hardlink-aware ExactGroup view, in the
// same order.
func (e *ExactEngine) ListExactGroups(ctx context.Context, sourceID int64) ([]DuplicateGroup, []ExactGroup, error) {
	files, err := e.store.ListExactDuplicateFiles(ctx, sourceID)
	if err != nil {
		return nil, nil, err
	}
	byHash := make(map[string][]db.FileRecord)
	for _, f := range files {
		byHash[f.Blake3Hash] = append(byHash[f.Blake3Hash], f)
	}
	exact := make([]ExactGroup, 0, len(byHash))
	for h, members := range byHash {
		exact = append(exact, buildExactGroup(h, members))
	}
	sortExactGroups(exact)
	plain := make([]DuplicateGroup, len(exact))
	for i, g := range exact {
		plain[i] = g.DuplicateGroup
	}
	return plain, exact, nil
}

// buildExactGroup derives physical-copy and wasted-byte accounting for files sharing content.
func buildExactGroup(hash string, members []db.FileRecord) ExactGroup {
	files := append([]db.FileRecord(nil), members...)
	sort.Slice(files, func(i, j int) bool { return files[i].ID < files[j].ID })

	keys := make(map[PhysicalKey]struct{}, len(files))
	ids := make([]int64, 0, len(files))
	var size int64
	for _, f := range files {
		keys[PhysicalKeyOf(f)] = struct{}{}
		ids = append(ids, f.ID)
		if f.SizeBytes > size {
			size = f.SizeBytes
		}
	}
	copies := len(keys)
	wasted := int64(0)
	if copies > 1 {
		wasted = int64(copies-1) * size
	}
	return ExactGroup{
		DuplicateGroup: DuplicateGroup{
			BLAKE3Hash:  hash,
			SizeBytes:   size,
			WastedBytes: wasted,
			FileIDs:     ids,
		},
		PhysicalCopies:    copies,
		HardlinkCount:     len(files) - copies,
		AlreadyHardlinked: copies == 1,
		Files:             files,
	}
}

func sortExactGroups(groups []ExactGroup) {
	sort.Slice(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		if a.WastedBytes != b.WastedBytes {
			return a.WastedBytes > b.WastedBytes
		}
		if a.SizeBytes != b.SizeBytes {
			return a.SizeBytes > b.SizeBytes
		}
		if a.BLAKE3Hash != b.BLAKE3Hash {
			return a.BLAKE3Hash < b.BLAKE3Hash
		}
		return len(a.FileIDs) > 0 && len(b.FileIDs) > 0 && a.FileIDs[0] < b.FileIDs[0]
	})
}
