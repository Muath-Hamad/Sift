package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// seedList inserts four submissions that between them exercise every
// filter: two platforms, three devices, a failed parse, a clean one, and
// upload dates spread over the last hundred days.
func seedList(t *testing.T, s *Server) (ids [4]string) {
	t.Helper()
	ctx := context.Background()
	w := s.deps.DB.Writer()
	now := time.Now()
	day := 24 * time.Hour
	type row struct {
		id, platform, status, manu, model, os, app, msg, name, errText string
		uploaded                                                       time.Time
		cs, ce, offset                                                 int64
		crash, errs, exc                                               int
		worst                                                          string
	}
	// content spans: A is the mock's; B straddles midnight (23:30 → 00:30 UTC on 2021-10-05/06)
	rows := []row{
		{"01A00000000000000000000000", "android", "ready", "Google", "Pixel 4a", "11", "5.24.7", "Attachments keep failing to download on wifi", "debuglog-a.zip", "", now.Add(-1 * day), 1633453804011, 1633454380455, -240, 0, 0, 1, "medium"},
		{"01B00000000000000000000000", "ios", "ready", "Apple", "iPhone 12", "15.1", "5.24.7", "Crashed twice while sending a voice note", "iphone.zip", "", now.Add(-2 * day), 1633476600000, 1633480200000, 0, 1, 2, 3, "critical"},
		{"01C00000000000000000000000", "android", "failed", "", "", "", "", "", "broken.zip", "Could not parse LOGGER section: line 4021 did not match grammar", now.Add(-40 * day), 0, 0, 0, 0, 0, 0, ""},
		{"01D00000000000000000000000", "android", "ready", "Samsung", "Galaxy S21", "12", "5.24.6", "", "old.zip", "", now.Add(-100 * day), 1633453804011, 1633454380455, -240, 0, 0, 0, ""},
	}
	for i, r := range rows {
		ids[i] = r.id
		if _, err := w.ExecContext(ctx, `INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, user_message,
			platform, parse_status, parse_error, manufacturer, model, os_version, app_version, content_start, content_end, utc_offset_min,
			crash_count, error_count, exception_count, worst_severity)
			VALUES (?, ?, ?, 'zip', ?, 100, NULLIF(?, ''), ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''),
			NULLIF(?, 0), NULLIF(?, 0), ?, ?, ?, ?, NULLIF(?, ''))`,
			r.id, r.uploaded.UnixMilli(), r.name, "sha-"+r.id, r.msg, r.platform, r.status, r.errText, r.manu, r.model, r.os, r.app,
			r.cs, r.ce, r.offset, r.crash, r.errs, r.exc, r.worst); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

func getList(t *testing.T, s *Server, c *http.Cookie, query string) string {
	t.Helper()
	res := do(t, s, "GET", "/submissions?"+query, opts{cookie: c, htmx: true})
	if res.StatusCode != 200 {
		t.Fatalf("GET /submissions?%s = %d", query, res.StatusCode)
	}
	return readBody(res)
}

// rowIDs returns the submission ids in the order the fragment lists them.
func rowIDs(body string) []string {
	var ids []string
	for _, part := range strings.Split(body, `<tr data-id="`)[1:] {
		ids = append(ids, part[:26])
	}
	return ids
}

func TestSubmissionsListFilters(t *testing.T) {
	s, c := newPipelineServer(t)
	ids := seedList(t, s)
	A, B, C, D := ids[0], ids[1], ids[2], ids[3]

	cases := []struct {
		query string
		want  []string
	}{
		{"", []string{A, B, C, D}}, // no range = all, newest first
		{"platform=ios", []string{B}},
		{"platform=android", []string{A, C, D}},
		{"version=5.24.6", []string{D}},
		{"os=" + url.QueryEscape("iOS 15.1"), []string{B}},
		{"os=" + url.QueryEscape("Android 12"), []string{D}},
		{"device=" + url.QueryEscape("Apple iPhone 12"), []string{B}},
		{"severity=critical", []string{B}},
		{"severity=medium", []string{A}},
		{"severity=clean", []string{D}},
		{"q=wifi", []string{A}},            // user message
		{"q=broken", []string{C}},          // file name
		{"q=" + url.QueryEscape("%"), nil}, // LIKE metacharacters are literal
		{"range=7d", []string{A, B}},
		{"range=30d", []string{A, B}},
		{"range=90d", []string{A, B, C}},
		{"range=all", []string{A, B, C, D}},
		// content mode: B's span straddles 2021-10-05/06 UTC; a window on the 6th alone still catches it
		{"mode=content&from=1633478400000&to=1633564799000", []string{B}},
		{"mode=content&from=1633564800000", nil},
		{"platform=android&severity=clean&range=all", []string{D}},
	}
	for _, tc := range cases {
		got := rowIDs(getList(t, s, c, tc.query))
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("?%s → %v, want %v", tc.query, got, tc.want)
		}
	}

	// the count and the empty-but-filtered state
	if body := getList(t, s, c, "q=nothing-matches"); !strings.Contains(body, "No submissions match these filters.") || !strings.Contains(body, "0 submissions") {
		t.Errorf("filtered empty state missing: %s", body)
	}
	if body := getList(t, s, c, ""); !strings.Contains(body, "4 submissions") {
		t.Error("count missing")
	}
}

// TestSubmissionsListReasonFilter (task 10.2): the Android feedback form's
// reason is a filter of its own, offered from the reasons on file, kept by
// the pager and the refresh link, and a report without one is not hidden
// while the filter is "any".
func TestSubmissionsListReasonFilter(t *testing.T) {
	s, c := newPipelineServer(t)
	ids := seedList(t, s)
	A, B, C, D := ids[0], ids[1], ids[2], ids[3]
	if _, err := s.deps.DB.Writer().ExecContext(context.Background(),
		`UPDATE submissions SET feedback_reason = CASE id WHEN ? THEN 'Something''s not working' WHEN ? THEN 'Other' END`, A, D); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"", []string{A, B, C, D}},
		{"reason=" + url.QueryEscape("Something's not working"), []string{A}},
		{"reason=Other", []string{D}},
		{"reason=Other&platform=ios", nil},
		{"reason=" + url.QueryEscape("Feature request"), nil},
	} {
		if got := rowIDs(getList(t, s, c, tc.query)); strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("?%s → %v, want %v", tc.query, got, tc.want)
		}
	}
	if body := getList(t, s, c, "reason="+url.QueryEscape("Feature request")); !strings.Contains(body, "No submissions match these filters.") {
		t.Error("a reason no report carries should show the filtered empty state")
	}
	// the refresh and next-page links keep the reason
	if body := getList(t, s, c, "reason=Other&limit=1"); !strings.Contains(body, "reason=Other") {
		t.Errorf("the list's links drop the reason: %s", body)
	}

	page := readBody(do(t, s, "GET", "/submissions?reason=Other", opts{cookie: c}))
	want := `<select name="reason" aria-label="Reason"><option value="">any</option><option selected>Other</option><option>Something&#39;s not working</option></select>`
	if !strings.Contains(page, want) {
		t.Errorf("the Reason select should offer the reasons on file with the current one selected; page has %s", between(page, `name="reason"`, `</select>`))
	}
	// no report with a reason, no select
	if _, err := s.deps.DB.Writer().ExecContext(context.Background(), `UPDATE submissions SET feedback_reason = NULL`); err != nil {
		t.Fatal(err)
	}
	if page := readBody(do(t, s, "GET", "/submissions", opts{cookie: c})); strings.Contains(page, `name="reason"`) {
		t.Error("the Reason select is shown with no reason on file")
	}
}

