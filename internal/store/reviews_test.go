package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestReviewsAndViews is task 11.5 in the store: views keep the first
// visit and move the latest; a review is set, replaced and cleared; the
// list filters by it and carries it; both go with a deleted report.
func TestReviewsAndViews(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"01AAA", "01BBB", "01CCC"} {
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: int64(i + 1), OriginalName: id + ".zip", ContainerType: "zip", SHA256: "sha-" + id, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
	}

	// views
	for _, v := range []struct {
		name string
		at   int64
	}{{"Reviewer A", 100}, {"Reviewer B", 150}, {"Reviewer A", 200}, {"Reviewer A", 120}} {
		if err := db.RecordView(ctx, "01AAA", v.name, v.at); err != nil {
			t.Fatal(err)
		}
	}
	views, err := db.ViewsFor(ctx, "01AAA")
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 || views[0] != (View{Name: "Reviewer A", FirstAt: 100, LastAt: 200}) || views[1] != (View{Name: "Reviewer B", FirstAt: 150, LastAt: 150}) {
		t.Errorf("views = %+v", views)
	}

	// reviews
	if r, err := db.ReviewFor(ctx, "01AAA"); r != nil || err != nil {
		t.Errorf("a new report has review %+v %v", r, err)
	}
	if err := db.SetReview(ctx, "01AAA", ReviewReviewing, "Reviewer A", "", 300); err != nil {
		t.Fatal(err)
	}
	if err := db.SetReview(ctx, "01AAA", ReviewReviewed, "Reviewer B", "Known push issue", 400); err != nil {
		t.Fatal(err)
	}
	if r, _ := db.ReviewFor(ctx, "01AAA"); r == nil || *r != (Review{State: ReviewReviewed, Name: "Reviewer B", Note: "Known push issue", At: 400}) {
		t.Errorf("review = %+v", r)
	}
	if err := db.SetReview(ctx, "01BBB", ReviewReviewing, "Reviewer A", "", 500); err != nil {
		t.Fatal(err)
	}
	if err := db.SetReview(ctx, "01AAA", "lost", "x", "", 1); err == nil || !strings.Contains(err.Error(), "reviewing") {
		t.Errorf("a bad state: %v", err)
	}
	if err := db.SetReview(ctx, "01ZZZ", ReviewReviewed, "x", "", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown report: %v", err)
	}

	// the list filters by the state and carries each row's review
	for review, want := range map[string]string{"": "01CCC,01BBB,01AAA", "new": "01CCC", "reviewing": "01BBB", "reviewed": "01AAA"} {
		res, err := db.ListSubmissions(ctx, ListFilter{Review: review})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, s := range res.Rows {
			ids = append(ids, s.ID)
		}
		if strings.Join(ids, ",") != want || res.Total != len(ids) {
			t.Errorf("review=%q lists %v (total %d), want %s", review, ids, res.Total, want)
		}
		for _, s := range res.Rows {
			switch s.ID {
			case "01AAA":
				if s.Review == nil || s.Review.Name != "Reviewer B" {
					t.Errorf("01AAA's row review = %+v", s.Review)
				}
			case "01CCC":
				if s.Review != nil {
					t.Errorf("01CCC has a review %+v", s.Review)
				}
			}
		}
	}

	// cleared, it is new again; deleted, nothing of it stays
	if err := db.ClearReview(ctx, "01BBB"); err != nil {
		t.Fatal(err)
	}
	if r, _ := db.ReviewFor(ctx, "01BBB"); r != nil {
		t.Errorf("a cleared review reads %+v", r)
	}
	if err := db.DeleteSubmission(ctx, "01AAA"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.r.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM reviews WHERE submission_id = '01AAA') + (SELECT COUNT(*) FROM report_views WHERE submission_id = '01AAA')`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a deleted report left %d review and view rows (%v)", n, err)
	}
}
