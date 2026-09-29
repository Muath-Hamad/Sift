package web

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func getTimeline(t *testing.T, s *Server, c *http.Cookie, query string) (timelineResponse, int) {
	t.Helper()
	res := do(t, s, "GET", "/api/timeline?"+query, opts{cookie: c})
	var out timelineResponse
	if res.StatusCode == 200 {
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
	}
	return out, res.StatusCode
}

// insertTL adds one submission with the given upload instant, content
// span and worst severity.
func insertTL(t *testing.T, s *Server, id string, uploaded, cs, ce int64, sev string) {
	t.Helper()
	_, err := s.deps.DB.Writer().ExecContext(context.Background(),
		`INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, platform, parse_status, content_start, content_end, worst_severity)
		 VALUES (?, ?, 'x.zip', 'zip', ?, 100, 'android', 'ready', NULLIF(?,0), NULLIF(?,0), NULLIF(?,''))`,
		id, uploaded, "sha-"+id, cs, ce, sev)
	if err != nil {
		t.Fatal(err)
	}
}

func bucketAtT(r timelineResponse, t int64) *timelineBucket {
	for i := range r.Buckets {
		if r.Buckets[i].T == t {
			return &r.Buckets[i]
		}
	}
	return nil
}

// TestTimelineSpanCrossesMidnight is the 3.3 acceptance: a submission
// whose content span runs 23:30 → 00:30 the next day lands in two
// content-mode day buckets and one upload-mode bucket.
func TestTimelineSpanCrossesMidnight(t *testing.T) {
	s, c := newPipelineServer(t)
	// UTC so the test math is the server's math (tz=0).
	day := int64(tlDayMs)
	base := int64(1633392000000) // 2021-10-05 00:00:00 UTC, a day boundary
	cs := base + 23*tlHourMs + 30*60_000
	ce := base + day + 30*60_000 // 00:30 next day
	upl := base + 12*tlHourMs    // uploaded midday on the 5th
	insertTL(t, s, "01TL0000000000000000000001", upl, cs, ce, "high")

	// content mode, day buckets, a window covering both days
	from := base
	to := base + day
	out, code := getTimeline(t, s, c, itoaQuery(map[string]string{
		"mode": "content", "bucket": "day", "tz": "0",
		"from": i64(from), "to": i64(to),
	}))
	if code != 200 {
		t.Fatalf("timeline = %d", code)
	}
	if len(out.Buckets) != 2 {
		t.Fatalf("content mode: %d buckets, want 2: %+v", len(out.Buckets), out.Buckets)
	}
	for _, want := range []int64{base, base + day} {
		b := bucketAtT(out, want)
		if b == nil || b.Total != 1 || b.High != 1 {
			t.Errorf("content bucket %d = %+v, want one high", want, b)
		}
	}

	out, _ = getTimeline(t, s, c, itoaQuery(map[string]string{
		"mode": "upload", "bucket": "day", "tz": "0", "from": i64(from), "to": i64(to),
	}))
	if len(out.Buckets) != 1 || out.Buckets[0].T != base || out.Buckets[0].High != 1 {
		t.Errorf("upload mode: %d buckets, want 1 on %d: %+v", len(out.Buckets), base, out.Buckets)
	}
}

