package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// Task 11.14: the import from MinIO, with the test binary as the fetcher.

// TestImportHelper is not a test of its own: it is the fake fetcher the
// import tests run as their command (the os/exec way: the test binary run
// again with -test.run). The word after "--" says what to do.
func TestImportHelper(t *testing.T) {
	if os.Getenv("SIFT_IMPORT_HELPER") != "1" {
		t.Skip("the import tests run this as their command")
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 2 {
		os.Exit(2)
	}
	dir := os.Getenv("SIFT_IMPORT_DIR")
	switch args[1] {
	case "copy": // two logs, one in a folder, beside the Finder's and the system's leftovers
		for p, body := range map[string]string{
			"Android_a.zip":         "zip a",
			"2026-09-30/iOS_b.zip":  "zip b",
			".DS_Store":             "finder",
			"__MACOSX/._iOS_b.zip":  "resource fork",
			"2026-09-30/.hidden.gz": "hidden",
		} {
			full := filepath.Join(dir, p)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				os.Exit(4)
			}
			if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
				os.Exit(4)
			}
		}
	case "env": // what it was given, to its output
		env := os.Environ()
		sort.Strings(env)
		for _, kv := range env {
			if strings.HasPrefix(kv, "SIFT_") || strings.HasPrefix(kv, "MC_HOST_") {
				fmt.Println(kv)
			}
		}
		wd, _ := os.Getwd()
		fmt.Println("PWD=" + wd)
	case "fail":
		fmt.Println("mc: listing the bucket")
		fmt.Fprintln(os.Stderr, "mc: <ERROR> Unable to list folder. Access Denied.")
		os.Exit(3)
	case "sleep":
		time.Sleep(time.Minute)
	case "nothing":
	}
	os.Exit(0)
}

// helper is a command line that runs the fake fetcher in a mode.
func helper(t *testing.T, mode string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SIFT_IMPORT_HELPER", "1") // the child inherits Sift's environment
	return `"` + exe + `" -test.run=^TestImportHelper$ -- ` + mode
}

// fakeReceive records what an import reads, as "name=body".
type fakeReceive struct {
	mu   sync.Mutex
	read []string
}

func (f *fakeReceive) Receive(_ context.Context, name string, r io.Reader) Receipt {
	b, _ := io.ReadAll(r)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read = append(f.read, name+"="+string(b))
	return Receipt{Name: name, ID: "id-" + name}
}

// waitRun waits for the import to finish and returns it.
func waitRun(t *testing.T, im *Importer) *ImportRun {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if r := im.Last(); r != nil && !r.Running() {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the import never finished")
	return nil
}

func week() (from, to time.Time) {
	to = time.Now()
	return to.Add(-7 * 24 * time.Hour), to
}

func TestImportReadsWhatTheCommandFetched(t *testing.T) {
	tmp := t.TempDir()
	f := &fakeReceive{}
	im := &Importer{Command: helper(t, "copy"), Timeout: 30 * time.Second, TmpDir: tmp, Receive: f.Receive}
	if !im.On() || (&Importer{}).On() || (*Importer)(nil).On() {
		t.Error("On is not whether a command is set")
	}
	if im.Last() != nil {
		t.Error("a run before the first")
	}
	from, to := week()
	run, err := im.Start("Reviewer A", from, to)
	if err != nil || run.State != ImportFetching || run.By != "Reviewer A" {
		t.Fatalf("Start = %+v, %v", run, err)
	}
	run = waitRun(t, im)
	if run.State != ImportDone || run.Files != 2 || len(run.Receipts) != 2 || run.Sentence != "" || run.Finished.IsZero() {
		t.Fatalf("the run = %+v", run)
	}
	if got := strings.Join(f.read, " "); got != "iOS_b.zip=zip b Android_a.zip=zip a" {
		t.Errorf("read %q, want the two logs in path order and no hidden or __MACOSX file", got)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Errorf("the run left %d entries in the temporary folder", len(entries))
	}
}

// TestImportIsFinishedOnlyWithItsFolderGone is 12.6: whoever sees a run
// finished finds its temporary folder already removed. The watcher never
// sleeps, so it looks at the folder the moment the run stops running.
func TestImportIsFinishedOnlyWithItsFolderGone(t *testing.T) {
	for _, mode := range []string{"copy", "copy", "copy", "fail", "fail"} {
		tmp := t.TempDir()
		im := &Importer{Command: helper(t, mode), Timeout: 30 * time.Second, TmpDir: tmp, Receive: (&fakeReceive{}).Receive}
		from, to := week()
		if _, err := im.Start("the admin", from, to); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(30 * time.Second)
		for r := im.Last(); r.Running(); r = im.Last() {
			if time.Now().After(deadline) {
				t.Fatal("the import never finished")
			}
		}
		if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
			t.Fatalf("a %s run finished with %d entries still in its temporary folder", mode, len(entries))
		}
	}
}

