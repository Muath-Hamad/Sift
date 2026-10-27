//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestLogin is the front door: the page renders, a wrong password says so
// in a sentence, the right one lands on Submissions, and logging out goes
// back to the login page.
func TestLogin(t *testing.T) {
	s := newSession(t)

	// An unauthenticated page request is redirected to the login page.
	s.run(t, "opening the home page signed out",
		chromedp.Navigate(s.URL+"/"),
		chromedp.WaitVisible("#password", chromedp.ByID),
	)
	if got := s.path(t); got != "/login" {
		t.Errorf("signed out, / went to %q, want /login", got)
	}
	s.mustContain(t, "the login page", "Password")
	s.mustContain(t, "the login page", "Sign in")
	stage(t, s.tab, "login-page")

	// Wrong password: the error is a sentence, and we are still on /login.
	s.run(t, "typing the wrong password",
		chromedp.SendKeys("#password", "not-the-password", chromedp.ByID))
	s.click(t, "submitting the wrong password", `.login button[type="submit"]`)
	s.waitSelector(t, "the wrong-password error", `.notice-error`)
	notice := strings.TrimSpace(s.str(t, `document.querySelector(".notice-error").textContent`))
	if !strings.HasPrefix(notice, "Wrong password.") || !strings.Contains(notice, "attempts left") {
		t.Errorf("wrong-password notice = %q, want a sentence starting with %q", notice, "Wrong password.")
	}
	if got := s.path(t); got != "/login" {
		t.Errorf("after a wrong password the browser is at %q, want /login", got)
	}
	stage(t, s.tab, "wrong-password")

	// Right password: the submissions page, with the upload form and nav.
	s.run(t, "typing the right password",
		chromedp.SendKeys("#password", adminPassword, chromedp.ByID))
	s.click(t, "signing in", `.login button[type="submit"]`)
	s.waitSelector(t, "the submissions page", `form.upload`)
	if got := s.path(t); got != "/" {
		t.Errorf("after signing in the browser is at %q, want /", got)
	}
	s.mustContain(t, "the submissions page", "Submissions")
	s.mustContain(t, "the submissions page", "No reports yet. Drop a zip to get started.")
	// Submissions, Analysis, Rules, Settings and Mappings (task 13.1)
	if n := s.num(t, `document.querySelectorAll(".nav .nav-item").length`); n != 5 {
		t.Errorf("nav has %d items, want 5", n)
	}
	stage(t, s.tab, "submissions")

	// Log out through the real form in the nav.
	s.click(t, "logging out", `.nav-end form[action="/logout"] button[type="submit"]`)
	s.waitSelector(t, "the login page after logging out", "#password")
	if got := s.path(t); got != "/login" {
		t.Errorf("after logging out the browser is at %q, want /login", got)
	}

	// And the session really is gone.
	s.run(t, "reopening the home page after logout",
		chromedp.Navigate(s.URL+"/"),
		chromedp.WaitVisible("#password", chromedp.ByID),
	)
	if got := s.path(t); got != "/login" {
		t.Errorf("after logging out, / went to %q, want /login", got)
	}
}
