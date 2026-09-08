package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// uploadMock pushes the mock zip through the pipeline and waits for ready.
func uploadMock(t *testing.T, s *Server, c *http.Cookie) string {
	t.Helper()
	zipBytes, err := os.ReadFile(mockZipPath)
	if err != nil {
		t.Fatal(err)
	}
	body, ctype := multipartUpload(t, "", map[string][]byte{"mock-submission.zip": zipBytes})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 {
		t.Fatalf("upload: %v %+v", err, out)
	}
	sub := waitReady(t, s, out[0].ID)
	if sub.ParseStatus != "ready" {
		t.Fatalf("status %s: %s", sub.ParseStatus, sub.ParseError)
	}
	return out[0].ID
}

func getLines(t *testing.T, s *Server, c *http.Cookie, id, query string) (linesResponse, int) {
	t.Helper()
	res := do(t, s, "GET", "/api/submissions/"+id+"/lines?"+query, opts{cookie: c})
	var out linesResponse
	if res.StatusCode == 200 {
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
	}
	return out, res.StatusCode
}

func TestLinesAPIOnMock(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadMock(t, s, c)

	// default: LOGGER, all levels, folded; a page holds 200 of the 340
	out, code := getLines(t, s, c, id, "section=logger")
	if code != 200 || out.Total != 340 || out.Matched != 340 || out.Offset != 0 || len(out.Lines) != 200 {
		t.Fatalf("logger window: %d total=%d matched=%d n=%d", code, out.Total, out.Matched, len(out.Lines))
	}
	first := out.Lines[0]
	if first.N != 669 || first.E != 200 || first.Lvl != "I" || first.Tag != "ApplicationContext" || first.Thr != "main" || first.Ver != "5.24.7.37" ||
		first.TS != "2024-10-23 13:02:28.702 GMT+03:00" || first.TSMs != 1729677748702 || first.Msg != "onCreate()" || first.Stack != 0 ||
		!strings.HasPrefix(first.Raw, "[5.24.7.37] [main ] 2024-10-23 13:02:28.702 GMT+03:00 I ApplicationContext: onCreate()") {
		t.Errorf("first item = %+v", first)
	}
	// the app updated during the log, so the stream carries two versions
	if len(out.Tags) == 0 || out.Tags[0] == "" || len(out.Versions) != 2 || out.Versions[0] != "5.24.7.37" || out.Versions[1] != "5.24.7.40" {
		t.Errorf("tags/versions = %v / %v", out.Tags, out.Versions)
	}

	// levels=W: the 24 folded W entries; the trace at 924 is the 17th, with 9 folded frames
	out, _ = getLines(t, s, c, id, "section=logger&levels=W")
	if out.Matched != 24 || len(out.Lines) != 24 || out.Total != 340 {
		t.Fatalf("W window: matched=%d n=%d total=%d", out.Matched, len(out.Lines), out.Total)
	}
	exc := out.Lines[16]
	if exc.N != 924 || exc.Stack != 9 || exc.Thr != "9362" || exc.Tag != "p" || !strings.Contains(exc.Msg, "Encountered a failing exception") {
		t.Errorf("exception item = %+v", exc)
	}
	if out.Lines[0].N != 724 || out.Lines[1].N != 743 || out.Lines[17].N != 934 || out.Lines[18].N != 935 {
		t.Errorf("W items = %d, %d, %d, %d", out.Lines[0].N, out.Lines[1].N, out.Lines[17].N, out.Lines[18].N)
	}

	// offset counts matched entries, not raw lines
	out, _ = getLines(t, s, c, id, "section=logger&levels=W&offset=1&limit=1")
	if out.Matched != 24 || out.Offset != 1 || len(out.Lines) != 1 || out.Lines[0].N != 743 {
		t.Errorf("offset semantics: %+v", out)
	}
	if out.Tags != nil {
		t.Error("tags should only travel on the first page")
	}

	// fold=0 on the stack entry: each frame is its own item
	out, _ = getLines(t, s, c, id, "section=logger&entry="+itoaT(exc.E)+"&fold=0")
	if len(out.Lines) != 10 || out.Lines[0].N != 924 || out.Lines[0].Frame || out.Lines[0].Stack != 0 {
		t.Fatalf("unfolded entry: %d items, first %+v", len(out.Lines), out.Lines[0])
	}
	for k := 1; k < 10; k++ {
		it := out.Lines[k]
		if !it.Frame || it.N != 924+k || it.E != exc.E || it.Tag != "p" {
			t.Errorf("frame %d = %+v", k, it)
		}
	}
	if !strings.HasPrefix(out.Lines[2].Msg, "\tat org.whispersystems") {
		t.Errorf("frame message = %q", out.Lines[2].Msg)
	}

	// line=N under a filter: the offset is that entry's filtered position
	out, _ = getLines(t, s, c, id, "section=logger&levels=W&line=935&limit=2")
	if out.Offset != 18 || len(out.Lines) != 2 || out.Lines[0].N != 935 {
		t.Errorf("line=935 under W: offset=%d first=%d", out.Offset, out.Lines[0].N)
	}
	out, _ = getLines(t, s, c, id, "section=logger&line=926") // inside the folded entry
	if out.Offset != 225 || out.Lines[0].N != 924 {
		t.Errorf("line=926: offset=%d first=%d", out.Offset, out.Lines[0].N)
	}
	if _, code := getLines(t, s, c, id, "section=logger&line=5"); code != 404 {
		t.Errorf("line in the prefix = %d, want 404", code)
	}

	// logcat: markers as lvl M, pid/tid thread column
	out, _ = getLines(t, s, c, id, "section=logcat")
	if out.Total != 200 || len(out.Lines) != 200 || out.Lines[0].Lvl != "M" || out.Lines[0].Msg != "--------- beginning of main" {
		t.Fatalf("logcat: total=%d first=%+v", out.Total, out.Lines[0])
	}
	if it := out.Lines[1]; it.Thr != " 6572  6572" || it.Tag != "com.example.app" || it.TS != "10-23 13:02:28.499" || it.Lvl != "I" {
		t.Errorf("logcat item = %+v", it)
	}
	// the 56 lines whose tag the app's scrubber ate keep their own time and level
	scrubbed := 0
	for _, it := range out.Lines {
		if it.Tag == "V...@..." {
			scrubbed++
		}
	}
	if scrubbed != 56 {
		t.Errorf("logcat items under the scrubbed ViewRootImpl tag = %d, want 56", scrubbed)
	}

	// tag, thread, version filters
	if out, _ = getLines(t, s, c, id, "section=logger&tags=JobRunner"); out.Matched != 57 || out.Lines[0].N != 740 || out.Lines[2].N != 743 {
		t.Errorf("tags=JobRunner: matched=%d lines=%d", out.Matched, len(out.Lines))
	}
	if out, _ = getLines(t, s, c, id, "section=logger&thread=9362"); out.Matched != 30 {
		t.Errorf("thread=9362 matched %d", out.Matched)
	}
	if out, _ = getLines(t, s, c, id, "section=logger&version=5.24.7.37"); out.Matched != 288 {
		t.Errorf("version matched %d", out.Matched)
	}
	if out, _ = getLines(t, s, c, id, "section=logger&version=0.0.0"); out.Matched != 0 || len(out.Lines) != 0 {
		t.Errorf("unknown version matched %d", out.Matched)
	}
	if out, _ = getLines(t, s, c, id, "section=logger&levels=W&tags=EmojiFiles"); out.Matched != 2 || out.Lines[0].N != 724 || out.Lines[1].N != 1063 {
		t.Errorf("combined filters: %+v", out)
	}

	// errors
	if _, code := getLines(t, s, c, id, "section=nope"); code != 400 {
		t.Errorf("bad section = %d", code)
	}
	if _, code := getLines(t, s, c, "01ARZ3NDEKTSV4RRFFQ69G5FAX", ""); code != 404 {
		t.Errorf("unknown id = %d", code)
	}
	if _, code := getLines(t, s, c, id, "entry=999"); code != 404 {
		t.Errorf("unknown entry = %d", code)
	}
	res := do(t, s, "GET", "/api/submissions/"+id+"/lines", opts{})
	if res.StatusCode != 401 {
		t.Errorf("no session = %d, want 401 for /api", res.StatusCode)
	}
}