func TestImportGivesTheCommandItsVariablesAndNotThePasswords(t *testing.T) {
	t.Setenv("SIFT_ADMIN_PASSWORD", "admin-secret")
	t.Setenv("SIFT_VIEWER_PASSWORD", "viewer-secret")
	t.Setenv("MC_HOST_minio", "https://key:secret@minio.example.com")
	t.Setenv("SIFT_FROM", "stale") // Sift's own value wins
	im := &Importer{Command: helper(t, "env"), Timeout: 30 * time.Second, TmpDir: t.TempDir(), Receive: (&fakeReceive{}).Receive}
	from := time.Date(2026, 9, 25, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	if _, err := im.Start("Reviewer A", from, to); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, im)
	for _, want := range []string{"SIFT_FROM=2026-09-25T00:00:00Z\n", "SIFT_TO=2026-10-02T00:00:00Z\n", "SIFT_FROM_DATE=2026-09-25\n", "SIFT_TO_DATE=2026-10-01\n",
		"SIFT_IMPORT_DIR=", "SIFT_NEWER_THAN=", "SIFT_OLDER_THAN=", "MC_HOST_minio=https://key:secret@minio.example.com\n"} {
		if !strings.Contains(run.Output, want) {
			t.Errorf("the command was not given %q:\n%s", want, run.Output)
		}
	}
	for _, secret := range []string{"admin-secret", "viewer-secret", "stale"} {
		if strings.Contains(run.Output, secret) {
			t.Errorf("the command was given %q", secret)
		}
	}
	// it runs in the folder it fills
	dir, pwd := "", ""
	for _, l := range strings.Split(run.Output, "\n") {
		if v, ok := strings.CutPrefix(l, "SIFT_IMPORT_DIR="); ok {
			dir = v
		}
		if v, ok := strings.CutPrefix(l, "PWD="); ok {
			pwd = v
		}
	}
	if dir == "" || filepath.Base(dir) != filepath.Base(pwd) {
		t.Errorf("the command ran in %q, its folder is %q", pwd, dir)
	}
	if run.State != ImportDone || !strings.HasPrefix(run.Sentence, "The command left no files: no debug logs were uploaded from Sep 25 00:00 until Oct 2 00:00 UTC") {
		t.Errorf("an import that fetched nothing: %+v", run)
	}
}

func TestImportFailuresAreSentences(t *testing.T) {
	from, to := week()
	for _, c := range []struct {
		name, command string
		timeout       time.Duration
		want          string
	}{
		{"a failing command", helper(t, "fail"), 30 * time.Second, "The import command failed (exit status 3): mc: <ERROR> Unable to list folder. Access Denied."},
		{"a missing program", "sift-no-such-program cp minio/logs/ \"$SIFT_IMPORT_DIR\"", 30 * time.Second, "Sift could not find sift-no-such-program, the program SIFT_MINIO_COMMAND runs, where Sift runs. Install it there (README, Import from MinIO) or change the command."},
		{"a missing path", "/no/such/dir/mc cp", 30 * time.Second, "Sift could not find mc, the program SIFT_MINIO_COMMAND runs, where Sift runs."},
		{"a timeout", helper(t, "sleep"), 300 * time.Millisecond, "The import command ran longer than SIFT_MINIO_TIMEOUT (300ms) and was stopped. Import fewer days, or raise the timeout."},
		{"an unclosed quote", "mc cp 'minio/logs", 30 * time.Second, "SIFT_MINIO_COMMAND does not read as a command: a ' quote is not closed."},
	} {
		t.Run(c.name, func(t *testing.T) {
			im := &Importer{Command: c.command, Timeout: c.timeout, TmpDir: t.TempDir(), Receive: (&fakeReceive{}).Receive}
			if _, err := im.Start("Reviewer A", from, to); err != nil {
				t.Fatal(err)
			}
			if run := waitRun(t, im); run.State != ImportFailed || !strings.HasPrefix(run.Sentence, c.want) {
				t.Errorf("state %s, sentence %q; want failed with %q", run.State, run.Sentence, c.want)
			}
		})
	}
	// the temporary folder that cannot be made
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	im := &Importer{Command: "mc", TmpDir: filepath.Join(file, "tmp"), Receive: (&fakeReceive{}).Receive}
	if _, err := im.Start("Reviewer A", from, to); err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, im); run.State != ImportFailed || !strings.HasPrefix(run.Sentence, "Sift could not make a folder for the import") {
		t.Errorf("no folder: %+v", run)
	}
}

