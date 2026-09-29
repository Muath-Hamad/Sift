package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Muath-Hamad/sift/internal/store"
)

func openDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestPasswordPlainAndBcrypt(t *testing.T) {
	plain, err := NewPassword("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	if !plain.Check("hunter2") || plain.Check("hunter3") || plain.Check("") || plain.IsBcrypt() {
		t.Error("plain password check is wrong")
	}

	hash, _ := bcrypt.GenerateFromPassword([]byte("hunter2"), bcrypt.MinCost)
	bc, err := NewPassword("bcrypt:" + string(hash))
	if err != nil {
		t.Fatal(err)
	}
	if !bc.Check("hunter2") || bc.Check("hunter3") || !bc.IsBcrypt() {
		t.Error("bcrypt password check is wrong")
	}

	if _, err := NewPassword("bcrypt:not-a-hash"); err == nil {
		t.Error("invalid bcrypt hash accepted")
	}
	// a hash the shell cut short is the usual case; the sentence says why
	// and what to do, not Go's "hashedSecret too short" (task 9.10, N22)
	if _, err := NewPassword("bcrypt:$2a$10$short"); err == nil || !strings.Contains(err.Error(), "single quotes") || strings.Contains(err.Error(), "hashedSecret") {
		t.Errorf("a short hash = %v, want the quoting hint", err)
	}
	if _, err := NewPassword(""); err == nil {
		t.Error("empty password accepted")
	}
}

func TestLimiterBlocksAfterMaxAndExpires(t *testing.T) {
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	l := NewLimiter(5, 15*time.Minute)
	l.Now = func() time.Time { return now }

	for i := 0; i < 4; i++ {
		if l.Fail("10.0.0.1") {
			t.Fatalf("blocked on failure %d, want block on the 5th", i+1)
		}
	}
	if l.Remaining("10.0.0.1") != 1 {
		t.Errorf("Remaining = %d, want 1", l.Remaining("10.0.0.1"))
	}
	if !l.Fail("10.0.0.1") {
		t.Fatal("5th failure did not block")
	}
	if b, left := l.Blocked("10.0.0.1"); !b || left != 15*time.Minute {
		t.Errorf("Blocked = %v %s, want true 15m", b, left)
	}
	if b, _ := l.Blocked("10.0.0.2"); b {
		t.Error("another IP is blocked")
	}

	now = now.Add(14 * time.Minute)
	if b, _ := l.Blocked("10.0.0.1"); !b {
		t.Error("unblocked before the window elapsed")
	}
	now = now.Add(2 * time.Minute)
	if b, _ := l.Blocked("10.0.0.1"); b {
		t.Error("still blocked after the window elapsed")
	}
	if l.Remaining("10.0.0.1") != 5 {
		t.Errorf("after the window Remaining = %d, want 5", l.Remaining("10.0.0.1"))
	}

	// failures older than the window do not count
	l.Fail("10.0.0.3")
	now = now.Add(16 * time.Minute)
	if l.Remaining("10.0.0.3") != 5 {
		t.Errorf("stale failure still counted: Remaining = %d", l.Remaining("10.0.0.3"))
	}

	l.Fail("10.0.0.4")
	l.Reset("10.0.0.4")
	if l.Remaining("10.0.0.4") != 5 {
		t.Error("Reset did not clear failures")
	}
}

