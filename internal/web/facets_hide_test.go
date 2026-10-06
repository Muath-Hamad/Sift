package web

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Muath-Hamad/sift/internal/files"
)

// searched is getSearch for a query that must answer 200.
func searched(t *testing.T, s *Server, c *http.Cookie, id, query string) searchResponse {
	t.Helper()
	out, code, body := getSearch(t, s, c, id, query)
	if code != 200 {
		t.Fatalf("search %s: %d %s", query, code, body)
	}
	return out
}

// TestHideAThreadOrAVersion is 12.2 on the oracle: the filters panel's
// Hide on a thread or a version, carried as xthreads= and xversions=,
// drops the same entries from the lines, the facets and search's "hidden
// by filters", and the first page names each hide for its chip.
func TestHideAThreadOrAVersion(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadMock(t, s, c)

	all, _ := getFacets(t, s, c, id, "section=logger")
	label9362 := ""
	for _, th := range all.Threads {
		if th.Value == "9362" {
			label9362 = th.Label
		}
	}
	if label9362 == "" {
		t.Fatal("the oracle has no thread 9362 in its facets")
	}

	for _, c2 := range []struct {
		what   string
		query  string // the hides
		pick   string // the same values picked, for search's split
		hidden []hiddenItem
		left   int // entries the hides leave, of 340
	}{
		{"a thread", "xthreads=9362", "thread=9362",
			[]hiddenItem{{Kind: "thread", Key: "9362", Label: label9362, N: 30}}, 310},
		{"main", "xthreads=main", "thread=main",
			[]hiddenItem{{Kind: "thread", Key: "main", Label: "main", N: 86}}, 254},
		{"a version", "xversions=5.24.7.40", "version=5.24.7.40",
			[]hiddenItem{{Kind: "version", Key: "5.24.7.40", Label: "5.24.7.40", N: 52}}, 288},
		{"two threads, sorted", "xthreads=main,9362", "",
			[]hiddenItem{{Kind: "thread", Key: "9362", Label: label9362, N: 30}, {Kind: "thread", Key: "main", Label: "main", N: 86}}, 224},
		{"a tag, a thread and a version", "xtags=JobRunner&xthreads=9362&xversions=5.24.7.40", "",
			[]hiddenItem{{Kind: "tag", Key: "JobRunner", Label: "JobRunner", N: 57}, {Kind: "thread", Key: "9362", Label: label9362, N: 30}, {Kind: "version", Key: "5.24.7.40", Label: "5.24.7.40", N: 52}}, -1},
	} {
		lines, code := getLines(t, s, c, id, "section=logger&"+c2.query)
		if code != 200 {
			t.Fatalf("%s: lines %d", c2.what, code)
		}
		if c2.left >= 0 && lines.Matched != c2.left {
			t.Errorf("%s: lines match %d, want %d", c2.what, lines.Matched, c2.left)
		}
		if len(lines.Hidden) != len(c2.hidden) {
			t.Errorf("%s: hidden = %+v, want %+v", c2.what, lines.Hidden, c2.hidden)
		} else {
			for i := range c2.hidden {
				if lines.Hidden[i] != c2.hidden[i] {
					t.Errorf("%s: hidden[%d] = %+v, want %+v", c2.what, i, lines.Hidden[i], c2.hidden[i])
				}
			}
		}
		// the entry count, the facets and search agree
		fc, _ := getFacets(t, s, c, id, "section=logger&"+c2.query)
		if fc.Total != 340 || fc.Matched != lines.Matched || fc.Hidden != 340-lines.Matched {
			t.Errorf("%s: facets total %d matched %d hidden %d; the lines match %d", c2.what, fc.Total, fc.Matched, fc.Hidden, lines.Matched)
		}
		sum := 0
		for _, n := range fc.Levels {
			sum += n
		}
		if sum != lines.Matched {
			t.Errorf("%s: the level counts add to %d, the lines match %d", c2.what, sum, lines.Matched)
		}
		for _, h := range c2.hidden {
			for _, th := range fc.Threads {
				if h.Kind == "thread" && th.Value == h.Key {
					t.Errorf("%s: the hidden thread %s is still offered, counting %d", c2.what, h.Key, th.N)
				}
			}
			for _, v := range fc.Versions {
				if h.Kind == "version" && v.Value == h.Key {
					t.Errorf("%s: the hidden version %s is still offered, counting %d", c2.what, h.Key, v.N)
				}
			}
		}
		if c2.pick == "" {
			continue
		}
		// a search's matches split between the hide and the pick
		hid := searched(t, s, c, id, "section=logger&q=Job&"+c2.query)
		picked := searched(t, s, c, id, "section=logger&q=Job&"+c2.pick)
		if hid.Total == 0 || hid.Total != picked.Total || hid.Visible+picked.Visible != hid.Total || picked.Visible == 0 {
			t.Errorf("%s: search shows %d of %d under the hide and %d of %d under the pick; want them to add up", c2.what, hid.Visible, hid.Total, picked.Visible, picked.Total)
		}
		for i, m := range hid.Matches {
			if m.V == picked.Matches[i].V {
				t.Errorf("%s: the match on line %d is visible %v both hidden and picked", c2.what, m.N, m.V)
			}
		}
	}

	// a hidden thread or version outweighs picking it
	for _, q := range []string{"thread=9362&xthreads=9362", "version=5.24.7.40&xversions=5.24.7.40"} {
		if out, _ := getLines(t, s, c, id, "section=logger&"+q); out.Matched != 0 {
			t.Errorf("%s: %d entries show", q, out.Matched)
		}
	}
	// empty values hide nothing and name nothing
	if out, _ := getLines(t, s, c, id, "section=logger&xthreads=,&xversions=%20"); out.Matched != 340 || out.Hidden != nil {
		t.Errorf("empty hides: matched %d, hidden %+v", out.Matched, out.Hidden)
	}
	// a later page does not repeat the names
	if out, _ := getLines(t, s, c, id, "section=logger&offset=200&xthreads=9362"); out.Hidden != nil {
		t.Error("page two names the hidden thread again")
	}
	// the logcat stream hides its threads by tid
	lc, _ := getFacets(t, s, c, id, "section=logcat")
	if len(lc.Threads) == 0 {
		t.Fatal("logcat offers no thread")
	}
	tid := lc.Threads[0]
	if out, _ := getLines(t, s, c, id, "section=logcat&xthreads="+tid.Value); out.Matched != 200-tid.N || len(out.Hidden) != 1 || out.Hidden[0].N != tid.N || out.Hidden[0].Label != tid.Label {
		t.Errorf("logcat thread %s (%d): matched %d, hidden %+v", tid.Value, tid.N, out.Matched, out.Hidden)
	}
}

