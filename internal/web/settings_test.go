package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/files"
)

// ---- 7.3 ----

// TestSettingsPageShowsTheEffectiveConfig checks the page names the
// variables config.Load actually reads, redacts the password, and offers no
// form: configuration is environment-only (§7.7, §15).
func TestSettingsPageShowsTheEffectiveConfig(t *testing.T) {
	s := newTestServer(t)
	c := login(t, s)
	body := readBody(do(t, s, "GET", "/settings", opts{cookie: c}))

	for _, name := range []string{
		"SIFT_PORT", "SIFT_BIND", "SIFT_DATA_DIR", "SIFT_ADMIN_PASSWORD", "SIFT_VIEWER_ACCESS", "SIFT_VIEWER_PASSWORD", "SIFT_SESSION_TTL",
		"SIFT_COOKIE_SECURE", "SIFT_MAX_UPLOAD_MB", "SIFT_PARSE_WORKERS", "SIFT_LOG_LEVEL",
		"SIFT_APP_PACKAGE_PREFIX", "SIFT_IOS_APP_PREFIX",
	} {
		if !strings.Contains(body, name) {
			t.Errorf("the settings page does not show %s", name)
		}
	}
	// the mockup's invented names must not be here
	for _, invented := range []string{"SIFT_PASSWORD", "SIFT_TIMEZONE", "SIFT_RETENTION", "SIFT_LISTEN"} {
		if strings.Contains(body, invented) {
			t.Errorf("the settings page shows %s, which is not a variable Sift reads", invented)
		}
	}
	if strings.Contains(body, testPassword) {
		t.Error("the settings page leaks the admin password")
	}
	if !strings.Contains(body, "•••• (plain)") {
		t.Error("the password is not redacted as ••••")
	}
	if !strings.Contains(body, "Configuration is read from environment variables") {
		t.Error("the page does not say configuration is environment-only")
	}
	// storage and about rows
	for _, want := range []string{"Submissions", "Signatures", "Events", "Version", "Build", "Rules"} {
		if !strings.Contains(body, ">"+want+"</td>") {
			t.Errorf("the settings page has no %q row", want)
		}
	}
	// without a pipeline there is nothing to rescan or rebuild
	if strings.Contains(body, "Rebuild missing indexes") {
		t.Error("a build with no worker pool offers the rebuild button anyway")
	}
	if res := do(t, s, "POST", "/rebuild-indexes", opts{cookie: c, htmx: true}); res.StatusCode != 404 {
		t.Errorf("POST /rebuild-indexes with no pipeline = %d, want 404", res.StatusCode)
	}
}

// TestSettingsStorageAndRebuild is the page with real data behind it: the
// counts reconcile, and "Rebuild missing indexes" finds and repairs a
// corrupt sidecar and answers with a sentence.
func TestSettingsStorageAndRebuild(t *testing.T) {
	s, c := newPipelineServer(t)
	ctx := context.Background()
	if _, err := s.deps.DB.SeedRules(ctx, analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	id := uploadMock(t, s, c)

	counts, err := s.deps.DB.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counts.Submissions != 1 || counts.Events != 10 || counts.Signatures == 0 || counts.BuiltinRules == 0 || counts.CustomRules != 0 {
		t.Fatalf("counts = %+v", counts)
	}

	body := readBody(do(t, s, "GET", "/settings", opts{cookie: c}))
	if !strings.Contains(body, "Rescan all") || !strings.Contains(body, "Rebuild missing indexes") {
		t.Error("the settings page is missing its buttons")
	}
	for _, want := range []string{"Database", "Files", "built-in"} {
		if !strings.Contains(body, want) {
			t.Errorf("the settings page does not mention %q", want)
		}
	}
	if strings.Contains(body, ">0 B<") {
		t.Error("the storage table reports 0 B with a submission on disk")
	}

	// nothing broken yet
	res := do(t, s, "POST", "/rebuild-indexes", opts{cookie: c, htmx: true})
	if got := readBody(res); res.StatusCode != 200 || !strings.Contains(got, "Every index is present.") {
		t.Fatalf("rebuild with healthy indexes = %d: %s", res.StatusCode, got)
	}

	// corrupt the sidecar, then rebuild it through the button
	dir, err := s.deps.Files.SubmissionDir(id)
	if err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(dir, "log.idx")
	before, err := os.ReadFile(idx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(idx, before[:64], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := files.CheckIndex(idx); err == nil {
		t.Fatal("a truncated index passed CheckIndex")
	}

	res = do(t, s, "POST", "/rebuild-indexes", opts{cookie: c, htmx: true})
	if got := readBody(res); res.StatusCode != 200 || !strings.Contains(got, "Rebuilt 1 index.") {
		t.Fatalf("rebuild with a corrupt index = %d: %s", res.StatusCode, got)
	}
	if err := files.CheckIndex(idx); err != nil {
		t.Errorf("the index is still broken after a rebuild: %v", err)
	}
	after, err := os.ReadFile(idx)
	if err != nil || len(after) != len(before) {
		t.Errorf("rebuilt index is %d bytes, was %d (%v)", len(after), len(before), err)
	}

	// the same guards every other action has
	if res := do(t, s, "POST", "/rebuild-indexes", opts{cookie: c}); res.StatusCode < 400 {
		t.Errorf("a plain POST without a CSRF token was accepted: %d", res.StatusCode)
	}
	if res := do(t, s, "POST", "/rebuild-indexes", opts{}); res.StatusCode != 401 && res.StatusCode != 303 {
		t.Errorf("no session = %d", res.StatusCode)
	}
}

func TestFmtBytes(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{{0, "0 B"}, {512, "512 B"}, {1024, "1 KB"}, {98304, "96 KB"}, {1 << 20, "1.0 MB"}, {224395264, "214.0 MB"}, {2040109465, "1.9 GB"}} {
		if got := fmtBytes(tc.n); got != tc.want {
			t.Errorf("fmtBytes(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}
