package api

import (
	"context"
	"errors"
	"fmt"
	"github.com/jerrytunin/taog/internal/analytics"
	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/health"
	"github.com/jerrytunin/taog/internal/scanner"
	"log/slog"
	"math"
	"net/http"
	"net/url"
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
			slog.Error("api operation failed", "err", err)
			writeError(w, 500, "operation failed")
		}
		return
	}
	writeJSON(w, 200, v)
}
func (s *Server) engineRoutes() {
	s.mux.HandleFunc("POST /api/v1/sources/{id}/scan", s.scan)
	s.mux.HandleFunc("DELETE /api/v1/sources/{id}/scan", s.cancelScan)
	s.mux.HandleFunc("GET /api/v1/jobs", s.listJobs)
	s.mux.HandleFunc("DELETE /api/v1/jobs/{id}", s.cancelJob)
	s.mux.HandleFunc("GET /api/v1/thumbs/{shard}/{file}", s.thumb)
	s.mux.HandleFunc("POST /api/v1/dedup/exact/run", s.handleEngineJob("dedup_exact", func(ctx context.Context, src int64) (any, string, error) {
		rep, err := s.exact.Run(ctx, src)
		if err != nil {
			return nil, "", err
		}
		return rep, fmt.Sprintf("%d groups indexed", len(rep.Groups)), nil
	}))
	s.mux.HandleFunc("POST /api/v1/dedup/folders/run", s.handleEngineJob("dedup_folders", func(ctx context.Context, src int64) (any, string, error) {
		n, err := s.folders.BuildMerkleTrees(ctx, src)
		if err != nil {
			return nil, "", err
		}
		return object{"directories": n}, fmt.Sprintf("%d directories hashed", n), nil
	}))
	s.mux.HandleFunc("POST /api/v1/media/similar/run", s.handleEngineJob("media_similar", func(ctx context.Context, src int64) (any, string, error) {
		n, k, err := s.media.IndexMediaHashes(ctx, src)
		if err != nil {
			return nil, "", err
		}
		return object{"indexed": n, "skipped": k}, fmt.Sprintf("%d indexed, %d skipped", n, k), nil
	}))
	s.mux.HandleFunc("POST /api/v1/integrity/scrub", s.handleEngineJob("integrity_scrub", func(ctx context.Context, src int64) (any, string, error) {
		report, err := s.scrubber.Scrub(ctx, src)
		for _, ev := range report.Events {
			s.alert(s.baseCtx, "bitrot_detected", ev)
		}
		if err != nil {
			return nil, "", err
		}
		s.alert(s.baseCtx, "scrub_complete", report)
		return report, fmt.Sprintf("%d checked, %d bit-rot detected", report.FilesChecked, report.BitRotDetected), nil
	}))
	s.mux.HandleFunc("POST /api/v1/integrity/inspect", s.handleEngineJob("integrity_inspect", func(ctx context.Context, src int64) (any, string, error) {
		rows, err := s.inspector.InspectSource(ctx, src)
		if err != nil {
			return nil, "", err
		}
		return object{"issues": rows}, fmt.Sprintf("%d issues found", len(rows)), nil
	}))
	for _, pattern := range []string{"GET /files/{id}", "GET /search", "GET /dedup/exact", "GET /dedup/folders", "GET /media/similar", "GET /integrity/bitrot", "POST /integrity/bitrot/{id}/heal", "GET /integrity/issues", "GET /analytics/treemap", "GET /analytics/size-distribution", "GET /analytics/file-types", "GET /analytics/dir-files", "POST /analytics/snapshots", "GET /analytics/growth", "GET /analytics/tiers"} {
		method, path, _ := strings.Cut(pattern, " ")
		s.mux.HandleFunc(method+" /api/v1"+path, func(w http.ResponseWriter, r *http.Request) { v, err := s.operation(r, path); respond(w, v, err) })
	}
}

func parseOptionalSourceID(r *http.Request) (int64, error) {
	q := r.URL.Query()
	if !q.Has("source_id") || strings.TrimSpace(q.Get("source_id")) == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(q.Get("source_id"), 10, 64)
	if err != nil || n < 1 {
		return 0, badInput("invalid source_id")
	}
	return n, nil
}

