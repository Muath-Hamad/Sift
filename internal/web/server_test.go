package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/store"
)

const testPassword = "hunter2"

// newTestServer builds a server over a fresh migrated database with the
// real session middleware.
func newTestServer(t *testing.T) *Server {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := config.Defaults
	cfg.AdminPassword = testPassword
	s, err := New(Deps{Config: cfg, DB: db, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type opts struct {
	cookie *http.Cookie
	form   url.Values
	htmx   bool
	ip     string
}

func do(t *testing.T, s *Server, method, path string, o opts) *http.Response {
	t.Helper()
	var body io.Reader
	if o.form != nil {
		body = strings.NewReader(o.form.Encode())
	}
	req := httptest.NewRequest(method, path, body)
	if o.form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if o.cookie != nil {
		req.AddCookie(o.cookie)
	}
	if o.htmx {
		req.Header.Set("HX-Request", "true")
	}
	if o.ip != "" {
		req.RemoteAddr = o.ip + ":12345"
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec.Result()
}

func get(t *testing.T, s *Server, path string) *http.Response {
	return do(t, s, "GET", path, opts{})
}

// login signs in with the right password and returns the session cookie.
func login(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	res := do(t, s, "POST", "/login", opts{form: url.Values{"password": {testPassword}}})
	if res.StatusCode != 303 {
		t.Fatalf("login = %d", res.StatusCode)
	}
	for _, c := range res.Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			return c
		}
	}
	t.Fatal("login set no session cookie")
	return nil
}

func sessionRows(t *testing.T, s *Server) int {
	t.Helper()
	var n int
	if err := s.deps.DB.Reader().QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ---- 0.4 ----

func TestHealthz(t *testing.T) {
	res := get(t, newTestServer(t), "/healthz")
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || string(body) != "ok" {
		t.Fatalf("GET /healthz = %d %q, want 200 ok", res.StatusCode, body)
	}
}

func TestStaticHtmxContentType(t *testing.T) {
	res := get(t, newTestServer(t), "/static/htmx.min.js")
	if res.StatusCode != 200 {
		t.Fatalf("GET /static/htmx.min.js = %d", res.StatusCode)
	}
	ct := res.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "text/javascript") && !strings.HasPrefix(ct, "application/javascript") {
		t.Errorf("Content-Type = %q, want a JavaScript type", ct)
	}
	body, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(body), "htmx") || len(body) < 10_000 {
		t.Errorf("htmx.min.js looks wrong: %d bytes", len(body))
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	s := newTestServer(t)
	for _, path := range []string{"/healthz", "/static/app.css", "/", "/analysis", "/login", "/nope"} {
		res := get(t, s, path)
		if got := res.Header.Get("Content-Security-Policy"); got != "default-src 'self'" {
			t.Errorf("%s: CSP = %q", path, got)
		}
		if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", path, got)
		}
		if got := res.Header.Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s: Referrer-Policy = %q", path, got)
		}
	}
}

func TestPagesRenderWithNav(t *testing.T) {
	s := newTestServer(t)
	c := login(t, s)
	for path, want := range map[string]string{
		"/":         "Submissions",
		"/analysis": "Analysis",
		"/rules":    "Rules",
		"/settings": "Settings",
	} {
		res := do(t, s, "GET", path, opts{cookie: c})
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Errorf("GET %s = %d", path, res.StatusCode)
			continue
		}
		if !strings.Contains(string(body), "<title>"+want+" · Sift</title>") {
			t.Errorf("GET %s: title missing %q", path, want)
		}
		// the nav item carries its icon before its name (task 11.1)
		if !regexp.MustCompile(`aria-current="page"><svg class="icon" aria-hidden="true"><use href="#i-[a-z-]+"/></svg>` + want + `</a>`).MatchString(string(body)) {
			t.Errorf("GET %s: nav does not mark %q current", path, want)
		}
		if strings.Contains(string(body), "cdn.") || strings.Contains(string(body), "https://") {
			t.Errorf("GET %s: page references an external resource", path)
		}
		if !strings.Contains(string(body), `name="_csrf" value="`+auth.CSRFToken(c.Value)+`"`) {
			t.Errorf("GET %s: logout form lacks the session's CSRF token", path)
		}
	}
}

