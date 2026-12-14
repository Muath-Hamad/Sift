//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// The message-only fixtures: the mock reports' zips without their logs
// (task 13.4).
const (
	androidMessageZip = "../testdata/android/message-only.zip"
	iosMessageZip     = "../testdata/ios/message-only.zip"
)

// TestMessageOnlyUpload uploads a report that holds only the tester's
// message (task 13.4) through the real file input. It is kept, opens on a
// page with the message and no viewer, and the list keeps it apart from
// the reports with logs until the Kind select asks for it.
func TestMessageOnlyUpload(t *testing.T) {
	s := newSession(t)
	s.login(t)

	// uploadZip follows the receipt's Open link; this report never parses,
	// so nothing here waits for "ready"
	id := s.uploadZip(t, androidMessageZip)
	stage(t, s.tab, "message-only-report")
	panel := strings.Join(strings.Fields(s.str(t, `document.querySelector("#header-panel").innerText`)), " ")
	for _, want := range []string{"Status message only", "File message-only.zip", "Messages arrive late unless I open the app"} {
		if !strings.Contains(panel, want) {
			t.Errorf("the header does not show %q; it reads: %s", want, clip(panel, 400))
		}
	}
	s.mustContain(t, "the report page", "This report holds only the tester's message")
	if n := s.num(t, `document.querySelectorAll('#tabs, #viewer, a[href$="/download"], [hx-trigger*="every"]').length`); n != 0 {
		t.Errorf("the page has %d of tabs, viewer, download or a poll; want none", n)
	}

	// the list leaves it out and says where it is
	s.run(t, "returning to the list", chromedp.Navigate(s.URL+"/"), chromedp.WaitVisible(`#submissions-list`, chromedp.ByQuery))
	if n := s.num(t, `document.querySelectorAll('tr[data-id="`+id+`"]').length`); n != 0 {
		t.Error("the default list shows the message-only report")
	}
	s.mustContain(t, "the empty state", "No reports with logs.")

	// the Kind select brings it in, with a chip
	s.run(t, "choosing messages only", chromedp.Evaluate(`(() => { const sel = document.querySelector('select[name="kind"]'); sel.value = "messages"; sel.dispatchEvent(new Event('change', { bubbles: true })); })()`, nil))
	s.waitFor(t, "the message row", `!!document.querySelector('tr[data-id="`+id+`"]')`)
	s.mustContain(t, "the chip", "messages only")
	if got := s.str(t, `document.querySelector('tr[data-id="`+id+`"] .badge[class*="badge-status-"]').textContent.trim()`); got != "message only" {
		t.Errorf("the row's badge reads %q", got)
	}
	stage(t, s.tab, "messages-only-list")
}

// TestGalleryMessageOnly photographs the list of message-only reports and
// one of them (13.4), on a server of its own so the main gallery's lists
// keep their seven reports.
func TestGalleryMessageOnly(t *testing.T) {
	dir, themes := galleryDir(t)
	s := newSession(t)
	g := &gallery{t: t, s: s, dir: dir}
	g.viewport(1440, 900)
	s.login(t)
	s.uploadZip(t, iosMessageZip)
	id := s.uploadZip(t, androidMessageZip)
	g.page("/?kind=messages", `#submissions-list tr[data-id]`)
	g.snapAll("31-messages-only-list", false, themes)
	g.page("/submissions/"+id, "#header-panel")
	g.snapAll("32-message-only-report", false, themes)
}
