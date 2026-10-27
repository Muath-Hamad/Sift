package store

import (
	"context"
	"errors"
	"testing"
)

// TestMappings is task 13.1 in the store: a mapping per version, replaced
// by a new upload for the same version and removed by a delete; the same
// file may serve two versions.
func TestMappings(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if ms, err := db.Mappings(ctx); err != nil || len(ms) != 0 {
		t.Fatalf("a new database lists %v %v", ms, err)
	}
	if _, err := db.GetMapping(ctx, "5.24.7.40"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetMapping of nothing: %v", err)
	}
	m := Mapping{Version: "5.24.7.40", SHA256: "aaa", Size: 10, Classes: 3, Compiler: "R8 8.5.35", FileName: "mapping.txt", UploadedAt: 100, UploadedBy: "Reviewer A"}
	if old, err := db.PutMapping(ctx, m); err != nil || old != "" {
		t.Fatalf("first PutMapping = %q, %v", old, err)
	}
	got, err := db.GetMapping(ctx, "5.24.7.40")
	if err != nil || *got != m {
		t.Errorf("GetMapping = %+v, %v", got, err)
	}
	m2 := Mapping{Version: "5.24.7.40", SHA256: "bbb", Size: 20, Classes: 4, FileName: "mapping-2.txt", UploadedAt: 200}
	if old, err := db.PutMapping(ctx, m2); err != nil || old != "aaa" {
		t.Errorf("replacing PutMapping = %q, %v; want the old hash", old, err)
	}
	if got, _ := db.GetMapping(ctx, "5.24.7.40"); *got != m2 {
		t.Errorf("after replace = %+v", got)
	}
	if _, err := db.PutMapping(ctx, Mapping{Version: "5.24.7.37", SHA256: "bbb", Size: 20, Classes: 4, FileName: "same.txt", UploadedAt: 150}); err != nil {
		t.Fatal(err)
	}
	ms, err := db.Mappings(ctx)
	if err != nil || len(ms) != 2 || ms[0].Version != "5.24.7.40" || ms[1].Version != "5.24.7.37" {
		t.Errorf("Mappings = %+v, %v; want the newest upload first", ms, err)
	}
	if sha, err := db.DeleteMapping(ctx, "5.24.7.40"); err != nil || sha != "bbb" {
		t.Errorf("DeleteMapping = %q, %v", sha, err)
	}
	if in, err := db.MappingFileInUse(ctx, "bbb"); err != nil || !in {
		t.Errorf("the file 5.24.7.37 still uses reads as unused: %v %v", in, err)
	}
	if _, err := db.DeleteMapping(ctx, "5.24.7.40"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a second delete: %v", err)
	}
	_, _ = db.DeleteMapping(ctx, "5.24.7.37")
	if in, _ := db.MappingFileInUse(ctx, "bbb"); in {
		t.Error("a file no version names reads as in use")
	}
}

