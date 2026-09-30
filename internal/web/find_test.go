package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
)

func find(t *testing.T, s *Server, c *http.Cookie, q string) (findResponse, int) {
	t.Helper()
	res := do(t, s, "GET", "/api/search?q="+url.QueryEscape(q), opts{cookie: c})
	var out findResponse
	if res.StatusCode == 200 {
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
	}
	return out, res.StatusCode
}

// TestFindAPIForThePalette is 11.1's command palette search: the reports
// that match by device, version, message or id, and the signatures that
// match by their words, each with the page it opens.
func TestFindAPIForThePalette(t *testing.T) {
	s, c := newPipelineServer(t)
	if _, err := s.deps.DB.SeedRules(context.Background(), analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	id := uploadMock(t, s, c)

	for _, q := range []string{"samsung", "SM-G98", "5.24.7", "arrive late", strings.ToLower(id)} {
		out, code := find(t, s, c, q)
		if code != 200 || len(out.Submissions) != 1 {
			t.Fatalf("q=%q: %d, %d reports", q, code, len(out.Submissions))
		}
		got := out.Submissions[0]
		if got.ID != id || got.Href != "/submissions/"+id || got.Title != "samsung SM-G988B · Android 13 · Signal 5.24.7.40 (9309)" || got.Severity != "medium" || got.Status != "" || got.UploadedAt == 0 {
			t.Errorf("q=%q: report = %+v", q, got)
		}
		// the message, cut to a line the palette can show
		if got.Detail != "“Something's not working — Messages arrive late unless I ope…”" {
			t.Errorf("q=%q: detail = %q", q, got.Detail)
		}
	}

	// signatures by the words they carry, the most widespread first
	out, _ := find(t, s, c, "GCM reregistr")
	if len(out.Signatures) == 0 {
		t.Fatal("no signature found for GCM reregistr")
	}
	sig := out.Signatures[0]
	if !strings.HasPrefix(sig.Href, "/signatures/"+sig.ID+"?") || !strings.Contains(sig.Title, "GCM reregistration failed") || !strings.HasSuffix(sig.Detail, "1 report") {
		t.Errorf("signature = %+v", sig)
	}
	if res := do(t, s, "GET", sig.Href, opts{cookie: c}); res.StatusCode != 200 {
		t.Errorf("the signature link %s answers %d", sig.Href, res.StatusCode)
	}

	// one letter asks for nothing; what matches nothing says so with empty lists
	for _, q := range []string{"s", " ", "zzzz-no-such-thing"} {
		out, code := find(t, s, c, q)
		if code != 200 || out.Submissions == nil || out.Signatures == nil || len(out.Submissions)+len(out.Signatures) != 0 {
			t.Errorf("q=%q: %d %+v", q, code, out)
		}
	}
	// text the full-text syntax would choke on still answers
	if _, code := find(t, s, c, `"GCM (AND`); code != 200 {
		t.Errorf("a query with FTS syntax = %d, want 200", code)
	}
	if res := do(t, s, "GET", "/api/search?q=samsung", opts{}); res.StatusCode != 401 {
		t.Errorf("no session = %d, want 401", res.StatusCode)
	}
}

func TestClipRunesCutsOnRunesAndFoldsSpace(t *testing.T) {
	for in, want := range map[string]string{
		"short":                 "short",
		"a  b\n c":              "a b c",
		strings.Repeat("é", 70): strings.Repeat("é", 59) + "…",
	} {
		if got := clipRunes(in, 60); got != want {
			t.Errorf("clipRunes(%q) = %q, want %q", in, got, want)
		}
	}
}
