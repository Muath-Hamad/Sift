package store

import (
	"context"
	"errors"
	"testing"
)

func TestEventsForAndDismissed(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seedSubmission(t, db)
	w := db.Writer()
	if _, err := w.ExecContext(ctx, `INSERT INTO rules (id, name, kind, scope, severity, created_at, updated_at) VALUES (7, 'Job failed', 'rule', 'logger', 'low', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO events (submission_id, rule_id, kind, severity, section, line_start, line_end, summary, dismissed, dismiss_note) VALUES
		('01SUB', NULL, 'exception', 'medium', 0, 380, 384, 'PushNetworkException <- SocketTimeoutException', 0, NULL),
		('01SUB', 7, 'rule', 'low', 0, 385, 385, 'Job failed with a retryable exception.', 0, NULL),
		('01SUB', NULL, 'error', 'medium', 0, 12, 12, 'old noise', 1, 'known')`); err != nil {
		t.Fatal(err)
	}

	evs, hidden, err := db.EventsFor(ctx, "01SUB", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || hidden != 1 {
		t.Fatalf("events = %d hidden = %d, want 2 and 1", len(evs), hidden)
	}
	if evs[0].LineStart != 380 || evs[0].Kind != "exception" || evs[0].RuleName != "" {
		t.Errorf("event 0 = %+v", evs[0])
	}
	if evs[1].RuleName != "Job failed" || evs[1].RuleID != 7 || evs[1].Severity != "low" {
		t.Errorf("event 1 = %+v", evs[1])
	}

	all, hidden, err := db.EventsFor(ctx, "01SUB", true)
	if err != nil || len(all) != 3 || hidden != 0 {
		t.Fatalf("with dismissed: %d events, %d hidden, %v", len(all), hidden, err)
	}
	if !all[0].Dismissed || all[0].DismissNote != "known" || all[0].LineStart != 12 {
		t.Errorf("dismissed event = %+v", all[0])
	}
}

func TestDeleteSubmissionCascadesAndStatus(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seedSubmission(t, db)

	st, perr, err := db.SubmissionStatus(ctx, "01SUB")
	if err != nil || st != "ready" || perr != "" {
		t.Errorf("status = %q %q %v", st, perr, err)
	}

	if err := db.DeleteSubmission(ctx, "01SUB"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteSubmission(ctx, "01SUB"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
	for _, tbl := range []string{"sections", "kv", "jobs", "job_constraints", "job_dependencies", "metrics", "threads", "parse_warnings"} {
		var n int
		if err := db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+tbl).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s has %d rows after cascade delete (%v)", tbl, n, err)
		}
	}
	if _, _, err := db.SubmissionStatus(ctx, "01SUB"); !errors.Is(err, ErrNotFound) {
		t.Errorf("status after delete err = %v, want ErrNotFound", err)
	}
}
