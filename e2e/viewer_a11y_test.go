//go:build e2e

package e2e

import (
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// consoleErrors collects uncaught exceptions and console.error calls on
// the test's tab from the moment it is called.
type consoleErrors struct {
	mu   sync.Mutex
	msgs []string
}

func (s *session) watchConsole() *consoleErrors {
	c := &consoleErrors{}
	chromedp.ListenTarget(s.ctx, func(ev any) {
		var msg string
		switch e := ev.(type) {
		case *runtime.EventExceptionThrown:
			msg = e.ExceptionDetails.Text
			if e.ExceptionDetails.Exception != nil {
				msg += " " + e.ExceptionDetails.Exception.Description
			}
		case *runtime.EventConsoleAPICalled:
			if e.Type != runtime.APITypeError {
				return
			}
			var parts []string
			for _, a := range e.Args {
				parts = append(parts, strings.Trim(string(a.Value), `"`)+a.Description)
			}
			msg = "console.error: " + strings.Join(parts, " ")
		default:
			return
		}
		c.mu.Lock()
		c.msgs = append(c.msgs, msg)
		c.mu.Unlock()
	})
	return c
}

func (c *consoleErrors) check(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.msgs {
		t.Errorf("console error during the viewer run: %s", m)
	}
}

// active describes document.activeElement for assertions.
const active = `(() => { const a = document.activeElement; if (!a || a === document.body) return "body"; return a.id ? "#" + a.id : (a.dataset.idToken ? "token:" + a.dataset.idToken : a.tagName + "." + a.className); })()`

// TestViewerKeyboardFocusAriaCopy is 8.18 (n7 n8 n9 n10 n11 c10) on the
// Android oracle, with no console error anywhere along the way.
func TestViewerKeyboardFocusAriaCopy(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	console := s.watchConsole()
	s.run(t, "opening the log at line 833", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=833"))
	s.waitText(t, "the cursor on line 833", cursorLine, "833")

	// ---- n7: the grid is one Tab stop; ids and folds are not
	if n := s.num(t, `[...document.querySelectorAll("#viewer [data-id-token], #viewer .fold")].filter(e => e.tabIndex >= 0).length`); n != 0 {
		t.Errorf("%d ids or fold controls in the grid are Tab stops", n)
	}
	if n := s.num(t, `document.querySelectorAll("#viewer [data-id-token]").length`); n == 0 {
		t.Fatal("no id tokens on screen to walk")
	}
	s.run(t, "focusing the grid", chromedp.Focus("#viewer", chromedp.ByID))
	s.run(t, "pressing Tab", chromedp.KeyEvent(kb.Tab))
	if got := s.str(t, `(() => { const a = document.activeElement; return a === document.body ? "body" : document.querySelector("#viewer").contains(a) ? "inside" : "outside"; })()`); got != "outside" {
		t.Errorf("one Tab from the grid lands %s the grid, want outside it", got)
	}

	// → reaches the cursor row's id, Enter opens the drawer
	const token = "token:JOB::f61e01df-1942-4a58-ac07-7f08b2beea3b"
	s.run(t, "pressing → in the grid", chromedp.Focus("#viewer", chromedp.ByID), chromedp.KeyEvent(kb.ArrowRight))
	s.waitText(t, "the cursor row's id to have focus", active, token)
	s.run(t, "pressing Enter on the id", chromedp.KeyEvent(kb.Enter))
	s.waitSelector(t, "the related-lines drawer", "#viewer-wrap .drawer")
	if got := s.str(t, `document.querySelector(".drawer").getAttribute("aria-modal")`); got != "true" {
		t.Errorf("the drawer's aria-modal is %q", got)
	}
	// ---- n10: Tab stays inside the drawer; Escape returns to the id
	for i := 0; i < 6; i++ {
		s.run(t, "pressing Tab in the drawer", chromedp.KeyEvent(kb.Tab))
		if !s.holds(`document.querySelector(".drawer").contains(document.activeElement)`, 0) {
			t.Fatalf("Tab %d left the drawer for %s", i+1, s.str(t, active))
		}
	}
	s.run(t, "pressing Escape in the drawer", chromedp.KeyEvent(kb.Escape))
	s.waitFor(t, "the drawer to close", `document.querySelector(".drawer") === null`)
	s.waitText(t, "focus back on the id that opened the drawer", active, token)
	s.run(t, "pressing Escape on the id", chromedp.KeyEvent(kb.Escape))
	s.waitText(t, "focus back on the grid", active, "#viewer")

	// the ? overlay is a modal dialog that takes focus and gives it back
	s.run(t, "pressing ?", chromedp.KeyEvent("?"))
	s.waitSelector(t, "the keyboard overlay", `.kbd-overlay [role="dialog"][aria-modal="true"]`)
	s.waitFor(t, "focus inside the overlay", `document.querySelector(".kbd-overlay").contains(document.activeElement)`)
	for i := 0; i < 3; i++ {
		s.run(t, "pressing Tab in the overlay", chromedp.KeyEvent(kb.Tab))
		if !s.holds(`document.querySelector(".kbd-overlay").contains(document.activeElement)`, 0) {
			t.Fatalf("Tab %d left the overlay for %s", i+1, s.str(t, active))
		}
	}
	s.run(t, "pressing Escape in the overlay", chromedp.KeyEvent(kb.Escape))
	s.waitFor(t, "the overlay to close", `document.querySelector(".kbd-overlay") === null`)
	s.waitText(t, "focus back on the grid after the overlay", active, "#viewer")

	// ---- n11: grid rows and cells
	s.waitFor(t, "the grid's row count", `document.querySelector("#viewer").getAttribute("aria-rowcount") === "340"`)
	if n := s.num(t, `[...document.querySelectorAll("#viewer .rows .row")].filter(r => !(Number(r.getAttribute("aria-rowindex")) >= 1)).length`); n != 0 {
		t.Errorf("%d rows carry no aria-rowindex", n)
	}
	if got := s.str(t, `document.querySelector('#viewer .rows .row[data-n="833"]').getAttribute("aria-rowindex")`); got == "" || got == "1" {
		t.Errorf("line 833's aria-rowindex is %q; a virtualized row says where it sits in the stream", got)
	}
	if n := s.num(t, `document.querySelectorAll('#viewer .rows .row[data-n="833"] [role="gridcell"]').length`); n < 5 {
		t.Errorf("line 833 has %d gridcells", n)
	}
	var labels []string
	s.jsonEval(t, `[...document.querySelectorAll("#viewer-toolbar [data-level]")].map(b => b.getAttribute("aria-label"))`, &labels)
	if strings.Join(labels, ",") != "Verbose,Debug,Info,Warn,Error" {
		t.Errorf("level chips are labelled %v", labels)
	}
	if n := s.num(t, `[...document.querySelectorAll('#tabs [role="tab"]')].filter(b => { const p = document.getElementById(b.getAttribute("aria-controls")); return !p || p.getAttribute("role") !== "tabpanel"; }).length`); n != 0 {
		t.Errorf("%d tabs control no tabpanel", n)
	}

	// ---- n9: the last level on stays on
	s.run(t, "focusing the grid", chromedp.Focus("#viewer", chromedp.ByID))
	for _, k := range []string{"1", "2", "3", "5", "4"} {
		s.run(t, "pressing "+k, chromedp.KeyEvent(k))
	}
	s.waitFor(t, "the four levels off", `[...document.querySelectorAll("#viewer-toolbar [data-level]")].map(b => b.getAttribute("aria-pressed")).join() === "false,false,false,true,false"`)
	s.mustContain(t, "the toolbar", "At least one level stays on.")
	s.waitText(t, "only warnings shown", `new URL(location.href).searchParams.get("levels")`, "W")
	s.waitText(t, "the 24 warnings, not everything", entryCount, "24 of 340 entries")
	// once another level is on, the last one can go
	s.click(t, "turning V back on", `#viewer-toolbar [data-level="V"]`)
	s.waitText(t, "V and W", `new URL(location.href).searchParams.get("levels")`, "VW")
	s.click(t, "turning W off", `#viewer-toolbar [data-level="W"]`)
	s.waitText(t, "the levels V only", `new URL(location.href).searchParams.get("levels")`, "V")

	// ---- c10: Add tag + Enter, no console error, focus back on Add tag
	s.click(t, "adding a tag", `#viewer-toolbar [data-add-tag]`)
	s.waitSelector(t, "the tag input", "#tag-chips input")
	s.run(t, "typing a tag", chromedp.SendKeys("#tag-chips input", "JobRunner"+kb.Enter, chromedp.ByQuery))
	s.waitFor(t, "the tag chip", `document.querySelector("#tag-chips input") === null && document.querySelector('#tag-chips [data-remove-tag="JobRunner"]') !== null`)
	if got := s.str(t, `document.activeElement.hasAttribute("data-add-tag")`); got != "true" {
		t.Errorf("after adding a tag focus is on %s, want Add tag", s.str(t, active))
	}

	// ---- n8: a drag-selection is copied, not the clicked rows
	s.run(t, "clearing the filters", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.waitFor(t, "the rows", `document.querySelectorAll("#viewer .rows .row[data-e]").length > 3`)
	s.eval(t, `(() => { window.__copied = []; navigator.clipboard.writeText = (t) => { window.__copied.push(t); return Promise.resolve(); }; return true; })()`, nil)
	s.clickUntil(t, "selecting the first row", `#viewer .rows .row[data-e]:first-child .msg`,
		`document.querySelector("#viewer .rows .row.sel") !== null`)
	firstRaw := s.str(t, `document.querySelector("#viewer .rows .row.sel").dataset.raw`)
	s.eval(t, `(() => { const m = document.querySelectorAll("#viewer .rows .row[data-e] .msg")[2]; const r = document.createRange(); r.selectNodeContents(m); const s = getSelection(); s.removeAllRanges(); s.addRange(r); return true; })()`, nil)
	s.run(t, "pressing Ctrl+C over a text selection", chromedp.KeyEvent("c", chromedp.KeyModifiers(input.ModifierCtrl)))
	if n := s.num(t, `window.__copied.length`); n != 0 {
		t.Errorf("Ctrl+C over a text selection copied the clicked rows: %v", s.str(t, `window.__copied`))
	}
	s.eval(t, `(() => { getSelection().removeAllRanges(); return true; })()`, nil)
	s.run(t, "pressing Ctrl+C with no text selected", chromedp.KeyEvent("c", chromedp.KeyModifiers(input.ModifierCtrl)))
	s.waitFor(t, "the selected row to be copied", `window.__copied.length === 1`)
	if got := s.str(t, `window.__copied[0]`); got != firstRaw {
		t.Errorf("copied %q, want the selected row %q", got, firstRaw)
	}

	console.check(t)
}

// TestFocusSurvivesKeepAndDismiss is 8.18 n10 outside the grid: Keep on
// the delete confirmation and Dismiss on the Events tab leave focus on a
// control, not on <body>.
func TestFocusSurvivesKeepAndDismiss(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	console := s.watchConsole()
	s.openViewer(t, id)

	s.click(t, "asking to delete", `button[hx-get$="/delete-confirm"]`)
	s.waitSelector(t, "the confirmation", `#job-status [role="alertdialog"]`)
	settled(t, s, "the confirmation")
	s.click(t, "keeping the submission", `#job-status [role="alertdialog"] [data-notice-dismiss]`)
	s.waitFor(t, "the confirmation to go", `document.querySelector('#job-status [role="alertdialog"]') === null`)
	if got := s.str(t, `document.activeElement.matches('button[hx-get$="/delete-confirm"]')`); got != "true" {
		t.Errorf("after Keep focus is on %s, want the Delete button", s.str(t, active))
	}

	s.click(t, "opening the Events tab", "#events-tab-button")
	s.waitFor(t, "the events", `document.querySelectorAll("#events-tab .event-row").length === 10`)
	settled(t, s, "the events tab")
	s.clickUntil(t, "dismissing the Job failed event", jobFailedRow+" .event-actions .btn",
		`document.querySelector("`+jobFailedRow+`") === null`)
	s.waitFor(t, "focus on a control in the Events tab", `document.activeElement !== document.body && document.querySelector("#panel-events").contains(document.activeElement)`)
	console.check(t)
}

// TestIOSRowsShowTheTimeOfDay is 8.18 c8 and n13's viewer part: iOS rows
// show 13:26:53.658, not the whole 2026/09/05 13:26:53:658 stamp, and the
// entry count keeps English digits under an Arabic locale.
func TestIOSRowsShowTheTimeOfDay(t *testing.T) {
	s := newSession(t)
	s.login(t)
	id := s.uploadZip(t, iosMockZip)
	s.waitReady(t, id)
	s.run(t, "switching the browser to an Arabic locale", emulation.SetLocaleOverride().WithLocale("ar-EG"))
	s.openViewer(t, id)
	s.waitText(t, "the first row's time", `document.querySelector("#viewer .rows .row[data-e] .ts").textContent`, "13:26:53.658")
	if got := s.str(t, `document.querySelector("#viewer .rows .row[data-e] .ts").title`); got != "2026/09/05 13:26:53:658" {
		t.Errorf("the full stamp on hover is %q", got)
	}
	s.waitText(t, "the entry count in English digits", entryCount, "578 entries")
}
