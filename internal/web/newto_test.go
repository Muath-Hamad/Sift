package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/config"
)

// TestNewToYouInTheList is task 11.13 in the web: a named reader's list
// marks what is new to them and counts it; opening a report clears its
// mark; someone else's later review marks it changed; the filter lists only
// what is new, with its own empty state; a reader with no name sees no
// marks and no filter, and the address cannot name one.
func TestNewToYouInTheList(t *testing.T) {
	s, admin := newPipelineServerWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	android := uploadMock(t, s, admin)
	ios := uploadFile(t, s, admin, iosMockZipPath)
	waitReady(t, s, android)
	waitReady(t, s, ios)
	reader, _, _ := signIn(t, s, "", "Reviewer A") // open mode: a name, no password
	if reader == nil {
		t.Fatal("a name alone started no session")
	}
	marks := func(c *http.Cookie, query string) map[string]string {
		t.Helper()
		body := getList(t, s, c, query)
		out := map[string]string{}
		for _, id := range rowIDs(body) {
			i := strings.Index(body, `<tr data-id="`+id+`"`)
			row := body[i : i+strings.Index(body[i:], ">")]
			out[id] = ""
			if j := strings.Index(row, `data-new="`); j >= 0 {
				out[id] = strings.SplitN(row[j+len(`data-new="`):], `"`, 2)[0]
			}
		}
		return out
	}

	if got := marks(reader, ""); got[android] != "unopened" || got[ios] != "unopened" {
		t.Errorf("a new reader's marks = %v, want both unopened", got)
	}
	page := readBody(do(t, s, "GET", "/", opts{cookie: reader}))
	for _, want := range []string{`<input type="checkbox" name="unseen" value="1">New to you<span class="badge badge-count new-count">2</span>`, `class="new-dot" role="img" aria-label="New to you"`, "dot marks a report new to you"} {
		if !strings.Contains(page, want) {
			t.Errorf("the reader's page lacks %s", want)
		}
	}

	// opening a report clears its mark
	do(t, s, "GET", "/submissions/"+android, opts{cookie: reader})
	if got := marks(reader, ""); got[android] != "" || got[ios] != "unopened" {
		t.Errorf("after opening the Android report: %v", got)
	}
	// someone else reviews it a moment after: changed, and the dot says by
	// whom (the store's clock, so the order is certain)
	views, err := s.deps.DB.ViewsFor(context.Background(), android)
	if err != nil || len(views) != 1 || views[0].Name != "Reviewer A" {
		t.Fatalf("views of the Android report = %+v, %v", views, err)
	}
	reviewedAt := views[0].LastAt + 1
	if err := s.deps.DB.SetReview(context.Background(), android, "reviewed", "Reviewer B", "", reviewedAt); err != nil {
		t.Fatal(err)
	}
	if got := marks(reader, ""); got[android] != "changed" {
		t.Errorf("after another's review: %v", got)
	}
	if body := getList(t, s, reader, ""); !strings.Contains(body, `title="Marked reviewed by Reviewer B since you last opened it"`) {
		t.Error("the changed mark does not say who reviewed it")
	}

	// the filter: both, with its chip; then nothing, with its own words
	if got := marks(reader, "unseen=1"); len(got) != 2 {
		t.Errorf("unseen=1 lists %v, want both", got)
	}
	if body := getList(t, s, reader, "unseen=1"); !strings.Contains(body, "Showing: <strong>new to you</strong>") {
		t.Error("the filter has no chip")
	}
	for time.Now().UnixMilli() <= reviewedAt { // opening it again comes after the review
		time.Sleep(time.Millisecond)
	}
	do(t, s, "GET", "/submissions/"+android, opts{cookie: reader})
	do(t, s, "GET", "/submissions/"+ios, opts{cookie: reader})
	if body := getList(t, s, reader, "unseen=1"); !strings.Contains(body, "Nothing new to you.") || len(rowIDs(body)) != 0 {
		t.Errorf("with everything opened, unseen=1 reads: %s", body)
	}
	if page := readBody(do(t, s, "GET", "/", opts{cookie: reader})); strings.Contains(page, `New to you<span class="badge badge-count new-count">`) {
		t.Error("the filter still counts reports after all were opened")
	}

	// no name: no marks, no filter, and ?unseen=1 does not invent a reader
	if page := readBody(do(t, s, "GET", "/", opts{})); strings.Contains(page, `name="unseen"`) || strings.Contains(page, "data-new=") {
		t.Error("a reader with no name is offered marks or the filter")
	}
	if got := marks(nil, "unseen=1"); len(got) != 2 || got[android] != "" {
		t.Errorf("an unnamed ?unseen=1 lists %v, want both unmarked", got)
	}
}
