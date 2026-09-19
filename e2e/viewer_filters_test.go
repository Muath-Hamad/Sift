//go:build e2e

package e2e

import (
	"testing"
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
