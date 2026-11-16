package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// The §14 analysis queries. Every one of them is filtered by the same
// submission-scoped parameters, so the numbers on the analysis page all
// describe the same set of reports.
//
// Two rules shape the SQL here:
//
//   - Signature rows are never deleted by analysis, so a row can sit at
//     zero files after its last submission was removed. Every list
//     filters `file_count > 0`.
//   - When no submission-scoped filter is set, the counts maintained on
//     `signatures` (file_count, total_count) are exactly what the join
//     would compute, so the top lists read them straight off the row and
//     never touch the 200 k-row occurrence table. That is what keeps the
//     unfiltered page — the one an admin opens every time — inside §17's
//     300 ms budget.

// AnalysisFilter is the shared filter from §14. A zero value means "every
// parsed submission". Times are epoch milliseconds on `uploaded_at`.
type AnalysisFilter struct {
	Platform  string
	From, To  int64
	Version   string
	OS        string
	Device    string // submissions.model
	ShowMuted bool
}

// Narrows reports whether any submission-scoped predicate is set. Mute is
// not one: it selects signatures, not submissions.
func (f AnalysisFilter) Narrows() bool {
	return f.Platform != "" || f.From != 0 || f.To != 0 || f.Version != "" || f.OS != "" || f.Device != ""
}

// where builds the submission predicate against a table alias. It always
// starts with " AND ".
func (f AnalysisFilter) where(alias string) (string, []any) {
	var b strings.Builder
	var args []any
	add := func(expr string, v any) {
		b.WriteString(" AND " + alias + "." + expr)
		args = append(args, v)
	}
	if f.Platform != "" {
		add("platform = ?", f.Platform)
	}
	if f.From != 0 {
		add("uploaded_at >= ?", f.From)
	}
	if f.To != 0 {
		add("uploaded_at < ?", f.To)
	}
	if f.Version != "" {
		add("app_version = ?", f.Version)
	}
	if f.OS != "" {
		add("os_version = ?", f.OS)
	}
	if f.Device != "" {
		add("model = ?", f.Device)
	}
	return b.String(), args
}

// SectionAny asks a signature query for both log streams.
const SectionAny = -1

// SignatureQuery selects which signatures a top-list is about (§14: the
// top list excludes LOGCAT and shows warnings and errors by default; the
// exception list is the same with is_exception).
type SignatureQuery struct {
	Levels     string // letters, e.g. "WE"; "" means every level
	Section    int    // 0 logger, 1 logcat, SectionAny for both
	Exceptions bool   // only is_exception = 1
	Sort       Sort   // a SignatureSorts key; the zero value is the most files first (12.4)
	Limit      int
	Offset     int
}

func (q SignatureQuery) where(alias string) (string, []any) {
	var b strings.Builder
	var args []any
	if q.Section != SectionAny {
		b.WriteString(" AND " + alias + ".section = ?")
		args = append(args, q.Section)
	}
	if q.Levels != "" {
		b.WriteString(" AND " + alias + ".level IN (")
		for i, l := range q.Levels {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteByte('?')
			args = append(args, string(l))
		}
		b.WriteByte(')')
	}
	if q.Exceptions {
		b.WriteString(" AND " + alias + ".is_exception = 1")
	}
	return b.String(), args
}

func (q SignatureQuery) order() string { return signatureOrder(q.Sort) }

// AnalysisSummary is the panel across the top of the analysis page.
type AnalysisSummary struct {
	Submissions int64
	WithCrashes int64
	Crashes     int64
	Errors      int64
	Exceptions  int64
}

// Summary counts the submissions the filter selects and their events.
// Only parsed submissions are counted: an unparsed one has no analysis to
// contribute and would make the numbers disagree with the lists below it.
func (d *DB) Summary(ctx context.Context, f AnalysisFilter) (AnalysisSummary, error) {
	pred, args := f.where("s")
	var out AnalysisSummary
	err := d.r.QueryRowContext(ctx, `SELECT
		COUNT(*),
		COUNT(*) FILTER (WHERE s.crash_count > 0),
		COALESCE(SUM(s.crash_count),0), COALESCE(SUM(s.error_count),0), COALESCE(SUM(s.exception_count),0)
		FROM submissions s WHERE s.parse_status = 'ready'`+pred, args...).
		Scan(&out.Submissions, &out.WithCrashes, &out.Crashes, &out.Errors, &out.Exceptions)
	return out, err
}