func TestAuthOverrideWrapsPagesButNotHealthOrStatic(t *testing.T) {
	calls := 0
	deny := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.WriteHeader(http.StatusUnauthorized)
		})
	}
	s, err := New(Deps{Config: config.Defaults, Auth: deny})
	if err != nil {
		t.Fatal(err)
	}
	if res := get(t, s, "/"); res.StatusCode != 401 {
		t.Errorf("/ with denying auth = %d, want 401", res.StatusCode)
	}
	if res := get(t, s, "/healthz"); res.StatusCode != 200 {
		t.Errorf("/healthz with denying auth = %d, want 200", res.StatusCode)
	}
	if res := get(t, s, "/static/app.css"); res.StatusCode != 200 {
		t.Errorf("/static/app.css with denying auth = %d, want 200", res.StatusCode)
	}
	if calls != 1 {
		t.Errorf("auth middleware invoked %d times, want 1 (pages only)", calls)
	}
}

func TestNoDBAndNoAuthRefuses(t *testing.T) {
	if _, err := New(Deps{Config: config.Defaults}); err == nil {
		t.Fatal("New with neither DB nor Auth should refuse to serve pages unauthenticated")
	}
}

// ---- 1.1 ----

func TestUnauthenticatedPageRedirectsToLogin(t *testing.T) {
	s := newTestServer(t)
	res := get(t, s, "/analysis")
	if res.StatusCode != 303 || res.Header.Get("Location") != "/login?next=%2Fanalysis" {
		t.Errorf("GET /analysis without session = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	res = get(t, s, "/healthz")
	if res.StatusCode != 200 {
		t.Errorf("/healthz needs no session, got %d", res.StatusCode)
	}
	res = get(t, s, "/static/app.css")
	if res.StatusCode != 200 {
		t.Errorf("/static needs no session, got %d", res.StatusCode)
	}
	res = get(t, s, "/login")
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(string(body), `name="password"`) {
		t.Errorf("GET /login = %d, body has password field: %v", res.StatusCode, strings.Contains(string(body), `name="password"`))
	}
}

func TestWrongPassword401ThenRateLimited(t *testing.T) {
	s := newTestServer(t)
	for i := 1; i <= 4; i++ {
		res := do(t, s, "POST", "/login", opts{form: url.Values{"password": {"nope"}}, ip: "10.1.1.1"})
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != 401 {
			t.Fatalf("attempt %d: status %d, want 401", i, res.StatusCode)
		}
		left := 5 - i
		want := "Wrong password. " + map[int]string{4: "4 attempts", 3: "3 attempts", 2: "2 attempts", 1: "1 attempt"}[left] + " left."
		if !strings.Contains(string(body), want) {
			t.Errorf("attempt %d: body lacks %q", i, want)
		}
		if len(res.Cookies()) != 0 {
			t.Errorf("attempt %d: a cookie was set on failure", i)
		}
	}
	res := do(t, s, "POST", "/login", opts{form: url.Values{"password": {"nope"}}, ip: "10.1.1.1"})
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 429 || !strings.Contains(string(body), "Too many attempts. Try again in 15 minutes.") {
		t.Errorf("5th failure: %d %q", res.StatusCode, firstLine(body, "Too many"))
	}
	// even the right password is refused while blocked
	res = do(t, s, "POST", "/login", opts{form: url.Values{"password": {testPassword}}, ip: "10.1.1.1"})
	if res.StatusCode != 429 {
		t.Errorf("right password while blocked = %d, want 429", res.StatusCode)
	}
	// another IP is unaffected
	res = do(t, s, "POST", "/login", opts{form: url.Values{"password": {testPassword}}, ip: "10.1.1.2"})
	if res.StatusCode != 303 {
		t.Errorf("other IP = %d, want 303", res.StatusCode)
	}
	// the login page itself shows the blocked state with the button disabled
	res = do(t, s, "GET", "/login", opts{ip: "10.1.1.1"})
	body, _ = io.ReadAll(res.Body)
	if !strings.Contains(string(body), `type="submit" disabled`) {
		t.Error("blocked login page does not disable the button")
	}
}

func TestRightPasswordSetsCookieAndGrantsAccess(t *testing.T) {
	s := newTestServer(t)
	res := do(t, s, "POST", "/login", opts{form: url.Values{"password": {testPassword}, "next": {"/rules"}}})
	if res.StatusCode != 303 || res.Header.Get("Location") != "/rules" {
		t.Fatalf("login = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	var c *http.Cookie
	for _, cc := range res.Cookies() {
		if cc.Name == auth.CookieName {
			c = cc
		}
	}
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure || c.Path != "/" || c.MaxAge <= 0 {
		t.Fatalf("cookie wrong: %+v", c)
	}
	if sessionRows(t, s) != 1 {
		t.Errorf("sessions rows = %d, want 1", sessionRows(t, s))
	}
	if res := do(t, s, "GET", "/", opts{cookie: c}); res.StatusCode != 200 {
		t.Errorf("GET / with cookie = %d", res.StatusCode)
	}

	// an off-site next is ignored
	res = do(t, s, "POST", "/login", opts{form: url.Values{"password": {testPassword}, "next": {"https://evil.example/"}}})
	if res.Header.Get("Location") != "/" {
		t.Errorf("open redirect: Location = %s", res.Header.Get("Location"))
	}
	res = do(t, s, "POST", "/login", opts{form: url.Values{"password": {testPassword}, "next": {"//evil.example/"}}})
	if res.Header.Get("Location") != "/" {
		t.Errorf("protocol-relative redirect: Location = %s", res.Header.Get("Location"))
	}
	// browsers read "\" as "/" and drop TAB: both would leave the site
	for _, next := range []string{`/\evil.example/`, "/\t/evil.example/", "/%09/evil.example/"} {
		res = do(t, s, "POST", "/login", opts{form: url.Values{"password": {testPassword}, "next": {next}}})
		if res.StatusCode != 303 || res.Header.Get("Location") != "/" {
			t.Errorf("next=%q: %d Location = %s, want /", next, res.StatusCode, res.Header.Get("Location"))
		}
	}
}

func TestSafeNext(t *testing.T) {
	for _, bad := range []string{
		"", "rules", `/\host`, `/\\host`, "/%09/host", "/\t/host", "/%5chost", "/%5Chost",
		"//host", "/%2F/host", "https://host", "HTTPS://host/x", "javascript:alert(1)",
		"/rules\r\nSet-Cookie: x=1", "/%0d%0aSet-Cookie:x", "/rules\x7f", "/a?b\tc", "/%zz",
	} {
		if got := safeNext(bad); got != "" {
			t.Errorf("safeNext(%q) = %q, want refused", bad, got)
		}
	}
	for _, good := range []string{
		"/", "/rules", "/submissions/01M1HS2W94W07HB18D8QN88J5B?tab=log",
		"/analysis?platform=ios#top", `/submissions/X?q=\d+&regex=1`,
	} {
		if got := safeNext(good); got != good {
			t.Errorf("safeNext(%q) = %q, want it kept", good, got)
		}
	}
}

func TestExpiredSessionRejected(t *testing.T) {
	s := newTestServer(t)
	now := time.Now()
	s.sessions.Now = func() time.Time { return now }
	c := login(t, s)

	now = now.Add(config.Defaults.SessionTTL + time.Minute)
	res := do(t, s, "GET", "/", opts{cookie: c})
	if res.StatusCode != 303 || res.Header.Get("Location") != "/login?reason=expired" {
		t.Errorf("expired session: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	res = do(t, s, "GET", "/login?reason=expired", opts{})
	body, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(body), "Signed out after inactivity.") {
		t.Error("login page lacks the expiry notice")
	}
}

func TestLogoutClearsCookieAndDeletesRow(t *testing.T) {
	s := newTestServer(t)
	c := login(t, s)

	// a plain form POST needs the CSRF token
	res := do(t, s, "POST", "/logout", opts{cookie: c, form: url.Values{}})
	if res.StatusCode != 403 {
		t.Errorf("logout without token = %d, want 403", res.StatusCode)
	}
	if sessionRows(t, s) != 1 {
		t.Error("session deleted despite missing CSRF token")
	}

	res = do(t, s, "POST", "/logout", opts{cookie: c, form: url.Values{"_csrf": {auth.CSRFToken(c.Value)}}})
	if res.StatusCode != 303 || res.Header.Get("Location") != "/login" {
		t.Errorf("logout = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	cleared := false
	for _, cc := range res.Cookies() {
		if cc.Name == auth.CookieName && cc.MaxAge < 0 && cc.Value == "" {
			cleared = true
		}
	}
	if !cleared {
		t.Error("logout did not clear the cookie")
	}
	if sessionRows(t, s) != 0 {
		t.Errorf("sessions rows after logout = %d, want 0", sessionRows(t, s))
	}
	if res := do(t, s, "GET", "/", opts{cookie: c}); res.StatusCode != 303 {
		t.Errorf("old cookie still works after logout: %d", res.StatusCode)
	}

	// htmx logout needs no token and answers with HX-Redirect
	c2 := login(t, s)
	res = do(t, s, "POST", "/logout", opts{cookie: c2, htmx: true})
	if res.StatusCode != 204 || res.Header.Get("HX-Redirect") != "/login" {
		t.Errorf("htmx logout = %d %s", res.StatusCode, res.Header.Get("HX-Redirect"))
	}
}

func firstLine(b []byte, containing string) string {
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, containing) {
			return strings.TrimSpace(l)
		}
	}
	return ""
}
