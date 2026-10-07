package web

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Task 12.5: the analysis tiles say what they count and open the reports
// behind them, and each event's line.

// newDrillServer is newAnalysisServer with a hand on the configuration.
func newDrillServer(t *testing.T, mutate func(*config.Config)) (*Server, *http.Cookie) {
	t.Helper()
	s, c := newPipelineServerWith(t, mutate)
	if _, err := s.deps.DB.SeedRules(context.Background(), analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	return s, c
}

// TestDrillDownListsWhatTheTilesCount is the acceptance: with the mock and
// the synthetic fixtures, each tile links to a list whose reports are the
// With crashes number and whose events are the Crashes, Errors and
// Exceptions numbers, and every event links to its own line, in the log
// it is in.
func TestDrillDownListsWhatTheTilesCount(t *testing.T) {
	s, c := newAnalysisServer(t)
	loadCorpus(t, s, c)
	ctx := context.Background()
	sum, err := s.deps.DB.Summary(ctx, store.AnalysisFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.WithCrashes == 0 || sum.Errors == 0 || sum.Exceptions == 0 {
		t.Fatalf("the corpus should have crashes, errors and exceptions: %+v", sum)
	}

	page := readBody(do(t, s, "GET", "/analysis", opts{cookie: c}))
	for _, kind := range []string{"crash", "error", "exception"} {
		if !strings.Contains(page, `href="/analysis/events?kind=`+kind+`"`) {
			t.Errorf("no tile on the analysis page links to the %s list", kind)
		}
	}

	for _, k := range []struct {
		kind    string
		reports int64 // -1: no tile counts them
		events  int64
		title   string
	}{
		{"crash", sum.WithCrashes, sum.Crashes, "Crashes and ANRs"},
		{"error", -1, sum.Errors, "Errors"},
		{"exception", -1, sum.Exceptions, "Exceptions"},
	} {
		res := do(t, s, "GET", "/analysis/events?kind="+k.kind, opts{cookie: c})
		body := readBody(res)
		if res.StatusCode != 200 {
			t.Fatalf("GET /analysis/events?kind=%s = %d %s", k.kind, res.StatusCode, clip(body))
		}
		reports := int64(strings.Count(body, `data-report="`))
		events := int64(strings.Count(body, `<li class="drill-event`))
		if k.reports >= 0 && reports != k.reports {
			t.Errorf("%s: the list shows %d reports, the With crashes tile says %d", k.kind, reports, k.reports)
		}
		if events != k.events {
			t.Errorf("%s: the list shows %d events, the tile says %d", k.kind, events, k.events)
		}
		for _, want := range []string{"<title>" + k.title + " · Sift</title>", "<h1>" + k.title + "</h1>", `<p class="subtitle">Every report under these filters`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the page lacks %s", k.kind, want)
			}
		}
		count := fmt.Sprintf(`<span class="count" id="drill-count">%d %s · %d `, reports, pluralize(int(reports), "report", "reports"), events)
		if !strings.Contains(body, count) {
			t.Errorf("%s: the page does not say %q", k.kind, count)
		}

		// every event links to its line, in the log it is in
		rows, err := s.deps.DB.Reader().QueryContext(ctx, `SELECT submission_id, section, line_start FROM events WHERE kind IN (`+
			"'"+strings.Join(store.TileKinds(k.kind), "','")+"'"+`)`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id string
			var section int
			var line int64
			if err := rows.Scan(&id, &section, &line); err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf(`href="/submissions/%s?line=%d"`, id, line)
			if section == 1 {
				want = fmt.Sprintf(`href="/submissions/%s?line=%d&amp;tab=logcat"`, id, line)
			}
			if line == 0 {
				continue
			}
			if !strings.Contains(body, want+` title="Open the report`) || !strings.Contains(body, fmt.Sprintf(">Go to line %d<svg", line)) {
				t.Errorf("%s: no Go to line link %s", k.kind, want)
			}
		}
		rows.Close()
	}
	// the ANR is on logcat, so its link opens the Logcat tab
	if body := readBody(do(t, s, "GET", "/analysis/events?kind=crash", opts{cookie: c})); !strings.Contains(body, "tab=logcat") || !strings.Contains(body, "ANR") {
		t.Error("the crash list has no ANR opening on the Logcat tab")
	}
}

// TestDrillDownParameters: the analysis filter narrows the list, its chips
// stay on the page, the way back keeps it, an unknown kind is the crashes,
// paging walks every report, a report with more events than shown points
// at its Events tab, and an empty list says why.
func TestDrillDownParameters(t *testing.T) {
	s, c := newAnalysisServer(t)
	loadCorpus(t, s, c)
	get := func(q string) string {
		t.Helper()
		res := do(t, s, "GET", "/analysis/events"+q, opts{cookie: c})
		body := readBody(res)
		if res.StatusCode != 200 {
			t.Fatalf("GET /analysis/events%s = %d %s", q, res.StatusCode, clip(body))
		}
		return body
	}
	reports := func(body string) int { return strings.Count(body, `data-report="`) }
	all := reports(get("?kind=error"))
	if all < 2 {
		t.Fatalf("the corpus has %d reports with errors; the paging below needs two", all)
	}

	// no kind, or one that is not a tile, lists the crashes
	for _, q := range []string{"", "?kind=nonsense", "?kind=blocked"} {
		if body := get(q); !strings.Contains(body, "<h1>Crashes and ANRs</h1>") || !strings.Contains(body, `name="kind" value="crash"`) {
			t.Errorf("GET /analysis/events%s is not the crash list", q)
		}
	}

	// the filter narrows; an empty list says why and how to widen it
	for _, q := range []string{"?kind=error&platform=android", "?kind=error&version=5.24.7.40", "?kind=error&os=13", "?kind=error&device=SM-G988B", "?kind=error&range=all"} {
		if n := reports(get(q)); n != all {
			t.Errorf("%s lists %d reports, want every one of the %d", q, n, all)
		}
	}
	for _, q := range []string{"?kind=error&platform=ios", "?kind=error&version=9.9.9", "?kind=error&os=99", "?kind=error&device=Nokia", "?kind=error&from=2001-01-01&to=2001-01-02"} {
		body := get(q)
		if reports(body) != 0 || !strings.Contains(body, "No reports with errors match these filters.") ||
			!strings.Contains(body, `href="/analysis/events?kind=error&amp;range=all">Clear filters</a>`) {
			t.Errorf("%s does not say it is empty and offer to clear: %s", q, clip(body))
		}
	}

	// chips link to this page without their filter; the way back keeps them
	body := get("?kind=exception&platform=android&version=5.24.7.40&show_muted=1")
	for _, want := range []string{
		`href="/analysis/events?kind=exception&amp;show_muted=1&amp;version=5.24.7.40" title="Remove this filter">Platform: <strong>Android</strong>`,
		`<a class="back" href="/analysis?platform=android&amp;show_muted=1&amp;version=5.24.7.40">`,
		`<input type="hidden" name="show_muted" value="1">`,
		`<option value="android" selected>`,
		`href="/analysis/events?kind=exception&amp;platform=android&amp;show_muted=1" title="Remove this filter">Version: <strong>5.24.7.40</strong>`,
		`href="/analysis/events?kind=error&amp;platform=android&amp;show_muted=1&amp;version=5.24.7.40">Errors</a>`,
		`href="/analysis/events?kind=exception&amp;platform=android&amp;show_muted=1&amp;version=5.24.7.40" aria-current="page">Exceptions</a>`,
		`<a class="btn btn-quiet btn-sm" href="/analysis/events?kind=exception">Clear all</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the filtered list lacks %s", want)
		}
	}
	if strings.Contains(body, "Muted: <strong>") || strings.Contains(body, `name="show_muted" value="1" checked`) {
		t.Error("the list offers Show muted, which changes nothing it counts")
	}

	// paging: one report a page walks them all, and says where it is
	defer func(n int) { drillPageSize = n }(drillPageSize)
	drillPageSize = 1
	seen := map[string]bool{}
	for p := 1; p <= all; p++ {
		body := get(fmt.Sprintf("?kind=error&page=%d", p))
		ids := regexp.MustCompile(`data-report="([^"]+)"`).FindAllStringSubmatch(body, -1)
		if len(ids) != 1 {
			t.Fatalf("page %d lists %d reports, want 1", p, len(ids))
		}
		seen[ids[0][1]] = true
		if want := fmt.Sprintf("Reports %d–%d of %d", p, p, all); !strings.Contains(body, want) {
			t.Errorf("page %d does not say %q", p, want)
		}
		if hasPrev := strings.Contains(body, `rel="prev"`); hasPrev != (p > 1) {
			t.Errorf("page %d: Previous shown = %v", p, hasPrev)
		}
		if hasNext := strings.Contains(body, `rel="next"`); hasNext != (p < all) {
			t.Errorf("page %d: Next shown = %v", p, hasNext)
		}
	}
	if len(seen) != all {
		t.Errorf("the pages showed %d different reports, want %d", len(seen), all)
	}
	if body := get(fmt.Sprintf("?kind=error&page=%d", all+5)); !strings.Contains(body, "This page is past the last report.") || !strings.Contains(body, `href="/analysis/events?kind=error">First page</a>`) {
		t.Errorf("a page past the end does not say so: %s", clip(body))
	}
	drillPageSize = 20

	// a report with more events than shown points at its Events tab
	defer func(n int) { drillPerReport = n }(drillPerReport)
	drillPerReport = 1
	body = get("?kind=error")
	if !strings.Contains(body, "more errors: see every one in the report") && !strings.Contains(body, "more error: see every one in the report") {
		t.Errorf("no report says it has more errors than shown")
	}
	if !strings.Contains(body, "?tab=events&amp;show_dismissed=1&amp;show_muted=1") {
		t.Error("the more-events link does not open the Events tab with everything shown")
	}
}

