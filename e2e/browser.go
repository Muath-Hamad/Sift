//go:build e2e

// Package e2e drives the real Sift web UI in a real browser.
//
// Everything here is behind the `e2e` build tag, so `go build ./...`,
// `go test ./...` and the shipped binary never see it or its dependency on
// chromedp. Run the tests with `make e2e`; photograph any page of a running
// server with `make shot`. See e2e/README.md.
package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/chromedp/chromedp"
)

// BrowserEnv names the environment variable that overrides detection.
const BrowserEnv = "SIFT_E2E_BROWSER"

// NoBrowserHint is the sentence to show when no browser could be found.
const NoBrowserHint = "No Chrome, Chromium or Edge was found: set " + BrowserEnv +
	" to the full path of a Chromium-family browser executable and run again."

// FindBrowser returns the executable to drive, or "" when there is none.
// SIFT_E2E_BROWSER wins; otherwise the usual install paths for this OS are
// tried, then PATH.
func FindBrowser() string {
	if p := os.Getenv(BrowserEnv); p != "" {
		if isExecutable(p) {
			return p
		}
		if lp, err := exec.LookPath(p); err == nil {
			return lp
		}
		return ""
	}
	for _, p := range browserPaths() {
		if isExecutable(p) {
			return p
		}
	}
	for _, n := range browserNames() {
		if lp, err := exec.LookPath(n); err == nil {
			return lp
		}
	}
	return ""
}

// browserPaths lists the well-known install locations for this OS, Edge
// first on Windows because that is what ships with it.
func browserPaths() []string {
	switch runtime.GOOS {
	case "windows":
		var out []string
		for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LocalAppData")} {
			if root == "" {
				continue
			}
			out = append(out,
				filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(root, "Chromium", "Application", "chrome.exe"),
			)
		}
		return out
	case "darwin":
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
	default:
		return []string{
			"/usr/bin/google-chrome",
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/microsoft-edge",
			"/snap/bin/chromium",
		}
	}
}

func browserNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"msedge.exe", "chrome.exe", "chromium.exe"}
	}
	return []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"}
}

func isExecutable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// AllocatorOptions are the flags for a headless run of exe at the given
// viewport. They start from chromedp's defaults and add what a log viewer
// screenshot needs to be stable.
func AllocatorOptions(exe string, width, height int) []chromedp.ExecAllocatorOption {
	opts := make([]chromedp.ExecAllocatorOption, 0, len(chromedp.DefaultExecAllocatorOptions)+8)
	opts = append(opts, chromedp.DefaultExecAllocatorOptions[:]...)
	return append(opts,
		chromedp.ExecPath(exe),
		chromedp.WindowSize(width, height),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("hide-scrollbars", true),
		chromedp.Flag("mute-audio", true),
		chromedp.Flag("no-sandbox", true),
		// Edge shows a first-run search-engine sheet without these.
		chromedp.Flag("disable-search-engine-choice-screen", true),
		chromedp.Flag("no-service-autorun", true),
		chromedp.Flag("disable-component-update", true),
	)
}
