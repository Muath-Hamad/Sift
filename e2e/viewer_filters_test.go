//go:build e2e

package e2e

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// entryCount is the viewer toolbar's "N of M entries" text.
const entryCount = `document.querySelector("#entry-count").textContent.trim()`

// TestThreadFilterMain is 8.15 (M9): on the Android oracle the Thread
// filter's "2 main" shows the 86 entries LOGGER writes as [main].
func TestThreadFilterMain(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)
	s.waitText(t, "the unfiltered count", entryCount, "340 entries")

	s.eval(t, `(() => {
		const sel = document.querySelector("#thread-select");
		const opt = [...sel.options].find(o => o.textContent === "2 main");
		sel.value = opt.value;
		sel.dispatchEvent(new Event("change", {bubbles: true}));
		return true;
	})()`, nil)
	s.waitText(t, `the count under "2 main"`, entryCount, "86 of 340 entries")
	s.waitFor(t, "the rows to be main's", `(() => { const rows = [...document.querySelectorAll("#viewer .rows .row[data-n]")]; return rows.length > 0 && rows.every(r => r.querySelector(".thr").textContent === "[main]"); })()`)
	if got := s.str(t, `new URL(location.href).searchParams.get("thread")`); got != "main" {
		t.Errorf("the URL records thread=%q, want main", got)
	}
}

// topRow is the file line of the first row in the viewer's view.
const topRow = `(() => {
	const edge = document.querySelector("#viewer").getBoundingClientRect().top + 1;
	const r = [...document.querySelectorAll("#viewer .rows .row[data-e]")].find(r => r.getBoundingClientRect().bottom > edge);
	return r ? r.dataset.n : "";
})()`

// firstVisibleFrom asks the lines API which entry the filters in query
// show first at or after line n, as the viewer would anchor on it.
func (s *session) firstVisibleFrom(t *testing.T, id, query string, n int) string {
	t.Helper()
	var got string
	expr := fmt.Sprintf(`fetch("/api/submissions/%s/lines?section=logger&fold=1&limit=1&line=%d&%s").then(r => r.json()).then(d => String(d.lines[0].n))`, id, n, query)
	if err := chromedp.Run(s.ctx, chromedp.Evaluate(expr, &got, awaitPromise)); err != nil {
		t.Fatalf("asking the lines API for line %d under %s: %v", n, query, err)
	}
	return got
}

// TestFilterChangeKeepsTheReadersPlace is 8.17 (M11): scrolled into the
// middle of the Android oracle's LOGGER, turning D off keeps the top
// entry at the top of the view (or the nearest entry after it the
// filters show), instead of going back to line 669; a tag filter does
// the same. The anchor is mid-log so that the end of the list never
// clamps the scroll.
func TestFilterChangeKeepsTheReadersPlace(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)
	s.waitText(t, "the unfiltered count", entryCount, "340 entries")

	s.scrollToLine(t, id, 880)
	top, err := strconv.Atoi(s.str(t, topRow))
	if err != nil {
		t.Fatal(err)
	}

	want := s.firstVisibleFrom(t, id, "levels=VIWE", top)
	s.clickUntil(t, "turning D off", `#viewer-toolbar [data-level="D"]`,
		`document.querySelector('#viewer-toolbar [data-level="D"]').getAttribute("aria-pressed") === "false"`)
	s.waitFor(t, "the filtered count", `document.querySelector("#entry-count").textContent.includes(" of 340")`)
	s.waitText(t, "the top line after turning D off", topRow, want)

	// a tag filter, from a fresh view scrolled to line 760: the first
	// JobRunner entry after it (789) comes to the top, with enough
	// JobRunner entries after it that the list does not clamp the scroll
	s.openViewer(t, id)
	s.scrollToLine(t, id, 760)
	top, err = strconv.Atoi(s.str(t, topRow))
	if err != nil {
		t.Fatal(err)
	}
	want = s.firstVisibleFrom(t, id, "tags=JobRunner", top)
	if want == strconv.Itoa(top) {
		t.Fatalf("line %d is JobRunner's own; the test needs an anchor the tag hides", top)
	}
	s.click(t, "adding a tag", `#viewer-toolbar [data-add-tag]`)
	s.waitSelector(t, "the tag input", "#tag-chips input")
	s.run(t, "typing the tag", chromedp.SendKeys("#tag-chips input", "JobRunner"+kb.Enter, chromedp.ByQuery))
	s.waitText(t, "the filtered count", entryCount, "57 of 340 entries")
	s.waitText(t, "the top line after the tag filter", topRow, want)
}

// scrollToLine scrolls the viewer so the entry holding line n is at the top.
func (s *session) scrollToLine(t *testing.T, id string, n int) {
	t.Helper()
	s.eval(t, fmt.Sprintf(`fetch("/api/submissions/%s/lines?section=logger&fold=1&limit=1&line=%d").then(r => r.json()).then(d => { document.querySelector("#viewer").scrollTop = d.offset * 20; return true; })`, id, n), nil)
	s.waitFor(t, fmt.Sprintf("the view to scroll to line %d", n), fmt.Sprintf(`Number(%s) >= %d - 3 && Number(%s) <= %d`, topRow, n, topRow, n))
}
