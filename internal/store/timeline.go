package store

import "context"

// TimelineRow is the minimal shape the timeline needs from one
// submission (§12): its upload instant, its content span, and its worst
// severity. The timeline is computed from these rows alone — never from
// the raw logs.
type TimelineRow struct {
	ID           string
	UploadedAt   int64
	ContentStart int64 // ms, 0 = no span (failed or spanless)
	ContentEnd   int64
	Severity     string // "" = clean
}

// TimelineRows returns every submission's timeline shape, newest first,
// leaving out the message-only reports, which have no log (task 13.4).
// The window and the bucketing are the web layer's job because they
// depend on the viewer's timezone; the store just hands over the rows.
func (d *DB) TimelineRows(ctx context.Context) ([]TimelineRow, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT id, uploaded_at, COALESCE(content_start,0), COALESCE(content_end,0), COALESCE(worst_severity,'')
		FROM submissions WHERE `+kindPred("")+` ORDER BY uploaded_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TimelineRow
	for rows.Next() {
		var r TimelineRow
		if err := rows.Scan(&r.ID, &r.UploadedAt, &r.ContentStart, &r.ContentEnd, &r.Severity); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
