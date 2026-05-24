package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"log-light/internal/api"
	"log-light/internal/config"
	"log-light/internal/storage"
	"log-light/internal/tailer"
)

func main() {
	cfgPath := flag.String("config", "configs/log-light.yaml", "path to config file")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	store, err := storage.NewChunkStorage(cfg.Storage)
	if err != nil {
		log.Fatalf("storage: %v", err)
	}

	mgr := tailer.NewManager(store, cfg.Tailers)
	if err := mgr.Start(); err != nil {
		log.Fatalf("tailer: %v", err)
	}

	srv := api.NewServer(cfg.Server, store)

	// Run HTTP server in background goroutine.
	go func() {
		if err := srv.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server error: %v", err)
			os.Exit(1)
		}
	}()

	// Block until SIGINT or SIGTERM.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	sig := <-quit
	log.Printf("received signal %s, shutting down...", sig)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	mgr.Stop()

	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("forced shutdown: %v", err)
	}

	if err := store.Close(); err != nil {
		log.Printf("storage close: %v", err)
	}

	log.Println("shutdown complete")
}