// SignatureStat is one row of a top list: the signature and its counts
// under the current filter.
type SignatureStat struct {
	ID          int64
	Section     int
	Level       string
	Tag         string
	Normalized  string
	Sample      string
	IsException bool
	Muted       bool
	MutedNote   string
	FirstSeen   int64
	LastSeen    int64
	Files       int64
	Total       int64
	// TagName is the name the reports' stack frames give an obfuscated
	// tag (task 10.3), when every report under the filter that holds the
	// signature learned the same one.
	TagName string
}

const sigCols = `g.id, g.section, g.level, g.tag, g.normalized, g.sample, g.is_exception, g.muted,
	COALESCE(g.muted_note,''), COALESCE(g.first_seen,0), COALESCE(g.last_seen,0)`

func scanSignatureStat(rows *sql.Rows) (SignatureStat, error) {
	var s SignatureStat
	var exc, muted int
	err := rows.Scan(&s.ID, &s.Section, &s.Level, &s.Tag, &s.Normalized, &s.Sample, &exc, &muted,
		&s.MutedNote, &s.FirstSeen, &s.LastSeen, &s.Files, &s.Total)
	s.IsException, s.Muted = exc != 0, muted != 0
	return s, err
}

// TopSignatures is §14's top-signature list. It returns at most q.Limit
// rows and reports whether the next page has any.
func (d *DB) TopSignatures(ctx context.Context, f AnalysisFilter, q SignatureQuery) ([]SignatureStat, bool, error) {
	sigPred, sigArgs := q.where("g")
	mute := ""
	if !f.ShowMuted {
		mute = " AND g.muted = 0"
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 25
	}

	var query string
	var args []any
	if f.Narrows() {
		subPred, subArgs := f.where("s")
		query = `SELECT ` + sigCols + `, COUNT(*) AS files, SUM(o.count) AS total
			FROM signature_occurrences o
			JOIN submissions s ON s.id = o.submission_id
			JOIN signatures g ON g.id = o.signature_id
			WHERE 1 = 1` + subPred + sigPred + mute + `
			GROUP BY g.id` + q.order() + ` LIMIT ? OFFSET ?`
		args = append(append(args, subArgs...), sigArgs...)
	} else {
		query = `SELECT ` + sigCols + `, g.file_count AS files, g.total_count AS total
			FROM signatures g WHERE g.file_count > 0` + sigPred + mute + q.order() + ` LIMIT ? OFFSET ?`
		args = append(args, sigArgs...)
	}
	args = append(args, limit+1, max(q.Offset, 0))

	rows, err := d.r.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []SignatureStat
	for rows.Next() {
		s, err := scanSignatureStat(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	if err := d.fillTagNames(ctx, out, f); err != nil {
		return nil, false, err
	}
	return out, more, nil
}

// SignatureRef is a signature found from one log line (task 11.12): its id
// for /signatures/{id}, and how many reports and lines have it.
type SignatureRef struct {
	ID      int64
	Reports int
	Lines   int
}

// SignatureByKey finds the signature whose hash starts with key: the
// sixteen hex digits sigs.idx keeps for a line. The prefix is a range on
// the hash's unique index. None, or two sharing the prefix, is
// ErrNotFound: a line links to one signature or to none.
func (d *DB) SignatureByKey(ctx context.Context, key string) (*SignatureRef, error) {
	if len(key) != 16 || strings.Trim(key, "0123456789abcdef") != "" {
		return nil, ErrNotFound
	}
	rows, err := d.r.QueryContext(ctx, `SELECT id FROM signatures WHERE hash >= ? AND hash < ? LIMIT 2`, key, key+"g")
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) != 1 {
		return nil, ErrNotFound
	}
	ref := &SignatureRef{ID: ids[0]}
	if err := d.r.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(count), 0) FROM signature_occurrences WHERE signature_id = ?`, ref.ID).
		Scan(&ref.Reports, &ref.Lines); err != nil {
		return nil, err
	}
	return ref, nil
}

// SignatureStatFor is one signature's row under the filter, whatever its
// level, section or mute state. It is what a mute action answers with.
func (d *DB) SignatureStatFor(ctx context.Context, id int64, f AnalysisFilter) (*SignatureStat, error) {
	var s SignatureStat
	var exc, muted int
	err := d.r.QueryRowContext(ctx, `SELECT `+sigCols+` FROM signatures g WHERE g.id = ?`, id).
		Scan(&s.ID, &s.Section, &s.Level, &s.Tag, &s.Normalized, &s.Sample, &exc, &muted,
			&s.MutedNote, &s.FirstSeen, &s.LastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.IsException, s.Muted = exc != 0, muted != 0

	pred, args := f.where("s")
	args = append([]any{id}, args...)
	if err := d.r.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(o.count),0)
		FROM signature_occurrences o JOIN submissions s ON s.id = o.submission_id
		WHERE o.signature_id = ?`+pred, args...).Scan(&s.Files, &s.Total); err != nil {
		return nil, err
	}
	one := []SignatureStat{s}
	if err := d.fillTagNames(ctx, one, f); err != nil {
		return nil, err
	}
	return &one[0], nil
}

