package api

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"time"

	"log-light/internal/config"
	"log-light/internal/storage"
)

// Server wraps the HTTP server with graceful shutdown support.
type Server struct {
	http *http.Server
}

func NewServer(cfg config.ServerConfig, store storage.Storage) *Server {
	h := newHandler(store)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", h.health)
	mux.HandleFunc("/api/v1/logs", h.ingestLogs)
	mux.HandleFunc("/api/v1/query", h.queryLogs)

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic("web embed: " + err.Error())
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))

	addr := fmt.Sprintf("%s:%d", cfg.Address, cfg.Port)
	log.Printf("server: listening on %s", addr)

	return &Server{
		http: &http.Server{
			Addr:         addr,
			Handler:      mux,
			ReadTimeout:  15 * time.Second,
			WriteTimeout: 30 * time.Second,
			IdleTimeout:  60 * time.Second,
		},
	}
}

// Start begins accepting connections. Blocks until the server is stopped.
// Returns http.ErrServerClosed on normal shutdown.
func (s *Server) Start() error {
	return s.http.ListenAndServe()
}

// Shutdown performs a graceful shutdown, waiting up to ctx's deadline for
// in-flight requests to complete.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.http.Shutdown(ctx)
}
