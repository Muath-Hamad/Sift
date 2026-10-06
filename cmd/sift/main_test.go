package main

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/store"
)

// TestRunBootsTheWholeService is the smoke test of the binary's wiring
// (task 7.6): run starts on a temporary data directory, migrates, seeds
// the built-ins, registers both parsers, serves the pages, takes an
// Android and an iOS report to ready, and stops cleanly when told to.
func TestRunBootsTheWholeService(t *testing.T) {
	cfg := config.Defaults
	cfg.DataDir = filepath.Join(t.TempDir(), "data")
	cfg.Bind, cfg.Port = "127.0.0.1", 0
	cfg.AdminPassword = "smoke-test"
	cfg.ParseWorkers = 1

	ctx, cancel := context.WithCancel(context.Background())
	addrCh := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, func(addr string) { addrCh <- addr }) }()
	var base string
	select {
	case addr := <-addrCh:
		base = "http://" + addr
	case err := <-done:
		t.Fatalf("run returned before listening: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("run did not start listening")
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) (int, string) {
		t.Helper()
		res, err := client.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}

	if code, body := get("/healthz"); code != 200 || !strings.Contains(body, "ok") {
		t.Fatalf("healthz = %d %q", code, body)
	}
	if code, _ := get("/"); code != 303 {
		t.Errorf("the home page without a session = %d, want the login redirect", code)
	}
	res, err := client.PostForm(base+"/login", url.Values{"password": {"smoke-test"}})
	if err != nil || res.StatusCode != 303 {
		t.Fatalf("login = %v %d", err, res.StatusCode)
	}
	res.Body.Close()

	// the built-ins were seeded and the settings page renders the config
	if code, body := get("/rules"); code != 200 || !strings.Contains(body, "Uncaught exception") || !strings.Contains(body, "Java crash") {
		t.Errorf("rules page = %d; both platforms' built-ins should be seeded", code)
	}
	if code, body := get("/settings"); code != 200 || !strings.Contains(body, "SIFT_IOS_APP_PREFIX") || !strings.Contains(body, "SIFT_VIEWER_ACCESS") {
		t.Errorf("settings page = %d; the configuration table is incomplete", code)
	}

	// both parsers are registered: each mock becomes a ready submission
	for _, fixture := range []struct{ path, device string }{
		{"../../testdata/android/mock-submission.zip", "SM-G988B"},
		{"../../testdata/ios/mock-submission.zip", "iPhone18,1"},
	} {
		raw, err := os.ReadFile(fixture.path)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("files[]", filepath.Base(fixture.path))
		fw.Write(raw)
		mw.Close()
		req, _ := http.NewRequest("POST", base+"/submissions", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("HX-Request", "true")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		frag, _ := io.ReadAll(res.Body)
		res.Body.Close()
		i := strings.Index(string(frag), "/submissions/")
		if res.StatusCode != 200 || i < 0 {
			t.Fatalf("upload %s = %d %s", fixture.path, res.StatusCode, frag)
		}
		id := string(frag)[i+len("/submissions/") : i+len("/submissions/")+26]
		deadline := time.Now().Add(30 * time.Second)
		for {
			code, page := get("/submissions/" + id)
			if code == 200 && strings.Contains(page, "badge-status-ready") {
				if !strings.Contains(page, fixture.device) {
					t.Errorf("%s: the page does not name %s", fixture.path, fixture.device)
				}
				break
			}
			if strings.Contains(page, "badge-status-failed") || time.Now().After(deadline) {
				t.Fatalf("%s never became ready (%d)", fixture.path, code)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if code, body := get("/"); code != 200 || !strings.Contains(body, "SM-G988B") || !strings.Contains(body, "iPhone18,1") {
		t.Errorf("the list does not show both reports (%d)", code)
	}

	// a clean stop: run returns nil once the context ends
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run returned %v on a clean stop", err)
		}
	case <-time.After(35 * time.Second):
		t.Fatal("run did not stop")
	}
}

// TestRunRefusesAnAddressItCannotBind: the failure is one sentence, not a
// panic, and nothing is left listening.
func TestRunRefusesAnAddressItCannotBind(t *testing.T) {
	cfg := config.Defaults
	cfg.DataDir = filepath.Join(t.TempDir(), "data")
	cfg.Bind, cfg.Port = "192.0.2.1", 18099 // TEST-NET-1: never assigned to this machine
	cfg.AdminPassword = "smoke-test"
	err := run(context.Background(), cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "cannot listen on 192.0.2.1:18099") {
		t.Errorf("run = %v, want the listen sentence", err)
	}
}

// TestRunRefusesADataDirectoryItCannotWrite pins 8.6 (SIF-82): a database
// restored read-only (another owner in the container) stops startup with
// the sentence naming the file and the fix, before SQLite ever sees it.
func TestRunRefusesADataDirectoryItCannotWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "app.db")
	if err := os.WriteFile(db, nil, 0o444); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(db, 0o600) }()
	if f, err := os.OpenFile(db, os.O_WRONLY, 0); err == nil {
		_ = f.Close()
		t.Skip("this user can write a read-only file (root?), so the case cannot be expressed here")
	}
	cfg := config.Defaults
	cfg.DataDir = dir
	cfg.Bind, cfg.Port = "127.0.0.1", 0
	cfg.AdminPassword = "smoke-test"
	err := run(context.Background(), cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "the data directory is not writable: the file "+db) {
		t.Errorf("run = %v, want the not-writable sentence naming %s", err, db)
	}
}

