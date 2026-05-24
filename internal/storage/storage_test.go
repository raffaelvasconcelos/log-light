package storage

import (
	"testing"
	"time"

	"log-light/internal/model"
)

func mkEntry(msg, raw string) model.LogEntry {
	return model.LogEntry{
		Timestamp:   time.Now(),
		ServiceName: "svc",
		Level:       "INFO",
		Message:     msg,
		Raw:         raw,
	}
}

func TestMatchesFilter_QuerySubstringInMessage(t *testing.T) {
	e := mkEntry("GET /health 200 OK", "")
	if !matchesFilter(e, QueryFilter{Query: "health"}) {
		t.Fatal("expect match for 'health' in message")
	}
}

func TestMatchesFilter_QueryCaseInsensitive(t *testing.T) {
	e := mkEntry("GET /health 200 OK", "")
	if !matchesFilter(e, QueryFilter{Query: "HEALTH"}) {
		t.Fatal("expect case-insensitive match for 'HEALTH'")
	}
}

func TestMatchesFilter_QuerySubstringInRaw(t *testing.T) {
	e := mkEntry("parsed", "raw line with extra data")
	if !matchesFilter(e, QueryFilter{Query: "extra"}) {
		t.Fatal("expect match for 'extra' in raw field")
	}
}

func TestMatchesFilter_QueryNoMatch(t *testing.T) {
	e := mkEntry("GET /health 200", "")
	if matchesFilter(e, QueryFilter{Query: "timeout"}) {
		t.Fatal("expect no match for 'timeout'")
	}
}

func TestMatchesFilter_EmptyQueryMatchesAll(t *testing.T) {
	e := mkEntry("anything", "")
	if !matchesFilter(e, QueryFilter{}) {
		t.Fatal("expect empty query to match")
	}
}