func TestImportRunsOneAtATimeAndStopsWithSift(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	im := &Importer{Command: helper(t, "sleep"), Timeout: 30 * time.Second, TmpDir: t.TempDir(), Receive: (&fakeReceive{}).Receive, Base: ctx}
	from, to := week()
	if _, err := im.Start("Reviewer A", from, to); err != nil {
		t.Fatal(err)
	}
	if _, err := im.Start("Reviewer B", from, to); !errors.Is(err, ErrImportRunning) {
		t.Errorf("a second import while one runs = %v, want ErrImportRunning", err)
	}
	cancel()
	if run := waitRun(t, im); run.State != ImportFailed || run.Sentence != "The import stopped because Sift is shutting down." || run.By != "Reviewer A" {
		t.Errorf("after the shutdown: %+v", run)
	}
}

func TestImportReadsUpToItsCap(t *testing.T) {
	f := &fakeReceive{}
	im := &Importer{Command: helper(t, "copy"), Timeout: 30 * time.Second, TmpDir: t.TempDir(), Receive: f.Receive, MaxFiles: 1}
	from, to := week()
	if _, err := im.Start("Reviewer A", from, to); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, im)
	if len(f.read) != 1 || len(run.Receipts) != 2 || run.Receipts[1].Err == nil || run.Receipts[1].Err.Error() != "Not read: one import reads at most 1 files. Import fewer days." {
		t.Errorf("read %v, receipts %+v", f.read, run.Receipts)
	}
}

func TestWords(t *testing.T) {
	vars := map[string]string{"SIFT_IMPORT_DIR": "/data/tmp/import-1", "SPACED": "a b", "EMPTY": ""}
	lookup := func(name string) string { return vars[name] }
	for in, want := range map[string][]string{
		`mc cp --recursive minio/logs/ "$SIFT_IMPORT_DIR/"`: {"mc", "cp", "--recursive", "minio/logs/", "/data/tmp/import-1/"},
		`echo '$SIFT_IMPORT_DIR "kept"'`:                    {"echo", `$SIFT_IMPORT_DIR "kept"`},
		`a ${SIFT_IMPORT_DIR}x $SPACED`:                     {"a", "/data/tmp/import-1x", "a b"},
		`a\ b "c\"d" "e\nf" 'g\h' \$X`:                      {"a b", `c"d`, `e\nf`, `g\h`, "$X"},
		`"" $EMPTY x`:                                       {"", "", "x"},
		`$ $1 ${ ${} ${A-B} cost\`:                          {"$", "$1", "${", "${}", "${A-B}", `cost\`},
		"\tsh  -c\n'mc ls | head'":                          {"sh", "-c", "mc ls | head"},
		`it's"quoted"`:                                      nil,
	} {
		got, err := Words(in, lookup)
		if want == nil {
			if err == nil {
				t.Errorf("Words(%q) = %q, want an error", in, got)
			}
			continue
		}
		if err != nil || strings.Join(got, "|") != strings.Join(want, "|") || len(got) != len(want) {
			t.Errorf("Words(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"   ", `"open`, `'open`} {
		if _, err := Words(in, lookup); err == nil {
			t.Errorf("Words(%q) gave no error", in)
		}
	}
}

func TestMcDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                            "0s",
		-5 * time.Second:             "0s",
		7 * 24 * time.Hour:           "7d",
		7*24*time.Hour - time.Minute: "6d23h59m",
		90 * time.Second:             "1m30s",
		1400 * time.Millisecond:      "1s",
		30*24*time.Hour + 2*time.Hour + 5*time.Second: "30d2h5s",
	} {
		if got := mcDuration(d); got != want {
			t.Errorf("mcDuration(%s) = %q, want %q", d, got, want)
		}
	}
}

func TestImportVars(t *testing.T) {
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	v := ImportVars("/d", now.Add(-24*time.Hour), now, now)
	if v["SIFT_NEWER_THAN"] != "1d" || v["SIFT_OLDER_THAN"] != "0s" || v["SIFT_FROM_DATE"] != "2026-10-01" || v["SIFT_TO_DATE"] != "2026-10-02" || v["SIFT_IMPORT_DIR"] != "/d" {
		t.Errorf("the last day: %v", v)
	}
}

func TestLastWords(t *testing.T) {
	if got := lastWords(""); got != "." {
		t.Errorf("no output: %q", got)
	}
	if got := lastWords(strings.Repeat("x", 300)); len([]rune(got)) != 2+200+1 {
		t.Errorf("a long last line is not cut: %d runes", len([]rune(got)))
	}
}
