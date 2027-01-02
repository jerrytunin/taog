package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jerrytunin/taog/internal/db"
	"github.com/jerrytunin/taog/internal/remediate"
)

func decodeRequest(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil || d.Decode(new(any)) != io.EOF {
		writeError(w, 400, "expected a single valid JSON object")
		return false
	}
	return true
}

func positiveID(w http.ResponseWriter, r *http.Request, key string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(key), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, 400, key+" must be a positive integer")
		return 0, false
	}
	return id, true
}

func remediationResponse(w http.ResponseWriter, status int, value any, err error) {
	if err == nil {
		writeJSON(w, status, value)
		return
	}
	switch {
	case errors.Is(err, db.ErrInvalidRemediationText):
		writeError(w, 400, err.Error())
	case errors.Is(err, remediate.ErrInvalidRequest):
		writeError(w, 400, "invalid remediation mode or targets")
	case errors.Is(err, remediate.ErrMissingKeepFile):
		writeError(w, 409, "keep file is missing or invalid")
	case errors.Is(err, db.ErrDuplicateTag), errors.Is(err, db.ErrDuplicateProtectedPath):
		writeError(w, 409, err.Error())
	case errors.Is(err, db.ErrFileNotFound), errors.Is(err, db.ErrTagNotFound), errors.Is(err, db.ErrProtectedPathNotFound), errors.Is(err, db.ErrBitRotEventNotFound):
		writeError(w, 404, "requested resource not found")
	default:
		slog.Error("remediation operation failed", "err", err)
		writeError(w, 500, "operation failed")
	}
}

func (s *Server) remediateRoutes() {
	s.mux.HandleFunc("GET /api/v1/protected-paths", func(w http.ResponseWriter, r *http.Request) {
		rows, err := s.store.ListProtectedPaths(r.Context())
		remediationResponse(w, 200, object{"protected_paths": rows}, err)
	})
	s.mux.HandleFunc("POST /api/v1/protected-paths", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			PathPrefix string `json:"path_prefix"`
			Reason     string
		}
		if !decodeRequest(w, r, &in) {
			return
		}
		row, err := s.store.CreateProtectedPath(r.Context(), in.PathPrefix, in.Reason)
		remediationResponse(w, 201, row, err)
	})
	s.mux.HandleFunc("DELETE /api/v1/protected-paths/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := positiveID(w, r, "id")
		if !ok {
			return
		}
		err := s.store.DeleteProtectedPath(r.Context(), id)
		remediationResponse(w, 200, object{"deleted": true, "id": id}, err)
	})
	s.mux.HandleFunc("GET /api/v1/tags", func(w http.ResponseWriter, r *http.Request) {
		rows, err := s.store.ListTags(r.Context())
		remediationResponse(w, 200, object{"tags": rows}, err)
	})
	s.mux.HandleFunc("POST /api/v1/tags", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name  string
			Color string
		}
		if !decodeRequest(w, r, &in) {
			return
		}
		row, err := s.store.CreateTag(r.Context(), in.Name, in.Color)
		remediationResponse(w, 201, row, err)
	})
	s.mux.HandleFunc("DELETE /api/v1/tags/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := positiveID(w, r, "id")
		if !ok {
			return
		}
		err := s.store.DeleteTag(r.Context(), id)
		remediationResponse(w, 200, object{"deleted": true, "id": id}, err)
	})
	s.mux.HandleFunc("GET /api/v1/files/{id}/tags", func(w http.ResponseWriter, r *http.Request) {
		id, ok := positiveID(w, r, "id")
		if !ok {
			return
		}
		rows, err := s.store.ListFileTags(r.Context(), id)
		remediationResponse(w, 200, object{"file_id": id, "tags": rows}, err)
	})
	s.mux.HandleFunc("POST /api/v1/files/{id}/tags", func(w http.ResponseWriter, r *http.Request) {
		id, ok := positiveID(w, r, "id")
		if !ok {
			return
		}
		var in struct {
			TagID int64 `json:"tag_id"`
		}
		if !decodeRequest(w, r, &in) {
			return
		}
		if in.TagID <= 0 {
			writeError(w, 400, "tag_id must be positive")
			return
		}
		err := s.store.AttachFileTag(r.Context(), id, in.TagID)
		remediationResponse(w, 200, object{"attached": true, "file_id": id, "tag_id": in.TagID}, err)
	})
	s.mux.HandleFunc("DELETE /api/v1/files/{id}/tags/{tagId}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := positiveID(w, r, "id")
		if !ok {
			return
		}
		tag, ok := positiveID(w, r, "tagId")
		if !ok {
			return
		}
		err := s.store.DetachFileTag(r.Context(), id, tag)
		remediationResponse(w, 200, object{"detached": true, "file_id": id, "tag_id": tag}, err)
	})
	s.mux.HandleFunc("POST /api/v1/remediate", func(w http.ResponseWriter, r *http.Request) {
		var req remediate.ExecuteRequest
		if !decodeRequest(w, r, &req) {
			return
		}
		report, err := s.remediator.Execute(r.Context(), req)
		if err == nil {
			if req.DryRun {
				s.hub.Publish("remediation_dry_run", report)
			} else {
				s.alert(r.Context(), "remediation_complete", report)
			}
		}
		remediationResponse(w, 200, report, err)
	})
}
