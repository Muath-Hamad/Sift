package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// The reads below keep the submission page and the viewer bounded however
// many events a log carries (task 8.19): a tally instead of a list for the
// counts, a keyset page for the lists, and a line-range read for the
// gutter. EventsFor stays for callers that need every row (rescans, tests).

// EventTally is how many of a submission's events fall in each of the four
// visibility classes of §8.5. Every count any view shows derives from it.
type EventTally struct {
	Plain     int // neither dismissed nor on a muted signature
	Dismissed int // dismissed, on a signature that is not muted
	Muted     int // on a muted signature, not dismissed
	Both      int // dismissed and on a muted signature
}

// Hidden is what the filter leaves out, counted the way EventsFor counts
// it: an event hidden by both reasons counts once, as dismissed, when
// dismissed events are hidden; as muted when only muted ones are.
func (t EventTally) Hidden(f EventFilter) EventCounts {
	var c EventCounts
	if !f.ShowDismissed {
		c.HiddenDismissed = t.Dismissed + t.Both
	}
	if !f.ShowMuted {
		c.HiddenMuted = t.Muted
		if f.ShowDismissed {
			c.HiddenMuted += t.Both
		}
	}
	return c
}

// Shown is what the filter reveals beyond the default view: dismissed
// events (muted or not) and events on muted signatures that are not
// dismissed.
func (t EventTally) Shown(f EventFilter) (dismissed, muted int) {
	if f.ShowDismissed {
		dismissed = t.Dismissed
		if f.ShowMuted {
			dismissed += t.Both
		}
	}
	if f.ShowMuted {
		muted = t.Muted
	}
	return dismissed, muted
}

// Listed is how many events the filter's list holds in all.
func (t EventTally) Listed(f EventFilter) int {
	d, m := t.Shown(f)
	return t.Plain + d + m
}

// EventTallyFor counts a submission's events by visibility class in one
// aggregate read.
func (d *DB) EventTallyFor(ctx context.Context, id string) (EventTally, error) {
	return d.EventTallyLines(ctx, id, 0, 0)
}

// EventTallyLines is EventTallyFor over the events that start on lines
// from to to, both included: one log of a report that joined several
// (13.2). A to of 0 counts every event.
func (d *DB) EventTallyLines(ctx context.Context, id string, from, to int64) (EventTally, error) {
	var t EventTally
	rows, err := d.r.QueryContext(ctx, `
		SELECT e.dismissed <> 0, COALESCE(g.muted,0) <> 0, COUNT(*)
		FROM events e
		LEFT JOIN signatures g ON g.id = e.signature_id
		WHERE e.submission_id = ?`+linesSQL(from, to)+`
		GROUP BY 1, 2`, id)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var dismissed, muted bool
		var n int
		if err := rows.Scan(&dismissed, &muted, &n); err != nil {
			return t, err
		}
		switch {
		case dismissed && muted:
			t.Both += n
		case dismissed:
			t.Dismissed += n
		case muted:
			t.Muted += n
		default:
			t.Plain += n
		}
	}
	return t, rows.Err()
}

// EventCursor marks a place in a submission's event list, which is ordered
// by (line_start, id). The zero value is the start of the list.
type EventCursor struct {
	Line int64
	ID   int64
}

// After is the cursor that continues a list past e.
func (e Event) After() EventCursor { return EventCursor{Line: e.LineStart, ID: e.ID} }

const eventColumns = `e.id, COALESCE(e.rule_id,0), COALESCE(r.name,''), e.kind, e.severity, e.section,
		       e.line_start, e.line_end, COALESCE(e.ts_ms,0), COALESCE(e.signature_id,0), e.summary,
		       e.dismissed, COALESCE(e.dismiss_note,''), COALESCE(g.muted,0)`

const eventJoins = `FROM events e
		LEFT JOIN rules r ON r.id = e.rule_id
		LEFT JOIN signatures g ON g.id = e.signature_id`

