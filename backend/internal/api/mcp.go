package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jerrytunin/taog/internal/analytics"
	"github.com/jerrytunin/taog/internal/db"
	"net/http"
)

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	var req mcpRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"jsonrpc": "2.0",
			"id":      nil,
			"error":   map[string]any{"code": -32700, "message": "parse error"},
		})
		return
	}

	if req.JSONRPC != "2.0" || req.Method == "" {
		writeJSON(w, 200, object{"jsonrpc": "2.0", "id": req.ID, "error": object{"code": -32600, "message": "invalid request"}})
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(202)
		return
	}
	switch req.Method {
	case "tools/call":
		v, err := s.callTool(r.Context(), req.Params)
		if err != nil {
			code := -32603
			msg := "tool execution failed"
			var input badInput
			if errors.As(err, &input) {
				code = -32602
				msg = input.Error()
			}
			writeJSON(w, 200, object{"jsonrpc": "2.0", "id": req.ID, "error": object{"code": code, "message": msg}})
			return
		}
		b, err := json.Marshal(v)
		if err != nil {
			writeError(w, 500, "encoding failed")
			return
		}
		writeJSON(w, 200, object{"jsonrpc": "2.0", "id": req.ID, "result": object{"content": []object{{"type": "text", "text": string(b)}}}})
	case "initialize":
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo":      map[string]any{"name": "taog", "version": serviceVersion},
				"capabilities":    map[string]any{"tools": map[string]any{}},
			},
		})
	case "tools/list":
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{"tools": mcpTools()},
		})
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"error":   map[string]any{"code": -32601, "message": "method not found"},
		})
	}
}

func mcpTools() []map[string]any {
	return []map[string]any{
		{"name": "taog_bitrot_status", "description": "List integrity events by status.", "inputSchema": object{"type": "object", "properties": object{"status": object{"type": "string", "enum": []string{"open", "healed"}}}}},
		{"name": "taog_storage_tiers", "description": "Report storage usage by tier.", "inputSchema": object{"type": "object", "properties": object{}}},
		{
			"name":        "taog_search_files",
			"description": "Search indexed filenames, paths, OCR text, subtitles, and archive contents via SQLite FTS5 (weighted bm25 with compact snippets).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":     map[string]any{"type": "string"},
					"scope":     map[string]any{"type": "string", "enum": []string{"all", "name"}},
					"source_id": map[string]any{"type": "integer"},
					"ext":       map[string]any{"type": "string"},
					"limit":     map[string]any{"type": "integer"},
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        "taog_storage_growth",
			"description": "Query 24h, 7d, or 30d directory growth deltas across indexed hosts and NAS shares.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"window": map[string]any{"type": "string", "enum": []string{"24h", "7d", "30d"}}},
			},
		},
		{
			"name":        "taog_reclaimable_summary",
			"description": "Return reclaimable bytes and group count for exact duplicates.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}
}

func (s *Server) callTool(ctx context.Context, params json.RawMessage) (any, error) {
	var call struct {
		Name      string
		Arguments struct {
			Query    string `json:"query"`
			Window   string `json:"window"`
			Status   string `json:"status"`
			Scope    string `json:"scope"`
			Ext      string `json:"ext"`
			SourceID int64  `json:"source_id"`
			Limit    int    `json:"limit"`
		}
	}
	if err := json.Unmarshal(params, &call); err != nil {
		return nil, badInput("invalid tool parameters")
	}
	a := call.Arguments
	switch call.Name {
	case "taog_search_files":
		if a.Query == "" {
			return nil, badInput("query required")
		}
		if a.Scope != "" && a.Scope != "all" && a.Scope != "name" {
			return nil, badInput("invalid scope")
		}
		limit := a.Limit
		if limit <= 0 {
			limit = 25
		}
		if limit > 100 {
			limit = 100
		}
		return s.store.SearchFilesWithOptions(ctx, db.SearchOptions{
			Query:    a.Query,
			Scope:    a.Scope,
			SourceID: a.SourceID,
			Ext:      a.Ext,
			Limit:    limit,
		})
	case "taog_storage_growth":
		if a.Window == "" {
			a.Window = "24h"
		}
		if _, err := analytics.ParseWindow(a.Window); err != nil {
			return nil, badInput("invalid window")
		}
		return s.growth.ComputeGrowthDeltas(ctx, 0, a.Window, 100)
	case "taog_reclaimable_summary":
		groups, _, err := s.exact.ListExactGroups(ctx, 0)
		var total int64
		for _, g := range groups {
			total += g.WastedBytes
		}
		return object{"reclaimable_bytes": total, "exact_groups": len(groups)}, err
	case "taog_bitrot_status":
		if a.Status == "" {
			a.Status = "open"
		}
		if a.Status != "open" && a.Status != "healed" {
			return nil, badInput("invalid status")
		}
		return s.scrubber.ListEvents(ctx, a.Status)
	case "taog_storage_tiers":
		return s.tiers.ComputeTiers(ctx, 0)
	default:
		return nil, badInput("unknown tool")
	}
}
