package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Template helpers. Dates render server-side in UTC with a datetime
// attribute; static/js/time.js re-renders them in the browser's zone, in
// the same "Sep 18 14:02" shape without the "UTC".
var funcs = template.FuncMap{
	"utc":         fmtUTC,
	"span":        fmtSpan,
	"offset":      fmtOffset,
	"n":           fmtInt,
	"json":        toJSON,
	"tab":         tabTitle,
	"plural":      pluralize,
	"secname":     sectionShort,
	"list":        func(v ...string) []string { return v },
	"device":      deviceName,
	"osname":      osLabel,
	"spanshort":   fmtSpanShort,
	"skips":       splitSkips,
	"flag":        flagText,
	"bytes":       fmtBytes, // a mapping's size (13.1)
	"statusLabel": statusLabel,
}

// statusLabel is a report's status as its badge says it: the status word,
// but "message only" for a report without a log (13.4).
func statusLabel(status string) string {
	if status == store.StatusMessage {
		return "message only"
	}
	return status
}

// flagText words a report flag for the header badge (task 9.10, N20):
// the parser's token says what it found, the badge says what it means.
func flagText(f string) string {
	switch f {
	case "time_unresolved":
		return "time zone unknown, shown as UTC"
	case "logcat_missing":
		return "no LOGCAT section"
	case "blocked_threads_present":
		return "blocked threads reported"
	}
	return strings.ReplaceAll(f, "_", " ")
}

// skipSplit is an upload's skipped logs in the two kinds the row names
// apart (task 8.22): copies of another log in the same upload, and logs
// an earlier submission already holds.
type skipSplit struct {
	Copies  int
	Earlier []ingest.SkippedLog
}

func splitSkips(rc ingest.Receipt) skipSplit {
	var out skipSplit
	for _, sk := range rc.Skipped {
		if sk.Of == rc.ID {
			out.Copies++
		} else {
			out.Earlier = append(out.Earlier, sk)
		}
	}
	return out
}

// fmtUTC renders epoch milliseconds as "Sep 18 14:02 UTC"; zero is "—".
func fmtUTC(ms int64) string {
	if ms == 0 {
		return "—"
	}
	return time.UnixMilli(ms).UTC().Format("Jan 2 15:04 UTC")
}

// fmtSpan renders a content span in the device's own zone, e.g.
// "Oct 5 2021 13:10:04 – 13:19:40 (UTC−4)". A span across days shows the
// end date too. Unknown span is "—".
func fmtSpan(s *store.Submission) string {
	if s.ContentStart == 0 || s.ContentEnd == 0 {
		return "—"
	}
	zone := time.FixedZone("", int(s.UTCOffsetMin)*60)
	a := time.UnixMilli(s.ContentStart).In(zone)
	b := time.UnixMilli(s.ContentEnd).In(zone)
	end := b.Format("15:04:05")
	if a.YearDay() != b.YearDay() || a.Year() != b.Year() {
		end = b.Format("Jan 2 15:04:05")
	}
	return fmt.Sprintf("%s – %s (%s)", a.Format("Jan 2 2006 15:04:05"), end, fmtOffset(s.UTCOffsetMin))
}

// fmtOffset renders minutes east of UTC as "UTC−4" or "UTC+5:30".
func fmtOffset(min int64) string {
	sign := "+"
	if min < 0 {
		sign, min = "−", -min
	}
	if min%60 == 0 {
		return fmt.Sprintf("UTC%s%d", sign, min/60)
	}
	return fmt.Sprintf("UTC%s%d:%02d", sign, min/60, min%60)
}

// fmtInt groups thousands: 149213 → "149,213".
func fmtInt(n int64) string {
	s := fmt.Sprintf("%d", n)
	if n < 0 {
		return "-" + fmtInt(-n)
	}
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// toJSON marshals for a <script type="application/json"> data block.
// encoding/json escapes <, > and & as < etc., so "</script>" cannot
// appear in the output.
func toJSON(v any) template.JS {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return template.JS(b) //nolint:gosec // json.Marshal HTML-escapes
}

func tabTitle(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func pluralize(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// sectionShort lowercases a section title for use in ids: "LOCAL METRICS" → "local-metrics".
func sectionShort(title string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(title), " ", "-"))
}

// deviceName is "Google Pixel 4a": manufacturer and model, whichever exist.
func deviceName(s *store.Submission) string {
	return strings.TrimSpace(s.Manufacturer + " " + s.Model)
}

// osLabel is the OS column: "Android 11" or "iOS 15.1". The platform is
// visible without a column of its own (task 3.1), so a log that names no
// OS version — an iOS log without a launch block — still shows its
// platform (task 8.12, c5).
func osLabel(s *store.Submission) string {
	name := "Android"
	if s.Platform == "ios" {
		name = "iOS"
	}
	if s.OSVersion == "" {
		return name
	}
	return name + " " + s.OSVersion
}

// fmtSpanShort is the list's Span column, in the device's zone:
// "Oct 3–5 · 2d", "Sep 30–Oct 4 · 4d", "Oct 4 · 0d"; unknown is "—".
func fmtSpanShort(s *store.Submission) string {
	if s.ContentStart == 0 || s.ContentEnd == 0 {
		return "—"
	}
	loc := time.FixedZone("", int(s.UTCOffsetMin)*60)
	a, b := time.UnixMilli(s.ContentStart).In(loc), time.UnixMilli(s.ContentEnd).In(loc)
	days := int(b.Sub(a).Hours() / 24)
	var span string
	switch {
	case a.Year() == b.Year() && a.YearDay() == b.YearDay():
		span = a.Format("Jan 2")
	case a.Year() == b.Year() && a.Month() == b.Month():
		span = a.Format("Jan 2") + "–" + b.Format("2")
	default:
		span = a.Format("Jan 2") + "–" + b.Format("Jan 2")
	}
	return fmt.Sprintf("%s · %dd", span, days)
}
