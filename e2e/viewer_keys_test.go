//go:build e2e

package e2e

import (
	"strconv"
	"testing"

	"github.com/chromedp/chromedp"
)

// cursorLine is the file line of the viewer's cursor row, or "".
const cursorLine = `(document.querySelector("#viewer .rows .row.cursor")?.dataset.n ?? "")`

// TestEventKeysStepOverMultiLineEvents is 8.14 (M8): on the Android
// oracle the exception on line 833 spans several lines, and ] from it
// used to fold back into the same entry. ] now walks the distinct events
// 833 → 924 → 935 → 970 and [ walks back.
func TestEventKeysStepOverMultiLineEvents(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.run(t, "opening the log at line 833", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=833"))
	s.waitText(t, "the cursor on line 833", cursorLine, "833")

	for _, want := range []string{"924", "935", "970"} {
		s.run(t, "pressing ]", chromedp.SendKeys("#viewer", "]", chromedp.ByID))
		s.waitText(t, "] to reach line "+want, cursorLine, want)
	}
	for _, want := range []string{"935", "924", "833"} {
		s.run(t, "pressing [", chromedp.SendKeys("#viewer", "[", chromedp.ByID))
		s.waitText(t, "[ to reach line "+want, cursorLine, want)
	}
}

// foldInView reports whether the fold control on line 833 lies wholly
// inside the viewer's visible box and is the element at its own centre.
const foldInView = `(() => {
	const f = document.querySelector('#viewer .rows .row[data-n="833"] .fold');
	if (!f) return false;
	const r = f.getBoundingClientRect(), v = document.querySelector("#viewer").getBoundingClientRect();
	if (r.width === 0 || r.left < v.left || r.right > v.right || r.right > window.innerWidth) return false;
	const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
	return !!hit && f.contains(hit);
})()`

// TestFoldControlIsNeverClipped is 8.16 (M10): the "+N frames" control of
// the exception on line 833 is inside the viewport at 1280 and 1024 px
// wide, and clicking it expands the stack.
func TestFoldControlIsNeverClipped(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	for _, w := range []int64{1280, 1024} {
		s.run(t, "sizing the window", chromedp.EmulateViewport(w, viewportH))
		s.run(t, "opening the log at line 833", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=833"))
		s.waitText(t, "the cursor on line 833", cursorLine, "833")
		s.waitFor(t, "the fold control on line 833 to be in view at "+itoa(w)+" px", foldInView)
	}
	s.clickUntil(t, "expanding the stack", `#viewer .rows .row[data-n="833"] .fold`,
		`document.querySelector('#viewer .rows .row[data-n="833"] .fold')?.getAttribute("aria-expanded") === "true"`)
	s.waitFor(t, "the stack's frames", `document.querySelectorAll("#viewer .rows .row.frame").length > 0`)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
