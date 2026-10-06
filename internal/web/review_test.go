package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
)

// signIn posts the sign-in form and returns the session cookie and the
// name cookie the response set.
func signIn(t *testing.T, s *Server, password, name string) (session, nameC *http.Cookie, res *http.Response) {
	t.Helper()
	res = do(t, s, "POST", "/login", opts{form: url.Values{"password": {password}, "name": {name}}})
	for _, c := range res.Cookies() {
		switch c.Name {
		case "sift_session":
			session = c
		case nameCookieName:
			nameC = c
		}
	}
	return session, nameC, res
}

// TestWhoHasSeenAndReviewedAReport is tasks 11.5 and 11.6 in the web: a
// name given at sign-in rides on the session and in the browser; opening a
// report notes the name; the admin marks it reviewed, which the report and
// the list show and the list filters by; a viewer must give its name,
// is noted, reviews under it and may rename itself, and nothing more.
func TestWhoHasSeenAndReviewedAReport(t *testing.T) {
	s, c := newPipelineServerWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "password"; cfg.ViewerPassword = "look-only" })
	id := uploadMock(t, s, c)
	ctx := context.Background()

	admin, nameC, res := signIn(t, s, testPassword, "  Reviewer   A ")
	if res.StatusCode != 303 || admin == nil || nameC == nil || nameC.Value != "Reviewer+A" {
		t.Fatalf("sign-in with a name: %d, session %v, name cookie %v", res.StatusCode, admin, nameC)
	}
	// the next sign-in form offers the name back
	if body := readBody(do(t, s, "GET", "/login", opts{cookie: nameC})); !strings.Contains(body, `value="Reviewer A"`) {
		t.Error("the sign-in form does not offer the last name back")
	}
	if _, _, res := signIn(t, s, testPassword, strings.Repeat("x", 41)); res.StatusCode != 400 || !strings.Contains(readBody(res), "A name is at most 40 characters.") {
		t.Errorf("a name too long: %d", res.StatusCode)
	}
	// the admin's name stays optional
	if c, _, res := signIn(t, s, testPassword, ""); res.StatusCode != 303 || c == nil {
		t.Errorf("the admin without a name: %d", res.StatusCode)
	}

	// opening the report notes the reader
	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: admin}))
	for _, want := range []string{
		`<span class="nn">Reviewer A</span>`,
		`<span class="rp-state">Not reviewed</span>`, `<span class="rp-seen">· seen by 1</span>`,
		`data-palette-action="Mark this report reviewed"`, `data-palette-action="Start reviewing this report"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the admin's report page lacks %s", want)
		}
	}
	if views, _ := s.deps.DB.ViewsFor(ctx, id); len(views) != 1 || views[0].Name != "Reviewer A" {
		t.Errorf("views = %+v", views)
	}

	// the admin marks it reviewed, with a note
	res = do(t, s, "POST", "/submissions/"+id+"/review", opts{cookie: admin, htmx: true, form: url.Values{"state": {"reviewed"}, "note": {"  Known push issue  "}}})
	box := readBody(res)
	if res.StatusCode != 200 || !strings.Contains(box, `<span class="rp-state">Reviewed · Reviewer A</span>`) || !strings.Contains(box, `<p class="rv-note">“Known push issue”</p>`) || !strings.Contains(box, `Reopen`) {
		t.Errorf("after marking reviewed (%d): %s", res.StatusCode, box)
	}
	if r, _ := s.deps.DB.ReviewFor(ctx, id); r == nil || r.State != "reviewed" || r.Name != "Reviewer A" || r.Note != "Known push issue" {
		t.Errorf("review = %+v", r)
	}

	// the list shows it and filters by it
	list := readBody(do(t, s, "GET", "/", opts{cookie: admin}))
	if !strings.Contains(list, `id="sort-list-review"`) || !strings.Contains(list, `<span class="review-tag review-reviewed" title="Reviewed by Reviewer A">`) {
		t.Error("the list does not show the review")
	}
	if list := readBody(do(t, s, "GET", "/?review=reviewed", opts{cookie: admin})); !strings.Contains(list, `data-id="`+id+`"`) || !strings.Contains(list, `Review: <strong>reviewed</strong>`) {
		t.Error("review=reviewed does not list the report with its chip")
	}
	if list := readBody(do(t, s, "GET", "/?review=new", opts{cookie: admin})); strings.Contains(list, `data-id="`+id+`"`) {
		t.Error("review=new lists a reviewed report")
	}

	// a viewer signs in with its name (11.6) …
	if _, _, res := signIn(t, s, "look-only", ""); res.StatusCode != 400 || !strings.Contains(readBody(res), "Viewers sign in with their name, so everyone knows who saw and reviewed each report.") {
		t.Errorf("a viewer without a name: %d", res.StatusCode)
	}
	if body := readBody(do(t, s, "GET", "/login", opts{})); !strings.Contains(body, "needed with the viewer password") {
		t.Error("the sign-in form does not say a viewer needs a name")
	}
	// … is noted, sees the review, and reviews under its own name (11.6)
	viewer, _, _ := signIn(t, s, "look-only", "Reviewer B")
	vpage := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: viewer}))
	if !strings.Contains(vpage, `<span class="rp-state">Reviewed · Reviewer A</span>`) || !strings.Contains(vpage, `hx-post="/submissions/`+id+`/review"`) || !strings.Contains(vpage, `data-palette-action="Reopen this report"`) {
		t.Error("a viewer's report page lacks the review or its actions")
	}
	if views, _ := s.deps.DB.ViewsFor(ctx, id); len(views) != 2 || views[0].Name != "Reviewer B" {
		t.Errorf("after the viewer: views = %+v", views)
	}
	if box := readBody(do(t, s, "POST", "/submissions/"+id+"/review", opts{cookie: viewer, htmx: true, form: url.Values{"state": {"none"}}})); !strings.Contains(box, `<span class="rp-state">Not reviewed</span>`) {
		t.Errorf("a viewer reopening: %s", box)
	}
	if box := readBody(do(t, s, "POST", "/submissions/"+id+"/review", opts{cookie: viewer, htmx: true, form: url.Values{"state": {"reviewed"}, "note": {"Seen on 5.21 too"}}})); !strings.Contains(box, `<span class="rp-state">Reviewed · Reviewer B</span>`) {
		t.Errorf("a viewer's review: %s", box)
	}
	if r, _ := s.deps.DB.ReviewFor(ctx, id); r == nil || r.Name != "Reviewer B" || r.Note != "Seen on 5.21 too" {
		t.Errorf("the viewer's review = %+v", r)
	}
	// every other write stays the admin's
	if res := do(t, s, "POST", "/submissions/"+id+"/rescan", opts{cookie: viewer, htmx: true}); res.StatusCode != 403 {
		t.Errorf("a viewer's rescan = %d, want 403", res.StatusCode)
	}
	// but it may rename its own session
	res = do(t, s, "POST", "/session/name", opts{cookie: viewer, htmx: true, form: url.Values{"name": {"Reviewer C"}, "next": {"/submissions/" + id}}})
	if res.StatusCode != 204 || res.Header.Get("HX-Refresh") != "true" {
		t.Errorf("a viewer renaming itself: %d", res.StatusCode)
	}
	if page := readBody(do(t, s, "GET", "/", opts{cookie: viewer})); !strings.Contains(page, `<span class="nn">Reviewer C</span>`) {
		t.Error("the new name does not show in the top bar")
	}

	// errors, as sentences
	for form, want := range map[string]int{"state=lost": 400, "state=": 400} {
		v, _ := url.ParseQuery(form)
		if res := do(t, s, "POST", "/submissions/"+id+"/review", opts{cookie: admin, htmx: true, form: v}); res.StatusCode != want {
			t.Errorf("review %s = %d, want %d", form, res.StatusCode, want)
		}
	}
	if res := do(t, s, "POST", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/review", opts{cookie: admin, htmx: true, form: url.Values{"state": {"reviewed"}}}); res.StatusCode != 404 {
		t.Errorf("review of an unknown report = %d", res.StatusCode)
	}
	if res := do(t, s, "POST", "/session/name", opts{cookie: admin, htmx: true, form: url.Values{"name": {strings.Repeat("x", 41)}}}); res.StatusCode != 400 {
		t.Errorf("a name too long = %d", res.StatusCode)
	}
	// a plain form goes back where it came from, never off the site
	for next, want := range map[string]string{"/submissions/" + id: "/submissions/" + id, "//elsewhere.example": "/"} {
		res := do(t, s, "POST", "/session/name", opts{cookie: admin, form: url.Values{"name": {"Reviewer A"}, "next": {next}, "_csrf": {auth.CSRFToken(admin.Value)}}})
		if res.StatusCode != 303 || res.Header.Get("Location") != want {
			t.Errorf("rename with next=%s: %d → %s, want %s", next, res.StatusCode, res.Header.Get("Location"), want)
		}
	}
}

// TestAnUnnamedAdminNamesThemselfToReview: a session opened without a name
// is asked for one in the review form, and keeps it.
func TestAnUnnamedAdminNamesThemselfToReview(t *testing.T) {
	s, c := newPipelineServer(t)
	id := uploadMock(t, s, c)
	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	if !strings.Contains(page, `<span class="nn">Add your name</span>`) || !strings.Contains(page, `placeholder="So others know who reviewed it"`) {
		t.Error("an unnamed admin is not asked for a name")
	}
	if views, _ := s.deps.DB.ViewsFor(context.Background(), id); len(views) != 0 {
		t.Errorf("an unnamed reader was noted: %+v", views)
	}
	box := readBody(do(t, s, "POST", "/submissions/"+id+"/review", opts{cookie: c, htmx: true, form: url.Values{"state": {"reviewing"}}}))
	if !strings.Contains(box, "Give your name first, so others know who reviewed it.") {
		t.Errorf("a nameless review reads: %s", box)
	}
	box = readBody(do(t, s, "POST", "/submissions/"+id+"/review", opts{cookie: c, htmx: true, form: url.Values{"state": {"reviewing"}, "name": {"Reviewer A"}}}))
	if !strings.Contains(box, `<span class="rp-state">In review · Reviewer A</span>`) || !strings.Contains(box, "Stop review") {
		t.Errorf("a named review reads: %s", box)
	}
	if page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c})); !strings.Contains(page, `<span class="nn">Reviewer A</span>`) {
		t.Error("the name given in the review form did not stay on the session")
	}
}
