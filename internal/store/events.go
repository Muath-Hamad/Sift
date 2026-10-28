package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Event is one detected problem on a submission, with its rule's name
// joined in for display and its signature's mute flag.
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
	Muted       bool // this event's signature is muted (§8.5)
}

// EventFilter chooses which of the two normally-hidden kinds of event a
// list includes. The zero value is the default view: no event the admin
// dismissed, and none belonging to a muted signature (§8.5).
type EventFilter struct {
	ShowDismissed bool
	ShowMuted     bool

	// FromLine and ToLine keep the events that start on these file lines,
	// both included: one log of a report that joined several, its tab in
	// the viewer (13.2). A ToLine of 0 keeps every event, a whole-section
	// one too; a range leaves those out, as they name no log.
	FromLine, ToLine int64
}

// AllEvents hides nothing — for rescans, tests and anything that has to
// see every row.
var AllEvents = EventFilter{ShowDismissed: true, ShowMuted: true}

// EventCounts says how many events a filter left out, so a list can offer
// "2 dismissed events hidden — Show". An event that is both dismissed and
// muted counts once, as dismissed: dismissal is the admin's explicit call
// on that one event.
type EventCounts struct {
	HiddenDismissed int
	HiddenMuted     int
}

// EventsFor returns a submission's events in line order, filtered by f.
func (d *DB) EventsFor(ctx context.Context, id string, f EventFilter) (events []Event, counts EventCounts, err error) {
	rows, err := d.r.QueryContext(ctx, `
		SELECT e.id, COALESCE(e.rule_id,0), COALESCE(r.name,''), e.kind, e.severity, e.section,
		       e.line_start, e.line_end, COALESCE(e.ts_ms,0), COALESCE(e.signature_id,0), e.summary,
		       e.dismissed, COALESCE(e.dismiss_note,''), COALESCE(g.muted,0)
		FROM events e
		LEFT JOIN rules r ON r.id = e.rule_id
		LEFT JOIN signatures g ON g.id = e.signature_id
		WHERE e.submission_id = ?
		ORDER BY e.line_start, e.id`, id)
	if err != nil {
		return nil, counts, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Event
		var dismissed, muted int
		if err := rows.Scan(&e.ID, &e.RuleID, &e.RuleName, &e.Kind, &e.Severity, &e.Section,
			&e.LineStart, &e.LineEnd, &e.TSMs, &e.SignatureID, &e.Summary, &dismissed, &e.DismissNote, &muted); err != nil {
			return nil, counts, err
		}
		e.Dismissed = dismissed != 0
		e.Muted = muted != 0
		switch {
		case e.Dismissed && !f.ShowDismissed:
			counts.HiddenDismissed++
			continue
		case e.Muted && !f.ShowMuted:
			counts.HiddenMuted++
			continue
		}
		events = append(events, e)
	}
	return events, counts, rows.Err()
}

// DismissEvent hides one event and records why. The note may be empty.
// It returns the event's submission id so the caller can re-render that
// submission's list, and ErrNotFound when there is no such event.
func (d *DB) DismissEvent(ctx context.Context, id int64, note string) (submissionID string, err error) {
	return d.setDismissed(ctx, id, true, note)
}

// UndismissEvent restores a dismissed event and drops its note.
func (d *DB) UndismissEvent(ctx context.Context, id int64) (submissionID string, err error) {
	return d.setDismissed(ctx, id, false, "")
}