// hasTagNames reports whether any report has a tag name, learned or from
// a mapping (tag_names_all, task 13.1), so the lookups below cost nothing
// on a database without them (every iOS one, and every Android one from a
// build that keeps its class names).
func (d *DB) hasTagNames(ctx context.Context) (bool, error) {
	var n int
	err := d.r.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tag_names_all)`).Scan(&n)
	return n == 1, err
}

// fillTagNames gives each signature the name its reports' stack frames
// give its tag (task 10.3), only when every report under the filter that
// holds the signature learned the same name. An obfuscated build's short
// names change with every build and repeat across packages, so a report
// that learned nothing may mean another class by the same letters.
func (d *DB) fillTagNames(ctx context.Context, stats []SignatureStat, f AnalysisFilter) error {
	var ids []any
	at := map[int64]int{}
	for i, s := range stats {
		if s.Tag != "" {
			ids = append(ids, s.ID)
			at[s.ID] = i
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if ok, err := d.hasTagNames(ctx); err != nil || !ok {
		return err
	}
	subPred, subArgs := f.where("s")
	rows, err := d.r.QueryContext(ctx, `SELECT o.signature_id, MIN(tn.name)
		FROM signature_occurrences o
		JOIN signatures g ON g.id = o.signature_id
		JOIN submissions s ON s.id = o.submission_id
		LEFT JOIN tag_names_all tn ON tn.submission_id = o.submission_id AND tn.tag = g.tag
		WHERE o.signature_id IN (`+placeholders(len(ids))+`)`+subPred+`
		GROUP BY o.signature_id
		HAVING COUNT(tn.name) = COUNT(*) AND COUNT(DISTINCT tn.name) = 1`, append(ids, subArgs...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		stats[at[id]].TagName = name
	}
	return rows.Err()
}

// fillTagStatNames names the tags panel's rows the same way: a tag gets
// the name that every report under the filter carrying it learned.
func (d *DB) fillTagStatNames(ctx context.Context, tags []TagStat, f AnalysisFilter) error {
	if len(tags) == 0 {
		return nil
	}
	if ok, err := d.hasTagNames(ctx); err != nil || !ok {
		return err
	}
	subPred, subArgs := f.where("s")
	args := make([]any, 0, len(tags))
	at := map[string]int{}
	for i, t := range tags {
		args = append(args, t.Tag)
		at[t.Tag] = i
	}
	// what the reports under the filter learned, per tag, when they agree
	rows, err := d.r.QueryContext(ctx, `SELECT tn.tag, COUNT(*), MIN(tn.name)
		FROM tag_names_all tn JOIN submissions s ON s.id = tn.submission_id
		WHERE tn.tag IN (`+placeholders(len(args))+`)`+subPred+`
		GROUP BY tn.tag HAVING COUNT(DISTINCT tn.name) = 1`, append(args, subArgs...)...)
	if err != nil {
		return err
	}
	learned := map[string]int64{}
	names := map[string]string{}
	for rows.Next() {
		var tag, name string
		var n int64
		if err := rows.Scan(&tag, &n, &name); err != nil {
			rows.Close()
			return err
		}
		learned[tag], names[tag] = n, name
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(learned) == 0 {
		return err
	}
	// and every report under the filter that carries the tag is one of
	// them: a report learns a name only for a tag it carries, so equal
	// counts are equal sets
	cand := make([]any, 0, len(learned))
	for tag := range learned {
		cand = append(cand, tag)
	}
	rows, err = d.r.QueryContext(ctx, `SELECT g.tag, COUNT(DISTINCT o.submission_id)
		FROM signatures g
		JOIN signature_occurrences o ON o.signature_id = g.id
		JOIN submissions s ON s.id = o.submission_id
		WHERE g.tag IN (`+placeholders(len(cand))+`)`+subPred+`
		GROUP BY g.tag`, append(cand, subArgs...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tag string
		var n int64
		if err := rows.Scan(&tag, &n); err != nil {
			return err
		}
		if n == learned[tag] {
			tags[at[tag]].Name = names[tag]
		}
	}
	return rows.Err()
}

// TagStat is one row of the tags panel.
type TagStat struct {
	Tag   string
	Files int64
	Total int64
	Name  string // what the reports' stack frames name the tag (10.3)
}

// TopTags groups the filter's occurrences by tag (§14). Unlike the top
// signature lists this spans both streams and every level: it answers
// "which part of the app is noisiest", not "what went wrong".
func (d *DB) TopTags(ctx context.Context, f AnalysisFilter, limit int) ([]TagStat, error) {
	mute := ""
	if !f.ShowMuted {
		mute = " AND g.muted = 0"
	}
	subPred, args := f.where("s")
	// CROSS JOIN is SQLite's "do not reorder me". Unfiltered, the whole
	// occurrence table is the input and driving from `signatures` — which
	// the planner will do, because `muted = 0` looks selective and is not
	// — turns a 200 ms scan into a 1.2 s one. With a filter the join to
	// `submissions` may well be the selective one, so the planner is left
	// alone there.
	join, sigJoin := "", " CROSS JOIN signatures g ON g.id = o.signature_id"
	if f.Narrows() {
		join = " JOIN submissions s ON s.id = o.submission_id"
		sigJoin = " JOIN signatures g ON g.id = o.signature_id"
	} else {
		subPred = ""
		args = nil
	}
	args = append(args, limit)
	rows, err := d.r.QueryContext(ctx, `SELECT g.tag, COUNT(DISTINCT o.submission_id) AS files, SUM(o.count) AS total
		FROM signature_occurrences o`+join+sigJoin+`
		WHERE g.tag <> ''`+subPred+mute+`
		GROUP BY g.tag ORDER BY files DESC, total DESC, g.tag LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagStat
	for rows.Next() {
		var t TagStat
		if err := rows.Scan(&t.Tag, &t.Files, &t.Total); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := d.fillTagStatNames(ctx, out, f); err != nil {
		return nil, err
	}
	return out, nil
}