// TestDrillDownNothingAtAll: with no reports, the list says so and leads
// back to Analysis.
func TestDrillDownNothingAtAll(t *testing.T) {
	s, c := newAnalysisServer(t)
	body := readBody(do(t, s, "GET", "/analysis/events?kind=crash&range=all", opts{cookie: c}))
	if !strings.Contains(body, "None of the reports has any crashes or ANRs.") || !strings.Contains(body, `href="/analysis?range=all">Back to Analysis</a>`) ||
		!strings.Contains(body, `<span class="count" id="drill-count">0 reports · 0 crashes and ANRs</span>`) {
		t.Errorf("the empty list = %s", clip(body))
	}
}

// TestDrillDownFailsInASentence: a query that fails reaches the reader as
// a sentence, never the database's words.
func TestDrillDownFailsInASentence(t *testing.T) {
	s := newTestServer(t)
	c := login(t, s)
	if _, err := s.deps.DB.Writer().Exec(`DROP TABLE events`); err != nil {
		t.Fatal(err)
	}
	res := do(t, s, "GET", "/analysis/events?kind=crash", opts{cookie: c})
	body := readBody(res)
	if res.StatusCode != 500 || !strings.Contains(body, "Could not list the reports behind this number.") || strings.Contains(body, "no such table") {
		t.Errorf("GET /analysis/events without the events table = %d %s", res.StatusCode, clip(body))
	}
}

