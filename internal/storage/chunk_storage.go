package storage

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"log-light/internal/config"
	"log-light/internal/model"
)

var sanitizeRe = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

func sanitize(s string) string {
	return sanitizeRe.ReplaceAllString(s, "_")
}

// stream holds in-memory buffered entries for a single service+level pair.
type stream struct {
	mu        sync.Mutex
	entries   []model.LogEntry
	lastFlush time.Time
}

// ChunkStorage groups logs by stream (service+level) and flushes them as
// gzip-compressed JSON chunks on disk — inspired by Grafana Loki's design.
type ChunkStorage struct {
	cfg     config.StorageConfig
	streams sync.Map // map[string]*stream
	done    chan struct{}
	wg      sync.WaitGroup
}

func NewChunkStorage(cfg config.StorageConfig) (*ChunkStorage, error) {
	if err := os.MkdirAll(cfg.Path, 0755); err != nil {
		return nil, fmt.Errorf("create storage dir: %w", err)
	}

	cs := &ChunkStorage{
		cfg:  cfg,
		done: make(chan struct{}),
	}

	cs.wg.Add(1)
	go cs.flushLoop()

	return cs, nil
}

func streamKey(serviceName, level string) string {
	return sanitize(serviceName) + "/" + sanitize(strings.ToLower(level))
}

func (cs *ChunkStorage) Write(entry model.LogEntry) error {
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now()
	}
	if entry.ServiceName == "" {
		entry.ServiceName = "unknown"
	}
	if entry.Level == "" {
		entry.Level = model.LevelInfo
	}

	key := streamKey(entry.ServiceName, entry.Level)
	v, _ := cs.streams.LoadOrStore(key, &stream{lastFlush: time.Now()})
	st := v.(*stream)

	st.mu.Lock()
	st.entries = append(st.entries, entry)
	shouldFlush := len(st.entries) >= cs.cfg.ChunkMaxEntries
	st.mu.Unlock()

	if shouldFlush {
		cs.flushStream(key, st)
	}

	return nil
}

func (cs *ChunkStorage) WriteBatch(entries []model.LogEntry) error {
	for i := range entries {
		if err := cs.Write(entries[i]); err != nil {
			return err
		}
	}
	return nil
}

func (cs *ChunkStorage) flushLoop() {
	defer cs.wg.Done()

	interval := time.Duration(cs.cfg.FlushIntervalSec) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			cs.flushAll()
		case <-cs.done:
			cs.flushAll()
			return
		}
	}
}

func (cs *ChunkStorage) flushAll() {
	cs.streams.Range(func(k, v any) bool {
		cs.flushStream(k.(string), v.(*stream))
		return true
	})
}

func (cs *ChunkStorage) flushStream(key string, st *stream) {
	st.mu.Lock()
	if len(st.entries) == 0 {
		st.mu.Unlock()
		return
	}
	entries := st.entries
	st.entries = nil
	st.lastFlush = time.Now()
	st.mu.Unlock()

	if err := cs.writeChunk(key, entries); err != nil {
		log.Printf("chunk_storage: flush error [%s]: %v", key, err)
	}
}

func (cs *ChunkStorage) writeChunk(key string, entries []model.LogEntry) error {
	dir := filepath.Join(cs.cfg.Path, key)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create chunk dir: %w", err)
	}

	filename := filepath.Join(dir, fmt.Sprintf("%d.log.gz", time.Now().UnixNano()))
	f, err := os.Create(filename)
	if err != nil {
		return fmt.Errorf("create chunk file: %w", err)
	}
	defer f.Close()

	gz := gzip.NewWriter(f)
	enc := json.NewEncoder(gz)

	for i := range entries {
		if err := enc.Encode(entries[i]); err != nil {
			gz.Close()
			return fmt.Errorf("encode entry: %w", err)
		}
	}

	return gz.Close()
}

