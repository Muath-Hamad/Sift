package web

import (
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/ingest"
)

// cpCommand is an import command that "fetches" the Android mock by
// copying it into the run's folder: cp stands in for mc, which the host
// does not have (11.14).
func cpCommand(t *testing.T) string {
	t.Helper()
	mock, err := filepath.Abs(mockZipPath)
	if err != nil {
		t.Fatal(err)
	}
	return `cp "` + mock + `" "$SIFT_IMPORT_DIR/"`
}

// waitImport waits for the server's import to finish and returns it.
func waitImport(t *testing.T, s *Server) *ingest.ImportRun {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if r := s.deps.Importer.Last(); r != nil && !r.Running() {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the import never finished")
	return nil
}

// TestImportFromMinIO is task 11.14 in the web: with a command set, the
// admin's Submissions page offers the import and shows the command; a run
// reads what the command fetched as an upload, and a second run finds it
// already here; a finished run refreshes the list; a viewer neither sees
// nor starts one.
func TestImportFromMinIO(t *testing.T) {
	cmd := cpCommand(t)
	s, c := newPipelineServerWith(t, func(cfg *config.Config) {
		cfg.MinioCommand = cmd
		cfg.ViewerAccess, cfg.ViewerPassword = "password", "look-only"
	})
	page := readBody(do(t, s, "GET", "/", opts{cookie: c}))
	// the mock's path ends in its own separator: \ on Windows (12.1)
	sep := string(filepath.Separator)
	for _, want := range []string{
		`data-import-toggle aria-controls="import" aria-pressed="false"`,
		`<section class="upload import" id="import" aria-labelledby="import-title" hidden>`,
		`<code>cp &#34;`, sep + `mock-submission.zip&#34; &#34;$SIFT_IMPORT_DIR/&#34;</code>`,
		`<button class="btn" type="submit" name="days" value="7">Last 7 days</button>`,
		`type="date" name="from" value="` + time.Now().UTC().AddDate(0, 0, -6).Format("2006-01-02") + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the admin's page lacks %s", want)
		}
	}
	if page := readBody(do(t, s, "GET", "/?import=1", opts{cookie: c})); strings.Contains(page, `aria-labelledby="import-title" hidden`) {
		t.Error("?import=1 does not open the panel")
	}

	// the last 7 days: the mock comes in as an upload would
	res := do(t, s, "POST", "/imports", opts{cookie: c, htmx: true, form: url.Values{"days": {"7"}}})
	if body := readBody(res); res.StatusCode != 200 || !strings.Contains(body, `id="import-run"`) {
		t.Fatalf("starting an import = %d: %s", res.StatusCode, body)
	}
	run := waitImport(t, s)
	if run.State != ingest.ImportDone || len(run.Receipts) != 1 || run.Receipts[0].ID == "" || run.Receipts[0].Name != "mock-submission.zip" || run.By != "the admin" {
		t.Fatalf("the run = %+v", run)
	}
	waitReady(t, s, run.Receipts[0].ID)
	res = do(t, s, "GET", "/imports/latest", opts{cookie: c, htmx: true})
	body := readBody(res)
	if res.Header.Get("HX-Trigger") != "submission-updated" || !strings.Contains(body, ": 1 added, 0 already here, 0 refused.") || !strings.Contains(body, `href="/submissions/`+run.Receipts[0].ID+`"`) || strings.Contains(body, "every 2s") {
		t.Errorf("the finished run reads (trigger %q): %s", res.Header.Get("HX-Trigger"), body)
	}
	if list := getList(t, s, c, ""); !strings.Contains(list, `data-id="`+run.Receipts[0].ID+`"`) {
		t.Error("the imported report is not on the list")
	}

	// again, two dates: the same file is already here
	today := time.Now().UTC().Format("2006-01-02")
	do(t, s, "POST", "/imports", opts{cookie: c, htmx: true, form: url.Values{"from": {today}, "to": {today}}})
	if run := waitImport(t, s); len(run.Receipts) != 1 || !run.Receipts[0].Duplicate {
		t.Errorf("a second import of the same file = %+v", run.Receipts)
	}
	if body := readBody(do(t, s, "GET", "/imports/latest", opts{cookie: c, htmx: true})); !strings.Contains(body, "0 added, 1 already here, 0 refused") || !strings.Contains(body, "Already uploaded on") {
		t.Errorf("the duplicate run reads: %s", body)
	}
	if res := do(t, s, "POST", "/imports", opts{cookie: c, form: url.Values{"days": {"1"}, "_csrf": {auth.CSRFToken(c.Value)}}}); res.StatusCode != 303 || res.Header.Get("Location") != "/?import=1" {
		t.Errorf("a plain-form import = %d → %s", res.StatusCode, res.Header.Get("Location"))
	}
	waitImport(t, s)

	// a viewer: no button, no panel, no import
	v, _, _ := signIn(t, s, "look-only", "Reviewer B")
	if page := readBody(do(t, s, "GET", "/", opts{cookie: v})); strings.Contains(page, "data-import-toggle") || strings.Contains(page, `id="import"`) {
		t.Error("a viewer is offered the import")
	}
	if res := do(t, s, "POST", "/imports", opts{cookie: v, htmx: true, form: url.Values{"days": {"7"}}}); res.StatusCode != 403 {
		t.Errorf("a viewer's import = %d, want 403", res.StatusCode)
	}
	if res := do(t, s, "GET", "/imports/latest", opts{cookie: v, htmx: true}); res.StatusCode != 403 {
		t.Errorf("a viewer's look at the import = %d, want 403", res.StatusCode)
	}
}