func parseOptionalPagination(q url.Values) (limit, offset int, err error) {
	if q.Has("limit") && strings.TrimSpace(q.Get("limit")) != "" {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 {
			return 0, 0, badInput("invalid limit")
		}
		limit = n
	}
	if q.Has("offset") && strings.TrimSpace(q.Get("offset")) != "" {
		n, err := strconv.Atoi(q.Get("offset"))
		if err != nil || n < 0 {
			return 0, 0, badInput("invalid offset")
		}
		offset = n
	}
	return limit, offset, nil
}

func slicePage[T any](items []T, limit, offset int) []T {
	if limit <= 0 && offset <= 0 {
		if items == nil {
			return []T{}
		}
		return items
	}
	if offset >= len(items) {
		return []T{}
	}
	end := len(items)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return items[offset:end]
}

func (s *Server) listJobs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, object{"jobs": s.jobs.List()})
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, 400, "invalid job ID")
		return
	}
	job, err := s.jobs.Cancel(id)
	switch {
	case errors.Is(err, ErrJobNotFound):
		writeError(w, 404, "job not found")
	case errors.Is(err, ErrJobNotRunning):
		writeError(w, 409, "job is not running")
	case err != nil:
		slog.Error("cancel job failed", "job_id", id, "err", err)
		writeError(w, 500, "failed to cancel job")
	default:
		slog.Info("job cancellation requested", "job_id", job.ID, "kind", job.Kind, "source_id", job.SourceID)
		writeJSON(w, http.StatusOK, object{"cancelled": true, "job": job})
	}
}

func (s *Server) cancelScan(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, 400, "invalid source ID")
		return
	}
	job, ok := s.jobs.CancelScan(id)
	if !ok {
		writeError(w, 404, "no running scan for source")
		return
	}
	slog.Info("scan cancellation requested", "job_id", job.ID, "source_id", id)
	writeJSON(w, http.StatusOK, object{"cancelled": true, "source_id": id, "job_id": job.ID})
}

