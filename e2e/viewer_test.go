//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/Muath-Hamad/sift/internal/config"
)

// TestViewerReadsWithoutSigningIn is task 1.2 in the browser, in open
// mode: the admin uploads a report and signs out; a viewer then opens the
// home page without signing in, reads the list and the report, sees no
// way to change anything, and the Sign in link brings the admin back to
// the upload box.
func TestViewerReadsWithoutSigningIn(t *testing.T) {
	s := newSessionWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	s.login(t)
	id := s.uploadMock(t)
	s.waitReady(t, id)

	// the admin signs out and lands on the list, not the login form
	s.click(t, "signing out", `.nav-end form[action="/logout"] button`)
	s.waitFor(t, "the list as a viewer", `location.pathname === "/" && document.querySelector("table.table") !== null && document.querySelector('a[href^="/login"]') !== null`)
	if got := s.path(t); got != "/" {
		t.Errorf("after signing out in open mode the page is %q, want /", got)
	}
	s.mustContain(t, "the list", "SM-G988B")
	for _, absent := range []string{`[data-upload-toggle]`, `#upload`, `.row-actions button[aria-label="Delete"]`, `a[href="/rules"]`, `a[href="/settings"]`, `form[action="/logout"]`} {
		if n := s.num(t, `document.querySelectorAll('`+absent+`').length`); n != 0 {
			t.Errorf("a viewer's list page has %d of %s", n, absent)
		}
	}
	if n := s.num(t, `document.querySelectorAll('a[href^="/login"]').length`); n != 1 {
		t.Errorf("Sign in links = %d, want 1", n)
	}

	// the report reads in full, with no Rescan or Delete
	s.click(t, "opening the report", `a[href="/submissions/`+id+`"]`)
	s.waitSelector(t, "the viewer", "#viewer")
	s.waitFor(t, "the viewer's rows", `document.querySelectorAll("#viewer .rows .row").length > 0`)
	heading := strings.TrimSpace(s.str(t, `document.querySelector(".title-row h1").textContent`))
	if !strings.Contains(heading, "SM-G988B") {
		t.Errorf("heading = %q", heading)
	}
	for _, absent := range []string{`button[hx-post$="/rescan"]`, `button[hx-get$="/delete-confirm"]`, `#events-tab button[hx-post*="/dismiss"]`} {
		if n := s.num(t, `document.querySelectorAll('`+absent+`').length`); n != 0 {
			t.Errorf("a viewer's report page has %d of %s", n, absent)
		}
	}
	if n := s.num(t, `document.querySelectorAll('a[href$="/download"]').length`); n != 1 {
		t.Errorf("download links = %d, want 1", n)
	}

	// Sign in brings the admin back to the report they were reading (9.7
	// N5: the link carries the page), now with its Rescan and Delete
	s.click(t, "following Sign in", `a[href^="/login"]`)
	s.run(t, "signing in as the admin",
		chromedp.WaitVisible("#password", chromedp.ByID),
		chromedp.SendKeys("#password", adminPassword, chromedp.ByID),
	)
	// a name alone reads under it (11.6); the admin's password changes things
	s.mustContain(t, "the login page", "the admin password lets you add and change them")
	s.click(t, "submitting", `.login button[type="submit"]`)
	s.waitSelector(t, "the report's Rescan button", `button[hx-post$="/rescan"]`)
	if got := s.path(t); got != "/submissions/"+id {
		t.Errorf("after signing in the page is %q, want the report the viewer was reading", got)
	}
	if n := s.num(t, `document.querySelectorAll('a[href="/rules"], form[action="/logout"]').length`); n != 2 {
		t.Errorf("the admin's nav has %d of Rules and Log out, want both", n)
	}
	// and the list has the upload box again
	s.run(t, "opening the list as the admin", chromedp.Navigate(s.URL+"/"))
	s.waitSelector(t, "the upload box", `form.upload input[type="file"]`)
}
