//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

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

const (
	// adminPassword is what every test signs in with.
	adminPassword = "e2e"
	// mockZip is the Android oracle, wrapped as a real submission zip.
	mockZip    = "../testdata/android/mock-submission.zip"
	iosMockZip = "../testdata/ios/mock-submission.zip"
	// syntheticRows is the oracle's prefix with JOBS, FEATURE FLAGS and
	// POWER filled in and a few LOGGER lines naming the job: the real
	// export records no jobs, so the related-lines drawer is walked here.
	syntheticRows = "../testdata/android/synthetic/prefix-rows.txt"
	// outDir holds the PNGs; it is git-ignored.
	outDir = "out"

	viewportW = 1280
	viewportH = 800

	testTimeout  = 60 * time.Second // per test, browser side
	waitTimeout  = 25 * time.Second // per waitFor / waitText
	parseTimeout = 60 * time.Second // upload → ready
)

// ---------------------------------------------------------------- the app

// app is one Sift instance: the same wiring as cmd/sift/main.go, over a
// temporary DATA_DIR, served by httptest.
type app struct {
	URL      string
	DB       *store.DB
	Files    *files.Dir
	Pipeline *ingest.Pipeline
}

// startAppWith starts the app on a fresh data directory, with a hand on
// the configuration for tests that need a non-default mode (viewer
// access, task 1.2); nil keeps the defaults.
func startAppWith(t *testing.T, mutate func(*config.Config)) *app {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	dir, err := files.New(dataDir)
	if err != nil {
		t.Fatalf("data dir: %v", err)
	}
	db, err := store.Open(dir.DBPath())
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if _, err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	if _, err := db.SeedRules(context.Background(), analyze.Builtins()); err != nil {
		t.Fatalf("seed built-in rules: %v", err)
	}

	reg := parse.NewRegistry()
	if err := android.Register(reg, android.Options{AppPrefix: config.Defaults.AppPackagePrefix}); err != nil {
		t.Fatalf("register android parser: %v", err)
	}
	if err := ios.Register(reg, ios.Options{AppPrefix: config.Defaults.IOSAppPrefix}); err != nil {
		t.Fatalf("register ios parser: %v", err)
	}

	pipe := ingest.New(db, dir, reg, 2, 64<<20, ingest.DefaultLimits)
	pipe.Analyzer = &analyze.Analyzer{DB: db, Files: dir, Registry: reg}
	ctx, cancel := context.WithCancel(context.Background())
	if err := pipe.Start(ctx); err != nil {
		t.Fatalf("start pipeline: %v", err)
	}

	cfg := config.Defaults
	cfg.AdminPassword = adminPassword
	cfg.CookieSecure = false
	cfg.DataDir = dataDir
	if mutate != nil {
		mutate(&cfg)
	}

	imp := &ingest.Importer{Command: cfg.MinioCommand, Timeout: cfg.MinioTimeout, TmpDir: dir.TmpDir(), Receive: pipe.Receive, Base: ctx} // as main builds it (11.14)
	srv, err := web.New(web.Deps{Config: cfg, DB: db, Files: dir, Pipeline: pipe, Importer: imp, Version: "e2e"})
	if err != nil {
		t.Fatalf("http setup: %v", err)
	}
	ts := httptest.NewServer(srv)

	t.Cleanup(func() {
		ts.Close()
		cancel()
		sctx, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		pipe.Stop(sctx)
		db.Close()
	})
	return &app{URL: ts.URL, DB: db, Files: dir, Pipeline: pipe}
}

// ------------------------------------------------------------ the browser

// session is one test's app plus one browser tab pointed at it.
type session struct {
	*app
	// ctx carries the per-test deadline; every action uses it.
	ctx context.Context
	// tab has no deadline, so a screenshot still works after ctx expired.
	tab context.Context
}

// newSession starts the app and a headless browser, and photographs the
// page if the test fails.
func newSession(t *testing.T) *session { return newSessionWith(t, nil) }

