package web

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/store"
)

const subID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

// newSubmissionServer is newTestServer plus a files dir and one seeded,
// ready Android submission shaped like the mock.
func newSubmissionServer(t *testing.T) (*Server, *http.Cookie) {
	t.Helper()
	root := t.TempDir()
	dir, err := files.New(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := config.Defaults
	cfg.AdminPassword = testPassword
	s, err := New(Deps{Config: cfg, DB: db, Files: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, db)
	// a log.txt on disk for download
	sub, _ := dir.SubmissionDir(subID)
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "log.txt"), []byte("===== SYSINFO =====\nTime : 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return s, login(t, s)
}

func seed(t *testing.T, db *store.DB) {
	t.Helper()
	ctx := context.Background()
	w := db.Writer()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := w.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, user_message,
		platform, parse_status, manufacturer, model, os_version, app_version, app_version_code, locale, days_installed,
		build_variant, trace_url, content_start, content_end, utc_offset_min, line_count, entry_count, exception_count,
		worst_severity, flags)
		VALUES (?, 1758204120000, 'debuglog-5.24.7.zip', 'zip', 'abc', 15163, 'Attachments keep failing to download on wifi',
		'android', 'ready', 'Google', 'Pixel 4a', '11', '5.24.7', 927, 'en_US', 87,
		'playProdRelease', 'https://debuglogs.org/6f2a1c9e', 1633453804011, 1633454380455, -240, 393, 37, 1,
		'medium', '[]')`, subID)
	exec(`INSERT INTO sections VALUES (?, 0, 'SYSINFO', 'Time : 1633456789012'), (?, 1, 'JOBS', '-- Jobs'), (?, 2, 'FEATURE FLAGS', '-- Memory'), (?, 3, 'TRACE', 'https://debuglogs.org/6f2a1c9e'), (?, 4, 'THREADS', '[1] main'), (?, 5, 'BLOCKED THREADS', 'None')`, subID, subID, subID, subID, subID, subID)
	exec(`INSERT INTO kv VALUES (?, 'SYSINFO', 'Manufacturer', 'Google'), (?, 'SYSINFO', 'Model', 'Pixel 4a'), (?, 'FEATURE FLAGS/Memory', 'android.foo', 'true')`, subID, subID, subID)
	exec(`INSERT INTO jobs (submission_id, job_id, factory_key, queue_key, run_attempt, max_attempts, lifespan, memory_only) VALUES
		(?, 'JOB::b8e2c4d6-1a3f-4b5c-9d7e-2f4a6b8c0d1e', 'AttachmentDownloadJob', 'AttachmentDownloadJob', 1, -1, 86400000, 0)`, subID)
	exec(`INSERT INTO job_constraints VALUES (?, 'JOB::b8e2c4d6-1a3f-4b5c-9d7e-2f4a6b8c0d1e', 'NetworkConstraint', 0)`, subID)
	exec(`INSERT INTO metrics VALUES (?, 'cold-start-conversation-list', '', 14, 1183, 2004, 2417), (?, 'cold-start-conversation-list', 'application-create', NULL, 456, 701, 892)`, subID, subID)
	exec(`INSERT INTO threads VALUES (?, 1, 'main'), (?, 25, 'SignalExecutors.BOUNDED-2')`, subID, subID)
	exec(`INSERT INTO rules (id, name, kind, scope, severity, created_at, updated_at) VALUES (7, 'Job failed', 'rule', 'logger', 'low', 0, 0)`)
	exec(`INSERT INTO events (submission_id, rule_id, kind, severity, section, line_start, line_end, summary, dismissed) VALUES
		(?, NULL, 'exception', 'medium', 0, 380, 384, 'PushNetworkException <- SocketTimeoutException', 0),
		(?, 7, 'rule', 'low', 0, 385, 385, 'Job failed with a retryable exception.', 0),
		(?, NULL, 'error', 'medium', 0, 12, 12, 'old', 1)`, subID, subID, subID)
}

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func TestSubmissionPageRenders(t *testing.T) {
	s, c := newSubmissionServer(t)
	res := do(t, s, "GET", "/submissions/"+subID, opts{cookie: c})
	if res.StatusCode != 200 {
		t.Fatalf("status %d: %s", res.StatusCode, body(t, res))
	}
	html := body(t, res)
	for _, want := range []string{
		"<h1>Google Pixel 4a · Android 11 · Signal 5.24.7 (927)</h1>",
		`<div class="shell fixed">`,
		`Oct 5 2021 13:10:04 – 13:19:40 (UTC−4)`,
		`data-tab="log"`, `data-tab="logcat"`, `data-tab="events"`, `data-tab="sections"`, `data-tab="jobs"`, `data-tab="metrics"`,
		`Events <span class="count">2</span>`,       // dismissed one is not counted
		`Sections <span class="count">6</span>`,
		`Jobs <span class="count">1</span>`,
		`Metrics <span class="count">1</span>`,
		`“Attachments keep failing to download on wifi”`,
		`badge badge-sev-medium">medium`,
		`data-fragment="events-list"`, `data-fragment="sections-pane"`, `data-fragment="job-status"`,
		`<td class="kv-k">Manufacturer</td><td class="mono">Google</td>`,
		`<h3 class="muted">Memory</h3>`,
		`<pre class="raw">https://debuglogs.org/6f2a1c9e</pre>`, // TRACE is text, not a link
		`data-id-token="JOB::b8e2c4d6-1a3f-4b5c-9d7e-2f4a6b8c0d1e"`,
		`<tr class="split"><td class="mono">application-create</td>`,
		`1 dismissed event hidden`,
		`<script type="application/json" id="viewer-data">`,
		`"25":"SignalExecutors.BOUNDED-2"`,
		`data-line="380" data-section="0">`, // the docked panel's row
		`/static/js/submission.js`,
		`href="/submissions/` + subID + `/download"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(html, `href="https://debuglogs.org`) {
		t.Error("trace_url rendered as a link")
	}
	if strings.Contains(html, ` style="`) {
		t.Error("inline style attribute present; CSP default-src 'self' blocks them")
	}
	if strings.Contains(html, `data-line="12"`) {
		t.Error("dismissed event leaked into the docked panel or the tab")
	}
	if strings.Contains(html, `"events":`) {
		t.Error("the viewer data block carries events again; the gutter reads them a window at a time (8.19)")
	}
}

