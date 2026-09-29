package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
)

// TestHeaderSaysTheLogSpansAnUpdate (task 10.5): the oracle's header has a
// "Spans an update" row reading 5.24.7.37 → 5.24.7.40, the newer version
// linking to line 1017, the first it wrote; the viewer's Version select
// offers both before any lines arrive. The iOS mock, one version, has no
// such row.
func TestHeaderSaysTheLogSpansAnUpdate(t *testing.T) {
	s, c := newPipelineServer(t)
	if _, err := s.deps.DB.SeedRules(context.Background(), analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	id := uploadMock(t, s, c)

	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	want := `<div class="spans-update"><span class="k">Spans an update</span><span class="v mono">5.24.7.37 → <a href="/submissions/` + id + `?line=1017" title="Line 1,017 is the first 5.24.7.40 wrote">5.24.7.40</a></span></div>`
	if !strings.Contains(page, want) {
		t.Errorf("the header lacks the update row; it has:\n%s", between(page, `<section class="panel header-panel"`, `</section>`))
	}
	if want := `<select id="version-select" aria-label="Version"><option value="">any</option><option value="5.24.7.37">5.24.7.37</option><option value="5.24.7.40">5.24.7.40</option></select>`; !strings.Contains(page, want) {
		t.Errorf("the Version select is not filled from the stored versions: %s", between(page, `id="version-select"`, `</select>`))
	}

	body, ctype := multipartUpload(t, "", map[string][]byte{"ios.zip": joinedIOSZip(t)})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 {
		t.Fatalf("iOS upload: %v %+v", err, out)
	}
	iosID := out[0].ID
	if sub := waitReady(t, s, iosID); sub.ParseStatus != "ready" {
		t.Fatalf("iOS status %s", sub.ParseStatus)
	}
	if p := readBody(do(t, s, "GET", "/submissions/"+iosID, opts{cookie: c})); strings.Contains(p, "Spans an update") {
		t.Error("a one-version log says it spans an update")
	}
}
