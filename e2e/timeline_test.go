//go:build e2e

package e2e

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// seedTimeline inserts ready submissions on given day-offsets from now,
// straight into the store, so the timeline has several buckets to draw.
func seedTimeline(t *testing.T, s *session, offsets ...int) {
	t.Helper()
	sev := []string{"", "medium", "critical", "high", "low"}
	now := time.Now()
	for i, off := range offsets {
		up := now.AddDate(0, 0, off).UnixMilli()
		_, err := s.DB.Writer().ExecContext(context.Background(),
			`INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, platform, parse_status, worst_severity)
			 VALUES (?, ?, 'x.zip', 'zip', ?, 100, 'android', 'ready', NULLIF(?,''))`,
			pad(i), up, "sha-tl-"+pad(i), sev[i%len(sev)])
		if err != nil {
			t.Fatal(err)
		}
	}
}

func pad(i int) string {
	s := "01TLE20000000000000000000000"
	n := []byte(s[:26])
	n[25] = byte('A' + i%26)
	n[24] = byte('A' + (i/26)%26)
	return string(n)
}

// TestTimeline drives the submissions timeline (task 3.3): the empty
// axis, then bars once submissions exist, a hover tooltip, a click that
// selects a day and filters the list, keyboard selection, and Clear.
func TestTimeline(t *testing.T) {
	s := newSession(t)
	s.login(t)

	// 0 submissions: the axis renders with the empty sentence, not hidden
	s.run(t, "opening an empty submissions page",
		chromedp.Navigate(s.URL+"/"),
		chromedp.WaitVisible(`#timeline`, chromedp.ByQuery),
	)
	s.waitFor(t, "the empty timeline sentence", `!!document.querySelector('#timeline .tl-empty')`)
	stage(t, s.tab, "empty")

	// several submissions across the last week and a half
	seedTimeline(t, s, 0, -1, -3, -6, -9)
	s.run(t, "reloading with data", chromedp.Navigate(s.URL+"/?range=30d"))
	s.waitFor(t, "timeline columns with bars", `document.querySelectorAll('#timeline .tl-col').length > 0 && document.querySelectorAll('#timeline .tl-col i').length >= 5`)
	stage(t, s.tab, "bars")
	if s.num(t, `document.querySelectorAll('#timeline .tl-max').length`) != 1 {
		t.Error("the max line is missing")
	}

	// hover the last column (today) → tooltip names a submission
	s.run(t, "hovering the last column", chromedp.Evaluate(`(() => {
		const cols = document.querySelectorAll('#timeline .tl-col');
		const c = cols[cols.length - 1];
		const r = c.getBoundingClientRect();
		c.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, clientX: r.left + r.width/2, clientY: r.top + 10 }));
	})()`, nil))
	s.waitFor(t, "the tooltip", `(() => { const tt = document.querySelector('#timeline .tooltip'); return tt && !tt.hidden && /submission/.test(tt.textContent); })()`)

	// click the last column: it selects that day and filters the list
	s.run(t, "clicking the last column", chromedp.Evaluate(`(() => {
		const cols = document.querySelectorAll('#timeline .tl-col');
		const c = cols[cols.length - 1];
		const r = c.getBoundingClientRect();
		const opts = { bubbles: true, clientX: r.left + r.width/2, clientY: r.top + 10, pointerId: 1 };
		c.dispatchEvent(new PointerEvent('pointerdown', opts));
		c.dispatchEvent(new PointerEvent('pointerup', opts));
	})()`, nil))
	s.waitFor(t, "the selection line", `(() => { const l = document.querySelector('[data-tl-selected]'); return l && !l.hidden && /Selected:/.test(l.textContent); })()`)
	s.waitFor(t, "the URL carries a custom range", `location.search.includes('from=') && location.search.includes('to=')`)
	s.waitFor(t, "a selection band is drawn", `!!document.querySelector('#timeline .tl-sel')`)
	stage(t, s.tab, "selected")
	// today's submission is clean (offset 0, severity index 0) and stays in the list
	s.waitFor(t, "the list narrowed to the selected day", `document.querySelectorAll('#submissions-list tr[data-id]').length === 1`)

	// keyboard: ArrowLeft on the focused canvas moves the selection a day back
	fromBefore := s.str(t, `new URLSearchParams(location.search).get('from')`)
	s.run(t, "arrowing the selection left",
		chromedp.Focus(`#timeline`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('#timeline').dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true }))`, nil),
	)
	s.waitFor(t, "the selection moved", `new URLSearchParams(location.search).get('from') != `+quote(fromBefore))

	// Clear returns to the full range
	s.click(t, "Clear", `[data-tl-selected] button`)
	s.waitFor(t, "the selection cleared", `(() => { const l = document.querySelector('[data-tl-selected]'); return !l || l.hidden; })()`)
	s.waitFor(t, "the list shows every submission again", `document.querySelectorAll('#submissions-list tr[data-id]').length === 5`)

	// the mode toggle re-fetches without error
	s.click(t, "By log date", `.timeline-toolbar .seg button[value="content"]`)
	s.waitFor(t, "content mode active", `document.querySelector('.timeline-toolbar .seg button[value="content"]').getAttribute('aria-pressed') === 'true'`)
}

// newestVisible is true when the timeline draws its last column, with
// bars, inside the canvas, and nothing overflows sideways (8.20).
const newestVisible = `(() => {
	const root = document.querySelector('#timeline');
	const cols = root ? root.querySelectorAll('.tl-col') : [];
	if (!cols.length) return false;
	const last = cols[cols.length - 1];
	const r = root.getBoundingClientRect(), c = last.getBoundingClientRect();
	return root.scrollWidth <= root.clientWidth && c.width >= 3 && c.right <= r.right + 0.5 &&
		last.querySelectorAll('i').length > 0;
})()`

// TestTimelineLongRange is the 8.20 acceptance: "All" over two years of
// uploads switches to week buckets, so the newest submission's column is
// drawn inside the canvas with no sideways scroll — at desktop width and
// at phone width — and the tooltip names the week.
func TestTimelineLongRange(t *testing.T) {
	s := newSession(t)
	s.login(t)
	seedTimeline(t, s, 0, -200, -400, -730)

	s.run(t, "opening All", chromedp.Navigate(s.URL+"/"))
	s.waitFor(t, "the newest column is drawn inside the canvas", newestVisible)
	stage(t, s.tab, "long-range")

	s.run(t, "hovering the newest column", chromedp.Evaluate(`(() => {
		const cols = document.querySelectorAll('#timeline .tl-col');
		const c = cols[cols.length - 1];
		const r = c.getBoundingClientRect();
		c.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, clientX: r.left + r.width/2, clientY: r.top + 10 }));
	})()`, nil))
	s.waitFor(t, "a week tooltip", `(() => { const tt = document.querySelector('#timeline .tooltip'); return tt && !tt.hidden && /^Week of .* · 1 submission/.test(tt.textContent); })()`)

	// phone width: the canvas narrows, the timeline refetches for it
	before := s.num(t, `document.querySelector('#timeline').clientWidth`)
	s.run(t, "narrowing to a phone", chromedp.EmulateViewport(390, 800))
	s.waitFor(t, "the canvas narrowed", `document.querySelector('#timeline').clientWidth < `+strconv.Itoa(before))
	s.waitFor(t, "the newest column is still drawn at phone width", newestVisible)
	stage(t, s.tab, "long-range-phone")
}
