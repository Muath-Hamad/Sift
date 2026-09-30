package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestSessionsCarryAName is task 11.5 in auth: a session opened with a
// name keeps it, can be renamed or unnamed, and Lookup returns it with the
// role.
func TestSessionsCarryAName(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	s := NewSessions(db, time.Hour, false)

	named, _, err := s.CreateNamed(ctx, RoleAdmin, "Reviewer A")
	if err != nil {
		t.Fatal(err)
	}
	if role, name, err := s.Lookup(ctx, named); err != nil || role != RoleAdmin || name != "Reviewer A" {
		t.Errorf("Lookup = %q %q %v", role, name, err)
	}
	plain, _, _ := s.Create(ctx, RoleViewer)
	if role, name, _ := s.Lookup(ctx, plain); role != RoleViewer || name != "" {
		t.Errorf("an unnamed session reads %q %q", role, name)
	}
	if err := s.SetName(ctx, plain, "Reviewer B"); err != nil {
		t.Fatal(err)
	}
	if _, name, _ := s.Lookup(ctx, plain); name != "Reviewer B" {
		t.Errorf("renamed session reads %q", name)
	}
	if err := s.SetName(ctx, plain, ""); err != nil {
		t.Fatal(err)
	}
	if _, name, _ := s.Lookup(ctx, plain); name != "" {
		t.Errorf("unnamed session still reads %q", name)
	}
	if err := s.SetName(ctx, "", "x"); err == nil {
		t.Error("naming no session succeeded")
	}
	if role, name, err := s.Lookup(ctx, ""); role != "" || name != "" || err != nil {
		t.Errorf("empty token: %q %q %v", role, name, err)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"  Reviewer   A ":            "Reviewer A",
		"":                           "",
		"مراجع":                      "مراجع",
		strings.Repeat("é", MaxName): strings.Repeat("é", MaxName),
	} {
		if got, err := CleanName(in); err != nil || got != want {
			t.Errorf("CleanName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{strings.Repeat("x", MaxName+1), "a\x00b", "bell\u0007"} {
		if _, err := CleanName(bad); err == nil {
			t.Errorf("CleanName(%q) accepted", bad)
		}
	}
}

// TestAViewerMayNameItselfAndReview: the writes a viewer's session may
// make are naming itself (11.5) and reviewing a report (11.6); the name
// reaches the handler, and every other write is still refused.
func TestAViewerMayNameItselfAndReview(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	s := NewSessions(db, time.Hour, false)
	mw := &Middleware{Sessions: s}
	h := mw.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(NameOf(r.Context()) + "|" + NameOf(WithName(r.Context(), "Later"))))
	}))
	tok, _, _ := s.CreateNamed(ctx, RoleViewer, "Reviewer B")
	send := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: CookieName, Value: tok})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := send("POST", NamePath); rec.Code != 200 || rec.Body.String() != "Reviewer B|Later" {
		t.Errorf("a viewer naming itself: %d %q", rec.Code, rec.Body.String())
	}
	if rec := send("POST", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/review"); rec.Code != 200 {
		t.Errorf("a viewer's review: %d", rec.Code)
	}
	for _, w := range []struct{ method, path string }{
		{"POST", "/rescan"}, {"POST", NamePath + "/x"}, {"POST", "/submissions//review"},
		{"POST", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/review/x"}, {"POST", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/rescan"},
		{"DELETE", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX"}, {"PUT", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/review"},
		{"GET", "/rules"}, {"POST", "/signatures/1/mute"},
	} {
		if rec := send(w.method, w.path); rec.Code == 200 {
			t.Errorf("a viewer's %s %s went through", w.method, w.path)
		}
	}
}
