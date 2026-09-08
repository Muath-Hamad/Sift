//go:build e2e

package e2e

import (
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// jobFailedRow is the "Job failed" event the built-in rules find on line
// 935 of the Android oracle (see e2e/README.md).
const jobFailedRow = `#events-tab .event-row[data-line='935']`

// TestEventsTabDismiss walks 5.6 in the browser: open the Events tab,
// dismiss the Job failed event with a note, watch it leave the list, the
// tab strip's count and the viewer's gutter, bring it back with "Show",
// restore it, and see everything return.
func TestEventsTabDismiss(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)

	s.click(t, "opening the Events tab", "#events-tab-button")
	s.waitFor(t, "the six events the mock produces",
		`document.querySelectorAll("#events-tab .event-row").length === 6`)
	s.waitText(t, "the tab strip's count", `document.querySelector("#events-tab-button .count").textContent`, "6")
	stage(t, s.tab, "events-tab")

	// The row says what the event is and points at its line.
	s.mustContain(t, "the events tab", "Job failed")
	if got := s.str(t, `document.querySelector("`+jobFailedRow+` .line").textContent`); got != "line 935" {
		t.Errorf("the Job failed row links to %q, want %q", got, "line 935")
	}

	// Dismiss it with a note.
	s.run(t, "writing the dismissal note",
		chromedp.SendKeys(jobFailedRow+" .note-input", "known flake", chromedp.ByQuery))
	s.clickUntil(t, "dismissing the Job failed event", jobFailedRow+" .event-actions .btn",
		`document.querySelector("`+jobFailedRow+`") === null`)

	s.waitFor(t, "the five events that are left",
		`document.querySelectorAll("#events-tab .event-row").length === 5`)
	s.waitText(t, "the tab strip's count after dismissing",
		`document.querySelector("#events-tab-button .count").textContent`, "5")
	s.mustContain(t, "the events tab after dismissing", "1 dismissed event hidden")
	stage(t, s.tab, "events-dismissed")

	// The gutter dot on line 935 is gone with it, without a reload. The
	// viewer is virtualised, so scroll the row into view before looking.
	s.click(t, "going back to the log", `#tabs [data-tab="log"]`)
	s.waitFor(t, "the log rows", `document.querySelectorAll("#viewer .rows .row").length > 0`)
	s.run(t, "jumping to line 935", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=935"))
	s.waitFor(t, "the row for line 935", `document.querySelector('#viewer .rows .row[data-n="935"]') !== null`)
	s.waitFor(t, "the gutter dot on line 935 to go",
		`document.querySelector('#viewer .rows .row[data-n="935"] .n .dot') === null`)
	stage(t, s.tab, "gutter-after-dismiss")
	if s.num(t, `document.querySelectorAll("#viewer-wrap .events .event:not([hidden])").length`) != 5 {
		t.Error("the docked events panel still lists the dismissed event")
	}

	// "Show" brings it back, greyed, with its note and a Restore button.
	s.click(t, "opening the Events tab again", "#events-tab-button")
	s.clickUntil(t, "showing the dismissed event", "#events-tab .foot .btn",
		`document.querySelector("`+jobFailedRow+`.dismissed") !== null`)
	s.mustContain(t, "the restored row", "known flake")
	if got := s.str(t, `document.querySelector("`+jobFailedRow+` .event-actions .btn").textContent`); got != "Restore" {
		t.Errorf("the dismissed row's action reads %q, want %q", got, "Restore")
	}
	stage(t, s.tab, "events-show-dismissed")

	// Restore it: six events again, and the dot comes back.
	s.clickUntil(t, "restoring the Job failed event", jobFailedRow+" .event-actions .btn",
		`document.querySelector("`+jobFailedRow+`.dismissed") === null`)
	s.waitFor(t, "all six events again",
		`document.querySelectorAll("#events-tab .event-row").length === 6`)
	s.waitText(t, "the tab strip's count after restoring",
		`document.querySelector("#events-tab-button .count").textContent`, "6")
	if s.holds(`document.querySelector("#events-tab .foot") !== null`, 500*time.Millisecond) {
		t.Error("the events tab still says something is hidden")
	}
	s.click(t, "going back to the log once more", `#tabs [data-tab="log"]`)
	s.run(t, "jumping to line 935 again", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=935"))
	s.waitFor(t, "the gutter dot on line 935 to come back",
		`document.querySelector('#viewer .rows .row[data-n="935"] .n .dot') !== null`)
}
