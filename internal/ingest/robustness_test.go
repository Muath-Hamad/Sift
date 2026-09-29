package ingest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/android"
	"github.com/Muath-Hamad/sift/internal/store"
)

// ---- 7.2: the three failures a self-hosted install actually meets ----

// TestStartupRebuildsACorruptIndex is §17's "corrupt or missing log.idx for
// a ready submission → rebuilt". A process killed while the sidecar was
// being written leaves a truncated file; the next Start finds it with a
// header check and reparses log.txt into a fresh one.
func TestStartupRebuildsACorruptIndex(t *testing.T) {
	h := newHarness(t, 1)
	rc := receiveFile(t, h, mockZip)
	if st := h.waitDone(t, rc.ID); st != "ready" {
		t.Fatalf("status = %s", st)
	}
	dir, err := h.dir.SubmissionDir(rc.ID)
	if err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(dir, "log.idx")
	good, err := os.ReadFile(idx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(idx, good[:len(good)/3], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := files.CheckIndex(idx); !errors.Is(err, files.ErrBadIndex) {
		t.Fatalf("a truncated index passed the check: %v", err)
	}

	// a fresh process over the same data directory
	p2 := New(h.db, h.dir, registry(t), 1, 64<<20, DefaultLimits)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := p2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		p2.Stop(sctx)
	})

	deadline := time.Now().Add(20 * time.Second)
	for {
		if err := files.CheckIndex(idx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("startup never rebuilt the corrupt index")
		}
		time.Sleep(10 * time.Millisecond)
	}
	rebuiltBytes, err := os.ReadFile(idx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rebuiltBytes, good) {
		t.Errorf("the rebuilt index is %d bytes; the original was %d", len(rebuiltBytes), len(good))
	}
	// the viewer can use it again
	if ix, err := files.OpenIndex(idx); err != nil || ix.Header.Entries != 540 {
		t.Errorf("rebuilt index: %v %+v", err, ix)
	}

	// a missing sidecar is the same condition, and a healthy one is a no-op
	if err := os.Remove(idx); err != nil {
		t.Fatal(err)
	}
	checked, rebuilt, err := p2.VerifyIndexes(context.Background())
	if err != nil || checked != 1 || rebuilt != 1 {
		t.Errorf("VerifyIndexes with a missing index = %d checked, %d rebuilt, %v", checked, rebuilt, err)
	}
	checked, rebuilt, err = p2.VerifyIndexes(context.Background())
	if err != nil || checked != 1 || rebuilt != 0 {
		t.Errorf("VerifyIndexes with a healthy index = %d checked, %d rebuilt, %v", checked, rebuilt, err)
	}
}

// outOfSpace hands out n bytes and then fails the way a full disk does:
// the io.Copy inside WriteAtomic stops with bytes already in the staging
// file, which is exactly the moment nothing partial may survive.
type outOfSpace struct {
	data []byte
	n    int
}

func (o *outOfSpace) Read(p []byte) (int, error) {
	if o.n <= 0 {
		return 0, errors.New("write /data/tmp: no space left on device")
	}
	if len(p) > o.n {
		p = p[:o.n]
	}
	n := copy(p, o.data)
	o.data, o.n = o.data[n:], o.n-n
	if len(o.data) == 0 {
		o.n = 0
	}
	return n, nil
}

// TestDiskFullDuringReceiveLeavesNothing fails a write half way through
// Receive, at each of the two places bytes reach the disk, and checks the
// admin gets a sentence and the install is exactly as it was.
func TestDiskFullDuringReceiveLeavesNothing(t *testing.T) {
	h := newHarness(t, 1)
	ctx := context.Background()
	raw := mockBytes(t)

	// 1. the upload itself: the staging copy dies part-written
	rc := h.p.Receive(ctx, "report.txt", &outOfSpace{data: raw, n: 4096})
	if rc.Err == nil || rc.ID != "" || rc.Duplicate {
		t.Fatalf("receipt = %+v", rc)
	}
	if !strings.HasPrefix(rc.Err.Error(), "Could not store the upload") {
		t.Errorf("the admin is told %q; expected a sentence about storing the upload", rc.Err)
	}
	assertNothingLeft(t, h, "an upload that ran out of space")

	// 2. the decompressed log: a gzip cut short fails mid-copy, after the
	// upload was staged whole
	gz, err := os.ReadFile(mockGz)
	if err != nil {
		t.Fatal(err)
	}
	rc = h.p.Receive(ctx, "report.gz", bytes.NewReader(gz[:len(gz)-256]))
	if rc.Err == nil || rc.ID != "" {
		t.Fatalf("truncated gzip receipt = %+v", rc)
	}
	if strings.Contains(rc.Err.Error(), "\n") || !strings.HasSuffix(rc.Err.Error(), ".") && !strings.Contains(rc.Err.Error(), ":") {
		t.Errorf("the admin is told %q; expected one sentence", rc.Err)
	}
	assertNothingLeft(t, h, "a log that could not be extracted")
}

