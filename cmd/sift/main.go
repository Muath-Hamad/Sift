// Command sift is the Sift server: it reads configuration from the
// environment, applies migrations, and serves the web UI and API.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/android"
	"github.com/Muath-Hamad/sift/internal/parse/ios"
	"github.com/Muath-Hamad/sift/internal/store"
	"github.com/Muath-Hamad/sift/internal/web"
)

// version is stamped at build time: -ldflags "-X main.version=…".
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	reclaim := flag.Bool("reclaim", false, "reclaim the free space in the database and exit; stop the service first")
	flag.Parse()

	if *showVersion {
		fmt.Println("sift", version)
		return
	}

	cfg, err := config.FromEnv()
	if err != nil {
		// One sentence, then exit. Config errors already name the variable.
		fmt.Fprintln(os.Stderr, "sift:", err)
		os.Exit(1)
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *reclaim {
		if err := reclaimNow(ctx, cfg); err != nil {
			fmt.Fprintln(os.Stderr, "sift:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(ctx, cfg, nil); err != nil {
		fmt.Fprintln(os.Stderr, "sift:", err)
		os.Exit(1)
	}
}

// run is the startup sequence from docs/03-system-architecture.md §3:
// config → dirs → store → migrate → workers → server, then a graceful
// stop when ctx ends that drains the server and the workers. ready, when
// given, is told the address the server is listening on — a test binds
// port 0 and needs to know what it got.
func run(ctx context.Context, cfg config.Config, ready func(addr string)) error {
	slog.Info("starting", "version", version, "config", cfg.String())
	// an import command that does not parse stops here, not at the first
	// import (11.14)
	if cfg.MinioCommand != "" {
		if _, err := ingest.Words(cfg.MinioCommand, func(string) string { return "" }); err != nil {
			return fmt.Errorf("SIFT_MINIO_COMMAND does not read as a command: %v. Write it on one line, and close every quote", err)
		}
	}

	dataDir, err := files.New(cfg.DataDir)
	if err != nil {
		return err
	}
	// A restored data directory owned by another user must stop here with
	// the fix in one sentence, not as SQLite's readonly error later (8.6).
	if err := dataDir.CheckWritable(); err != nil {
		return err
	}
	// Housekeeping (7.3): DATA_DIR/tmp is upload staging and nothing in it
	// outlives the process that wrote it (§4), so startup empties it. It
	// belongs here rather than in files.New or ingest.Start because only
	// the startup sequence knows no other upload is in flight.
	if n, err := dataDir.ClearTmp(); err != nil {
		slog.Warn("could not clear the upload staging directory", "dir", dataDir.TmpDir(), "err", err)
	} else if n > 0 {
		slog.Info("cleared upload staging left by a previous run", "dir", dataDir.TmpDir(), "entries", n)
	}

	db, err := store.Open(dataDir.DBPath())
	if err != nil {
		return err
	}
	defer db.Close()

	applied, err := db.Migrate(ctx)
	if err != nil {
		return fmt.Errorf("database migration failed: %v", err)
	}
	ver, _ := db.Version(ctx)
	slog.Info("database ready", "path", db.Path, "schema", ver, "migrations_applied", applied)

	// the §8.2 built-in rules; whichever are missing are written (5.3, 5.3i)
	if n, err := db.SeedRules(ctx, analyze.Builtins()); err != nil {
		return fmt.Errorf("could not seed the built-in rules: %v", err)
	} else if n > 0 {
		slog.Info("seeded built-in rules", "count", n)
	}

	// platforms: Android and iOS share one registry; their sniffs are
	// disjoint, so the order is only the order they are tried in
	reg := parse.NewRegistry()
	if err := android.Register(reg, android.Options{AppPrefix: cfg.AppPackagePrefix}); err != nil {
		return err
	}
	if err := ios.Register(reg, ios.Options{AppPrefix: cfg.IOSAppPrefix}); err != nil {
		return err
	}

	pipe := ingest.New(db, dataDir, reg, cfg.ParseWorkers, int64(cfg.MaxUploadMB)<<20, ingest.DefaultLimits)
	pipe.Analyzer = &analyze.Analyzer{DB: db, Files: dataDir, Registry: reg}
	if err := pipe.Start(ctx); err != nil {
		return err
	}

	// the admin's import from MinIO (11.14): the configured command, run
	// under the server's context so a shutdown stops it
	imp := &ingest.Importer{Command: cfg.MinioCommand, Timeout: cfg.MinioTimeout, TmpDir: dataDir.TmpDir(), Receive: pipe.Receive, Base: ctx}
	srv, err := web.New(web.Deps{Config: cfg, DB: db, Files: dataDir, Pipeline: pipe, Importer: imp, Version: version})
	if err != nil {
		return fmt.Errorf("http setup failed: %v", err)
	}
	httpServer := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ln, err := net.Listen("tcp", cfg.Addr())
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %v", cfg.Addr(), err)
	}
	slog.Info("listening", "addr", ln.Addr().String(), "workers", cfg.ParseWorkers)
	if ready != nil {
		ready(ln.Addr().String())
	}

	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.Serve(ln) }()

	// deletes never shrink the file; once it is worth it the space is
	// reclaimed now, with the listener up, so /healthz and every read
	// answer while the VACUUM runs and a health check never mistakes it
	// for a start that failed (tasks 8.12 c11, 9.9). A shutdown interrupts
	// it — VACUUM is atomic, and the next start tries again — and the
	// database is closed only after it has let go.
	reclaimCtx, stopReclaim := context.WithCancel(ctx)
	reclaimed := make(chan struct{})
	go func() {
		defer close(reclaimed)
		reclaimSpace(reclaimCtx, db)
	}()
	defer func() {
		stopReclaim()
		<-reclaimed
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("the server stopped: %v", err)
		}
	case <-ctx.Done():
		slog.Info("shutting down", "reason", "signal")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			slog.Warn("http shutdown", "err", err)
		}
		pipe.Stop(shutdownCtx)
	}
	return nil
}

// reclaimSpace is the startup reclaim: a variable so the boot test can
// hold it open and prove the service answers meanwhile.
var reclaimSpace = func(ctx context.Context, db *store.DB) {
	_, err := db.ReclaimSpace(ctx)
	switch {
	case err == nil:
	case errors.Is(err, store.ErrTooLargeToReclaim):
		slog.Warn(err.Error()+"; stop the service and run `sift -reclaim` when a pause suits (README, Reclaim space)", "path", db.Path)
	case ctx.Err() != nil:
		slog.Info("the reclaim was interrupted by the shutdown; it runs again at the next start")
	default:
		slog.Warn("could not reclaim free space in the database", "err", err)
	}
}

// reclaimNow is `sift -reclaim`: the VACUUM on request, whatever the
// free-page count, for the database ReclaimSpace left to the operator.
// The service must be stopped: its writes would wait on the lock and then
// fail, and so might this.
func reclaimNow(ctx context.Context, cfg config.Config) error {
	dataDir, err := files.New(cfg.DataDir)
	if err != nil {
		return err
	}
	if err := dataDir.CheckWritable(); err != nil {
		return err
	}
	db, err := store.Open(dataDir.DBPath())
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Reclaim(ctx); err != nil {
		return fmt.Errorf("could not reclaim free space in %s: %v", db.Path, err)
	}
	return nil
}
