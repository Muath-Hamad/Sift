package store

import (
	"context"
	"fmt"
	"strings"
)

// RecentSubmissions returns the newest submissions first.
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

// ListFilter is the submissions page's filter bar (§10 GET /submissions).
// Zero values mean "any". Mode says which time the From/To window applies
// to: "upload" (uploaded_at) or "content" (the log's own span overlaps).
type ListFilter struct {
	Mode     string
	From     int64 // ms, 0 = open
	To       int64 // ms, 0 = open
	Platform string
	Version  string
	OS       string // "Android 11" / "iOS 15.1", as the OS column shows it
	Device   string // "Google Pixel 4a", manufacturer and model
	Severity string // clean|low|medium|high|critical
	Reason   string // the Android feedback form's reason, exactly (10.2)
	Review   string // new|reviewing|reviewed (11.5)
	Reader   string // the reader's name: rows say whether they are new to them (11.13)
	NewOnly  bool   // only the rows new to Reader
	Kind     string // "" reports with a log, KindMessages the message-only ones, KindAll both (13.4)
	Query    string // LIKE over user_message and original_name
	Sort     Sort   // a SubmissionSorts key; the zero value is the newest upload first (12.4)
	Page     int    // 1-based
	PageSize int    // default 50
}

// The kinds of report the list tells apart (task 13.4): a report with a
// log is the default; a message-only one (StatusMessage) is shown on its
// own or with the rest.
const (
	KindMessages = "messages"
	KindAll      = "all"
)

// kindPred is the condition the list's kind adds; "" for KindAll.
func kindPred(kind string) string {
	switch kind {
	case KindAll:
		return ""
	case KindMessages:
		return `parse_status = '` + StatusMessage + `'`
	}
	return `parse_status <> '` + StatusMessage + `'`
}

// ListResult is one page of submissions plus the total the filter matches.
type ListResult struct {
	Rows     []*Submission
	Total    int
	Page     int
	PageSize int
}

// Offset is the 0-based index of the first row on this page.
func (r *ListResult) Offset() int { return (r.Page - 1) * r.PageSize }

// First and Last are the 1-based positions the page spans ("1–50 of 41").
func (r *ListResult) First() int { return r.Offset() + 1 }
func (r *ListResult) Last() int  { return r.Offset() + len(r.Rows) }

// HasMore is whether a next page exists.
func (r *ListResult) HasMore() bool { return r.Offset()+len(r.Rows) < r.Total }

// Pending is whether any row is still queued or parsing, so the list
// should poll.
func (r *ListResult) Pending() bool {
	for _, s := range r.Rows {
		if s.ParseStatus == "queued" || s.ParseStatus == "parsing" {
			return true
		}
	}
	return false
}

