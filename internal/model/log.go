package model

import "time"

const (
	LevelDebug = "DEBUG"
	LevelInfo  = "INFO"
	LevelWarn  = "WARN"
	LevelError = "ERROR"
	LevelFatal = "FATAL"
)

type LogEntry struct {
	Timestamp   time.Time         `json:"timestamp"`
	ServiceName string            `json:"service_name"`
	Level       string            `json:"level"`
	Message     string            `json:"message"`
	Labels      map[string]string `json:"labels,omitempty"`
	Raw         string            `json:"raw,omitempty"`
}
