//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestSubmissionsList drives the home page (task 3.1): the parsed mock
// shows up with its device, OS and severity; the search narrows the list
// in place and lands in the URL; the inline delete confirm can be kept;
// the upload section toggles.
func TestSubmissionsList(t *testing.T) {
	s := newSession(t)
	s.login(t)
	id := s.readyMock(t)

	s.run(t, "opening the submissions page",
		chromedp.Navigate(s.URL+"/"),
		chromedp.WaitVisible(`#submissions-list table`, chromedp.ByQuery),
	)
	stage(t, s.tab, "list")
	for _, want := range []string{"samsung SM-G988B", "Android 13", "5.24.7.40", "1 submission"} {
		s.mustContain(t, "the submissions list", want)
	}
	if sev := s.str(t, `document.querySelector('#submissions-list .badge[class*="badge-sev-"]').textContent.trim()`); sev != "medium" {
		t.Errorf("severity badge = %q, want medium", sev)
	}
	if n := s.num(t, `document.querySelectorAll('#submissions-list a[href="/submissions/`+id+`"]').length`); n != 1 {
		t.Errorf("%d links to the submission, want 1", n)
	}

	// the search narrows without a reload and lands in the URL
	setSearch := func(v string) {
		s.run(t, "typing in the search box", chromedp.Evaluate(`(() => { const i = document.querySelector('#list-search'); i.value = `+quote(v)+`; i.dispatchEvent(new Event('input', { bubbles: true })); })()`, nil))
	}
	setSearch("zzz-nothing")
	s.waitFor(t, "the filtered empty state", `document.body.innerText.includes("No submissions match these filters.")`)
	if loc := s.location(t); !strings.Contains(loc, "q=zzz-nothing") {
		t.Errorf("the URL does not carry the search: %s", loc)
	}
	setSearch("arrive late")
	s.waitFor(t, "the row back under a matching search", `document.querySelectorAll('#submissions-list tr[data-id]').length === 1 && document.querySelector('#list-count').textContent.trim() === '1 submission'`)

	// a select narrows too: iOS has no rows, Android has one
	setSelect := func(name, v string) {
		s.run(t, "choosing "+name, chromedp.Evaluate(`(() => { const sel = document.querySelector('select[name="`+name+`"]'); sel.value = `+quote(v)+`; sel.dispatchEvent(new Event('change', { bubbles: true })); })()`, nil))
	}
	setSelect("platform", "ios")
	s.waitFor(t, "no iOS rows", `document.querySelectorAll('#submissions-list tr[data-id]').length === 0`)
	setSelect("platform", "android")
	s.waitFor(t, "the Android row", `document.querySelectorAll('#submissions-list tr[data-id]').length === 1`)

	// the inline delete confirm, kept. The trash button is revealed on row
	// hover (visibility), so a real mouse click lands on the cell under it;
	// dispatch the click on the element itself.
	s.run(t, "clicking the trash button", chromedp.Evaluate(`document.querySelector('#submissions-list button[aria-label="Delete"]').click()`, nil))
	s.waitSelector(t, "the confirm row", `tr[data-confirm]`)
	stage(t, s.tab, "delete-confirm")
	s.click(t, "Keep", `tr[data-confirm] [data-row-dismiss]`)
	s.waitFor(t, "the confirm row gone", `!document.querySelector('tr[data-confirm]') && document.querySelectorAll('#submissions-list tr[data-id]').length === 1`)

	// the upload section toggles
	if !s.holds(`document.querySelector('#upload').hidden`, 0) {
		t.Error("the upload section should start closed once submissions exist")
	}
	s.click(t, "Upload reports", `[data-upload-toggle]`)
	s.waitFor(t, "the upload section open", `!document.querySelector('#upload').hidden`)
	stage(t, s.tab, "upload-open")
}

// TestSubmissionsListReasonFilter (task 10.2): the Android report's
// feedback reason is a select of its own; choosing it keeps the Android
// report and drops the iOS one, which has no feedback form, the URL
// carries it, and "any" brings both back.
func TestSubmissionsListReasonFilter(t *testing.T) {
	s := newSession(t)
	android := s.readyMock(t)
	ios := s.uploadZip(t, iosMockZip)
	s.waitReady(t, ios)

	s.run(t, "opening the submissions page", chromedp.Navigate(s.URL+"/"), chromedp.WaitVisible(`#submissions-list table`, chromedp.ByQuery))
	s.waitFor(t, "both reports", `document.querySelectorAll('#submissions-list tr[data-id]').length === 2`)
	if got := s.str(t, `[...document.querySelectorAll('select[name="reason"] option')].map(o => o.textContent).join("|")`); got != "any|Something's not working" {
		t.Errorf("the Reason select offers %q", got)
	}
	choose := func(v string) {
		s.run(t, "choosing the reason "+v, chromedp.Evaluate(`(() => { const sel = document.querySelector('select[name="reason"]'); sel.value = `+quote(v)+`; sel.dispatchEvent(new Event('change', { bubbles: true })); })()`, nil))
	}
	choose("Something's not working")
	s.waitFor(t, "only the Android report", `document.querySelectorAll('#submissions-list tr[data-id]').length === 1 && document.querySelector('#submissions-list tr[data-id="`+android+`"]') !== null`)
	s.waitText(t, "the count", `document.querySelector('#list-count').textContent.trim()`, "1 submission")
	if got := s.str(t, `new URL(location.href).searchParams.get("reason") ?? ""`); got != "Something's not working" {
		t.Errorf("the URL carries reason=%q", got)
	}
	stage(t, s.tab, "reason-filter")
	// six selects and a long reason do not fit one row at 1280 px: the bar
	// wraps instead of pushing the Reason select and the count off screen
	if got := s.str(t, `(() => { const bar = document.querySelector('.filter-bar'), vw = document.documentElement.clientWidth; const out = [...bar.children].filter(e => e.getBoundingClientRect().right > vw + 0.5).map(e => e.className); return out.join(",") + (document.documentElement.scrollWidth > vw ? " page scrolls sideways" : ""); })()`); got != "" {
		t.Errorf("filter bar items past the right edge: %q", got)
	}
	choose("")
	s.waitFor(t, "both reports again", `document.querySelectorAll('#submissions-list tr[data-id]').length === 2`)
}
