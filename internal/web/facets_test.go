package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/parse"
)

func getFacets(t *testing.T, s *Server, c *http.Cookie, id, query string) (facetsResponse, int) {
	t.Helper()
	res := do(t, s, "GET", "/api/submissions/"+id+"/facets?"+query, opts{cookie: c})
	var out facetsResponse
	if res.StatusCode == 200 {
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
	}
	return out, res.StatusCode
}

// TestFacetsAPIOnMock is 11.1's facets panel on the oracle: the counts per
// level, tag, thread and version, each under every filter but its own,
// agree with what the lines API matches when that value is chosen.
func TestFacetsAPIOnMock(t *testing.T) {
	s, c := newPipelineServer(t)
	if _, err := s.deps.DB.SeedRules(context.Background(), analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	// the analysis pass learns the tag names the tag facet shows (10.3)
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	id := uploadMock(t, s, c)

	fc, code := getFacets(t, s, c, id, "section=logger")
	if code != 200 || fc.Total != 340 || fc.Matched != 340 {
		t.Fatalf("logger facets: %d total=%d matched=%d, want 340/340", code, fc.Total, fc.Matched)
	}
	if fc.Levels["W"] != 24 || len(fc.Levels) != 5 {
		t.Errorf("levels = %v, want the five letters with W at 24", fc.Levels)
	}
	// the busiest tag leads, and a tag the stack frames name carries it (10.3)
	if len(fc.Tags) == 0 || fc.Tags[0].Tag != "JobRunner" || fc.Tags[0].N != 57 {
		t.Errorf("first tag = %+v, want JobRunner 57", fc.Tags)
	}
	named := false
	for _, tg := range fc.Tags {
		if tg.Tag == "o5" {
			named = tg.Name == "RetrieveProfileAvatarJob"
		}
	}
	if !named {
		t.Error("o5 is not named RetrieveProfileAvatarJob in the tag facet")
	}
	// the main thread is "main"; the others are their ids, as the filter takes them
	var mainN, t9362 int
	for _, th := range fc.Threads {
		switch th.Value {
		case "main":
			mainN = th.N
			if th.Label != "main" {
				t.Errorf("main thread label = %q", th.Label)
			}
		case "9362":
			t9362 = th.N
			if !strings.HasPrefix(th.Label, "9362") {
				t.Errorf("thread 9362 label = %q", th.Label)
			}
		}
	}
	if mainN == 0 || t9362 != 30 {
		t.Errorf("threads: main %d, 9362 %d; want some and 30", mainN, t9362)
	}
	if len(fc.Versions) != 2 || fc.Versions[0] != (facetValue{Value: "5.24.7.37", Label: "5.24.7.37", N: 288}) || fc.Versions[1].N != 52 {
		t.Errorf("versions = %+v, want 5.24.7.37 288 and 5.24.7.40 52", fc.Versions)
	}

	// choosing a level narrows the other facets but not its own
	fw, _ := getFacets(t, s, c, id, "section=logger&levels=W")
	if fw.Matched != 24 || fw.Total != 340 {
		t.Errorf("levels=W: matched %d total %d", fw.Matched, fw.Total)
	}
	for l, n := range fc.Levels {
		if fw.Levels[l] != n {
			t.Errorf("levels=W moved level %s from %d to %d", l, n, fw.Levels[l])
		}
	}
	// every tag count under W is what the lines API shows for W and that tag
	for _, tg := range fw.Tags[:min(len(fw.Tags), 6)] {
		lines, _ := getLines(t, s, c, id, "section=logger&levels=W&tags="+tg.Tag)
		if lines.Matched != tg.N {
			t.Errorf("levels=W: tag %s counts %d, the log shows %d", tg.Tag, tg.N, lines.Matched)
		}
	}
	// a tag filter keeps every tag on offer, so a second one can be added
	ft, _ := getFacets(t, s, c, id, "section=logger&tags=JobRunner")
	if ft.Matched != 57 || len(ft.Tags) != len(fc.Tags) {
		t.Errorf("tags=JobRunner: matched %d, %d tags offered of %d", ft.Matched, len(ft.Tags), len(fc.Tags))
	}
	sum := 0
	for _, n := range ft.Levels {
		sum += n
	}
	if sum != 57 {
		t.Errorf("tags=JobRunner: the level counts add to %d, want 57", sum)
	}

	// the logcat section is counted apart, its threads by tid
	lc, _ := getFacets(t, s, c, id, "section=logcat")
	if lc.Total != 200 || len(lc.Threads) == 0 {
		t.Errorf("logcat: total %d, %d threads", lc.Total, len(lc.Threads))
	}

	// errors, as sentences
	if _, code := getFacets(t, s, c, id, "section=nope"); code != 400 {
		t.Errorf("bad section = %d, want 400", code)
	}
	if _, code := getFacets(t, s, c, "01ARZ3NDEKTSV4RRFFQ69G5FAX", "section=logger"); code != 404 {
		t.Errorf("unknown id = %d, want 404", code)
	}
	if res := do(t, s, "GET", "/api/submissions/"+id+"/facets", opts{}); res.StatusCode != 401 {
		t.Errorf("no session = %d, want 401", res.StatusCode)
	}
}

func TestThreadFacetNamesAThreadAsTheFilterTakesIt(t *testing.T) {
	names := map[uint32]string{9362: "JobRunner-1", 1<<31 | 7: "NSE"}
	for _, c := range []struct {
		section parse.Section
		tid     uint32
		want    facetValue
	}{
		{parse.SectionLogger, parse.MainThreadID, facetValue{Value: "main", Label: "main"}},
		{parse.SectionLogger, 9362, facetValue{Value: "9362", Label: "9362 JobRunner-1"}},
		{parse.SectionLogger, 9361, facetValue{Value: "9361", Label: "9361"}},
		// logcat's tids are not the THREADS section's
		{parse.SectionLogcat, 9362, facetValue{Value: "9362", Label: "9362"}},
		// an iOS process is its name
		{parse.SectionLogger, 1<<31 | 7, facetValue{Value: "NSE", Label: "NSE"}},
	} {
		if got := threadFacet(c.section, c.tid, names); got != c.want {
			t.Errorf("threadFacet(%v, %d) = %+v, want %+v", c.section, c.tid, got, c.want)
		}
	}
}
