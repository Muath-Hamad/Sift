package web

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/Muath-Hamad/sift/internal/store"
)

// The timeline API (§10, §12), computed from the submissions table
// alone. Buckets are aligned to the viewer's local hour, day or week: the
// client sends its UTC offset in minutes as `tz` (and, for weeks, the
// weekday its locale starts a week on as `wkst`, 0 = Sunday … 6 =
// Saturday, Monday when absent), and a bucket's `t` is the UTC
// millisecond of that local bucket's start, so `new Date(t)` in the same
// browser reads back the right label.
//
//	GET /api/timeline?mode=upload|content&from=&to=&bucket=hour|day|week|month&tz=-240&wkst=1&width=1246
//	  → {"bucket":"day","from":…,"to":…,"dropped":0,"buckets":[{"t":…,"clean":…,"low":…,
//	     "medium":…,"high":…,"critical":…,"total":…,"ids":[…]}]}
//
// `width` is the canvas width in CSS pixels. With it, and no explicit
// bucket, the server picks the finest bucket whose columns all fit
// (design spec §9: a column is at least 3 px plus a 2 px gap), so a long
// "All" never clips its newest days off the right edge: days, then weeks,
// then months (task 9.4). When not even months fit, the window keeps its
// newest end, drops the oldest months, and says how many submissions
// that left out in `dropped`, so the canvas can say so too.

const (
	tlDayMs  = 86_400_000
	tlHourMs = 3_600_000
	tlWeekMs = 7 * tlDayMs
	// a submission whose content span is absurd must not spin the
	// bucketing loop; three days of hours or a decade of days is plenty.
	tlMaxBucketsPerRow = 4000

	// the canvas geometry the column budget follows (components.css
	// .timeline-canvas / .tl-col): 2 px side padding each side, a 2 px
	// column gap, a 3 px minimum column.
	tlColPx = 3
	tlGapPx = 2
	tlPadPx = 4
	// an "All" window narrower than this many days is widened to it (the
	// newest end kept), so one busy day draws as a dated column among
	// neighbours rather than one hour-wide slab across the panel.
	tlMinFitDays = 7
)

type timelineBucket struct {
	T        int64    `json:"t"`
	Clean    int      `json:"clean"`
	Low      int      `json:"low"`
	Medium   int      `json:"medium"`
	High     int      `json:"high"`
	Critical int      `json:"critical"`
	Total    int      `json:"total"`
	IDs      []string `json:"ids"`
}

func (b *timelineBucket) add(id, severity string) {
	switch severity {
	case "critical":
		b.Critical++
	case "high":
		b.High++
	case "medium":
		b.Medium++
	case "low":
		b.Low++
	default:
		b.Clean++
	}
	b.Total++
	if len(b.IDs) < 200 { // enough to be useful; bounds the payload
		b.IDs = append(b.IDs, id)
	}
}

type timelineResponse struct {
	Bucket  string           `json:"bucket"`  // "hour" | "day" | "week" | "month"
	From    int64            `json:"from"`    // first bucket start (aligned)
	To      int64            `json:"to"`      // last bucket start (aligned)
	Dropped int              `json:"dropped"` // submissions older than the window, left out because not even months fit (9.4)
	Buckets []timelineBucket `json:"buckets"`
}

// bucketer maps an instant to the start of its local bucket.
type bucketer struct {
	name string // "hour" | "day" | "week" | "month"
	size int64  // ms; a week is a fixed seven days in a fixed-offset zone; 0 for months, which vary
	tz   int64  // ms east of UTC
	wkst int64  // first weekday of a week, 0 = Sunday
}

func newBucketer(name string, tz, wkst int64) bucketer {
	b := bucketer{name: name, tz: tz, wkst: wkst}
	switch name {
	case "hour":
		b.size = tlHourMs
	case "week":
		b.size = tlWeekMs
	case "month":
		b.size = 0
	default:
		b.name, b.size = "day", tlDayMs
	}
	return b
}

