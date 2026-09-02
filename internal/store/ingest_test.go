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
		Platform: parse.Android,
		Sections: []parse.RawSection{{Ordinal: 0, Title: "SYSINFO", Body: "Time : 1"}, {Ordinal: 1, Title: "BLOCKED THREADS", Body: "None"}},
		KV:       []parse.KV{{Section: "SYSINFO", Key: "Model", Value: "Pixel 4a"}, {Section: "SYSINFO", Key: "Model", Value: "Pixel 4a again"}},
		Threads:  []parse.Thread{{ID: 1, Name: "main"}},
		Metrics:  []parse.Metric{{Event: "e", Count: 2, P50: 1, P90: 2, P99: 3}, {Event: "e", Split: "s", P50: 1}},
		Jobs:     []parse.Job{{ID: "JOB::1", FactoryKey: "F", IsRunning: true}},
		Constraints: []parse.JobConstraint{{JobID: "JOB::1", FactoryKey: "NetworkConstraint"}},
		Dependencies: []parse.JobDependency{{JobID: "JOB::1", DependsOn: "JOB::0"}},
		PowerHistory: []parse.PowerEvent{{At: 5, Event: "x"}},
		Warnings: []parse.Warning{{Section: "SYSINFO", Line: 3, Reason: "bad"}},
		Flags:    []string{"logcat_missing"},
		Fields:   parse.Fields{SysinfoTime: 99, Manufacturer: "Google", Model: "Pixel 4a", OSVersion: "11", AppVersion: "5.24.7", AppVersionCode: 927, DaysInstalled: 87},
		UTCOffsetMin: -240, ContentStart: 100, ContentEnd: 200, LineCount: 392, EntryCount: 47,
	}
	if err := db.StoreReport(ctx, "01A", rep); err != nil {
		t.Fatal(err)
	}
	s, _ = db.GetSubmission(ctx, "01A")
	if s.ParseStatus != "ready" || s.ParseError != "" || s.ParsedAt == 0 || s.Model != "Pixel 4a" || s.AppVersionCode != 927 || s.UTCOffsetMin != -240 || s.LineCount != 392 || s.EntryCount != 47 || len(s.Flags) != 1 {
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