func TestSubmissionsListRows(t *testing.T) {
	s, c := newPipelineServer(t)
	ids := seedList(t, s)
	body := getList(t, s, c, "")

	for _, want := range []string{
		`<a href="/submissions/` + ids[0] + `">Google Pixel 4a</a>`, "Android 11", "iOS 15.1", "Apple iPhone 12",
		"Oct 5 · 0d", // A's span: one day in its own zone
		`badge-sev-medium">medium`, `badge-sev-critical">critical`, `badge-sev-clean">clean`,
		"“Attachments keep failing to download on wifi”",
		// the failed row: dashes, the sentence, Retry
		`badge-status-failed">failed`, "Could not parse LOGGER section: line 4021 did not match grammar", `hx-post="/submissions/` + ids[2] + `/retry?from=list"`, ">Retry<",
		`class="num dim">0<`, "1–4 of 4",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("list is missing %q", want)
		}
	}
	if strings.Contains(body, "Older") {
		t.Error("a single page must not offer Older")
	}

	// pagination
	p1 := getList(t, s, c, "limit=2")
	if got := rowIDs(p1); len(got) != 2 || !strings.Contains(p1, "1–2 of 4") || !strings.Contains(p1, "page=2") {
		t.Errorf("page 1: %v %s", got, p1)
	}
	p2 := getList(t, s, c, "limit=2&page=2")
	if got := rowIDs(p2); strings.Join(got, ",") != ids[2]+","+ids[3] || !strings.Contains(p2, "3–4 of 4") || strings.Contains(p2, "Older") {
		t.Errorf("page 2: %v", got)
	}

	// the full page carries the filter bar with the current values and the list
	page := readBody(do(t, s, "GET", "/submissions?platform=ios&severity=critical", opts{cookie: c}))
	for _, want := range []string{"<html", `id="filters"`, `<option value="ios" selected>`, `<option value="critical" selected>`, `data-fragment="submissions-list"`, "1 submission<"} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	// GET / is the same page
	if home := readBody(do(t, s, "GET", "/", opts{cookie: c})); !strings.Contains(home, `data-fragment="submissions-list"`) || !strings.Contains(home, "4 submissions") {
		t.Error("home page does not carry the list")
	}
}

