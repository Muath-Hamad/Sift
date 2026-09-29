package store

import (
	"context"
	"errors"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

func TestIngestLifecycle(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ns := NewSubmission{ID: "01A", UploadedAt: 10, OriginalName: "a.zip", ContainerType: "zip", SHA256: "sha-a", SizeBytes: 5, UserMessage: "", Platform: "android"}
	if err := db.InsertSubmission(ctx, ns); err != nil {
		t.Fatal(err)
	}
	if id, at, err := db.FindBySHA256(ctx, "sha-a"); err != nil || id != "01A" || at != 10 {
		t.Errorf("FindBySHA256 = %q %d %v", id, at, err)
	}
	if _, _, err := db.FindBySHA256(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown sha err = %v", err)
	}
	s, _ := db.GetSubmission(ctx, "01A")
	if s.ParseStatus != "queued" || s.UserMessage != "" {
		t.Errorf("fresh submission = %+v", s)
	}

	// claim: once
	ok, err := db.Claim(ctx, "01A")
	if err != nil || !ok {
		t.Fatalf("first claim = %v %v", ok, err)
	}
	if ok, _ := db.Claim(ctx, "01A"); ok {
		t.Error("second claim succeeded")
	}
	if ok, _ := db.Claim(ctx, "nope"); ok {
		t.Error("claim of unknown id succeeded")
	}

	// requeue interrupted
	if n, err := db.RequeueInterrupted(ctx); err != nil || n != 1 {
		t.Errorf("RequeueInterrupted = %d %v", n, err)
	}
	if ids, _ := db.QueuedIDs(ctx); len(ids) != 1 || ids[0] != "01A" {
		t.Errorf("QueuedIDs = %v", ids)
	}

	// failure, then a report
	if err := db.SetParseStatus(ctx, "01A", "failed", "The log has no LOGGER section."); err != nil {
		t.Fatal(err)
	}
	s, _ = db.GetSubmission(ctx, "01A")
	if s.ParseStatus != "failed" || s.ParseError != "The log has no LOGGER section." {
		t.Errorf("failed = %+v", s)
	}
	if err := db.SetParseStatus(ctx, "nope", "failed", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetParseStatus unknown = %v", err)
	}

	rep := &parse.Report{
		Platform:     parse.Android,
		Sections:     []parse.RawSection{{Ordinal: 0, Title: "SYSINFO", Body: "Time : 1"}, {Ordinal: 1, Title: "BLOCKED THREADS", Body: "None"}},
		KV:           []parse.KV{{Section: "SYSINFO", Key: "Model", Value: "Pixel 4a"}, {Section: "SYSINFO", Key: "Model", Value: "Pixel 4a again"}},
		Threads:      []parse.Thread{{ID: 1, Name: "main"}},
		Metrics:      []parse.Metric{{Event: "e", Count: 2, P50: 1, P90: 2, P99: 3}, {Event: "e", Split: "s", P50: 1}},
		Jobs:         []parse.Job{{ID: "JOB::1", FactoryKey: "F", IsRunning: true}},
		Constraints:  []parse.JobConstraint{{JobID: "JOB::1", FactoryKey: "NetworkConstraint"}},
		Dependencies: []parse.JobDependency{{JobID: "JOB::1", DependsOn: "JOB::0"}},
		PowerHistory: []parse.PowerEvent{{At: 5, Event: "x"}},
		Warnings:     []parse.Warning{{Section: "SYSINFO", Line: 3, Reason: "bad"}},
		Flags:        []string{"logcat_missing"},
		Fields:       parse.Fields{SysinfoTime: 99, Manufacturer: "Google", Model: "Pixel 4a", OSVersion: "11", AppVersion: "5.24.7", AppVersionCode: 927, DaysInstalled: 87},
		UTCOffsetMin: -240, ContentStart: 100, ContentEnd: 200, LineCount: 392, EntryCount: 47,
	}
	if err := db.StoreReport(ctx, "01A", rep); err != nil {
		t.Fatal(err)
	}
	s, _ = db.GetSubmission(ctx, "01A")
	if s.ParseError != "" || s.ParsedAt == 0 || s.Model != "Pixel 4a" || s.AppVersionCode != 927 || s.UTCOffsetMin != -240 || s.LineCount != 392 || s.EntryCount != 47 || len(s.Flags) != 1 {
		t.Errorf("after StoreReport = %+v", s)
	}
	kv, _ := db.KVFor(ctx, "01A")
	if len(kv) != 1 || kv[0].Value != "Pixel 4a again" {
		t.Errorf("duplicate kv keys should replace: %+v", kv)
	}
	jobs, _ := db.JobsFor(ctx, "01A")
	if len(jobs) != 1 || !jobs[0].IsRunning || len(jobs[0].Constraints) != 1 || len(jobs[0].DependsOn) != 1 {
		t.Errorf("jobs = %+v", jobs)
	}
	ms, _ := db.MetricsFor(ctx, "01A")
	if len(ms) != 2 || ms[0].Count != 2 || ms[1].Split != "s" {
		t.Errorf("metrics = %+v", ms)
	}
	ws, _ := db.WarningsFor(ctx, "01A")
	if len(ws) != 1 || ws[0].Line != 3 {
		t.Errorf("warnings = %+v", ws)
	}

	// a second StoreReport replaces rather than appends
	rep.KV = nil
	rep.Threads = []parse.Thread{{ID: 2, Name: "other"}}
	rep.Flags = nil
	if err := db.StoreReport(ctx, "01A", rep); err != nil {
		t.Fatal(err)
	}
	th, _ := db.ThreadsFor(ctx, "01A")
	kv, _ = db.KVFor(ctx, "01A")
	s, _ = db.GetSubmission(ctx, "01A")
	if len(th) != 1 || th[0].TID != 2 || len(kv) != 0 || len(s.Flags) != 0 {
		t.Errorf("second StoreReport did not replace: threads %+v kv %d flags %v", th, len(kv), s.Flags)
	}
}

// TestInsertSubmissionRecordsLogs: the logs an upload held (2i.7) are
// written with it, read back in order, and go with the submission.
func TestInsertSubmissionRecordsLogs(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	err := db.InsertSubmission(ctx, NewSubmission{ID: "01SUB", UploadedAt: 1, OriginalName: "r.zip", ContainerType: "zip", SHA256: "whole", SizeBytes: 30, Platform: "ios",
		Logs: []NewLog{{Name: "a.log", SHA256: "aa", SizeBytes: 10, LineStart: 2, LineCount: 3}, {Name: "b.log", SHA256: "bb", SizeBytes: 20, LineStart: 6, LineCount: 4}}})
	if err != nil {
		t.Fatal(err)
	}
	logs, err := db.LogsFor(ctx, "01SUB")
	if err != nil || len(logs) != 2 || logs[0].Ordinal != 0 || logs[0].Name != "a.log" || logs[0].SHA256 != "aa" || logs[0].LineStart != 2 || logs[0].LineCount != 3 ||
		logs[1].Name != "b.log" || logs[1].SizeBytes != 20 || logs[1].LineStart != 6 || logs[1].DuplicateOf != "" {
		t.Fatalf("logs = %+v (%v)", logs, err)
	}
	if err := db.DeleteSubmission(ctx, "01SUB"); err != nil {
		t.Fatal(err)
	}
	if logs, _ := db.LogsFor(ctx, "01SUB"); len(logs) != 0 {
		t.Errorf("logs survived the submission: %+v", logs)
	}
}

// TestFindLogBySHA256: the earliest submission that holds a log wins, and
// a member recorded as skipped does not count as holding it (2.10).
func TestFindLogBySHA256(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FindLogBySHA256(ctx, "aa"); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty table: %v", err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.InsertSubmission(ctx, NewSubmission{ID: "01B", UploadedAt: 20, OriginalName: "b", ContainerType: "text", SHA256: "aa", SizeBytes: 1, Platform: "ios",
		Logs: []NewLog{{Name: "b.log", SHA256: "aa", SizeBytes: 1, LineStart: 1, LineCount: 1}}}))
	must(db.InsertSubmission(ctx, NewSubmission{ID: "01A", UploadedAt: 10, OriginalName: "a", ContainerType: "zip", SHA256: "whole", SizeBytes: 2, Platform: "ios",
		Logs: []NewLog{{Name: "a.log", SHA256: "aa", SizeBytes: 1, LineStart: 2, LineCount: 1}, {Name: "c.log", SHA256: "cc", SizeBytes: 1, DuplicateOf: "01Z"}}}))
	h, err := db.FindLogBySHA256(ctx, "aa")
	if err != nil || h.SubmissionID != "01A" || h.Name != "a.log" || h.UploadedAt != 10 {
		t.Errorf("holder of aa = %+v (%v), want the earlier submission", h, err)
	}
	if _, err := db.FindLogBySHA256(ctx, "cc"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a skipped member counted as a holder: %v", err)
	}
	logs, _ := db.LogsFor(ctx, "01A")
	if len(logs) != 2 || logs[1].DuplicateOf != "01Z" || logs[1].LineStart != 0 {
		t.Errorf("logs = %+v", logs)
	}
}

