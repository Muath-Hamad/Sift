package store

import "context"

// RecentSubmissions returns the newest submissions first. The filtered,
// paginated list is task 3.1; this feeds the bridge on the home page.
func (d *DB) RecentSubmissions(ctx context.Context, limit int) ([]Submission, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT `+submissionCols+` FROM submissions ORDER BY uploaded_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Submission
	for rows.Next() {
		s, err := scanSubmission(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}