// assertNothingLeft checks the two directories and the database are as
// empty as they were before the failed Receive.
func assertNothingLeft(t *testing.T, h *harness, after string) {
	t.Helper()
	if entries, err := os.ReadDir(h.dir.TmpDir()); err != nil || len(entries) != 0 {
		t.Errorf("staging is not empty after %s: %v (%v)", after, entries, err)
	}
	if entries, err := os.ReadDir(h.dir.FilesDir()); err != nil || len(entries) != 0 {
		t.Errorf("files/ is not empty after %s: %v (%v)", after, entries, err)
	}
	c, err := h.db.Counts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.Submissions != 0 {
		t.Errorf("the database has %d submissions after %s, want none", c.Submissions, after)
	}
}

// parkedParser stops inside its first parse and never comes back, which is
// what a parse looks like when the process is killed under it: no status
// is ever written, and the row stays 'parsing'. Later parses run straight
// through the real parser.
type parkedParser struct {
	inner   parse.Parser
	once    sync.Once
	started chan struct{}
	park    chan struct{}
}

func (p *parkedParser) Parse(r io.Reader, sink parse.EntrySink) (*parse.Report, error) {
	p.once.Do(func() {
		close(p.started)
		<-p.park // released only when the test binary exits
	})
	return p.inner.Parse(r, sink)
}

// parkedAfterParser parses in full and then stops, so the test can cancel
// the worker's context between the parse and the store step — the moment
// a SIGTERM lands when a parse is nearly done (task 9.1). Releasing park
// lets the pipeline carry on with the cancelled context.
type parkedAfterParser struct {
	inner   parse.Parser
	once    sync.Once
	started chan struct{}
	park    chan struct{}
}

func (p *parkedAfterParser) Parse(r io.Reader, sink parse.EntrySink) (*parse.Report, error) {
	rep, err := p.inner.Parse(r, sink)
	p.once.Do(func() {
		close(p.started)
		<-p.park
	})
	return rep, err
}

