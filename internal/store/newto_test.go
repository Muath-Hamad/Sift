package store

import (
	"context"
	"strings"
	"testing"
)

// TestNewToTheReader is task 11.13 in the store: a report is new to a
// reader who never opened it, or whose review someone else changed after
// they last opened it; their own review is not news to them; each reader
// has their own marks; opening clears a mark and a later review brings it
// back.
func TestNewToTheReader(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"01A", "01B", "01C", "01D"} {
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: int64(i + 1), OriginalName: id, ContainerType: "text", SHA256: "sha-" + id, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
	}
	const me, other = "Reviewer A", "Reviewer B"
	view := func(id, name string, at int64) {
		t.Helper()
		if err := db.RecordView(ctx, id, name, at); err != nil {
			t.Fatal(err)
		}
	}
	review := func(id, name string, at int64) {
		t.Helper()
		if err := db.SetReview(ctx, id, "reviewed", name, "", at); err != nil {
			t.Fatal(err)
		}
	}
	// 01A: seen, nothing since. 01B: nobody opened it. 01C: seen, then
	// reviewed by someone else. 01D: seen, then reviewed by me.
	view("01A", me, 100)
	view("01C", me, 100)
	review("01C", other, 200)
	view("01D", me, 100)
	review("01D", me, 200)
	view("01A", other, 50)
	marks := func(name string, newOnly bool) string {
		t.Helper()
		res, err := db.ListSubmissions(ctx, ListFilter{Reader: name, NewOnly: newOnly})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range res.Rows {
			out = append(out, s.ID+":"+s.New)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		name    string
		newOnly bool
		want    string
	}{
		{me, false, "01D: 01C:changed 01B:unopened 01A:"},
		{me, true, "01C:changed 01B:unopened"},
		{other, false, "01D:unopened 01C:unopened 01B:unopened 01A:"},
		{"", true, "01D: 01C: 01B: 01A:"}, // no reader: no marks, and the filter is off
	} {
		if got := marks(c.name, c.newOnly); got != c.want {
			t.Errorf("marks for %q (new only %v) = %q, want %q", c.name, c.newOnly, got, c.want)
		}
	}
	if n, err := db.CountNew(ctx, me); err != nil || n != 2 {
		t.Errorf("CountNew(me) = %d, %v; want 2", n, err)
	}

	// opening clears a mark; another's later review brings one back
	view("01B", me, 300)
	review("01A", other, 400)
	if got := marks(me, true); got != "01C:changed 01A:changed" {
		t.Errorf("after opening 01B and a review of 01A: %q", got)
	}
	if n, err := db.CountNew(ctx, other); err != nil || n != 3 {
		t.Errorf("CountNew(other) = %d, %v; want 3", n, err)
	}
}