// newSessionWith is newSession over an app configured by mutate.
func newSessionWith(t *testing.T, mutate func(*config.Config)) *session {
	t.Helper()
	exe := FindBrowser()
	if exe == "" {
		t.Skip(NoBrowserHint)
	}
	a := startAppWith(t, mutate)

	// httptest picks an ephemeral port, and a few of those are on Chrome's
	// blocked list (ERR_UNSAFE_PORT). Allow whichever one we got.
	opts := AllocatorOptions(exe, viewportW, viewportH)
	if u, err := url.Parse(a.URL); err == nil && u.Port() != "" {
		opts = append(opts, chromedp.Flag("explicitly-allowed-ports", u.Port()))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	tab, cancelTab := chromedp.NewContext(allocCtx)
	ctx, cancelCtx := context.WithTimeout(tab, testTimeout)
	t.Cleanup(func() {
		cancelCtx()
		cancelTab()
		cancelAlloc()
	})
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(viewportW, viewportH)); err != nil {
		t.Fatalf("could not start the browser at %s: %v", exe, err)
	}

	s := &session{app: a, ctx: ctx, tab: tab}
	// Registered after the cancels above, so it runs before them (LIFO).
	t.Cleanup(func() {
		if t.Failed() {
			shot(t, s.tab, "failure")
		}
	})
	return s
}

// run executes actions and fails the test with what was being attempted.
func (s *session) run(t *testing.T, what string, actions ...chromedp.Action) {
	t.Helper()
	if err := chromedp.Run(s.ctx, actions...); err != nil {
		shot(t, s.tab, "run-error")
		t.Fatalf("%s: %v", what, err)
	}
}

// ------------------------------------------------------------- assertions

// eval evaluates a JavaScript expression and decodes the result into out.
func (s *session) eval(t *testing.T, expr string, out any) {
	t.Helper()
	if err := chromedp.Run(s.ctx, chromedp.Evaluate(expr, out)); err != nil {
		t.Fatalf("evaluating %s: %v", expr, err)
	}
}

// str evaluates an expression that yields a string.
func (s *session) str(t *testing.T, expr string) string {
	t.Helper()
	var v string
	s.eval(t, "String("+expr+")", &v)
	return v
}

// num evaluates an expression that yields a number.
func (s *session) num(t *testing.T, expr string) int {
	t.Helper()
	var v int
	s.eval(t, "Number("+expr+")", &v)
	return v
}

