package store

import (
	"context"
	"testing"
)

// TestMessageOnlyReportsAreAKindApart is task 13.4 in the store: a report
// without a log is stored as StatusMessage, the list leaves it out unless
// its kind asks for it, the filter bar counts it, and neither "new to
// you" nor the timeline counts it.
func TestMessageOnlyReportsAreAKindApart(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	add := func(id, status string) {
		t.Helper()
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: 1, OriginalName: id + ".zip", ContainerType: "zip", SHA256: "sha-" + id,
			UserMessage: "hello " + id, Platform: "ios", Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	add("01A", "")
	add("01B", StatusMessage)
	add("01C", StatusMessage)
	if s, _ := db.GetSubmission(ctx, "01A"); s.ParseStatus != "queued" {
		t.Errorf("a report with a log starts %q, want queued", s.ParseStatus)
	}
	if s, _ := db.GetSubmission(ctx, "01B"); s.ParseStatus != StatusMessage {
		t.Errorf("a message-only report starts %q", s.ParseStatus)
	}

	for kind, want := range map[string][]string{"": {"01A"}, KindMessages: {"01C", "01B"}, KindAll: {"01C", "01B", "01A"}} {
		res, err := db.ListSubmissions(ctx, ListFilter{Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range res.Rows {
			got = append(got, r.ID)
		}
		if res.Total != len(want) || len(got) != len(want) {
			t.Errorf("kind %q: %v (total %d), want %v", kind, got, res.Total, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("kind %q: %v, want %v", kind, got, want)
				break
			}
		}
	}
	// the search narrows within the kind
	if res, _ := db.ListSubmissions(ctx, ListFilter{Kind: KindMessages, Query: "hello 01B"}); res.Total != 1 {
		t.Errorf("search within messages = %d", res.Total)
	}

	o, err := db.SubmissionFilterOptions(ctx)
	if err != nil || o.Messages != 2 {
		t.Errorf("filter options count %d messages (%v), want 2", o.Messages, err)
	}

	// new to a reader who opened nothing: the reports with a log alone,
	// as the list's default shows them
	if n, err := db.CountNew(ctx, "ana"); n != 1 || err != nil {
		t.Errorf("CountNew = %d %v, want 1", n, err)
	}

	rows, err := db.TimelineRows(ctx)
	if err != nil || len(rows) != 1 || rows[0].ID != "01A" {
		t.Errorf("timeline rows = %+v %v, want 01A alone", rows, err)
	}
}