// TestTimelineBucketingAndSeverity covers the auto bucket size, the
// severity tally and clean, the tz shift, and the empty result.
func TestTimelineBucketingAndSeverity(t *testing.T) {
	s, c := newPipelineServer(t)
	day := int64(tlDayMs)
	base := int64(1633392000000) // 2021-10-05 00:00 UTC
	insertTL(t, s, "01TL0000000000000000000010", base+1*tlHourMs, base, base, "critical")
	insertTL(t, s, "01TL0000000000000000000011", base+2*tlHourMs, base, base, "")     // clean
	insertTL(t, s, "01TL0000000000000000000012", base+day+3*tlHourMs, 0, 0, "medium") // no span
	insertTL(t, s, "01TL0000000000000000000013", base+day+4*tlHourMs, 0, 0, "")       // clean, next day

	// upload, day buckets over the two days
	out, _ := getTimeline(t, s, c, itoaQuery(map[string]string{
		"mode": "upload", "bucket": "day", "tz": "0", "from": i64(base), "to": i64(base + day),
	}))
	if len(out.Buckets) != 2 {
		t.Fatalf("upload day buckets = %d, want 2", len(out.Buckets))
	}
	d0 := bucketAtT(out, base)
	if d0 == nil || d0.Total != 2 || d0.Critical != 1 || d0.Clean != 1 {
		t.Errorf("day 0 = %+v, want 1 critical + 1 clean", d0)
	}
	d1 := bucketAtT(out, base+day)
	if d1 == nil || d1.Total != 2 || d1.Medium != 1 || d1.Clean != 1 {
		t.Errorf("day 1 = %+v, want 1 medium + 1 clean", d1)
	}

	// a ≤ 3-day window with no bucket param auto-selects hour
	out, _ = getTimeline(t, s, c, itoaQuery(map[string]string{
		"mode": "upload", "tz": "0", "from": i64(base), "to": i64(base + day),
	}))
	if out.Bucket != "hour" {
		t.Errorf("auto bucket over 1 day = %q, want hour", out.Bucket)
	}
	// the two day-0 uploads are an hour apart, so distinct hour buckets
	if b := bucketAtT(out, base+1*tlHourMs); b == nil || b.Critical != 1 {
		t.Errorf("hour bucket at +1h = %+v", b)
	}
	if b := bucketAtT(out, base+2*tlHourMs); b == nil || b.Clean != 1 {
		t.Errorf("hour bucket at +2h = %+v", b)
	}

	// tz shifts the day boundary: an upload at 00:30 UTC belongs to the
	// previous local day when the viewer is UTC−4 (tz=-240)
	insertTL(t, s, "01TL0000000000000000000020", base+30*60_000, 0, 0, "low")
	out, _ = getTimeline(t, s, c, itoaQuery(map[string]string{
		"mode": "upload", "bucket": "day", "tz": "-240", "from": i64(base - day), "to": i64(base + day),
	}))
	// local start of the previous day, expressed in UTC ms
	prevLocalDay := base - day + 4*tlHourMs
	if b := bucketAtT(out, prevLocalDay); b == nil || b.Low != 1 {
		t.Errorf("tz shift: expected the 00:30 UTC upload in the previous local day bucket %d; got %+v", prevLocalDay, out.Buckets)
	}

	// empty window
	future := time.Now().Add(3650 * 24 * time.Hour).UnixMilli()
	out, _ = getTimeline(t, s, c, itoaQuery(map[string]string{
		"mode": "upload", "bucket": "day", "tz": "0", "from": i64(future), "to": i64(future + day),
	}))
	if len(out.Buckets) != 0 {
		t.Errorf("far-future window should be empty, got %+v", out.Buckets)
	}
}

// TestTimelineAllRangeFitsData: with no window, the server fits from/to
// to the data it looked at.
func TestTimelineAllRangeFitsData(t *testing.T) {
	s, c := newPipelineServer(t)
	day := int64(tlDayMs)
	base := int64(1633392000000)
	insertTL(t, s, "01TL0000000000000000000030", base, 0, 0, "high")
	insertTL(t, s, "01TL0000000000000000000031", base+10*day+5*tlHourMs, 0, 0, "low")
	out, _ := getTimeline(t, s, c, "mode=upload&bucket=day&tz=0")
	if out.From != base || out.To != base+10*day {
		t.Errorf("all-range fit: from=%d to=%d, want %d..%d", out.From, out.To, base, base+10*day)
	}
	if len(out.Buckets) != 2 {
		t.Errorf("all-range: %d buckets, want 2", len(out.Buckets))
	}
}

