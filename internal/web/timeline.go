package web

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/Muath-Hamad/sift/internal/store"
)

// The timeline API (§10, §12), computed from the submissions table
// alone. Buckets are aligned to the viewer's local day or hour: the
// client sends its UTC offset in minutes as `tz`, and a bucket's `t` is
// the UTC millisecond of that local bucket's start, so `new Date(t)` in
// the same browser reads back the right label.
//
//	GET /api/timeline?mode=upload|content&from=&to=&bucket=day|hour&tz=-240
//	  → {"bucket":"day","from":…,"to":…,"buckets":[{"t":…,"clean":…,"low":…,
//	     "medium":…,"high":…,"critical":…,"total":…,"ids":[…]}]}

const (
	tlDayMs  = 86_400_000
	tlHourMs = 3_600_000
	// a submission whose content span is absurd must not spin the
	// bucketing loop; three days of hours or a decade of days is plenty.
	tlMaxBucketsPerRow = 4000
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
	Bucket  string           `json:"bucket"` // "day" | "hour"
	From    int64            `json:"from"`   // first bucket start (aligned)
	To      int64            `json:"to"`     // last bucket start (aligned)
	Buckets []timelineBucket `json:"buckets"`
}

func (s *Server) apiTimeline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mode := "upload"
	if q.Get("mode") == "content" {
		mode = "content"
	}
	tz := int64(intParam(q.Get("tz"), 0)) * 60_000 // minutes east → ms
	from := int64(intParam64(q.Get("from"), 0))
	to := int64(intParam64(q.Get("to"), 0))

	rows, err := s.deps.DB.TimelineRows(r.Context())
	if err != nil {
		s.apiFail(w, "Could not build the timeline.", err)
		return
	}

	// When the window is open, fit it to the data (for "All"): the
	// earliest and latest instant the mode looks at.
	if from == 0 || to == 0 {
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

	// Bucket size: honour an explicit request, else hour for a window of
	// three days or less, day otherwise (§12).
	size := int64(tlDayMs)
	name := "day"
	switch q.Get("bucket") {
	case "hour":
		size, name = tlHourMs, "hour"
	case "day":
		// keep day
	default:
		if to-from <= 3*tlDayMs {
			size, name = tlHourMs, "hour"
		}
	}

	fromKey := bucketKey(from, size, tz)
	toKey := bucketKey(to, size, tz)
	byKey := map[int64]*timelineBucket{}
	for i := range rows {
		row := &rows[i]
		switch mode {
		case "upload":
			k := bucketKey(row.UploadedAt, size, tz)
			if k < fromKey || k > toKey {
				continue
			}
			bucketAt(byKey, k).add(row.ID, row.Severity)
		case "content":
			if row.ContentStart == 0 || row.ContentEnd == 0 {
				continue // no span: contributes to no content bucket
			}
			start := bucketKey(row.ContentStart, size, tz)
			end := bucketKey(row.ContentEnd, size, tz)
			n := 0
			for k := start; k <= end && n < tlMaxBucketsPerRow; k += size {
				n++
				if k < fromKey || k > toKey {
					continue
				}
				bucketAt(byKey, k).add(row.ID, row.Severity)
			}
		}
	}

	resp := timelineResponse{Bucket: name, From: fromKey, To: toKey, Buckets: make([]timelineBucket, 0, len(byKey))}
	for _, b := range byKey {
		resp.Buckets = append(resp.Buckets, *b)
	}
	sort.Slice(resp.Buckets, func(i, j int) bool { return resp.Buckets[i].T < resp.Buckets[j].T })
	writeJSON(w, resp)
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
