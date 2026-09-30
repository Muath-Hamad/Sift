package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/config"
)

// TestOpenModeReadersSignInByName is task 11.6 for a viewer without a
// password: in open mode the top bar offers a reader "Add your name"; the
// name alone starts a viewer session, which is then noted and reviews;
// with neither a name nor a password the form says what it needs; another
// site may not sign a visitor in; the admin's password works as before.
func TestOpenModeReadersSignInByName(t *testing.T) {
	s, c := newPipelineServerWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	id := uploadMock(t, s, c)
	ctx := context.Background()

	// an anonymous reader is offered a name in the top bar
	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{}))
	if !strings.Contains(page, `<form class="menu-pop name-pop" method="post" action="/login" hidden>`) || !strings.Contains(page, `<span class="nn">Add your name</span>`) {
		t.Error("an anonymous reader in open mode is not offered a name")
	}
	if login := readBody(do(t, s, "GET", "/login", opts{})); !strings.Contains(login, "only to sign in as the admin") || strings.Contains(login, `autocomplete="current-password" autofocus required`) {
		t.Error("the open-mode sign-in form still requires the password")
	}

	// a name alone signs in as a viewer
	res := do(t, s, "POST", "/login", opts{form: url.Values{"name": {"Reviewer B"}, "next": {"/submissions/" + id}}})
	if res.StatusCode != 303 || res.Header.Get("Location") != "/submissions/"+id {
		t.Fatalf("a name alone: %d → %s", res.StatusCode, res.Header.Get("Location"))
	}
	var v *http.Cookie
	for _, ck := range res.Cookies() {
		if ck.Name == "sift_session" {
			v = ck
		}
	}
	if v == nil {
		t.Fatal("no session")
	}
	vpage := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: v}))
	if !strings.Contains(vpage, `<span class="nn">Reviewer B</span>`) || !strings.Contains(vpage, `hx-post="/submissions/`+id+`/review"`) || strings.Contains(vpage, `hx-post="/submissions/`+id+`/rescan"`) {
		t.Error("the named reader is not a named viewer who may review and nothing more")
	}
	if views, _ := s.deps.DB.ViewsFor(ctx, id); len(views) != 1 || views[0].Name != "Reviewer B" {
		t.Errorf("views = %+v", views)
	}
	if box := readBody(do(t, s, "POST", "/submissions/"+id+"/review", opts{cookie: v, htmx: true, form: url.Values{"state": {"reviewed"}}})); !strings.Contains(box, `<span class="rp-state">Reviewed · Reviewer B</span>`) {
		t.Errorf("the named reader's review: %s", box)
	}

	// neither a name nor a password: a sentence, not a wrong password
	res = do(t, s, "POST", "/login", opts{form: url.Values{"name": {""}}})
	if body := readBody(res); res.StatusCode != 400 || !strings.Contains(body, "Give your name to be listed on what you read, or the admin password to sign in as the admin.") {
		t.Errorf("nothing given: %d", res.StatusCode)
	}
	if left := s.limiter.Remaining("192.0.2.1"); left != 5 {
		t.Errorf("asking for a name cost %d attempts", 5-left)
	}
	// another site may not sign a visitor in under a name it chose
	req := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"name": {"Someone else"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("a cross-site name sign-in = %d, want 403", rec.Code)
	}
	// a wrong password is still a wrong password
	if res := do(t, s, "POST", "/login", opts{form: url.Values{"password": {"nope"}, "name": {"Reviewer B"}}}); res.StatusCode != 401 {
		t.Errorf("a wrong password in open mode = %d", res.StatusCode)
	}
}

// TestANameAloneSignsInOnlyWhenReadingIsOpen: with the viewer password
// set, or the admin's alone, a name without a password opens nothing.
func TestANameAloneSignsInOnlyWhenReadingIsOpen(t *testing.T) {
	for _, mode := range []string{"password", "admin"} {
		s, _ := newPipelineServerWith(t, func(cfg *config.Config) {
			cfg.ViewerAccess = mode
			if mode == "password" {
				cfg.ViewerPassword = "look-only"
			}
		})
		res := do(t, s, "POST", "/login", opts{form: url.Values{"name": {"Reviewer B"}}})
		if res.StatusCode != 401 {
			t.Errorf("%s mode: a name alone = %d, want 401", mode, res.StatusCode)
		}
		if page := readBody(do(t, s, "GET", "/no-such-page", opts{})); strings.Contains(page, `action="/login" hidden`) {
			t.Errorf("%s mode offers a name to an anonymous reader", mode)
		}
	}
}