// TestTimelineWeekBuckets is the 8.20 acceptance on the API: week
// buckets start on the viewer's week (Monday by default, Sunday on
// request), follow the viewer's zone, and a content span that crosses a
// week boundary counts in both weeks (§12 overlap semantics).
func TestTimelineWeekBuckets(t *testing.T) {
	s, c := newPipelineServer(t)
	day := int64(tlDayMs)
	week := int64(tlWeekMs)
	base := int64(1633392000000) // Tue 2021-10-05 00:00 UTC
	mon := base - day            // Mon 2021-10-04 00:00 UTC
	sun := base - 2*day          // Sun 2021-10-03 00:00 UTC

	insertTL(t, s, "01TL0000000000000000000040", base+12*tlHourMs, 0, 0, "high")
	// content Sunday 23:00 → Monday 01:00 UTC, across the Monday boundary
	insertTL(t, s, "01TL0000000000000000000041", base+10*day, mon+7*day-tlHourMs, mon+7*day+tlHourMs, "low")

	week1 := map[string]string{"mode": "upload", "bucket": "week", "tz": "0", "from": i64(base), "to": i64(base + day)}
	out, _ := getTimeline(t, s, c, itoaQuery(week1))
	if out.Bucket != "week" || out.From != mon || out.To != mon {
		t.Fatalf("Monday week: bucket=%q from=%d to=%d, want week %d", out.Bucket, out.From, out.To, mon)
	}
	if len(out.Buckets) != 1 || out.Buckets[0].T != mon || out.Buckets[0].High != 1 {
		t.Errorf("Monday week buckets = %+v", out.Buckets)
	}

	week1["wkst"] = "0"
	out, _ = getTimeline(t, s, c, itoaQuery(week1))
	if out.From != sun || len(out.Buckets) != 1 || out.Buckets[0].T != sun {
		t.Errorf("Sunday week: from=%d buckets=%+v, want %d", out.From, out.Buckets, sun)
	}
	week1["wkst"] = "9" // nonsense falls back to Monday
	if out, _ = getTimeline(t, s, c, itoaQuery(week1)); out.From != mon {
		t.Errorf("wkst=9: from=%d, want Monday %d", out.From, mon)
	}

	// content mode: the Sunday→Monday span lands in both weeks
	out, _ = getTimeline(t, s, c, itoaQuery(map[string]string{
		"mode": "content", "bucket": "week", "tz": "0", "from": i64(mon), "to": i64(mon + 2*week),
	}))
	for _, want := range []int64{mon, mon + week} {
		if b := bucketAtT(out, want); b == nil || b.Low != 1 {
			t.Errorf("content week %d = %+v, want the crossing span", want, b)
		}
	}
	if b := bucketAtT(out, mon+2*week); b != nil {
		t.Errorf("content week after the span = %+v, want none", b)
	}
}

// TestTimelineWeekTZ: the week boundary is the viewer's local midnight.
// For UTC−4 an upload at Monday 01:00 UTC is still Sunday evening, so it
// belongs to the week before.
func TestTimelineWeekTZ(t *testing.T) {
	s, c := newPipelineServer(t)
	day := int64(tlDayMs)
	mon := int64(1633392000000) - day                                            // Mon 2021-10-04 00:00 UTC
	insertTL(t, s, "01TL0000000000000000000050", mon+tlHourMs, 0, 0, "critical") // Sun 21:00 local
	insertTL(t, s, "01TL0000000000000000000051", mon+5*tlHourMs, 0, 0, "medium") // Mon 01:00 local
	out, _ := getTimeline(t, s, c, itoaQuery(map[string]string{
		"mode": "upload", "bucket": "week", "tz": "-240", "from": i64(mon - 7*day), "to": i64(mon + 7*day),
	}))
	localMon := mon + 4*tlHourMs // Mon 00:00 local, in UTC
	if b := bucketAtT(out, localMon-7*day); b == nil || b.Critical != 1 || b.Total != 1 {
		t.Errorf("previous local week = %+v, want the Sunday-evening upload; all %+v", b, out.Buckets)
	}
	if b := bucketAtT(out, localMon); b == nil || b.Medium != 1 || b.Total != 1 {
		t.Errorf("local week = %+v, want the Monday upload; all %+v", b, out.Buckets)
	}
}

