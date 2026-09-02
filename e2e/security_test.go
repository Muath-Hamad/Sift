//go:build e2e

package e2e

import (
	"testing"

	"github.com/chromedp/chromedp"
)

// TestSecurityHeadersAndAuth is the smoke test for §11: the JSON API says
// 401 rather than redirecting, and every page carries the security headers.
func TestSecurityHeadersAndAuth(t *testing.T) {
	s := newSession(t)

	// Signed out: the browser is on the login page and the API refuses.
	s.run(t, "opening the login page",
		chromedp.Navigate(s.URL+"/login"),
		chromedp.WaitVisible("#password", chromedp.ByID),
	)
	if got := s.fetchStatus(t, "/api/submissions/x/lines"); got != 401 {
		t.Errorf("GET /api/submissions/x/lines without a session = %d, want 401", got)
	}
	for _, path := range []string{"/login", "/static/app.css"} {
		if got := s.fetchHeader(t, path, "content-security-policy"); got != "default-src 'self'" {
			t.Errorf("Content-Security-Policy on %s = %q, want %q", path, got, "default-src 'self'")
		}
		if got := s.fetchHeader(t, path, "x-content-type-options"); got != "nosniff" {
			t.Errorf("X-Content-Type-Options on %s = %q, want nosniff", path, got)
		}
	}

	// Signed in: the headers are still there, and the API answers.
	s.login(t)
	if got := s.fetchHeader(t, "/", "content-security-policy"); got != "default-src 'self'" {
		t.Errorf("Content-Security-Policy on / = %q, want %q", got, "default-src 'self'")
	}
	if got := s.fetchHeader(t, "/", "referrer-policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy on / = %q, want no-referrer", got)
	}
	if got := s.fetchStatus(t, "/api/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/lines"); got != 404 {
		t.Errorf("GET /api/submissions/<unknown>/lines with a session = %d, want 404 (no such submission)", got)
	}
}
