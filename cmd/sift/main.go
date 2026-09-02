// Command sift is the Sift server: it reads configuration from the
// environment, applies migrations, and serves the web UI and API.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/store"
	"github.com/Muath-Hamad/sift/internal/web"
)

// version is stamped at build time: -ldflags "-X main.version=…".
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("sift", version)
		return
	}

	if err := run(); err != nil {
		// One sentence, then exit. Config errors already name the variable.
		fmt.Fprintln(os.Stderr, "sift:", err)
		os.Exit(1)
	}
}

// run is the startup sequence from docs/03-system-architecture.md §3:
// config → dirs → store → migrate → server, then a graceful stop on
// SIGTERM/SIGINT.
func run() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))
	slog.Info("starting", "version", version, "config", cfg.String())

	for _, dir := range []string{cfg.DataDir, filepath.Join(cfg.DataDir, "files"), filepath.Join(cfg.DataDir, "tmp")} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("SIFT_DATA_DIR %s cannot be created: %v", dir, err)
		}
	}

	db, err := store.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	applied, err := db.Migrate(ctx)
	if err != nil {
		return fmt.Errorf("database migration failed: %v", err)
	}
	ver, _ := db.Version(ctx)
	slog.Info("database ready", "path", db.Path, "schema", ver, "migrations_applied", applied)

	srv, err := web.New(web.Deps{Config: cfg, DB: db, Version: version})
	if err != nil {
		return fmt.Errorf("http setup failed: %v", err)
	}
	httpServer := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.Addr())
		errCh <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("cannot listen on %s: %v", cfg.Addr(), err)
		}
	case <-ctx.Done():
		slog.Info("shutting down", "reason", "signal")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			slog.Warn("http shutdown", "err", err)
		}
	}
	return nil
}
