package web

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/store"
)

// A report that holds only the tester's message (task 13.4): accepted,
// kept apart from the reports with logs on the list, and shown as a
// message with no viewer, no poll and no download.
func TestAMessageOnlyReportIsKeptApart(t *testing.T) {
	s, c := newPipelineServer(t)
	zipBytes, err := os.ReadFile("../../testdata/android/message-only.zip")
	if err != nil {
		t.Fatal(err)
	}

	// the receipt says what it is, and still opens it
	body, ctype := multipartUpload(t, "", map[string][]byte{"message-only.zip": zipBytes})
	frag := readBody(postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true"}))
	if !strings.Contains(frag, "Message only, no log — <a href=\"/submissions/") || strings.Contains(frag, "Queued") {
		t.Fatalf("receipt = %q", frag)
	}
	recent, _ := s.deps.DB.RecentSubmissions(t.Context(), 5)
	if len(recent) != 1 || recent[0].ParseStatus != store.StatusMessage {
		t.Fatalf("recent = %+v", recent)
	}
	id := recent[0].ID

	// and as JSON, for a script
	ios, _ := os.ReadFile("../../testdata/ios/message-only.zip")
	body, ctype = multipartUpload(t, "", map[string][]byte{"ios.zip": ios})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ Name, Status, ID string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 || out[0].Status != "message" || out[0].ID == "" {
		t.Fatalf("json = %+v %v", out, err)
	}

	// the list's default leaves both out, and says where they are
	list := readBody(do(t, s, "GET", "/", opts{cookie: c}))
	if strings.Contains(list, `data-id="`+id+`"`) {
		t.Error("the default list shows a message-only report")
	}
	if !strings.Contains(list, "No reports with logs.") || !strings.Contains(list, "2 reports hold only the tester") || !strings.Contains(list, `href="/?kind=messages"`) {
		t.Errorf("empty state does not point to the messages: %s", between(list, `id="submissions-list"`, "</p>"))
	}
	if strings.Contains(list, "No reports yet") {
		t.Error("the empty state says the database is empty")
	}
	if !strings.Contains(list, `<select name="kind" aria-label="Kind">`) || !strings.Contains(list, "messages only (2)") {
		t.Error("the Kind select is missing")
	}

	// under a filter, the empty state counts the messages that filter shows,
	// and says nothing of them when it shows none
	list = readBody(do(t, s, "GET", "/?platform=ios", opts{cookie: c}))
	if !strings.Contains(list, "No reports with logs match these filters.") || !strings.Contains(list, "1 report holds only the tester") || !strings.Contains(list, `href="/?kind=messages&amp;platform=ios"`) {
		t.Errorf("filtered empty state: %s", between(list, `id="submissions-list"`, "</p>"))
	}
	list = readBody(do(t, s, "GET", "/?severity=critical", opts{cookie: c}))
	if strings.Contains(list, "only the tester") || !strings.Contains(list, "No submissions match these filters.") {
		t.Errorf("a filter no message matches still points to messages: %s", between(list, `id="submissions-list"`, "</p>"))
	}

	// messages only: the rows, a chip, the file name for a device, the message
	list = readBody(do(t, s, "GET", "/?kind=messages", opts{cookie: c}))
	if !strings.Contains(list, `data-id="`+id+`"`) || !strings.Contains(list, `>message-only.zip</a>`) || !strings.Contains(list, "Messages arrive late unless I open the app") {
		t.Error("messages only does not list the report with its file name and message")
	}
	if !strings.Contains(list, `badge-status-message">message only<`) || !strings.Contains(list, `Kind: <strong>messages only</strong>`) || !strings.Contains(list, `value="messages" selected`) {
		t.Error("badge, chip or selected option missing")
	}
	if strings.Contains(list, "every 3s") || strings.Contains(list, "Unknown device") {
		t.Error("a message row polls or claims an unknown device")
	}
	if all := readBody(do(t, s, "GET", "/?kind=all", opts{cookie: c})); !strings.Contains(all, `data-id="`+id+`"`) || !strings.Contains(all, "reports and messages") {
		t.Error("kind=all does not show the report")
	}

	// the report's page: the message and the notice, no poll, no viewer, no download
	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	for _, want := range []string{"This report holds only the tester's message", "Messages arrive late unless I open the app", `<span class="v">message-only.zip</span>`, `<span class="k">Platform</span><span class="v">Android</span>`, `badge-status-message">message only<`, `id="job-status"`, `hx-get="/submissions/` + id + `/delete-confirm"`} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, not := range []string{"every 2s", `role="tablist" id="tabs"`, "/download", "Rescan"} {
		if strings.Contains(page, not) {
			t.Errorf("page has %q", not)
		}
	}
	// and Delete still works
	if res := do(t, s, "DELETE", "/submissions/"+id, opts{cookie: c, htmx: true}); res.StatusCode >= 300 {
		t.Errorf("delete = %d", res.StatusCode)
	}
	if _, err := s.deps.DB.GetSubmission(t.Context(), id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}

func TestKindParamsAndLabels(t *testing.T) {
	for raw, want := range map[string]string{"": "", "messages": "messages", "all": "all", "junk": ""} {
		lq := listParams(httptest.NewRequest("GET", "/?kind="+raw, nil))
		if lq.Kind != want {
			t.Errorf("kind=%q read as %q", raw, lq.Kind)
		}
		if got := lq.Values(1).Get("kind"); got != want {
			t.Errorf("kind=%q written back as %q", raw, got)
		}
		if lq.Active() != (want != "") {
			t.Errorf("kind=%q active = %v", raw, lq.Active())
		}
	}
	if kindLabel("") != "reports with logs" || kindLabel(store.KindMessages) != "messages only" || kindLabel(store.KindAll) != "reports and messages" {
		t.Error("kind labels")
	}
	if statusLabel(store.StatusMessage) != "message only" || statusLabel("ready") != "ready" {
		t.Error("status labels")
	}
}

func TestImportSummaryCountsTheMessages(t *testing.T) {
	s := &Server{}
	run := &ingest.ImportRun{Receipts: []ingest.Receipt{{ID: "a"}, {ID: "b", MessageOnly: true}, {Duplicate: true}, {Err: errors.New("no")}}}
	if got := s.importViewOf(run, "").Summary; got != "2 added (1 message only), 1 already here, 1 refused" {
		t.Errorf("summary = %q", got)
	}
	run.Receipts = run.Receipts[:1]
	if got := s.importViewOf(run, "").Summary; got != "1 added, 0 already here, 0 refused" {
		t.Errorf("summary = %q", got)
	}
}
