package web

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/store"
)

// The failure paths a person can hit (task 7.6): every one answers with a
// sentence, never a bare Go error, whether the page is HTML or JSON.

func TestInternalErrorsAreSentences(t *testing.T) {
	s := newTestServer(t)
	c := login(t, s)
	// the session still checks; every query behind a page fails from here on
	if _, err := s.deps.DB.Writer().Exec(`DROP TABLE signature_occurrences; DROP TABLE events; DROP TABLE signatures; DROP TABLE submissions;`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{"/", "Could not list submissions."},
		{"/analysis", "Could not"},
	} {
		res := do(t, s, "GET", tc.path, opts{cookie: c})
		body := readBody(res)
		if res.StatusCode != 500 || !strings.Contains(body, tc.want) || strings.Contains(body, "no such table") || strings.Contains(body, "sql:") {
			t.Errorf("GET %s with the tables gone = %d %q", tc.path, res.StatusCode, body[:min(len(body), 300)])
		}
	}
	res := do(t, s, "GET", "/api/timeline?mode=upload", opts{cookie: c})
	var out struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); res.StatusCode != 500 || err != nil || !strings.HasSuffix(out.Error, ".") || strings.Contains(out.Error, "no such table") {
		t.Errorf("the API failure = %d %v %+v, want a JSON sentence", res.StatusCode, err, out)
	}
	// and with the database closed, the session check itself answers in a sentence
	s.deps.DB.Close()
	res = do(t, s, "GET", "/", opts{cookie: c})
	if body := readBody(res); res.StatusCode != 500 || !strings.Contains(body, "Could not check the session; try again.") {
		t.Errorf("GET / with a closed database = %d %q", res.StatusCode, body[:min(len(body), 200)])
	}
}

func TestUploadWithoutFilesIsANotice(t *testing.T) {
	s, c := newPipelineServer(t)
	body, ctype := multipartUpload(t, "", map[string][]byte{})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true"})
	if res.StatusCode != 400 || !strings.Contains(readBody(res), "No files were included in the upload.") {
		t.Errorf("empty upload = %d", res.StatusCode)
	}
}

func TestRuleActionsOnAMissingRuleAreNotFound(t *testing.T) {
	s, c := rulesServer(t)
	valid := url.Values{"name": {"Gone"}, "kind": {"rule"}, "scope": {"logger"}, "severity": {"low"}, "min_count": {"1"}, "msg_regex": {"x"}, "platform": {"android"}}
	for _, tc := range []struct {
		method, path string
		form         url.Values
	}{{"POST", "/rules/999/clone", nil}, {"POST", "/rules/999/toggle", nil}, {"DELETE", "/rules/999", nil}, {"PUT", "/rules/999", valid}} {
		res := do(t, s, tc.method, tc.path, opts{cookie: c, htmx: true, form: tc.form})
		body := readBody(res)
		if res.StatusCode != 404 || !strings.Contains(body, "There is no rule with that id.") {
			t.Errorf("%s %s = %d %q, want 404 and the sentence", tc.method, tc.path, res.StatusCode, body[:min(len(body), 200)])
		}
	}
	// the editor for a new rule renders blank, with every field
	res := do(t, s, "GET", "/rules?edit=new", opts{cookie: c, htmx: true})
	page := readBody(res)
	for _, want := range []string{`aria-label="New rule"`, `id="r-tag"`, `id="r-msg"`, `id="r-platform"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the new-rule editor lacks %s", want)
		}
	}
}

func TestSearchWithoutTheLogOnDiskIsASentence(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadMock(t, s, c)
	waitReady(t, s, id)
	dir, _ := s.deps.Files.SubmissionDir(id)
	if err := os.Remove(filepath.Join(dir, "log.txt")); err != nil {
		t.Fatal(err)
	}
	res := do(t, s, "GET", "/api/submissions/"+id+"/search?section=logger&q=Disconnected", opts{cookie: c})
	body := readBody(res)
	if res.StatusCode < 400 || !strings.Contains(body, "log") || !strings.Contains(body, ".") || strings.Contains(body, "no such file") {
		t.Errorf("search with the log gone = %d %q", res.StatusCode, clipPage(body))
	}
}

// TestLinesCarryTheirEvents: the lines API marks the lines an event covers
// with the event's id, and only in the event's own stream.
func TestLinesCarryTheirEvents(t *testing.T) {
	s, c := newAnalysisServer(t)
	id := uploadMock(t, s, c)
	waitReady(t, s, id)
	evs, _, err := s.deps.DB.EventsFor(t.Context(), id, store.EventFilter{})
	if err != nil || len(evs) == 0 {
		t.Fatalf("events: %v %d", err, len(evs))
	}
	var want store.Event
	for _, e := range evs {
		if e.Section == 0 && e.LineStart > 0 {
			want = e
			break
		}
	}
	if want.ID == 0 {
		t.Fatal("no LOGGER event with a line")
	}
	res := do(t, s, "GET", "/api/submissions/"+id+"/lines?section=logger&line="+itoa64(want.LineStart)+"&limit=1", opts{cookie: c})
	var resp struct {
		Lines []struct {
			N  int     `json:"n"`
			Ev []int64 `json:"ev"`
		} `json:"lines"`
	}
	if err := json.NewDecoder(res.Body).Decode(&resp); err != nil || len(resp.Lines) == 0 {
		t.Fatalf("lines: %v %+v", err, resp)
	}
	found := false
	for _, ev := range resp.Lines[0].Ev {
		if ev == want.ID {
			found = true
		}
	}
	if resp.Lines[0].N != int(want.LineStart) || !found {
		t.Errorf("line %d carries events %v, want %d", resp.Lines[0].N, resp.Lines[0].Ev, want.ID)
	}
	// the other stream does not carry it
	res = do(t, s, "GET", "/api/submissions/"+id+"/lines?section=logcat&offset=0&limit=200", opts{cookie: c})
	var logcat struct {
		Lines []struct {
			Ev []int64 `json:"ev"`
		} `json:"lines"`
	}
	_ = json.NewDecoder(res.Body).Decode(&logcat)
	for _, ln := range logcat.Lines {
		for _, ev := range ln.Ev {
			if ev == want.ID {
				t.Errorf("a LOGCAT line carries the LOGGER event %d", want.ID)
			}
		}
	}
}
