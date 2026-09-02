package store

import (
	"context"
	"database/sql"
	"errors"
)

// Event is one detected problem on a submission, with its rule's name
// joined in for display.
type Event struct {
	ID          int64
	RuleID      int64
	RuleName    string
	Kind        string
	Severity    string
	Section     int
	LineStart   int64
	LineEnd     int64
	TSMs        int64
	SignatureID int64
	Summary     string
	Dismissed   bool
	DismissNote string
}

// EventsFor returns a submission's events in line order. Dismissed events
// are included only when includeDismissed is set; DismissedCount says how
// many were left out so the UI can offer to show them.
func (d *DB) EventsFor(ctx context.Context, id string, includeDismissed bool) (events []Event, dismissedCount int, err error) {
	rows, err := d.r.QueryContext(ctx, `
		SELECT e.id, COALESCE(e.rule_id,0), COALESCE(r.name,''), e.kind, e.severity, e.section,
		       e.line_start, e.line_end, COALESCE(e.ts_ms,0), COALESCE(e.signature_id,0), e.summary,
		       e.dismissed, COALESCE(e.dismiss_note,'')
		FROM events e LEFT JOIN rules r ON r.id = e.rule_id
		WHERE e.submission_id = ?
		ORDER BY e.line_start, e.id`, id)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Event
		var dismissed int
		if err := rows.Scan(&e.ID, &e.RuleID, &e.RuleName, &e.Kind, &e.Severity, &e.Section,
			&e.LineStart, &e.LineEnd, &e.TSMs, &e.SignatureID, &e.Summary, &dismissed, &e.DismissNote); err != nil {
			return nil, 0, err
		}
		e.Dismissed = dismissed != 0
		if e.Dismissed && !includeDismissed {
			dismissedCount++
			continue
		}
		events = append(events, e)
	}
	return events, dismissedCount, rows.Err()
}

// DeleteSubmission removes the row; child rows cascade. It returns
// ErrNotFound when nothing was deleted. Files on disk are the caller's
// job (files.Dir.Remove), done after the row is gone so a crash between
// the two leaves an orphan directory rather than a dangling row.
func (d *DB) DeleteSubmission(ctx context.Context, id string) error {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	// give back this submission's share of the global signature counts
	// before the cascade removes its occurrences (5.2 acceptance)
	if err := clearAnalysis(ctx, tx, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM submissions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// SubmissionStatus is the cheap read the polling fragment uses.
func (d *DB) SubmissionStatus(ctx context.Context, id string) (status, parseError string, err error) {
	err = d.r.QueryRowContext(ctx, `SELECT parse_status, COALESCE(parse_error,'') FROM submissions WHERE id = ?`, id).Scan(&status, &parseError)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return status, parseError, err
}
