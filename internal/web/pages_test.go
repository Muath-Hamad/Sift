package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Task 8.22 — pages and copy. Each finding the acceptance screening
// raised is pinned here by the handler or template that fixes it.

// n6: an unknown submission is a whole page — nav, title and language —
// not a bare fragment.
func TestUnknownSubmissionIsAWholePage(t *testing.T) {
	s, c := newSubmissionServer(t)
	for _, path := range []string{"/submissions/01ZZZZZZZZZZZZZZZZZZZZZZZZ", "/submissions/01ZZZZZZZZZZZZZZZZZZZZZZZZ/download"} {
		res := do(t, s, "GET", path, opts{cookie: c})
		body := readBody(res)
		if res.StatusCode != 404 {
			t.Errorf("GET %s = %d, want 404", path, res.StatusCode)
		}
		for _, want := range []string{`<html lang="en">`, `<title>Not found · Sift</title>`, `<nav class="nav" aria-label="Main">`, `href="/rules"`, "There is no submission with that id."} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s lacks %q", path, want)
			}
		}
	}
	// htmx still gets the fragment it swaps
	res := do(t, s, "GET", "/submissions/01ZZZZZZZZZZZZZZZZZZZZZZZZ", opts{cookie: c, htmx: true})
	if body := readBody(res); res.StatusCode != 404 || strings.Contains(body, "<html") || !strings.Contains(body, "There is no submission with that id.") {
		t.Errorf("htmx GET of an unknown submission = %d %q", res.StatusCode, body)
	}
}

// c4: an address no route owns answers in a sentence, never Go's
// "404 page not found" or "Method Not Allowed", and in the asker's shape.
func TestNoRouteAnswersInSentences(t *testing.T) {
	s, c := newSubmissionServer(t)

	res := do(t, s, "GET", "/no/such/page", opts{cookie: c})
	body := readBody(res)
	if res.StatusCode != 404 || !strings.Contains(body, "There is no page at this address.") || strings.Contains(body, "page not found") ||
		!strings.Contains(body, `<html lang="en">`) || !strings.Contains(body, `href="/settings"`) {
		t.Errorf("GET /no/such/page = %d %q", res.StatusCode, clip(body))
	}
	// signed out, the page still says it, with the signed-out nav
	res = do(t, s, "GET", "/no/such/page", opts{})
	if body := readBody(res); res.StatusCode != 404 || !strings.Contains(body, "There is no page at this address.") || strings.Contains(body, `href="/settings"`) {
		t.Errorf("signed-out GET /no/such/page = %d %q", res.StatusCode, clip(body))
	}

	res = do(t, s, "POST", "/healthz", opts{cookie: c})
	body = readBody(res)
	if res.StatusCode != 405 || strings.Contains(body, "Method Not Allowed") || !strings.Contains(body, "That address does not take a POST request") || res.Header.Get("Allow") == "" {
		t.Errorf("POST /healthz = %d Allow=%q %q", res.StatusCode, res.Header.Get("Allow"), clip(body))
	}

	res = do(t, s, "GET", "/api/nothing", opts{cookie: c})
	var out map[string]string
	if err := json.NewDecoder(res.Body).Decode(&out); res.StatusCode != 404 || err != nil || out["error"] != "There is no page at this address." || len(out) != 1 {
		t.Errorf("GET /api/nothing = %d %v %v", res.StatusCode, out, err)
	}

	res = do(t, s, "GET", "/no/such/page", opts{cookie: c, htmx: true})
	if body := readBody(res); res.StatusCode != 404 || strings.Contains(body, "<html") || !strings.Contains(body, `class="notice notice-error"`) {
		t.Errorf("htmx GET /no/such/page = %d %q", res.StatusCode, body)
	}
}

// c4: every API refusal is the one JSON shape — the 401 included, which
// used to be plain text.
func TestAPIRefusalsAreJSON(t *testing.T) {
	s := newTestServer(t)
	res := do(t, s, "GET", "/api/timeline?mode=upload", opts{})
	var out map[string]string
	if err := json.NewDecoder(res.Body).Decode(&out); res.StatusCode != 401 || err != nil || out["error"] != "Not signed in." ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		t.Errorf("unsigned API = %d %q %v %v", res.StatusCode, res.Header.Get("Content-Type"), out, err)
	}
}