// TestImportRefusesWhatItCannotRun: a second import while one runs, wrong
// dates, and no command at all are sentences, never a silent nothing.
func TestImportRefusesWhatItCannotRun(t *testing.T) {
	s, c := newPipelineServerWith(t, func(cfg *config.Config) { cfg.MinioCommand = "sleep 30"; cfg.MinioTimeout = 2 * time.Second })
	do(t, s, "POST", "/imports", opts{cookie: c, htmx: true, form: url.Values{"days": {"1"}}})
	if body := readBody(do(t, s, "POST", "/imports", opts{cookie: c, htmx: true, form: url.Values{"days": {"1"}}})); !strings.Contains(body, "An import is already running; it is shown below.") || !strings.Contains(body, `hx-trigger="every 2s"`) {
		t.Errorf("a second import while one runs: %s", body)
	}
	if page := readBody(do(t, s, "GET", "/", opts{cookie: c})); !strings.Contains(page, `aria-labelledby="import-title">`) {
		t.Error("the panel is not open while an import runs")
	}
	if run := waitImport(t, s); run.State != ingest.ImportFailed || !strings.Contains(run.Sentence, "ran longer than SIFT_MINIO_TIMEOUT (2s)") {
		t.Errorf("the slow import = %+v", run)
	}
	if body := readBody(do(t, s, "GET", "/imports/latest", opts{cookie: c, htmx: true})); !strings.Contains(body, "failed.") || !strings.Contains(body, `<div class="notice notice-error" role="alert">The import command ran longer`) {
		t.Errorf("the failed run reads: %s", body)
	}

	off, oc := newPipelineServer(t)
	if page := readBody(do(t, off, "GET", "/", opts{cookie: oc})); strings.Contains(page, "data-import-toggle") {
		t.Error("the import is offered without a command")
	}
	for _, p := range []string{"/imports", "/imports/latest"} {
		method := "POST"
		if p == "/imports/latest" {
			method = "GET"
		}
		if res := do(t, off, method, p, opts{cookie: oc, htmx: true, form: url.Values{"days": {"1"}}}); res.StatusCode != 404 || !strings.Contains(readBody(res), "SIFT_MINIO_COMMAND is not set") {
			t.Errorf("%s %s without a command = %d", method, p, res.StatusCode)
		}
	}
}

func TestImportRange(t *testing.T) {
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	day := func(s string) time.Time { d, _ := time.Parse("2006-01-02", s); return d }
	for _, c := range []struct {
		form     url.Values
		from, to time.Time
		notice   string
	}{
		{url.Values{"days": {"7"}}, now.Add(-7 * 24 * time.Hour), now, ""},
		{url.Values{"from": {"2026-09-25"}, "to": {"2026-10-01"}}, day("2026-09-25"), day("2026-10-02"), ""},
		{url.Values{"days": {"0"}}, time.Time{}, time.Time{}, "Pick one of the ranges offered, or two dates."},
		{url.Values{"from": {"2026-09-25"}}, time.Time{}, time.Time{}, "Give both dates, from and to, or pick one of the ranges."},
		{url.Values{"from": {"2026-10-01"}, "to": {"2026-09-25"}}, time.Time{}, time.Time{}, "The second date is before the first."},
		{url.Values{"from": {"2026-10-03"}, "to": {"2026-10-04"}}, time.Time{}, time.Time{}, "The first date is in the future: nothing was uploaded then yet."},
		{url.Values{"from": {"2025-01-01"}, "to": {"2026-10-01"}}, time.Time{}, time.Time{}, "Import at most a year at a time."},
	} {
		r := httptest.NewRequest("POST", "/imports", strings.NewReader(c.form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		from, to, notice := importRange(r, now)
		if !from.Equal(c.from) || !to.Equal(c.to) || notice != c.notice {
			t.Errorf("importRange(%v) = %s, %s, %q; want %s, %s, %q", c.form, from, to, notice, c.from, c.to, c.notice)
		}
	}
}

// TestSettingsShowTheImportCommandMasked: the Settings page names the
// command, with a URL's user and password hidden.
func TestSettingsShowTheImportCommandMasked(t *testing.T) {
	s, c := newPipelineServerWith(t, func(cfg *config.Config) {
		cfg.MinioCommand = `mc cp https://key:secret@minio.example.com/logs/ "$SIFT_IMPORT_DIR/"`
	})
	page := readBody(do(t, s, "GET", "/settings", opts{cookie: c}))
	if !strings.Contains(page, "SIFT_MINIO_COMMAND") || !strings.Contains(page, "https://•••:•••@minio.example.com/logs/") || strings.Contains(page, "secret") {
		t.Error("Settings does not show the import command with its credentials masked")
	}
	if !strings.Contains(page, "SIFT_MINIO_TIMEOUT") || !strings.Contains(page, ">10m<") {
		t.Error("Settings does not show the import's timeout")
	}
}