// waitFor polls a JavaScript expression until it is truthy. On timeout the
// failure names the condition, not just "context deadline exceeded".
func (s *session) waitFor(t *testing.T, what, expr string) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		var ok bool
		if err := chromedp.Run(s.ctx, chromedp.Evaluate("!!("+expr+")", &ok)); err != nil {
			// A navigation can tear the execution context down mid-poll.
			if time.Now().After(deadline) {
				t.Fatalf("waiting for %s: %v", what, err)
			}
		} else if ok {
			return
		}
		if time.Now().After(deadline) {
			shot(t, s.tab, "timeout")
			t.Fatalf("timed out after %s waiting for %s\n  expression: %s\n  page text: %s",
				waitTimeout, what, expr, clip(s.bodyText(t), 600))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitText polls until an expression yields want, reporting what it saw.
func (s *session) waitText(t *testing.T, what, expr, want string) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	last := ""
	for {
		var v string
		if err := chromedp.Run(s.ctx, chromedp.Evaluate("String("+expr+")", &v)); err == nil {
			if v == want {
				return
			}
			last = v
		}
		if time.Now().After(deadline) {
			shot(t, s.tab, "timeout")
			t.Fatalf("%s: %s = %q, want %q", what, expr, last, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitSelector polls until a CSS selector matches something. Prefer it to
// chromedp.WaitVisible whenever a click has just started a navigation:
// polling survives the execution context being torn down under it.
func (s *session) waitSelector(t *testing.T, what, sel string) {
	t.Helper()
	s.waitFor(t, what, `document.querySelector(`+quote(sel)+`) !== null`)
}

// quote makes a JavaScript string literal out of a CSS selector.
func quote(sel string) string {
	return `"` + strings.ReplaceAll(sel, `"`, `\"`) + `"`
}

// click clicks a selector, retrying while the target is under a
// re-render. The viewer rebuilds its rows on every scroll and resize, so a
// node that was there when chromedp looked it up can be gone by the time
// it asks for the box model; that is a stale node, not a broken UI.
func (s *session) click(t *testing.T, what, sel string) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for attempt := 1; ; attempt++ {
		err := chromedp.Run(s.ctx, chromedp.Click(sel, chromedp.ByQuery))
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			shot(t, s.tab, "click-error")
			t.Fatalf("%s: clicking %s failed %d times, last: %v", what, sel, attempt, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// holds reports whether expr becomes true within d, without failing.
func (s *session) holds(expr string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		var ok bool
		if err := chromedp.Run(s.ctx, chromedp.Evaluate("!!("+expr+")", &ok)); err == nil && ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// clickUntil clicks sel until cond becomes true. A click on a virtualized
// row can be swallowed: if the row list is rebuilt between the press and
// the release, the browser retargets the click to a common ancestor and
// the delegated handler never sees the element. Clicking again is the fix,
// and it is safe here because every use is idempotent.
func (s *session) clickUntil(t *testing.T, what, sel, cond string) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for attempt := 1; ; attempt++ {
		s.click(t, what, sel)
		if s.holds(cond, 3*time.Second) {
			return
		}
		if time.Now().After(deadline) {
			shot(t, s.tab, "click-until")
			t.Fatalf("%s: clicked %s %d times but %s never became true", what, sel, attempt, cond)
		}
	}
}

// waitRows waits until the viewer has re-rendered to exactly n rows, all
// satisfying pred (a JavaScript expression over the row element `r`). The
// viewer updates its entry count before it rebuilds the rows, so a test
// that wants to read a row must wait on the rows themselves.
func (s *session) waitRows(t *testing.T, what string, n int, pred string) {
	t.Helper()
	s.waitFor(t, what, fmt.Sprintf(
		`(() => { const rows = [...document.querySelectorAll("#viewer .rows .row")]; return rows.length === %d && rows.every(r => %s); })()`,
		n, pred))
}

// bodyText is document.body.innerText — what a reader actually sees.
func (s *session) bodyText(t *testing.T) string {
	t.Helper()
	var v string
	// Best effort: this is used inside failure messages.
	if err := chromedp.Run(s.ctx, chromedp.Evaluate(`document.body ? document.body.innerText : ""`, &v)); err != nil {
		return "(could not read the page: " + err.Error() + ")"
	}
	return v
}

// mustContain fails unless the page's text contains want.
func (s *session) mustContain(t *testing.T, what, want string) {
	t.Helper()
	body := s.bodyText(t)
	if !strings.Contains(body, want) {
		t.Errorf("%s: the page does not contain %q\n  page text: %s", what, want, clip(body, 800))
	}
}

// location is the browser's current URL.
func (s *session) location(t *testing.T) string {
	t.Helper()
	var u string
	s.run(t, "reading the location", chromedp.Location(&u))
	return u
}

// path is the current URL without the origin, so tests can compare it.
func (s *session) path(t *testing.T) string {
	t.Helper()
	return strings.TrimPrefix(s.location(t), s.URL)
}

// fetchStatus asks the page to fetch a URL and returns the HTTP status.
func (s *session) fetchStatus(t *testing.T, path string) int {
	t.Helper()
	var status int
	expr := fmt.Sprintf(`fetch(%q, {headers: {Accept: "application/json"}}).then(r => r.status)`, path)
	if err := chromedp.Run(s.ctx, chromedp.Evaluate(expr, &status, awaitPromise)); err != nil {
		t.Fatalf("fetching %s: %v", path, err)
	}
	return status
}

// fetchHeader returns one response header of a same-origin GET, or "".
func (s *session) fetchHeader(t *testing.T, path, header string) string {
	t.Helper()
	var v string
	expr := fmt.Sprintf(`fetch(%q).then(r => String(r.headers.get(%q) ?? ""))`, path, header)
	if err := chromedp.Run(s.ctx, chromedp.Evaluate(expr, &v, awaitPromise)); err != nil {
		t.Fatalf("fetching %s: %v", path, err)
	}
	return v
}

func awaitPromise(p *runtime.EvaluateParams) *runtime.EvaluateParams {
	return p.WithAwaitPromise(true)
}

// ---------------------------------------------------------------- flows

// login signs in from a clean tab and lands on the submissions page.
func (s *session) login(t *testing.T) {
	t.Helper()
	s.run(t, "opening the login page",
		chromedp.Navigate(s.URL+"/login"),
		chromedp.WaitVisible("#password", chromedp.ByID),
		chromedp.SendKeys("#password", adminPassword, chromedp.ByID),
	)
	s.click(t, "signing in", `.login button[type="submit"]`)
	s.waitSelector(t, "the submissions page after signing in", `form.upload input[type="file"]`)
}

// uploadMock feeds testdata/android/mock-submission.zip to the real file
// input on the home page and returns the new submission's id. upload.js
// sends the file as soon as it is chosen and adopts the server's result
// cell, whose "Open" link is what a person would click next.
func (s *session) uploadMock(t *testing.T) string {
	t.Helper()
	return s.uploadZip(t, mockZip)
}

// uploadZip drives the real file input with the fixture at rel — a zip or
// a plain text log — and follows the upload row's link to the new
// submission's page.
func (s *session) uploadZip(t *testing.T, rel string) string {
	t.Helper()
	zip, err := filepath.Abs(rel)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	if _, err := os.Stat(zip); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	s.run(t, "choosing the fixture",
		chromedp.Navigate(s.URL+"/?upload=1"),
		chromedp.WaitVisible(`form.upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`form.upload input[type="file"]`, []string{zip}, chromedp.ByQuery),
	)
	s.waitSelector(t, "the upload row's Open link", `form.upload .upload-row .result a[href^="/submissions/"]`)
	href := s.str(t, `document.querySelector('form.upload .upload-row .result a[href^="/submissions/"]').getAttribute("href")`)
	id := strings.TrimPrefix(href, "/submissions/")
	if !idRe.MatchString(id) {
		t.Fatalf("the upload row links to %q; expected /submissions/<id>", href)
	}
	s.click(t, "opening the uploaded submission", `form.upload .upload-row .result a[href^="/submissions/"]`)
	s.waitSelector(t, "the new submission's page", `#header-panel`)
	return id
}

var idRe = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)

// waitReady polls the submission page until the parser has finished and
// the viewer is on screen. The page reloads itself through htmx when the
// job settles; this reloads too, so the wait does not depend on that timer.
func (s *session) waitReady(t *testing.T, id string) {
	t.Helper()
	deadline := time.Now().Add(parseTimeout)
	for {
		// htmx reloads this page itself when the job settles, so poll for
		// the header rather than racing that refresh with WaitVisible.
		s.run(t, "opening the submission page", chromedp.Navigate(s.URL+"/submissions/"+id))
		s.waitSelector(t, "the submission page header", "#header-panel")
		status := s.str(t, `(document.querySelector("#header-panel .badge[class*='badge-status-']")?.textContent ?? "").trim()`)
		switch status {
		case "ready":
			s.waitSelector(t, "the log viewer", "#viewer")
			s.waitFor(t, "the viewer to render its first rows", `document.querySelectorAll("#viewer .row").length > 0`)
			return
		case "failed":
			t.Fatalf("submission %s failed to parse: %s", id, clip(s.bodyText(t), 600))
		}
		if time.Now().After(deadline) {
			t.Fatalf("submission %s was still %q after %s", id, status, parseTimeout)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// openViewer opens a submission with no filters in the URL, so each test
// starts from the viewer's default state.
func (s *session) openViewer(t *testing.T, id string) {
	t.Helper()
	s.run(t, "opening the log viewer", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitFor(t, "the viewer to render its rows", `document.querySelectorAll("#viewer .rows .row").length > 0`)
}

// readyMock is the common opening: sign in, upload the oracle, wait for the
// viewer. It returns the submission id.
func (s *session) readyMock(t *testing.T) string {
	t.Helper()
	s.login(t)
	id := s.uploadMock(t)
	s.waitReady(t, id)
	return id
}

// -------------------------------------------------------------- pictures

// shot writes e2e/out/<test>-<name>.png. It is called on every failure and
// wherever a test asks for it.
func shot(t *testing.T, ctx context.Context, name string) {
	t.Helper()
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var buf []byte
	if err := chromedp.Run(sctx, chromedp.CaptureScreenshot(&buf)); err != nil {
		t.Logf("could not photograph the page for %q: %v", name, err)
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Logf("could not create %s: %v", outDir, err)
		return
	}
	p := filepath.Join(outDir, safeName(t.Name())+"-"+safeName(name)+".png")
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Logf("could not write %s: %v", p, err)
		return
	}
	t.Logf("screenshot: %s", p)
}

// stage records a milestone picture, but only when SIFT_E2E_SHOTS=1.
func stage(t *testing.T, ctx context.Context, name string) {
	t.Helper()
	if os.Getenv("SIFT_E2E_SHOTS") == "1" {
		shot(t, ctx, name)
	}
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func safeName(s string) string {
	return strings.Trim(unsafeName.ReplaceAllString(s, "-"), "-")
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ⏎ ")), " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// jsonEval decodes a JSON-serialisable expression result, for the few
// assertions that want a list rather than a single value.
func (s *session) jsonEval(t *testing.T, expr string, out any) {
	t.Helper()
	var raw string
	s.eval(t, "JSON.stringify("+expr+")", &raw)
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		t.Fatalf("decoding %s = %s: %v", expr, raw, err)
	}
}
