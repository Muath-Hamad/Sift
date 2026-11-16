package ingest

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/ios"
	"github.com/Muath-Hamad/sift/internal/store"
)

type harness struct {
	p      *Pipeline
	db     *store.DB
	dir    *files.Dir
	mu     sync.Mutex
	done   map[string]string // id → status
	cancel context.CancelFunc
}

func newHarness(t *testing.T, workers int) *harness {
	t.Helper()
	root := filepath.Join(t.TempDir(), "data")
	dir, err := files.New(root)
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
	h := &harness{db: db, dir: dir, done: map[string]string{}}
	h.p = New(db, dir, bothPlatforms(t), workers, 64<<20, DefaultLimits)
	h.p.onDone = func(id, status string) {
		// waitDone waits for a parse; a retrace that ends right after it
		// (task 13.1) must not replace "ready" before the test reads it.
		// waitRetraced reads the retrace's own state from the database.
		if status == "retraced" {
			return
		}
		h.mu.Lock()
		h.done[id] = status
		h.mu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	if err := h.p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		h.p.Stop(sctx)
		db.Close()
	})
	return h
}

// waitDone blocks until the pipeline reports id finished. Statuses are
// kept in a map so waiting for one id never loses another's result.
func (h *harness) waitDone(t *testing.T, id string) string {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		st, ok := h.done[id]
		if ok {
			delete(h.done, id) // a retry reports again
		}
		h.mu.Unlock()
		if ok {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("submission %s never finished", id)
	return ""
}

func receiveFile(t *testing.T, h *harness, path string) Receipt {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return h.p.Receive(context.Background(), filepath.Base(path), f)
}

func TestReceiveParsesTheMockToReady(t *testing.T) {
	h := newHarness(t, 2)
	rc := receiveFile(t, h, mockZip)
	if rc.Err != nil || rc.ID == "" || rc.Duplicate {
		t.Fatalf("receipt = %+v", rc)
	}
	if st := h.waitDone(t, rc.ID); st != "ready" {
		sub, _ := h.db.GetSubmission(context.Background(), rc.ID)
		t.Fatalf("status = %s (%s)", st, sub.ParseError)
	}
	ctx := context.Background()
	sub, err := h.db.GetSubmission(ctx, rc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sub.ParseStatus != "ready" || sub.Platform != "android" || sub.ContainerType != "zip" || sub.OriginalName != "mock-submission.zip" {
		t.Errorf("submission = %+v", sub)
	}
	if sub.Manufacturer != "samsung" || sub.Model != "SM-G988B" || sub.OSVersion != "13" || sub.AppVersion != "5.24.7.40" || sub.AppVersionCode != 9309 || sub.Locale != "en_US" || sub.DaysInstalled != 265 {
		t.Errorf("SYSINFO columns wrong: %+v", sub)
	}
	if sub.LineCount != 1068 || sub.EntryCount != 540 || sub.UTCOffsetMin != 180 || sub.ContentStart != 1729677748702 || sub.ContentEnd != 1729677776909 {
		t.Errorf("counts/span wrong: lines %d entries %d offset %d span %d–%d", sub.LineCount, sub.EntryCount, sub.UTCOffsetMin, sub.ContentStart, sub.ContentEnd)
	}
	if sub.UserMessage != "Something's not working — Messages arrive late unless I open the app" || sub.SizeBytes != 102909 || sub.SHA256 == "" {
		t.Errorf("message/size/sha: %q %d %q", sub.UserMessage, sub.SizeBytes, sub.SHA256)
	}
	if sub.FeedbackReason != "Something's not working" {
		t.Errorf("feedback reason = %q (task 10.2)", sub.FeedbackReason)
	}
	if len(sub.Flags) != 0 {
		t.Errorf("flags = %v", sub.Flags)
	}

	dir, _ := h.dir.SubmissionDir(rc.ID)
	for _, f := range []string{"log.txt", "log.idx", "original.zip", "message.txt"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s missing: %v", f, err)
		}
	}
	raw, _ := os.ReadFile(mockTxt)
	got, _ := os.ReadFile(filepath.Join(dir, "log.txt"))
	if !bytes.Equal(raw, got) {
		t.Error("log.txt is not byte-for-byte the uploaded log")
	}
	ix, err := files.OpenIndex(filepath.Join(dir, "log.idx"))
	if err != nil || ix.Header.Entries != 540 {
		t.Errorf("index: %v %+v", err, ix)
	}
	secs, _ := h.db.SectionsFor(ctx, rc.ID)
	kv, _ := h.db.KVFor(ctx, rc.ID)
	jobs, _ := h.db.JobsFor(ctx, rc.ID)
	th, _ := h.db.ThreadsFor(ctx, rc.ID)
	ms, _ := h.db.MetricsFor(ctx, rc.ID)
	if len(secs) != 13 || len(kv) < 200 || len(jobs) != 0 || len(th) != 94 || len(ms) != 13 {
		t.Errorf("rows: sections %d kv %d jobs %d threads %d metrics %d", len(secs), len(kv), len(jobs), len(th), len(ms))
	}
	entries, _ := os.ReadDir(h.dir.TmpDir())
	if len(entries) != 0 {
		t.Errorf("tmp not clean after receive: %d files", len(entries))
	}
}

func TestDuplicateIsRejectedAndDiscarded(t *testing.T) {
	h := newHarness(t, 1)
	first := receiveFile(t, h, mockZip)
	h.waitDone(t, first.ID)
	second := receiveFile(t, h, mockGz) // same log text, different container
	if !second.Duplicate || second.DuplicateOf != first.ID || second.ID != "" || second.Err != nil {
		t.Errorf("second receipt = %+v", second)
	}
	files, _ := os.ReadDir(h.dir.FilesDir())
	if len(files) != 1 {
		t.Errorf("files/ has %d submissions, want 1", len(files))
	}
	entries, _ := os.ReadDir(h.dir.TmpDir())
	if len(entries) != 0 {
		t.Errorf("tmp not clean after a duplicate: %d files", len(entries))
	}
}

func TestRejectionsLeaveNothing(t *testing.T) {
	h := newHarness(t, 1)
	rc := h.p.Receive(context.Background(), "notes.txt", strings.NewReader("hello\nnot a log\n"))
	if rc.Err == nil || rc.ID != "" || !strings.Contains(rc.Err.Error(), "This text file is not an Android or iOS debug log.") {
		t.Errorf("receipt = %+v", rc)
	}
	h.p.MaxUpload = 100
	f, _ := os.Open(mockTxt)
	rc = h.p.Receive(context.Background(), "big.txt", f)
	f.Close()
	if rc.Err == nil || !strings.Contains(rc.Err.Error(), "larger than the 0 MB upload limit") {
		t.Errorf("oversize receipt = %+v", rc)
	}
	entries, _ := os.ReadDir(h.dir.TmpDir())
	if len(entries) != 0 {
		t.Errorf("tmp not clean after rejections: %d files", len(entries))
	}
	subs, _ := os.ReadDir(h.dir.FilesDir())
	if len(subs) != 0 {
		t.Errorf("files/ not empty after rejections: %d", len(subs))
	}
}

func TestCorruptLogEndsFailedWithSentenceAndKeepsRaw(t *testing.T) {
	h := newHarness(t, 1)
	// passes Sniff (a banner) but has no LOGGER section
	rc := h.p.Receive(context.Background(), "broken.txt", strings.NewReader("===== SYSINFO =====\nTime : 1\n"))
	if rc.Err != nil || rc.ID == "" {
		t.Fatalf("receipt = %+v", rc)
	}
	if st := h.waitDone(t, rc.ID); st != "failed" {
		t.Fatalf("status = %s", st)
	}
	sub, _ := h.db.GetSubmission(context.Background(), rc.ID)
	if sub.ParseStatus != "failed" || sub.ParseError != "The log has no LOGGER section." {
		t.Errorf("failed submission = %q %q", sub.ParseStatus, sub.ParseError)
	}
	dir, _ := h.dir.SubmissionDir(rc.ID)
	if _, err := os.Stat(filepath.Join(dir, "log.txt")); err != nil {
		t.Error("raw log removed after failure")
	}
	if _, err := os.Stat(filepath.Join(dir, "log.idx")); !os.IsNotExist(err) {
		t.Error("a partial index was left behind")
	}

	// retry requeues and fails again the same way
	if err := h.p.Retry(context.Background(), rc.ID); err != nil {
		t.Fatal(err)
	}
	if st := h.waitDone(t, rc.ID); st != "failed" {
		t.Errorf("retry status = %s", st)
	}
}

func TestInterruptedParseIsRequeuedOnStart(t *testing.T) {
	// simulate a process killed mid-parse: a row left as 'parsing' with its
	// files on disk, then a fresh pipeline starts
	root := filepath.Join(t.TempDir(), "data")
	dir, _ := files.New(root)
	db, err := store.Open(dir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	id := files.NewULID()
	sdir, _ := dir.SubmissionDir(id)
	os.MkdirAll(sdir, 0o750)
	raw, _ := os.ReadFile(mockTxt)
	os.WriteFile(filepath.Join(sdir, "log.txt"), raw, 0o600)
	if err := db.InsertSubmission(context.Background(), store.NewSubmission{ID: id, UploadedAt: 1, OriginalName: "x.txt", ContainerType: "text", SHA256: "s", SizeBytes: int64(len(raw)), Platform: "android"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().Exec(`UPDATE submissions SET parse_status='parsing' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}

	done := make(chan string, 4)
	p := New(db, dir, registry(t), 1, 64<<20, DefaultLimits)
	p.onDone = func(id, status string) {
		select {
		case done <- id + ":" + status:
		default:
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-done:
		if s != id+":ready" {
			t.Errorf("requeued job finished as %s", s)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("requeued job never ran")
	}
	sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
	defer c()
	p.Stop(sctx)
	db.Close()
}

func TestManyUploadsWithTwoWorkers(t *testing.T) {
	h := newHarness(t, 2)
	raw, _ := os.ReadFile(mockTxt)
	const timeLine = "Time          : 1729677928403"
	if !bytes.Contains(raw, []byte(timeLine)) {
		t.Fatal("the oracle's Time line moved; every upload below would be a duplicate")
	}
	const n = 6
	var ids []string
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// make each log unique by touching the Time line's last digit (same length)
			body := bytes.Replace(raw, []byte(timeLine), []byte(timeLine[:len(timeLine)-1]+string(rune('0'+i))), 1)
			rc := h.p.Receive(context.Background(), "log.txt", bytes.NewReader(body))
			if rc.Err != nil || rc.ID == "" {
				t.Errorf("receive %d: %+v", i, rc)
				return
			}
			mu.Lock()
			ids = append(ids, rc.ID)
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	for _, id := range ids {
		if st := h.waitDone(t, id); st != "ready" {
			t.Errorf("%s: %s", id, st)
		}
	}
	queued, _ := h.db.QueuedIDs(context.Background())
	if len(queued) != 0 {
		t.Errorf("queue not drained: %v", queued)
	}
}

// TestLargeLogMemory generates a ~15 MB log by repeating the mock's LOGGER
// body and checks the parse stays inside the §17 budget. Skipped with -short.
func TestLargeLogMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("large-file check")
	}
	raw, _ := os.ReadFile(mockTxt)
	i := bytes.Index(raw, []byte("========= LOGGER =========="))
	prefix := raw[:i]
	loggerLines := bytes.Split(bytes.TrimRight(raw[i:], "\n"), []byte("\n"))
	banner, body := loggerLines[0], loggerLines[1:]
	var big bytes.Buffer
	big.Write(prefix)
	big.Write(banner)
	big.WriteByte('\n')
	for big.Len() < 15<<20 {
		for _, l := range body {
			big.Write(l)
			big.WriteByte('\n')
		}
	}
	p := filepath.Join(t.TempDir(), "big.txt")
	if err := os.WriteFile(p, big.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	big.Reset()

	h := newHarness(t, 1)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	rc := receiveFile(t, h, p)
	if rc.Err != nil {
		t.Fatal(rc.Err)
	}
	if st := h.waitDone(t, rc.ID); st != "ready" {
		t.Fatal(st)
	}
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	sub, _ := h.db.GetSubmission(context.Background(), rc.ID)
	t.Logf("15 MB log: %d lines, %d entries, %s; heap in use after %.1f MB, total allocated during %.1f MB",
		sub.LineCount, sub.EntryCount, took.Round(time.Millisecond), float64(after.HeapInuse)/1048576, float64(after.TotalAlloc-before.TotalAlloc)/1048576)
	if sub.LineCount < 100_000 {
		t.Errorf("expected a large line count, got %d", sub.LineCount)
	}
	if after.HeapInuse > 40<<20 {
		t.Errorf("heap in use after parse = %.1f MB, budget 40 MB", float64(after.HeapInuse)/1048576)
	}
	if took > 6*time.Second {
		t.Errorf("parse took %s, budget 3 s (allowing 2× for a cold test machine)", took)
	}
}

// TestReceiveParsesTheIOSMockToReady is 2i.6: the iOS mock travels the
// pipeline the Android mock travels — detect, parse, sidecar, rows —
// and nothing in ingest, files or store learns which platform it was.
func TestReceiveParsesTheIOSMockToReady(t *testing.T) {
	h := newHarness(t, 2)
	rc := receiveFile(t, h, iosMockZip)
	if rc.Err != nil || rc.ID == "" || rc.Duplicate {
		t.Fatalf("receipt = %+v", rc)
	}
	if st := h.waitDone(t, rc.ID); st != "ready" {
		sub, _ := h.db.GetSubmission(context.Background(), rc.ID)
		t.Fatalf("status = %s (%s)", st, sub.ParseError)
	}
	ctx := context.Background()
	sub, err := h.db.GetSubmission(ctx, rc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sub.ParseStatus != "ready" || sub.Platform != "ios" || sub.ContainerType != "zip" || sub.OriginalName != "mock-submission.zip" {
		t.Errorf("submission = %+v", sub)
	}
	// the first launch block's columns (anatomy §7)
	if sub.Manufacturer != "Apple" || sub.Model != "iPhone18,1" || sub.Product != "V53AP" || sub.OSVersion != "26.6.1" || sub.OSBuild != "23G83" ||
		sub.AppVersion != "5.21.27" || sub.AppVersionCode != 2 || sub.Locale != "en_SA@calendar=gregorian" {
		t.Errorf("launch-block columns wrong: %+v", sub)
	}
	// what the format has no source for stays NULL instead of borrowing a shape
	if sub.SysinfoTime != 0 || sub.DaysInstalled != 0 || sub.FirstVersion != 0 || sub.Package != "" || sub.BuildVariant != "" || sub.TraceURL != "" {
		t.Errorf("columns iOS cannot fill should be empty: %+v", sub)
	}
	start := time.Date(2026, 9, 5, 13, 26, 53, 658e6, time.UTC).UnixMilli()
	end := time.Date(2026, 9, 5, 13, 46, 50, 419e6, time.UTC).UnixMilli()
	if sub.LineCount != 600 || sub.EntryCount != 578 || sub.UTCOffsetMin != 0 || sub.ContentStart != start || sub.ContentEnd != end {
		t.Errorf("counts/span wrong: lines %d entries %d offset %d span %d–%d", sub.LineCount, sub.EntryCount, sub.UTCOffsetMin, sub.ContentStart, sub.ContentEnd)
	}
	if sub.UserMessage != "Notifications stop arriving until I open the app" || sub.SizeBytes != 90546 || sub.SHA256 == "" {
		t.Errorf("message/size/sha: %q %d %q", sub.UserMessage, sub.SizeBytes, sub.SHA256)
	}
	if sub.FeedbackReason != "" {
		t.Errorf("an iOS report has no feedback form, but reason = %q", sub.FeedbackReason)
	}
	if len(sub.Flags) != 0 {
		t.Errorf("flags = %v", sub.Flags)
	}

	dir, _ := h.dir.SubmissionDir(rc.ID)
	for _, f := range []string{"log.txt", "log.idx", "original.zip", "message.txt"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s missing: %v", f, err)
		}
	}
	raw, _ := os.ReadFile(iosMockTxt)
	got, _ := os.ReadFile(filepath.Join(dir, "log.txt"))
	if !bytes.Equal(raw, got) {
		t.Error("log.txt is not byte-for-byte the uploaded log")
	}
	secs, _ := h.db.SectionsFor(ctx, rc.ID)
	kv, _ := h.db.KVFor(ctx, rc.ID)
	jobs, _ := h.db.JobsFor(ctx, rc.ID)
	th, _ := h.db.ThreadsFor(ctx, rc.ID)
	ms, _ := h.db.MetricsFor(ctx, rc.ID)
	if len(secs) != 1 || len(kv) != 16 || len(jobs) != 0 || len(th) != 0 || len(ms) != 0 {
		t.Errorf("rows: sections %d kv %d jobs %d threads %d metrics %d", len(secs), len(kv), len(jobs), len(th), len(ms))
	}
	// one log, recorded as spanning the whole file (2i.7)
	if logs, _ := h.db.LogsFor(ctx, rc.ID); len(logs) != 1 || logs[0].Name != iosMainName || logs[0].LineStart != 1 || logs[0].LineCount != 600 || logs[0].SizeBytes != 90546 {
		t.Errorf("logs = %+v", logs)
	}
	entries, _ := os.ReadDir(h.dir.TmpDir())
	if len(entries) != 0 {
		t.Errorf("tmp not clean after receive: %d files", len(entries))
	}

	// The sidecar round-trips every entry's byte range: what the index
	// reads back from log.txt is what the parser saw, entry by entry.
	var parsed []*parse.Entry
	f, err := os.Open(iosMockTxt)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := ios.NewParser(ios.Options{}).Parse(f, parse.EntryFunc(func(e *parse.Entry) error {
		cp := *e
		parsed = append(parsed, &cp)
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	ix, err := files.OpenIndex(filepath.Join(dir, "log.idx"))
	if err != nil {
		t.Fatal(err)
	}
	if ix.Header.Entries != 578 || ix.Header.Lines != 600 || ix.Header.UTCOffsetMin != 0 || int(ix.Header.Entries) != len(parsed) {
		t.Fatalf("index header = %+v, want 578 entries, 600 lines, offset 0", ix.Header)
	}
	log, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	for i, e := range parsed {
		rec, _ := ix.Entry(i)
		if int(rec.LineStart) != e.LineStart() || int(rec.LineCount) != e.LineCount() {
			t.Fatalf("entry %d: index %d/%d vs parsed %d/%d", i, rec.LineStart, rec.LineCount, e.LineStart(), e.LineCount())
		}
		lines, err := files.ReadLines(log, ix.EntryLines(i))
		if err != nil {
			t.Fatal(err)
		}
		for k, ln := range e.Lines {
			if lines[k] != ln.Text {
				t.Fatalf("entry %d line %d: index gives %q, parser had %q", i, k, lines[k], ln.Text)
			}
			if string(raw[ln.Offset:ln.Offset+int64(ln.Length)]) != ln.Text {
				t.Fatalf("entry %d line %d: raw file disagrees", i, k)
			}
		}
		if ix.Tag(rec.TagID) != e.Tag || ix.Version(rec.VersionID) != e.Version || uint8(rec.Level) != uint8(e.Level) || rec.Section != uint8(e.Section) || rec.TSMs != e.TSMs {
			t.Errorf("entry %d: index %q/%q/%d/%d/%d vs parsed %q/%q/%d/%d/%d", i, ix.Tag(rec.TagID), ix.Version(rec.VersionID), rec.Level, rec.Section, rec.TSMs, e.Tag, e.Version, e.Level, e.Section, e.TSMs)
		}
	}
}

// TestLargeIOSLogMemory mirrors TestLargeLogMemory for the iOS format:
// one launch block, then the rest of the mock session repeated to 15 MB.
func TestLargeIOSLogMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("large-file check")
	}
	raw, _ := os.ReadFile(iosMockTxt)
	all := bytes.Split(bytes.TrimRight(raw, "\n"), []byte("\n"))
	head, body := all[:23], all[23:] // the launch block ends on line 23; line 24 starts an entry
	var big bytes.Buffer
	lines, repeats := 0, 0
	write := func(ls [][]byte) {
		for _, l := range ls {
			big.Write(l)
			big.WriteByte('\n')
			lines++
		}
	}
	write(head)
	for big.Len() < 15<<20 {
		write(body)
		repeats++
	}
	p := filepath.Join(t.TempDir(), "big.txt")
	if err := os.WriteFile(p, big.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	big.Reset()

	h := newHarness(t, 1)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	rc := receiveFile(t, h, p)
	if rc.Err != nil {
		t.Fatal(rc.Err)
	}
	if st := h.waitDone(t, rc.ID); st != "ready" {
		sub, _ := h.db.GetSubmission(context.Background(), rc.ID)
		t.Fatalf("status = %s (%s)", st, sub.ParseError)
	}
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	sub, _ := h.db.GetSubmission(context.Background(), rc.ID)
	t.Logf("15 MB iOS log: %d lines, %d entries, %s; heap in use after %.1f MB, total allocated during %.1f MB",
		sub.LineCount, sub.EntryCount, took.Round(time.Millisecond), float64(after.HeapInuse)/1048576, float64(after.TotalAlloc-before.TotalAlloc)/1048576)
	// the mock is 23 entries before line 24 and 555 entries over the 577 lines after it
	if sub.Platform != "ios" || sub.LineCount != int64(lines) || sub.EntryCount != int64(23+555*repeats) || sub.AppVersion != "5.21.27" {
		t.Errorf("platform/lines/entries/version = %s/%d/%d/%s, want ios/%d/%d/5.21.27", sub.Platform, sub.LineCount, sub.EntryCount, sub.AppVersion, lines, 23+555*repeats)
	}
	if secs, _ := h.db.SectionsFor(context.Background(), rc.ID); len(secs) != 1 {
		t.Errorf("sections = %d, want the one launch block", len(secs))
	}
	if after.HeapInuse > 40<<20 {
		t.Errorf("heap in use after parse = %.1f MB, budget 40 MB", float64(after.HeapInuse)/1048576)
	}
	if took > 6*time.Second {
		t.Errorf("parse took %s, budget 3 s (allowing 2× for a cold test machine)", took)
	}
}

// TestReceiveJoinsSeveralIOSLogs is 2i.7 end to end: a zip shaped like the
// real report becomes one submission whose log.txt is the members behind
// their banners, whose sections list the files, whose threads are the
// processes, and whose counts are the sum of the members'.
func TestReceiveJoinsSeveralIOSLogs(t *testing.T) {
	h := newHarness(t, 1)
	rc := receiveFile(t, h, iosJoinedZip(t))
	if rc.Err != nil || rc.Duplicate {
		t.Fatalf("receipt = %+v", rc)
	}
	if st := h.waitDone(t, rc.ID); st != "ready" {
		sub, _ := h.db.GetSubmission(context.Background(), rc.ID)
		t.Fatalf("status = %s (%s)", st, sub.ParseError)
	}
	ctx := context.Background()
	sub, _ := h.db.GetSubmission(ctx, rc.ID)
	if sub.Platform != "ios" || sub.LineCount != 603 || sub.EntryCount != 578 || sub.Model != "iPhone18,1" || sub.AppVersion != "5.21.27" {
		t.Errorf("submission = %+v", sub)
	}
	start := time.Date(2026, 9, 5, 13, 26, 53, 658e6, time.UTC).UnixMilli()
	end := time.Date(2026, 9, 5, 13, 46, 50, 419e6, time.UTC).UnixMilli()
	if sub.ContentStart != start || sub.ContentEnd != end {
		t.Errorf("span %d–%d, want %d–%d", sub.ContentStart, sub.ContentEnd, start, end)
	}
	dir, _ := h.dir.SubmissionDir(rc.ID)
	got, _ := os.ReadFile(filepath.Join(dir, "log.txt"))
	if !bytes.Equal(got, iosJoined(t)) {
		t.Error("log.txt is not the members behind their banners")
	}
	if int64(len(got)) != sub.SizeBytes {
		t.Errorf("size_bytes %d, file %d", sub.SizeBytes, len(got))
	}
	logs, _ := h.db.LogsFor(ctx, rc.ID)
	if len(logs) != 3 || logs[0].Name != iosMainName || logs[0].LineStart != 2 || logs[0].LineCount != 300 ||
		logs[1].Name != iosSAEName || logs[1].LineStart != 303 || logs[1].LineCount != 150 ||
		logs[2].Name != iosNSEName || logs[2].LineStart != 454 || logs[2].LineCount != 150 || logs[2].DuplicateOf != "" {
		t.Errorf("logs = %+v", logs)
	}
	secs, _ := h.db.SectionsFor(ctx, rc.ID)
	var titles []string
	for _, s := range secs {
		titles = append(titles, s.Title)
	}
	if strings.Join(titles, "|") != "FILE "+iosMainName+"|LAUNCH|FILE "+iosSAEName+"|FILE "+iosNSEName {
		t.Errorf("sections = %v", titles)
	}
	kv, _ := h.db.KVFor(ctx, rc.ID)
	if len(kv) != 16+6 {
		t.Errorf("kv rows = %d, want the launch block's 16 and two per file", len(kv))
	}
	th, _ := h.db.ThreadsFor(ctx, rc.ID)
	names := map[string]bool{}
	for _, x := range th {
		names[x.Name] = true
		if x.TID != int64(parse.ThreadID(parse.SectionLogger, x.Name)) {
			t.Errorf("thread %q has tid %d, want the sidecar's %d", x.Name, x.TID, parse.ThreadID(parse.SectionLogger, x.Name))
		}
	}
	if len(th) != 3 || !names["main"] || !names["SAE"] || !names["NSE"] {
		t.Errorf("threads = %+v", th)
	}
	// the index attributes every entry to its file's process
	ix, err := files.OpenIndex(filepath.Join(dir, "log.idx"))
	if err != nil {
		t.Fatal(err)
	}
	if ix.Header.Lines != 600 || ix.Header.Entries != 578 {
		t.Errorf("index header = %+v (banners are not body lines)", ix.Header)
	}
	for _, c := range []struct {
		line int
		proc string
	}{{2, "main"}, {301, "main"}, {303, "SAE"}, {452, "SAE"}, {454, "NSE"}, {603, "NSE"}} {
		i, ok := ix.EntryAt(c.line)
		if !ok {
			t.Errorf("line %d has no entry", c.line)
			continue
		}
		rec, _ := ix.Entry(i)
		if rec.ThreadID != parse.ThreadID(parse.SectionLogger, c.proc) {
			t.Errorf("line %d: thread id %d, want %s", c.line, rec.ThreadID, c.proc)
		}
	}
	for _, n := range []int{1, 302, 453} {
		if _, ok := ix.EntryAt(n); ok {
			t.Errorf("banner line %d is indexed as a body line", n)
		}
	}
	// the upload is a duplicate of itself, as any upload is
	if rc2 := receiveFile(t, h, iosJoinedZip(t)); !rc2.Duplicate || rc2.DuplicateOf != rc.ID {
		t.Errorf("second receipt = %+v", rc2)
	}
}

// iosJoinedZipRenamed is iosJoinedZip's three logs inside a report that
// looks new — another folder, another description — as a second export
// from the same phone would be.
func iosJoinedZipRenamed(t *testing.T) string {
	t.Helper()
	main, sae, nse := iosParts(t)
	dir := "iOS_Other_2026.09.09 08.00.00_00000000-0000-4000-8000-000000000000/"
	return writeZip(t,
		[2]string{dir + "message_description_other_2026.09.09 08.00.00_00000000-0000-4000-8000-000000000000.txt", "Still no notifications"},
		[2]string{dir + iosMainName, string(main)},
		[2]string{dir + iosSAEName, string(sae)},
		[2]string{dir + iosNSEName, string(nse)},
	)
}

func ready(t *testing.T, h *harness, rc Receipt) *store.Submission {
	t.Helper()
	if rc.Err != nil || rc.ID == "" || rc.Duplicate {
		t.Fatalf("receipt = %+v", rc)
	}
	if st := h.waitDone(t, rc.ID); st != "ready" {
		sub, _ := h.db.GetSubmission(context.Background(), rc.ID)
		t.Fatalf("status = %s (%s)", st, sub.ParseError)
	}
	sub, err := h.db.GetSubmission(context.Background(), rc.ID)
	if err != nil {
		t.Fatal(err)
	}
	return sub
}

// TestReportWhoseLogsAreAllStoredIsADuplicate (2.10): the same three logs
// in a report that looks new are all already stored, so the upload is a
// duplicate of the submission that holds them and nothing is written.
func TestReportWhoseLogsAreAllStoredIsADuplicate(t *testing.T) {
	h := newHarness(t, 1)
	first := ready(t, h, receiveFile(t, h, iosJoinedZip(t)))
	rc := receiveFile(t, h, iosJoinedZipRenamed(t))
	if !rc.Duplicate || rc.DuplicateOf != first.ID || rc.DuplicateAt != first.UploadedAt || rc.ID != "" || rc.Err != nil || rc.Logs != 3 || len(rc.Skipped) != 3 {
		t.Errorf("receipt = %+v", rc)
	}
	if n, _ := h.db.Counts(context.Background()); n.Submissions != 1 {
		t.Errorf("submissions = %d, want 1", n.Submissions)
	}
	if entries, _ := os.ReadDir(h.dir.TmpDir()); len(entries) != 0 {
		t.Errorf("tmp not clean: %d files", len(entries))
	}
}

// TestReportSkipsTheLogsSeenBefore (2.10): the main-app log was uploaded
// on its own earlier; the report that carries it again is stored from
// its other two logs, and the skipped one is recorded with the
// submission that holds it.
func TestReportSkipsTheLogsSeenBefore(t *testing.T) {
	h := newHarness(t, 1)
	main, sae, nse := iosParts(t)
	first := ready(t, h, receiveFile(t, h, writeFile(t, iosMainName, main)))
	rc := receiveFile(t, h, iosJoinedZip(t))
	if rc.Logs != 3 || len(rc.Skipped) != 1 || rc.Skipped[0].Name != iosMainName || rc.Skipped[0].Of != first.ID || rc.Skipped[0].At != first.UploadedAt {
		t.Fatalf("receipt = %+v", rc)
	}
	sub := ready(t, h, rc)
	ctx := context.Background()
	dir, _ := h.dir.SubmissionDir(sub.ID)
	got, _ := os.ReadFile(filepath.Join(dir, "log.txt"))
	want := parse.FileBanner(iosSAEName) + "\n" + string(sae) + "\n" + parse.FileBanner(iosNSEName) + "\n" + string(nse)
	if string(got) != want {
		t.Error("log.txt is not the two new members behind their banners")
	}
	if sub.LineCount != 302 || sub.EntryCount+first.EntryCount != 578 {
		t.Errorf("lines %d entries %d (+%d earlier), want 302 and 578 in all", sub.LineCount, sub.EntryCount, first.EntryCount)
	}
	logs, _ := h.db.LogsFor(ctx, sub.ID)
	if len(logs) != 3 || logs[0].Name != iosMainName || logs[0].DuplicateOf != first.ID || logs[0].LineStart != 0 || logs[0].LineCount != 0 || logs[0].SizeBytes != int64(len(main)) ||
		logs[1].Name != iosSAEName || logs[1].LineStart != 2 || logs[1].LineCount != 150 || logs[1].DuplicateOf != "" ||
		logs[2].Name != iosNSEName || logs[2].LineStart != 153 || logs[2].LineCount != 150 {
		t.Errorf("logs = %+v", logs)
	}
	// the earlier submission is untouched and still holds the main log
	if logs, _ := h.db.LogsFor(ctx, first.ID); len(logs) != 1 || logs[0].LineCount != 300 {
		t.Errorf("first submission's logs = %+v", logs)
	}
	// a third report with the same three logs finds all of them stored
	rc3 := receiveFile(t, h, iosJoinedZipRenamed(t))
	if !rc3.Duplicate || len(rc3.Skipped) != 3 || rc3.Skipped[0].Of != first.ID || rc3.Skipped[1].Of != sub.ID {
		t.Errorf("third receipt = %+v", rc3)
	}
}

// TestALogSeenInsideAReportIsADuplicateOnItsOwn: the rule works both
// ways, and for a lone Android file as much as for iOS.
func TestALogSeenInsideAReportIsADuplicateOnItsOwn(t *testing.T) {
	h := newHarness(t, 1)
	report := ready(t, h, receiveFile(t, h, iosJoinedZip(t)))
	_, _, nse := iosParts(t)
	rc := receiveFile(t, h, writeFile(t, "nse.log", nse))
	if !rc.Duplicate || rc.DuplicateOf != report.ID || rc.Logs != 1 {
		t.Errorf("lone member after the report: %+v", rc)
	}
	android := ready(t, h, receiveFile(t, h, mockZip))
	raw, _ := os.ReadFile(mockTxt)
	rc = receiveFile(t, h, writeFile(t, "renamed.txt", raw))
	if !rc.Duplicate || rc.DuplicateOf != android.ID {
		t.Errorf("android log under another name: %+v", rc)
	}
}

// TestCopiesInsideOneReportAreWrittenOnce: a report that carries the same
// log twice stores it once and records the copy against itself.
func TestCopiesInsideOneReportAreWrittenOnce(t *testing.T) {
	h := newHarness(t, 1)
	main, _, _ := iosParts(t)
	p := writeZip(t,
		[2]string{iosZipDir + iosMainName, string(main)},
		[2]string{iosZipDir + "com.example.app 2026-09-06--00-00-00-000.log", string(main)},
	)
	rc := receiveFile(t, h, p)
	if len(rc.Skipped) != 1 || rc.Skipped[0].Name != "com.example.app 2026-09-06--00-00-00-000.log" || rc.Skipped[0].Of != rc.ID {
		t.Fatalf("receipt = %+v", rc)
	}
	sub := ready(t, h, rc)
	if sub.LineCount != 301 {
		t.Errorf("lines = %d, want the banner and one copy", sub.LineCount)
	}
	logs, _ := h.db.LogsFor(context.Background(), sub.ID)
	if len(logs) != 2 || logs[0].LineStart != 2 || logs[1].DuplicateOf != sub.ID {
		t.Errorf("logs = %+v", logs)
	}
}

// TestVerifyIndexesRebuildsWhatIsBroken (task 7.6, §17): the startup
// sweep leaves a healthy sidecar alone, rebuilds a missing or corrupt
// one from log.txt, and reports what it checked and rebuilt.
func TestVerifyIndexesRebuildsWhatIsBroken(t *testing.T) {
	h := newHarness(t, 1)
	ctx := context.Background()
	android := ready(t, h, receiveFile(t, h, mockZip))
	ios := ready(t, h, receiveFile(t, h, iosMockZip))
	if checked, rebuilt, err := h.p.VerifyIndexes(ctx); err != nil || checked != 2 || rebuilt != 0 {
		t.Errorf("healthy sweep: checked %d rebuilt %d err %v", checked, rebuilt, err)
	}
	dirA, _ := h.dir.SubmissionDir(android.ID)
	dirI, _ := h.dir.SubmissionDir(ios.ID)
	if err := os.Remove(filepath.Join(dirA, "log.idx")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirI, "log.idx"), []byte("not an index"), 0o600); err != nil {
		t.Fatal(err)
	}
	if checked, rebuilt, err := h.p.VerifyIndexes(ctx); err != nil || checked != 2 || rebuilt != 2 {
		t.Errorf("broken sweep: checked %d rebuilt %d err %v", checked, rebuilt, err)
	}
	for _, c := range []struct {
		dir     string
		entries uint32
	}{{dirA, 540}, {dirI, 578}} {
		ix, err := files.OpenIndex(filepath.Join(c.dir, "log.idx"))
		if err != nil || ix.Header.Entries != c.entries {
			t.Errorf("rebuilt index in %s: %v %+v", c.dir, err, ix)
		}
	}
	if checked, rebuilt, err := h.p.VerifyIndexes(ctx); err != nil || checked != 2 || rebuilt != 0 {
		t.Errorf("sweep after the rebuild: checked %d rebuilt %d err %v", checked, rebuilt, err)
	}
	// a log that vanished cannot be rebuilt: the sweep says so and carries on
	if err := os.Remove(filepath.Join(dirA, "log.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dirA, "log.idx")); err != nil {
		t.Fatal(err)
	}
	if checked, rebuilt, err := h.p.VerifyIndexes(ctx); err == nil || checked != 2 || rebuilt != 0 {
		t.Errorf("sweep with a missing log: checked %d rebuilt %d err %v", checked, rebuilt, err)
	}
}

// TestResultCloseIsSafeTwice: closing an extracted upload releases the
// archive once and is a no-op after, for text uploads too.
func TestResultCloseIsSafeTwice(t *testing.T) {
	for _, path := range []string{mockZip, mockTxt, iosMockZip} {
		res, err := Extract(path, bothPlatforms(t), DefaultLimits)
		if err != nil {
			t.Fatal(err)
		}
		if err := res.Close(); err != nil {
			t.Errorf("%s: first close: %v", path, err)
		}
		_ = res.Close()
	}
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// Task 8.1: the extractor reads a zip through an open file, and Windows
// refuses to rename an open file, so the upload must be released before it
// is filed. On Windows every zip test fails without this; this one pins the
// order on every OS.
func TestFileUploadReleasesTheExtractorFirst(t *testing.T) {
	dir := t.TempDir()
	staged := filepath.Join(dir, "staged-upload")
	if err := os.WriteFile(staged, []byte("PK"), 0o600); err != nil {
		t.Fatal(err)
	}
	closes := 0
	res := &Result{closer: closerFunc(func() error { closes++; return nil })}
	dest := filepath.Join(dir, "original.zip")
	if err := fileUpload(res, staged, dest); err != nil {
		t.Fatalf("fileUpload: %v", err)
	}
	if closes != 1 {
		t.Fatalf("the extractor was closed %d times before the upload was filed, want 1", closes)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("the upload was not filed: %v", err)
	}
	// Receive still closes on return; a second Close must be a no-op.
	if err := res.Close(); err != nil || closes != 1 {
		t.Fatalf("second Close: err %v, closes %d; want nil and 1", err, closes)
	}
}

// A real zip, end to end: the stored original is the uploaded bytes.
func TestZipUploadIsFiledByteForByte(t *testing.T) {
	h := newHarness(t, 1)
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "android", "mock-submission.zip"))
	if err != nil {
		t.Fatal(err)
	}
	rc := h.p.Receive(context.Background(), "mock-submission.zip", bytes.NewReader(raw))
	if rc.Err != nil {
		t.Fatalf("Receive: %v", rc.Err)
	}
	sub, err := h.dir.SubmissionDir(rc.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(sub, "original.zip"))
	if err != nil {
		t.Fatalf("original.zip: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("original.zip differs from the upload (%d vs %d bytes)", len(got), len(raw))
	}
}