// VersionStat is one row of the by-version table.
type VersionStat struct {
	Version     string
	Code        int64
	Submissions int64
	Crashes     int64
	Errors      int64
	Exceptions  int64
}

// VersionTable groups the filter's submissions by app version, newest
// version code first (§14).
func (d *DB) VersionTable(ctx context.Context, f AnalysisFilter) ([]VersionStat, error) {
	pred, args := f.where("s")
	rows, err := d.r.QueryContext(ctx, `SELECT COALESCE(s.app_version,''), MAX(COALESCE(s.app_version_code,0)) AS code,
		COUNT(*), COALESCE(SUM(s.crash_count),0), COALESCE(SUM(s.error_count),0), COALESCE(SUM(s.exception_count),0)
		FROM submissions s WHERE s.parse_status = 'ready'`+pred+`
		GROUP BY s.app_version ORDER BY code DESC, s.app_version DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VersionStat
	for rows.Next() {
		var v VersionStat
		if err := rows.Scan(&v.Version, &v.Code, &v.Submissions, &v.Crashes, &v.Errors, &v.Exceptions); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeviceOption is one entry of the device select.
type DeviceOption struct {
	Model string
	Label string // "Google Pixel 4a"
}

// AnalysisOptions is what the filter bar can offer. The lists are taken
// over every parsed submission, not the current filter, so a filter can
// always be changed or cleared from the page it produced.
type AnalysisOptions struct {
	Platforms  []string
	Versions   []string
	OSVersions []string
	Devices    []DeviceOption
}

// FilterOptions fills the selects on the filter bar.
func (d *DB) FilterOptions(ctx context.Context) (AnalysisOptions, error) {
	var o AnalysisOptions
	strs := func(q string) ([]string, error) {
		rows, err := d.r.QueryContext(ctx, q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	}
	var err error
	if o.Platforms, err = strs(`SELECT DISTINCT platform FROM submissions WHERE parse_status = 'ready' ORDER BY platform`); err != nil {
		return o, err
	}
	if o.Versions, err = strs(`SELECT app_version FROM submissions WHERE parse_status = 'ready' AND app_version IS NOT NULL AND app_version <> ''
		GROUP BY app_version ORDER BY MAX(COALESCE(app_version_code,0)) DESC, app_version DESC`); err != nil {
		return o, err
	}
	if o.OSVersions, err = strs(`SELECT DISTINCT os_version FROM submissions WHERE parse_status = 'ready' AND os_version IS NOT NULL AND os_version <> ''
		ORDER BY os_version`); err != nil {
		return o, err
	}
	rows, err := d.r.QueryContext(ctx, `SELECT model, COALESCE(MAX(manufacturer),'') FROM submissions
		WHERE parse_status = 'ready' AND model IS NOT NULL AND model <> '' GROUP BY model ORDER BY model`)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var d DeviceOption
		var maker string
		if err := rows.Scan(&d.Model, &maker); err != nil {
			return o, err
		}
		d.Label = strings.TrimSpace(maker + " " + d.Model)
		o.Devices = append(o.Devices, d)
	}
	return o, rows.Err()
}

// SignatureEvent describes the worst problem this signature ever caused,
// for the badges on the signature page. Both fields are empty when no
// event points at the signature.
func (d *DB) SignatureEvent(ctx context.Context, id int64) (kind, severity string, err error) {
	err = d.r.QueryRowContext(ctx, `SELECT kind, severity FROM events WHERE signature_id = ?
		ORDER BY CASE severity WHEN 'critical' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END DESC,
		         id DESC LIMIT 1`, id).Scan(&kind, &severity)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return kind, severity, err
}

// SignatureVersion is one row of the signature page's by-version table.
type SignatureVersion struct {
	Version string
	Files   int64
	Total   int64
}

// SignatureByVersion breaks one signature down by app version. The
// occurrence's own version wins over the submission's: on Android every
// LOGGER line carries the version it was written by.
func (d *DB) SignatureByVersion(ctx context.Context, id int64, f AnalysisFilter) ([]SignatureVersion, error) {
	pred, args := f.where("s")
	args = append([]any{id}, args...)
	rows, err := d.r.QueryContext(ctx, `SELECT COALESCE(NULLIF(o.app_version,''), COALESCE(s.app_version,'')) AS ver,
		COUNT(*), SUM(o.count)
		FROM signature_occurrences o JOIN submissions s ON s.id = o.submission_id
		WHERE o.signature_id = ?`+pred+`
		GROUP BY ver ORDER BY 2 DESC, ver DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SignatureVersion
	for rows.Next() {
		var v SignatureVersion
		if err := rows.Scan(&v.Version, &v.Files, &v.Total); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SignatureDevice is one row of the signature page's by-device table.
type SignatureDevice struct {
	Device    string
	Platform  string
	OSVersion string
	Files     int64
	Total     int64
}

// SignatureByDevice breaks one signature down by device and OS.
func (d *DB) SignatureByDevice(ctx context.Context, id int64, f AnalysisFilter) ([]SignatureDevice, error) {
	pred, args := f.where("s")
	args = append([]any{id}, args...)
	rows, err := d.r.QueryContext(ctx, `SELECT
		TRIM(COALESCE(s.manufacturer,'') || ' ' || COALESCE(s.model,'')) AS device,
		s.platform, COALESCE(s.os_version,'') AS os, COUNT(*), SUM(o.count)
		FROM signature_occurrences o JOIN submissions s ON s.id = o.submission_id
		WHERE o.signature_id = ?`+pred+`
		GROUP BY device, s.platform, os ORDER BY 4 DESC, device`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SignatureDevice
	for rows.Next() {
		var v SignatureDevice
		if err := rows.Scan(&v.Device, &v.Platform, &v.OSVersion, &v.Files, &v.Total); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SignatureSubmission is one row of the signature page's submission list:
// the submission, how often the signature occurs in it, and the line to
// open it at.
type SignatureSubmission struct {
	Submission
	Count     int64
	FirstLine int64
}

// SignatureSubmissions lists the submissions this signature occurs in,
// sorted as the submissions list sorts (12.4): the newest upload first
// unless sort names a column. It reads the occurrences first and the
// submission rows second so `submissions` and `signature_occurrences`
// never have to share a SELECT list (both have an app_version column).
func (d *DB) SignatureSubmissions(ctx context.Context, id int64, f AnalysisFilter, sort Sort, limit int) ([]SignatureSubmission, error) {
	pred, args := f.where("s")
	args = append([]any{id}, args...)
	args = append(args, limit)
	rows, err := d.r.QueryContext(ctx, `SELECT o.submission_id, o.count, o.first_line
		FROM signature_occurrences o JOIN submissions s ON s.id = o.submission_id
		WHERE o.signature_id = ?`+pred+submissionOrder(sort, "s.")+` LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SignatureSubmission
	var ids []any
	for rows.Next() {
		var r SignatureSubmission
		if err := rows.Scan(&r.ID, &r.Count, &r.FirstLine); err != nil {
			return nil, err
		}
		out = append(out, r)
		ids = append(ids, r.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}

	subs, err := d.r.QueryContext(ctx, `SELECT `+submissionCols+` FROM submissions
		WHERE id IN (`+placeholders(len(ids))+`)`, ids...)
	if err != nil {
		return nil, err
	}
	defer subs.Close()
	byID := make(map[string]*Submission, len(ids))
	for subs.Next() {
		s, err := scanSubmission(subs)
		if err != nil {
			return nil, err
		}
		byID[s.ID] = s
	}
	if err := subs.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if s := byID[out[i].ID]; s != nil {
			count, line := out[i].Count, out[i].FirstLine
			out[i].Submission = *s
			out[i].Count, out[i].FirstLine = count, line
		}
	}
	return out, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// SetSignatureMuted mutes or unmutes a signature (§8.5). Nothing is
// deleted: the row keeps its counts and its id.
func (d *DB) SetSignatureMuted(ctx context.Context, id int64, muted bool, note string) error {
	res, err := d.w.ExecContext(ctx, `UPDATE signatures SET muted = ?, muted_note = NULLIF(?, '') WHERE id = ?`,
		b2i(muted), note, id)
	if err != nil {
		return fmt.Errorf("set mute on signature %d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FindSignatures is the command palette's search over signatures (task
// 11.1): every word of q as a prefix of a word in the normalized text,
// the sample or the tag, the ones in the most files first. Signatures no
// report holds any more are left out.
func (d *DB) FindSignatures(ctx context.Context, q string, limit int) ([]SignatureStat, error) {
	var terms []string
	for _, w := range strings.Fields(q) {
		terms = append(terms, `"`+strings.ReplaceAll(w, `"`, `""`)+`"*`)
	}
	if len(terms) == 0 {
		return nil, nil
	}
	rows, err := d.r.QueryContext(ctx, `SELECT `+sigCols+`, g.file_count, g.total_count
		FROM signatures_fts JOIN signatures g ON g.id = signatures_fts.rowid
		WHERE signatures_fts MATCH ? AND g.file_count > 0
		ORDER BY g.file_count DESC, g.total_count DESC, g.id LIMIT ?`, strings.Join(terms, " "), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SignatureStat
	for rows.Next() {
		s, err := scanSignatureStat(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
