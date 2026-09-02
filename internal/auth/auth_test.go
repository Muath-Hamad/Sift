package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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

	tok, exp, err := s.Create(ctx)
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

	tok2, _, _ := s.Create(ctx)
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
	tok, _, _ := s.Create(ctx)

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
}

func TestCSRF(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := CSRF(inner)
	withTok := func(r *http.Request) *http.Request {
		return r.WithContext(context.WithValue(r.Context(), ctxKey{}, "sess"))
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
