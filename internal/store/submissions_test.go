package store

import (
	"context"
	"errors"
	"testing"
)

func seedSubmission(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	w := db.Writer()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := w.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, user_message,
		platform, parse_status, manufacturer, model, os_version, app_version, app_version_code, locale, days_installed,
		build_variant, trace_url, content_start, content_end, utc_offset_min, line_count, entry_count, exception_count,
		worst_severity, flags)
		VALUES ('01SUB', 1700000000000, 'report.zip', 'zip', 'abc', 15163, 'Attachments keep failing to download on wifi',
		'android', 'ready', 'Google', 'Pixel 4a', '11', '5.24.7', 927, 'en_US', 87,
		'playProdRelease', 'https://debuglogs.org/x', 1633453804011, 1633454380455, -240, 393, 51, 1,
		'medium', '["logcat_present"]')`)
	exec(`INSERT INTO sections VALUES ('01SUB', 0, 'SYSINFO', 'Time : 1'), ('01SUB', 1, 'JOBS', '-- Jobs'), ('01SUB', 2, 'THREADS', '[1] main')`)
	exec(`INSERT INTO kv VALUES ('01SUB', 'SYSINFO', 'Manufacturer', 'Google'), ('01SUB', 'SYSINFO', 'Model', 'Pixel 4a'), ('01SUB', 'PIN STATE', 'Registered', 'true')`)
	exec(`INSERT INTO jobs (submission_id, job_id, factory_key, queue_key, run_attempt, memory_only) VALUES
		('01SUB', 'JOB::b8e2', 'AttachmentDownloadJob', 'AttachmentDownloadJob', 1, 0),
		('01SUB', 'JOB::c9f3', 'RetrieveProfileJob', 'RetrieveProfileJob', 0, 1)`)
	exec(`INSERT INTO job_constraints VALUES ('01SUB', 'JOB::b8e2', 'NetworkConstraint', 0), ('01SUB', 'JOB::c9f3', 'NetworkConstraint', 1)`)
	exec(`INSERT INTO job_dependencies VALUES ('01SUB', 'JOB::c9f3', 'JOB::b8e2')`)
	exec(`INSERT INTO metrics VALUES ('01SUB', 'cold-start-conversation-list', '', 14, 1183, 2004, 2417),
		('01SUB', 'cold-start-conversation-list', 'application-create', NULL, 456, 701, 892),
		('01SUB', 'conversation-open', '', 3, 100, 200, 300)`)
	exec(`INSERT INTO threads VALUES ('01SUB', 1, 'main'), ('01SUB', 25, 'SignalExecutors.BOUNDED-2')`)
	exec(`INSERT INTO parse_warnings VALUES ('01SUB', 'SYSINFO', 7, 'line did not match k: v')`)
}

func TestGetSubmission(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seedSubmission(t, db)

	s, err := db.GetSubmission(ctx, "01SUB")
	if err != nil {
		t.Fatal(err)
	}
	if s.Model != "Pixel 4a" || s.OSVersion != "11" || s.AppVersion != "5.24.7" || s.AppVersionCode != 927 {
		t.Errorf("device fields: %+v", s)
	}
	if s.UserMessage != "Attachments keep failing to download on wifi" || s.Platform != "android" || s.ParseStatus != "ready" {
		t.Errorf("message/platform/status: %q %q %q", s.UserMessage, s.Platform, s.ParseStatus)
	}
	if s.ContentStart != 1633453804011 || s.ContentEnd != 1633454380455 || s.UTCOffsetMin != -240 {
		t.Errorf("content span: %d %d %d", s.ContentStart, s.ContentEnd, s.UTCOffsetMin)
	}
	if s.LineCount != 393 || s.EntryCount != 51 || s.ExceptionCount != 1 || s.WorstSeverity != "medium" {
		t.Errorf("counts: %d %d %d %q", s.LineCount, s.EntryCount, s.ExceptionCount, s.WorstSeverity)
	}
	if len(s.Flags) != 1 || s.Flags[0] != "logcat_present" {
		t.Errorf("flags = %v", s.Flags)
	}
	if s.ParseError != "" || s.ParsedAt != 0 {
		t.Errorf("NULL columns should read as zero values: %q %d", s.ParseError, s.ParsedAt)
	}

	if _, err := db.GetSubmission(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing id: err = %v, want ErrNotFound", err)
	}
}

func TestSubmissionChildren(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seedSubmission(t, db)

	secs, err := db.SectionsFor(ctx, "01SUB")
	if err != nil || len(secs) != 3 || secs[0].Title != "SYSINFO" || secs[2].Title != "THREADS" {
		t.Errorf("sections = %+v, %v", secs, err)
	}

	kv, err := db.KVFor(ctx, "01SUB")
	if err != nil || len(kv) != 3 {
		t.Fatalf("kv = %+v, %v", kv, err)
	}
	// ordered by section, then file order within the section
	if kv[0].Section != "PIN STATE" || kv[1].Key != "Manufacturer" || kv[2].Key != "Model" {
		t.Errorf("kv order = %+v", kv)
	}

	jobs, err := db.JobsFor(ctx, "01SUB")
	if err != nil || len(jobs) != 2 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	if jobs[0].FactoryKey != "AttachmentDownloadJob" || jobs[0].RunAttempt != 1 || len(jobs[0].Constraints) != 1 || jobs[0].Constraints[0].FactoryKey != "NetworkConstraint" || jobs[0].Constraints[0].MemoryOnly {
		t.Errorf("job 0 = %+v", jobs[0])
	}
	if !jobs[1].MemoryOnly || !jobs[1].Constraints[0].MemoryOnly || len(jobs[1].DependsOn) != 1 || jobs[1].DependsOn[0] != "JOB::b8e2" {
		t.Errorf("job 1 = %+v", jobs[1])
	}

	ms, err := db.MetricsFor(ctx, "01SUB")
	if err != nil || len(ms) != 3 {
		t.Fatalf("metrics = %+v, %v", ms, err)
	}
	if ms[0].Event != "cold-start-conversation-list" || ms[0].Split != "" || ms[0].Count != 14 || ms[1].Split != "application-create" || ms[2].Event != "conversation-open" {
		t.Errorf("metrics order = %+v", ms)
	}

	th, err := db.ThreadsFor(ctx, "01SUB")
	if err != nil || len(th) != 2 || th[1].TID != 25 || th[1].Name != "SignalExecutors.BOUNDED-2" {
		t.Errorf("threads = %+v, %v", th, err)
	}

	ws, err := db.WarningsFor(ctx, "01SUB")
	if err != nil || len(ws) != 1 || ws[0].Line != 7 {
		t.Errorf("warnings = %+v, %v", ws, err)
	}

	// an unknown submission has no children and no error
	if secs, err := db.SectionsFor(ctx, "nope"); err != nil || len(secs) != 0 {
		t.Errorf("unknown id sections = %v, %v", secs, err)
	}
}
