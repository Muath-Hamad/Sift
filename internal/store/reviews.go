package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Who has seen and reviewed a report (task 11.5, migration 0012). Names
// are what readers gave their sessions; they live only in DATA_DIR.

// The review states. A report with no review row is new.
const (
	ReviewReviewing = "reviewing"
	ReviewReviewed  = "reviewed"
)

// Review is a report's review: in review or reviewed, by whom, when, and
// the reviewer's note.
type Review struct {
	State string
	Name  string
	Note  string
	At    int64 // ms
}

// View is one reader's visits to a report: the first and the latest.
type View struct {
	Name    string
	FirstAt int64 // ms
	LastAt  int64 // ms
}

// RecordView notes that name opened the report at the time given; a
// later visit moves the latest, never the first.
func (d *DB) RecordView(ctx context.Context, id, name string, at int64) error {
	_, err := d.w.ExecContext(ctx, `INSERT INTO report_views (submission_id, name, first_at, last_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (submission_id, name) DO UPDATE SET last_at = MAX(last_at, excluded.last_at)`, id, name, at, at)
	return err
}

// ViewsFor lists who has opened the report, the latest visit first.
func (d *DB) ViewsFor(ctx context.Context, id string) ([]View, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT name, first_at, last_at FROM report_views WHERE submission_id = ? ORDER BY last_at DESC, name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []View
	for rows.Next() {
		var v View
		if err := rows.Scan(&v.Name, &v.FirstAt, &v.LastAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SetReview puts the report in review or marks it reviewed, under name.
func (d *DB) SetReview(ctx context.Context, id, state, name, note string, at int64) error {
	if state != ReviewReviewing && state != ReviewReviewed {
		return fmt.Errorf("a review is %q or %q, not %q", ReviewReviewing, ReviewReviewed, state)
	}
	res, err := d.w.ExecContext(ctx, `INSERT INTO reviews (submission_id, state, name, note, at)
		SELECT id, ?, ?, NULLIF(?, ''), ? FROM submissions WHERE id = ?
		ON CONFLICT (submission_id) DO UPDATE SET state = excluded.state, name = excluded.name, note = excluded.note, at = excluded.at`,
		state, name, note, at, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearReview makes the report new again.
func (d *DB) ClearReview(ctx context.Context, id string) error {
	_, err := d.w.ExecContext(ctx, `DELETE FROM reviews WHERE submission_id = ?`, id)
	return err
}

// ReviewFor is the report's review, or nil when it is new.
func (d *DB) ReviewFor(ctx context.Context, id string) (*Review, error) {
	var r Review
	var note sql.NullString
	err := d.r.QueryRowContext(ctx, `SELECT state, name, note, at FROM reviews WHERE submission_id = ?`, id).Scan(&r.State, &r.Name, &note, &r.At)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Note = note.String
	return &r, nil
}

// fillReviews attaches each listed report's review.
func (d *DB) fillReviews(ctx context.Context, rows []*Submission) error {
	if len(rows) == 0 {
		return nil
	}
	byID := make(map[string]*Submission, len(rows))
	ph := make([]string, len(rows))
	args := make([]any, len(rows))
	for i, s := range rows {
		byID[s.ID] = s
		ph[i] = "?"
		args[i] = s.ID
	}
	q, err := d.r.QueryContext(ctx, `SELECT submission_id, state, name, note, at FROM reviews WHERE submission_id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return err
	}
	defer q.Close()
	for q.Next() {
		var id string
		var r Review
		var note sql.NullString
		if err := q.Scan(&id, &r.State, &r.Name, &note, &r.At); err != nil {
			return err
		}
		r.Note = note.String
		if s := byID[id]; s != nil {
			s.Review = &r
		}
	}
	return q.Err()
}

// newToPred is a report new to a reader (11.13), with the reader's name
// three times: never opened by them, or its review changed by someone
// else after they last opened it.
const newToPred = `(NOT EXISTS (SELECT 1 FROM report_views v WHERE v.submission_id = submissions.id AND v.name = ?)
	OR EXISTS (SELECT 1 FROM report_views v JOIN reviews r ON r.submission_id = v.submission_id
		WHERE v.submission_id = submissions.id AND v.name = ? AND r.at > v.last_at AND r.name <> ?))`

// fillNew marks the rows new to name (11.13): "unopened" when they never
// opened it, "changed" when someone else changed its review since they
// last did. It reads the reviews fillReviews put on the rows.
func (d *DB) fillNew(ctx context.Context, rows []*Submission, name string) error {
	if len(rows) == 0 {
		return nil
	}
	ph := make([]string, len(rows))
	args := make([]any, 0, len(rows)+1)
	args = append(args, name)
	for i, s := range rows {
		ph[i] = "?"
		args = append(args, s.ID)
	}
	q, err := d.r.QueryContext(ctx, `SELECT submission_id, last_at FROM report_views WHERE name = ? AND submission_id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return err
	}
	defer q.Close()
	last := make(map[string]int64, len(rows))
	for q.Next() {
		var id string
		var at int64
		if err := q.Scan(&id, &at); err != nil {
			return err
		}
		last[id] = at
	}
	if err := q.Err(); err != nil {
		return err
	}
	for _, s := range rows {
		at, seen := last[s.ID]
		switch {
		case !seen:
			s.New = "unopened"
		case s.Review != nil && s.Review.At > at && s.Review.Name != name:
			s.New = "changed"
		}
	}
	return nil
}

// CountNew is how many reports are new to name (11.13), under no filter
// but the list's default kind: message-only reports are not counted (13.4).
func (d *DB) CountNew(ctx context.Context, name string) (int, error) {
	var n int
	err := d.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM submissions WHERE `+kindPred("")+` AND `+newToPred, name, name, name).Scan(&n)
	return n, err
}