// TestTimelineFitsWidth: with the canvas width, "All" over two years
// switches to weeks so every column fits and the newest one is drawn;
// on a phone-width canvas where not even weeks fit, the oldest weeks
// drop off and the newest stays. Presets that fit stay in days.
func TestTimelineFitsWidth(t *testing.T) {
	s, c := newPipelineServer(t)
	day := int64(tlDayMs)
	base := int64(1633392000000)
	newest := base + 730*day + 5*tlHourMs
	insertTL(t, s, "01TL0000000000000000000060", base, 0, 0, "low")
	insertTL(t, s, "01TL0000000000000000000061", newest, 0, 0, "critical")

	// no width: the old behaviour, days
	out, _ := getTimeline(t, s, c, "mode=upload&tz=0")
	if out.Bucket != "day" {
		t.Errorf("All without width = %q, want day", out.Bucket)
	}

	// a desktop panel fits two years of weeks; a phone panel does not and
	// gets months (9.4) — nothing is dropped either way
	for _, tc := range []struct {
		width  int
		bucket string
	}{{1246, "week"}, {390, "month"}} {
		out, _ = getTimeline(t, s, c, "mode=upload&tz=0&width="+itoa64(int64(tc.width)))
		bk := newBucketer(tc.bucket, 0, 1)
		if out.Bucket != tc.bucket {
			t.Errorf("width %d: bucket %q, want %s", tc.width, out.Bucket, tc.bucket)
		}
		if cols := bk.columns(out.From, out.To); cols > tlCapacity(tc.width) {
			t.Errorf("width %d: %d columns, capacity %d", tc.width, cols, tlCapacity(tc.width))
		}
		if len(out.Buckets) == 0 {
			t.Fatalf("width %d: no buckets", tc.width)
		}
		last := out.Buckets[len(out.Buckets)-1]
		if last.T != out.To || last.Critical != 1 || bk.key(newest) != out.To {
			t.Errorf("width %d: newest bucket %+v, to %d; want the critical upload in the last column", tc.width, last, out.To)
		}
		if bucketAtT(out, bk.key(base)) == nil || out.Dropped != 0 {
			t.Errorf("width %d: the oldest upload is missing (dropped=%d)", tc.width, out.Dropped)
		}
	}

	// a 90-day preset fits a desktop panel in days, a phone panel in weeks
	q := func(width int) string {
		return itoaQuery(map[string]string{"mode": "upload", "tz": "0", "from": i64(newest - 90*day), "to": i64(newest), "width": itoa64(int64(width))})
	}
	if out, _ = getTimeline(t, s, c, q(1246)); out.Bucket != "day" {
		t.Errorf("90d at 1246px = %q, want day", out.Bucket)
	}
	if out, _ = getTimeline(t, s, c, q(390)); out.Bucket != "week" {
		t.Errorf("90d at 390px = %q, want week", out.Bucket)
	}
	// a short chosen window is still hours
	out, _ = getTimeline(t, s, c, itoaQuery(map[string]string{"mode": "upload", "tz": "0", "from": i64(newest - day), "to": i64(newest), "width": "1246"}))
	if out.Bucket != "hour" {
		t.Errorf("1-day window = %q, want hour", out.Bucket)
	}
}

// TestTimelineMonthBucketsAndOlderReportsNote (9.4, N10): a five-year
// corpus takes month columns where weeks would not fit, aligned to local
// month starts, with every submission drawn; when not even months fit,
// the newest months stay and the response counts what fell off, so the
// canvas can say so instead of hiding it. 7d, 30d and 90d presets are
// untouched.
func TestTimelineMonthBucketsAndOlderReportsNote(t *testing.T) {
	s, c := newPipelineServer(t)
	at := func(y int, m time.Month, d int) int64 { return time.Date(y, m, d, 12, 0, 0, 0, time.UTC).UnixMilli() }
	insertTL(t, s, "01TL0000000000000000000090", at(2021, time.October, 3), at(2021, time.October, 3), at(2021, time.October, 5), "low")
	insertTL(t, s, "01TL0000000000000000000091", at(2024, time.October, 23), at(2024, time.October, 23), at(2024, time.October, 23), "medium")
	insertTL(t, s, "01TL0000000000000000000092", at(2026, time.June, 1), at(2026, time.May, 30), at(2026, time.June, 2), "high")
	insertTL(t, s, "01TL0000000000000000000093", at(2026, time.September, 29), at(2026, time.September, 29), at(2026, time.September, 29), "critical")
	drawn := func(out timelineResponse) int {
		n := 0
		for _, b := range out.Buckets {
			n += b.Total
		}
		return n
	}

	// 258 weeks need more than a desktop panel's 255 columns: months, 60 of them
	for _, width := range []int{1280, 390} {
		out, code := getTimeline(t, s, c, "mode=upload&tz=0&width="+itoa64(int64(width)))
		if code != 200 || out.Bucket != "month" || out.Dropped != 0 || drawn(out) != 4 {
			t.Fatalf("width %d: %d bucket=%q dropped=%d drawn=%d, want months with every submission", width, code, out.Bucket, out.Dropped, drawn(out))
		}
		if out.From != at(2021, time.October, 1)-12*tlHourMs || out.To != at(2026, time.September, 1)-12*tlHourMs {
			t.Errorf("width %d: from %d to %d, want the local month starts", width, out.From, out.To)
		}
		for _, b := range out.Buckets {
			if monthKey(b.T, 0) != b.T {
				t.Errorf("width %d: bucket %d is not a month start", width, b.T)
			}
		}
		if cols := newBucketer("month", 0, 1).columns(out.From, out.To); cols != 60 || cols > tlCapacity(width) {
			t.Errorf("width %d: %d month columns, capacity %d", width, cols, tlCapacity(width))
		}
	}

	// 150 px fits 29 columns: the newest 29 months (May 2024 on) stay, the
	// 2021 upload falls off and is counted
	out, _ := getTimeline(t, s, c, "mode=upload&tz=0&width=150")
	if out.Bucket != "month" || out.Dropped != 1 || drawn(out) != 3 {
		t.Errorf("150 px: bucket=%q dropped=%d drawn=%d, want months, 1 dropped, 3 drawn", out.Bucket, out.Dropped, drawn(out))
	}
	if cols := newBucketer("month", 0, 1).columns(out.From, out.To); cols != tlCapacity(150) || out.To != at(2026, time.September, 1)-12*tlHourMs {
		t.Errorf("150 px: %d columns to %d, want exactly the capacity ending on the newest month", cols, out.To)
	}

	// content mode: a span across a month boundary lands in both months; months step by the calendar
	out, _ = getTimeline(t, s, c, "mode=content&tz=0&width=390")
	if out.Bucket != "month" || bucketAtT(out, monthKey(at(2026, time.May, 30), 0)) == nil || bucketAtT(out, monthKey(at(2026, time.June, 2), 0)) == nil {
		t.Errorf("content months: %+v", out)
	}
	if m := newBucketer("month", 0, 1); m.next(monthKey(at(2024, time.December, 15), 0)) != monthKey(at(2025, time.January, 15), 0) || m.back(monthKey(at(2025, time.January, 15), 0), 13) != monthKey(at(2023, time.December, 15), 0) {
		t.Error("month stepping does not cross the year")
	}
	// a viewer east of UTC keeps its own month starts
	if k := monthKey(at(2024, time.October, 31)+13*tlHourMs, 3*tlHourMs); k != time.Date(2024, time.November, 1, 0, 0, 0, 0, time.UTC).UnixMilli()-3*tlHourMs {
		t.Errorf("monthKey at UTC+3 = %d", k)
	}

	// presets are unchanged: 30 days at desktop width are days
	now := at(2026, time.September, 29)
	out, _ = getTimeline(t, s, c, itoaQuery(map[string]string{"mode": "upload", "tz": "0", "from": i64(now - 30*tlDayMs), "to": i64(now), "width": "1246"}))
	if out.Bucket != "day" || out.Dropped != 0 {
		t.Errorf("30d preset = %q dropped %d, want day", out.Bucket, out.Dropped)
	}
}