func TestSubmissionPageIOSHasNoLogcatTab(t *testing.T) {
	s, c := newSubmissionServer(t)
	if _, err := s.deps.DB.Writer().Exec(`UPDATE submissions SET platform='ios', os_version='15.1', manufacturer='Apple', model='iPhone 12' WHERE id=?`, subID); err != nil {
		t.Fatal(err)
	}
	html := body(t, do(t, s, "GET", "/submissions/"+subID+"?tab=logcat", opts{cookie: c}))
	if strings.Contains(html, `data-tab="logcat"`) {
		t.Error("iOS submission shows a Logcat tab")
	}
	if !strings.Contains(html, "Apple iPhone 12 · iOS 15.1") {
		t.Error("iOS heading wrong")
	}
	// ?tab=logcat is ignored for iOS: the Log tab is selected
	if !strings.Contains(html, `data-tab="log" aria-selected="true"`) {
		t.Error("log tab not selected after an invalid ?tab=logcat")
	}
}

func TestSubmissionPageTabParam(t *testing.T) {
	s, c := newSubmissionServer(t)
	html := body(t, do(t, s, "GET", "/submissions/"+subID+"?tab=jobs", opts{cookie: c}))
	if !strings.Contains(html, `data-tab="jobs" aria-selected="true"`) || !strings.Contains(html, `data-tab="log" aria-selected="false"`) {
		t.Error("?tab=jobs did not select the Jobs tab")
	}
	if !strings.Contains(html, `data-panel="jobs">`) || !strings.Contains(html, `data-panel="sections" hidden`) {
		t.Error("panels not hidden/shown per tab")
	}
}

