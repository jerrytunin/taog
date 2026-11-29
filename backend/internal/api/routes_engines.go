package api

import (
	"context"
	"errors"
	"github.com/jerrytunin/taog/internal/analytics"
	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/health"
	"github.com/jerrytunin/taog/internal/scanner"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const thumbPrefix = "/api/v1/thumbs/"

var validThumb = regexp.MustCompile(`^[a-fA-F0-9]{2}/[a-zA-Z0-9_-]+\.webp$`)

type object = map[string]any
type badInput string

func (e badInput) Error() string { return string(e) }
func respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		var invalid badInput
		switch {
		case errors.As(err, &invalid):
			writeError(w, 400, err.Error())
		case errors.Is(err, db.ErrFileNotFound):
			writeError(w, 404, "file not found")
		case errors.Is(err, db.ErrBitRotEventNotFound):
			writeError(w, 404, "event not found")
		case errors.Is(err, health.ErrAlreadyHealed), errors.Is(err, health.ErrNoHealthyDuplicate), errors.Is(err, health.ErrTargetChanged):
			writeError(w, 409, err.Error())
		case errors.Is(err, db.ErrSourceNotFound):
			writeError(w, 404, "source not found")
		default:
			writeError(w, 500, "operation failed")
		}
		return
	}
	writeJSON(w, 200, v)
}
func (s *Server) engineRoutes() {
	s.mux.HandleFunc("POST /api/v1/sources/{id}/scan", s.scan)
	s.mux.HandleFunc("GET /api/v1/thumbs/{shard}/{file}", s.thumb)
	for _, pattern := range []string{"GET /files/{id}", "GET /search", "POST /dedup/exact/run", "GET /dedup/exact", "POST /dedup/folders/run", "GET /dedup/folders", "POST /media/similar/run", "GET /media/similar", "POST /integrity/scrub", "GET /integrity/bitrot", "POST /integrity/bitrot/{id}/heal", "POST /integrity/inspect", "GET /integrity/issues", "GET /analytics/treemap", "POST /analytics/snapshots", "GET /analytics/growth", "GET /analytics/tiers"} {
		method, path, _ := strings.Cut(pattern, " ")
		s.mux.HandleFunc(method+" /api/v1"+path, func(w http.ResponseWriter, r *http.Request) { v, err := s.operation(r, path); respond(w, v, err) })
	}
}
func (s *Server) thumb(w http.ResponseWriter, r *http.Request) {
	if s.cfg.ThumbDir == "" {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(s.cfg.ThumbDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	f, err := root.Open(r.PathValue("shard") + "/" + r.PathValue("file"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/webp")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}
func (s *Server) scan(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, 400, "invalid source ID")
		return
	}
	if _, err := s.store.GetSource(r.Context(), id); err != nil {
		respond(w, nil, err)
		return
	}
	if _, busy := s.scans.LoadOrStore(id, true); busy {
		writeError(w, 409, "scan already running")
		return
	}
	run := func(ctx context.Context) error {
		defer s.scans.Delete(id)
		err := s.scanner.Scan(ctx, scanner.ScanOptions{SourceID: id, Thumbnails: true}, func(p scanner.ScanProgress) { s.hub.Publish("scan_progress", p) })
		if err == nil {
			_, err = s.growth.CaptureSnapshot(ctx, id, time.Now())
		}
		result := object{"source_id": id, "success": err == nil}
		if err != nil {
			result["error"] = err.Error()
		}
		s.alert(ctx, "scan_complete", result)
		return err
	}
	if r.URL.Query().Get("sync") == "true" {
		err := run(r.Context())
		respond(w, object{"source_id": id, "status": "complete"}, err)
		return
	}
	go run(context.WithoutCancel(r.Context()))
	writeJSON(w, 202, object{"source_id": id, "status": "accepted"})
}
func (s *Server) operation(r *http.Request, path string) (any, error) {
	ctx := r.Context()
	q := r.URL.Query()
	var source int64
	if q.Has("source_id") {
		n, err := strconv.ParseInt(q.Get("source_id"), 10, 64)
		if err != nil || n < 1 {
			return nil, badInput("invalid source_id")
		}
		source = n
	}
	switch path {
	case "/files/{id}":
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			return nil, badInput("invalid file ID")
		}
		return s.store.GetFileByID(ctx, id)
	case "/search":
		limit := 50
		if q.Has("limit") {
			n, err := strconv.Atoi(q.Get("limit"))
			if err != nil || n < 1 {
				return nil, badInput("invalid limit")
			}
			limit = n
		}
		if strings.TrimSpace(q.Get("q")) == "" {
			return nil, badInput("query required")
		}
		rows, err := s.store.SearchFiles(ctx, q.Get("q"), limit)
		return object{"files": rows}, err
	case "/dedup/exact/run":
		return s.exact.Run(ctx, source)
	case "/dedup/exact":
		groups, details, err := s.exact.ListExactGroups(ctx, source)
		return object{"groups": groups, "details": details}, err
	case "/dedup/folders/run":
		n, err := s.folders.BuildMerkleTrees(ctx, source)
		return object{"directories": n}, err
	case "/dedup/folders":
		overlap := 0.95
		if q.Has("min_overlap") {
			n, err := strconv.ParseFloat(q.Get("min_overlap"), 64)
			if err != nil || math.IsNaN(n) || n <= 0 || n > 1 {
				return nil, badInput("invalid min_overlap")
			}
			overlap = n
		}
		exact, err := s.folders.FindFolderCloneGroups(ctx)
		if err != nil {
			return nil, err
		}
		subset, err := s.folders.FindSubsetFolderClones(ctx, overlap)
		return object{"exact_clones": exact, "subset_clones": subset}, err
	case "/media/similar/run":
		n, k, err := s.media.IndexMediaHashes(ctx, source)
		return object{"indexed": n, "skipped": k}, err
	case "/media/similar":
		kind := q.Get("type")
		if kind == "" {
			kind = "image"
		}
		if kind != "image" && kind != "audio" && kind != "video" {
			return nil, badInput("invalid media type")
		}
		dist := 8
		if q.Has("max_distance") {
			n, err := strconv.Atoi(q.Get("max_distance"))
			if err != nil || n < 0 || n > 64 {
				return nil, badInput("invalid max_distance")
			}
			dist = n
		}
		groups, err := s.media.FindSimilarMedia(ctx, kind, source, dist)
		if err != nil {
			return nil, err
		}
		ids := make(map[int64]struct{})
		for _, group := range groups {
			ids[group.AnchorFileID] = struct{}{}
			for _, id := range group.FileIDs {
				ids[id] = struct{}{}
			}
		}
		files, err := s.referencedFiles(ctx, ids)
		return object{"clusters": groups, "files": files}, err
	case "/integrity/scrub":
		report, err := s.scrubber.Scrub(ctx, source)
		for _, ev := range report.Events {
			s.alert(ctx, "bitrot_detected", ev)
		}
		if err == nil {
			s.alert(ctx, "scrub_complete", report)
		}
		return report, err
	case "/integrity/bitrot":
		rows, err := s.scrubber.ListEvents(ctx, q.Get("status"))
		if err != nil {
			return nil, err
		}
		ids := make(map[int64]struct{})
		for _, row := range rows {
			ids[row.FileID] = struct{}{}
			if row.HealedFromFileID != nil {
				ids[*row.HealedFromFileID] = struct{}{}
			}
		}
		files, err := s.referencedFiles(ctx, ids)
		return object{"events": rows, "files": files}, err
	case "/integrity/bitrot/{id}/heal":
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			return nil, badInput("invalid event ID")
		}
		v, err := s.scrubber.HealEvent(ctx, id)
		if err == nil {
			s.alert(ctx, "bitrot_healed", v)
		}
		return v, err
	case "/integrity/inspect":
		rows, err := s.inspector.InspectSource(ctx, source)
		return object{"issues": rows}, err
	case "/integrity/issues":
		rows, err := s.inspector.ListIssues(ctx, source)
		return object{"issues": rows}, err
	case "/analytics/treemap":
		opts := analytics.TreemapOptions{SourceID: source, RootPath: q.Get("root_path")}
		if q.Has("max_depth") {
			depth, err := strconv.Atoi(q.Get("max_depth"))
			if err != nil || depth < 1 || depth > 8 {
				return nil, badInput("invalid max_depth")
			}
			opts.MaxDepth = depth
		}
		return s.treemap.BuildTreemap(ctx, opts)
	case "/analytics/snapshots":
		n, err := s.growth.CaptureSnapshot(ctx, source, time.Now())
		return object{"snapshots": n}, err
	case "/analytics/growth":
		window := q.Get("window")
		if window == "" {
			window = "24h"
		}
		if _, err := analytics.ParseWindow(window); err != nil {
			return nil, badInput("invalid window")
		}
		return s.growth.ComputeGrowthDeltas(ctx, source, window, 100)
	default:
		return s.tiers.ComputeTiers(ctx, source)
	}
}

func (s *Server) referencedFiles(ctx context.Context, ids map[int64]struct{}) (map[int64]db.FileRecord, error) {
	files := make(map[int64]db.FileRecord, len(ids))
	for id := range ids {
		file, err := s.store.GetFileByID(ctx, id)
		if errors.Is(err, db.ErrFileNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files[id] = file
	}
	return files, nil
}
