package tailer

import (
	"log"

	"log-light/internal/config"
	"log-light/internal/storage"
)

// Manager owns all active Tailers and provides a unified Start/Stop lifecycle.
type Manager struct {
	tailers []Tailer
}

func NewManager(store storage.Storage, cfgs []config.TailerConfig) *Manager {
	m := &Manager{}
	for _, cfg := range cfgs {
		m.tailers = append(m.tailers, NewFileTailer(cfg, store))
	}
	return m
}

func (m *Manager) Start() error {
	for _, t := range m.tailers {
		if err := t.Start(); err != nil {
			return err
		}
	}
	log.Printf("tailer manager: %d tailer(s) started", len(m.tailers))
	return nil
}

func (m *Manager) Stop() {
	for _, t := range m.tailers {
		t.Stop()
	}
	log.Println("tailer manager: all tailers stopped")
}
