package web

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
)

// Task 1.2: a viewer reads, the admin changes.

func cookieFrom(t *testing.T, res *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range res.Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			return c
		}
	}
	t.Fatal("no session cookie was set")
	return nil
}

func TestDefaultModeKeepsEveryPageBehindTheAdminLogin(t *testing.T) {
	s := newTestServer(t)
	if res := do(t, s, "GET", "/", opts{}); res.StatusCode != 303 || res.Header.Get("Location") != "/login" {
		t.Errorf("anonymous GET / = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res := do(t, s, "GET", "/api/timeline?mode=upload", opts{}); res.StatusCode != 401 {
		t.Errorf("anonymous API read = %d", res.StatusCode)
	}
	if page := readBody(do(t, s, "GET", "/login", opts{})); strings.Contains(page, "viewer password") || strings.Contains(page, "without signing in") {
		t.Error("the login page hints at viewer access in admin mode")
	}
	c := login(t, s)
	if res := do(t, s, "POST", "/logout", opts{cookie: c, htmx: true}); res.StatusCode != 204 || res.Header.Get("HX-Redirect") != "/login" {
		t.Errorf("logout in admin mode = %d → %s", res.StatusCode, res.Header.Get("HX-Redirect"))
	}
}

func TestOpenModeReadsWithoutSigningInAndRefusesWrites(t *testing.T) {
	s, c := newPipelineServerWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	id := uploadMock(t, s, c)
	waitReady(t, s, id)
	anon := opts{}

	for _, path := range []string{"/", "/submissions", "/submissions/" + id, "/submissions/" + id + "/events", "/submissions/" + id + "/download",
		"/api/submissions/" + id + "/lines?section=logger&limit=5", "/api/timeline?mode=upload", "/analysis", "/jobs"} {
		if res := do(t, s, "GET", path, anon); res.StatusCode != 200 {
			t.Errorf("anonymous GET %s = %d, want 200", path, res.StatusCode)
		}
	}
	home := readBody(do(t, s, "GET", "/", anon))
	for _, absent := range []string{`id="upload"`, "data-upload-toggle", `aria-label="Delete"`, `href="/rules"`, `href="/settings"`, `action="/logout"`} {
		if strings.Contains(home, absent) {
			t.Errorf("a viewer's home page has %s", absent)
		}
	}
	// the Sign in link carries the page it is on, so signing in comes back
	// to it (9.7 N5); the login handler still keeps next on this site
	report := readBody(do(t, s, "GET", "/submissions/"+id+"?tab=events", anon))
	if m := regexp.MustCompile(`href="(/login\?next=[^"]*)"`).FindStringSubmatch(report); m == nil {
		t.Error("the report page has no Sign in link with next")
	} else if u, err := url.Parse(html.UnescapeString(m[1])); err != nil || u.Query().Get("next") != "/submissions/"+id+"?tab=events" {
		t.Errorf("Sign in link %q carries next %q (%v), want the report's own path and query", m[1], u.Query().Get("next"), err)
	}
	for _, present := range []string{`href="/login?next=`, ">Sign in<", "/submissions/" + id, "SM-G988B"} {
		if !strings.Contains(home, present) {
			t.Errorf("a viewer's home page lacks %s", present)
		}
	}
	page := readBody(do(t, s, "GET", "/submissions/"+id, anon))
	for _, absent := range []string{`/rescan"`, "delete-confirm", `hx-post="/events/`} {
		if strings.Contains(page, absent) {
			t.Errorf("a viewer's report page has %s", absent)
		}
	}
	if !strings.Contains(page, `/download"`) || !strings.Contains(page, "SM-G988B") {
		t.Error("a viewer's report page lacks the download link or the heading")
	}
	if events := readBody(do(t, s, "GET", "/submissions/"+id+"/events", anon)); strings.Contains(events, ">Dismiss<") || strings.Contains(events, ">Restore<") {
		t.Error("a viewer's events tab offers Dismiss or Restore")
	}
	if sigs := readBody(do(t, s, "GET", "/analysis", anon)); strings.Contains(sigs, ">Mute<") || strings.Contains(sigs, ">Unmute<") {
		t.Error("a viewer's analysis page offers Mute")
	}

	// the admin's pages and every write are refused
	for _, path := range []string{"/settings", "/rules", "/submissions/" + id + "/delete-confirm"} {
		if res := do(t, s, "GET", path, anon); res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), "/login?next=") {
			t.Errorf("anonymous GET %s = %d %s", path, res.StatusCode, res.Header.Get("Location"))
		}
	}
	for _, w := range []struct{ method, path string }{{"POST", "/rescan"}, {"DELETE", "/submissions/" + id}, {"POST", "/submissions/" + id + "/rescan"}, {"POST", "/rules"}, {"POST", "/events/1/dismiss"}, {"POST", "/signatures/1/mute"}, {"POST", "/rebuild-indexes"}} {
		res := do(t, s, w.method, w.path, opts{htmx: true})
		if res.StatusCode != 401 || res.Header.Get("HX-Redirect") != "/login" {
			t.Errorf("anonymous %s %s = %d → %q, want 401 and a redirect to the login form", w.method, w.path, res.StatusCode, res.Header.Get("HX-Redirect"))
		}
	}
	zipBytes, _ := os.ReadFile(mockZipPath)
	body, ctype := multipartUpload(t, "", map[string][]byte{"again.zip": zipBytes})
	if res := postUpload(t, s, nil, body, ctype, map[string]string{"HX-Request": "true"}); res.StatusCode != 401 {
		t.Errorf("anonymous upload = %d, want 401", res.StatusCode)
	}

	// the admin still has everything, and signing out lands on the list
	adminHome := readBody(do(t, s, "GET", "/", opts{cookie: c}))
	for _, present := range []string{`id="upload"`, `href="/rules"`, `action="/logout"`} {
		if !strings.Contains(adminHome, present) {
			t.Errorf("the admin's home page lacks %s", present)
		}
	}
	if strings.Contains(adminHome, `href="/login`) {
		t.Error("the admin's home page offers Sign in")
	}
	if res := do(t, s, "POST", "/logout", opts{cookie: c, htmx: true}); res.StatusCode != 204 || res.Header.Get("HX-Redirect") != "/" {
		t.Errorf("logout in open mode = %d → %s, want the list", res.StatusCode, res.Header.Get("HX-Redirect"))
	}
	// who signs in here: a name alone to read under it (11.6), the admin's
	// password to change things
	if !strings.Contains(readBody(do(t, s, "GET", "/login", anon)), "Give your name to be listed on what you read and to review; the admin password lets you add and change them") {
		t.Error("the login page does not say who signs in here")
	}
}

