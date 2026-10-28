package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// seedEventClasses gives 01SUB one event of each visibility class (§8.5)
// plus a logcat event and a whole-section one:
//
//	id 1  line 10-12  plain
//	id 2  line 20     dismissed
//	id 3  line 30-34  on muted signature 12
//	id 4  line 40     dismissed and on muted signature 12
//	id 5  line 50     plain, logcat
//	id 6  line 0      plain, whole section
func seedEventClasses(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seedSubmission(t, db)
	w := db.Writer()
	if _, err := w.ExecContext(ctx, `INSERT INTO signatures (id, hash, section, level, tag, normalized, sample, muted) VALUES
		(11, 'h1', 0, 'W', 'A', 'a', 'a', 0), (12, 'h2', 0, 'W', 'B', 'b', 'b', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO events (id, submission_id, kind, severity, section, line_start, line_end, signature_id, summary, dismissed) VALUES
		(1, '01SUB', 'error', 'medium', 0, 10, 12, 11, 'one', 0),
		(2, '01SUB', 'error', 'low', 0, 20, 20, 11, 'two', 1),
		(3, '01SUB', 'error', 'high', 0, 30, 34, 12, 'three', 0),
		(4, '01SUB', 'error', 'low', 0, 40, 40, 12, 'four', 1),
		(5, '01SUB', 'error', 'low', 1, 50, 50, NULL, 'five', 0),
		(6, '01SUB', 'blocked', 'high', 0, 0, 0, NULL, 'six', 0)`); err != nil {
		t.Fatal(err)
	}
}

// TestEventTallyAgreesWithEventsFor: every count derived from the tally
// equals what EventsFor finds by walking every row, under all four
// filters, so the bounded page can show the numbers the full list did.
func TestEventTallyAgreesWithEventsFor(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	seedEventClasses(t, db)
	tally, err := db.EventTallyFor(ctx, "01SUB")
	if err != nil {
		t.Fatal(err)
	}
	if tally != (EventTally{Plain: 3, Dismissed: 1, Muted: 1, Both: 1}) {
		t.Fatalf("tally = %+v", tally)
	}
	for _, f := range []EventFilter{{}, {ShowDismissed: true}, {ShowMuted: true}, AllEvents} {
		evs, counts, err := db.EventsFor(ctx, "01SUB", f)
		if err != nil {
			t.Fatal(err)
		}
		if got := tally.Hidden(f); got != counts {
			t.Errorf("%+v: Hidden = %+v, EventsFor = %+v", f, got, counts)
		}
		var d, m int
		for _, e := range evs {
			switch {
			case e.Dismissed:
				d++
			case e.Muted:
				m++
			}
		}
		if gd, gm := tally.Shown(f); gd != d || gm != m {
			t.Errorf("%+v: Shown = %d,%d, want %d,%d", f, gd, gm, d, m)
		}
		if tally.Listed(f) != len(evs) {
			t.Errorf("%+v: Listed = %d, want %d", f, tally.Listed(f), len(evs))
		}
		// the pages, walked to the end, are exactly EventsFor's list
		var paged []int64
		after := EventCursor{}
		for {
			page, err := db.EventsPage(ctx, "01SUB", f, after, 2)
			if err != nil {
				t.Fatal(err)
			}
			if len(page) == 0 {
				break
			}
			for _, e := range page {
				paged = append(paged, e.ID)
			}
			after = page[len(page)-1].After()
		}
		var want []int64
		for _, e := range evs {
			want = append(want, e.ID)
		}
		if fmt.Sprint(paged) != fmt.Sprint(want) {
			t.Errorf("%+v: pages = %v, want %v", f, paged, want)
		}
	}
	if empty, err := db.EventTallyFor(ctx, "nope"); err != nil || empty != (EventTally{}) {
		t.Errorf("tally of an unknown submission = %+v %v", empty, err)
	}
}

