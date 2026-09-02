// Command sift is the Sift server: it reads configuration from the
// environment, applies migrations, and serves the web UI and API.
package main

import (
	"flag"
	"fmt"
	"os"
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

	fmt.Fprintln(os.Stderr, "sift: the server is not wired up yet (task 0.4); only -version works")
	os.Exit(2)
}
