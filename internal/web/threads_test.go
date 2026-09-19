package web

import (
	"html"
	"regexp"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// TestThreadFilterValueMatchesTheSidecar is 8.15 (M9) for every shape a
// THREADS row comes in: the option's value, fed to the lines API's
// thread= filter, resolves to the same sidecar id the thread's own log
// lines were indexed under.
func TestThreadFilterValueMatchesTheSidecar(t *testing.T) {
	for _, c := range []struct {
		what    string
		tid     int64
		name    string // the THREADS row's name
		lineThr string // how the thread appears on its log lines
		wantOpt string
	}{
		{"android main", 2, "main", "main", "main"},
		{"android worker", 9362, "SignalExecutors.BOUNDED-2", "9362", "9362"},
		{"ios main app", int64(parse.ThreadID(parse.SectionLogger, "main")), "main", "main", "main"},
		{"ios NSE", int64(parse.ThreadID(parse.SectionLogger, "NSE")), "NSE", "NSE", ""},
		{"ios SAE", int64(parse.ThreadID(parse.SectionLogger, "SAE")), "SAE", "SAE", ""},
	} {
		got := threadFilterValue(c.tid, c.name)
		if c.wantOpt != "" && got != c.wantOpt {
			t.Errorf("%s: option value %q, want %q", c.what, got, c.wantOpt)
		}
		if a, b := parse.ThreadID(parse.SectionLogger, got), parse.ThreadID(parse.SectionLogger, c.lineThr); a != b {
			t.Errorf("%s: option %q selects sidecar id %d, its lines are %d", c.what, got, a, b)
		}
	}
}

var threadOptionRe = regexp.MustCompile(`<option value="([^"]*)">([^<]*)</option>`)

// TestThreadOptionsSelectTheirEntries renders the Android oracle's page and
// asks the lines API for its Thread options: "2 main" is the 86 entries
// LOGGER writes as [main], not the empty set a tid of 2 would select, and
// a worker thread still selects by its tid.
func TestThreadOptionsSelectTheirEntries(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadMock(t, s, c)
	page := body(t, do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	sel := regexp.MustCompile(`(?s)<select id="thread-select".*?</select>`).FindString(page)
	if sel == "" {
		t.Fatal("the page has no Thread filter")
	}
	byValue := map[string]string{}
	mainValue := ""
	for _, m := range threadOptionRe.FindAllStringSubmatch(sel, -1) {
		label := html.UnescapeString(m[2])
		byValue[m[1]] = label
		if label == "2 main" {
			mainValue = m[1]
		}
	}
	if mainValue != "main" {
		t.Fatalf(`the "2 main" option's value is %q, want "main"`, mainValue)
	}
	out, code := getLines(t, s, c, id, "section=logger&thread="+mainValue)
	if code != 200 || out.Matched != 86 {
		t.Errorf(`"2 main" selects %d entries (status %d), want 86`, out.Matched, code)
	}
	if _, ok := byValue["9362"]; !ok {
		t.Fatal("thread 9362 has no option keyed by its tid")
	}
	if out, _ := getLines(t, s, c, id, "section=logger&thread=9362"); out.Matched != 30 {
		t.Errorf("the 9362 option selects %d entries, want 30", out.Matched)
	}
}
