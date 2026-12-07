package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/catalog"
	"github.com/w4llisz/crypto-recommendation-engine/internal/events"
	"github.com/w4llisz/crypto-recommendation-engine/internal/httpapi"
	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	items := ranking.DemoCatalog()
	engine := ranking.NewService(catalog.NewMemory(items))
	var recorder httpapi.EventRecorder
	if os.Getenv("SYNTHETIC_EVENTS") == "1" {
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		store, err := events.NewMemory(ids, 10000)
		if err != nil {
			return err
		}
		recorder = store
	}
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	srv := &http.Server{
		Addr: addr, Handler: httpapi.NewWithEvents(engine, recorder),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { slog.Info("listening", "addr", addr); done <- srv.ListenAndServe() }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			_ = srv.Close()
			return err
		}
		err := <-done
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
