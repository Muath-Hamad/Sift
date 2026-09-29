//go:build e2e

package e2e

import (
	"strconv"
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
	s.waitFor(t, "the twelve events the mock produces",
		`document.querySelectorAll("#events-tab .event-row").length === 12`)
	s.waitText(t, "the tab strip's count", `document.querySelector("#events-tab-button .count").textContent`, "12")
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

	s.waitFor(t, "the eleven events that are left",
		`document.querySelectorAll("#events-tab .event-row").length === 11`)
	s.waitText(t, "the tab strip's count after dismissing",
		`document.querySelector("#events-tab-button .count").textContent`, "11")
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
	if s.num(t, `document.querySelectorAll("#viewer-wrap .events .event:not([hidden])").length`) != 11 {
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

	// Restore it: twelve events again, and the dot comes back.
	s.clickUntil(t, "restoring the Job failed event", jobFailedRow+" .event-actions .btn",
		`document.querySelector("`+jobFailedRow+`.dismissed") === null`)
	s.waitFor(t, "all twelve events again",
		`document.querySelectorAll("#events-tab .event-row").length === 12`)
	s.waitText(t, "the tab strip's count after restoring",
		`document.querySelector("#events-tab-button .count").textContent`, "12")
	// The foot is swapped out of band since 8.19, and htmx keeps the old
	// element's attributes through its 20 ms settle, so wait for it to go
	// and then check that it stays gone.
	s.waitFor(t, "the foot saying something is hidden to go",
		`document.querySelector("#events-tab .foot") === null`)
	if s.holds(`document.querySelector("#events-tab .foot") !== null`, 500*time.Millisecond) {
		t.Error("the events tab still says something is hidden")
	}
	s.click(t, "going back to the log once more", `#tabs [data-tab="log"]`)
	s.run(t, "jumping to line 935 again", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=935"))
	s.waitFor(t, "the gutter dot on line 935 to come back",
		`document.querySelector('#viewer .rows .row[data-n="935"] .n .dot') !== null`)
}

// TestEventJumpKeys: ] and [ move the viewer's cursor from event to event
// (8.19: the page no longer carries every event, so the viewer asks the
// server where the next one is), and the gutter dots arrive with the
// lines.
func TestEventJumpKeys(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)

	press := func(key string) {
		t.Helper()
		s.run(t, "pressing "+key, chromedp.Evaluate(`document.querySelector('#viewer').dispatchEvent(new KeyboardEvent('keydown', { key: '`+key+`', bubbles: true }))`, nil))
	}
	onEvent := `(() => { const r = document.querySelector("#viewer .rows .row.cursor"); return !!r && r.querySelector(".n .dot") !== null; })()`
	cursor := `document.querySelector("#viewer .rows .row.cursor")?.dataset.n || ""`

	press("]")
	s.waitFor(t, "the cursor on the first event line", onEvent)
	first := s.str(t, cursor)
	press("]")
	s.waitFor(t, "the cursor on the next event line", onEvent+` && (`+cursor+`) !== "`+first+`"`)
	second := s.str(t, cursor)
	if atoi(second) <= atoi(first) {
		t.Errorf("] went from line %s to line %s", first, second)
	}
	press("[")
	s.waitFor(t, "the cursor back on the first event line", `(`+cursor+`) === "`+first+`"`)
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