// TestDrillDownReadsAsAViewer: the list is read like /analysis — signed out
// it asks for the sign-in under the admin gate, and a viewer reads it
// under the open and password gates.
func TestDrillDownReadsAsAViewer(t *testing.T) {
	s, _ := newDrillServer(t, nil)
	if res := do(t, s, "GET", "/analysis/events?kind=crash", opts{}); res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), "/login?next=") {
		t.Errorf("signed-out GET under the admin gate = %d %s", res.StatusCode, res.Header.Get("Location"))
	}

	open, admin := newDrillServer(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	uploadFile(t, open, admin, "../../testdata/android/synthetic/crash.txt")
	res := do(t, open, "GET", "/analysis/events?kind=crash", opts{})
	body := readBody(res)
	if res.StatusCode != 200 || strings.Count(body, `data-report="`) != 1 || !strings.Contains(body, ">Go to line ") {
		t.Errorf("an anonymous reader under the open gate = %d %s", res.StatusCode, clip(body))
	}
	if strings.Contains(body, `href="/rules"`) || strings.Contains(body, `hx-post=`) {
		t.Error("a viewer's drill-down offers the admin's pages or a write")
	}
	if page := readBody(do(t, open, "GET", "/analysis", opts{})); !strings.Contains(page, `href="/analysis/events?kind=crash"`) || !strings.Contains(page, `class="info-pill"`) {
		t.Error("a viewer's analysis page lacks the tiles' links or pills")
	}

	pw, admin2 := newDrillServer(t, func(cfg *config.Config) { cfg.ViewerAccess = "password"; cfg.ViewerPassword = "look-only" })
	uploadFile(t, pw, admin2, "../../testdata/android/synthetic/crash.txt")
	viewer, _, _ := signIn(t, pw, "look-only", "Reviewer B")
	if viewer == nil {
		t.Fatal("the viewer could not sign in")
	}
	if res := do(t, pw, "GET", "/analysis/events?kind=crash", opts{cookie: viewer}); res.StatusCode != 200 || !strings.Contains(readBody(res), `data-report="`) {
		t.Errorf("a viewer's session under the password gate = %d", res.StatusCode)
	}
	if res := do(t, pw, "GET", "/analysis/events?kind=crash", opts{}); res.StatusCode != 303 {
		t.Errorf("signed out under the password gate = %d, want 303", res.StatusCode)
	}
}

