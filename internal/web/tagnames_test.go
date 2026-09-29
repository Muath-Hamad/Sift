package web

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/store"
)

// TestLearnedTagNamesShowBesideTheTag (task 10.3): on the Android oracle
// the analyzer learns g7 = UpdateApkJob and o5 = RetrieveProfileAvatarJob
// from the stack frames; the lines API sends the name beside the tag, and
// the analysis page's tags panel and the signature page show it, while
// the tag itself stays what the line wrote.
func TestLearnedTagNamesShowBesideTheTag(t *testing.T) {
	s, c := newPipelineServer(t)
	ctx := context.Background()
	if _, err := s.deps.DB.SeedRules(ctx, analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	id := uploadMock(t, s, c)

	line := func(n int) lineItem {
		t.Helper()
		res := do(t, s, "GET", "/api/submissions/"+id+"/lines?section=logger&limit=1&line="+strconv.Itoa(n), opts{cookie: c})
		var out linesResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out.Lines) == 0 {
			t.Fatalf("line %d: %v %+v", n, err, out)
		}
		return out.Lines[0]
	}
	if it := line(741); it.Tag != "g7" || it.TagName != "UpdateApkJob" { // I g7: Checking for APK update...
		t.Errorf("line 741 = tag %q, name %q", it.Tag, it.TagName)
	}
	if it := line(889); it.Tag != "o5" || it.TagName != "RetrieveProfileAvatarJob" { // W o5: Removing profile avatar…
		t.Errorf("line 889 = tag %q, name %q", it.Tag, it.TagName)
	}
	if it := line(670); it.Tag != "p" || it.TagName != "" { // I p: onOpen() — another class named p
		t.Errorf("line 670 = tag %q, name %q; a single letter is never named", it.Tag, it.TagName)
	}
	if body := readBody(do(t, s, "GET", "/api/submissions/"+id+"/lines?section=logger&limit=1&line=670", opts{cookie: c})); strings.Contains(body, "tagName") {
		t.Errorf("an unnamed line carries the field: %s", body)
	}

	// the tags panel (the ten busiest tags: g7, not o5 with its three
	// lines) names g7 and nothing else
	page := readBody(do(t, s, "GET", "/analysis?range=all", opts{cookie: c}))
	tags := between(page, "<h2>Tags</h2>", "</table>")
	if want := `<td class="trunc" title="g7 (UpdateApkJob)">g7 <span class="tag-name">(UpdateApkJob)</span></td>`; !strings.Contains(tags, want) {
		t.Errorf("the tags panel lacks %s:\n%s", want, tags)
	}
	if n := strings.Count(tags, `class="tag-name"`); n != 1 || strings.Contains(tags, `title="o5`) {
		t.Errorf("the tags panel names %d tags, want g7 alone:\n%s", n, tags)
	}

	// the signature page of a g7 line says what its reports' frames call g7
	var sig int64
	if err := s.deps.DB.Writer().QueryRowContext(ctx, `SELECT id FROM signatures WHERE tag = 'g7' AND normalized LIKE 'Checking for APK update%'`).Scan(&sig); err != nil {
		t.Fatal(err)
	}
	sp := readBody(do(t, s, "GET", "/signatures/"+strconv.FormatInt(sig, 10)+"?range=all", opts{cookie: c}))
	if want := `<dd class="mono">g7 <span class="tag-name">(UpdateApkJob, as the stack frames of the reports it occurs in name it)</span></dd>`; !strings.Contains(sp, want) {
		t.Errorf("the signature page lacks %s; has %s", want, between(sp, "<dt>Tag</dt>", "</dd>"))
	}
	// the recurring list shows the name in the tag column at every level
	list := readBody(do(t, s, "GET", "/analysis?range=all&levels=VDIWE", opts{cookie: c}))
	if !strings.Contains(list, `<td class="nowrap">g7 <span class="tag-name" title="As the stack frames of the reports it occurs in name it">(UpdateApkJob)</span></td>`) {
		t.Error("the recurring list's g7 rows do not name it")
	}
}

// TestSigNameFallsBackToTheLearnedName: a signature with no literal words
// is headed by the name its reports give the tag before the bare tag.
func TestSigNameFallsBackToTheLearnedName(t *testing.T) {
	for _, c := range []struct {
		st   store.SignatureStat
		want string
	}{
		{store.SignatureStat{Tag: "g7", TagName: "UpdateApkJob", Normalized: "<n>"}, "UpdateApkJob"},
		{store.SignatureStat{Tag: "g7", Normalized: "<n>"}, "g7"},
		{store.SignatureStat{Tag: "g7", TagName: "UpdateApkJob", Normalized: "Checking for APK update..."}, "Checking for APK update"},
	} {
		if got := sigName(c.st); got != c.want {
			t.Errorf("sigName(%+v) = %q, want %q", c.st, got, c.want)
		}
	}
}