func TestPasswordModeSeparatesTheViewerFromTheAdmin(t *testing.T) {
	s, c := newPipelineServerWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "password"; cfg.ViewerPassword = "look-only" })
	id := uploadMock(t, s, c)
	waitReady(t, s, id)

	if res := do(t, s, "GET", "/", opts{}); res.StatusCode != 303 {
		t.Errorf("anonymous GET / in password mode = %d, want the login form", res.StatusCode)
	}
	if res := do(t, s, "POST", "/login", opts{form: url.Values{"password": {"nope"}}}); res.StatusCode != 401 || !strings.Contains(readBody(res), "Wrong password") {
		t.Errorf("wrong password = %d", res.StatusCode)
	}
	res := do(t, s, "POST", "/login", opts{form: url.Values{"password": {"look-only"}, "name": {"Reviewer B"}}})
	if res.StatusCode != 303 {
		t.Fatalf("viewer login = %d", res.StatusCode)
	}
	v := cookieFrom(t, res)
	viewer := opts{cookie: v}

	home := readBody(do(t, s, "GET", "/", viewer))
	for _, present := range []string{"SM-G988B", ">Sign in<", `action="/logout"`} {
		if !strings.Contains(home, present) {
			t.Errorf("the viewer's home page lacks %s", present)
		}
	}
	for _, absent := range []string{`id="upload"`, `href="/rules"`, `aria-label="Delete"`} {
		if strings.Contains(home, absent) {
			t.Errorf("the viewer's home page has %s", absent)
		}
	}
	for _, path := range []string{"/submissions/" + id, "/api/timeline?mode=upload", "/analysis"} {
		if res := do(t, s, "GET", path, viewer); res.StatusCode != 200 {
			t.Errorf("viewer GET %s = %d", path, res.StatusCode)
		}
	}
	if res := do(t, s, "GET", "/settings", viewer); res.StatusCode != 303 || res.Header.Get("Location") != "/login?next=%2Fsettings&reason=admin" {
		t.Errorf("viewer on the settings page = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res := do(t, s, "POST", "/rescan", opts{cookie: v, htmx: true}); res.StatusCode != 403 || !strings.Contains(readBody(res), "Only the admin can do that.") {
		t.Errorf("viewer rescan = %d", res.StatusCode)
	}
	if page := readBody(do(t, s, "GET", "/login?reason=admin", viewer)); !strings.Contains(page, "Only the admin can do that. Sign in with the admin password.") || !strings.Contains(page, "The viewer password opens the reports") {
		t.Error("the login page does not explain the admin step or who signs in here")
	}

	// the viewer signs in as the admin: one session, the admin's
	res = do(t, s, "POST", "/login", opts{cookie: v, form: url.Values{"password": {testPassword}}})
	if res.StatusCode != 303 {
		t.Fatalf("admin login over a viewer session = %d", res.StatusCode)
	}
	a := cookieFrom(t, res)
	if res := do(t, s, "GET", "/settings", opts{cookie: a}); res.StatusCode != 200 {
		t.Errorf("the admin's settings page = %d", res.StatusCode)
	}
	if res := do(t, s, "GET", "/", viewer); res.StatusCode != 303 {
		t.Errorf("the replaced viewer session still opens the list: %d", res.StatusCode)
	}
}
