//go:build e2e

package e2e

import (
	"testing"

	"github.com/Muath-Hamad/sift/internal/config"

	"github.com/chromedp/chromedp"
)

// loginAs signs in with the admin password under a name (task 11.5).
func (s *session) loginAs(t *testing.T, name string) {
	t.Helper()
	s.run(t, "opening the login page",
		chromedp.Navigate(s.URL+"/login"),
		chromedp.WaitVisible("#password", chromedp.ByID),
		chromedp.SendKeys("#password", adminPassword, chromedp.ByID),
		chromedp.SetValue("#name", name, chromedp.ByID),
	)
	s.click(t, "signing in", `.login button[type="submit"]`)
	s.waitSelector(t, "the submissions page after signing in", `form.upload input[type="file"]`)
}

// openName opens the name panel in the top bar and checks it is a panel:
// a box floating below its button and inside the window, which leaves the
// bar as it was — not its fields laid out along the bar (task 11.8) — and
// that its field shows no hint cut short (task 11.9).
func (s *session) openName(t *testing.T) {
	t.Helper()
	before := s.num(t, `Math.round(document.querySelector(".palette-trigger").getBoundingClientRect().width)`)
	s.click(t, "opening the name", ".nav-name")
	s.waitFor(t, "the name panel", `!document.querySelector(".name-pop").hidden`)
	var got struct {
		Display, Position   string
		Top, ButtonBottom   float64
		Left, Right, Width  float64
		Height, WindowWidth float64
	}
	s.jsonEval(t, `(() => {
		const p = document.querySelector(".name-pop"), r = p.getBoundingClientRect(), cs = getComputedStyle(p);
		return {display: cs.display, position: cs.position, top: r.top, buttonBottom: document.querySelector(".nav-name").getBoundingClientRect().bottom,
			left: r.left, right: r.right, width: r.width, height: r.height, windowWidth: document.documentElement.clientWidth};
	})()`, &got)
	if got.Display != "flex" || got.Position != "absolute" {
		t.Errorf("the name panel is display %q, position %q: its fields sit in the bar, not in a panel", got.Display, got.Position)
	}
	if got.Width < 200 || got.Height < 100 || got.Top < got.ButtonBottom || got.Left < 0 || got.Right > got.WindowWidth {
		t.Errorf("the name panel is %.0f×%.0f at top %.0f, left %.0f, right %.0f: want a panel below its button (bottom %.0f) inside the window (%.0f wide)",
			got.Width, got.Height, got.Top, got.Left, got.Right, got.ButtonBottom, got.WindowWidth)
	}
	if after := s.num(t, `Math.round(document.querySelector(".palette-trigger").getBoundingClientRect().width)`); after != before {
		t.Errorf("opening the name panel squeezed the search from %dpx to %dpx", before, after)
	}
	// a hint in the field is read whole or not at all (task 11.9)
	if cut := s.str(t, `(() => {
		const i = document.querySelector("#session-name"), cs = getComputedStyle(i), c = document.createElement("canvas").getContext("2d");
		c.font = cs.font;
		const room = i.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
		return c.measureText(i.placeholder).width > room ? i.placeholder : "";
	})()`); cut != "" {
		t.Errorf("the name field's hint %q does not fit the field", cut)
	}
}

