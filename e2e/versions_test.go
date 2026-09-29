//go:build e2e

package e2e

import (
	"testing"
)

// TestSpansAnUpdateLinksToTheNewVersion (task 10.5): the oracle's header
// says the log spans an update, 5.24.7.37 → 5.24.7.40, and the newer
// version takes the reader to line 1017, the first it wrote, with the
// cursor on it.
func TestSpansAnUpdateLinksToTheNewVersion(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)

	const row = `document.querySelector("#header-panel .spans-update")`
	if got := s.str(t, row+`.querySelector(".k").textContent + " | " + `+row+`.querySelector(".v").textContent`); got != "Spans an update | 5.24.7.37 → 5.24.7.40" {
		t.Errorf("the header row reads %q", got)
	}
	stage(t, s.tab, "spans-update")
	s.click(t, "following the newer version", `#header-panel .spans-update a`)
	s.waitFor(t, "line 1017 under the cursor", `document.querySelector('#viewer .rows .row.cursor[data-n="1017"]') !== null`)
	if got := s.str(t, `document.querySelector('#viewer .rows .row.cursor[data-n="1017"] .msg').textContent`); got == "" {
		t.Error("the cursor row has no message")
	}
	if got := s.str(t, `new URL(location.href).searchParams.get("line")`); got != "1017" {
		t.Errorf("the URL carries line=%q", got)
	}
}