// TestTimelineAllSingleDay: "All" over uploads that share one day draws
// dated day columns — a week of them ending on that day — not one
// hour-wide slab across the panel.
func TestTimelineAllSingleDay(t *testing.T) {
	s, c := newPipelineServer(t)
	day := int64(tlDayMs)
	base := int64(1633392000000)
	insertTL(t, s, "01TL0000000000000000000070", base+2*tlHourMs, 0, 0, "high")
	insertTL(t, s, "01TL0000000000000000000071", base+9*tlHourMs, 0, 0, "")
	out, _ := getTimeline(t, s, c, "mode=upload&tz=0&width=1246")
	if out.Bucket != "day" || out.To != base || out.From != base-6*day {
		t.Errorf("All on one day: bucket=%q from=%d to=%d, want day %d..%d", out.Bucket, out.From, out.To, base-6*day, base)
	}
	if len(out.Buckets) != 1 || out.Buckets[0].T != base || out.Buckets[0].Total != 2 {
		t.Errorf("All on one day buckets = %+v", out.Buckets)
	}
}

func TestTLCapacity(t *testing.T) {
	for _, tc := range []struct {
		width int
		want  int64
	}{{0, 0}, {-5, 0}, {1, 1}, {7, 1}, {12, 2}, {1246, 248}, {390, 77}} {
		if got := tlCapacity(tc.width); got != tc.want {
			t.Errorf("tlCapacity(%d) = %d, want %d", tc.width, got, tc.want)
		}
	}
}

func TestTimelineAuth(t *testing.T) {
	s, _ := newPipelineServer(t)
	if res := do(t, s, "GET", "/api/timeline?mode=upload", opts{}); res.StatusCode != 401 {
		t.Errorf("no session = %d, want 401", res.StatusCode)
	}
}

// small query-building helpers kept local to this file
func i64(n int64) string { return itoa64(n) }
func itoaQuery(m map[string]string) string {
	first := true
	out := ""
	for k, v := range m {
		if !first {
			out += "&"
		}
		out += k + "=" + v
		first = false
	}
	return out
}