// TestEventsPageCursorSurvivesADismissal: a row dismissed on page one
// does not make page two skip the row after it.
func TestEventsPageCursorSurvivesADismissal(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	seedEventClasses(t, db)
	first, err := db.EventsPage(ctx, "01SUB", EventFilter{}, EventCursor{}, 2)
	if err != nil || len(first) != 2 || first[0].ID != 6 || first[1].ID != 1 {
		t.Fatalf("first page = %+v %v", first, err)
	}
	if _, err := db.DismissEvent(ctx, 1, ""); err != nil {
		t.Fatal(err)
	}
	next, err := db.EventsPage(ctx, "01SUB", EventFilter{}, first[1].After(), 2)
	if err != nil || len(next) != 1 || next[0].ID != 5 {
		t.Errorf("next page = %+v %v, want event 5", next, err)
	}
	if one, err := db.EventsPage(ctx, "01SUB", AllEvents, EventCursor{}, 0); err != nil || len(one) != 1 {
		t.Errorf("a limit under one still returns one row: %d %v", len(one), err)
	}
}

func TestEventByID(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	seedEventClasses(t, db)
	e, err := db.EventByID(ctx, 4)
	if err != nil || !e.Dismissed || !e.Muted || e.Summary != "four" || e.LineStart != 40 {
		t.Errorf("event 4 = %+v %v", e, err)
	}
	if _, err := db.EventByID(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown event = %v, want ErrNotFound", err)
	}
}

