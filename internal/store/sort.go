package store

import "strings"

// Sorting the paged lists by a column (task 12.4). The keys are a fixed
// allow-list: the address names a key and the store picks the SQL, so
// nothing a reader types reaches a query. A key not on the list sorts
// the list's default way. Every order ends in a tiebreak that does not
// change with the direction, so rows that tie keep one order from page
// to page.

// Sort is a list's order: a column's key and whether it runs ascending.
// The zero value is the list's default.
type Sort struct {
	Key string
	Asc bool
}

// SubmissionSorts are the keys a list of submissions sorts by: the list's
// columns, and the signature page's report list, which has the same rows.
var SubmissionSorts = []string{"uploaded", "device", "os", "app", "span", "crash", "err", "exc", "status", "severity", "review"}

// SignatureSorts are the keys the recurring problems sort by.
var SignatureSorts = []string{"files", "total", "level", "tag", "signature"}

func dirSQL(asc bool) string {
	if asc {
		return " ASC"
	}
	return " DESC"
}

// submissionOrder is the ORDER BY for submissions sorted by s; p is the
// table's name or alias with its dot ("submissions." or "s."). The
// default, and any key not on the list, is the newest upload first. A
// value a row does not have (no span, no version, no severity yet) sorts
// last both ways, and rows that tie are the newest upload first.
func submissionOrder(s Sort, p string) string {
	dir := dirSQL(s.Asc)
	tie := p + "uploaded_at DESC, " + p + "id DESC"
	by := func(expr string) string { return " ORDER BY " + expr + dir + " NULLS LAST, " + tie }
	switch s.Key {
	case "uploaded":
		return " ORDER BY " + p + "uploaded_at" + dir + ", " + p + "id" + dir
	case "device":
		return by("NULLIF(TRIM(COALESCE(" + p + "manufacturer,'') || ' ' || COALESCE(" + p + "model,'')), '') COLLATE NOCASE")
	case "os":
		// Android's versions and iOS's do not compare, so Android's come
		// first either way, each platform's by the version's numbers
		return " ORDER BY " + p + "platform ASC, " + versionKey(p+"os_version") + dir + " NULLS LAST, " + tie
	case "app":
		return by(versionKey(p + "app_version"))
	case "span":
		// the log's length, first line to last; equal lengths by when they start
		return " ORDER BY CASE WHEN COALESCE(" + p + "content_start,0) > 0 AND COALESCE(" + p + "content_end,0) > 0 THEN " +
			p + "content_end - " + p + "content_start END" + dir + " NULLS LAST, " + p + "content_start" + dir + ", " + tie
	case "crash":
		return by(p + "crash_count")
	case "err":
		return by(p + "error_count")
	case "exc":
		return by(p + "exception_count")
	case "status":
		// what needs a look first: a failed parse, then the ones under way
		return by("CASE " + p + "parse_status WHEN 'failed' THEN 3 WHEN 'parsing' THEN 2 WHEN 'queued' THEN 1 ELSE 0 END")
	case "severity":
		// a report not parsed yet has no severity at all, not "clean"
		return by("CASE WHEN " + p + "parse_status <> 'ready' THEN NULL " + severityRank(p+"worst_severity") + " END")
	case "review":
		// someone on it, then done, then nobody yet
		return by("COALESCE((SELECT CASE r.state WHEN 'reviewing' THEN 2 WHEN 'reviewed' THEN 1 END FROM reviews r WHERE r.submission_id = " + p + "id), 0)")
	}
	return " ORDER BY " + tie
}

// severityRank is the WHEN arms that rank a severity column, critical
// highest and none (clean) lowest, for a CASE the caller opens and closes.
func severityRank(col string) string {
	return "WHEN " + col + " = 'critical' THEN 4 WHEN " + col + " = 'high' THEN 3 WHEN " + col + " = 'medium' THEN 2 WHEN " + col + " = 'low' THEN 1 ELSE 0"
}

// versionKey is an SQL expression that orders a dotted version by its
// numbers, not as text: 5.9 before 5.10, 5.24.7 before 5.24.7.40. It
// reads up to four parts; CAST takes the longest integer a part opens
// with, so "0-beta" counts as 0. The parts are packed into one
// zero-padded string. An empty version is NULL, which the caller sorts
// last.
func versionKey(col string) string {
	rest := "COALESCE(" + col + ",'')"
	parts := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		parts = append(parts, "CAST("+rest+" AS INTEGER)")
		rest = "substr(" + rest + ", instr(" + rest + " || '.', '.') + 1)"
	}
	return "CASE WHEN COALESCE(" + col + ",'') = '' THEN NULL ELSE printf('%010d%010d%010d%010d', " + strings.Join(parts, ", ") + ") END"
}

// signatureOrder is the ORDER BY for the recurring problems sorted by s,
// over the query's files and total columns and the signatures alias g.
// The default, and any key not on the list, is the most files first.
func signatureOrder(s Sort) string {
	dir := dirSQL(s.Asc)
	switch s.Key {
	case "total":
		return " ORDER BY total" + dir + ", files" + dir + ", g.id"
	case "level":
		// the worst level first: fatal, error, warning, info, debug, verbose
		return " ORDER BY CASE g.level WHEN 'F' THEN 5 WHEN 'E' THEN 4 WHEN 'W' THEN 3 WHEN 'I' THEN 2 WHEN 'D' THEN 1 ELSE 0 END" + dir + ", files DESC, total DESC, g.id"
	case "tag":
		return " ORDER BY NULLIF(g.tag, '') COLLATE NOCASE" + dir + " NULLS LAST, files DESC, total DESC, g.id"
	case "signature":
		return " ORDER BY g.normalized COLLATE NOCASE" + dir + ", files DESC, total DESC, g.id"
	case "files":
		return " ORDER BY files" + dir + ", total" + dir + ", g.id"
	}
	return " ORDER BY files DESC, total DESC, g.id"
}
