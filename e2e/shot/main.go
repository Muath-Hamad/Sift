//go:build e2e

// Command shot signs into a running Sift and photographs one page, so an
// agent can look at the UI without a human in front of a screen.
//
//	go run -tags e2e ./e2e/shot -base http://localhost:8080 -password demo \
//	    -path /submissions/01M1HS2W94W07HB18D8QN88J5B -out shot.png
//
// It can also print the page's text or dump its DOM:
//
//	go run -tags e2e ./e2e/shot -path / -text
//	go run -tags e2e ./e2e/shot -path / -html dom.html -wait "#viewer .row"
//
// See e2e/README.md.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/Muath-Hamad/sift/e2e"
)

// windowsPath catches "C:/Program Files/Git/submissions/…", which is what
// Git Bash turns "/submissions/…" into before go ever sees it.
var windowsPath = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "shot:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		base     = flag.String("base", "http://localhost:8080", "base URL of the running Sift server")
		password = flag.String("password", "demo", "admin password; empty skips signing in")
		path     = flag.String("path", "/", "path to photograph, e.g. /submissions/01M1…")
		out      = flag.String("out", "shot.png", "PNG to write; empty writes no image")
		htmlOut  = flag.String("html", "", "file to write the page's outer HTML to")
		text     = flag.Bool("text", false, "print the page's visible text to stdout")
		wait     = flag.String("wait", "", "CSS selector to wait for before capturing")
		width    = flag.Int("width", 1280, "viewport width")
		height   = flag.Int("height", 800, "viewport height")
		full     = flag.Bool("full", false, "capture the whole scrollable page, not just the viewport")
		settle   = flag.Duration("settle", 400*time.Millisecond, "extra time to let the page finish drawing")
		timeout  = flag.Duration("timeout", 60*time.Second, "give up after this long")
		headed   = flag.Bool("headed", false, "show the browser window instead of running headless")
	)
	flag.Parse()

	exe := e2e.FindBrowser()
	if exe == "" {
		return fmt.Errorf("%s", e2e.NoBrowserHint)
	}
	if windowsPath.MatchString(*path) {
		return fmt.Errorf("-path %q looks like a Windows file path: Git Bash rewrites a leading slash. "+
			"Run with MSYS_NO_PATHCONV=1, drop the leading slash (-path submissions/…), or use `make shot`", *path)
	}
	target := strings.TrimRight(*base, "/") + "/" + strings.TrimLeft(*path, "/")

	opts := e2e.AllocatorOptions(exe, *width, *height)
	if *headed {
		opts = append(opts, chromedp.Flag("headless", false))
	}
	// A handful of ports are on Chrome's blocked list (ERR_UNSAFE_PORT);
	// whatever the server listens on is fine here.
	if u, err := url.Parse(*base); err == nil && u.Port() != "" {
		opts = append(opts, chromedp.Flag("explicitly-allowed-ports", u.Port()))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	tabCtx, cancelTab := chromedp.NewContext(allocCtx)
	defer cancelTab()
	ctx, cancel := context.WithTimeout(tabCtx, *timeout)
	defer cancel()

	if err := chromedp.Run(ctx, chromedp.EmulateViewport(int64(*width), int64(*height))); err != nil {
		return fmt.Errorf("could not start the browser at %s: %v", exe, err)
	}

	if *password != "" {
		if err := signIn(ctx, strings.TrimRight(*base, "/"), *password); err != nil {
			return err
		}
	}

	actions := []chromedp.Action{chromedp.Navigate(target)}
	if *wait != "" {
		actions = append(actions, chromedp.WaitVisible(*wait, chromedp.ByQuery))
	}
	if *settle > 0 {
		actions = append(actions, chromedp.Sleep(*settle))
	}
	if err := chromedp.Run(ctx, actions...); err != nil {
		return fmt.Errorf("could not open %s: %v", target, err)
	}

	var where string
	if err := chromedp.Run(ctx, chromedp.Location(&where)); err == nil && where != target {
		fmt.Fprintf(os.Stderr, "shot: landed on %s\n", where)
	}

	if *out != "" {
		var buf []byte
		capture := chromedp.Action(chromedp.CaptureScreenshot(&buf))
		if *full {
			capture = chromedp.FullScreenshot(&buf, 100)
		}
		if err := chromedp.Run(ctx, capture); err != nil {
			return fmt.Errorf("could not capture the page: %v", err)
		}
		if dir := filepath.Dir(*out); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		if err := os.WriteFile(*out, buf, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "shot: wrote %s (%d bytes)\n", *out, len(buf))
	}

	if *htmlOut != "" {
		var html string
		if err := chromedp.Run(ctx, chromedp.Evaluate(`document.documentElement.outerHTML`, &html)); err != nil {
			return fmt.Errorf("could not read the DOM: %v", err)
		}
		if dir := filepath.Dir(*htmlOut); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		if err := os.WriteFile(*htmlOut, []byte(html), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "shot: wrote %s (%d bytes)\n", *htmlOut, len(html))
	}

	if *text {
		var body string
		if err := chromedp.Run(ctx, chromedp.Evaluate(`document.body ? document.body.innerText : ""`, &body)); err != nil {
			return fmt.Errorf("could not read the page text: %v", err)
		}
		fmt.Println(body)
	}
	return nil
}

// signIn drives the real login form. A server that is already signed in
// (or does not ask) is left alone.
func signIn(ctx context.Context, base, password string) error {
	if err := chromedp.Run(ctx, chromedp.Navigate(base+"/login")); err != nil {
		return fmt.Errorf("could not reach %s: %v", base, err)
	}
	var hasForm bool
	if err := chromedp.Run(ctx, chromedp.Evaluate(`!!document.querySelector("#password")`, &hasForm)); err != nil {
		return fmt.Errorf("could not read the login page: %v", err)
	}
	if !hasForm {
		return nil
	}
	if err := chromedp.Run(ctx,
		chromedp.SendKeys("#password", password, chromedp.ByID),
		chromedp.Click(`.login button[type="submit"]`, chromedp.ByQuery),
	); err != nil {
		return fmt.Errorf("could not submit the login form: %v", err)
	}
	// Either the app shell appears, or the page says why not.
	deadline := time.Now().Add(20 * time.Second)
	for {
		var state string
		err := chromedp.Run(ctx, chromedp.Evaluate(
			`document.querySelector(".shell") ? "in" : (document.querySelector(".notice-error")?.textContent.trim() ?? "")`, &state))
		if err == nil {
			if state == "in" {
				return nil
			}
			if state != "" {
				return fmt.Errorf("could not sign in: %s", state)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("signing in at %s did not finish; is the server running and is -password right?", base)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