// c4: a bad regex is a sentence — no "error parsing regexp:", no "(?i)"
// the search added itself.
func TestSearchRegexErrorIsASentence(t *testing.T) {
	_, err := searchMatcher("Job (", true, false)
	if err == nil || err.Error() != "The regular expression is not valid: missing closing ) in `Job (`." {
		t.Errorf("searchMatcher error = %v", err)
	}
	_, err = searchMatcher("a**", true, true)
	if err == nil || strings.Contains(err.Error(), "error parsing") || strings.Contains(err.Error(), "(?i)") || !strings.HasSuffix(err.Error(), ".") {
		t.Errorf("searchMatcher error = %v", err)
	}
	if err := regexpSentence(errors.New("odd"), ""); err.Error() != "The regular expression is not valid." {
		t.Errorf("regexpSentence of a foreign error = %v", err)
	}
}

// n18: deleting a rule asks first, in a row under the rule.
func TestRuleDeleteAsksFirst(t *testing.T) {
	s, c := rulesServer(t)
	id, err := s.deps.DB.InsertRule(context.Background(), store.Rule{Name: "Ours", Kind: "rule", Scope: "logger", Severity: "low", MsgRegex: "x", MinCount: 1, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	page := readBody(do(t, s, "GET", "/rules", opts{cookie: c}))
	if !strings.Contains(page, fmt.Sprintf(`hx-get="/rules/%d/delete-confirm" hx-target="closest tr" hx-swap="afterend">Delete</button>`, id)) {
		t.Error("a custom rule's Delete does not ask first")
	}
	if strings.Contains(page, fmt.Sprintf(`hx-delete="/rules/%d"`, id)) {
		t.Error("the rules table still deletes on the first click")
	}
	res := do(t, s, "GET", fmt.Sprintf("/rules/%d/delete-confirm", id), opts{cookie: c, htmx: true})
	body := readBody(res)
	for _, want := range []string{`role="alertdialog"`, "Delete the rule “Ours”?", fmt.Sprintf(`hx-delete="/rules/%d"`, id), `hx-get="/rules" hx-target="#rules-pane"`, "Keep", `colspan="7"`} {
		if res.StatusCode != 200 || !strings.Contains(body, want) {
			t.Errorf("the confirmation = %d, lacks %q", res.StatusCode, want)
		}
	}
	// a built-in has nothing to confirm; an unknown id is a sentence
	java := ruleNamed(t, s, "Java crash")
	if res := do(t, s, "GET", fmt.Sprintf("/rules/%d/delete-confirm", java.ID), opts{cookie: c, htmx: true}); res.StatusCode != 409 {
		t.Errorf("confirming a built-in's delete = %d, want 409", res.StatusCode)
	}
	for _, path := range []string{"/rules/99999/delete-confirm", "/rules/x/delete-confirm"} {
		if res := do(t, s, "GET", path, opts{cookie: c, htmx: true}); res.StatusCode != 404 || !strings.Contains(readBody(res), "There is no rule with that id.") {
			t.Errorf("GET %s = %d", path, res.StatusCode)
		}
	}
}

// n31: "Exception with stack" takes its severity from the line's level,
// so the table says so instead of "high".
func TestRulesTableSaysByLevel(t *testing.T) {
	s, c := rulesServer(t)
	page := readBody(do(t, s, "GET", "/rules", opts{cookie: c}))
	row := regexp.MustCompile(`<tr id="rule-\d+"[^>]*>.*?</tr>`)
	found := false
	for _, r := range row.FindAllString(page, -1) {
		if !strings.Contains(r, "<td>Exception with stack</td>") {
			continue
		}
		found = true
		if !strings.Contains(r, `data-severity="by-level"`) || !strings.Contains(r, ">by level</span>") || strings.Contains(r, "badge-sev-high") {
			t.Errorf("the exception rule's row = %s", r)
		}
	}
	if !found {
		t.Fatal("no Exception with stack row")
	}
	if !strings.Contains(page, `<span class="badge badge-sev-critical">critical</span></td><td>Java crash</td>`) {
		t.Error("a fixed-severity rule no longer shows its severity")
	}
}

// c2: a copy inside one zip is not "already in an earlier submission"
// and does not link to the submission itself.
func TestUploadRowNamesCopiesInsideTheUpload(t *testing.T) {
	s := newTestServer(t)
	render := func(rc ingest.Receipt) string {
		var b bytes.Buffer
		if err := s.fragments.ExecuteTemplate(&b, "upload-results", []ingest.Receipt{rc}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	self := render(ingest.Receipt{Name: "two.zip", ID: "NEW", Logs: 2, Skipped: []ingest.SkippedLog{{Name: "b.txt", Of: "NEW"}}})
	if !strings.Contains(self, "1 of 2 logs was a copy of another log in this upload and skipped") || strings.Contains(self, "earlier submission") {
		t.Errorf("a copy inside the zip reads %q", self)
	}
	both := render(ingest.Receipt{Name: "three.zip", ID: "NEW", Logs: 4, Skipped: []ingest.SkippedLog{{Of: "NEW"}, {Of: "NEW"}, {Of: "OLD"}}})
	for _, want := range []string{"2 of 4 logs were copies of another log in this upload", `1 of 4 logs was already in <a href="/submissions/OLD">an earlier submission</a>`} {
		if !strings.Contains(both, want) {
			t.Errorf("mixed skips lack %q: %s", want, both)
		}
	}
	// the duplicate notice's time is localizable like every other time
	dup := render(ingest.Receipt{Name: "d.zip", Duplicate: true, DuplicateOf: "OLD", DuplicateAt: 1758204120000})
	if !strings.Contains(dup, `<time datetime="1758204120000" data-local>`) {
		t.Errorf("the duplicate notice's time is not a <time data-local>: %s", dup)
	}
	if sk := splitSkips(ingest.Receipt{ID: "A", Skipped: []ingest.SkippedLog{{Of: "A"}, {Of: "B"}}}); sk.Copies != 1 || len(sk.Earlier) != 1 || sk.Earlier[0].Of != "B" {
		t.Errorf("splitSkips = %+v", sk)
	}
}

// n19: a whole list row opens its submission, and a failed row links to
// its page like any other.
func TestListRowsOpenTheirSubmission(t *testing.T) {
	s := newTestServer(t)
	var b bytes.Buffer
	ld := ListData{Any: true, List: &store.ListResult{Page: 1, PageSize: 50, Total: 2, Rows: []*store.Submission{
		{ID: "READY", ParseStatus: "ready", Manufacturer: "Google", Model: "Pixel 4a"},
		{ID: "FAILED", ParseStatus: "failed", OriginalName: "broken.zip", ParseError: "Could not parse LOGGER section."},
	}}}
	if err := s.fragments.ExecuteTemplate(&b, "submissions-list", ld); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{
		`<tr data-id="READY" data-href="/submissions/READY">`,
		`<tr data-id="FAILED" data-href="/submissions/FAILED">`,
		`<a href="/submissions/FAILED">broken.zip</a>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	js, err := os.ReadFile("static/js/submissions.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), `tr[data-href]`) {
		t.Error("submissions.js does not open a clicked row")
	}
}

// c6: first run offers one way to upload beside the open upload section,
// not a second Upload button in the empty state.
func TestFirstRunHasOneUploadButton(t *testing.T) {
	s, c := newPipelineServer(t)
	body := readBody(do(t, s, "GET", "/", opts{cookie: c}))
	if n := strings.Count(body, "data-upload-toggle"); n != 1 {
		t.Errorf("the first-run page has %d upload toggles, want 1", n)
	}
	if !strings.Contains(body, "No reports yet. Drop a zip to get started.") {
		t.Error("the first-run sentence is gone")
	}
}

// c6, n28, n29: the signature page's head has one Mute, a heading that
// is not a bare tag, and an empty-message row still has something to click.
func TestSignatureFragments(t *testing.T) {
	s := newTestServer(t)
	exec := func(name string, data any) string {
		var b bytes.Buffer
		if err := s.fragments.ExecuteTemplate(&b, name, data); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	v := &filterView{Admin: true}
	st := store.SignatureStat{ID: 3, Level: "W", Tag: "p", Normalized: "exc: org.foo.BarException <- java.io.IOException @ org.foo.jobs.Job.run", Sample: "x"}
	head := signatureHead{Admin: true, F: v, Sig: v.row(st), Name: sigName(st), MuteURL: "/m", UnmuteURL: "/u"}
	h := exec("signature-head", head)
	if n := strings.Count(h, ">Mute</button>"); n != 1 {
		t.Errorf("the signature head has %d Mute buttons, want 1", n)
	}
	if !strings.Contains(h, "<h1>BarException</h1>") {
		t.Errorf("the heading is not the exception class: %s", clip(h))
	}
	st.Muted = true
	head.Sig = v.row(st)
	if h := exec("signature-head", head); strings.Count(h, ">Unmute</button>") != 1 || strings.Contains(h, ">Mute</button>") {
		t.Errorf("a muted head = %s", clip(h))
	}

	empty := exec("signature-row", v.row(store.SignatureStat{ID: 4, Level: "E", Tag: "Foo", Normalized: ""}))
	if !strings.Contains(empty, `"><span class="dim">(empty message)</span></a></td>`) {
		t.Errorf("an empty-message row = %s", empty)
	}

	for _, c := range []struct {
		st   store.SignatureStat
		want string
	}{
		{st, "BarException"},
		{store.SignatureStat{Tag: "p", Normalized: "Retrying <job> after <dur>"}, "Retrying"},
		{store.SignatureStat{Tag: "JobRunner", Normalized: "<n>"}, "JobRunner"},
		{store.SignatureStat{}, "Signature"},
		// 9.3 (N8): a message that opens with placeholders and their
		// brackets is headed by its first literal words, not by "["
		{store.SignatureStat{Tag: "JobRunner", Normalized: "[<job>][o5][<n>] Job failed. (Time Since Submission: <dur>, Lifespan: <dur>, Run Attempt: <n>/<n>)"}, "Job failed"},
		{store.SignatureStat{Tag: "h0", Normalized: "[<job>][c5] Already at the max instance count. Factory limit: <n>, Queue limit: <n>. Skipping."}, "Already at the max instance count"},
		{store.SignatureStat{Tag: "JobRunner", Normalized: "[<job>][i1][<n>] Failing after surpassing its lifespan. (Time Since Submission: <dur>)"}, "Failing after surpassing its lifespan"},
		{store.SignatureStat{Tag: "CallManager", Normalized: "RingRTC v2.<n>"}, "RingRTC v2"},
		{store.SignatureStat{Tag: "SignalWebSocket", Normalized: "[identified] Connected!"}, "[identified] Connected!"},
		{store.SignatureStat{Tag: "q", Normalized: "[<job>][<n>] <n>"}, "q"},
		{store.SignatureStat{Tag: "k", Normalized: "[<job>][o5] onSubmit() (Time Since Submission: <dur>, Lifespan: <dur>, Run Attempt: <n>/<n>)"}, "onSubmit()"},
		{store.SignatureStat{Tag: "p", Normalized: "exc: org.foo.BarException @ org.foo.Job.run"}, "BarException"},
		{store.SignatureStat{Tag: "x", Normalized: "<n> ms: <n>"}, "x"},
		{store.SignatureStat{Tag: "", Normalized: "[<job>] <n>"}, "Signature"},
	} {
		if got := sigName(c.st); got != c.want {
			t.Errorf("sigName(%q) = %q, want %q", c.st.Normalized, got, c.want)
		}
	}
}

// n30: the Exceptions panel gives the class chain and the frame a line
// each, and its mute answers with a row of the same shape.
func TestExceptionRows(t *testing.T) {
	if got := splitException("exc: org.foo.BarException <- java.io.IOException @ org.foo.jobs.AttachmentJob.run"); got != (excParts{Chain: "BarException <- IOException", Frame: "AttachmentJob.run"}) {
		t.Errorf("splitException = %+v", got)
	}
	if got := splitException("plain text"); got != (excParts{}) {
		t.Errorf("splitException of a message = %+v", got)
	}
	s := newTestServer(t)
	v := &filterView{Admin: true}
	row := v.excRow(store.SignatureStat{ID: 9, Level: "E", Tag: "AttachmentJob", Normalized: "exc: org.foo.BarException @ org.foo.jobs.AttachmentJob.run"})
	if !strings.Contains(row.MuteURL, "from=exceptions") {
		t.Errorf("the exception row's mute URL %q does not ask for its own row back", row.MuteURL)
	}
	var b bytes.Buffer
	if err := s.fragments.ExecuteTemplate(&b, "exception-row", row); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`class="exc-cell mono"`, `>BarException</a>`, `<span class="exc-frame">at AttachmentJob.run · AttachmentJob</span>`, ">Mute</button>"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the exception row lacks %q: %s", want, b.String())
		}
	}
}

// n14, n15, n27: the signature page localizes its times, names a missing
// device, and says which version its breakdown counts.
func TestSignaturePageTemplate(t *testing.T) {
	s := newTestServer(t)
	v := &filterView{}
	st := store.SignatureStat{ID: 1, Level: "E", Tag: "Foo", Normalized: "boom", FirstSeen: 1758204120000, LastSeen: 1758204120000}
	p := signaturePage{
		pageData: pageData{Title: "boom"},
		F:        v,
		Head:     signatureHead{F: v, Sig: v.row(st), Name: sigName(st)},
		Subs:     []signatureSubRow{{SignatureSubmission: store.SignatureSubmission{Submission: store.Submission{ID: "NODEV", UploadedAt: 1758204120000}}}},
	}
	var b bytes.Buffer
	if err := s.pages["signature"].ExecuteTemplate(&b, "layout", p); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{
		`<script type="module" src="/static/js/time.js"></script>`,
		`<a href="/submissions/NODEV">Unknown device</a>`,
		"<h2>By line version</h2>",
		`<time datetime="1758204120000" data-local>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the signature page lacks %q", want)
		}
	}
}

// n13: one time format on every page: time.js, local 24-hour with English
// digits, and no page formats a time with the browser's locale any more.
func TestOneTimeFormat(t *testing.T) {
	js, err := os.ReadFile("static/js/time.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), `const MONTHS = ["Jan"`) || strings.Contains(string(js), "toLocale") {
		t.Error("time.js does not format with its own English month names")
	}
	for _, f := range []string{"static/js/submissions.js", "static/js/submission.js", "static/js/upload.js"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "toLocaleString") || !strings.Contains(string(src), `"./time.js"`) {
			t.Errorf("%s formats times itself instead of importing time.js", f)
		}
	}
	res := do(t, newTestServer(t), "GET", "/static/js/time.js", opts{})
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), "javascript") {
		t.Errorf("GET /static/js/time.js = %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
}

// n12, n17, c9: readable text never uses --fg-3, the phone-width nav
// wraps, and native widgets draw in the page's theme — light, dark or
// high contrast since the redesign (task 11.1), set before the first
// paint by theme.js. The name panel in the bar is a panel (task 11.8).
func TestStylesheetFixes(t *testing.T) {
	var css []byte
	for _, f := range []string{"../../design/components.css", "static/app-extra.css"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		css = append(css, b...)
	}
	for _, sel := range []string{".dim ", ".badge-count.zero ", ".meta .v.zero ", ".tl-col .x ", ".tl-max span ", ".tl-empty ", ".n ", ".sections .section-list .count ", ".stats .stat .n.dim "} {
		re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(sel) + `\{[^}]*\}`)
		rule := re.Find(css)
		if rule == nil {
			t.Errorf("no rule for %q", sel)
			continue
		}
		if bytes.Contains(rule, []byte("--fg-3")) || !bytes.Contains(rule, []byte("--fg-2")) {
			t.Errorf("%s is not --fg-2: %s", sel, rule)
		}
	}
	app, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{":root {\n  color-scheme: light;", ":root[data-theme=\"dark\"] {\n  color-scheme: dark;", ":root[data-theme=\"contrast\"] {\n  color-scheme: dark;",
		"@media (max-width: 860px) {\n  .nav { height: auto; flex-wrap: wrap;",
		// only the Log out form melts into the bar; the name panel's form
		// keeps its box, or its fields spill along the bar (task 11.8)
		".nav .nav-end > form { display: contents; }"} {
		if !bytes.Contains(app, []byte(want)) {
			t.Errorf("app.css lacks %q (run make css)", want)
		}
	}
	if bytes.Contains(app, []byte(".nav .nav-end form {")) {
		t.Error("app.css melts every form in the bar's end into it, the name panel's too")
	}
	for _, f := range []string{"templates/layout.html", "templates/login.html"} {
		b, _ := os.ReadFile(f)
		meta, theme, sheet := bytes.Index(b, []byte(`<meta name="color-scheme" content="light dark">`)), bytes.Index(b, []byte(`<script src="/static/js/theme.js"></script>`)), bytes.Index(b, []byte(`<link rel="stylesheet" href="/static/app.css">`))
		if meta < 0 || theme < 0 || sheet < 0 || theme > sheet {
			t.Errorf("%s should declare both colour schemes and load theme.js, blocking, before the stylesheet", f)
		}
	}
}

// c3: a refused write sends the admin back to the page it came from after
// signing in, never to a POST-only route that answers 405.
func TestRefusedWriteReturnsToItsPage(t *testing.T) {
	s := newTestServer(t)
	res := do(t, s, "POST", "/rules", opts{form: url.Values{"name": {"x"}}})
	if res.StatusCode != 303 || res.Header.Get("Location") != "/login?next=%2Frules" {
		t.Errorf("a signed-out rule save = %d → %q", res.StatusCode, res.Header.Get("Location"))
	}
	req := httptest.NewRequest("POST", "/signatures/5/mute", nil)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Current-URL", "http://example.com/signatures/5?range=all")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("HX-Redirect") != "/login?next=%2Fsignatures%2F5%3Frange%3Dall" {
		t.Errorf("a signed-out htmx mute = %d → %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
}

func clip(s string) string {
	if len(s) > 400 {
		return s[:400] + "…"
	}
	return s
}
