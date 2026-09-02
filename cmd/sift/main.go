// Command sift is the Sift server: it reads configuration from the
// environment, applies migrations, and serves the web UI and API.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"github.com/Muath-Hamad/sift/internal/config"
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

	cfg, err := config.FromEnv()
	if err != nil {
		// One sentence, then exit. The sentence names the variable.
		fmt.Fprintln(os.Stderr, "sift:", err)
		os.Exit(1)
	}

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))
	slog.Info("starting", "version", version, "config", cfg.String())

	fmt.Fprintln(os.Stderr, "sift: the server is not wired up yet (task 0.4)")
	os.Exit(2)
}