// TestInterruptedAttemptsAreCounted is task 8.11's store half: every claim
// counts, a finished parse or a retry resets the count, and a submission
// left parsing after MaxAttempts claims is failed instead of requeued.
func TestInterruptedAttemptsAreCounted(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"01A", "01B"} {
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: 1, OriginalName: id, ContainerType: "text", SHA256: "sha-" + id, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(id string) {
		t.Helper()
		if ok, err := db.Claim(ctx, id); err != nil || !ok {
			t.Fatalf("claim %s = %v %v", id, ok, err)
		}
	}
	attempts := func(id string) int {
		t.Helper()
		var n int
		if err := db.r.QueryRowContext(ctx, `SELECT parse_attempts FROM submissions WHERE id = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// 01A is killed twice; 01B once
	claim("01A")
	claim("01B")
	if ids, err := db.FailInterrupted(ctx, 2, "gave up."); err != nil || len(ids) != 0 {
		t.Fatalf("FailInterrupted after one attempt = %v %v", ids, err)
	}
	if n, err := db.RequeueInterrupted(ctx); err != nil || n != 2 {
		t.Fatalf("RequeueInterrupted = %d %v", n, err)
	}
	claim("01A")
	if attempts("01A") != 2 {
		t.Errorf("01A attempts = %d, want 2", attempts("01A"))
	}
	// the first pass got as far as storing its report before the stop
	if _, err := db.w.ExecContext(ctx, `UPDATE submissions SET line_count = 500, entry_count = 400, crash_count = 1, worst_severity = 'critical' WHERE id = '01A'`); err != nil {
		t.Fatal(err)
	}
	ids, err := db.FailInterrupted(ctx, 2, "gave up.")
	if err != nil || len(ids) != 1 || ids[0] != "01A" {
		t.Fatalf("FailInterrupted = %v %v", ids, err)
	}
	s, _ := db.GetSubmission(ctx, "01A")
	if s.ParseStatus != "failed" || s.ParseError != "gave up." || attempts("01A") != 0 {
		t.Errorf("01A = %q %q, %d attempts", s.ParseStatus, s.ParseError, attempts("01A"))
	}
	if s.LineCount != 0 || s.EntryCount != 0 || s.CrashCount != 0 || s.WorstSeverity != "" {
		t.Errorf("a failed row keeps figures from the interrupted parse: %d lines, %d entries, %d crashes, worst %q (task 9.10, N23)", s.LineCount, s.EntryCount, s.CrashCount, s.WorstSeverity)
	}

	// a finished parse starts the count again
	claim("01B")
	if err := db.SetParseStatus(ctx, "01B", "ready", ""); err != nil {
		t.Fatal(err)
	}
	if attempts("01B") != 0 {
		t.Errorf("01B attempts after ready = %d", attempts("01B"))
	}
}