// TestHideAnIOSProcess is 12.2 on an iOS report of three logs: the
// Thread facet lists the processes by name, and hiding one, by that name,
// drops its entries everywhere the other filters look.
func TestHideAnIOSProcess(t *testing.T) {
	s, c := newPipelineServer(t)
	body, ctype := multipartUpload(t, "", map[string][]byte{"report.zip": joinedIOSZip(t)})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID, Status string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 {
		t.Fatalf("upload: %v %+v", err, out)
	}
	id := out[0].ID
	if sub := waitReady(t, s, id); sub.ParseStatus != "ready" {
		t.Fatalf("status %s: %s", sub.ParseStatus, sub.ParseError)
	}

	fc, _ := getFacets(t, s, c, id, "section=logger")
	byName := map[string]int{}
	for _, th := range fc.Threads {
		byName[th.Value] = th.N
		if th.Label != th.Value {
			t.Errorf("process %q is labelled %q", th.Value, th.Label)
		}
	}
	if len(byName) != 3 || byName["main"] == 0 || byName["NSE"] == 0 || byName["SAE"] == 0 {
		t.Fatalf("the Thread facet offers %v, want main, NSE and SAE", byName)
	}
	for _, proc := range []string{"NSE", "SAE", "main"} {
		lines, _ := getLines(t, s, c, id, "section=logger&xthreads="+proc)
		if lines.Matched != fc.Total-byName[proc] {
			t.Errorf("hiding %s leaves %d of %d, want %d", proc, lines.Matched, fc.Total, fc.Total-byName[proc])
		}
		if want := (hiddenItem{Kind: "thread", Key: proc, Label: proc, N: byName[proc]}); len(lines.Hidden) != 1 || lines.Hidden[0] != want {
			t.Errorf("hiding %s names %+v, want %+v", proc, lines.Hidden, want)
		}
		for _, it := range lines.Lines {
			if it.Thr == proc {
				t.Errorf("hiding %s still shows line %d of it", proc, it.N)
				break
			}
		}
		h, _ := getFacets(t, s, c, id, "section=logger&xthreads="+proc)
		if h.Hidden != byName[proc] || h.Matched != lines.Matched {
			t.Errorf("hiding %s: facets hidden %d matched %d, want %d and %d", proc, h.Hidden, h.Matched, byName[proc], lines.Matched)
		}
		for _, th := range h.Threads {
			if th.Value == proc {
				t.Errorf("hiding %s still offers it, counting %d", proc, th.N)
			}
		}
	}
}

func TestListSetAndHidesAny(t *testing.T) {
	if m := listSet(" a, ,b,a "); len(m) != 2 || !m["a"] || !m["b"] {
		t.Errorf("listSet = %v", m)
	}
	if m := listSet(" , "); m != nil {
		t.Errorf("an empty list is %v, want nil", m)
	}
	for _, c := range []struct {
		f    files.Filter
		h    hideKeys
		want bool
	}{
		{files.Filter{}, hideKeys{}, false},
		{files.Filter{Thread: "main", Version: "1"}, hideKeys{}, false},
		{files.Filter{HideTags: map[string]bool{"a": true}}, hideKeys{}, true},
		{files.Filter{HideThreads: map[string]bool{"main": true}}, hideKeys{}, true},
		{files.Filter{HideVersions: map[string]bool{"1": true}}, hideKeys{}, true},
		{files.Filter{}, hideKeys{Hide: map[uint64]bool{1: true}}, true},
	} {
		if got := hidesAny(c.h, c.f); got != c.want {
			t.Errorf("hidesAny(%+v, %+v) = %v, want %v", c.h, c.f, got, c.want)
		}
	}
}