func (cs *ChunkStorage) Query(filter QueryFilter) ([]model.LogEntry, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 1000
	}

	searchRoot := cs.buildSearchPath(filter)

	if _, err := os.Stat(searchRoot); os.IsNotExist(err) {
		return cs.queryMemory(filter, limit, nil), nil
	}

	chunks, err := cs.listChunks(searchRoot)
	if err != nil {
		return nil, err
	}

	var results []model.LogEntry

	for _, path := range chunks {
		if len(results) >= limit {
			break
		}
		if !cs.chunkCouldMatch(path, filter) {
			continue
		}
		entries, err := cs.readChunk(path)
		if err != nil {
			log.Printf("chunk_storage: read error [%s]: %v", path, err)
			continue
		}
		for _, e := range entries {
			if matchesFilter(e, filter) {
				results = append(results, e)
				if len(results) >= limit {
					break
				}
			}
		}
	}

	return cs.queryMemory(filter, limit, results), nil
}

func (cs *ChunkStorage) buildSearchPath(filter QueryFilter) string {
	root := cs.cfg.Path
	if filter.ServiceName != "" {
		root = filepath.Join(root, sanitize(filter.ServiceName))
		if filter.Level != "" {
			root = filepath.Join(root, sanitize(strings.ToLower(filter.Level)))
		}
	}
	return root
}

func (cs *ChunkStorage) listChunks(root string) ([]string, error) {
	var files []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() && strings.HasSuffix(path, ".log.gz") {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

// chunkCouldMatch uses the nanosecond timestamp in the filename to skip chunks
// that definitely fall outside the requested time range.
func (cs *ChunkStorage) chunkCouldMatch(path string, filter QueryFilter) bool {
	if filter.StartTime.IsZero() && filter.EndTime.IsZero() {
		return true
	}
	base := strings.TrimSuffix(filepath.Base(path), ".log.gz")
	nano, err := strconv.ParseInt(base, 10, 64)
	if err != nil {
		return true
	}
	chunkTime := time.Unix(0, nano)
	if !filter.EndTime.IsZero() && chunkTime.After(filter.EndTime) {
		return false
	}
	// Chunks older than 1h before start are skipped; entries inside may still
	// span up to FlushInterval seconds before the chunk was written.
	if !filter.StartTime.IsZero() && chunkTime.Before(filter.StartTime.Add(-time.Hour)) {
		return false
	}
	return true
}

func (cs *ChunkStorage) readChunk(path string) ([]model.LogEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	var entries []model.LogEntry
	dec := json.NewDecoder(gz)
	for {
		var e model.LogEntry
		if err := dec.Decode(&e); err != nil {
			if err == io.EOF {
				break
			}
			return entries, err
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func (cs *ChunkStorage) queryMemory(filter QueryFilter, limit int, existing []model.LogEntry) []model.LogEntry {
	results := existing
	cs.streams.Range(func(k, v any) bool {
		key := k.(string)
		if !streamKeyMatchesFilter(key, filter) {
			return true
		}
		st := v.(*stream)
		st.mu.Lock()
		for _, e := range st.entries {
			if matchesFilter(e, filter) && len(results) < limit {
				results = append(results, e)
			}
		}
		st.mu.Unlock()
		return true
	})
	return results
}

func (cs *ChunkStorage) Close() error {
	close(cs.done)
	cs.wg.Wait()
	return nil
}

func matchesFilter(e model.LogEntry, f QueryFilter) bool {
	if f.ServiceName != "" && e.ServiceName != f.ServiceName {
		return false
	}
	if f.Level != "" && !strings.EqualFold(e.Level, f.Level) {
		return false
	}
	if !f.StartTime.IsZero() && e.Timestamp.Before(f.StartTime) {
		return false
	}
	if !f.EndTime.IsZero() && e.Timestamp.After(f.EndTime) {
		return false
	}
	if f.Query != "" {
		q := strings.ToLower(f.Query)
		if !strings.Contains(strings.ToLower(e.Message), q) &&
			!strings.Contains(strings.ToLower(e.Raw), q) {
			return false
		}
	}
	return true
}

func streamKeyMatchesFilter(key string, f QueryFilter) bool {
	parts := strings.SplitN(key, "/", 2)
	if len(parts) != 2 {
		return true
	}
	if f.ServiceName != "" && sanitize(f.ServiceName) != parts[0] {
		return false
	}
	if f.Level != "" && sanitize(strings.ToLower(f.Level)) != parts[1] {
		return false
	}
	return true
}
