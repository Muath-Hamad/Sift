package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The 6.1 / 6.2 acceptance. One corpus — the Android oracle plus the five
// synthetic fixtures — goes through the real pipeline, and every number
// the analysis page prints is reconciled against a SELECT written on its
// own, not against the query under test.

var syntheticFixtures = []string{
	"../../testdata/android/synthetic/anr.txt",
	"../../testdata/android/synthetic/blocked.txt",
	"../../testdata/android/synthetic/crash.txt",
	"../../testdata/android/synthetic/storm-9.txt",
	"../../testdata/android/synthetic/storm-12.txt",
}

// newAnalysisServer is newPipelineServer with the production wiring the
// analysis page needs: the built-in rules and the analyzer.
func newAnalysisServer(t *testing.T) (*Server, *http.Cookie) {
	t.Helper()
	s, c := newPipelineServer(t)
	if _, err := s.deps.DB.SeedRules(context.Background(), analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	return s, c
}

// uploadFile pushes one file through the pipeline and waits for it.
func uploadFile(t *testing.T, s *Server, c *http.Cookie, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body, ctype := multipartUpload(t, "", map[string][]byte{filepath.Base(path): content})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 {
		t.Fatalf("upload %s: %v %+v", path, err, out)
	}
	if out[0].Status != "queued" {
		t.Fatalf("upload %s: %s %s", path, out[0].Status, out[0].Error)
	}
	if sub := waitReady(t, s, out[0].ID); sub.ParseStatus != "ready" {
		t.Fatalf("%s: %s — %s", path, sub.ParseStatus, sub.ParseError)
	}
	return out[0].ID
}

// loadCorpus uploads the oracle and the five synthetic fixtures.
func loadCorpus(t *testing.T, s *Server, c *http.Cookie) []string {
	t.Helper()
	ids := []string{uploadMock(t, s, c)}
	for _, f := range syntheticFixtures {
		ids = append(ids, uploadFile(t, s, c, f))
	}
	return ids
}

func queryRow(t *testing.T, s *Server, dest []any, q string, args ...any) {
	t.Helper()
	if err := s.deps.DB.Reader().QueryRowContext(context.Background(), q, args...).Scan(dest...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// TestAnalysisReconciles is 6.1's acceptance: with the mock and the
// synthetic fixtures loaded, every number on the page agrees with a
// direct SELECT, and the page prints those numbers.
func TestAnalysisReconciles(t *testing.T) {
	s, c := newAnalysisServer(t)
	ids := loadCorpus(t, s, c)
	ctx := context.Background()
	db := s.deps.DB
	f := store.AnalysisFilter{}

	// ---- summary ----
	var wantSubs, wantWith, wantCrash, wantErr, wantExc int64
	queryRow(t, s, []any{&wantSubs, &wantWith, &wantCrash, &wantErr, &wantExc}, `SELECT
		COUNT(*), SUM(CASE WHEN crash_count > 0 THEN 1 ELSE 0 END),
		SUM(crash_count), SUM(error_count), SUM(exception_count)
		FROM submissions WHERE parse_status = 'ready'`)
	if wantSubs != int64(len(ids)) {
		t.Fatalf("only %d of %d submissions are ready", wantSubs, len(ids))
	}
	sum, err := db.Summary(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Submissions != wantSubs || sum.WithCrashes != wantWith || sum.Crashes != wantCrash ||
		sum.Errors != wantErr || sum.Exceptions != wantExc {
		t.Errorf("summary = %+v, want subs=%d with=%d crash=%d err=%d exc=%d",
			sum, wantSubs, wantWith, wantCrash, wantErr, wantExc)
	}
	// the fixtures are chosen to exercise every counter
	if wantCrash == 0 || wantExc == 0 || wantErr == 0 {
		t.Errorf("the corpus should contain crashes, errors and exceptions: %+v", sum)
	}

	// ---- top signatures, by files and by occurrences ----
	for _, byTotal := range []bool{false, true} {
		order := "files DESC, total DESC, id"
		if byTotal {
			order = "total DESC, files DESC, id"
		}
		type row struct {
			id           int64
			files, total int64
		}
		var want []row
		rows, err := db.Reader().QueryContext(ctx, `SELECT g.id, COUNT(*) AS files, SUM(o.count) AS total
			FROM signature_occurrences o JOIN signatures g ON g.id = o.signature_id
			WHERE g.section = 0 AND g.level IN ('W','E') AND g.muted = 0
			GROUP BY g.id ORDER BY `+order)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.files, &r.total); err != nil {
				t.Fatal(err)
			}
			want = append(want, r)
		}
		rows.Close()

		q := store.SignatureQuery{Levels: "WE", Section: 0, Limit: sigPageSize}
		if byTotal {
			q.Sort = store.Sort{Key: "total"} // "by occurrences" (12.4)
		}
		got, more, err := db.TopSignatures(ctx, f, q)
		if err != nil {
			t.Fatal(err)
		}
		if more {
			t.Fatalf("the corpus should fit on one page")
		}
		if len(got) != len(want) {
			t.Fatalf("top signatures (byTotal=%v): %d rows, want %d", byTotal, len(got), len(want))
		}
		for i := range got {
			if got[i].ID != want[i].id || got[i].Files != want[i].files || got[i].Total != want[i].total {
				t.Errorf("top signature %d (byTotal=%v) = id %d %d/%d, want id %d %d/%d",
					i, byTotal, got[i].ID, got[i].Files, got[i].Total, want[i].id, want[i].files, want[i].total)
			}
		}
	}

	// The storm fixtures put "Disconnected. Reconnecting in <dur>." in
	// two files: storm-9 nine times, storm-12 twelve.
	top, _, err := db.TopSignatures(ctx, f, store.SignatureQuery{Levels: "WE", Limit: sigPageSize})
	if err != nil {
		t.Fatal(err)
	}
	if len(top) == 0 || top[0].Tag != "SignalWebSocket" || top[0].Files != 2 || top[0].Total != 21 {
		t.Errorf("top signature = %+v, want SignalWebSocket in 2 files, 21 occurrences", top[0])
	}

	// ---- exceptions ----
	var wantExcRows int64
	queryRow(t, s, []any{&wantExcRows}, `SELECT COUNT(*) FROM signatures WHERE is_exception = 1 AND muted = 0 AND file_count > 0`)
	exc, _, err := db.TopSignatures(ctx, f, store.SignatureQuery{Section: store.SectionAny, Exceptions: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(exc)) != wantExcRows {
		t.Errorf("exceptions = %d rows, want %d", len(exc), wantExcRows)
	}
	for _, e := range exc {
		if !e.IsException {
			t.Errorf("exception list contains a non-exception: %+v", e)
		}
	}

	// ---- tags ----
	tags, err := db.TopTags(ctx, f, tagLimit)
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range tags {
		var files, total int64
		queryRow(t, s, []any{&files, &total}, `SELECT COUNT(DISTINCT o.submission_id), SUM(o.count)
			FROM signature_occurrences o JOIN signatures g ON g.id = o.signature_id
			WHERE g.tag = ? AND g.muted = 0`, tag.Tag)
		if tag.Files != files || tag.Total != total {
			t.Errorf("tag %s = %d/%d, want %d/%d", tag.Tag, tag.Files, tag.Total, files, total)
		}
		if tag.Tag == "" {
			t.Error("the tags panel should not list the empty tag")
		}
	}

	// ---- version table ----
	versions, err := db.VersionTable(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions[0].Version != "5.24.7.40" || versions[0].Submissions != wantSubs {
		t.Fatalf("version table = %+v, want one 5.24.7.40 row over %d submissions", versions, wantSubs)
	}
	if versions[0].Crashes != wantCrash || versions[0].Errors != wantErr || versions[0].Exceptions != wantExc {
		t.Errorf("version row = %+v, want the summary's counters", versions[0])
	}

	// ---- and the page prints them ----
	body := readBody(do(t, s, "GET", "/analysis", opts{cookie: c}))
	for _, want := range []string{
		fmt.Sprintf(`<span class="n">%d</span><span class="l">submissions</span>`, sum.Submissions),
		fmt.Sprintf(`<span class="n">%d</span><span class="l">with crashes</span>`, sum.WithCrashes),
		fmt.Sprintf(`<span class="n">%d</span><span class="l">crashes</span>`, sum.Crashes),
		fmt.Sprintf(`<span class="n">%d</span><span class="l">errors</span>`, sum.Errors),
		fmt.Sprintf(`<span class="n">%d</span><span class="l">exceptions</span>`, sum.Exceptions),
		fmt.Sprintf(`<span class="count">%d submissions</span>`, sum.Submissions),
		`<h2>Recurring problems</h2>`,
		`<h2>Exceptions</h2>`,
		`<h2>Tags</h2>`,
		`<h2>By version</h2>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the analysis page does not contain %q", want)
		}
	}
	if n := strings.Count(body, `data-signature="`); n != len(top)+len(exc) {
		t.Errorf("the page shows %d signature rows, want %d recurring + %d exceptions", n, len(top), len(exc))
	}
	for _, sig := range top {
		if !strings.Contains(body, fmt.Sprintf(`href="/signatures/%d"`, sig.ID)) {
			t.Errorf("no link to signature %d", sig.ID)
		}
	}
	// levels below W are not "problems" (§14) and must not be in the
	// recurring list; the exceptions list is not level-filtered, so the
	// oracle's RateLimit trace, which the fork logs at I, is listed there
	recurring := body[:strings.Index(body, "<h2>Exceptions</h2>")]
	if strings.Contains(recurring, `class="lvl-cell lvl-I"`) || strings.Contains(recurring, `class="lvl-cell lvl-D"`) {
		t.Error("the recurring list shows a level below W")
	}
	var rateLimit int64
	queryRow(t, s, []any{&rateLimit}, `SELECT id FROM signatures WHERE is_exception = 1 AND level = 'I' AND normalized LIKE 'exc: %RateLimitException%'`)
	if !strings.Contains(body, fmt.Sprintf(`data-signature="%d"`, rateLimit)) {
		t.Error("the exceptions list leaves out the I-level exception")
	}
}

// TestAnalysisFilters is 6.2's acceptance for the filter bar: every
// parameter narrows the page, and the URL round-trips it.
func TestAnalysisFilters(t *testing.T) {
	s, c := newAnalysisServer(t)
	loadCorpus(t, s, c)

	rows := func(query string) (int, string) {
		t.Helper()
		body := readBody(do(t, s, "GET", "/analysis"+query, opts{cookie: c}))
		return strings.Count(body, `data-signature="`), body
	}
	base, baseBody := rows("")
	if base == 0 {
		t.Fatal("the unfiltered page shows no signatures")
	}
	// the selects offer what the corpus actually contains
	for _, want := range []string{
		`<option value="android"`, `<option value="5.24.7.40"`, `<option value="13"`, `<option value="SM-G988B"`,
	} {
		if !strings.Contains(baseBody, want) {
			t.Errorf("the filter bar does not offer %s", want)
		}
	}

	// A matching value keeps the page; a non-matching one empties it.
	for _, tc := range []struct{ name, keep, drop string }{
		{"platform", "?platform=android", "?platform=ios"},
		{"version", "?version=5.24.7.40", "?version=9.9.9"},
		{"os", "?os=13", "?os=99"},
		{"device", "?device=SM-G988B", "?device=Nokia+3310"},
		{"range", "?range=7d", "?from=2001-01-01&to=2001-01-02"},
	} {
		if n, _ := rows(tc.keep); n != base {
			t.Errorf("%s: %s shows %d rows, want the unfiltered %d", tc.name, tc.keep, n, base)
		}
		n, body := rows(tc.drop)
		if n != 0 {
			t.Errorf("%s: %s shows %d rows, want none", tc.name, tc.drop, n)
		}
		if !strings.Contains(body, "No recurring problems match these filters.") {
			t.Errorf("%s: %s does not say why it is empty", tc.name, tc.drop)
		}
		if !strings.Contains(body, `<span class="count">0 submissions</span>`) {
			t.Errorf("%s: %s does not count zero submissions", tc.name, tc.drop)
		}
	}

	// The filters round-trip: they come back selected, and every link on
	// the page carries them on.
	body := readBody(do(t, s, "GET", "/analysis?platform=android&version=5.24.7.40&os=13&device=SM-G988B&range=90d&show_muted=1", opts{cookie: c}))
	for _, want := range []string{
		`<option value="android" selected>`, `<option value="5.24.7.40" selected>`,
		`<option value="13" selected>`, `<option value="SM-G988B" selected>`,
		`<option value="90d" selected>`, `name="show_muted" value="1" checked`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the filter bar lost %s", want)
		}
	}
	for _, href := range hrefs(body, `/signatures/`) {
		q := href[strings.Index(href, "?")+1:]
		for _, want := range []string{"platform=android", "version=5.24.7.40", "os=13", "device=SM-G988B", "range=90d", "show_muted=1"} {
			if !strings.Contains(q, want) {
				t.Errorf("signature link %s does not carry %s", href, want)
			}
		}
	}

	// Clicking a version row filters everything, and clicking the one
	// already selected clears it again.
	verHref := ""
	for _, h := range hrefs(baseBody, "/analysis") {
		if strings.Contains(h, "version=5.24.7.40") {
			verHref = h
		}
	}
	if verHref == "" {
		t.Fatal("the version table has no link that filters by version")
	}
	if n, vb := rows(strings.TrimPrefix(verHref, "/analysis")); n != base {
		t.Errorf("following the version link shows %d rows, want %d", n, base)
	} else if !strings.Contains(vb, `<option value="5.24.7.40" selected>`) {
		t.Error("following the version link does not select that version in the filter bar")
	}
	cleared := false
	for _, h := range hrefs(readBody(do(t, s, "GET", verHref, opts{cookie: c})), "/analysis") {
		if !strings.Contains(h, "version=") {
			cleared = true
		}
	}
	if !cleared {
		t.Error("the selected version row does not offer a way to clear the filter")
	}

	// The fragment route answers the same rows as the page.
	frag := readBody(do(t, s, "GET", "/analysis/signatures", opts{cookie: c, htmx: true}))
	if n := strings.Count(frag, `data-signature="`); n == 0 {
		t.Error("the signatures fragment is empty")
	}
	if !strings.HasPrefix(strings.TrimSpace(frag), `<div class="block" id="signatures-list"`) {
		t.Errorf("the signatures fragment is not the swappable block: %.80s", frag)
	}
	// sort=total reorders it
	byFiles := readBody(do(t, s, "GET", "/analysis/signatures", opts{cookie: c, htmx: true}))
	byTotal := readBody(do(t, s, "GET", "/analysis/signatures?sort=total", opts{cookie: c, htmx: true}))
	if sigOrder(byFiles) == "" || sigOrder(byTotal) == "" {
		t.Fatal("could not read the signature order out of the fragment")
	}
	if len(sigOrder(byFiles)) != len(sigOrder(byTotal)) {
		t.Errorf("the two sorts show different row counts: %q vs %q", sigOrder(byFiles), sigOrder(byTotal))
	}
}

var hrefRe = regexp.MustCompile(`href="([^"]+)"`)

func hrefs(body, prefix string) []string {
	var out []string
	for _, m := range hrefRe.FindAllStringSubmatch(body, -1) {
		if strings.HasPrefix(m[1], prefix) {
			out = append(out, html.UnescapeString(m[1]))
		}
	}
	return out
}

var sigIDRe = regexp.MustCompile(`data-signature="(\d+)"`)

func sigOrder(body string) string {
	var ids []string
	for _, m := range sigIDRe.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	return strings.Join(ids, ",")
}

// TestSignaturePage is the rest of 6.1 and 6.2: the breakdowns, the
// submissions list, and the "Open at line N" link that lands in the
// viewer with the search pre-filled.
func TestSignaturePage(t *testing.T) {
	s, c := newAnalysisServer(t)
	loadCorpus(t, s, c)
	ctx := context.Background()
	db := s.deps.DB

	// the mock's W exception: the fork's ProGuard tag "p", first line 924
	var id int64
	queryRow(t, s, []any{&id}, `SELECT id FROM signatures WHERE tag = 'p' AND level = 'W' AND is_exception = 1`)

	body := readBody(do(t, s, "GET", fmt.Sprintf("/signatures/%d", id), opts{cookie: c}))
	for _, want := range []string{
		"<h1>NonSuccessfulResponseCodeException</h1>", // the class, not the ProGuard tag "p" (8.22)
		`<dt>Tag</dt><dd class="mono">p</dd>`,
		`<span class="badge badge-lvl-W">W</span>`,
		`<span class="badge badge-sev-medium">medium</span>`,
		"<dt>Sample</dt>", "<dt>Normalized</dt>", "<dt>Kind</dt>",
		"exception",
		"<h2>By line version</h2>", "<h2>By device</h2>", `<button class="th-sort" type="button" data-sort="ver">Line version`, // a header that sorts the table (12.4)
		`<script type="module" src="/static/js/time.js"></script>`, // times in the browser's zone (8.22)
		"Open at line 924",
		`placeholder="Note (why muted)"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the signature page does not contain %q", want)
		}
	}

	// the breakdowns agree with SELECTs
	vers, err := db.SignatureByVersion(ctx, id, store.AnalysisFilter{})
	if err != nil {
		t.Fatal(err)
	}
	// "By version" is the version that wrote the line, which in this log
	// updated from 5.24.7.37 to 5.24.7.40 after the trace
	if len(vers) != 1 || vers[0].Version != "5.24.7.37" || vers[0].Files != 1 || vers[0].Total != 1 {
		t.Errorf("by version = %+v", vers)
	}
	devs, err := db.SignatureByDevice(ctx, id, store.AnalysisFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 || devs[0].Device != "samsung SM-G988B" || devs[0].OSVersion != "13" || devs[0].Files != 1 {
		t.Errorf("by device = %+v", devs)
	}

	// "Open at line N" carries the line and the search (6.2)
	open := ""
	for _, h := range hrefs(body, "/submissions/") {
		if strings.Contains(h, "line=") {
			open = h
		}
	}
	if open == "" {
		t.Fatal("no 'Open at line' link on the signature page")
	}
	u, err := url.Parse(open)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("line"); got != "924" {
		t.Errorf("the open link points at line %q, want 924", got)
	}
	// a one-letter ProGuard tag is no search term; the sample's first line
	// carries this report's JOB:: id, which no other report contains, so
	// the exception's class is pre-filled instead — literal in every
	// occurrence's stack (searchFor, 8.22)
	if got := u.Query().Get("q"); got != "org.whispersystems.signalservice.api.push.exceptions.NonSuccessfulResponseCodeException" {
		t.Errorf("the open link pre-fills the search with %q, want the exception class", got)
	}
	if got := u.Query().Get("tab"); got != "log" {
		t.Errorf("the open link opens tab %q, want log", got)
	}
	// and that URL really is a submission page
	if res := do(t, s, "GET", open, opts{cookie: c}); res.StatusCode != 200 {
		t.Errorf("following the open link = %d", res.StatusCode)
	}

	// a LOGCAT signature opens the logcat tab instead
	var logcatID int64
	queryRow(t, s, []any{&logcatID}, `SELECT id FROM signatures WHERE section = 1 AND tag = 'BiometricPromptCompat' LIMIT 1`)
	lbody := readBody(do(t, s, "GET", fmt.Sprintf("/signatures/%d", logcatID), opts{cookie: c}))
	found := false
	for _, h := range hrefs(lbody, "/submissions/") {
		if strings.Contains(h, "tab=logcat") && strings.Contains(h, "line=") {
			found = true
		}
	}
	if !found {
		t.Error("a LOGCAT signature's open link does not point at the logcat tab")
	}

	// unknown ids are sentences, not stack traces
	for _, path := range []string{"/signatures/999999", "/signatures/abc"} {
		res := do(t, s, "GET", path, opts{cookie: c})
		if res.StatusCode != 404 {
			t.Errorf("GET %s = %d, want 404", path, res.StatusCode)
		}
		if b := readBody(res); !strings.Contains(b, "There is no signature with that id.") {
			t.Errorf("GET %s said %q", path, b)
		}
	}
}

// TestSignatureMute is the mute half of 5.6: the flag is set, the row
// answers with itself, muted signatures leave the top lists, and nothing
// is deleted.
func TestSignatureMute(t *testing.T) {
	s, c := newAnalysisServer(t)
	loadCorpus(t, s, c)
	ctx := context.Background()
	db := s.deps.DB

	var id int64
	queryRow(t, s, []any{&id}, `SELECT id FROM signatures WHERE tag = 'SignalWebSocket' AND level = 'W' AND section = 0 ORDER BY id LIMIT 1`)
	before := signatureRowCount(t, s)

	// mute from a top-list row, with "show muted" off: the row leaves
	res := do(t, s, "POST", fmt.Sprintf("/signatures/%d/mute", id), opts{cookie: c, htmx: true})
	if res.StatusCode != 200 {
		t.Fatalf("mute = %d", res.StatusCode)
	}
	if res.Header.Get("HX-Trigger") != "signature-updated" {
		t.Errorf("mute did not trigger signature-updated: %q", res.Header.Get("HX-Trigger"))
	}
	if b := readBody(res); strings.TrimSpace(b) != "" {
		t.Errorf("a muted row that no longer belongs in the list should swap to nothing, got %q", b)
	}
	var muted int
	var note string
	queryRow(t, s, []any{&muted, &note}, `SELECT muted, COALESCE(muted_note,'') FROM signatures WHERE id = ?`, id)
	if muted != 1 {
		t.Fatal("the signature was not muted")
	}

	body := readBody(do(t, s, "GET", "/analysis", opts{cookie: c}))
	if strings.Contains(body, fmt.Sprintf(`data-signature="%d"`, id)) {
		t.Error("a muted signature is still in the default top list")
	}
	shown := readBody(do(t, s, "GET", "/analysis?show_muted=1", opts{cookie: c}))
	if !strings.Contains(shown, fmt.Sprintf(`data-signature="%d"`, id)) {
		t.Error("show_muted does not bring the muted signature back")
	}
	if !strings.Contains(shown, `<tr class="muted-row show-actions"`) {
		t.Error("the muted row is not dimmed")
	}
	if !strings.Contains(shown, "Unmute") {
		t.Error("the muted row offers no way back")
	}

	// nothing was deleted (§8.5)
	if after := signatureRowCount(t, s); after != before {
		t.Errorf("muting changed the number of signature rows: %d -> %d", before, after)
	}

	// unmute, then mute again from the signature page with a note
	if res := do(t, s, "POST", fmt.Sprintf("/signatures/%d/unmute", id), opts{cookie: c, htmx: true}); res.StatusCode != 200 {
		t.Fatalf("unmute = %d", res.StatusCode)
	}
	res = do(t, s, "POST", fmt.Sprintf("/signatures/%d/mute?from=signature", id), opts{
		cookie: c, htmx: true, form: url.Values{"note": {"Known reconnect storm"}},
	})
	head := readBody(res)
	if res.StatusCode != 200 || !strings.Contains(head, `id="signature-head"`) {
		t.Fatalf("mute from the signature page = %d: %.200s", res.StatusCode, head)
	}
	for _, want := range []string{`<h1 class="dim">`, `badge-muted">muted<`, "Known reconnect storm", "Unmute"} {
		if !strings.Contains(head, want) {
			t.Errorf("the muted head does not contain %q", want)
		}
	}
	queryRow(t, s, []any{&muted, &note}, `SELECT muted, COALESCE(muted_note,'') FROM signatures WHERE id = ?`, id)
	if muted != 1 || note != "Known reconnect storm" {
		t.Errorf("stored mute = %d %q", muted, note)
	}

	// the signature page itself shows the muted state
	page := readBody(do(t, s, "GET", fmt.Sprintf("/signatures/%d", id), opts{cookie: c}))
	if !strings.Contains(page, "Known reconnect storm") || !strings.Contains(page, "Unmute") {
		t.Error("the signature page does not show that it is muted")
	}

	// unmute clears the note and puts the row back
	if res := do(t, s, "POST", fmt.Sprintf("/signatures/%d/unmute?from=signature", id), opts{cookie: c, htmx: true}); res.StatusCode != 200 {
		t.Fatalf("unmute = %d", res.StatusCode)
	}
	queryRow(t, s, []any{&muted, &note}, `SELECT muted, COALESCE(muted_note,'') FROM signatures WHERE id = ?`, id)
	if muted != 0 || note != "" {
		t.Errorf("after unmute: muted=%d note=%q", muted, note)
	}
	if !strings.Contains(readBody(do(t, s, "GET", "/analysis", opts{cookie: c})), fmt.Sprintf(`data-signature="%d"`, id)) {
		t.Error("the unmuted signature did not come back")
	}
	if _, err := db.SignatureStatFor(ctx, id, store.AnalysisFilter{}); err != nil {
		t.Errorf("the signature row is gone: %v", err)
	}

	// unknown id and missing CSRF
	if res := do(t, s, "POST", "/signatures/999999/mute", opts{cookie: c, htmx: true}); res.StatusCode != 404 {
		t.Errorf("muting an unknown signature = %d", res.StatusCode)
	}
	if res := do(t, s, "POST", fmt.Sprintf("/signatures/%d/mute", id), opts{cookie: c}); res.StatusCode < 400 {
		t.Errorf("a plain POST with no CSRF token was accepted: %d", res.StatusCode)
	}
	if res := do(t, s, "POST", fmt.Sprintf("/signatures/%d/mute", id), opts{htmx: true}); res.StatusCode != 401 && res.StatusCode != 303 {
		t.Errorf("muting without a session = %d", res.StatusCode)
	}
}

func signatureRowCount(t *testing.T, s *Server) int64 {
	t.Helper()
	var n int64
	queryRow(t, s, []any{&n}, `SELECT COUNT(*) FROM signatures`)
	return n
}

// TestAnalysisSignatureLevelsParameter covers §14's "separate all-levels
// list for pure recurrence": the level set is a URL parameter, and the
// default is warnings and errors.
func TestAnalysisSignatureLevelsParameter(t *testing.T) {
	s, c := newAnalysisServer(t)
	loadCorpus(t, s, c)

	def := readBody(do(t, s, "GET", "/analysis/signatures", opts{cookie: c, htmx: true}))
	all := readBody(do(t, s, "GET", "/analysis/signatures?levels=", opts{cookie: c, htmx: true}))
	logcat := readBody(do(t, s, "GET", "/analysis/signatures?section=logcat", opts{cookie: c, htmx: true}))

	nDef, nAll := strings.Count(def, `data-signature="`), strings.Count(all, `data-signature="`)
	if nAll <= nDef {
		t.Errorf("levels= should widen the list: %d rows vs the default %d", nAll, nDef)
	}
	if strings.Contains(def, `lvl-cell lvl-I`) {
		t.Error("the default list shows I lines")
	}
	if !strings.Contains(all, `lvl-cell lvl-I`) {
		t.Error("the all-levels list shows no I lines")
	}
	if strings.Count(logcat, `data-signature="`) == 0 {
		t.Error("section=logcat lists nothing")
	}

	// The all-levels list overflows one page, so the pager appears and
	// page 2 is a different set of rows.
	if nAll != sigPageSize {
		t.Fatalf("the all-levels list has %d rows; this test needs a full page of %d", nAll, sigPageSize)
	}
	if !strings.Contains(all, `class="pager"`) || !strings.Contains(all, "Next") {
		t.Fatal("a full page of signatures offers no way to the next one")
	}
	next := readBody(do(t, s, "GET", "/analysis/signatures?levels=&page=2", opts{cookie: c, htmx: true}))
	if !strings.Contains(next, "Previous") || !strings.Contains(next, "Page 2") {
		t.Error("page 2 does not offer a way back")
	}
	if sigOrder(next) == sigOrder(all) || strings.Count(next, `data-signature="`) == 0 {
		t.Errorf("page 2 shows the same rows as page 1: %q", sigOrder(next))
	}
	// and the page parameter round-trips through the whole page
	if !strings.Contains(readBody(do(t, s, "GET", "/analysis?levels=&page=2", opts{cookie: c})), "Page 2") {
		t.Error("the analysis page does not honour ?page=2")
	}
}

// TestAnalysisSpansPlatforms is 5.3i's cross-check: with one Android and
// one iOS submission loaded, the analysis page's top-signature lists hold
// both, each signature belongs to one file, and the totals add up to the
// two entry counts — nothing is counted twice. The platform filter then
// splits them cleanly.
func TestAnalysisSpansPlatforms(t *testing.T) {
	s, c := newAnalysisServer(t)
	androidID := uploadMock(t, s, c)
	iosID := uploadFile(t, s, c, "../../testdata/ios/mock-submission.zip")

	body := readBody(do(t, s, "GET", "/analysis", opts{cookie: c}))
	for _, want := range []string{"GCM reregistration failed", "FullTextSearchFinder"} {
		if !strings.Contains(body, want) {
			t.Errorf("the analysis page does not list a %s signature", want)
		}
	}

	android, _ := s.deps.DB.GetSubmission(context.Background(), androidID)
	iosSub, _ := s.deps.DB.GetSubmission(context.Background(), iosID)
	var sumTotal, sigs, occ, multi int64
	queryRow(t, s, []any{&sumTotal}, `SELECT COALESCE(SUM(total_count),0) FROM signatures`)
	queryRow(t, s, []any{&sigs}, `SELECT COUNT(*) FROM signatures`)
	queryRow(t, s, []any{&occ}, `SELECT COUNT(*) FROM signature_occurrences`)
	queryRow(t, s, []any{&multi}, `SELECT COUNT(*) FROM signatures WHERE file_count != 1`)
	if sumTotal != android.EntryCount+iosSub.EntryCount {
		t.Errorf("sum of total_count = %d, want the %d + %d entries", sumTotal, android.EntryCount, iosSub.EntryCount)
	}
	if occ != sigs || multi != 0 {
		t.Errorf("signatures %d, occurrences %d, in more than one file %d", sigs, occ, multi)
	}

	onlyIOS := readBody(do(t, s, "GET", "/analysis?platform=ios", opts{cookie: c}))
	onlyAndroid := readBody(do(t, s, "GET", "/analysis?platform=android", opts{cookie: c}))
	if !strings.Contains(onlyIOS, "FullTextSearchFinder") || strings.Contains(onlyIOS, "GCM reregistration failed") {
		t.Error("platform=ios does not show exactly the iOS signatures")
	}
	if !strings.Contains(onlyAndroid, "GCM reregistration failed") || strings.Contains(onlyAndroid, "FullTextSearchFinder") {
		t.Error("platform=android does not show exactly the Android signatures")
	}
}
