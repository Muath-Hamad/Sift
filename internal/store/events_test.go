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

	evs, counts, err := db.EventsFor(ctx, "01SUB", EventFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || counts.HiddenDismissed != 1 || counts.HiddenMuted != 0 {
		t.Fatalf("events = %d counts = %+v, want 2 and one dismissed hidden", len(evs), counts)
	}
	if evs[0].LineStart != 380 || evs[0].Kind != "exception" || evs[0].RuleName != "" {
		t.Errorf("event 0 = %+v", evs[0])
	}
	if evs[1].RuleName != "Job failed" || evs[1].RuleID != 7 || evs[1].Severity != "low" {
		t.Errorf("event 1 = %+v", evs[1])
	}

	all, counts, err := db.EventsFor(ctx, "01SUB", AllEvents)
	if err != nil || len(all) != 3 || counts != (EventCounts{}) {
		t.Fatalf("with dismissed: %d events, %+v hidden, %v", len(all), counts, err)
	}
	if !all[0].Dismissed || all[0].DismissNote != "known" || all[0].LineStart != 12 {
		t.Errorf("dismissed event = %+v", all[0])
	}
}

// TestDismissAndMuteHideEvents is the 5.6 store contract: dismissing one
// event and muting a signature each hide exactly one row from the default
// view, both are reversible, and no row is ever deleted (§8.5).
func TestDismissAndMuteHideEvents(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seedSubmission(t, db)
	w := db.Writer()
	if _, err := w.ExecContext(ctx, `INSERT INTO signatures (id, hash, section, level, tag, normalized, sample) VALUES
		(11, 'h1', 0, 'W', 'JobRunner', 'job failed', 'Job failed'),
		(12, 'h2', 0, 'W', 'AttachmentDownloadJob', 'exception', 'Experienced exception')`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO events (id, submission_id, kind, severity, section, line_start, line_end, signature_id, summary, dismissed) VALUES
		(1, '01SUB', 'exception', 'medium', 0, 380, 384, 12, 'PushNetworkException', 0),
		(2, '01SUB', 'rule', 'low', 0, 385, 385, 11, 'Job failed with a retryable exception.', 0)`); err != nil {
		t.Fatal(err)
	}
	rows := func() int {
		t.Helper()
		var n int
		if err := db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	shown := func(f EventFilter) ([]Event, EventCounts) {
		t.Helper()
		evs, c, err := db.EventsFor(ctx, "01SUB", f)
		if err != nil {
			t.Fatal(err)
		}
		return evs, c
	}

	if evs, c := shown(EventFilter{}); len(evs) != 2 || c != (EventCounts{}) {
		t.Fatalf("before: %d events %+v", len(evs), c)
	}

	sub, err := db.DismissEvent(ctx, 2, "known flake")
	if err != nil || sub != "01SUB" {
		t.Fatalf("DismissEvent = %q %v", sub, err)
	}
	evs, c := shown(EventFilter{})
	if len(evs) != 1 || evs[0].ID != 1 || c.HiddenDismissed != 1 {
		t.Errorf("after dismiss: %d events %+v", len(evs), c)
	}
	evs, c = shown(EventFilter{ShowDismissed: true})
	if len(evs) != 2 || c != (EventCounts{}) || !evs[1].Dismissed || evs[1].DismissNote != "known flake" {
		t.Errorf("with show_dismissed: %+v %+v", evs, c)
	}
	if n := rows(); n != 2 {
		t.Errorf("dismissing deleted a row: %d left", n)
	}

	if _, err := db.UndismissEvent(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if evs, c := shown(EventFilter{}); len(evs) != 2 || evs[1].Dismissed || evs[1].DismissNote != "" {
		t.Errorf("after restore: %+v %+v", evs, c)
	}

	// Muting the Job failed signature hides its event instead.
	if _, err := w.ExecContext(ctx, `UPDATE signatures SET muted = 1, muted_note = 'noise' WHERE id = 11`); err != nil {
		t.Fatal(err)
	}
	evs, c = shown(EventFilter{})
	if len(evs) != 1 || evs[0].ID != 1 || c.HiddenMuted != 1 || c.HiddenDismissed != 0 {
		t.Errorf("after mute: %d events %+v", len(evs), c)
	}
	if evs, _ := shown(EventFilter{ShowMuted: true}); len(evs) != 2 || !evs[1].Muted {
		t.Errorf("with show_muted: %+v", evs)
	}
	if _, err := w.ExecContext(ctx, `UPDATE signatures SET muted = 0 WHERE id = 11`); err != nil {
		t.Fatal(err)
	}
	if evs, c := shown(EventFilter{}); len(evs) != 2 || c != (EventCounts{}) {
		t.Errorf("after unmute: %d events %+v", len(evs), c)
	}
	if n := rows(); n != 2 {
		t.Errorf("events table changed size: %d", n)
	}

	if _, err := db.DismissEvent(ctx, 99, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("dismissing an unknown event = %v, want ErrNotFound", err)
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
