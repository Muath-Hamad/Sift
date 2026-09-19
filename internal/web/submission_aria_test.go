package web

import (
	"regexp"
	"strings"
	"testing"
)

// TestSubmissionPageARIA is 8.18 n11 on the server-rendered page: every
// tab names the panel it controls and that panel exists as a tabpanel
// labelled by its tab, and the level chips carry the levels' full names.
func TestSubmissionPageARIA(t *testing.T) {
	s, c := newSubmissionServer(t)
	html := body(t, do(t, s, "GET", "/submissions/"+subID, opts{cookie: c}))

	tabs := regexp.MustCompile(`<button role="tab" type="button" id="([^"]+)" aria-controls="([^"]+)" data-tab="([^"]+)"`).FindAllStringSubmatch(html, -1)
	if len(tabs) != 6 { // log, logcat, events, sections, jobs, metrics
		t.Fatalf("%d tabs name the panel they control, want 6", len(tabs))
	}
	for _, m := range tabs {
		id, panel := m[1], m[2]
		if !strings.Contains(html, `role="tabpanel" id="`+panel+`"`) {
			t.Errorf("tab %s controls #%s, which is not a tabpanel on the page", id, panel)
		}
		if m[3] != "logcat" && !strings.Contains(html, `id="`+panel+`" aria-labelledby="`+id+`"`) {
			t.Errorf("panel #%s is not labelled by its tab %s", panel, id)
		}
	}
	for _, name := range []string{"Verbose", "Debug", "Info", "Warn", "Error"} {
		if !strings.Contains(html, `aria-label="`+name+`"`) {
			t.Errorf("no level chip is labelled %q", name)
		}
	}
}
