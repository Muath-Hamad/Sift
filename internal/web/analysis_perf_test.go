package web

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/store"
)

// budget is §17's line for the analysis page.
const analysisBudget = 300 * time.Millisecond

// TestAnalysisPageBudget is 6.1's second acceptance: the page renders
// inside §17's budget on a generated dataset of 1 000 submissions and
// ~200 000 signatures. It runs testdata/gen, which needs a couple of
// minutes of CPU, so `go test -short` skips it.
func TestAnalysisPageBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: the analysis budget needs the 1 000-submission generator")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the Go toolchain is not on PATH, so testdata/gen cannot be run")
	}

	dataDir := filepath.Join(t.TempDir(), "gen")
	cmd := exec.Command(goBin, "run", "./testdata/gen", "-data", dataDir, "-subs", "1000", "-sigs", "200")
	cmd.Dir = "../.."
	cmd.Stderr = os.Stderr
	start := time.Now()
	if out, err := cmd.Output(); err != nil {
		t.Fatalf("generating the dataset: %v\n%s", err, out)
	} else {
		t.Logf("generator: %s(%s)", out, time.Since(start).Round(time.Millisecond))
	}

	s, c := serverOver(t, dataDir)
	var subs, sigs, occ int64
	queryRow(t, s, []any{&subs}, `SELECT COUNT(*) FROM submissions WHERE parse_status = 'ready'`)
	queryRow(t, s, []any{&sigs}, `SELECT COUNT(*) FROM signatures`)
	queryRow(t, s, []any{&occ}, `SELECT COUNT(*) FROM signature_occurrences`)
	t.Logf("dataset: %d submissions, %d signatures, %d occurrences", subs, sigs, occ)
	if subs < 1000 || sigs < 150_000 {
		t.Fatalf("the generator wrote %d submissions and %d signatures; §17 sizes the page for 1 000 and 200 000", subs, sigs)
	}

	// Every shape the page is opened in: the default view, the two sorts,
	// the widest window, and a filtered one.
	for _, tc := range []struct{ name, path string }{
		{"default (last 30 days)", "/analysis"},
		{"all time", "/analysis?range=all"},
		{"all time, by occurrences", "/analysis?range=all&sort=total"},
		{"all time, show muted", "/analysis?range=all&show_muted=1"},
		{"filtered by version", "/analysis?range=all&version=5.24.7"},
		{"filtered by device", "/analysis?range=all&device=Pixel+6"},
	} {
		if res := do(t, s, "GET", tc.path, opts{cookie: c}); res.StatusCode != 200 {
			t.Fatalf("%s: GET %s = %d", tc.name, tc.path, res.StatusCode)
		}
		const runs = 5
		took := make([]time.Duration, 0, runs)
		for i := 0; i < runs; i++ {
			start := time.Now()
			res := do(t, s, "GET", tc.path, opts{cookie: c})
			readBody(res)
			took = append(took, time.Since(start))
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		median := took[len(took)/2]
		t.Logf("%-26s median %6s  (min %s, max %s)", tc.name,
			median.Round(time.Millisecond), took[0].Round(time.Millisecond), took[len(took)-1].Round(time.Millisecond))
		if median > analysisBudget {
			t.Errorf("%s took %s, over §17's %s budget", tc.name, median.Round(time.Millisecond), analysisBudget)
		}
	}

	// §17's timeline line: both modes over the same 1 000 submissions,
	// every bucket the page can ask for, at ≤ 50 ms (task 7.1).
	for _, tc := range []struct{ name, path string }{
		{"timeline upload, all", "/api/timeline?mode=upload&range=all&tz=180"},
		{"timeline content, all", "/api/timeline?mode=content&range=all&tz=180"},
		{"timeline upload, 90d", "/api/timeline?mode=upload&range=90d&tz=180"},
		{"timeline content, 7d hours", "/api/timeline?mode=content&range=7d&tz=180"},
	} {
		if res := do(t, s, "GET", tc.path, opts{cookie: c}); res.StatusCode != 200 {
			t.Fatalf("%s: GET %s = %d", tc.name, tc.path, res.StatusCode)
		}
		took := make([]time.Duration, 0, 5)
		for i := 0; i < 5; i++ {
			start := time.Now()
			readBody(do(t, s, "GET", tc.path, opts{cookie: c}))
			took = append(took, time.Since(start))
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		median := took[len(took)/2]
		t.Logf("%-26s median %6s  (min %s, max %s)", tc.name, median.Round(time.Millisecond), took[0].Round(time.Millisecond), took[len(took)-1].Round(time.Millisecond))
		if median > 50*time.Millisecond {
			t.Errorf("%s took %s, over §17's 50 ms budget", tc.name, median.Round(time.Millisecond))
		}
	}

	// A signature page on the hottest signature is the other half of 6.1.
	var hottest int64
	queryRow(t, s, []any{&hottest}, `SELECT id FROM signatures ORDER BY file_count DESC LIMIT 1`)
	path := "/signatures/" + itoa64(hottest)
	do(t, s, "GET", path, opts{cookie: c})
	start = time.Now()
	if res := do(t, s, "GET", path, opts{cookie: c}); res.StatusCode != 200 {
		t.Fatalf("GET %s = %d", path, res.StatusCode)
	}
	if d := time.Since(start); d > analysisBudget {
		t.Errorf("the signature page took %s, over §17's %s budget", d.Round(time.Millisecond), analysisBudget)
	} else {
		t.Logf("%-26s %6s", "signature page", d.Round(time.Millisecond))
	}
}

// serverOver opens an existing DATA_DIR and serves it. There is no
// pipeline: the analysis page never parses anything.
func serverOver(t *testing.T, dataDir string) (*Server, *http.Cookie) {
	t.Helper()
	dir, err := files.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := config.Defaults
	cfg.AdminPassword = testPassword
	cfg.DataDir = dataDir
	s, err := New(Deps{Config: cfg, DB: db, Files: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return s, login(t, s)
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