func TestSessionsLifecycle(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	s := NewSessions(db, time.Hour, false)
	s.Now = func() time.Time { return now }

	tok, exp, err := s.Create(ctx, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) != 43 || exp != now.Add(time.Hour) {
		t.Errorf("token len %d expires %s", len(tok), exp)
	}
	if ok, _ := s.Valid(ctx, tok); !ok {
		t.Error("fresh session invalid")
	}
	if ok, _ := s.Valid(ctx, "nope"); ok {
		t.Error("unknown token valid")
	}
	if ok, _ := s.Valid(ctx, ""); ok {
		t.Error("empty token valid")
	}

	// the table holds a hash, never the token
	var stored string
	if err := db.Reader().QueryRowContext(ctx, `SELECT token_hash FROM sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == tok || len(stored) != 64 {
		t.Errorf("stored %q, want a 64-hex hash", stored)
	}

	now = now.Add(61 * time.Minute)
	if ok, _ := s.Valid(ctx, tok); ok {
		t.Error("expired session still valid")
	}
	if n, _ := s.PurgeExpired(ctx); n != 1 {
		t.Errorf("PurgeExpired = %d, want 1", n)
	}

	tok2, _, _ := s.Create(ctx, RoleAdmin)
	if err := s.Delete(ctx, tok2); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Valid(ctx, tok2); ok {
		t.Error("deleted session still valid")
	}

	c := s.Cookie(tok2, now.Add(time.Hour))
	if c.Name != CookieName || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure || c.Path != "/" {
		t.Errorf("cookie attributes wrong: %+v", c)
	}
	if cc := s.ClearedCookie(); cc.MaxAge != -1 || cc.Value != "" {
		t.Errorf("cleared cookie wrong: %+v", cc)
	}
}

func TestRequireMiddleware(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	s := NewSessions(db, time.Hour, false)
	mw := &Middleware{Sessions: s}

	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(TokenFromContext(r.Context())))
	})
	h := mw.Require(ok)
	tok, _, _ := s.Create(ctx, RoleAdmin)

	do := func(path string, cookie string, htmx bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: CookieName, Value: cookie})
		}
		if htmx {
			req.Header.Set("HX-Request", "true")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := do("/", tok, false); rec.Code != 200 || rec.Body.String() != tok {
		t.Errorf("valid session: %d %q", rec.Code, rec.Body.String())
	}
	if rec := do("/analysis?x=1", "", false); rec.Code != 303 || rec.Header().Get("Location") != "/login?next=%2Fanalysis%3Fx%3D1" {
		t.Errorf("no cookie page: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do("/", "stale", false); rec.Code != 303 || rec.Header().Get("Location") != "/login?reason=expired" {
		t.Errorf("stale cookie page: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do("/api/timeline", "", false); rec.Code != 401 {
		t.Errorf("no cookie api: %d", rec.Code)
	}
	if rec := do("/submissions", "", true); rec.Code != 401 || rec.Header().Get("HX-Redirect") != "/login" {
		t.Errorf("no cookie htmx: %d %s", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	// the API refuses in its one JSON shape (8.22)
	if rec := do("/api/timeline", "", false); rec.Header().Get("Content-Type") != "application/json" || rec.Body.String() != "{\"error\":\"Not signed in.\"}\n" {
		t.Errorf("no cookie api body: %q %q", rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

// TestRefusedWriteReturnsToItsPage is 8.22's c3: signing in after a
// refused write lands on the page the write came from — never on the
// write's own POST-only address, which would answer 405.
func TestRefusedWriteReturnsToItsPage(t *testing.T) {
	db := openDB(t)
	mw := &Middleware{Sessions: NewSessions(db, time.Hour, false)}
	h := mw.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	send := func(method, path string, header map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, c := range []struct {
		method, path string
		header       map[string]string
		location     string // Location, or HX-Redirect for htmx
	}{
		{"POST", "/rules", nil, "/login?next=%2Frules"},
		{"POST", "/rules/4/toggle", nil, "/login?next=%2Frules"},
		{"POST", "/submissions/01ABC/rescan", nil, "/login?next=%2Fsubmissions%2F01ABC"},
		{"DELETE", "/submissions/01ABC", nil, "/login?next=%2Fsubmissions%2F01ABC"},
		{"POST", "/rebuild-indexes", nil, "/login?next=%2Fsettings"},
		{"POST", "/submissions", nil, "/login"},
		{"POST", "/events/7/dismiss", nil, "/login"},
		// htmx names the page it is on; that is where signing in returns
		{"POST", "/events/7/dismiss", map[string]string{"HX-Request": "true", "HX-Current-URL": "http://example.com/submissions/01ABC?tab=events"}, "/login?next=%2Fsubmissions%2F01ABC%3Ftab%3Devents"},
		// a page on another host is not a place to return to
		{"POST", "/events/7/dismiss", map[string]string{"HX-Request": "true", "HX-Current-URL": "http://evil.test/x"}, "/login"},
		// a GET page is still itself
		{"GET", "/analysis?range=7d", nil, "/login?next=%2Fanalysis%3Frange%3D7d"},
	} {
		rec := send(c.method, c.path, c.header)
		got := rec.Header().Get("Location")
		if c.header["HX-Request"] == "true" {
			got = rec.Header().Get("HX-Redirect")
		}
		if got != c.location {
			t.Errorf("%s %s %v → %q, want %q", c.method, c.path, c.header, got, c.location)
		}
	}
}

func TestCSRF(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := CSRF(inner)
	withTok := func(r *http.Request) *http.Request {
		return r.WithContext(context.WithValue(r.Context(), ctxKey{}, Session{Token: "sess", Role: RoleAdmin}))
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/x", nil)
	req.Header.Set("HX-Request", "true")
	h.ServeHTTP(rec, withTok(req))
	if rec.Code != 204 {
		t.Errorf("htmx request rejected: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/x?_csrf="+CSRFToken("sess"), nil)
	h.ServeHTTP(rec, withTok(req))
	if rec.Code != 204 {
		t.Errorf("good token rejected: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/x?_csrf=wrong", nil)
	h.ServeHTTP(rec, withTok(req))
	if rec.Code != 403 {
		t.Errorf("bad token accepted: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/x", nil))
	if rec.Code != 403 {
		t.Errorf("no session accepted: %d", rec.Code)
	}
}

// TestRequireByRole is task 1.2: a viewer's session reads and is refused
// every write and the admin's pages; in open mode anyone reads; the admin
// passes everything; and the refusals say why.
func TestRequireByRole(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	s := NewSessions(db, time.Hour, false)
	echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(RoleFromContext(r.Context()) + "|" + TokenFromContext(r.Context())))
	})
	admin, _, _ := s.Create(ctx, RoleAdmin)
	viewer, _, _ := s.Create(ctx, RoleViewer)
	if _, _, err := s.Create(ctx, "root"); err == nil {
		t.Error("an unknown role was accepted")
	}
	if role, _ := s.Role(ctx, viewer); role != RoleViewer {
		t.Errorf("Role(viewer) = %q", role)
	}

	do := func(mw *Middleware, method, path, cookie string, htmx bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: CookieName, Value: cookie})
		}
		if htmx {
			req.Header.Set("HX-Request", "true")
		}
		rec := httptest.NewRecorder()
		mw.Require(echo).ServeHTTP(rec, req)
		return rec
	}

	closed := &Middleware{Sessions: s, Viewer: AccessAdmin}
	open := &Middleware{Sessions: s, Viewer: AccessOpen}
	byPassword := &Middleware{Sessions: s, Viewer: AccessPassword}

	// the admin passes everything, in every mode
	for _, mw := range []*Middleware{closed, open, byPassword} {
		for _, c := range []struct{ method, path string }{{"GET", "/"}, {"POST", "/submissions"}, {"DELETE", "/submissions/x"}, {"GET", "/settings"}, {"GET", "/rules?edit=new"}} {
			if rec := do(mw, c.method, c.path, admin, false); rec.Code != 200 || rec.Body.String() != "admin|"+admin {
				t.Errorf("admin %s %s in mode %s: %d %q", c.method, c.path, mw.Viewer, rec.Code, rec.Body.String())
			}
		}
	}

	// a viewer reads, and is refused every write and the admin's pages
	for _, mw := range []*Middleware{closed, open, byPassword} {
		if rec := do(mw, "GET", "/submissions/x", viewer, false); rec.Code != 200 || rec.Body.String() != "viewer|"+viewer {
			t.Errorf("viewer read in mode %s: %d %q", mw.Viewer, rec.Code, rec.Body.String())
		}
		if rec := do(mw, "POST", "/api/submissions/x/lines", viewer, false); rec.Code != 403 || !strings.Contains(rec.Body.String(), "Only the admin can do that.") {
			t.Errorf("viewer api write in mode %s: %d %q", mw.Viewer, rec.Code, rec.Body.String())
		}
		if rec := do(mw, "POST", "/rescan", viewer, true); rec.Code != 403 || rec.Header().Get("HX-Redirect") != "/login?reason=admin" {
			t.Errorf("viewer htmx write in mode %s: %d %s", mw.Viewer, rec.Code, rec.Header().Get("HX-Redirect"))
		}
		if rec := do(mw, "GET", "/settings", viewer, false); rec.Code != 303 || rec.Header().Get("Location") != "/login?next=%2Fsettings&reason=admin" {
			t.Errorf("viewer on the settings page in mode %s: %d %s", mw.Viewer, rec.Code, rec.Header().Get("Location"))
		}
		if rec := do(mw, "GET", "/submissions/x/delete-confirm", viewer, false); rec.Code != 303 {
			t.Errorf("viewer delete confirm in mode %s: %d", mw.Viewer, rec.Code)
		}
	}

	// nobody: open mode reads, everything else is sent to sign in as before
	if rec := do(open, "GET", "/", "", false); rec.Code != 200 || rec.Body.String() != "|" {
		t.Errorf("anonymous read in open mode: %d %q", rec.Code, rec.Body.String())
	}
	if rec := do(open, "GET", "/api/timeline", "", false); rec.Code != 200 {
		t.Errorf("anonymous api read in open mode: %d", rec.Code)
	}
	for _, mw := range []*Middleware{closed, byPassword} {
		if rec := do(mw, "GET", "/", "", false); rec.Code != 303 || rec.Header().Get("Location") != "/login" {
			t.Errorf("anonymous read in mode %s: %d %s", mw.Viewer, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := do(open, "POST", "/submissions", "", true); rec.Code != 401 || rec.Header().Get("HX-Redirect") != "/login" || !strings.Contains(rec.Body.String(), "Not signed in.") {
		t.Errorf("anonymous write in open mode: %d %s %q", rec.Code, rec.Header().Get("HX-Redirect"), rec.Body.String())
	}
	if rec := do(open, "GET", "/rules", "", false); rec.Code != 303 || rec.Header().Get("Location") != "/login?next=%2Frules" {
		t.Errorf("anonymous rules page in open mode: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do(open, "DELETE", "/submissions/x", "stale", false); rec.Code != 303 || rec.Header().Get("Location") != "/login?next=%2Fsubmissions%2Fx&reason=expired" {
		t.Errorf("stale cookie write in open mode: %d %s", rec.Code, rec.Header().Get("Location"))
	}

	for path, want := range map[string]bool{"/settings": true, "/rules": true, "/rules/3": true, "/rebuild-indexes": true, "/submissions/x/delete-confirm": true, "/": false, "/rulesets": false, "/submissions/x": false, "/api/timeline": false} {
		if adminOnlyPath(path) != want {
			t.Errorf("adminOnlyPath(%q) = %v", path, !want)
		}
	}
}