// TestEventsInLines: only default-view events of the asked stream that
// mark a line of the window come back.
func TestEventsInLines(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	seedEventClasses(t, db)
	ids := func(section int, from, to int64) string {
		t.Helper()
		evs, err := db.EventsInLines(ctx, "01SUB", section, from, to)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range evs {
			out = append(out, fmt.Sprint(e.ID))
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		section  int
		from, to int64
		want     string
	}{
		{0, 1, 100, "1"}, // 2 dismissed, 3 muted, 4 both, 6 whole-section: none marks a line
		{0, 12, 12, "1"}, // the last line of 10-12 still overlaps
		{0, 13, 100, ""}, // the window starts after event 1 ends
		{0, 0, 0, "6"},   // line 0 is where a whole-section event sits
		{1, 1, 100, "5"}, // the other stream
		{1, 51, 100, ""}, //
		{0, 100, 50, ""}, // an empty window
	} {
		if got := ids(c.section, c.from, c.to); got != c.want {
			t.Errorf("section %d lines %d-%d = %q, want %q", c.section, c.from, c.to, got, c.want)
		}
	}

	// an event longer than GutterSpan marks only its first GutterSpan lines
	if _, err := db.Writer().ExecContext(ctx, `INSERT INTO events (id, submission_id, kind, severity, section, line_start, line_end, summary) VALUES
		(7, '01SUB', 'blocked', 'high', 0, 1000, 50000, 'long')`); err != nil {
		t.Fatal(err)
	}
	if got := ids(0, 1000+GutterSpan-1, 1000+GutterSpan-1); got != "7" {
		t.Errorf("the last line a long event marks = %q, want 7", got)
	}
	if got := ids(0, 1000+GutterSpan, 1000+GutterSpan+10); got != "" {
		t.Errorf("past the span = %q, want nothing", got)
	}
}

// TestEventsInLinesUsesTheLineIndex keeps the gutter read from falling
// back to a scan of every event the submission has.
func TestEventsInLinesUsesTheLineIndex(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Reader().QueryContext(ctx, "EXPLAIN QUERY PLAN "+gutterQuery, "x", 0, 1, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if !strings.Contains(strings.Join(plan, "\n"), "ix_ev_lines") {
		t.Errorf("the gutter read does not use ix_ev_lines:\n%s", strings.Join(plan, "\n"))
	}
}

// TestNextEventLine walks ] and [ over the default view, wrapping round.
func TestNextEventLine(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	seedEventClasses(t, db)
	if _, err := db.Writer().ExecContext(ctx, `INSERT INTO events (id, submission_id, kind, severity, section, line_start, line_end, summary) VALUES
		(8, '01SUB', 'error', 'low', 0, 60, 60, 'eight')`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		line int64
		dir  int
		want int64
	}{
		{0, 1, 10}, {10, 1, 60}, {59, 1, 60}, {60, 1, 10}, // wraps to the first
		{60, -1, 10}, {11, -1, 10}, {10, -1, 60}, {5, -1, 60}, // wraps to the last
	} {
		got, ok, err := db.NextEventLine(ctx, "01SUB", 0, c.line, c.dir, 0, 0)
		if err != nil || !ok || got != c.want {
			t.Errorf("from %d dir %d = %d %v %v, want %d", c.line, c.dir, got, ok, err, c.want)
		}
	}
	if _, ok, err := db.NextEventLine(ctx, "01SUB", 2, 0, 1, 0, 0); ok || err != nil {
		t.Errorf("a stream with no events = %v %v", ok, err)
	}
	// one log of several (13.2): lines 40 to 70 show 45 and 60, and ] and
	// [ wrap round within them, never out to line 10
	if _, err := db.Writer().ExecContext(ctx, `INSERT INTO events (id, submission_id, kind, severity, section, line_start, line_end, summary) VALUES
		(9, '01SUB', 'error', 'low', 0, 45, 45, 'nine')`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		line int64
		dir  int
		want int64
	}{
		{0, 1, 45}, {45, 1, 60}, {60, 1, 45}, {45, -1, 60}, {50, -1, 45}, {90, -1, 60},
	} {
		got, ok, err := db.NextEventLine(ctx, "01SUB", 0, c.line, c.dir, 40, 70)
		if err != nil || !ok || got != c.want {
			t.Errorf("lines 40-70, from %d dir %d = %d %v %v, want %d", c.line, c.dir, got, ok, err, c.want)
		}
	}
	// lines 11 to 44 hold only events the default view hides
	if _, ok, err := db.NextEventLine(ctx, "01SUB", 0, 0, 1, 11, 44); ok || err != nil {
		t.Errorf("a range with no shown event = %v %v", ok, err)
	}
}

// TestEventsInALineRange: a line range narrows the tally and the pages
// alike, so the docked panel beside one log of several counts and lists
// that log's events (13.2), and a whole-section event, which names no
// log, stays out of every range.
func TestEventsInALineRange(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	seedEventClasses(t, db)
	for _, c := range []struct {
		from, to int64
		want     EventTally
	}{
		{15, 45, EventTally{Dismissed: 1, Muted: 1, Both: 1}},
		{10, 50, EventTally{Plain: 2, Dismissed: 1, Muted: 1, Both: 1}},
		{0, 0, EventTally{Plain: 3, Dismissed: 1, Muted: 1, Both: 1}},
		{61, 90, EventTally{}},
	} {
		tally, err := db.EventTallyLines(ctx, "01SUB", c.from, c.to)
		if err != nil || tally != c.want {
			t.Errorf("lines %d-%d: tally = %+v %v, want %+v", c.from, c.to, tally, err, c.want)
		}
		for _, f := range []EventFilter{{}, {ShowDismissed: true}, {ShowMuted: true}, AllEvents} {
			f.FromLine, f.ToLine = c.from, c.to
			page, err := db.EventsPage(ctx, "01SUB", f, EventCursor{}, 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(page) != tally.Listed(f) {
				t.Errorf("lines %d-%d %+v: page holds %d, the tally lists %d", c.from, c.to, f, len(page), tally.Listed(f))
			}
			for _, e := range page {
				if c.to > 0 && (e.LineStart < c.from || e.LineStart > c.to) {
					t.Errorf("lines %d-%d: event %d starts on line %d", c.from, c.to, e.ID, e.LineStart)
				}
			}
		}
	}
}
