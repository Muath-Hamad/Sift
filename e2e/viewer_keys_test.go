//go:build e2e

package e2e

import (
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