// ListSubmissions applies the filter and returns one page, sorted by
// f.Sort: the newest upload first unless it names a column (12.4).
func (d *DB) ListSubmissions(ctx context.Context, f ListFilter) (*ListResult, error) {
	if f.PageSize <= 0 {
		f.PageSize = 50
	}
	if f.Page <= 0 {
		f.Page = 1
	}
	var where []string
	var args []any
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	if f.From != 0 || f.To != 0 {
		if f.Mode == "content" {
			// a log contributes to every window its span overlaps (§12)
			if f.From != 0 {
				add(`content_end >= ?`, f.From)
			}
			if f.To != 0 {
				add(`content_start <= ?`, f.To)
			}
		} else {
			if f.From != 0 {
				add(`uploaded_at >= ?`, f.From)
			}
			if f.To != 0 {
				add(`uploaded_at <= ?`, f.To)
			}
		}
	}
	if f.Platform != "" {
		add(`platform = ?`, f.Platform)
	}
	if f.Version != "" {
		add(`app_version = ?`, f.Version)
	}
	if f.OS != "" {
		plat, ver := splitOS(f.OS)
		add(`platform = ? AND os_version = ?`, plat, ver)
	}
	if f.Device != "" {
		add(`TRIM(COALESCE(manufacturer,'') || ' ' || COALESCE(model,'')) = ?`, f.Device)
	}
	switch f.Severity {
	case "":
	case "clean":
		add(`worst_severity IS NULL AND parse_status = 'ready'`)
	default:
		add(`worst_severity = ?`, f.Severity)
	}
	if f.Reason != "" {
		add(`feedback_reason = ?`, f.Reason)
	}
	switch f.Review {
	case "":
	case "new":
		add(`NOT EXISTS (SELECT 1 FROM reviews r WHERE r.submission_id = submissions.id)`)
	default:
		add(`EXISTS (SELECT 1 FROM reviews r WHERE r.submission_id = submissions.id AND r.state = ?)`, f.Review)
	}
	if k := kindPred(f.Kind); k != "" {
		add(k)
	}
	if f.NewOnly && f.Reader != "" {
		add(newToPred, f.Reader, f.Reader, f.Reader)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + escapeLike(q) + "%"
		add(`(COALESCE(user_message,'') LIKE ? ESCAPE '\' OR original_name LIKE ? ESCAPE '\')`, like, like)
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}

	res := &ListResult{Page: f.Page, PageSize: f.PageSize}
	if err := d.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM submissions`+cond, args...).Scan(&res.Total); err != nil {
		return nil, fmt.Errorf("count submissions: %w", err)
	}
	pageArgs := append(append([]any{}, args...), f.PageSize, res.Offset())
	rows, err := d.r.QueryContext(ctx, `SELECT `+submissionCols+` FROM submissions`+cond+submissionOrder(f.Sort, "submissions.")+` LIMIT ? OFFSET ?`, pageArgs...)
	if err != nil {
		return nil, fmt.Errorf("list submissions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		s, err := scanSubmission(rows)
		if err != nil {
			return nil, err
		}
		res.Rows = append(res.Rows, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// each row's review (11.5), in one query for the page
	if err := d.fillReviews(ctx, res.Rows); err != nil {
		return nil, fmt.Errorf("list reviews: %w", err)
	}
	// and whether it is new to the reader (11.13), from those reviews
	if f.Reader != "" {
		if err := d.fillNew(ctx, res.Rows, f.Reader); err != nil {
			return nil, fmt.Errorf("list what is new: %w", err)
		}
	}
	return res, nil
}

// FilterOptions are the distinct values the filter bar's selects offer.
type FilterOptions struct {
	Versions []string
	OSes     []string // "Android 11", "iOS 15.1"
	Devices  []string // "Google Pixel 4a"
	Reasons  []string // the feedback form's reasons on file (10.2)
	Messages int      // the message-only reports on file (13.4)
}

// SubmissionFilterOptions lists what the parsed submissions actually
// contain, so the selects never offer a value with no rows.
func (d *DB) SubmissionFilterOptions(ctx context.Context) (*FilterOptions, error) {
	o := &FilterOptions{}
	var err error
	if o.Versions, err = d.strings(ctx, `SELECT DISTINCT app_version FROM submissions WHERE app_version IS NOT NULL ORDER BY app_version DESC`); err != nil {
		return nil, err
	}
	if o.OSes, err = d.strings(ctx, `SELECT DISTINCT CASE platform WHEN 'ios' THEN 'iOS ' ELSE 'Android ' END || os_version FROM submissions WHERE os_version IS NOT NULL ORDER BY 1`); err != nil {
		return nil, err
	}
	if o.Devices, err = d.strings(ctx, `SELECT DISTINCT TRIM(COALESCE(manufacturer,'') || ' ' || COALESCE(model,'')) AS dev FROM submissions WHERE dev != '' ORDER BY dev`); err != nil {
		return nil, err
	}
	if o.Reasons, err = d.strings(ctx, `SELECT DISTINCT feedback_reason FROM submissions WHERE feedback_reason IS NOT NULL AND feedback_reason != '' ORDER BY 1`); err != nil {
		return nil, err
	}
	if err := d.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM submissions WHERE parse_status = ?`, StatusMessage).Scan(&o.Messages); err != nil {
		return nil, err
	}
	return o, nil
}

func (d *DB) strings(ctx context.Context, q string) ([]string, error) {
	rows, err := d.r.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// splitOS turns "Android 11" / "iOS 15.1" back into platform and version.
func splitOS(s string) (platform, version string) {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, "iOS "):
		return "ios", strings.TrimSpace(s[4:])
	case strings.HasPrefix(s, "Android "):
		return "android", strings.TrimSpace(s[8:])
	}
	return "android", s
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// FindSubmissions is the command palette's search over reports (task
// 11.1): a substring of the device, the app and OS versions, the file
// name, the message or the feedback reason, or the whole id; newest first.
func (d *DB) FindSubmissions(ctx context.Context, q string, limit int) ([]*Submission, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, nil
	}
	like := "%" + escapeLike(q) + "%"
	rows, err := d.r.QueryContext(ctx, `SELECT `+submissionCols+` FROM submissions
		WHERE TRIM(COALESCE(manufacturer,'') || ' ' || COALESCE(model,'')) LIKE ?1 ESCAPE '\'
		   OR COALESCE(app_version,'') LIKE ?1 ESCAPE '\' OR COALESCE(os_version,'') LIKE ?1 ESCAPE '\'
		   OR original_name LIKE ?1 ESCAPE '\' OR COALESCE(user_message,'') LIKE ?1 ESCAPE '\'
		   OR COALESCE(feedback_reason,'') LIKE ?1 ESCAPE '\' OR id = ?2
		ORDER BY uploaded_at DESC, id DESC LIMIT ?3`, like, strings.ToUpper(q), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Submission
	for rows.Next() {
		s, err := scanSubmission(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
