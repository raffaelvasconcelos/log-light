package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"log-light/internal/model"
	"log-light/internal/storage"
)

// inMemStore is a minimal in-memory Storage for testing.
type inMemStore struct {
	entries []model.LogEntry
}

func (s *inMemStore) Write(entry model.LogEntry) error {
	s.entries = append(s.entries, entry)
	return nil
}

func (s *inMemStore) WriteBatch(entries []model.LogEntry) error {
	s.entries = append(s.entries, entries...)
	return nil
}

func (s *inMemStore) Query(f storage.QueryFilter) ([]model.LogEntry, error) {
	var out []model.LogEntry
	for _, e := range s.entries {
		if f.ServiceName != "" && e.ServiceName != f.ServiceName {
			continue
		}
		if f.Level != "" && !equalFold(e.Level, f.Level) {
			continue
		}
		if !f.StartTime.IsZero() && e.Timestamp.Before(f.StartTime) {
			continue
		}
		if !f.EndTime.IsZero() && e.Timestamp.After(f.EndTime) {
			continue
		}
		if f.Query != "" {
			q := strings.ToLower(f.Query)
			if !strings.Contains(strings.ToLower(e.Message), q) &&
				!strings.Contains(strings.ToLower(e.Raw), q) {
				continue
			}
		}
		out = append(out, e)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 1000
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *inMemStore) Close() error { return nil }

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ca, cb := a[i], b[i]
		if ca >= 'a' && ca <= 'z' {
			ca -= 32
		}
		if cb >= 'a' && cb <= 'z' {
			cb -= 32
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func newTestHandler() (*handler, *inMemStore) {
	store := &inMemStore{}
	return newHandler(store), store
}

// ── Health ────────────────────────────────────────────────────────────────────

func TestHealth_OK(t *testing.T) {
	h, _ := newTestHandler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	h.health(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("health: want 200, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" {
		t.Fatalf("health: want status=ok, got %q", body["status"])
	}
	if body["time"] == "" {
		t.Fatal("health: missing time field")
	}
}

// ── Ingest ────────────────────────────────────────────────────────────────────

func TestIngest_SingleObject(t *testing.T) {
	h, store := newTestHandler()
	payload := `{"service_name":"nginx","level":"INFO","message":"GET /health 200"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/logs", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	h.ingestLogs(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("ingest single: want 202, got %d — body: %s", rec.Code, rec.Body)
	}
	if len(store.entries) != 1 {
		t.Fatalf("ingest single: want 1 entry, got %d", len(store.entries))
	}
	if store.entries[0].Message != "GET /health 200" {
		t.Fatalf("ingest single: unexpected message %q", store.entries[0].Message)
	}
}

func TestIngest_Array(t *testing.T) {
	h, store := newTestHandler()
	payload := `[
		{"service_name":"api","level":"WARN","message":"slow query"},
		{"service_name":"api","level":"ERROR","message":"db timeout"}
	]`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/logs", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	h.ingestLogs(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("ingest batch: want 202, got %d", rec.Code)
	}
	if len(store.entries) != 2 {
		t.Fatalf("ingest batch: want 2 entries, got %d", len(store.entries))
	}
}

func TestIngest_DefaultsApplied(t *testing.T) {
	h, store := newTestHandler()
	payload := `{"message":"bare message"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/logs", bytes.NewBufferString(payload))
	h.ingestLogs(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("ingest defaults: want 202, got %d", rec.Code)
	}
	e := store.entries[0]
	if e.ServiceName != "unknown" {
		t.Fatalf("ingest defaults: service_name want 'unknown', got %q", e.ServiceName)
	}
	if e.Level != model.LevelInfo {
		t.Fatalf("ingest defaults: level want %q, got %q", model.LevelInfo, e.Level)
	}
	if e.Timestamp.IsZero() {
		t.Fatal("ingest defaults: timestamp should be set")
	}
}

func TestIngest_InvalidJSON(t *testing.T) {
	h, _ := newTestHandler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/logs", bytes.NewBufferString("{bad json"))
	h.ingestLogs(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ingest bad json: want 400, got %d", rec.Code)
	}
}

func TestIngest_MethodNotAllowed(t *testing.T) {
	h, _ := newTestHandler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/logs", nil)
	h.ingestLogs(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("ingest GET: want 405, got %d", rec.Code)
	}
}

// ── Query ─────────────────────────────────────────────────────────────────────

func seedStore(t *testing.T, h *handler) {
	t.Helper()
	payload := `[
		{"service_name":"web","level":"INFO","message":"req 1","timestamp":"2024-01-15T10:00:00Z"},
		{"service_name":"web","level":"WARN","message":"req 2","timestamp":"2024-01-15T11:00:00Z"},
		{"service_name":"worker","level":"ERROR","message":"crash","timestamp":"2024-01-15T12:00:00Z"}
	]`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/logs", bytes.NewBufferString(payload))
	h.ingestLogs(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("seed: want 202, got %d", rec.Code)
	}
}

func queryResp(t *testing.T, h *handler, url string) ([]model.LogEntry, int) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	h.queryLogs(rec, req)
	var body struct {
		Entries []model.LogEntry `json:"entries"`
		Count   int              `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("query decode: %v — raw: %s", err, rec.Body)
	}
	return body.Entries, rec.Code
}

func TestQuery_All(t *testing.T) {
	h, _ := newTestHandler()
	seedStore(t, h)
	entries, code := queryResp(t, h, "/api/v1/query")
	if code != http.StatusOK {
		t.Fatalf("query all: want 200, got %d", code)
	}
	if len(entries) != 3 {
		t.Fatalf("query all: want 3, got %d", len(entries))
	}
}

func TestQuery_FilterByService(t *testing.T) {
	h, _ := newTestHandler()
	seedStore(t, h)
	entries, _ := queryResp(t, h, "/api/v1/query?service=web")
	if len(entries) != 2 {
		t.Fatalf("query service=web: want 2, got %d", len(entries))
	}
	for _, e := range entries {
		if e.ServiceName != "web" {
			t.Fatalf("query service: unexpected service %q", e.ServiceName)
		}
	}
}

func TestQuery_FilterByLevel(t *testing.T) {
	h, _ := newTestHandler()
	seedStore(t, h)
	entries, _ := queryResp(t, h, "/api/v1/query?level=error")
	if len(entries) != 1 {
		t.Fatalf("query level=error: want 1, got %d", len(entries))
	}
}

func TestQuery_FilterByTimeRange(t *testing.T) {
	h, _ := newTestHandler()
	seedStore(t, h)
	entries, _ := queryResp(t, h, "/api/v1/query?start=2024-01-15T10:30:00Z&end=2024-01-15T11:30:00Z")
	if len(entries) != 1 {
		t.Fatalf("query time range: want 1, got %d", len(entries))
	}
	if entries[0].Message != "req 2" {
		t.Fatalf("query time range: unexpected message %q", entries[0].Message)
	}
}

func TestQuery_Limit(t *testing.T) {
	h, _ := newTestHandler()
	seedStore(t, h)
	entries, _ := queryResp(t, h, "/api/v1/query?limit=2")
	if len(entries) != 2 {
		t.Fatalf("query limit=2: want 2, got %d", len(entries))
	}
}

func TestQuery_MethodNotAllowed(t *testing.T) {
	h, _ := newTestHandler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", nil)
	h.queryLogs(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("query POST: want 405, got %d", rec.Code)
	}
}

func TestQuery_EmptyResult(t *testing.T) {
	h, _ := newTestHandler()
	entries, code := queryResp(t, h, "/api/v1/query")
	if code != http.StatusOK {
		t.Fatalf("query empty: want 200, got %d", code)
	}
	if entries == nil && len(entries) != 0 {
		t.Fatal("query empty: expected empty slice")
	}
}

func TestQuery_TextSearch(t *testing.T) {
	h, _ := newTestHandler()
	seedStore(t, h) // "req 1" INFO, "req 2" WARN, "crash" ERROR

	entries, code := queryResp(t, h, "/api/v1/query?q=req")
	if code != http.StatusOK {
		t.Fatalf("text search: want 200, got %d", code)
	}
	if len(entries) != 2 {
		t.Fatalf("text search q=req: want 2, got %d", len(entries))
	}

	entries, _ = queryResp(t, h, "/api/v1/query?q=CRASH")
	if len(entries) != 1 {
		t.Fatalf("text search q=CRASH (case-insensitive): want 1, got %d", len(entries))
	}

	entries, _ = queryResp(t, h, "/api/v1/query?q=nada_aqui")
	if len(entries) != 0 {
		t.Fatalf("text search q=nada_aqui: want 0, got %d", len(entries))
	}
}

// Verify timestamp preservation when explicitly provided.
func TestIngest_TimestampPreserved(t *testing.T) {
	h, store := newTestHandler()
	ts := "2024-06-01T09:00:00Z"
	payload := `{"service_name":"svc","level":"INFO","message":"ts test","timestamp":"` + ts + `"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/logs", bytes.NewBufferString(payload))
	h.ingestLogs(rec, req)

	want, _ := time.Parse(time.RFC3339, ts)
	if !store.entries[0].Timestamp.Equal(want) {
		t.Fatalf("timestamp: want %v, got %v", want, store.entries[0].Timestamp)
	}
}
