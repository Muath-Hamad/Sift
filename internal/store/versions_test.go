package store

import (
	"context"
	"testing"
)

// TestVersionsRoundTrip (task 10.5): an analysis pass stores the versions
// a log carries and the submission reads them back in order; a pass that
// finds none leaves the column NULL.
func TestVersionsRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertSubmission(ctx, NewSubmission{ID: "01A", UploadedAt: 1, OriginalName: "a", ContainerType: "text", SHA256: "a", Platform: "android"}); err != nil {
		t.Fatal(err)
	}
	want := []VersionStart{{Version: "5.24.7.37", Line: 669, TSMs: 1729677748702}, {Version: "5.24.7.40", Line: 1017, TSMs: 1729677770000}}
	if err := db.WriteAnalysis(ctx, "01A", &Analysis{Versions: want}); err != nil {
		t.Fatal(err)
	}
	s, err := db.GetSubmission(ctx, "01A")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Versions) != 2 || s.Versions[0] != want[0] || s.Versions[1] != want[1] {
		t.Errorf("versions = %+v, want %+v", s.Versions, want)
	}
	if err := db.WriteAnalysis(ctx, "01A", &Analysis{}); err != nil {
		t.Fatal(err)
	}
	var null bool
	if err := db.r.QueryRowContext(ctx, `SELECT versions IS NULL FROM submissions WHERE id = '01A'`).Scan(&null); err != nil || !null {
		t.Errorf("a pass with no versions left the column %v (%v)", null, err)
	}
	if _, err := db.w.ExecContext(ctx, `UPDATE submissions SET versions = 'not json' WHERE id = '01A'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetSubmission(ctx, "01A"); err == nil {
		t.Error("a versions column that is not JSON should fail the read")
	}
}