// TestSigtermAfterTheParseLeavesTheJobQueuedNotFailed (task 9.1): a
// shutdown that cancels the worker after the parse and before the report
// is stored must not mark the submission failed — the store step fails on
// the cancelled context, but the row stays 'parsing' for the next start
// to requeue, and it reaches ready by itself.
func TestSigtermAfterTheParseLeavesTheJobQueuedNotFailed(t *testing.T) {
	root, err := os.MkdirTemp("", "sift-sigterm-after-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir, err := files.New(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	parked := &parkedAfterParser{inner: android.NewParser(android.Options{}), started: make(chan struct{}), park: make(chan struct{})}
	slow := parse.NewRegistry()
	if err := slow.Register(parse.Registration{Platform: parse.Android, Sniff: android.Sniff, New: func() parse.Parser { return parked }}); err != nil {
		t.Fatal(err)
	}
	p := New(db, dir, slow, 1, 64<<20, DefaultLimits)
	done := make(chan string, 4)
	p.onDone = func(id, status string) {
		select {
		case done <- id + ":" + status:
		default:
		}
	}
	runCtx, kill := context.WithCancel(ctx)
	if err := p.Start(runCtx); err != nil {
		t.Fatal(err)
	}
	rc := receiveFile(t, &harness{p: p, db: db, dir: dir}, mockZip)
	if rc.Err != nil || rc.ID == "" {
		t.Fatalf("receipt = %+v", rc)
	}
	select {
	case <-parked.started:
	case <-time.After(20 * time.Second):
		t.Fatal("the parse never finished")
	}

	// SIGTERM lands now: the context is cancelled while the worker holds a
	// finished parse; the drain times out because the worker is parked
	kill()
	sctx, c := context.WithTimeout(ctx, 300*time.Millisecond)
	p.Stop(sctx)
	c()
	close(parked.park) // the worker goes on to the store step with the cancelled context
	select {
	case got := <-done:
		if got != rc.ID+":interrupted" {
			t.Fatalf("the interrupted job finished as %s, want interrupted", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the worker never reported the interrupted parse")
	}
	st, reason, err := db.SubmissionStatus(ctx, rc.ID)
	if err != nil || st != "parsing" || reason != "" {
		t.Fatalf("status after the interrupted store step = %q %q (%v), want parsing with no sentence", st, reason, err)
	}

	// the next start requeues it and takes it to ready by itself
	done2 := make(chan string, 4)
	p2 := New(db, dir, registry(t), 1, 64<<20, DefaultLimits)
	p2.onDone = func(id, status string) {
		select {
		case done2 <- id + ":" + status:
		default:
		}
	}
	ctx2, cancel2 := context.WithCancel(ctx)
	defer cancel2()
	if err := p2.Start(ctx2); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		p2.Stop(sctx)
	})
	select {
	case got := <-done2:
		if got != rc.ID+":ready" {
			t.Errorf("the resumed job finished as %s", got)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the resumed job never ran")
	}
	sub, err := db.GetSubmission(ctx, rc.ID)
	if err != nil || sub.ParseStatus != "ready" || sub.EntryCount != 540 {
		t.Errorf("after resuming: %+v (%v)", sub, err)
	}
}

// TestSigtermDuringParseLeavesTheJobQueuedAndItResumes: a process killed
// mid-parse leaves the row 'parsing' with nobody to finish it. The next
// start requeues it and a worker takes it to ready.
func TestSigtermDuringParseLeavesTheJobQueuedAndItResumes(t *testing.T) {
	// Not t.TempDir: the parked parse still holds log.txt open when the
	// test ends, and Windows will not remove a directory with an open file
	// in it. Cleanup here is best effort.
	root, err := os.MkdirTemp("", "sift-sigterm-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })

	dir, err := files.New(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	parked := &parkedParser{inner: android.NewParser(android.Options{}), started: make(chan struct{}), park: make(chan struct{})}
	slow := parse.NewRegistry()
	if err := slow.Register(parse.Registration{
		Platform: parse.Android,
		Sniff:    android.Sniff,
		New:      func() parse.Parser { return parked },
	}); err != nil {
		t.Fatal(err)
	}

	p := New(db, dir, slow, 1, 64<<20, DefaultLimits)
	runCtx, kill := context.WithCancel(ctx)
	if err := p.Start(runCtx); err != nil {
		t.Fatal(err)
	}
	rc := receiveFile(t, &harness{p: p, db: db, dir: dir}, mockZip)
	if rc.Err != nil || rc.ID == "" {
		t.Fatalf("receipt = %+v", rc)
	}

	select {
	case <-parked.started:
	case <-time.After(20 * time.Second):
		t.Fatal("the parse never started")
	}
	if st, _, err := db.SubmissionStatus(ctx, rc.ID); err != nil || st != "parsing" {
		t.Fatalf("status while parsing = %q (%v)", st, err)
	}

	// SIGTERM: the context is cancelled and the drain times out, because
	// the parse cannot be interrupted. main logs that and exits.
	kill()
	sctx, c := context.WithTimeout(ctx, 300*time.Millisecond)
	p.Stop(sctx)
	c()

	if st, _, err := db.SubmissionStatus(ctx, rc.ID); err != nil || st != "parsing" {
		t.Fatalf("status after the kill = %q (%v), want parsing", st, err)
	}

	// Restart. This is the first thing Start does; calling it here makes
	// the intermediate state visible instead of racing the worker for it.
	n, err := db.RequeueInterrupted(ctx)
	if err != nil || n != 1 {
		t.Fatalf("RequeueInterrupted = %d, %v; want 1 row requeued", n, err)
	}
	if st, _, err := db.SubmissionStatus(ctx, rc.ID); err != nil || st != "queued" {
		t.Fatalf("status after the requeue = %q (%v), want queued", st, err)
	}

	done := make(chan string, 4)
	p2 := New(db, dir, registry(t), 1, 64<<20, DefaultLimits)
	p2.onDone = func(id, status string) {
		select {
		case done <- id + ":" + status:
		default:
		}
	}
	ctx2, cancel2 := context.WithCancel(ctx)
	defer cancel2()
	if err := p2.Start(ctx2); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		p2.Stop(sctx)
	})
	select {
	case got := <-done:
		if got != rc.ID+":ready" {
			t.Errorf("the resumed job finished as %s", got)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the resumed job never ran")
	}
	sub, err := db.GetSubmission(ctx, rc.ID)
	if err != nil || sub.ParseStatus != "ready" || sub.EntryCount != 540 {
		t.Errorf("after resuming: %+v (%v)", sub, err)
	}
}