func TestSubmissionsListEmptyAndDelete(t *testing.T) {
	s, c := newPipelineServer(t)
	if body := readBody(do(t, s, "GET", "/", opts{cookie: c})); !strings.Contains(body, "No reports yet. Drop a zip to get started.") || strings.Contains(body, `enctype="multipart/form-data" hidden`) {
		t.Errorf("empty state: %s", body)
	}

	ids := seedList(t, s)
	// the upload section is closed once there are submissions, open on request
	if body := readBody(do(t, s, "GET", "/", opts{cookie: c})); !strings.Contains(body, `id="upload" data-fragment="upload" method="post" action="/submissions" enctype="multipart/form-data" hidden`) {
		t.Error("upload section should start closed")
	}
	if body := readBody(do(t, s, "GET", "/?upload=1", opts{cookie: c})); strings.Contains(body, `id="upload" data-fragment="upload" method="post" action="/submissions" enctype="multipart/form-data" hidden`) {
		t.Error("?upload=1 should open the upload section")
	}

	// inline confirm row, then delete from the list: the list refreshes itself
	confirm := readBody(do(t, s, "GET", "/submissions/"+ids[3]+"/delete-confirm?from=list", opts{cookie: c, htmx: true}))
	if !strings.HasPrefix(confirm, `<tr class="sub wide"`) || !strings.Contains(confirm, `hx-delete="/submissions/`+ids[3]+`?from=list"`) || !strings.Contains(confirm, ">Keep<") {
		t.Errorf("confirm row: %s", confirm)
	}
	res := do(t, s, "DELETE", "/submissions/"+ids[3]+"?from=list", opts{cookie: c, htmx: true})
	if res.StatusCode != 200 || res.Header.Get("HX-Trigger") != "submission-updated" || res.Header.Get("HX-Redirect") != "" {
		t.Errorf("delete from list = %d %v", res.StatusCode, res.Header)
	}
	if got := rowIDs(getList(t, s, c, "")); len(got) != 3 {
		t.Errorf("after delete: %v", got)
	}
	// retry from the list answers the same way. The worker takes the row
	// at once and, with no stored log, fails it again — maybe before any
	// GET could see it queued, so the queued list is tested on its own,
	// with no worker (11.10). Here: once settled, the list stops polling.
	res = do(t, s, "POST", "/submissions/"+ids[2]+"/retry?from=list", opts{cookie: c, htmx: true})
	if res.StatusCode != 200 || res.Header.Get("HX-Trigger") != "submission-updated" {
		t.Errorf("retry from list = %d %v", res.StatusCode, res.Header)
	}
	if sub := waitReady(t, s, ids[2]); sub.ParseStatus != "failed" || strings.Contains(sub.ParseError, "line 4021") {
		t.Errorf("the retried row settled as %s (%q): want failed again, by the worker", sub.ParseStatus, sub.ParseError)
	}
	if body := getList(t, s, c, ""); strings.Contains(body, "every 3s") {
		t.Errorf("a settled list still polls: %s", body)
	}
}

// TestAQueuedRowMakesTheListPoll (11.10): the list polls while a row is
// queued or parsing, and not when none is. No worker runs here, so
// nothing settles the row before the list is read.
func TestAQueuedRowMakesTheListPoll(t *testing.T) {
	s := newTestServer(t)
	c := login(t, s)
	ids := seedList(t, s)
	if body := getList(t, s, c, ""); strings.Contains(body, "every 3s") {
		t.Errorf("a list with nothing queued polls: %s", body)
	}
	for _, status := range []string{"queued", "parsing"} {
		if _, err := s.deps.DB.Writer().ExecContext(context.Background(), `UPDATE submissions SET parse_status = ? WHERE id = ?`, status, ids[2]); err != nil {
			t.Fatal(err)
		}
		if body := getList(t, s, c, ""); !strings.Contains(body, "every 3s") || !strings.Contains(body, "badge-status-"+status) {
			t.Errorf("a %s row does not make the list poll: %s", status, body)
		}
	}
}
