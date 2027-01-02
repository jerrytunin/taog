package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jerrytunin/taog/internal/analytics"
	"github.com/jerrytunin/taog/internal/dedup"
	"github.com/jerrytunin/taog/internal/health"
	"github.com/jerrytunin/taog/internal/remediate"
	"github.com/jerrytunin/taog/internal/scanner"
	"net/http"
	"strings"
	"time"

	"github.com/jerrytunin/taog/internal/config"
	"github.com/jerrytunin/taog/internal/db"
)

const serviceVersion = "0.1.0-alpha"

// Server serves Taog REST, SSE, and MCP JSON-RPC endpoints.
type Server struct {
	remediator *remediate.Engine
	hub        *EventHub
	jobs       *JobManager
	baseCtx    context.Context
	baseCancel context.CancelFunc
	scanner    scanner.Scanner
	exact      *dedup.ExactEngine
	folders    *dedup.FolderEngine
	media      *dedup.PerceptualEngine
	scrubber   *health.Scrubber
	inspector  *health.Inspector
	treemap    *analytics.TreemapEngine
	growth     *analytics.GrowthEngine
	tiers      *analytics.TieringEngine
	dist       *analytics.DistributionEngine
	cfg        config.Config
	store      *db.Store
	mux        *http.ServeMux
}

// NewServer constructs an HTTP handler wired to the provided Config and Store.
func NewServer(cfg config.Config, store *db.Store) *Server {
	scrubber := health.NewScrubber(store, cfg.ScanConcurrency)
	baseCtx, baseCancel := context.WithCancel(context.Background())
	sc := scanner.NewDefaultEngine(store, cfg.ThumbDir, cfg.ScanConcurrency)
	if len(cfg.ExcludeDirs) > 0 {
		sc = scanner.NewEngine(store,
			scanner.WithExtractor(scanner.NewContentExtractor(nil)),
			scanner.WithPreviewer(scanner.NewMediaPreviewer(nil)),
			scanner.WithThumbDir(cfg.ThumbDir),
			scanner.WithDefaultConcurrency(cfg.ScanConcurrency),
			scanner.WithExcludePatterns(cfg.ExcludeDirs),
		)
	}
	s := &Server{
		cfg: cfg, hub: NewEventHub(), jobs: NewJobManager(), baseCtx: baseCtx, baseCancel: baseCancel,
		scanner: sc,
		exact:   dedup.NewExactEngine(store, cfg.ScanConcurrency), folders: dedup.NewFolderEngine(store),
		media:    dedup.NewPerceptualEngine(store, &scanner.OSCmdRunner{}, cfg.ScanConcurrency),
		scrubber: scrubber, inspector: health.NewInspector(store, &scanner.OSCmdRunner{}, cfg.ScanConcurrency),
		remediator: remediate.NewEngine(store, scrubber, cfg.QuarantineDir),
		treemap:    analytics.NewTreemapEngine(store), growth: analytics.NewGrowthEngine(store), tiers: analytics.NewTieringEngine(store), dist: analytics.NewDistributionEngine(store),
		store: store,
		mux:   http.NewServeMux(),
	}
	s.routes()
	return s
}

// Shutdown cancels running background jobs and waits up to timeout for them to stop.
func (s *Server) Shutdown(timeout time.Duration) error {
	s.baseCancel()
	return s.jobs.Shutdown(timeout)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	origin := s.cfg.CORSOrigin
	if origin == "" {
		origin = "*"
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if strings.HasPrefix(r.URL.Path, thumbPrefix) && !validThumb.MatchString(strings.TrimPrefix(r.URL.Path, thumbPrefix)) {
		writeError(w, 400, "invalid thumbnail path")
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.engineRoutes()
	s.remediateRoutes()
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/stats", s.handleStats)
	s.mux.HandleFunc("GET /api/v1/sources", s.handleListSources)
	s.mux.HandleFunc("POST /api/v1/sources", s.handleCreateSource)
	s.mux.HandleFunc("GET /api/v1/events", s.handleEvents)
	s.mux.HandleFunc("POST /mcp", s.handleMCP)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status":  "degraded",
			"service": "taog",
			"version": serviceVersion,
			"db":      "error",
		})
		return
	}
	mode, _ := s.store.JournalMode(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"service": "taog",
		"version": serviceVersion,
		"db":      strings.ToLower(mode),
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.Stats(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load stats")
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.store.ListSources(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list sources")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources})
}

func (s *Server) handleCreateSource(w http.ResponseWriter, r *http.Request) {
	var input db.CreateSourceInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}

	input.Name = strings.TrimSpace(input.Name)
	input.Host = strings.TrimSpace(input.Host)
	input.RootPath = strings.TrimSpace(input.RootPath)
	input.CronSchedule = strings.TrimSpace(input.CronSchedule)

	if input.Name == "" || input.Host == "" || input.RootPath == "" {
		writeError(w, http.StatusBadRequest, "name, host, and root_path are required")
		return
	}

	created, err := s.store.CreateSource(r.Context(), input)
	if err != nil {
		if errors.Is(err, db.ErrDuplicateSource) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to create source")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := s.hub.Subscribe()
	defer s.hub.Unsubscribe(ch)
	fmt.Fprintf(w, "event: ready\ndata: {\"status\":\"connected\",\"service\":\"taog\"}\n\n")
	flusher.Flush()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Event, ev.Data); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
