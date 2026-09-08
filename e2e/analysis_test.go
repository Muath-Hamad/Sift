//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// rowCount counts the signature rows the analysis page is showing.
const sigRows = `document.querySelectorAll('[data-signature]').length`

// TestAnalysis walks the path 6.1 and 6.2 exist for: open the analysis
// page, find the oracle's exception among the recurring problems, follow
// it to its own page, open the log at the line it first occurred on with
// the search already filled in, and mute it so it leaves the list.
func TestAnalysis(t *testing.T) {
	s := newSession(t)
	s.readyMock(t)

	// --- the page, and the exception on it ---------------------------
	s.run(t, "opening the analysis page", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the recurring problems list", "#signatures-list")
	s.mustContain(t, "the stats panel", "submissions")
	s.mustContain(t, "the recurring problems block", "Recurring problems")
	s.mustContain(t, "the top warning", "GCM reregistration failed")
	if n := s.num(t, `document.querySelectorAll('#signatures-list [data-signature]').length`); n == 0 {
		t.Fatalf("the analysis page lists no recurring problems:\n%s", clip(s.bodyText(t), 600))
	}
	// the first row's tag is what the viewer's search will be pre-filled with
	firstTag := strings.TrimSpace(s.str(t, `document.querySelector('#signatures-list tr[data-signature] td.nowrap').textContent`))
	if firstTag == "" {
		t.Fatal("the first recurring problem has no tag")
	}
	// the oracle is one file with one crash-free exception
	if got := s.str(t, `document.querySelector('.stats .stat .n').textContent`); got != "1" {
		t.Errorf("the page counts %q submissions, want 1", got)
	}
	stage(t, s.tab, "analysis")

	// --- click it, land on the signature page ------------------------
	sel := `#signatures-list tr[data-signature] td.trunc a`
	sigID := s.str(t, `document.querySelector('#signatures-list tr[data-signature] a').getAttribute('href')`)
	if !strings.HasPrefix(sigID, "/signatures/") {
		t.Fatalf("the first signature row links to %q", sigID)
	}
	s.click(t, "opening the first recurring problem", sel)
	s.waitSelector(t, "the signature page", "#signature-head")
	s.mustContain(t, "the signature panel", "Normalized")
	s.mustContain(t, "the signature panel", "Kind")

	// --- open the viewer at the first line, search pre-filled --------
	s.waitSelector(t, "an 'Open at line' link", `a[href*="line="]`)
	openHref := s.str(t, `document.querySelector('a[href*="line="]').getAttribute('href')`)
	openText := s.str(t, `document.querySelector('a[href*="line="]').textContent.trim()`)
	if !strings.HasPrefix(openText, "Open at line ") {
		t.Fatalf("the submission row's action reads %q", openText)
	}
	line := strings.TrimPrefix(openText, "Open at line ")
	s.click(t, "opening the log at the signature's first line", `a[href*="line="]`)
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitFor(t, "the viewer to render its rows", `document.querySelectorAll("#viewer .rows .row").length > 0`)

	if got := s.str(t, `new URL(location.href).searchParams.get("q")`); got == "" {
		t.Errorf("the viewer opened with an empty search; the link was %s", openHref)
	}
	s.waitText(t, "the search box", `document.querySelector("#search-input").value`, firstTag)
	s.waitText(t, "the row the viewer settled on",
		`(document.querySelector("#viewer .row.sel")?.dataset.n ?? "")`, line)
	stage(t, s.tab, "viewer-at-line")

	// --- mute from the signature page --------------------------------
	s.run(t, "going back to the signature", chromedp.Navigate(s.URL+sigID))
	s.waitSelector(t, "the signature page", "#signature-head")
	s.run(t, "writing a mute note", chromedp.SendKeys("#mute-note", "Known CDN timeout", chromedp.ByID))
	s.click(t, "muting the signature", `#signature-head .mute-form button`)
	s.waitFor(t, "the muted state", `document.querySelector("#signature-head .badge-muted") !== null`)
	s.mustContain(t, "the mute note", "Known CDN timeout")
	stage(t, s.tab, "signature-muted")

	// --- and it is gone from the analysis page ------------------------
	s.run(t, "back to analysis", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the recurring problems list", "#signatures-list")
	if s.num(t, `document.querySelectorAll('[data-signature="`+idOf(sigID)+`"]').length`) != 0 {
		t.Error("a muted signature is still listed on the analysis page")
	}
	s.run(t, "showing muted signatures", chromedp.Navigate(s.URL+"/analysis?show_muted=1"))
	s.waitSelector(t, "the muted row", `tr.muted-row[data-signature="`+idOf(sigID)+`"]`)
	s.mustContain(t, "the muted row's action", "Unmute")
	stage(t, s.tab, "analysis-muted")

	// --- unmute puts it back -----------------------------------------
	s.click(t, "unmuting from the row", `tr.muted-row[data-signature="`+idOf(sigID)+`"] .row-actions button`)
	s.waitFor(t, "the row to lose its muted styling",
		`document.querySelector('tr[data-signature="`+idOf(sigID)+`"]:not(.muted-row)') !== null`)
	s.run(t, "back to the default analysis page", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the unmuted row", `tr[data-signature="`+idOf(sigID)+`"]`)
}

// TestAnalysisFilterRoundTrip is 6.2's acceptance in a real browser: a
// filter chosen from the bar lands in the URL, comes back selected, and
// the back button restores the page it came from.
func TestAnalysisFilterRoundTrip(t *testing.T) {
	s := newSession(t)
	s.readyMock(t)
	s.run(t, "opening the analysis page", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the filter bar", "#analysis-filters")
	// analysis.js hides the no-JS Apply button and applies on change
	s.waitFor(t, "the filter bar to become live", `document.querySelector("#analysis-filters.js") !== null`)

	before := s.num(t, sigRows)
	if before == 0 {
		t.Fatal("the unfiltered analysis page lists no signatures")
	}
	// A <select> is changed the way a person changes one: pick a value,
	// then let the change event out. chromedp.SetValue does not fire it.
	var res string
	s.run(t, "choosing the widest range", chromedp.Evaluate(`(() => {
		const sel = document.querySelector('#analysis-filters select[name="range"]');
		sel.value = "all";
		sel.dispatchEvent(new Event("change", { bubbles: true }));
		return sel.value;
	})()`, &res))
	if res != "all" {
		t.Fatalf("the Range select would not take the value: %q", res)
	}
	s.waitFor(t, "the page to reload with the filter",
		`new URL(location.href).searchParams.get("range") === "all"`)
	s.waitSelector(t, "the list", "#signatures-list")
	if got := s.str(t, `document.querySelector('#analysis-filters select[name="range"]').value`); got != "all" {
		t.Errorf("the filter bar shows range %q after the round trip", got)
	}
	if n := s.num(t, sigRows); n != before {
		t.Errorf("widening the range changed the list: %d rows, want %d", n, before)
	}

	// history.back(), not chromedp.NavigateBack: the navigation tears the
	// execution context down under the call, so the result is polled for
	// rather than waited on.
	_ = chromedp.Run(s.ctx, chromedp.Evaluate(`history.back()`, nil))
	s.waitFor(t, "the back button to restore the page before the filter",
		`new URL(location.href).searchParams.get("range") === null`)
	s.waitSelector(t, "the unfiltered list", "#signatures-list tr[data-signature]")
	if got := s.str(t, `document.querySelector('#analysis-filters select[name="range"]').value`); got != "30d" {
		t.Errorf("the back button left range=%q in the filter bar", got)
	}
	if n := s.num(t, sigRows); n != before {
		t.Errorf("the back button restored %d signatures, want the original %d", n, before)
	}

	// The sort toggle swaps only the list, and pushes the URL. Reopen the
	// page first: chromedp keeps a handle on the document it last saw, and
	// a history navigation does not always hand it a new one.
	s.run(t, "reopening the analysis page", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the list", "#signatures-list tr[data-signature]")
	s.click(t, "sorting by occurrences", `#signatures-list .seg button:nth-child(2)`)
	s.waitFor(t, "the URL to record the sort",
		`new URL(location.href).searchParams.get("sort") === "total"`)
	s.waitFor(t, "the toggle to show which sort is on",
		`document.querySelector('#signatures-list .seg button:nth-child(2)').getAttribute("aria-pressed") === "true"`)
	if n := s.num(t, sigRows); n != before {
		t.Errorf("sorting by occurrences shows %d signatures, want %d", n, before)
	}

	// A filter that matches nothing is a sentence, not an empty table.
	s.run(t, "filtering to a platform with no reports", chromedp.Navigate(s.URL+"/analysis?platform=ios"))
	s.waitSelector(t, "the empty state", "#signatures-list .empty")
	if n := s.num(t, sigRows); n != 0 {
		t.Errorf("filtering to iOS still shows %d signatures", n)
	}
	s.mustContain(t, "the empty state", "No recurring problems match these filters.")
}

// idOf turns "/signatures/39?…" into "39".
func idOf(href string) string {
	rest := strings.TrimPrefix(href, "/signatures/")
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	return rest
}