func TestLinesAPIRebuildsAMissingIndex(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadMock(t, s, c)
	dir, _ := s.deps.Files.SubmissionDir(id)
	idx := filepath.Join(dir, "log.idx")
	if err := os.Remove(idx); err != nil {
		t.Fatal(err)
	}
	out, code := getLines(t, s, c, id, "section=logger&levels=W")
	if code != 200 || out.Matched != 24 {
		t.Fatalf("after deleting the index: %d matched=%d", code, out.Matched)
	}
	if _, err := os.Stat(idx); err != nil {
		t.Error("index not rebuilt on disk")
	}
	os.WriteFile(idx, []byte("garbage"), 0o600)
	if out, code := getLines(t, s, c, id, "section=logcat"); code != 200 || out.Total != 200 {
		t.Errorf("after corrupting the index: %d total=%d", code, out.Total)
	}
}

func TestLinesAPINotReady(t *testing.T) {
	s, c := newPipelineServer(t)
	body, ctype := multipartUpload(t, "", map[string][]byte{"broken.txt": []byte("===== SYSINFO =====\nTime : 1\n")})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID string }
	_ = json.NewDecoder(res.Body).Decode(&out)
	waitReady(t, s, out[0].ID)
	if _, code := getLines(t, s, c, out[0].ID, ""); code != 409 {
		t.Errorf("failed submission lines = %d, want 409", code)
	}
}

// TestLinesAPILargeFileLatency checks the §17 budget: a 200-entry window
// on a 15 MB log in ≤ 30 ms. Skipped with -short.
func TestLinesAPILargeFileLatency(t *testing.T) {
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

	best := time.Hour
	for k := 0; k < 5; k++ {
		start := time.Now()
		resp, code := getLines(t, s, c, out[0].ID, "section=logger&levels=I&offset=50000&limit=200")
		if code != 200 || len(resp.Lines) != 200 {
			t.Fatalf("window: %d n=%d", code, len(resp.Lines))
		}
		if d := time.Since(start); d < best {
			best = d
		}
	}
	t.Logf("200-entry filtered window on %d entries: best of 5 = %s", sub.EntryCount, best.Round(time.Microsecond))
	if best > 30*time.Millisecond {
		t.Errorf("window took %s, budget 30 ms", best)
	}
}

func itoaT(n int) string { return strings.TrimSpace(strings.Repeat(" ", 0) + intToStr(n)) }

func intToStr(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

var _ = context.Background