// TestHealthzAnswersWhileTheReclaimIsPending (task 9.9): the startup
// reclaim used to run before the listener, so a long VACUUM looked like a
// start that failed. It now runs with the listener up: the boot test
// holds it open and the service answers /healthz and a page meanwhile;
// a stop lets go of it before the database is closed.
func TestHealthzAnswersWhileTheReclaimIsPending(t *testing.T) {
	gate := make(chan struct{})
	entered := make(chan struct{})
	released := make(chan struct{}, 1)
	prev := reclaimSpace
	reclaimSpace = func(ctx context.Context, db *store.DB) {
		close(entered)
		select {
		case <-gate:
		case <-ctx.Done():
		}
		released <- struct{}{}
	}
	t.Cleanup(func() { reclaimSpace = prev })

	cfg := config.Defaults
	cfg.DataDir = filepath.Join(t.TempDir(), "data")
	cfg.Bind, cfg.Port = "127.0.0.1", 0
	cfg.AdminPassword = "smoke-test"
	cfg.ParseWorkers = 1
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addrCh := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, func(addr string) { addrCh <- addr }) }()
	var base string
	select {
	case addr := <-addrCh:
		base = "http://" + addr
	case err := <-done:
		t.Fatalf("run returned before listening: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("run did not start listening")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the reclaim was not started")
	}

	client := &http.Client{Timeout: 2 * time.Second}
	res, err := client.Get(base + "/healthz")
	if err != nil {
		t.Fatalf("/healthz during the reclaim: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(body) != "ok" {
		t.Fatalf("/healthz during the reclaim = %d %q", res.StatusCode, body)
	}
	if res, err = client.Get(base + "/login"); err != nil || res.StatusCode != 200 {
		t.Fatalf("the login page during the reclaim = %v %v", err, res)
	}
	res.Body.Close()

	// a stop does not wait for the gate: the reclaim is told to let go
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run returned %v on a clean stop", err)
		}
	case <-time.After(35 * time.Second):
		t.Fatal("run did not stop while the reclaim was pending")
	}
	select {
	case <-released:
	default:
		t.Error("run returned before the reclaim let go of the database")
	}
}

// TestReclaimNowShrinksTheDatabase (task 9.9): `sift -reclaim` runs the
// VACUUM on request for a database startup left to the operator.
func TestReclaimNowShrinksTheDatabase(t *testing.T) {
	ctx := context.Background()
	cfg := config.Defaults
	cfg.DataDir = filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("x", 4000)
	for i := 0; i < 600; i++ {
		id := "01" + strings.Repeat("0", 4) + string(rune('A'+i%26)) + string(rune('A'+i/26))
		if err := db.InsertSubmission(ctx, store.NewSubmission{ID: id, UploadedAt: int64(i), OriginalName: "a", ContainerType: "text", SHA256: id, UserMessage: body, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Writer().ExecContext(ctx, `DELETE FROM submissions`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	st, err := os.Stat(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	before := st.Size()

	if err := reclaimNow(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	st, _ = os.Stat(filepath.Join(cfg.DataDir, "app.db"))
	if st.Size()*2 > before {
		t.Errorf("the file is %d bytes after -reclaim, %d before", st.Size(), before)
	}
	// a data directory Sift cannot write is refused in one sentence
	ro := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(filepath.Join(ro, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(ro, 0o755) })
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows ignores a directory's read-only bit, so this directory stays writable (12.1)")
	}
	if err := reclaimNow(ctx, config.Config{DataDir: ro}); err == nil || strings.Contains(err.Error(), "readonly") {
		t.Errorf("-reclaim on a read-only data directory = %v, want one sentence naming the fix", err)
	}
}

// TestRunRefusesAnImportCommandThatDoesNotParse is 11.14: an unclosed
// quote in SIFT_MINIO_COMMAND stops startup with a sentence, not the
// first import.
func TestRunRefusesAnImportCommandThatDoesNotParse(t *testing.T) {
	cfg := config.Defaults
	cfg.DataDir = filepath.Join(t.TempDir(), "data")
	cfg.AdminPassword = "smoke-test"
	cfg.MinioCommand = `mc cp 'minio/logs "$SIFT_IMPORT_DIR"`
	err := run(context.Background(), cfg, nil)
	if err == nil || err.Error() != "SIFT_MINIO_COMMAND does not read as a command: a ' quote is not closed. Write it on one line, and close every quote" {
		t.Errorf("run = %v, want the command's sentence", err)
	}
}