// TestSummaryTilesExplainAndLink: each of the five tiles is one link
// carrying the page's filter, with an ⓘ outside it whose note says what
// the number counts; the Submissions tile opens the list under the same
// filter, named as the list names it.
func TestSummaryTilesExplainAndLink(t *testing.T) {
	s, c := newAnalysisServer(t)
	loadCorpus(t, s, c)
	ctx := context.Background()

	body := readBody(do(t, s, "GET", "/analysis?platform=android&version=5.24.7.40&os=13&device=SM-G988B&range=90d", opts{cookie: c}))
	tiles := regexp.MustCompile(`(?s)<div class="stat [^"]+" data-tile="([^"]+)">(.*?)</div>`).FindAllStringSubmatch(body, -1)
	if len(tiles) != 5 {
		t.Fatalf("the summary has %d tiles, want 5", len(tiles))
	}
	notes := map[string]string{
		"subs":         "<strong>Submissions</strong> — how many reports match this page's filters",
		"with-crashes": "<strong>With crashes</strong> — how many of these reports have at least one crash or ANR (the app stopped responding).",
		"crashes":      "<strong>Crashes</strong> — every crash and ANR across these reports; one report can have several.",
		"errors":       "<strong>Errors</strong> — every error the rules found across these reports",
		"exceptions":   "<strong>Exceptions</strong> — every exception with a stack trace",
	}
	filter := "device=SM-G988B&amp;os=13&amp;platform=android&amp;range=90d&amp;version=5.24.7.40"
	hrefs := map[string]string{
		"subs":         `/?device=samsung&#43;SM-G988B&amp;os=Android&#43;13&amp;platform=android&amp;range=90d&amp;version=5.24.7.40`,
		"with-crashes": "/analysis/events?" + filter[:strings.Index(filter, "os=")] + "kind=crash&amp;" + filter[strings.Index(filter, "os="):],
		"crashes":      "/analysis/events?" + filter[:strings.Index(filter, "os=")] + "kind=crash&amp;" + filter[strings.Index(filter, "os="):],
		"errors":       "/analysis/events?" + filter[:strings.Index(filter, "os=")] + "kind=error&amp;" + filter[strings.Index(filter, "os="):],
		"exceptions":   "/analysis/events?" + filter[:strings.Index(filter, "os=")] + "kind=exception&amp;" + filter[strings.Index(filter, "os="):],
	}
	for _, m := range tiles {
		key, tile := m[1], m[2]
		if strings.Count(tile, "<a ") != 1 || strings.Count(tile, "<button") != 1 {
			t.Errorf("tile %s: want one link and one button, got %s", key, tile)
		}
		// the button is not inside the link
		if i, j := strings.Index(tile, "</a>"), strings.Index(tile, "<button"); i < 0 || j < i {
			t.Errorf("tile %s: the ⓘ is inside the link", key)
		}
		for _, want := range []string{
			`aria-expanded="false" aria-controls="tip-` + key + `" aria-describedby="tip-` + key + `"`,
			`data-menu-button`, `id="tip-` + key + `" role="note" tabindex="-1" hidden>`,
			`<a class="stat-link" href="` + hrefs[key] + `"`,
		} {
			if !strings.Contains(tile, want) {
				t.Errorf("tile %s lacks %s:\n%s", key, want, tile)
			}
		}
		text := html.UnescapeString(tile)
		if !strings.Contains(text, notes[key]) {
			t.Errorf("tile %s's note lacks %q:\n%s", key, notes[key], text)
		}
		if key != "subs" && !strings.Contains(text, "The page's filters apply.") {
			t.Errorf("tile %s does not say the page's filters apply", key)
		}
	}

	// the Submissions tile's list shows the reports it counts
	sum, err := s.deps.DB.Summary(ctx, store.AnalysisFilter{})
	if err != nil {
		t.Fatal(err)
	}
	unfiltered := readBody(do(t, s, "GET", "/analysis?range=all", opts{cookie: c}))
	m := regexp.MustCompile(`data-tile="subs">\s*<a class="stat-link" href="([^"]+)"`).FindStringSubmatch(unfiltered)
	if m == nil {
		t.Fatal("no Submissions tile link")
	}
	if m[1] != "/" {
		t.Errorf("the unfiltered Submissions tile links to %q, want /", m[1])
	}
	list := readBody(do(t, s, "GET", html.UnescapeString(m[1]), opts{cookie: c}))
	if want := fmt.Sprintf(`<span class="count" id="list-count">%d submissions</span>`, sum.Submissions); !strings.Contains(list, want) {
		t.Errorf("the Submissions tile's list lacks %s", want)
	}
	filtered := readBody(do(t, s, "GET", html.UnescapeString(hrefs["subs"]), opts{cookie: c}))
	if !strings.Contains(filtered, fmt.Sprintf(`<span class="count" id="list-count">%d submissions</span>`, sum.Submissions)) {
		t.Error("the filtered Submissions tile's list does not keep every report the filter keeps")
	}
}

