//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestUploadMock drives the real file input on the home page with
// testdata/android/mock-submission.zip and follows it to a parsed
// submission whose header card is filled in.
func TestUploadMock(t *testing.T) {
	s := newSession(t)
	s.login(t)

	id := s.uploadMock(t)
	stage(t, s.tab, "just-uploaded")

	// The submissions list links to the new submission and shows the device.
	s.run(t, "returning to the submissions list",
		chromedp.Navigate(s.URL+"/"),
		chromedp.WaitVisible(`table.table`, chromedp.ByQuery),
	)
	if n := s.num(t, `document.querySelectorAll('a[href="/submissions/`+id+`"]').length`); n != 1 {
		t.Errorf("the submissions page has %d links to /submissions/%s, want 1", n, id)
	}
	s.mustContain(t, "the submissions list", "SM-G988B")

	// Follow the link the page offers, rather than typing the URL.
	s.click(t, "opening the new submission", `a[href="/submissions/`+id+`"]`)
	s.waitSelector(t, "the submission page", "#header-panel")
	if got := s.path(t); got != "/submissions/"+id {
		t.Fatalf("the link went to %q, want /submissions/%s", got, id)
	}

	s.waitReady(t, id)
	stage(t, s.tab, "ready")

	// Header card: device, OS and app version live in the heading; the
	// panel carries the counts and the status badge.
	heading := strings.TrimSpace(s.str(t, `document.querySelector(".title-row h1").textContent`))
	for _, want := range []string{"samsung SM-G988B", "Android 13", "Signal 5.24.7.40 (9309)"} {
		if !strings.Contains(heading, want) {
			t.Errorf("the header card heading %q does not name %q", heading, want)
		}
	}

	panel := strings.Join(strings.Fields(s.str(t, `document.querySelector("#header-panel").innerText`)), " ")
	for _, want := range []string{"Lines 1,068", "Entries 540", "Status ready"} {
		if !strings.Contains(panel, want) {
			t.Errorf("the header card does not show %q; it reads: %s", want, clip(panel, 400))
		}
	}
	if status := s.str(t, `document.querySelector("#header-panel .badge[class*='badge-status-']").textContent.trim()`); status != "ready" {
		t.Errorf("status badge = %q, want ready", status)
	}

	// The user message from the zip is quoted back.
	if n := s.num(t, `document.querySelectorAll("#header-panel .quote").length`); n != 1 {
		t.Errorf("the header card shows %d user messages, want 1", n)
	}

	// And the tabs the parsed report earns are present.
	tabs := []string{}
	s.jsonEval(t, `[...document.querySelectorAll("#tabs [role=tab]")].map(b => b.dataset.tab)`, &tabs)
	want := []string{"log", "logcat", "events", "sections", "device", "jobs", "metrics"} // Device since 11.11
	if strings.Join(tabs, ",") != strings.Join(want, ",") {
		t.Errorf("tabs = %v, want %v", tabs, want)
	}
}

// TestUploadIOSMock is 2i.6 from the browser: the iOS fixture zip goes
// through the same input, list and page as the Android one.
func TestUploadIOSMock(t *testing.T) {
	s := newSession(t)
	s.login(t)

	id := s.uploadZip(t, iosMockZip)
	stage(t, s.tab, "ios-just-uploaded")

	s.run(t, "returning to the submissions list",
		chromedp.Navigate(s.URL+"/"),
		chromedp.WaitVisible(`table.table`, chromedp.ByQuery),
	)
	if n := s.num(t, `document.querySelectorAll('a[href="/submissions/`+id+`"]').length`); n != 1 {
		t.Errorf("the submissions page has %d links to /submissions/%s, want 1", n, id)
	}
	s.mustContain(t, "the submissions list", "iPhone18,1")
	s.mustContain(t, "the submissions list", "iOS 26.6.1")

	s.click(t, "opening the new submission", `a[href="/submissions/`+id+`"]`)
	s.waitSelector(t, "the submission page", "#header-panel")
	s.waitReady(t, id)
	stage(t, s.tab, "ios-ready")

	heading := strings.TrimSpace(s.str(t, `document.querySelector(".title-row h1").textContent`))
	for _, want := range []string{"Apple iPhone18,1", "iOS 26.6.1", "Signal 5.21.27 (2)"} {
		if !strings.Contains(heading, want) {
			t.Errorf("the header card heading %q does not name %q", heading, want)
		}
	}
	panel := strings.Join(strings.Fields(s.str(t, `document.querySelector("#header-panel").innerText`)), " ")
	for _, want := range []string{"Lines 600", "Entries 578", "Status ready"} {
		if !strings.Contains(panel, want) {
			t.Errorf("the header card does not show %q; it reads: %s", want, clip(panel, 400))
		}
	}
	if n := s.num(t, `document.querySelectorAll("#header-panel .quote").length`); n != 1 {
		t.Errorf("the header card shows %d user messages, want 1", n)
	}

	// no Logcat, Jobs or Metrics tab: the platform produces none of that
	// (4.1, 4.5); the Device tab reads what the log says about the phone (11.3)
	tabs := []string{}
	s.jsonEval(t, `[...document.querySelectorAll("#tabs [role=tab]")].map(b => b.dataset.tab)`, &tabs)
	want := []string{"log", "events", "sections", "device"}
	if strings.Join(tabs, ",") != strings.Join(want, ",") {
		t.Errorf("tabs = %v, want %v", tabs, want)
	}
	// a lone file carries no thread: the column is empty and the filter is absent
	s.waitSelector(t, "the viewer's rows", ".viewer .row .thr")
	if n := s.num(t, `[...document.querySelectorAll(".thr")].filter(e => e.textContent.trim() !== "").length`); n != 0 {
		t.Errorf("%d thread cells are not empty on a lone iOS file", n)
	}
	if n := s.num(t, `document.querySelectorAll("#thread-select").length`); n != 0 {
		t.Errorf("the Thread filter is offered to a submission without threads")
	}
}
