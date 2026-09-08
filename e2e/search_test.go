//go:build e2e

package e2e

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// matchBox is the trimmed text of the search result counter.
const matchBox = `document.querySelector("#search-matches").textContent.trim()`

// TestSearch is the search contract from internal/web/static/js/viewer.js
// and internal/web/search.go, driven through the real search box.
func TestSearch(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)

	// --- a plain query counts and jumps ------------------------------
	// three GCM lines ten lines apart, so every hit is on screen at once
	s.run(t, "typing a search query",
		chromedp.SendKeys("#search-input", "GCM reregistration", chromedp.ByID))
	s.waitText(t, "the match counter", matchBox, "1 of 3 matches")

	// Jumping to a match re-renders the rows, so wait on the rows rather
	// than trusting the counter to mean the highlight is already drawn.
	s.waitFor(t, "exactly one hit to be marked as the current one",
		`document.querySelectorAll("#viewer mark.hit.cur").length === 1`)
	if n := s.num(t, `document.querySelectorAll("#viewer mark.hit").length`); n < 3 {
		t.Errorf("%d hits are highlighted in the rows, want the 3 on screen", n)
	}
	if got := s.str(t, `new URL(location.href).searchParams.get("q")`); got != "GCM reregistration" {
		t.Errorf("the URL records q=%q", got)
	}
	stage(t, s.tab, "search-hit")

	// Enter cycles to the next match.
	s.run(t, "pressing Enter in the search box",
		chromedp.SendKeys("#search-input", kb.Enter, chromedp.ByID))
	s.waitText(t, "the match counter after Enter", matchBox, "2 of 3 matches")

	// --- regex -------------------------------------------------------
	s.clearSearch(t)
	s.clickUntil(t, "turning the regex toggle on", `#viewer-toolbar [data-search-regex]`,
		`document.querySelector("[data-search-regex]").getAttribute("aria-pressed") === "true"`)
	s.run(t, "typing a regular expression",
		chromedp.SendKeys("#search-input", "Job (failed|finished)", chromedp.ByID))
	s.waitText(t, "the match counter for the regex", matchBox, "1 of 25 matches")
	stage(t, s.tab, "search-regex")

	// --- a one-character query highlights but does not count ---------
	s.clearSearch(t)
	s.run(t, "typing a one-character query",
		chromedp.SendKeys("#search-input", "J", chromedp.ByID))
	s.waitFor(t, "the match counter to stay hidden for a 1-character query",
		`document.querySelector("#search-matches").hidden === true`)

	// --- an invalid regular expression says so -----------------------
	s.clearSearch(t)
	s.run(t, "typing an invalid regular expression",
		chromedp.SendKeys("#search-input", "Job (", chromedp.ByID))
	s.waitText(t, "the match counter for a broken regex", matchBox, "Invalid regular expression")
	stage(t, s.tab, "search-invalid-regex")

	// --- clearing puts the counter away ------------------------------
	s.clearSearch(t)
	s.waitFor(t, "the match counter to be hidden after clearing",
		`document.querySelector("#search-matches").hidden === true`)
	if n := s.num(t, `document.querySelectorAll("#viewer mark.hit").length`); n != 0 {
		t.Errorf("%d highlights survived clearing the search", n)
	}
}

// clearSearch clicks the × in the search box and waits for the box to empty.
func (s *session) clearSearch(t *testing.T) {
	t.Helper()
	s.clickUntil(t, "clearing the search box", `#viewer-toolbar [data-search-clear]`,
		`document.querySelector("#search-input").value === ""`)
}