// TestReviewAReport is task 11.5 in the browser: a named admin opens a
// report and marks it reviewed with a note; signed in under another name,
// the list shows who reviewed it and filters by it, the report says who
// has seen it, and the top bar renames the session.
func TestReviewAReport(t *testing.T) {
	s := newSession(t)
	s.loginAs(t, "Reviewer A")
	if got := s.str(t, `document.querySelector(".nav-name .nn").textContent`); got != "Reviewer A" {
		t.Errorf("the top bar says %q", got)
	}
	id := s.uploadMock(t)
	s.waitReady(t, id)

	s.run(t, "opening the report", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.waitText(t, "a new report", `document.querySelector(".review-pill .rp-state").textContent`, "Not reviewed")
	s.click(t, "opening the review", ".review-pill")
	s.waitFor(t, "the review panel", `!document.querySelector(".review-pop").hidden`)
	s.run(t, "writing a note", chromedp.SendKeys(`.review-pop input[name="note"]`, "Known push issue", chromedp.ByQuery))
	s.click(t, "marking it reviewed", `.review-pop button[value="reviewed"]`)
	s.waitText(t, "reviewed, under the name", `document.querySelector(".review-pill .rp-state").textContent`, "Reviewed · Reviewer A")
	stage(t, s.tab, "reviewed")

	// another reader
	s.run(t, "signing out", chromedp.Evaluate(`document.querySelector('.nav form[action="/logout"]').submit()`, nil))
	s.waitSelector(t, "the login page", "#password")
	s.loginAs(t, "Reviewer B")
	s.waitText(t, "the list's review column", `document.querySelector('#submissions-list tr[data-id="`+id+`"] .review-tag')?.textContent.trim() ?? ""`, "Reviewer A")
	s.run(t, "filtering to the reviewed", chromedp.Navigate(s.URL+"/?review=reviewed"))
	s.waitSelector(t, "the reviewed report", `#submissions-list tr[data-id="`+id+`"]`)
	s.run(t, "filtering to the new", chromedp.Navigate(s.URL+"/?review=new"))
	s.waitSelector(t, "the empty list", "#submissions-list .empty-hero")

	s.run(t, "opening the report again", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.waitText(t, "seen by both", `document.querySelector(".review-pill .rp-seen").textContent`, "· seen by 2")
	s.click(t, "opening the review", ".review-pill")
	var seen []string
	s.jsonEval(t, `[...document.querySelectorAll(".rv-seen .rv-who")].map((e) => e.textContent)`, &seen)
	if len(seen) != 2 || seen[0] != "Reviewer B" || seen[1] != "Reviewer A" {
		t.Errorf("seen by %v, want the latest first", seen)
	}
	if got := s.str(t, `document.querySelector(".rv-note")?.textContent ?? ""`); got != "“Known push issue”" {
		t.Errorf("the note reads %q", got)
	}

	// the top bar renames the session
	s.openName(t)
	s.run(t, "typing a new name", chromedp.SetValue("#session-name", "Reviewer C", chromedp.ByID))
	s.click(t, "saving it", `.name-pop button[type="submit"]`)
	s.waitText(t, "the new name", `document.querySelector(".nav-name .nn").textContent`, "Reviewer C")
}

// TestAViewerReviewsUnderItsName is task 11.6: with the viewer password a
// reader must give a name, and then reviews a report like the admin.
func TestAViewerReviewsUnderItsName(t *testing.T) {
	s := newSessionWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "password"; cfg.ViewerPassword = "look-only" })
	s.loginAs(t, "Reviewer A")
	id := s.uploadMock(t)
	s.waitReady(t, id)
	s.run(t, "signing out", chromedp.Evaluate(`document.querySelector('.nav form[action="/logout"]').submit()`, nil))
	s.waitSelector(t, "the login page", "#password")

	// no name: turned back with the reason
	s.run(t, "signing in as a viewer without a name",
		chromedp.SendKeys("#password", "look-only", chromedp.ByID),
		chromedp.Clear("#name", chromedp.ByID),
	)
	s.click(t, "signing in", `.login button[type="submit"]`)
	s.waitFor(t, "the reason", `(document.querySelector(".login .notice-error")?.textContent ?? "").includes("Viewers sign in with their name")`)

	// with one: in, and reviewing
	s.run(t, "signing in as a viewer with a name",
		chromedp.Clear("#password", chromedp.ByID),
		chromedp.SendKeys("#password", "look-only", chromedp.ByID),
		chromedp.SetValue("#name", "Reviewer B", chromedp.ByID),
	)
	s.click(t, "signing in", `.login button[type="submit"]`)
	s.waitSelector(t, "the list", "#submissions-list")
	s.run(t, "opening the report", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.click(t, "opening the review", ".review-pill")
	s.waitFor(t, "the review panel", `!document.querySelector(".review-pop").hidden`)
	s.click(t, "marking it reviewed", `.review-pop button[value="reviewed"]`)
	s.waitText(t, "reviewed under the viewer's name", `document.querySelector(".review-pill .rp-state").textContent`, "Reviewed · Reviewer B")
	if n := s.num(t, `document.querySelectorAll('button[hx-post$="/rescan"], button[hx-get$="/delete-confirm"]').length`); n != 0 {
		t.Errorf("the viewer is offered %d admin actions", n)
	}
}

// TestAReaderWithoutAPasswordGivesAName is task 11.6 in open mode: a
// reader who needs no password gives a name in the top bar, is listed
// under "seen by", and reviews.
func TestAReaderWithoutAPasswordGivesAName(t *testing.T) {
	s := newSessionWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	s.loginAs(t, "Reviewer A")
	id := s.uploadMock(t)
	s.waitReady(t, id)
	s.run(t, "signing out", chromedp.Evaluate(`document.querySelector('.nav form[action="/logout"]').submit()`, nil))
	// open mode lands on the list, read without a session
	s.waitFor(t, "signed out", `location.pathname === "/" && !!document.querySelector('.nav a[href^="/login"]')`)

	s.run(t, "opening the report without a password", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.waitText(t, "the offer of a name", `document.querySelector(".nav-name .nn")?.textContent ?? ""`, "Add your name")
	s.openName(t)
	s.run(t, "typing a name", chromedp.SetValue("#session-name", "Reviewer B", chromedp.ByID))
	s.click(t, "saving it", `.name-pop button[type="submit"]`)
	s.waitText(t, "back on the report, named", `document.querySelector(".nav-name .nn")?.textContent ?? ""`, "Reviewer B")
	if got := s.str(t, `location.pathname`); got != "/submissions/"+id {
		t.Errorf("after giving a name the page is %s", got)
	}
	s.click(t, "opening the review", ".review-pill")
	s.click(t, "marking it reviewed", `.review-pop button[value="reviewed"]`)
	s.waitText(t, "reviewed under the name", `document.querySelector(".review-pill .rp-state").textContent`, "Reviewed · Reviewer B")
}
