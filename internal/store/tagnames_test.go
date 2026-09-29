package store

import (
	"context"
	"testing"
)

// TestTagNames is task 10.3 in the store: an analysis pass writes what
// its log's stack frames name the short tags, a rescan replaces it, and
// the analysis page's rows carry a name only when every report under the
// filter that holds the row learned the same one — an obfuscated build's
// short names change with the build and repeat across packages.
func TestTagNames(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	sub := func(id, version string) {
		t.Helper()
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: 1, OriginalName: id, ContainerType: "text", SHA256: "sha-" + id, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.w.ExecContext(ctx, `UPDATE submissions SET parse_status = 'ready', app_version = ? WHERE id = ?`, version, id); err != nil {
			t.Fatal(err)
		}
	}
	sub("01A", "5.24.7")
	sub("01B", "5.24.7")
	sub("01C", "5.25.0")
	g7 := SignatureOcc{Hash: "h-g7", Level: "I", Tag: "g7", Normalized: "Checking for APK update...", Sample: "Checking for APK update...", Count: 2, FirstLine: 10}
	onOpen := SignatureOcc{Hash: "h-p", Level: "I", Tag: "p", Normalized: "onOpen()", Sample: "onOpen()", Count: 1, FirstLine: 3}
	write := func(id string, names map[string]string, sigs ...SignatureOcc) {
		t.Helper()
		if err := db.WriteAnalysis(ctx, id, &Analysis{Signatures: sigs, TagNames: names}); err != nil {
			t.Fatal(err)
		}
	}
	all := SignatureQuery{Section: SectionAny, Limit: 10}
	names := func(f AnalysisFilter) (sig, tag string) {
		t.Helper()
		stats, _, err := db.TopSignatures(ctx, f, all)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range stats {
			if s.Tag == "g7" {
				sig = s.TagName
			} else if s.TagName != "" {
				t.Errorf("signature %s/%s got the name %q", s.Tag, s.Normalized, s.TagName)
			}
		}
		tags, err := db.TopTags(ctx, f, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range tags {
			if x.Tag == "g7" {
				tag = x.Name
			} else if x.Name != "" {
				t.Errorf("tag %s got the name %q", x.Tag, x.Name)
			}
		}
		return sig, tag
	}

	// no report has learned anything: no name, and the lookups are skipped
	write("01A", nil, g7, onOpen)
	if s, g := names(AnalysisFilter{}); s != "" || g != "" {
		t.Errorf("names with nothing learned: %q %q", s, g)
	}

	// one report, one name: its rows and the signature page carry it
	write("01A", map[string]string{"g7": "UpdateApkJob"}, g7, onOpen)
	if got, err := db.TagNamesFor(ctx, "01A"); err != nil || len(got) != 1 || got["g7"] != "UpdateApkJob" {
		t.Fatalf("TagNamesFor = %v %v", got, err)
	}
	if s, g := names(AnalysisFilter{}); s != "UpdateApkJob" || g != "UpdateApkJob" {
		t.Errorf("one report that learned it: %q %q", s, g)
	}
	var id int64
	if err := db.r.QueryRowContext(ctx, `SELECT id FROM signatures WHERE hash = 'h-g7'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if st, err := db.SignatureStatFor(ctx, id, AnalysisFilter{}); err != nil || st.TagName != "UpdateApkJob" {
		t.Errorf("SignatureStatFor = %+v %v", st, err)
	}

	// a second report of the build holds the signature but learned nothing:
	// its g7 may be another class, so no row names it...
	write("01B", nil, g7)
	if s, g := names(AnalysisFilter{}); s != "" || g != "" {
		t.Errorf("a report without the name should hide it: %q %q", s, g)
	}
	// ...until it learns the same name
	write("01B", map[string]string{"g7": "UpdateApkJob"}, g7)
	if s, g := names(AnalysisFilter{}); s != "UpdateApkJob" || g != "UpdateApkJob" {
		t.Errorf("two reports that agree: %q %q", s, g)
	}

	// another build calls a different class g7: the reports disagree, and
	// only a filter down to one build names it again
	write("01C", map[string]string{"g7": "ProfileSyncJob"}, g7)
	if s, g := names(AnalysisFilter{}); s != "" || g != "" {
		t.Errorf("two builds that disagree: %q %q", s, g)
	}
	if s, g := names(AnalysisFilter{Version: "5.25.0"}); s != "ProfileSyncJob" || g != "ProfileSyncJob" {
		t.Errorf("filtered to 5.25.0: %q %q", s, g)
	}
	if s, g := names(AnalysisFilter{Version: "5.24.7"}); s != "UpdateApkJob" || g != "UpdateApkJob" {
		t.Errorf("filtered to 5.24.7: %q %q", s, g)
	}

	// a rescan replaces what the pass before learned
	write("01C", nil, g7)
	if got, _ := db.TagNamesFor(ctx, "01C"); got != nil {
		t.Errorf("a rescan kept the old names: %v", got)
	}
	// and deleting a report takes its names with it
	if err := db.DeleteSubmission(ctx, "01A"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM tag_names WHERE submission_id = '01A'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a deleted report left %d tag names (%v)", n, err)
	}
}