func (b bucketer) key(ms int64) int64 {
	switch b.name {
	case "week":
		return weekKey(ms, b.tz, b.wkst)
	case "month":
		return monthKey(ms, b.tz)
	}
	return bucketKey(ms, b.size, b.tz)
}

// next is the start of the bucket after the one starting at k.
func (b bucketer) next(k int64) int64 {
	if b.name == "month" {
		return monthShift(k, b.tz, 1)
	}
	return k + b.size
}

// back is the start of the bucket n buckets before the one starting at k.
func (b bucketer) back(k, n int64) int64 {
	if b.name == "month" {
		return monthShift(k, b.tz, -int(n))
	}
	return k - n*b.size
}

// columns is how many buckets the window [from, to] draws.
func (b bucketer) columns(from, to int64) int64 {
	if b.name == "month" {
		a, z := localTime(b.key(from), b.tz), localTime(b.key(to), b.tz)
		return int64((z.Year()-a.Year())*12+int(z.Month())-int(a.Month())) + 1
	}
	return (b.key(to)-b.key(from))/b.size + 1
}

// localTime is the instant ms read in the fixed offset tz, as a UTC
// time.Time whose calendar fields are the local ones.
func localTime(ms, tz int64) time.Time {
	return time.UnixMilli(ms + tz).UTC()
}

// monthKey is the UTC millisecond of the start of the local month that
// contains ms.
func monthKey(ms, tz int64) int64 {
	t := localTime(ms, tz)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).UnixMilli() - tz
}

// monthShift moves a month start by n months (n may be negative).
func monthShift(k, tz int64, n int) int64 {
	t := localTime(k, tz)
	return time.Date(t.Year(), t.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC).UnixMilli() - tz
}

// tlCapacity is how many columns fit a canvas width px wide, 0 when the
// client did not say (no fitting then).
func tlCapacity(width int) int64 {
	if width <= 0 {
		return 0
	}
	n := int64(width-tlPadPx+tlGapPx) / (tlColPx + tlGapPx)
	if n < 1 {
		n = 1
	}
	return n
}

func (s *Server) apiTimeline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mode := "upload"
	if q.Get("mode") == "content" {
		mode = "content"
	}
	tz := int64(intParam(q.Get("tz"), 0)) * 60_000 // minutes east → ms
	wkst := int64(intParam(q.Get("wkst"), 1))
	if wkst < 0 || wkst > 6 {
		wkst = 1
	}
	capacity := tlCapacity(intParam(q.Get("width"), 0))
	from := int64(intParam64(q.Get("from"), 0))
	to := int64(intParam64(q.Get("to"), 0))

	rows, err := s.deps.DB.TimelineRows(r.Context())
	if err != nil {
		s.apiFail(w, "Could not build the timeline.", err)
		return
	}

	// When the window is open, fit it to the data (for "All"): the
	// earliest and latest instant the mode looks at, at least
	// tlMinFitDays wide with the newest end kept.
	open := from == 0 || to == 0
	if open {
		lo, hi, ok := dataRange(rows, mode)
		if !ok {
			now := time.Now().UnixMilli()
			lo, hi = now-30*tlDayMs, now
		}
		if from == 0 {
			from = lo
		}
		if to == 0 {
			to = hi
		}
	}
	if to < from {
		from, to = to, from
	}
	if open && to-from < (tlMinFitDays-1)*tlDayMs {
		from = to - (tlMinFitDays-1)*tlDayMs
	}

	bk, from, clamped := chooseBucket(q.Get("bucket"), from, to, open, capacity, tz, wkst)

	fromKey := bk.key(from)
	toKey := bk.key(to)
	byKey := map[int64]*timelineBucket{}
	dropped := 0
	for i := range rows {
		row := &rows[i]
		switch mode {
		case "upload":
			k := bk.key(row.UploadedAt)
			if k < fromKey && clamped {
				dropped++ // a submission the window had to leave out (9.4)
			}
			if k < fromKey || k > toKey {
				continue
			}
			bucketAt(byKey, k).add(row.ID, row.Severity)
		case "content":
			if row.ContentStart == 0 || row.ContentEnd == 0 {
				continue // no span: contributes to no content bucket
			}
			start := bk.key(row.ContentStart)
			end := bk.key(row.ContentEnd)
			if end < fromKey && clamped {
				dropped++
			}
			n := 0
			for k := start; k <= end && n < tlMaxBucketsPerRow; k = bk.next(k) {
				n++
				if k < fromKey || k > toKey {
					continue
				}
				bucketAt(byKey, k).add(row.ID, row.Severity)
			}
		}
	}

	resp := timelineResponse{Bucket: bk.name, From: fromKey, To: toKey, Dropped: dropped, Buckets: make([]timelineBucket, 0, len(byKey))}
	for _, b := range byKey {
		resp.Buckets = append(resp.Buckets, *b)
	}
	sort.Slice(resp.Buckets, func(i, j int) bool { return resp.Buckets[i].T < resp.Buckets[j].T })
	writeJSON(w, resp)
}

