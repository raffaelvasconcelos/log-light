package tailer

import (
	"bufio"
	"log"
	"os"
	"strings"
	"time"

	"log-light/internal/config"
	"log-light/internal/model"
	"log-light/internal/storage"
)

// FileTailer monitors a log file for new lines using polling.
// It handles log rotation by resetting the offset when the file shrinks.
type FileTailer struct {
	cfg    config.TailerConfig
	store  storage.Storage
	parser LineParser
	done   chan struct{}
}

func NewFileTailer(cfg config.TailerConfig, store storage.Storage) *FileTailer {
	return &FileTailer{
		cfg:    cfg,
		store:  store,
		parser: &DefaultLineParser{},
		done:   make(chan struct{}),
	}
}

func (ft *FileTailer) Start() error {
	go ft.run()
	return nil
}

func (ft *FileTailer) Stop() error {
	close(ft.done)
	return nil
}

func (ft *FileTailer) run() {
	var offset int64

	for {
		newOffset, err := ft.readNewLines(offset)
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("file_tailer [%s]: %v", ft.cfg.Path, err)
			}
		} else {
			offset = newOffset
		}

		select {
		case <-time.After(500 * time.Millisecond):
		case <-ft.done:
			return
		}
	}
}

func (ft *FileTailer) readNewLines(offset int64) (int64, error) {
	f, err := os.Open(ft.cfg.Path)
	if err != nil {
		return offset, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return offset, err
	}

	// Detect log rotation: file was truncated or replaced.
	if info.Size() < offset {
		log.Printf("file_tailer [%s]: rotation detected, resetting offset", ft.cfg.Path)
		offset = 0
	}

	if _, err := f.Seek(offset, 0); err != nil {
		return offset, err
	}

	reader := bufio.NewReaderSize(f, 65536)
	newOffset := offset

	for {
		lineBytes, err := reader.ReadBytes('\n')

		// Only advance offset on complete lines (ending with \n).
		if len(lineBytes) > 0 && lineBytes[len(lineBytes)-1] == '\n' {
			newOffset += int64(len(lineBytes))
			line := strings.TrimRight(string(lineBytes), "\r\n")
			if line != "" {
				ft.processLine(line)
			}
		}

		if err != nil {
			// io.EOF after a partial line: we'll re-read this line next poll.
			break
		}
	}

	return newOffset, nil
}

func (ft *FileTailer) processLine(line string) {
	parsed, err := ft.parser.Parse(line, ft.cfg)
	var entry model.LogEntry
	if err != nil {
		entry = model.LogEntry{
			Timestamp:   time.Now(),
			ServiceName: ft.cfg.ServiceName,
			Level:       model.LevelInfo,
			Message:     line,
			Raw:         line,
			Labels:      ft.cfg.Labels,
		}
	} else {
		entry = model.LogEntry{
			Timestamp:   time.Now(),
			ServiceName: parsed.ServiceName,
			Level:       parsed.Level,
			Message:     parsed.Message,
			Raw:         line,
			Labels:      parsed.Labels,
		}
	}

	if err := ft.store.Write(entry); err != nil {
		log.Printf("file_tailer: store write error: %v", err)
	}
}
