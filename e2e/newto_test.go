//go:build e2e

package e2e

import (
	"testing"

	"github.com/Muath-Hamad/sift/internal/config"

	"github.com/chromedp/chromedp"
)

// TestNewToYou is task 11.13 in the browser: a report another reader
// uploaded is marked new on your list and counted by New to you; opening
// it clears the mark; when someone else reviews it after you opened it,
// your list marks it as changed and says by whom.
func TestNewToYou(t *testing.T) {
	s := newSessionWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	s.loginAs(t, "Reviewer A")
	id := s.uploadMock(t) // the upload opens the report: A has seen it
	row := `#submissions-list tr[data-id="` + id + `"]`

	signOut := func() {
		t.Helper()
		s.run(t, "signing out", chromedp.Evaluate(`document.querySelector('.nav form[action="/logout"]').submit()`, nil))
		s.waitFor(t, "signed out", `location.pathname === "/" && !!document.querySelector('.nav a[href^="/login"]')`)
	}
	signOut()
	s.loginAs(t, "Reviewer B")
	s.waitText(t, "the report new to B", `document.querySelector('`+row+`')?.dataset.new ?? ""`, "unopened")
	s.waitText(t, "the filter's count", `document.querySelector(".check.new-only .badge-count")?.textContent ?? ""`, "1")
	stage(t, s.tab, "new-to-you")

	// opening it clears the mark
	s.click(t, "opening the report", row+` td:nth-child(2) a`)
	s.waitSelector(t, "the report", "#header-panel")
	s.run(t, "back to the list", chromedp.Navigate(s.URL+"/"))
	s.waitSelector(t, "the row", row)
	if got := s.str(t, `document.querySelector('`+row+`').dataset.new ?? ""`); got != "" {
		t.Errorf("after opening it the row is still marked %q", got)
	}
	if n := s.num(t, `document.querySelectorAll(".check.new-only .badge-count").length`); n != 0 {
		t.Error("the filter still counts after the only report was opened")
	}

	// B reviews it; A, who opened it before, sees it changed
	s.run(t, "opening the report again", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.click(t, "opening the review", ".review-pill")
	s.click(t, "marking it reviewed", `.review-pop button[value="reviewed"]`)
	s.waitText(t, "reviewed by B", `document.querySelector(".review-pill .rp-state").textContent`, "Reviewed · Reviewer B")
	signOut()
	s.loginAs(t, "Reviewer A")
	s.waitText(t, "changed for A", `document.querySelector('`+row+`')?.dataset.new ?? ""`, "changed")
	if got := s.str(t, `document.querySelector('`+row+` .new-dot')?.title ?? ""`); got != "Marked reviewed by Reviewer B since you last opened it" {
		t.Errorf("the mark says %q", got)
	}
	s.click(t, "New to you", ".check.new-only input")
	s.waitFor(t, "only the changed report", `location.search.includes("unseen=1") && document.querySelectorAll("#submissions-list tr[data-id]").length === 1`)
}