// TestListLinkNamesTheFilterAsTheListDoes covers the mapping alone: a custom
// window's exclusive end, an OS without a platform, and one two platforms
// share.
func TestListLinkNamesTheFilterAsTheListDoes(t *testing.T) {
	s, c := newAnalysisServer(t)
	uploadMock(t, s, c)
	ctx := context.Background()
	link := func(q string) string {
		t.Helper()
		r := &http.Request{URL: &url.URL{RawQuery: q}}
		f, v := s.readFilter(r.WithContext(ctx))
		opts, err := s.deps.DB.FilterOptions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		v.Options = opts
		got, err := s.listLink(ctx, v, f)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	from, to := "2026-09-01", "2026-09-30"
	f, _ := s.readFilter((&http.Request{URL: &url.URL{RawQuery: "from=" + from + "&to=" + to}}).WithContext(ctx))
	for q, want := range map[string]string{
		"":                           "/?range=30d",
		"range=all":                  "/",
		"range=7d&platform=ios":      "/?platform=ios&range=7d",
		"range=all&os=13":            "/?os=Android+13",
		"range=all&device=Unknown":   "/?device=Unknown",
		"from=" + from + "&to=" + to: fmt.Sprintf("/?from=%d&to=%d", f.From, f.To-1),
	} {
		if got := link(q); got != want {
			t.Errorf("listLink(%q) = %q, want %q", q, got, want)
		}
	}
	// a version both platforms carry cannot be named without a platform
	if _, err := s.deps.DB.Writer().ExecContext(ctx, `INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, platform, parse_status, os_version)
		VALUES ('01IOS13', 1, 'x', 'text', 'x', 1, 'ios', 'ready', '13')`); err != nil {
		t.Fatal(err)
	}
	if got := link("range=all&os=13"); got != "/" {
		t.Errorf("an OS two platforms share links to %q, want the list without it", got)
	}
	if got := link("range=all&os=13&platform=ios"); got != "/?os=iOS+13&platform=ios" {
		t.Errorf("an iOS version links to %q", got)
	}
}

// TestDrillHelpers: the kinds, an event's name, and its line's address.
func TestDrillHelpers(t *testing.T) {
	for key, want := range map[string]string{"crash": "crash", "error": "error", "exception": "exception", "": "crash", "anr": "crash", "x": "crash"} {
		if got := drillKindFor(key).Key; got != want {
			t.Errorf("drillKindFor(%q) = %q, want %q", key, got, want)
		}
	}
	for _, c := range []struct {
		e    store.Event
		want string
	}{
		{store.Event{Kind: "crash", RuleName: "Java crash"}, "Crash · Java crash"},
		{store.Event{Kind: "anr", RuleName: "ANR"}, "ANR"},
		{store.Event{Kind: "error"}, "Error"},
		{store.Event{Kind: "exception", RuleName: "Exception with stack"}, "Exception · Exception with stack"},
		{store.Event{Kind: "rule", RuleName: "Mine"}, "rule · Mine"},
	} {
		if got := eventWhat(c.e); got != c.want {
			t.Errorf("eventWhat(%+v) = %q, want %q", c.e, got, c.want)
		}
	}
	for _, c := range []struct {
		e    store.Event
		want string
	}{
		{store.Event{Section: 0, LineStart: 935}, "/submissions/01X?line=935"},
		{store.Event{Section: 1, LineStart: 12}, "/submissions/01X?line=12&tab=logcat"},
		{store.Event{Section: 0, LineStart: 0}, ""},
	} {
		if got := lineURL("01X", c.e); got != c.want {
			t.Errorf("lineURL(%+v) = %q, want %q", c.e, got, c.want)
		}
	}
	if platformName("ios") != "iOS" || platformName("android") != "Android" {
		t.Error("platformName is wrong")
	}
	for _, c := range []struct {
		kinds []string
		by    map[string]int
		want  string
	}{
		{store.TileKinds("crash"), map[string]int{"crash": 1}, "1 crash"},
		{store.TileKinds("crash"), map[string]int{"anr": 1}, "1 ANR"},
		{store.TileKinds("crash"), map[string]int{"anr": 2, "crash": 3}, "3 crashes · 2 ANRs"},
		{store.TileKinds("error"), map[string]int{"error": 4, "crash": 1}, "4 errors"},
		{store.TileKinds("exception"), map[string]int{"exception": 1}, "1 exception"},
	} {
		if got := kindCount(c.kinds, c.by); got != c.want {
			t.Errorf("kindCount(%v, %v) = %q, want %q", c.kinds, c.by, got, c.want)
		}
	}
}
