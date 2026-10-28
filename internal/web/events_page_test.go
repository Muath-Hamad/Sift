package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Task 8.19: the submission page and the viewer stay bounded however many
// events a log carries.

// insertEvents gives a submission n plain events of one stream, the i-th
// on line lineOf(i), in one transaction.
func insertEvents(t *testing.T, db *store.DB, id string, n, section int, lineOf func(i int) int64) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO events (submission_id, kind, severity, section, line_start, line_end, summary)
		VALUES (?, 'error', 'medium', ?, ?, ?, ?)`)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		l := lineOf(i)
		if _, err := stmt.ExecContext(ctx, id, section, l, l, fmt.Sprintf("generated error %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

var (
	eventRowIDs = regexp.MustCompile(`data-event-row="(\d+)"`)
	panelIDs    = regexp.MustCompile(`<button class="event" type="button" data-event="(\d+)"`)
	moreURL     = regexp.MustCompile(`hx-get="([^"]*after=[^"]*)"`)
)

// nextPage is the "Show more events" URL in a body, or "".
func nextPage(body string) string {
	m := moreURL.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return html.UnescapeString(m[1])
}

// TestEventListsArePaged: a submission with 5 000 events renders one page
// of 200 in the Events tab and in the docked panel, the tab strip still
// counts all of them, and following "Show more events" walks every event
// exactly once. A dismissal on a later page answers with that row only.
func TestEventListsArePaged(t *testing.T) {
	s, c := newSubmissionServer(t)
	db := s.deps.DB
	if _, err := db.Writer().Exec(`DELETE FROM events`); err != nil {
		t.Fatal(err)
	}
	const n = 5000
	insertEvents(t, db, subID, n, 0, func(i int) int64 { return int64(i + 1) })

	res := do(t, s, "GET", "/submissions/"+subID, opts{cookie: c})
	page := readBody(res)
	if res.StatusCode != 200 {
		t.Fatalf("page = %d", res.StatusCode)
	}
	t.Logf("submission page with %d events: %d bytes", n, len(page))
	if got := len(eventRowIDs.FindAllString(page, -1)); got != eventsPageSize {
		t.Errorf("the Events tab renders %d rows, want one page of %d", got, eventsPageSize)
	}
	if got := len(panelIDs.FindAllString(page, -1)); got != eventsPageSize {
		t.Errorf("the docked panel renders %d rows, want one page of %d", got, eventsPageSize)
	}
	if strings.Count(page, "Show more events") != 2 {
		t.Error("the tab and the panel do not both offer the next page")
	}
	for _, want := range []string{
		`Events <span class="count">5000</span>`, // the tab strip
		`id="events-tab-total">5000<`,            // the tab's own head
		`<span class="mono">5000</span>`,         // the panel's head
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if strings.Contains(page, `"events":`) {
		t.Error("the viewer's data block still carries the events")
	}
	if len(page) > 256<<10 {
		t.Errorf("the page is %d bytes with %d events; one page of rows should keep it far smaller", len(page), n)
	}

	// Walk the Events tab to its end.
	seen := map[string]bool{}
	for _, m := range eventRowIDs.FindAllStringSubmatch(page, -1) {
		seen[m[1]] = true
	}
	var third string // an event on the third page
	next := nextPage(page[strings.Index(page, `id="events-tab"`):])
	for pages := 1; next != ""; pages++ {
		if pages > n/eventsPageSize+1 {
			t.Fatal("the pages never end")
		}
		res := do(t, s, "GET", next, opts{cookie: c, htmx: true})
		body := readBody(res)
		if res.StatusCode != 200 {
			t.Fatalf("GET %s = %d", next, res.StatusCode)
		}
		ids := eventRowIDs.FindAllStringSubmatch(body, -1)
		if len(ids) == 0 || len(ids) > eventsPageSize {
			t.Fatalf("page %d holds %d rows", pages+1, len(ids))
		}
		if pages == 2 {
			third = ids[0][1]
		}
		for _, m := range ids {
			if seen[m[1]] {
				t.Fatalf("event %s is on two pages", m[1])
			}
			seen[m[1]] = true
		}
		next = nextPage(body)
	}
	if len(seen) != n {
		t.Errorf("the pages hold %d events, want %d", len(seen), n)
	}

	// The panel's next page is the default view's second page.
	pn := nextPage(page[strings.Index(page, `data-fragment="events-panel"`):])
	if !strings.Contains(pn, "/events/panel?after=") {
		t.Fatalf("the panel's next page is %q", pn)
	}
	body := readBody(do(t, s, "GET", pn, opts{cookie: c, htmx: true}))
	if got := len(panelIDs.FindAllString(body, -1)); got != eventsPageSize || nextPage(body) == "" {
		t.Errorf("the panel's second page holds %d rows (more: %q)", got, nextPage(body))
	}

	// Dismissing an event on the third page answers with its row only.
	res = do(t, s, "POST", "/events/"+third+"/dismiss", opts{cookie: c, htmx: true})
	body = readBody(res)
	if res.StatusCode != 200 {
		t.Fatalf("dismiss = %d: %s", res.StatusCode, body)
	}
	if eventRowIDs.MatchString(body) {
		t.Errorf("the answer to a dismissal re-rendered rows:\n%s", body)
	}
	for _, want := range []string{
		`hx-swap-oob="innerHTML:#events-tab-button .count">4999<`,
		`id="events-tab-total" hx-swap-oob="true">4999<`,
		"1 dismissed event hidden",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the answer lacks %s:\n%s", want, body)
		}
	}
	if trig := res.Header.Get("HX-Trigger"); !strings.Contains(trig, `"default_count":4999`) || len(trig) > 256 {
		t.Errorf("HX-Trigger = %q, want the default view's count and nothing that grows with the list", trig)
	}
	res = do(t, s, "POST", "/events/"+third+"/undismiss", opts{cookie: c, htmx: true})
	body = readBody(res)
	if ids := eventRowIDs.FindAllStringSubmatch(body, -1); len(ids) != 1 || ids[0][1] != third {
		t.Errorf("restoring answers with rows %v, want only %s", ids, third)
	}

	// Without a cursor the panel answers whole, with its first page: what
	// the viewer draws again when a file tab opens (13.2).
	if b := readBody(do(t, s, "GET", "/submissions/"+subID+"/events/panel", opts{cookie: c, htmx: true})); !strings.Contains(b, `<span class="mono">5000</span>`) || len(panelIDs.FindAllString(b, -1)) != eventsPageSize {
		t.Errorf("the panel without a cursor = %.300s", b)
	}

	// A cursor the list did not give out is refused in a sentence.
	for _, u := range []string{"/submissions/" + subID + "/events?after=nope", "/submissions/" + subID + "/events/panel?after=", "/submissions/" + subID + "/events/panel?after=-1:2"} {
		res := do(t, s, "GET", u, opts{cookie: c, htmx: true})
		if b := readBody(res); res.StatusCode != http.StatusBadRequest || !strings.Contains(b, "not one this list gave out") {
			t.Errorf("GET %s = %d %s", u, res.StatusCode, b)
		}
	}
	if res := do(t, s, "GET", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/events/panel?after=1:1", opts{cookie: c, htmx: true}); res.StatusCode != 404 {
		t.Errorf("the panel of an unknown submission = %d", res.StatusCode)
	}
}

// TestDismissingTheLastEventRedrawsTheList: with nothing left to list, the
// answer retargets the whole tab so it can say so.
func TestDismissingTheLastEventRedrawsTheList(t *testing.T) {
	s, c := newSubmissionServer(t)
	if _, err := s.deps.DB.Writer().Exec(`DELETE FROM events`); err != nil {
		t.Fatal(err)
	}
	insertEvents(t, s.deps.DB, subID, 1, 0, func(int) int64 { return 7 })
	var id int64
	if err := s.deps.DB.Reader().QueryRow(`SELECT id FROM events`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	res := do(t, s, "POST", "/events/"+itoa(id)+"/dismiss", opts{cookie: c, htmx: true})
	body := readBody(res)
	if res.Header.Get("HX-Retarget") != "#events-tab" || res.Header.Get("HX-Reswap") != "outerHTML" {
		t.Errorf("retarget = %q %q", res.Header.Get("HX-Retarget"), res.Header.Get("HX-Reswap"))
	}
	if !strings.Contains(body, "No problems detected.") || !strings.Contains(body, "1 dismissed event hidden") {
		t.Errorf("the redrawn list reads:\n%s", body)
	}
}

// TestNextEventAPI is ] and [ against the server: the nearest shown event
// line either way, wrapping round, never a dismissed one.
func TestNextEventAPI(t *testing.T) {
	s, c := newSubmissionServer(t)
	db := s.deps.DB
	if _, err := db.Writer().Exec(`DELETE FROM events`); err != nil {
		t.Fatal(err)
	}
	insertEvents(t, db, subID, 3, 0, func(i int) int64 { return int64(10 * (i + 1)) }) // 10 20 30
	insertEvents(t, db, subID, 1, 1, func(int) int64 { return 5 })                     // logcat
	if _, err := db.Writer().Exec(`UPDATE events SET dismissed = 1 WHERE line_start = 20`); err != nil {
		t.Fatal(err)
	}
	next := func(query string) (int64, int) {
		t.Helper()
		res := do(t, s, "GET", "/api/submissions/"+subID+"/events/next?"+query, opts{cookie: c})
		var out struct{ Line int64 }
		if res.StatusCode == 200 {
			if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
				t.Fatal(err)
			}
		}
		return out.Line, res.StatusCode
	}
	for q, want := range map[string]int64{
		"line=10":                     30, // 20 is dismissed
		"line=30":                     10, // wraps
		"line=30&dir=-1":              10,
		"line=10&dir=-1":              30, // wraps back
		"section=logcat&line=0":       5,
		"section=logger&line=0&dir=1": 10,
	} {
		if got, code := next(q); code != 200 || got != want {
			t.Errorf("%s = %d (%d), want %d", q, got, code, want)
		}
	}
	if _, code := next("section=system"); code != 400 {
		t.Errorf("an unknown section = %d, want 400", code)
	}
	if res := do(t, s, "GET", "/api/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/events/next", opts{cookie: c}); res.StatusCode != 404 {
		t.Errorf("an unknown submission = %d", res.StatusCode)
	}
}

func TestMergeSpans(t *testing.T) {
	got := mergeSpans([]lineSpan{{600, 600}, {1, 3}, {2, 10}, {10 + gutterGap, 10 + gutterGap}, {2000, 2004}})
	want := []lineSpan{{1, 10 + gutterGap}, {600, 600}, {2000, 2004}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("mergeSpans = %v, want %v", got, want)
	}
	if mergeSpans(nil) != nil {
		t.Error("no spans merge to something")
	}
}

// TestGutterReadsOnlyTheWindow: the lines API marks the events on the
// lines it returns and knows nothing of an event elsewhere in the file.
func TestGutterReadsOnlyTheWindow(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadMock(t, s, c)
	if _, err := s.deps.DB.Writer().Exec(`DELETE FROM events`); err != nil {
		t.Fatal(err)
	}
	insertEvents(t, s.deps.DB, id, 1, 0, func(int) int64 { return 935 })
	insertEvents(t, s.deps.DB, id, 1, 0, func(int) int64 { return 400 })
	g := s.gutterFor(httptestRequest(), id, 0, []lineSpan{{930, 940}})
	if len(g) != 1 || len(g[935]) != 1 || g[935][0].LineStart != 935 {
		t.Errorf("the gutter for lines 930-940 = %v, want only line 935", g)
	}
	resp, code := getLines(t, s, c, id, "section=logger&line=935&limit=5")
	if code != 200 {
		t.Fatal(code)
	}
	for _, it := range resp.Lines {
		if (it.N == 935) != (it.Dot != nil) {
			t.Errorf("line %d: dot %+v", it.N, it.Dot)
		}
		if it.Dot != nil && (it.Dot.Severity != "medium" || it.Dot.Summary != "generated error 0") {
			t.Errorf("the dot on line 935 = %+v", it.Dot)
		}
	}
}

func httptestRequest() *http.Request {
	r, _ := http.NewRequest("GET", "/", nil)
	return r
}

// bigLog repeats the body of a mock log after its prefix until the file
// is 15 MB, the size §17's budgets are written for.
func bigLog(t *testing.T, path string, bodyStart func(raw []byte) int) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	i := bodyStart(raw)
	var big bytes.Buffer
	big.Write(raw[:i])
	body := bytes.TrimRight(raw[i:], "\n")
	for big.Len() < 15<<20 {
		big.Write(body)
		big.WriteByte('\n')
	}
	return big.Bytes()
}

// uploadBig sends one log through the pipeline and waits, generously, for
// it to be ready.
func uploadBig(t *testing.T, s *Server, c *http.Cookie, name string, log []byte) *store.Submission {
	t.Helper()
	body, ctype := multipartUpload(t, "", map[string][]byte{name: log})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 {
		t.Fatalf("upload: %v %+v", err, out)
	}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		sub, err := s.deps.DB.GetSubmission(context.Background(), out[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		switch sub.ParseStatus {
		case "ready": // set only once the analyzer's events are in
			return sub
		case "failed":
			t.Fatal(sub.ParseError)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the upload never settled")
	return nil
}

// TestReferenceIOSSubmissionPageSize is 8.19's acceptance: the reference
// 15 MB iOS submission (built like TestLargeIOSLogMemory, under the
// built-in rules) renders a submission page under 1 MB. Before 8.19 the
// same page was 12.8 MB, with 8 461 event rows.
func TestReferenceIOSSubmissionPageSize(t *testing.T) {
	if testing.Short() {
		t.Skip("large-file check")
	}
	s, c := newPipelineServer(t)
	ctx := context.Background()
	if _, err := s.deps.DB.SeedRules(ctx, analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	log := bigLog(t, "../../testdata/ios/debuglog-mock-5.21.27.txt", func(raw []byte) int {
		// the launch block is the first 23 lines; line 24 starts an entry
		i := 0
		for k := 0; k < 23; k++ {
			i += bytes.IndexByte(raw[i:], '\n') + 1
		}
		return i
	})
	sub := uploadBig(t, s, c, "big-ios.txt", log)
	tally, err := s.deps.DB.EventTallyFor(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res := do(t, s, "GET", "/submissions/"+sub.ID, opts{cookie: c})
	page := readBody(res)
	took := time.Since(start)
	t.Logf("reference iOS submission: %d entries, %d events; page %d bytes (%.2f MB) in %s",
		sub.EntryCount, tally.Plain, len(page), float64(len(page))/(1<<20), took.Round(time.Millisecond))
	if tally.Plain < 1000 {
		t.Fatalf("the reference log produced %d events; the check needs an event-heavy page", tally.Plain)
	}
	if len(page) >= 1<<20 {
		t.Errorf("the submission page is %d bytes, budget 1 MB", len(page))
	}
}

// TestEventDenseViewerBudget: on a 15 MB log carrying 100 000 events, a
// 200-entry lines window stays inside §17's 30 ms, and so does ] / [.
// Before 8.19 every window loaded every event: 273–287 ms here.
func TestEventDenseViewerBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("large-file check")
	}
	s, c := newPipelineServer(t)
	log := bigLog(t, "../../testdata/android/debuglog-mock-5.24.7.40.txt", func(raw []byte) int {
		i := bytes.Index(raw, []byte("========= LOGGER =========="))
		return i + bytes.IndexByte(raw[i:], '\n') + 1
	})
	sub := uploadBig(t, s, c, "big.txt", log)
	const n = 100_000
	step := sub.LineCount / n
	if step < 1 {
		step = 1
	}
	insertEvents(t, s.deps.DB, sub.ID, n, 0, func(i int) int64 { return 1 + int64(i)*step })

	best := func(query string) time.Duration {
		t.Helper()
		b := time.Hour
		for k := 0; k < 5; k++ {
			start := time.Now()
			resp, code := getLines(t, s, c, sub.ID, query)
			if code != 200 || len(resp.Lines) == 0 {
				t.Fatalf("%s: %d n=%d", query, code, len(resp.Lines))
			}
			b = min(b, time.Since(start))
		}
		return b
	}
	head, _ := getLines(t, s, c, sub.ID, "section=logger&offset=0&limit=1")
	mid := head.Matched / 2 // the LOGGER stream's entries, not the file's
	for _, q := range []string{
		"section=logger&offset=0&limit=200",
		fmt.Sprintf("section=logger&offset=%d&limit=200", mid),
		fmt.Sprintf("section=logger&offset=%d&limit=200", head.Matched-200),
		"section=logger&levels=WE&offset=0&limit=200", // a filtered window, entries scattered over the file
		fmt.Sprintf("section=logger&line=%d&limit=200", sub.LineCount/2),
	} {
		d := best(q)
		t.Logf("%-50s best of 5 = %s", q, d.Round(time.Microsecond))
		if d > 30*time.Millisecond {
			t.Errorf("%s took %s, budget 30 ms", q, d)
		}
	}
	// the windows carry the events, a dot on every marked line
	resp, _ := getLines(t, s, c, sub.ID, fmt.Sprintf("section=logger&offset=%d&limit=200", mid))
	dots := 0
	for _, it := range resp.Lines {
		if it.Dot != nil {
			dots++
		}
	}
	if dots == 0 {
		t.Error("a window in the middle of an event-dense log shows no events")
	}

	b := time.Hour
	for k := 0; k < 5; k++ {
		start := time.Now()
		res := do(t, s, "GET", fmt.Sprintf("/api/submissions/%s/events/next?line=%d&dir=-1", sub.ID, sub.LineCount/2), opts{cookie: c})
		readBody(res)
		b = min(b, time.Since(start))
	}
	t.Logf("next event: best of 5 = %s", b.Round(time.Microsecond))
	if b > 30*time.Millisecond {
		t.Errorf("] / [ took %s, budget 30 ms", b)
	}

	start := time.Now()
	page := readBody(do(t, s, "GET", "/submissions/"+sub.ID, opts{cookie: c}))
	t.Logf("submission page with %d events: %d bytes in %s", n, len(page), time.Since(start).Round(time.Millisecond))
	if len(page) >= 1<<20 {
		t.Errorf("the page is %d bytes, budget 1 MB", len(page))
	}
}
