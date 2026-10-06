package store

import (
	"context"
	"strings"
)

// The reports and events behind an analysis tile (task 12.5). The tiles
// on the analysis page add up the submissions' event counters (Summary);
// a tile opens this list, which reads the events themselves under the same
// filter. The counters count every event of their kind, whether the admin
// dismissed it or its signature is muted, so the list does too: its totals
// are the tile's numbers.

// TileKinds is the event kinds a tile counts, the grouping the counters
// use (analyze's result, recountEvents): the crash tiles count ANRs too.
// An unknown tile is nil.
func TileKinds(tile string) []string {
	switch tile {
	case "crash":
		return []string{"crash", "anr"}
	case "error":
		return []string{"error"}
	case "exception":
		return []string{"exception"}
	}
	return nil
}

// DrillQuery is one page of the list: which kinds of event, which reports
// and how many of each report's events to carry.
type DrillQuery struct {
	Kinds     []string // event kinds; TileKinds gives a tile's
	Limit     int      // reports on the page, default 20
	Offset    int      // reports skipped
	PerReport int      // events carried per report, default 25
}

// DrillReport is one report on the list and its first events of the kinds,
// in line order. Count is every one it has, shown or not, and ByKind the
// same split by kind ("crash" 2, "anr" 1).
type DrillReport struct {
	Submission *Submission
	Events     []Event
	Count      int
	ByKind     map[string]int
}

// DrillPage is a page of reports with the totals over every page: how
// many reports have an event of the kinds, and how many events they have.
type DrillPage struct {
	Reports     []DrillReport
	ReportTotal int64
	EventTotal  int64
}

// DrillDown lists the parsed reports the filter selects that hold an event
// of the query's kinds, newest upload first, each with its first events.
// The filter's ShowMuted changes nothing here, as it changes nothing in
// Summary.
func (d *DB) DrillDown(ctx context.Context, f AnalysisFilter, q DrillQuery) (DrillPage, error) {
	var out DrillPage
	if len(q.Kinds) == 0 {
		return out, nil
	}
	limit, per := q.Limit, q.PerReport
	if limit <= 0 {
		limit = 20
	}
	if per <= 0 {
		per = 25
	}
	kinds := "e.kind IN (?" + strings.Repeat(",?", len(q.Kinds)-1) + ")"
	kindArgs := make([]any, 0, len(q.Kinds))
	for _, k := range q.Kinds {
		kindArgs = append(kindArgs, k)
	}
	pred, subArgs := f.where("s")
	from := ` FROM events e JOIN submissions s ON s.id = e.submission_id
		WHERE s.parse_status = 'ready' AND ` + kinds + pred
	args := append(append([]any{}, kindArgs...), subArgs...)

	if err := d.r.QueryRowContext(ctx, `SELECT COUNT(DISTINCT e.submission_id), COUNT(*)`+from, args...).
		Scan(&out.ReportTotal, &out.EventTotal); err != nil {
		return out, err
	}

	rows, err := d.r.QueryContext(ctx, `SELECT e.submission_id, COUNT(*)`+from+`
		GROUP BY e.submission_id ORDER BY MAX(s.uploaded_at) DESC, e.submission_id DESC LIMIT ? OFFSET ?`,
		append(args, limit, max(q.Offset, 0))...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var r DrillReport
		var id string
		if err := rows.Scan(&id, &r.Count); err != nil {
			rows.Close()
			return out, err
		}
		r.Submission = &Submission{ID: id}
		out.Reports = append(out.Reports, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	for i := range out.Reports {
		r := &out.Reports[i]
		sub, err := d.GetSubmission(ctx, r.Submission.ID)
		if err != nil {
			return out, err
		}
		r.Submission = sub
		if r.Events, err = d.drillEvents(ctx, sub.ID, kinds, kindArgs, per); err != nil {
			return out, err
		}
		if r.ByKind, err = d.drillKinds(ctx, sub.ID, kinds, kindArgs); err != nil {
			return out, err
		}
	}
	return out, nil
}

// drillKinds counts one report's events of the kinds, kind by kind.
func (d *DB) drillKinds(ctx context.Context, id, kinds string, kindArgs []any) (map[string]int, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT e.kind, COUNT(*) FROM events e
		WHERE e.submission_id = ? AND `+kinds+` GROUP BY e.kind`, append([]any{id}, kindArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// drillEvents is one report's first events of the kinds, in line order,
// with their rule's name and their signature's mute flag.
func (d *DB) drillEvents(ctx context.Context, id, kinds string, kindArgs []any, limit int) ([]Event, error) {
	args := append(append([]any{id}, kindArgs...), limit)
	rows, err := d.r.QueryContext(ctx, `
		SELECT e.id, COALESCE(e.rule_id,0), COALESCE(r.name,''), e.kind, e.severity, e.section,
		       e.line_start, e.line_end, COALESCE(e.ts_ms,0), COALESCE(e.signature_id,0), e.summary,
		       e.dismissed, COALESCE(e.dismiss_note,''), COALESCE(g.muted,0)
		FROM events e
		LEFT JOIN rules r ON r.id = e.rule_id
		LEFT JOIN signatures g ON g.id = e.signature_id
		WHERE e.submission_id = ? AND `+kinds+`
		ORDER BY e.section, e.line_start, e.id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var dismissed, muted int
		if err := rows.Scan(&e.ID, &e.RuleID, &e.RuleName, &e.Kind, &e.Severity, &e.Section,
			&e.LineStart, &e.LineEnd, &e.TSMs, &e.SignatureID, &e.Summary, &dismissed, &e.DismissNote, &muted); err != nil {
			return nil, err
		}
		e.Dismissed, e.Muted = dismissed != 0, muted != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// OSPlatforms is the platforms whose parsed reports carry an OS version,
// in name order. The analysis filter names a bare version ("13") and the
// Submissions list names it with its platform ("Android 13"), so the
// Submissions tile asks which platform the version belongs to.
func (d *DB) OSPlatforms(ctx context.Context, version string) ([]string, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT DISTINCT platform FROM submissions
		WHERE parse_status = 'ready' AND os_version = ? ORDER BY platform`, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
