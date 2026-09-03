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
	insertTL(t, s, "01TL0000000000000000000011", base+2*tlHourMs, base, base, "")       // clean
	insertTL(t, s, "01TL0000000000000000000012", base+day+3*tlHourMs, 0, 0, "medium")   // no span
	insertTL(t, s, "01TL0000000000000000000013", base+day+4*tlHourMs, 0, 0, "")         // clean, next day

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