// setDismissed flips events.dismissed. Nothing is ever deleted (§8.5), so
// this is a plain UPDATE; the read of submission_id shares the write
// transaction so a concurrent delete cannot leave the caller pointing at
// a submission that no longer exists.
func (d *DB) setDismissed(ctx context.Context, id int64, dismissed bool, note string) (string, error) {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback() //nolint:errcheck
	var sub string
	err = tx.QueryRowContext(ctx, `SELECT submission_id FROM events WHERE id = ?`, id).Scan(&sub)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	var noteArg any
	if dismissed && note != "" {
		noteArg = note
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE events SET dismissed = ?, dismiss_note = ? WHERE id = ?`,
		boolInt(dismissed), noteArg, id); err != nil {
		return "", err
	}
	return sub, tx.Commit()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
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

// ReclaimSpace gives the disk back after large deletes (task 8.12, c11).
// SQLite keeps the pages a delete frees for its own reuse, so the file
// never shrinks; when more than a quarter of it (and at least 4 MB) is
// free pages, Reclaim rewrites it compactly. It needs up to the database's
// size again in free disk while it runs. Startup calls it once the
// listener is up (task 9.9): reads go on through the read pool, and
// writes queue behind the single write connection until the VACUUM ends,
// so above ReclaimMaxBytes the moment is the operator's — it returns
// ErrTooLargeToReclaim, and `sift -reclaim` runs Reclaim on request. It
// reports whether it ran.
func (d *DB) ReclaimSpace(ctx context.Context) (bool, error) {
	size, free, err := d.spaceUse(ctx)
	if err != nil {
		return false, err
	}
	if free*4 < size || free < reclaimMinBytes {
		return false, nil
	}
	if size > ReclaimMaxBytes {
		return false, fmt.Errorf("the database is %s with %s free, %w", MB(size), MB(free), ErrTooLargeToReclaim)
	}
	return true, d.Reclaim(ctx)
}

// Reclaim runs the VACUUM whatever the free-page count. It says what it
// is about to do first — the database's size and how much of it is free
// — so an operator watching the log knows why nothing else happens for a
// while, then reports the size it reached and how long it took.
func (d *DB) Reclaim(ctx context.Context) error {
	size, free, err := d.spaceUse(ctx)
	if err != nil {
		return err
	}
	slog.Info("reclaiming free space in the database", "path", d.Path, "size", MB(size), "free", MB(free))
	start := time.Now()
	if _, err := d.w.ExecContext(ctx, `VACUUM`); err != nil {
		return err
	}
	after, _, err := d.spaceUse(ctx)
	if err != nil {
		return err
	}
	slog.Info("reclaimed free space in the database", "path", d.Path, "size", MB(after), "freed", MB(size-after), "took", time.Since(start).Round(time.Millisecond).String())
	return nil
}

// spaceUse is the database's size and how much of it is free pages, in
// bytes.
func (d *DB) spaceUse(ctx context.Context) (size, free int64, err error) {
	var pages, freePages, pageSize int64
	if err := d.w.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return 0, 0, err
	}
	if err := d.w.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&freePages); err != nil {
		return 0, 0, err
	}
	if err := d.w.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err != nil {
		return 0, 0, err
	}
	return pages * pageSize, freePages * pageSize, nil
}

// MB prints a byte count in decimal megabytes, the unit the README and
// `make size` use.
func MB(n int64) string {
	return fmt.Sprintf("%d MB", (n+500_000)/1_000_000)
}

// reclaimMinBytes is the least free space worth a VACUUM; a variable so a
// test can reclaim a small database.
var reclaimMinBytes int64 = 4 << 20

// ReclaimMaxBytes bounds the database startup reclaims on its own. A
// VACUUM rewrites the live pages, and writes wait for it: the slowest
// rate seen in acceptance was 84 MB in 14 s, which puts a 512 MB file at
// about a minute and a half of held uploads — long enough that the
// operator should pick the moment (README, "Reclaim space"). A variable
// so a test can lower it.
var ReclaimMaxBytes int64 = 512 << 20

// ErrTooLargeToReclaim is ReclaimSpace's answer above ReclaimMaxBytes.
var ErrTooLargeToReclaim = errors.New("too large to reclaim at startup")

// SubmissionStatus is the cheap read the polling fragment uses.
func (d *DB) SubmissionStatus(ctx context.Context, id string) (status, parseError string, err error) {
	err = d.r.QueryRowContext(ctx, `SELECT parse_status, COALESCE(parse_error,'') FROM submissions WHERE id = ?`, id).Scan(&status, &parseError)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return status, parseError, err
}
