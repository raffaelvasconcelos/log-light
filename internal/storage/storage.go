package storage

import (
	"time"

	"log-light/internal/model"
)

// Storage is the write/query contract for all storage backends.
type Storage interface {
	Write(entry model.LogEntry) error
	WriteBatch(entries []model.LogEntry) error
	Query(filter QueryFilter) ([]model.LogEntry, error)
	Close() error
}

type QueryFilter struct {
	ServiceName string
	Level       string
	StartTime   time.Time
	EndTime     time.Time
	Limit       int
	Query       string // substring case-insensitive em Message e Raw
}