func TestSubmissionPageFailedAndParsingStates(t *testing.T) {
	s, c := newSubmissionServer(t)
	w := s.deps.DB.Writer()
	if _, err := w.Exec(`UPDATE submissions SET parse_status='failed', parse_error='Could not parse LOGGER section: line 4021 did not match grammar' WHERE id=?`, subID); err != nil {
		t.Fatal(err)
	}
	html := body(t, do(t, s, "GET", "/submissions/"+subID, opts{cookie: c}))
	if !strings.Contains(html, `notice notice-error" role="alert">Could not parse LOGGER section: line 4021 did not match grammar`) {
		t.Error("failed state lacks the parse error sentence")
	}
	if !strings.Contains(html, `hx-post="/submissions/`+subID+`/retry"`) || strings.Contains(html, `role="tablist" id="tabs"`) {
		t.Error("failed state should show Retry and no tabs")
	}
	if !strings.Contains(html, `badge-status-failed">failed`) || strings.Contains(html, `class="shell fixed"`) {
		t.Error("failed state badge/shell wrong")
	}

	if _, err := w.Exec(`UPDATE submissions SET parse_status='parsing', parse_error=NULL WHERE id=?`, subID); err != nil {
		t.Fatal(err)
	}
	html = body(t, do(t, s, "GET", "/submissions/"+subID, opts{cookie: c}))
	if !strings.Contains(html, `hx-get="/submissions/`+subID+`/status" hx-trigger="every 2s"`) || !strings.Contains(html, "Parsing…") {
		t.Error("parsing state lacks the polling notice")
	}

	// the status fragment keeps polling while parsing…
	res := do(t, s, "GET", "/submissions/"+subID+"/status", opts{cookie: c, htmx: true})
	if res.StatusCode != 200 || !strings.Contains(body(t, res), "every 2s") {
		t.Errorf("status while parsing = %d", res.StatusCode)
	}
	// …and tells htmx to refresh once settled
	if _, err := w.Exec(`UPDATE submissions SET parse_status='ready' WHERE id=?`, subID); err != nil {
		t.Fatal(err)
	}
	res = do(t, s, "GET", "/submissions/"+subID+"/status", opts{cookie: c, htmx: true})
	if res.StatusCode != 204 || res.Header.Get("HX-Refresh") != "true" {
		t.Errorf("status when ready = %d HX-Refresh=%q", res.StatusCode, res.Header.Get("HX-Refresh"))
	}
}

