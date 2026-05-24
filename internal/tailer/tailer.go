package tailer

import "log-light/internal/config"

// Tailer monitors a log source and forwards new entries to storage.
type Tailer interface {
	Start() error
	Stop() error
}

// LineParser converts a raw text line into a structured LogEntry.
// Implement this interface to support new log formats.
type LineParser interface {
	Parse(line string, cfg config.TailerConfig) (ParsedLine, error)
}

type ParsedLine struct {
	ServiceName string
	Level       string
	Message     string
	Labels      map[string]string
}
