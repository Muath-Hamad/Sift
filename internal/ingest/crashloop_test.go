package ingest

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/store"
)

// TestCrashLoopingSubmissionEndsFailed is task 8.11: a submission found
// mid-parse at startup after MaxParseAttempts claims — the process died
// under it every time — is failed with a sentence instead of requeued, the
// pipeline starts and keeps working, and Retry gives it one more go.
func TestCrashLoopingSubmissionEndsFailed(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	dir, _ := files.New(root)
	db, err := store.Open(dir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	id := files.NewULID()
	sdir, _ := dir.SubmissionDir(id)
	if err := os.MkdirAll(sdir, 0o750); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(mockTxt)
	if err := os.WriteFile(filepath.Join(sdir, "log.txt"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertSubmission(ctx, store.NewSubmission{ID: id, UploadedAt: 1, OriginalName: "x.txt", ContainerType: "text", SHA256: "s", SizeBytes: int64(len(raw)), Platform: "android"}); err != nil {
		t.Fatal(err)
	}
	// two starts, two deaths mid-parse
	for i := 0; i < MaxParseAttempts; i++ {
		if _, err := db.RequeueInterrupted(ctx); err != nil {
			t.Fatal(err)
		}
		if ok, err := db.Claim(ctx, id); err != nil || !ok {
			t.Fatalf("claim %d = %v %v", i, ok, err)
		}
	}

	h := &harness{db: db, dir: dir, done: map[string]string{}}
	h.p = New(db, dir, bothPlatforms(t), 1, 64<<20, DefaultLimits)
	h.p.onDone = func(id, status string) {
		h.mu.Lock()
		h.done[id] = status
		h.mu.Unlock()
	}
	runCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(func() {
		cancel()
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		h.p.Stop(sctx)
	})
	if err := h.p.Start(runCtx); err != nil {
		t.Fatal(err)
	}
	sub, err := db.GetSubmission(ctx, id)
	if err != nil || sub.ParseStatus != "failed" || sub.ParseError != msgCrashLoop {
		t.Fatalf("after start: %q %q (%v)", sub.ParseStatus, sub.ParseError, err)
	}

	// the service is up: a new upload parses
	rc := receiveFile(t, h, iosMockZip)
	if rc.Err != nil {
		t.Fatal(rc.Err)
	}
	if st := h.waitDone(t, rc.ID); st != "ready" {
		t.Errorf("a new upload after the give-up ended %s", st)
	}
	// and a retry is a fresh start
	if err := h.p.Retry(ctx, id); err != nil {
		t.Fatal(err)
	}
	if st := h.waitDone(t, id); st != "ready" {
		t.Errorf("retry ended %s", st)
	}
}