// chooseBucket picks the bucket size for the window and returns it with
// the window's start, clamped forward when the coarsest bucket still
// overflows (the third result says so). An explicit hour/day/week/month
// is honoured. Otherwise: hour for a chosen window of three days or less
// (§12), day, week, then month (9.4) — the first whose columns fit
// capacity. When not even months fit, the start moves forward so the
// newest month is still drawn (the oldest are the ones that fall off,
// and the response counts what they held). "All" (open) never starts at
// hours: its columns are days or longer, dated on the axis.
func chooseBucket(explicit string, from, to int64, open bool, capacity, tz, wkst int64) (bucketer, int64, bool) {
	var names []string
	switch explicit {
	case "hour", "day", "week", "month":
		names = []string{explicit}
	default:
		if !open && to-from <= 3*tlDayMs {
			names = append(names, "hour")
		}
		names = append(names, "day", "week", "month")
	}
	var bk bucketer
	for _, n := range names {
		bk = newBucketer(n, tz, wkst)
		if capacity == 0 || bk.columns(from, to) <= capacity {
			return bk, from, false
		}
	}
	// the coarsest still overflows: keep the newest capacity columns
	if newest := bk.back(bk.key(to), capacity-1); newest > from {
		return bk, newest, true
	}
	return bk, from, false
}

// weekKey is the UTC millisecond of the start of the local week (first
// day wkst, 0 = Sunday) that contains ms.
func weekKey(ms, tz, wkst int64) int64 {
	local := ms + tz
	day := (local - mod(local, tlDayMs)) / tlDayMs // local days since the epoch
	dow := mod(day+4, 7)                           // 1970-01-01 was a Thursday
	start := day - mod(dow-wkst, 7)
	return start*tlDayMs - tz
}

// intParam64 parses a signed epoch-ms parameter, falling back to def.
func intParam64(s string, def int64) int64 {
	if s == "" {
		return def
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func bucketAt(m map[int64]*timelineBucket, k int64) *timelineBucket {
	b := m[k]
	if b == nil {
		b = &timelineBucket{T: k}
		m[k] = b
	}
	return b
}

// bucketKey is the UTC millisecond of the local bucket that contains ms.
// localMs is ms shifted into the viewer's zone; we floor it to the bucket
// and shift back to UTC.
func bucketKey(ms, size, tz int64) int64 {
	local := ms + tz
	start := local - mod(local, size)
	return start - tz
}

// mod is a floored modulo so negative instants bucket correctly.
func mod(a, b int64) int64 {
	m := a % b
	if m < 0 {
		m += b
	}
	return m
}

// dataRange is the earliest and latest instant the mode considers.
func dataRange(rows []store.TimelineRow, mode string) (lo, hi int64, ok bool) {
	for i := range rows {
		r := &rows[i]
		var a, b int64
		if mode == "content" {
			if r.ContentStart == 0 || r.ContentEnd == 0 {
				continue
			}
			a, b = r.ContentStart, r.ContentEnd
		} else {
			a, b = r.UploadedAt, r.UploadedAt
		}
		if !ok || a < lo {
			lo = a
		}
		if !ok || b > hi {
			hi = b
		}
		ok = true
	}
	return lo, hi, ok
}