// TestRetraceState: the targets are the ready Android reports with the
// versions they carry; a retrace is recorded with its tag names, which
// win over the names the analysis learned and survive a rescan; clearing
// it brings the learned ones back.
func TestRetraceState(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	add := func(id string, at int64, platform, status, app, versions string) {
		t.Helper()
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: at, OriginalName: id, ContainerType: "text", SHA256: "sha-" + id, Platform: platform}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.w.ExecContext(ctx, `UPDATE submissions SET parse_status = ?, app_version = NULLIF(?, ''), versions = NULLIF(?, '') WHERE id = ?`, status, app, versions, id); err != nil {
			t.Fatal(err)
		}
	}
	add("01A", 1, "android", "ready", "5.24.7.40", `[{"v":"5.24.7.37","line":669},{"v":"5.24.7.40","line":1017}]`)
	add("01B", 2, "android", "ready", "5.24.7.40", "")
	add("01C", 3, "android", "ready", "5.25.0", "not json")
	add("01D", 4, "android", "queued", "5.30.0", "")
	add("01E", 5, "ios", "ready", "7.40", "")

	ts, err := db.RetraceTargets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 3 || ts[0].ID != "01C" || ts[2].ID != "01A" {
		t.Fatalf("targets = %+v; want the three ready Android reports, newest first", ts)
	}
	if v := ts[2].Versions; len(v) != 2 || v[0] != "5.24.7.37" || v[1] != "5.24.7.40" {
		t.Errorf("01A versions = %v", v)
	}
	if v := ts[0].Versions; len(v) != 1 || v[0] != "5.25.0" {
		t.Errorf("a versions column that is not JSON: %v", v)
	}
	if ts[0].Retrace != nil {
		t.Error("a report never retraced has a state")
	}
	vs, err := db.AndroidVersions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []AppVersion{{"5.25.0", 1, 3}, {"5.24.7.40", 2, 2}, {"5.24.7.37", 1, 1}}
	if len(vs) != len(want) {
		t.Fatalf("AndroidVersions = %+v", vs)
	}
	for i := range want {
		if vs[i] != want[i] {
			t.Errorf("AndroidVersions[%d] = %+v, want %+v", i, vs[i], want[i])
		}
	}
	if _, err := db.RetraceTargetFor(ctx, "01E"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an iOS report as a target: %v", err)
	}

	// learned names first, then the mapping's
	if err := db.WriteAnalysis(ctx, "01A", &Analysis{TagNames: map[string]string{"g7": "Guess", "p": "BaseJob"}}); err != nil {
		t.Fatal(err)
	}
	r := Retrace{Key: "5.24.7.40@bbb", State: RetraceDone, Lines: 12, Tags: 1, At: 300}
	if err := db.SetRetrace(ctx, "01A", r, map[string]string{"g7": "UpdateApkJob", "h0": "JobController"}); err != nil {
		t.Fatal(err)
	}
	names, err := db.TagNamesFor(ctx, "01A")
	if err != nil || len(names) != 3 || names["g7"] != "UpdateApkJob" || names["p"] != "BaseJob" || names["h0"] != "JobController" {
		t.Errorf("TagNamesFor = %v, %v; want the mapping's g7 over the learned one", names, err)
	}
	if got, err := db.RetraceFor(ctx, "01A"); err != nil || *got != r {
		t.Errorf("RetraceFor = %+v, %v", got, err)
	}
	tgt, err := db.RetraceTargetFor(ctx, "01A")
	if err != nil || tgt.Retrace == nil || *tgt.Retrace != r {
		t.Errorf("RetraceTargetFor = %+v, %v", tgt, err)
	}

	// a rescan relearns its names and leaves the mapping's
	if err := db.WriteAnalysis(ctx, "01A", &Analysis{TagNames: map[string]string{"p": "BaseJob"}}); err != nil {
		t.Fatal(err)
	}
	if names, _ := db.TagNamesFor(ctx, "01A"); names["g7"] != "UpdateApkJob" {
		t.Errorf("a rescan took the mapping's names: %v", names)
	}

	// a second retrace replaces the first, names and all
	failed := Retrace{Key: "5.24.7.40@ccc", State: RetraceFailed, Error: "The mapping file is missing.", At: 400}
	if err := db.SetRetrace(ctx, "01A", failed, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.RetraceFor(ctx, "01A"); *got != failed {
		t.Errorf("after a failed retrace = %+v", got)
	}
	if names, _ := db.TagNamesFor(ctx, "01A"); names["g7"] != "" || names["p"] != "BaseJob" {
		t.Errorf("after a retrace with no names = %v", names)
	}

	if err := db.SetRetrace(ctx, "01A", r, map[string]string{"g7": "UpdateApkJob"}); err != nil {
		t.Fatal(err)
	}
	if err := db.ClearRetrace(ctx, "01A"); err != nil {
		t.Fatal(err)
	}
	if got, err := db.RetraceFor(ctx, "01A"); got != nil || err != nil {
		t.Errorf("after ClearRetrace = %+v, %v", got, err)
	}
	if names, _ := db.TagNamesFor(ctx, "01A"); len(names) != 1 || names["p"] != "BaseJob" {
		t.Errorf("after ClearRetrace the names are %v; want the learned ones back", names)
	}

	// a deleted report takes its retrace with it
	_ = db.SetRetrace(ctx, "01A", r, map[string]string{"g7": "UpdateApkJob"})
	if err := db.DeleteSubmission(ctx, "01A"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.r.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM retraces) + (SELECT COUNT(*) FROM mapped_tags)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a deleted report left %d retrace rows (%v)", n, err)
	}
}

func TestMappingKey(t *testing.T) {
	sha := map[string]string{"5.24.7.40": "bbb", "5.24.7.37": "aaa"}
	cases := []struct {
		versions []string
		want     string
	}{
		{nil, ""},
		{[]string{"5.30.0"}, ""},
		{[]string{"5.24.7.40", "5.24.7.37"}, "5.24.7.37@aaa,5.24.7.40@bbb"},
		{[]string{"5.24.7.40", "5.30.0"}, "5.24.7.40@bbb"},
	}
	for _, c := range cases {
		if got := MappingKey(c.versions, sha); got != c.want {
			t.Errorf("MappingKey(%v) = %q, want %q", c.versions, got, c.want)
		}
	}
}

func TestVersionAfter(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"5.24.7.40", "5.24.7.37", true},
		{"5.24.7.37", "5.24.7.40", false},
		{"5.10", "5.9", true},
		{"5.24.7", "5.24", true},
		{"5.24", "5.24.7", false},
		{"5.24.7.40-beta", "5.24.7.40-alpha", true},
		{"1.0", "1.0", false},
	}
	for _, c := range cases {
		if got := versionAfter(c.a, c.b); got != c.want {
			t.Errorf("versionAfter(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
