package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/store"
)

// uploadJoinedIOS uploads joinedIOSZip — the main app on lines 2–301, the
// share extension on 303–452, the notification extension on 454–603 —
// and waits for it.
func uploadJoinedIOS(t *testing.T, s *Server, c *http.Cookie) string {
	t.Helper()
	body, ctype := multipartUpload(t, "", map[string][]byte{"report.zip": joinedIOSZip(t)})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 {
		t.Fatalf("upload: %v %+v", err, out)
	}
	if sub := waitReady(t, s, out[0].ID); sub.ParseStatus != "ready" {
		t.Fatalf("status %s: %s", sub.ParseStatus, sub.ParseError)
	}
	return out[0].ID
}

// TestOneTabPerLog is 13.2 in the web: a report whose upload joined three
// logs opens on the first of three tabs, each named for the process that
// wrote it and the time of its first line, with All files last; ?line=
// opens the log holding the line; and with ?file=N the lines, the search,
// the facets and the row menu's counts are that log's alone, the three
// adding up to All files.
func TestOneTabPerLog(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadJoinedIOS(t, s, c)

	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	for _, want := range []string{
		`<div class="file-tabs" role="tablist" aria-label="The report's log files" data-file-tabs>`,
		`id="file-tab-1" aria-selected="true" aria-controls="viewer" tabindex="0" data-file="1" data-from="2" data-to="301" title="com.example.app 2026-09-05--13-26-53-658.log&#10;300 lines"><span class="ft-label">Main app</span> <span class="ft-when">· Sep 5 13:26</span>`,
		`id="file-tab-2" aria-selected="false" aria-controls="viewer" tabindex="-1" data-file="2" data-from="303" data-to="452" title="com.example.app.shareextension 2026-09-07--10-36-07-198.log&#10;150 lines"><span class="ft-label">Share extension</span> <span class="ft-when">· Sep 5 13:26</span>`,
		`id="file-tab-3" aria-selected="false" aria-controls="viewer" tabindex="-1" data-file="3" data-from="454" data-to="603" title="com.example.app.SignalNSE 2026-09-05--13-26-48-346.log&#10;150 lines"><span class="ft-label">Notifications</span> <span class="ft-when">· Sep 5 13:27</span>`,
		`id="file-tab-all" aria-selected="false"`, `title="Every log, one after another, as the zip held them&#10;603 lines"><span class="ft-label">All files</span></button>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	for query, tab := range map[string]string{"line=600": "file-tab-3", "file=2": "file-tab-2", "file=all": "file-tab-all", "file=9": "file-tab-1", "file=2&line=600": "file-tab-2"} {
		if page := readBody(do(t, s, "GET", "/submissions/"+id+"?"+query, opts{cookie: c})); !strings.Contains(page, `id="`+tab+`" aria-selected="true"`) {
			t.Errorf("?%s does not open on %s", query, tab)
		}
	}

	get := func(path string, q url.Values, out any) {
		t.Helper()
		res := do(t, s, "GET", "/api/submissions/"+id+"/"+path+"?"+q.Encode(), opts{cookie: c})
		if res.StatusCode != 200 {
			t.Fatalf("%s?%s = %d %s", path, q.Encode(), res.StatusCode, readBody(res))
		}
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	type line struct {
		N   int    `json:"n"`
		E   int    `json:"e"`
		Thr string `json:"thr"`
		TS  string `json:"ts"`
	}
	ranges := map[string][2]int{"1": {2, 301}, "2": {303, 452}, "3": {454, 603}}
	threads := map[string]string{"1": "main", "2": "SAE", "3": "NSE"}
	minutes := map[string]string{"1": "13:26", "2": "13:26", "3": "13:27"} // on the tabs above
	var linesSum, searchSum, facetsSum int
	var nseEntry int
	for _, file := range []string{"1", "2", "3"} {
		var lr struct {
			Total, Matched int
			Lines          []line
		}
		get("lines", url.Values{"section": {"logger"}, "file": {file}, "limit": {"1000"}}, &lr)
		if lr.Total == 0 || lr.Matched != lr.Total || len(lr.Lines) == 0 {
			t.Fatalf("file %s: total %d matched %d, %d lines", file, lr.Total, lr.Matched, len(lr.Lines))
		}
		for _, l := range lr.Lines {
			if l.N < ranges[file][0] || l.N > ranges[file][1] || l.Thr != threads[file] {
				t.Fatalf("file %s served line %d of %s", file, l.N, l.Thr)
			}
		}
		if file == "3" {
			nseEntry = lr.Lines[0].E
		}
		// the tab's time is its log's first line's
		if !strings.Contains(lr.Lines[0].TS, minutes[file]+":") {
			t.Errorf("file %s starts at %q; its tab says %s", file, lr.Lines[0].TS, minutes[file])
		}
		linesSum += lr.Total

		var sr searchResponse
		get("search", url.Values{"section": {"logger"}, "file": {file}, "q": {"Signal"}}, &sr)
		for _, m := range sr.Matches {
			if m.N < ranges[file][0] || m.N > ranges[file][1] {
				t.Fatalf("a search of file %s matched line %d", file, m.N)
			}
		}
		searchSum += sr.Total

		var fr facetsResponse
		get("facets", url.Values{"section": {"logger"}, "file": {file}}, &fr)
		if fr.Total != lr.Total {
			t.Errorf("file %s: the facets count %d, the lines %d", file, fr.Total, lr.Total)
		}
		facetsSum += fr.Total
	}
	var all struct{ Total int }
	get("lines", url.Values{"section": {"logger"}, "limit": {"1"}}, &all)
	var allSearch searchResponse
	get("search", url.Values{"section": {"logger"}, "q": {"Signal"}}, &allSearch)
	if linesSum != all.Total || facetsSum != all.Total || all.Total != 578 {
		t.Errorf("the three files hold %d lines' entries and %d in the facets; All files %d, want 578", linesSum, facetsSum, all.Total)
	}
	if searchSum != allSearch.Total || allSearch.Total == 0 {
		t.Errorf("the three files' searches find %d, All files %d", searchSum, allSearch.Total)
	}
	// a file the report does not have is every line
	var unknown struct{ Total int }
	get("lines", url.Values{"section": {"logger"}, "file": {"7"}, "limit": {"1"}}, &unknown)
	if unknown.Total != 578 {
		t.Errorf("file=7 serves %d entries, want the whole log's 578", unknown.Total)
	}
	// the row menu counts lines like this in that file alone
	var inFile, everywhere likeResponse
	get("like", url.Values{"e": {strconv.Itoa(nseEntry)}, "file": {"3"}}, &inFile)
	get("like", url.Values{"e": {strconv.Itoa(nseEntry)}}, &everywhere)
	if inFile.N == 0 || inFile.N > everywhere.N || inFile.TagN > everywhere.TagN {
		t.Errorf("like in the NSE file = %d (tag %d), everywhere %d (tag %d)", inFile.N, inFile.TagN, everywhere.N, everywhere.TagN)
	}

	// one log, or Android: no tabs
	for _, other := range []string{uploadFile(t, s, c, iosMockZipPath), uploadMock(t, s, c)} {
		if page := readBody(do(t, s, "GET", "/submissions/"+other, opts{cookie: c})); strings.Contains(page, "data-file-tabs") {
			t.Errorf("report %s of one log offers file tabs", other)
		}
	}
}

// TestFileTabNames: a tab is named for what wrote its log and when the
// log's first line was written, in the log's own zone — the owner's pick
// (2026-10-28). Two tabs that would read alike show their seconds, then a
// number; a log kept as a copy elsewhere has no tab, and one log none.
func TestFileTabNames(t *testing.T) {
	logs := []store.SubmissionLog{
		{Ordinal: 0, Name: "a.log", LineStart: 2, LineCount: 10},
		{Ordinal: 1, Name: "nse.log", LineStart: 13, LineCount: 5},
		{Ordinal: 2, Name: "b.log", LineStart: 19, LineCount: 7},
		{Ordinal: 3, Name: "copy.log", DuplicateOf: "01OTHER"},
		{Ordinal: 4, Name: "share.log", LineStart: 27, LineCount: 3},
		{Ordinal: 5, Name: "odd.log", LineStart: 31, LineCount: 3},
	}
	kv := []store.KV{
		{Section: "FILE a.log", Key: "Process", Value: "main"},
		{Section: "FILE nse.log", Key: "Process", Value: "NSE"},
		{Section: "FILE b.log", Key: "Process", Value: "main"},
		{Section: "FILE share.log", Key: "Process", Value: "SAE"},
		{Section: "FILE odd.log", Key: "Process", Value: "XPC"},
		{Section: "FILE a.log", Key: "File", Value: "a.log"},
	}
	at := func(s string) int64 {
		ts, err := time.Parse("2006-01-02 15:04:05 -0700", s)
		if err != nil {
			t.Fatal(err)
		}
		return ts.UnixMilli()
	}
	names := func(starts []int64, zone *time.Location) string {
		tabs := fileTabs(logs, kv)
		nameTabs(tabs, starts, zone)
		var got []string
		for _, tab := range tabs {
			got = append(got, strconv.Itoa(tab.N)+":"+tab.Role+"|"+tab.When)
		}
		return strings.Join(got, ", ")
	}
	utc := time.UTC
	for _, c := range []struct {
		what   string
		starts []int64
		zone   *time.Location
		want   string
	}{
		{"a time each", []int64{at("2026-09-04 09:12:30 +0000"), at("2026-09-05 13:26:48 +0000"), at("2026-09-05 13:26:53 +0000"), at("2026-09-07 10:36:07 +0000"), 0}, utc,
			"1:Main app|Sep 4 09:12, 2:Notifications|Sep 5 13:26, 3:Main app|Sep 5 13:26, 5:Share extension|Sep 7 10:36, 6:XPC|"},
		{"in the log's zone", []int64{at("2026-09-04 23:30:00 +0000"), 0, 0, 0, 0}, time.FixedZone("", 3*60*60),
			"1:Main app|Sep 5 02:30, 2:Notifications|, 3:Main app|, 5:Share extension|, 6:XPC|"},
		{"two in one minute", []int64{at("2026-09-05 13:26:03 +0000"), 0, at("2026-09-05 13:26:41 +0000"), 0, 0}, utc,
			"1:Main app|Sep 5 13:26:03, 2:Notifications|, 3:Main app|Sep 5 13:26:41, 5:Share extension|, 6:XPC|"},
		{"two in one second", []int64{at("2026-09-05 13:26:03 +0000"), 0, at("2026-09-05 13:26:03 +0000"), 0, 0}, utc,
			"1:Main app 1|Sep 5 13:26:03, 2:Notifications|, 3:Main app 2|Sep 5 13:26:03, 5:Share extension|, 6:XPC|"},
		{"no times", make([]int64, 5), utc,
			"1:Main app 1|, 2:Notifications|, 3:Main app 2|, 5:Share extension|, 6:XPC|"},
	} {
		if got := names(c.starts, c.zone); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.what, got, c.want)
		}
	}
	if tabs := fileTabs(logs[:1], kv); tabs != nil {
		t.Errorf("one log has tabs: %+v", tabs)
	}
	if tabs := fileTabs(append(logs[:1:1], logs[3]), kv); tabs != nil {
		t.Errorf("one log and a skipped copy have tabs: %+v", tabs)
	}
	if openFile(nil, url.Values{"file": {"2"}}) != 0 {
		t.Error("a report without tabs opens on a file")
	}
	// a log's time is its first line's that has one
	entries := []files.EntryRec{{LineStart: 2, TSMs: 0}, {LineStart: 3, TSMs: 30}, {LineStart: 9, TSMs: 90}, {LineStart: 13, TSMs: 0}}
	for _, c := range []struct{ from, to, want int64 }{{1, 12, 30}, {4, 12, 90}, {10, 12, 0}, {13, 20, 0}, {30, 40, 0}} {
		if got := firstTime(entries, c.from, c.to); got != c.want {
			t.Errorf("firstTime(%d, %d) = %d, want %d", c.from, c.to, got, c.want)
		}
	}
}

// TestEventsPanelFollowsTheFileTab: the panel docked beside the viewer
// lists and counts the open log's events alone (13.2) — on the page that
// opens on a tab, and from /events/panel?file=N when the viewer opens
// another — while the Events tab keeps the whole report's; ] and [ step
// through the open log's events and wrap round within it.
func TestEventsPanelFollowsTheFileTab(t *testing.T) {
	s, c := newPipelineServer(t)
	if _, err := s.deps.DB.SeedRules(context.Background(), analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	id := uploadJoinedIOS(t, s, c)
	evs, _, err := s.deps.DB.EventsFor(context.Background(), id, store.EventFilter{})
	if err != nil {
		t.Fatal(err)
	}
	ranges := map[int][2]int64{1: {2, 301}, 2: {303, 452}, 3: {454, 603}}
	want := map[int][]int64{} // file → the lines its events start on
	for _, e := range evs {
		for n, r := range ranges {
			if e.LineStart >= r[0] && e.LineStart <= r[1] {
				want[n] = append(want[n], e.LineStart)
			}
		}
	}
	if len(want) < 2 {
		t.Fatalf("the joined report's events sit in %d of its logs; the test needs two", len(want))
	}
	count := regexp.MustCompile(`Events <span class="mono[^"]*">(\d+)</span>`)
	rowLines := regexp.MustCompile(`data-event="\d+" data-line="(\d+)"`)
	// check reads a docked panel: its count, and that its rows are the
	// file's events
	check := func(what, html string, file int) {
		t.Helper()
		m := count.FindStringSubmatch(html)
		if m == nil {
			t.Fatalf("%s: no count in %.300s", what, html)
		}
		n := len(evs)
		if file > 0 {
			n = len(want[file])
		}
		if m[1] != strconv.Itoa(n) {
			t.Errorf("%s counts %s events, want %d", what, m[1], n)
		}
		rows := rowLines.FindAllStringSubmatch(html, -1)
		if file > 0 && len(rows) != n {
			t.Errorf("%s lists %d rows, want %d", what, len(rows), n)
		}
		for _, r := range rows {
			line, _ := strconv.ParseInt(r[1], 10, 64)
			if file > 0 && (line < ranges[file][0] || line > ranges[file][1]) {
				t.Errorf("%s lists an event on line %d", what, line)
			}
		}
	}
	panelOf := func(page string) string {
		t.Helper()
		i := strings.Index(page, `<aside class="events" data-fragment="events-panel"`)
		j := strings.Index(page[max(i, 0):], "</aside>")
		if i < 0 || j < 0 {
			t.Fatal("the page has no docked panel")
		}
		return page[i : i+j]
	}
	for file := range ranges {
		page := readBody(do(t, s, "GET", "/submissions/"+id+"?file="+strconv.Itoa(file), opts{cookie: c}))
		check("the page on file "+strconv.Itoa(file), panelOf(page), file)
		if !strings.Contains(page, `id="events-tab-total">`+strconv.Itoa(len(evs))+`<`) {
			t.Errorf("on file %d the Events tab does not count the whole report's %d events", file, len(evs))
		}
		res := do(t, s, "GET", "/submissions/"+id+"/events/panel?file="+strconv.Itoa(file), opts{cookie: c, htmx: true})
		if res.StatusCode != 200 {
			t.Fatalf("panel of file %d = %d", file, res.StatusCode)
		}
		check("the panel of file "+strconv.Itoa(file), readBody(res), file)
	}
	check("the page on All files", panelOf(readBody(do(t, s, "GET", "/submissions/"+id+"?file=all", opts{cookie: c}))), 0)
	check("the panel of every file", readBody(do(t, s, "GET", "/submissions/"+id+"/events/panel", opts{cookie: c, htmx: true})), 0)
	check("the panel of a file the report lacks", readBody(do(t, s, "GET", "/submissions/"+id+"/events/panel?file=9", opts{cookie: c, htmx: true})), 0)
	if res := do(t, s, "GET", "/submissions/"+id+"/events/panel?file=2&after=x", opts{cookie: c, htmx: true}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("a made-up page of the panel = %d, want 400", res.StatusCode)
	}

	// ] and [ in a log with events land on its first and last, from
	// before it and after it alike
	for file, lines := range want {
		first, last := lines[0], lines[len(lines)-1]
		for _, c2 := range []struct {
			from, dir string
			want      int64
		}{{"0", "1", first}, {"9999", "1", first}, {strconv.FormatInt(last, 10), "1", first}, {"0", "-1", last}, {strconv.FormatInt(first, 10), "-1", last}} {
			var got struct{ Line int64 }
			res := do(t, s, "GET", "/api/submissions/"+id+"/events/next?section=logger&file="+strconv.Itoa(file)+"&line="+c2.from+"&dir="+c2.dir, opts{cookie: c})
			if err := json.NewDecoder(res.Body).Decode(&got); err != nil || got.Line != c2.want {
				t.Errorf("file %d, from %s dir %s: line %d %v, want %d", file, c2.from, c2.dir, got.Line, err, c2.want)
			}
		}
	}
}

// TestPanelMoreURLKeepsTheFile: the docked panel's next page is of the
// same log (13.2).
func TestPanelMoreURLKeepsTheFile(t *testing.T) {
	if got := (eventsView{ID: "S", Next: "5:9", File: 3}).PanelMoreURL(); got != "/submissions/S/events/panel?after=5%3A9&file=3" {
		t.Errorf("one log's next page = %s", got)
	}
	if got := (eventsView{ID: "S", Next: "5:9"}).PanelMoreURL(); got != "/submissions/S/events/panel?after=5%3A9" {
		t.Errorf("every log's next page = %s", got)
	}
}
