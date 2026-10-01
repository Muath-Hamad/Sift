package web

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/files"
)

// TestHideLinesLikeThisOne is task 11.4 on the oracle: the row menu's
// counts, and hiding a shape, a tag, or all but one shape, through the
// lines, search and facets APIs alike.
func TestHideLinesLikeThisOne(t *testing.T) {
	s, c := newPipelineServer(t)
	if _, err := s.deps.DB.SeedRules(context.Background(), analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	id := uploadMock(t, s, c)

	// line 743: JobRunner's "Failing after surpassing its lifespan", one of three
	at, _ := getLines(t, s, c, id, "section=logger&line=743&limit=1")
	if len(at.Lines) == 0 || at.Lines[0].N != 743 {
		t.Fatalf("line 743: %+v", at.Lines)
	}
	res := do(t, s, "GET", "/api/submissions/"+id+"/like?e="+strconv.Itoa(at.Lines[0].E), opts{cookie: c})
	var like likeResponse
	if err := json.NewDecoder(res.Body).Decode(&like); err != nil || res.StatusCode != 200 {
		t.Fatalf("like: %d %v", res.StatusCode, err)
	}
	if len(like.Sig) != 16 || like.N != 3 || like.Tag != "JobRunner" || like.TagN != 57 || !strings.HasPrefix(like.Label, "JobRunner: [JOB::") || !strings.Contains(like.Label, "Failing after surpassing") {
		t.Fatalf("like = %+v", like)
	}
	// the shape across every report (11.12): its signature, one report so far
	if like.SigID == 0 || like.Reports != 1 || like.Lines != 3 {
		t.Errorf("like's signature = id %d in %d reports, %d lines; want an id in 1 report, 3 lines", like.SigID, like.Reports, like.Lines)
	} else if page := readBody(do(t, s, "GET", "/signatures/"+strconv.FormatInt(like.SigID, 10), opts{cookie: c})); !strings.Contains(page, "Failing after surpassing") || !strings.Contains(page, "Open at line 743") {
		t.Error("the like answer's signature is not the line's: its page lacks the message or line 743")
	}

	// hide the shape: its three lines go, and the first page names it
	out, _ := getLines(t, s, c, id, "section=logger&hide="+like.Sig)
	if out.Matched != 337 || out.Total != 340 {
		t.Errorf("hide: matched %d of %d, want 337 of 340", out.Matched, out.Total)
	}
	if len(out.Hidden) != 1 || out.Hidden[0] != (hiddenItem{Kind: "sig", Key: like.Sig, Label: like.Label, N: 3}) {
		t.Errorf("hidden = %+v", out.Hidden)
	}
	for _, it := range out.Lines {
		if it.N == 743 || it.N == 749 || it.N == 753 {
			t.Errorf("line %d still shows", it.N)
		}
	}
	// only the shape: just its three lines
	if out, _ := getLines(t, s, c, id, "section=logger&only="+like.Sig); out.Matched != 3 || out.Lines[0].N != 743 || out.Hidden[0].Kind != "only" {
		t.Errorf("only: matched %d, first %+v, hidden %+v", out.Matched, out.Lines, out.Hidden)
	}
	// hide the tag
	if out, _ := getLines(t, s, c, id, "section=logger&xtags=JobRunner"); out.Matched != 283 || len(out.Hidden) != 1 || out.Hidden[0] != (hiddenItem{Kind: "tag", Key: "JobRunner", Label: "JobRunner", N: 57}) {
		t.Errorf("xtags: matched %d, hidden %+v", out.Matched, out.Hidden)
	}
	// a key that is not one is dropped, as an unknown tag is
	if out, _ := getLines(t, s, c, id, "section=logger&hide=nothex&only=12"); out.Matched != 340 || out.Hidden != nil {
		t.Errorf("bad keys: matched %d, hidden %+v", out.Matched, out.Hidden)
	}
	// a later page does not repeat the names
	if out, _ := getLines(t, s, c, id, "section=logger&offset=200&hide="+like.Sig); out.Hidden != nil {
		t.Error("page two names the hides again")
	}

	// search counts the hidden ones as hidden by filters
	res = do(t, s, "GET", "/api/submissions/"+id+"/search?section=logger&q=surpassing&hide="+like.Sig, opts{cookie: c})
	var sr searchResponse
	if err := json.NewDecoder(res.Body).Decode(&sr); err != nil {
		t.Fatal(err)
	}
	// "surpassing" is on a fourth line of another shape, which stays
	if sr.Total != 4 || sr.Visible != 1 {
		t.Errorf("search under hide: %d matches, %d visible; want 4, 1", sr.Total, sr.Visible)
	}
	for _, m := range sr.Matches {
		if hid := m.N == 743 || m.N == 749 || m.N == 753; hid == m.V {
			t.Errorf("match at %d: visible %v", m.N, m.V)
		}
	}
	// the facets count them apart
	if fc, _ := getFacets(t, s, c, id, "section=logger&hide="+like.Sig); fc.Hidden != 3 || fc.Matched != 337 || fc.Total != 340 {
		t.Errorf("facets under hide: hidden %d matched %d total %d", fc.Hidden, fc.Matched, fc.Total)
	}

	// a report analysed before sidecars existed gets one built on first use
	dir, _ := s.deps.Files.SubmissionDir(id)
	side := filepath.Join(dir, files.SigIndexName)
	if err := os.Remove(side); err != nil {
		t.Fatal(err)
	}
	if out, _ := getLines(t, s, c, id, "section=logger&hide="+like.Sig); out.Matched != 337 {
		t.Errorf("without a sidecar: matched %d", out.Matched)
	}
	if _, err := os.Stat(side); err != nil {
		t.Errorf("the sidecar was not kept after it was built: %v", err)
	}
	// and a damaged one is built again
	if err := os.WriteFile(side, []byte("not a sidecar"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _ := getLines(t, s, c, id, "section=logger&only="+like.Sig); out.Matched != 3 {
		t.Errorf("with a damaged sidecar: matched %d", out.Matched)
	}

	// errors, as sentences
	for q, want := range map[string]int{"e=99999": 404, "e=-1": 404} {
		if res := do(t, s, "GET", "/api/submissions/"+id+"/like?"+q, opts{cookie: c}); res.StatusCode != want {
			t.Errorf("like?%s = %d, want %d", q, res.StatusCode, want)
		}
	}
	if res := do(t, s, "GET", "/api/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/like?e=1", opts{cookie: c}); res.StatusCode != 404 {
		t.Errorf("like on an unknown report = %d", res.StatusCode)
	}
	if res := do(t, s, "GET", "/api/submissions/"+id+"/like?e=1", opts{}); res.StatusCode != 401 {
		t.Errorf("like without a session = %d", res.StatusCode)
	}
}

func TestSigKeysReadAndWrite(t *testing.T) {
	if k, ok := parseSigKey("0123456789abcdef"); !ok || sigKeyText(k) != "0123456789abcdef" {
		t.Errorf("round trip: %x %v", k, ok)
	}
	for _, bad := range []string{"", "0123", "0123456789abcdeg", "0123456789abcdef0"} {
		if _, ok := parseSigKey(bad); ok {
			t.Errorf("%q read as a key", bad)
		}
	}
	h := readHideKeys(map[string][]string{"hide": {"0123456789abcdef, fedcba9876543210,bad"}, "only": {" 0000000000000001 "}})
	if len(h.Hide) != 2 || len(h.Only) != 1 || !h.active() {
		t.Errorf("readHideKeys = %+v", h)
	}
	if (hideKeys{}).active() {
		t.Error("no keys is active")
	}
}
