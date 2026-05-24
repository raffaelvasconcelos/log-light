package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"log-light/internal/model"
	"log-light/internal/storage"
)

const maxBodyBytes = 10 << 20 // 10 MB

type handler struct {
	store storage.Storage
}

func newHandler(store storage.Storage) *handler {
	return &handler{store: store}
}

// health godoc
// GET /api/v1/health
func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
		"time":   time.Now().UTC().Format(time.RFC3339),
	})
}

// ingestLogs godoc
// POST /api/v1/logs
//
// Body: single LogEntry object OR array of LogEntry objects.
//
//	{
//	  "timestamp":    "2024-01-15T10:30:00Z",  // optional, defaults to now
//	  "service_name": "nginx",
//	  "level":        "INFO",
//	  "message":      "GET /health 200",
//	  "labels":       {"env": "local"}           // optional
//	}
func (h *handler) ingestLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	entries, err := decodeEntries(body)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	now := time.Now()
	for i := range entries {
		if entries[i].Timestamp.IsZero() {
			entries[i].Timestamp = now
		}
		if entries[i].ServiceName == "" {
			entries[i].ServiceName = "unknown"
		}
		if entries[i].Level == "" {
			entries[i].Level = model.LevelInfo
		}
	}

	if err := h.store.WriteBatch(entries); err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":   "accepted",
		"ingested": len(entries),
	})
}

// queryLogs godoc
// GET /api/v1/query
//
// Query params:
//
//	service  string   filter by service_name (exact match)
//	level    string   filter by level (case-insensitive)
//	start    RFC3339  filter entries after this timestamp
//	end      RFC3339  filter entries before this timestamp
//	limit    int      max results (default 1000)
func (h *handler) queryLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	q := r.URL.Query()
	filter := storage.QueryFilter{
		ServiceName: q.Get("service"),
		Level:       q.Get("level"),
		Query:       q.Get("q"),
	}

	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			filter.Limit = n
		}
	}
	if v := q.Get("start"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.StartTime = t
		}
	}
	if v := q.Get("end"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.EndTime = t
		}
	}

	entries, err := h.store.Query(filter)
	if err != nil {
		http.Error(w, "query failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"count":   len(entries),
	})
}

// decodeEntries accepts both a single object and an array.
func decodeEntries(body []byte) ([]model.LogEntry, error) {
	var arr []model.LogEntry
	if err := json.Unmarshal(body, &arr); err == nil {
		return arr, nil
	}
	var single model.LogEntry
	if err := json.Unmarshal(body, &single); err != nil {
		return nil, err
	}
	return []model.LogEntry{single}, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}