func TestSubmissionNotFoundAndAuth(t *testing.T) {
	s, c := newSubmissionServer(t)
	res := do(t, s, "GET", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX", opts{cookie: c})
	if res.StatusCode != 404 || !strings.Contains(body(t, res), "There is no submission with that id.") {
		t.Errorf("missing id = %d", res.StatusCode)
	}
	res = do(t, s, "GET", "/submissions/"+subID, opts{})
	if res.StatusCode != 303 {
		t.Errorf("page without session = %d, want 303 to login", res.StatusCode)
	}
}

func TestSubmissionDownload(t *testing.T) {
	s, c := newSubmissionServer(t)
	res := do(t, s, "GET", "/submissions/"+subID+"/download", opts{cookie: c})
	if res.StatusCode != 200 {
		t.Fatalf("download = %d", res.StatusCode)
	}
	if cd := res.Header.Get("Content-Disposition"); cd != `attachment; filename="debuglog-5.24.7.txt"` {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if b := body(t, res); !strings.HasPrefix(b, "===== SYSINFO =====") {
		t.Errorf("body = %q", b)
	}
	if err := os.Remove(filepath.Join(s.deps.Files.FilesDir(), subID, "log.txt")); err != nil {
		t.Fatal(err)
	}
	res = do(t, s, "GET", "/submissions/"+subID+"/download", opts{cookie: c})
	if res.StatusCode != 404 || !strings.Contains(body(t, res), "not on disk") {
		t.Errorf("download without file = %d", res.StatusCode)
	}
}

func TestSubmissionDeleteFlow(t *testing.T) {
	s, c := newSubmissionServer(t)
	res := do(t, s, "GET", "/submissions/"+subID+"/delete-confirm", opts{cookie: c, htmx: true})
	if res.StatusCode != 200 || !strings.Contains(body(t, res), "Delete this submission and its files?") {
		t.Errorf("confirm = %d", res.StatusCode)
	}

	// a plain DELETE without htmx or a token is refused
	res = do(t, s, "DELETE", "/submissions/"+subID, opts{cookie: c})
	if res.StatusCode != 403 {
		t.Errorf("DELETE without CSRF = %d, want 403", res.StatusCode)
	}
	res = do(t, s, "DELETE", "/submissions/"+subID, opts{cookie: c, htmx: true})
	if res.StatusCode != 200 || res.Header.Get("HX-Redirect") != "/" {
		t.Errorf("DELETE = %d HX-Redirect=%q", res.StatusCode, res.Header.Get("HX-Redirect"))
	}
	if _, err := s.deps.DB.GetSubmission(context.Background(), subID); err == nil {
		t.Error("row still present after delete")
	}
	if _, err := os.Stat(filepath.Join(s.deps.Files.FilesDir(), subID)); !os.IsNotExist(err) {
		t.Error("files directory still present after delete")
	}
	res = do(t, s, "DELETE", "/submissions/"+subID, opts{cookie: c, htmx: true})
	if res.StatusCode != 404 {
		t.Errorf("second DELETE = %d, want 404", res.StatusCode)
	}
}

func TestRescanAndRetryAreHonestUntilTheParserLands(t *testing.T) {
	s, c := newSubmissionServer(t)
	for _, path := range []string{"/rescan", "/retry"} {
		res := do(t, s, "POST", "/submissions/"+subID+path, opts{cookie: c, htmx: true, form: url.Values{}})
		if res.StatusCode != 501 || !strings.Contains(body(t, res), "not available in this build yet") {
			t.Errorf("%s = %d", path, res.StatusCode)
		}
	}
}

func TestStaticJSServed(t *testing.T) {
	s := newTestServer(t)
	for _, p := range []string{"/static/js/viewer.js", "/static/js/submission.js", "/static/app.css"} {
		res := get(t, s, p)
		if res.StatusCode != 200 {
			t.Errorf("%s = %d", p, res.StatusCode)
		}
	}
	css := body(t, get(t, s, "/static/app.css"))
	for _, want := range []string{"--fg-2: #556070", "--fg-2: #949dab", ".viewer {", ".shell.fixed", ".row.frame .msg"} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css lacks %q — run make css", want)
		}
	}
}

func TestFormatHelpers(t *testing.T) {
	if got := fmtOffset(-240); got != "UTC−4" {
		t.Errorf("fmtOffset(-240) = %q", got)
	}
	if got := fmtOffset(330); got != "UTC+5:30" {
		t.Errorf("fmtOffset(330) = %q", got)
	}
	if got := fmtInt(149213); got != "149,213" {
		t.Errorf("fmtInt = %q", got)
	}
	if got := fmtInt(393); got != "393" {
		t.Errorf("fmtInt small = %q", got)
	}
	s := &store.Submission{ContentStart: 1633453804011, ContentEnd: 1633540380455, UTCOffsetMin: -240}
	if got := fmtSpan(s); got != "Oct 5 2021 13:10:04 – Oct 6 13:13:00 (UTC−4)" {
		t.Errorf("fmtSpan across days = %q", got)
	}
	_ = auth.CookieName
}