func scanEvents(rows *sql.Rows) ([]Event, error) {
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var dismissed, muted int
		if err := rows.Scan(&e.ID, &e.RuleID, &e.RuleName, &e.Kind, &e.Severity, &e.Section,
			&e.LineStart, &e.LineEnd, &e.TSMs, &e.SignatureID, &e.Summary, &dismissed, &e.DismissNote, &muted); err != nil {
			return nil, err
		}
		e.Dismissed = dismissed != 0
		e.Muted = muted != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// filterSQL is the WHERE fragment for f. The default view's dismissed = 0
// is written as an equality so the planner can walk ix_ev_sub in order.
func filterSQL(f EventFilter) string {
	var b strings.Builder
	if !f.ShowDismissed {
		b.WriteString(" AND e.dismissed = 0")
	}
	if !f.ShowMuted {
		b.WriteString(" AND COALESCE(g.muted,0) = 0")
	}
	b.WriteString(linesSQL(f.FromLine, f.ToLine))
	return b.String()
}

// linesSQL is the WHERE fragment for the events that start on lines from
// to to, empty for a to of 0. The bounds are numbers, so they are written
// into the statement.
func linesSQL(from, to int64) string {
	if to <= 0 {
		return ""
	}
	return fmt.Sprintf(" AND e.line_start BETWEEN %d AND %d", from, to)
}

// EventsPage returns up to limit of a submission's events under f, in line
// order, starting after the cursor. A dismissal between two pages cannot
// make the next page skip or repeat a row, because the cursor names a row
// rather than a position.
func (d *DB) EventsPage(ctx context.Context, id string, f EventFilter, after EventCursor, limit int) ([]Event, error) {
	if limit < 1 {
		limit = 1
	}
	rows, err := d.r.QueryContext(ctx, `SELECT `+eventColumns+` `+eventJoins+`
		WHERE e.submission_id = ? AND (e.line_start, e.id) > (?, ?)`+filterSQL(f)+`
		ORDER BY e.line_start, e.id
		LIMIT ?`, id, after.Line, after.ID, limit)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// EventByID returns one event, with ErrNotFound when there is none.
func (d *DB) EventByID(ctx context.Context, id int64) (Event, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT `+eventColumns+` `+eventJoins+` WHERE e.id = ?`, id)
	if err != nil {
		return Event{}, err
	}
	evs, err := scanEvents(rows)
	if err != nil {
		return Event{}, err
	}
	if len(evs) == 0 {
		return Event{}, ErrNotFound
	}
	return evs[0], nil
}

// GutterSpan is how far past its first line an event marks the gutter. An
// event longer than this marks only its first GutterSpan lines, which is
// also what bounds the line-range read below: an event that starts more
// than GutterSpan lines before a window cannot mark any line in it.
const GutterSpan = 10_000

// gutterQuery is EventsInLines' read; its ORDER BY follows ix_ev_lines so
// the planner walks that index instead of sorting.
const gutterQuery = `SELECT ` + eventColumns + ` ` + eventJoins + `
		WHERE e.submission_id = ? AND e.section = ? AND e.dismissed = 0
		  AND e.line_start BETWEEN ? AND ? AND e.line_end >= ?
		  AND COALESCE(g.muted,0) = 0
		ORDER BY e.line_start, e.line_end, e.id`

// EventsInLines returns the events of one log stream that the default view
// shows (§8.5) and that mark at least one line in [from, to], in line
// order. It walks ix_ev_lines, so its cost follows the window, not the
// submission.
func (d *DB) EventsInLines(ctx context.Context, id string, section int, from, to int64) ([]Event, error) {
	if to < from {
		return nil, nil
	}
	rows, err := d.r.QueryContext(ctx, gutterQuery, id, section, from-GutterSpan+1, to, from)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// NextEventLine is the first line of the nearest event the default view
// shows in one log stream, after line (dir > 0) or before it (dir < 0),
// wrapping round at either end. ok is false when the stream has no event
// on a line at all (whole-section events have no line and are skipped).
// from and to bound the stream's lines, both included, and a to of 0
// takes all of them: one log of several wraps round within itself (13.2).
func (d *DB) NextEventLine(ctx context.Context, id string, section int, line int64, dir int, from, to int64) (next int64, ok bool, err error) {
	q := func(cond, order string, arg int64) (int64, bool, error) {
		var n int64
		err := d.r.QueryRowContext(ctx, `SELECT e.line_start FROM events e
			LEFT JOIN signatures g ON g.id = e.signature_id
			WHERE e.submission_id = ? AND e.section = ? AND e.dismissed = 0
			  AND e.line_start > 0 AND `+cond+` AND COALESCE(g.muted,0) = 0`+linesSQL(from, to)+`
			ORDER BY e.line_start `+order+` LIMIT 1`, id, section, arg).Scan(&n)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, nil
		}
		return n, err == nil, err
	}
	if dir >= 0 {
		if n, ok, err := q("e.line_start > ?", "ASC", line); err != nil || ok {
			return n, ok, err
		}
		return q("e.line_start > ?", "ASC", 0)
	}
	if n, ok, err := q("e.line_start < ?", "DESC", line); err != nil || ok {
		return n, ok, err
	}
	return q("e.line_start > ?", "DESC", 0)
}