func (s *Server) handleEngineJob(kind string, fn func(context.Context, int64) (any, string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		source, err := parseOptionalSourceID(r)
		if err != nil {
			respond(w, nil, err)
			return
		}
		isAsync := r.URL.Query().Get("async") == "true"
		parent := r.Context()
		if isAsync {
			parent = s.baseCtx
		}
		job, jobCtx, finish, err := s.jobs.Start(parent, kind, source)
		if errors.Is(err, ErrJobConflict) {
			writeError(w, http.StatusConflict, kind+" already running")
			return
		}
		if err != nil {
			respond(w, nil, err)
			return
		}
		s.hub.Publish("job_started", job)
		slog.Info("job started", "job_id", job.ID, "kind", kind, "source_id", source, "async", isAsync)

		execJob := func() (any, error) {
			res, msg, runErr := fn(jobCtx, source)
			done := finish(res, msg, runErr)
			s.hub.Publish("job_complete", done)
			switch done.Status {
			case JobStatusCompleted:
				slog.Info("job completed", "job_id", done.ID, "kind", kind, "source_id", source, "duration_ms", done.DurationMS, "message", done.Message)
			case JobStatusCancelled:
				slog.Warn("job cancelled", "job_id", done.ID, "kind", kind, "source_id", source, "duration_ms", done.DurationMS)
			default:
				slog.Error("job failed", "job_id", done.ID, "kind", kind, "source_id", source, "duration_ms", done.DurationMS, "err", runErr)
			}
			return res, runErr
		}

		if isAsync {
			go func() { _, _ = execJob() }()
			writeJSON(w, http.StatusAccepted, object{"job": job})
			return
		}
		res, runErr := execJob()
		respond(w, res, runErr)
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
func (s *Server) startSourceScan(parent context.Context, id int64, isSync bool) (Job, error) {
	if _, err := s.store.GetSource(parent, id); err != nil {
		return Job{}, err
	}
	job, scanCtx, finish, err := s.jobs.Start(parent, "scan", id)
	if err != nil {
		return Job{}, err
	}
	s.hub.Publish("job_started", job)
	slog.Info("scan started", "job_id", job.ID, "source_id", id, "sync", isSync)

	run := func() error {
		var last scanner.ScanProgress
		err := s.scanner.Scan(scanCtx, scanner.ScanOptions{SourceID: id, Thumbnails: true}, func(p scanner.ScanProgress) {
			last = p
			s.hub.Publish("scan_progress", p)
		})
		if err == nil {
			_, err = s.growth.CaptureSnapshot(scanCtx, id, time.Now())
		}
		result := object{"source_id": id, "success": err == nil}
		msg := fmt.Sprintf("%d visited, %d indexed, %d skipped, %d deleted", last.FilesVisited, last.FilesIndexed, last.FilesSkipped, last.FilesDeleted)
		if err != nil {
			result["error"] = err.Error()
		}
		done := finish(result, msg, err)
		s.hub.Publish("job_complete", done)
		switch done.Status {
		case JobStatusCompleted:
			slog.Info("scan completed", "job_id", done.ID, "source_id", id, "duration_ms", done.DurationMS, "message", msg)
		case JobStatusCancelled:
			slog.Warn("scan cancelled", "job_id", done.ID, "source_id", id, "duration_ms", done.DurationMS)
		default:
			slog.Error("scan failed", "job_id", done.ID, "source_id", id, "duration_ms", done.DurationMS, "err", err)
		}
		s.alert(s.baseCtx, "scan_complete", result)
		return err
	}
	if isSync {
		return job, run()
	}
	go func() { _ = run() }()
	return job, nil
}

func (s *Server) scan(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, 400, "invalid source ID")
		return
	}
	isSync := r.URL.Query().Get("sync") == "true"
	parent := s.baseCtx
	if isSync {
		parent = r.Context()
	}
	job, err := s.startSourceScan(parent, id, isSync)
	if errors.Is(err, ErrJobConflict) {
		writeError(w, 409, "scan already running")
		return
	}
	if isSync {
		respond(w, object{"source_id": id, "status": "complete"}, err)
		return
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	writeJSON(w, 202, object{"source_id": id, "status": "accepted", "job_id": job.ID})
}
func (s *Server) operation(r *http.Request, path string) (any, error) {
	ctx := r.Context()
	q := r.URL.Query()
	source, err := parseOptionalSourceID(r)
	if err != nil {
		return nil, err
	}
	switch path {
	case "/files/{id}":
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			return nil, badInput("invalid file ID")
		}
		return s.store.GetFileByID(ctx, id)
	case "/search":
		opts := db.SearchOptions{
			Query:    q.Get("q"),
			Scope:    strings.ToLower(strings.TrimSpace(q.Get("scope"))),
			SourceID: source,
			Ext:      q.Get("ext"),
			Mime:     q.Get("mime"),
			Limit:    50,
		}
		if opts.Scope != "" && opts.Scope != "all" && opts.Scope != "name" {
			return nil, badInput("invalid scope")
		}
		if q.Has("limit") {
			n, err := strconv.Atoi(q.Get("limit"))
			if err != nil || n < 1 {
				return nil, badInput("invalid limit")
			}
			opts.Limit = n
		}
		if q.Has("offset") && strings.TrimSpace(q.Get("offset")) != "" {
			n, err := strconv.Atoi(q.Get("offset"))
			if err != nil || n < 0 {
				return nil, badInput("invalid offset")
			}
			opts.Offset = n
		}
		if q.Has("min_size") && strings.TrimSpace(q.Get("min_size")) != "" {
			n, err := strconv.ParseInt(q.Get("min_size"), 10, 64)
			if err != nil || n < 0 {
				return nil, badInput("invalid min_size")
			}
			opts.MinSize = &n
		}
		if q.Has("max_size") && strings.TrimSpace(q.Get("max_size")) != "" {
			n, err := strconv.ParseInt(q.Get("max_size"), 10, 64)
			if err != nil || n < 0 {
				return nil, badInput("invalid max_size")
			}
			opts.MaxSize = &n
		}
		if strings.TrimSpace(opts.Query) == "" && !opts.HasFilters() {
			return nil, badInput("query or filter required")
		}
		rows, err := s.store.SearchFilesWithOptions(ctx, opts)
		return object{"files": rows}, err
	case "/dedup/exact":
		limit, offset, err := parseOptionalPagination(q)
		if err != nil {
			return nil, err
		}
		groups, details, err := s.exact.ListExactGroups(ctx, source)
		if err != nil {
			return nil, err
		}
		var totalWasted int64
		var hardlinkOnly int
		for _, g := range details {
			if g.AlreadyHardlinked {
				hardlinkOnly++
			} else {
				totalWasted += g.WastedBytes
			}
		}
		return object{
			"groups":               slicePage(groups, limit, offset),
			"details":              slicePage(details, limit, offset),
			"total":                len(groups),
			"total_wasted_bytes":   totalWasted,
			"hardlink_only_groups": hardlinkOnly,
		}, nil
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
	case "/media/similar":
		limit, offset, err := parseOptionalPagination(q)
		if err != nil {
			return nil, err
		}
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
		pageGroups := slicePage(groups, limit, offset)
		ids := make(map[int64]struct{})
		for _, group := range pageGroups {
			ids[group.AnchorFileID] = struct{}{}
			for _, id := range group.FileIDs {
				ids[id] = struct{}{}
			}
		}
		files, err := s.referencedFiles(ctx, ids)
		return object{"clusters": pageGroups, "files": files, "total": len(groups)}, err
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
	case "/integrity/issues":
		limit, offset, err := parseOptionalPagination(q)
		if err != nil {
			return nil, err
		}
		kind := strings.ToLower(strings.TrimSpace(q.Get("kind")))
		if kind != "" && kind != "all" && kind != "corrupt" && kind != "mismatch" {
			return nil, badInput("invalid kind")
		}
		rows, total, err := s.inspector.ListIssuesPage(ctx, source, kind, limit, offset)
		return object{"issues": rows, "total": total, "limit": limit, "offset": offset}, err
	case "/analytics/size-distribution":
		var minSize, maxSize *int64
		if q.Has("min_size") && strings.TrimSpace(q.Get("min_size")) != "" {
			n, err := strconv.ParseInt(q.Get("min_size"), 10, 64)
			if err != nil || n < 0 {
				return nil, badInput("invalid min_size")
			}
			minSize = &n
		}
		if q.Has("max_size") && strings.TrimSpace(q.Get("max_size")) != "" {
			n, err := strconv.ParseInt(q.Get("max_size"), 10, 64)
			if err != nil || n < 0 {
				return nil, badInput("invalid max_size")
			}
			maxSize = &n
		}
		topLimit := 15
		if q.Has("top_limit") && strings.TrimSpace(q.Get("top_limit")) != "" {
			n, err := strconv.Atoi(q.Get("top_limit"))
			if err != nil || n < 1 {
				return nil, badInput("invalid top_limit")
			}
			topLimit = n
		}
		return s.dist.ComputeSizeDistribution(ctx, source, minSize, maxSize, topLimit)
	case "/analytics/file-types":
		limit := 20
		if q.Has("limit") && strings.TrimSpace(q.Get("limit")) != "" {
			n, err := strconv.Atoi(q.Get("limit"))
			if err != nil || n < 1 {
				return nil, badInput("invalid limit")
			}
			limit = n
		}
		return s.dist.ComputeFileTypes(ctx, source, limit)
	case "/analytics/dir-files":
		limit := 50
		if q.Has("limit") && strings.TrimSpace(q.Get("limit")) != "" {
			n, err := strconv.Atoi(q.Get("limit"))
			if err != nil || n < 1 {
				return nil, badInput("invalid limit")
			}
			limit = n
		}
		rows, total, err := s.treemap.ListDirectFiles(ctx, source, q.Get("dir_path"), limit)
		return object{"files": rows, "total": total}, err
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
	if len(ids) == 0 {
		return map[int64]db.FileRecord{}, nil
	}
	list := make([]int64, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	return s.store.GetFilesByIDs(ctx, list)
}
