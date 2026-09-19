package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"testing"
	"time"
)

func getSearch(t *testing.T, s *Server, c *http.Cookie, id, query string) (searchResponse, int, string) {
	t.Helper()
	res := do(t, s, "GET", "/api/submissions/"+id+"/search?"+query, opts{cookie: c})
	body := readBody(res)
	var out searchResponse
	if res.StatusCode == 200 {
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out, res.StatusCode, body
}

func TestSearchAPIOnMock(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadMock(t, s, c)

	// the 4.4 acceptance: the failing job's id → 4 lines; Job (failed|finished) → 25
	out, code, _ := getSearch(t, s, c, id, "section=logger&q="+url.QueryEscape("JOB::c0d2429f"))
	if code != 200 || out.Total != 4 || out.Visible != 4 || out.Truncated || len(out.Matches) != 4 {
		t.Fatalf("JOB search: %d %+v", code, out)
	}
	if out.Matches[0].N != 827 || out.Matches[1].N != 884 || out.Matches[2].N != 924 || out.Matches[3].N != 935 || !out.Matches[0].V {
		t.Errorf("matches = %+v", out.Matches)
	}
	out, _, _ = getSearch(t, s, c, id, "section=logger&regex=1&q="+url.QueryEscape("Job (failed|finished)"))
	if out.Total != 25 {
		t.Errorf("regex search total = %d, want 25", out.Total)
	}

	// case: insensitive by default, sensitive on request
	out, _, _ = getSearch(t, s, c, id, "section=logger&q=rate+limit+exceeded")
	if out.Total != 2 || out.Matches[0].N != 834 || out.Matches[1].N != 971 {
		t.Errorf("insensitive: %+v", out)
	}
	out, _, _ = getSearch(t, s, c, id, "section=logger&case=1&q=rate+limit+exceeded")
	if out.Total != 0 {
		t.Errorf("sensitive lower-case query should not match: %+v", out)
	}
	out, _, _ = getSearch(t, s, c, id, "section=logger&regex=1&q="+url.QueryEscape("Run Attempt: \\d+/Unlimited"))
	if out.Total != 12 {
		t.Errorf("regex Run Attempt total = %d, want 12", out.Total)
	}

	// visibility under the viewer's filters: of the 63 LOGGER lines naming
	// JobRunner, the 7 inside W entries stay visible — five W JobRunner
	// lines and the two JobRunner.run frames of the W trace at 924
	out, _, _ = getSearch(t, s, c, id, "section=logger&levels=W&q=JobRunner")
	if out.Total != 63 || out.Visible != 7 {
		t.Errorf("under levels=W: total=%d visible=%d", out.Total, out.Visible)
	}
	wLines := map[int]bool{743: true, 749: true, 753: true, 932: true, 933: true, 935: true, 985: true}
	for _, m := range out.Matches {
		if m.V != wLines[m.N] {
			t.Errorf("match %d visible=%v", m.N, m.V)
		}
	}

	// frames inside a folded entry are searchable and report the entry
	out, _, _ = getSearch(t, s, c, id, "section=logger&q=downloadProfileAvatar")
	if out.Total != 2 || out.Matches[0].N != 926 || out.Matches[1].N != 927 {
		t.Errorf("frame search: %+v", out)
	}
	lines, _ := getLines(t, s, c, id, "section=logger&levels=W")
	if out.Matches[0].E != lines.Lines[16].E || lines.Lines[16].N != 924 {
		t.Errorf("the frame's entry index %d should be the exception entry %d", out.Matches[0].E, lines.Lines[16].E)
	}

	// logcat section: LOGGER's onCreate() lines must not appear, the E line does
	out, _, _ = getSearch(t, s, c, id, "section=logcat&q=onCreate")
	if out.Total != 0 {
		t.Errorf("logcat search for a LOGGER-only word: %+v", out)
	}
	out, _, _ = getSearch(t, s, c, id, "section=logcat&q=jdwp")
	if out.Total != 1 || out.Matches[0].N != 467 {
		t.Errorf("logcat search: %+v", out)
	}

	// limit / truncation
	out, _, _ = getSearch(t, s, c, id, "section=logger&q=5.24.7&limit=5")
	if len(out.Matches) != 5 || !out.Truncated {
		t.Errorf("limit: %d truncated=%v", len(out.Matches), out.Truncated)
	}

	// errors
	if _, code, body := getSearch(t, s, c, id, "q=x"); code != 400 || !bytes.Contains([]byte(body), []byte("at least 2 characters")) {
		t.Errorf("1-char query = %d %s", code, body)
	}
	if _, code, body := getSearch(t, s, c, id, "regex=1&q="+url.QueryEscape("Job (")); code != 400 || !bytes.Contains([]byte(body), []byte("The regular expression is not valid: missing closing ) in `Job (`.")) {
		t.Errorf("bad regex = %d %s", code, body)
	}
	if _, code, _ := getSearch(t, s, c, id, "section=nope&q=ab"); code != 400 {
		t.Errorf("bad section = %d", code)
	}
	if _, code, _ := getSearch(t, s, c, "01ARZ3NDEKTSV4RRFFQ69G5FAX", "q=ab"); code != 404 {
		t.Errorf("unknown id = %d", code)
	}
	if res := do(t, s, "GET", "/api/submissions/"+id+"/search?q=ab", opts{}); res.StatusCode != 401 {
		t.Errorf("no session = %d", res.StatusCode)
	}
}

// TestRelatedAPIOnMock runs on the synthetic prefix fixture: the real
// export records no jobs, so the JOBS row and the lines that name its id
// live in testdata/android/synthetic/prefix-rows.txt (lines 520–523).
func TestRelatedAPIOnMock(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadFile(t, s, c, "../../testdata/android/synthetic/prefix-rows.txt")

	res := do(t, s, "GET", "/api/submissions/"+id+"/related?job="+url.QueryEscape("JOB::b8e2c4d6-1a3f-4b5c-9d7e-2f4a6b8c0d1e"), opts{cookie: c})
	if res.StatusCode != 200 {
		t.Fatalf("related = %d: %s", res.StatusCode, readBody(res))
	}
	var out struct {
		Jobs []struct {
			JobID       string `json:"job_id"`
			FactoryKey  string `json:"factory_key"`
			RunAttempt  int    `json:"run_attempt"`
			Constraints []struct {
				FactoryKey string `json:"factory_key"`
			} `json:"constraints"`
		} `json:"jobs"`
		Lines []lineItem `json:"lines"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	// the acceptance: the JOBS row (AttachmentDownloadJob) plus its constraint, and the 4 lines
	if len(out.Jobs) != 1 || out.Jobs[0].FactoryKey != "AttachmentDownloadJob" || out.Jobs[0].RunAttempt != 1 || len(out.Jobs[0].Constraints) != 1 || out.Jobs[0].Constraints[0].FactoryKey != "NetworkConstraint" {
		t.Errorf("jobs = %+v", out.Jobs)
	}
	if len(out.Lines) != 4 || out.Lines[0].N != 520 || out.Lines[1].N != 521 || out.Lines[2].N != 522 || out.Lines[3].N != 523 {
		t.Errorf("lines = %d: %+v", len(out.Lines), out.Lines)
	}
	if out.Lines[2].Tag != "AttachmentDownloadJob" || out.Lines[2].Lvl != "W" || out.Lines[3].Tag != "JobRunner" {
		t.Errorf("line items wrong: %+v", out.Lines)
	}

	// a short id prefix matches the same job
	res = do(t, s, "GET", "/api/submissions/"+id+"/related?job=JOB::b8e2c4d6", opts{cookie: c})
	_ = json.NewDecoder(res.Body).Decode(&out)
	if len(out.Jobs) != 1 || len(out.Lines) != 4 {
		t.Errorf("prefix id: jobs=%d lines=%d", len(out.Jobs), len(out.Lines))
	}

	// recipient: every line naming RecipientId::42 (521 downloading, 524
	// sending), no jobs; word boundary, so 4 matches only RecipientId::4
	res = do(t, s, "GET", "/api/submissions/"+id+"/related?recipient=42", opts{cookie: c})
	_ = json.NewDecoder(res.Body).Decode(&out)
	if len(out.Lines) != 2 || out.Lines[0].N != 521 || out.Lines[1].N != 524 || len(out.Jobs) != 0 {
		t.Errorf("recipient 42: lines=%+v jobs=%d", out.Lines, len(out.Jobs))
	}
	res = do(t, s, "GET", "/api/submissions/"+id+"/related?recipient=4", opts{cookie: c})
	_ = json.NewDecoder(res.Body).Decode(&out)
	if len(out.Lines) != 1 || out.Lines[0].N != 524 {
		t.Errorf("recipient 4 must match RecipientId::4 alone, not RecipientId::42: %+v", out.Lines)
	}

	for _, bad := range []string{"", "job=nope", "recipient=abc"} {
		if res := do(t, s, "GET", "/api/submissions/"+id+"/related?"+bad, opts{cookie: c}); res.StatusCode != 400 {
			t.Errorf("related?%s = %d", bad, res.StatusCode)
		}
	}
}

// TestSearchLargeFileLatency: a 15 MB search in ≤ 150 ms (§17). Skipped with -short.
func TestSearchLargeFileLatency(t *testing.T) {
	if testing.Short() {
		t.Skip("large-file check")
	}
	s, c := newPipelineServer(t)
	raw, _ := os.ReadFile("../../testdata/android/debuglog-mock-5.24.7.40.txt")
	i := bytes.Index(raw, []byte("========= LOGGER =========="))
	var big bytes.Buffer
	big.Write(raw[:i])
	lines := bytes.Split(bytes.TrimRight(raw[i:], "\n"), []byte("\n"))
	big.Write(lines[0])
	big.WriteByte('\n')
	for big.Len() < 15<<20 {
		for _, l := range lines[1:] {
			big.Write(l)
			big.WriteByte('\n')
		}
	}
	body, ctype := multipartUpload(t, "", map[string][]byte{"big.txt": big.Bytes()})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID string }
	_ = json.NewDecoder(res.Body).Decode(&out)
	sub := waitReady(t, s, out[0].ID)
	if sub.ParseStatus != "ready" {
		t.Fatal(sub.ParseError)
	}

	// plain (case-sensitive), case-insensitive, regex, no match. The first
	// three must find something: a query that matches nothing measures a
	// no-match scan, not a search (task 8.2 — "Disconnected" stopped
	// matching when the SIF-76 oracle replaced the 2021 mock).
	for _, tc := range []struct {
		q    string
		hits bool
	}{
		{"case=1&q=JobRunner", true},
		{"q=jobrunner", true},
		{"regex=1&q=" + url.QueryEscape(`Job (failed|finished)`), true},
		{"q=" + url.QueryEscape("no such text anywhere"), false},
	} {
		q := tc.q
		best := time.Hour
		var total int
		for k := 0; k < 3; k++ {
			start := time.Now()
			resp, code, _ := getSearch(t, s, c, out[0].ID, "section=logger&limit=5000&"+q)
			if code != 200 {
				t.Fatalf("%s: %d", q, code)
			}
			total = resp.Total
			if d := time.Since(start); d < best {
				best = d
			}
		}
		t.Logf("%-45s %6d matches, best of 3 = %s", q, total, best.Round(time.Millisecond))
		if tc.hits && total == 0 {
			t.Errorf("%s matched nothing; the budget must be measured on a query that finds lines", q)
		}
		if !tc.hits && total != 0 {
			t.Errorf("%s matched %d lines, want none", q, total)
		}
		if best > 150*time.Millisecond {
			t.Errorf("%s took %s, budget 150 ms", q, best)
		}
	}
}

// TestThreadsAPIOnMock: the hover map equals the mock's THREADS section.
func TestThreadsAPIOnMock(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadMock(t, s, c)
	res := do(t, s, "GET", "/api/threads/"+id, opts{cookie: c})
	var got map[string]string
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil || res.StatusCode != 200 {
		t.Fatalf("threads = %d %v", res.StatusCode, err)
	}
	raw, _ := os.ReadFile("../../testdata/android/debuglog-mock-5.24.7.40.txt")
	want := map[string]string{}
	in := false
	for _, l := range bytes.Split(raw, []byte("\n")) {
		if bytes.HasPrefix(l, []byte("=====")) {
			in = bytes.Contains(l, []byte(" THREADS "))
			continue
		}
		if m := threadLine.FindSubmatch(l); in && m != nil {
			want[string(m[1])] = string(m[2])
		}
	}
	if len(want) == 0 || len(got) != len(want) {
		t.Fatalf("got %d threads, the mock lists %d", len(got), len(want))
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("thread %s = %q, want %q", k, got[k], v)
		}
	}
	if res := do(t, s, "GET", "/api/threads/01ARZ3NDEKTSV4RRFFQ69G5FAX", opts{cookie: c}); res.StatusCode != 404 {
		t.Errorf("unknown id = %d", res.StatusCode)
	}
}

var threadLine = regexp.MustCompile(`^\[(\d+)\] (.*)$`)
