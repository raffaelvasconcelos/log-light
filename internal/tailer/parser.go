package tailer

import (
	"encoding/json"
	"fmt"
	"strings"

	"log-light/internal/config"
	"log-light/internal/model"
)

// DefaultLineParser dispatches to the right parser based on TailerConfig.Format.
type DefaultLineParser struct{}

func (p *DefaultLineParser) Parse(line string, cfg config.TailerConfig) (ParsedLine, error) {
	switch cfg.Format {
	case "json":
		return parseJSONLine(line, cfg)
	default:
		return parsePlainLine(line, cfg)
	}
}

// parseJSONLine handles structured JSON log lines (e.g. Docker json-file driver).
func parseJSONLine(line string, cfg config.TailerConfig) (ParsedLine, error) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return ParsedLine{}, fmt.Errorf("json parse: %w", err)
	}

	out := ParsedLine{
		ServiceName: cfg.ServiceName,
		Level:       model.LevelInfo,
		Labels:      cfg.Labels,
	}

	// Common field names across different JSON logging frameworks
	for _, key := range []string{"message", "msg", "log"} {
		if v, ok := raw[key]; ok {
			out.Message = fmt.Sprint(v)
			break
		}
	}
	for _, key := range []string{"level", "severity", "lvl"} {
		if v, ok := raw[key]; ok {
			out.Level = strings.ToUpper(fmt.Sprint(v))
			break
		}
	}
	if v, ok := raw["service"]; ok {
		out.ServiceName = fmt.Sprint(v)
	}

	if out.Message == "" {
		out.Message = line
	}
	return out, nil
}

// parsePlainLine wraps an unstructured line as an INFO entry.
func parsePlainLine(line string, cfg config.TailerConfig) (ParsedLine, error) {
	level := detectLevel(line)
	return ParsedLine{
		ServiceName: cfg.ServiceName,
		Level:       level,
		Message:     line,
		Labels:      cfg.Labels,
	}, nil
}

// detectLevel makes a best-effort guess at log level from the raw line text.
func detectLevel(line string) string {
	upper := strings.ToUpper(line)
	switch {
	case strings.Contains(upper, "FATAL") || strings.Contains(upper, "CRIT"):
		return model.LevelFatal
	case strings.Contains(upper, "ERROR") || strings.Contains(upper, "ERR "):
		return model.LevelError
	case strings.Contains(upper, "WARN"):
		return model.LevelWarn
	case strings.Contains(upper, "DEBUG"):
		return model.LevelDebug
	default:
		return model.LevelInfo
	}
}
