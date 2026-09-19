//go:build e2e

package e2e

import (
	"regexp"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// localTime is time.js's one format: local, 24-hour, English, ASCII
// digits — "Sep 18 14:02" (task 8.22, n13).
var localTime = regexp.MustCompile(`^[A-Z][a-z]{2} \d{1,2} \d{2}:\d{2}$`)

// TestPagesAndCopy walks task 8.22 in a browser: every time on the list
// and the submission page reads in the one local format, a click anywhere
// on a list row opens it, and a phone-width nav wraps instead of running
// off the page.
func TestPagesAndCopy(t *testing.T) {
	s := newSession(t)
	s.login(t)
	id := s.readyMock(t)

	s.run(t, "opening the submissions page",
		chromedp.Navigate(s.URL+"/"),
		chromedp.WaitVisible(`#submissions-list table`, chromedp.ByQuery),
	)
	s.waitFor(t, "the list's time localized", `document.querySelector('#submissions-list time[data-local]').dataset.localized === "1"`)
	listTime := strings.TrimSpace(s.str(t, `document.querySelector('#submissions-list time[data-local]').textContent`))
	if !localTime.MatchString(listTime) {
		t.Errorf("the list's upload time reads %q, want local 24-hour like \"Sep 18 14:02\"", listTime)
	}

	// n19: the whole row opens the submission, not only the device link
	s.click(t, "the row's OS cell", `#submissions-list tr[data-id] td:nth-child(3)`)
	s.waitFor(t, "the submission page", `location.pathname === "/submissions/`+id+`"`)
	s.waitFor(t, "the header's time localized", `document.querySelector('#header-panel time[data-local]')?.dataset.localized === "1"`)
	pageTime := strings.TrimSpace(s.str(t, `document.querySelector('#header-panel time[data-local]').textContent`))
	if pageTime != listTime {
		t.Errorf("the submission page says %q where the list says %q; one format everywhere", pageTime, listTime)
	}

	// n17: at phone width the nav wraps inside the viewport
	s.run(t, "narrowing to a phone", chromedp.EmulateViewport(400, 800), chromedp.Navigate(s.URL+"/"))
	s.waitSelector(t, "the nav", "nav.nav")
	if !s.holds(`(() => { const n = document.querySelector('nav.nav'); const r = n.lastElementChild.getBoundingClientRect(); return n.scrollWidth <= n.clientWidth && r.right <= window.innerWidth; })()`, 0) {
		t.Error("the nav runs past a 400 px viewport")
	}
	stage(t, s.tab, "phone-nav")
}

// TestRuleDeleteConfirms is n18: deleting a rule asks first, like
// deleting a submission, and Keep leaves the rule where it was.
func TestRuleDeleteConfirms(t *testing.T) {
	s := newSession(t)
	s.login(t)
	s.run(t, "opening the rules page", chromedp.Navigate(s.URL+"/rules"))
	s.waitSelector(t, "the rules table", "#rules-list")
	settled(t, s, "the table before cloning")
	s.click(t, "cloning a built-in", `#rule-1 .row-actions .btn`)
	s.waitFor(t, "the copy to appear", rowActions("Copy of Java crash")+` !== ""`)
	settled(t, s, "the pane after cloning")

	deleteBtn := `(() => [...document.querySelectorAll("#rules-list tbody tr")].find(r => r.cells[2]?.textContent.trim() === "Copy of Java crash").querySelector(".row-actions .btn:last-child"))()`
	s.run(t, "asking to delete the copy", chromedp.Evaluate(deleteBtn+`.click()`, nil))
	s.waitSelector(t, "the confirm row", `#rules-list tr[data-confirm]`)
	s.mustContain(t, "the confirm row", "Delete the rule “Copy of Java crash”?")
	stage(t, s.tab, "rule-delete-confirm")
	settled(t, s, "the confirm row")
	s.click(t, "Keep", `#rules-list tr[data-confirm] .actions .btn:not(.btn-danger)`)
	s.waitFor(t, "the question gone and the rule kept", `!document.querySelector('#rules-list tr[data-confirm]') && `+rowActions("Copy of Java crash")+` === "Edit,Delete"`)

	settled(t, s, "the pane after Keep")
	s.run(t, "asking again", chromedp.Evaluate(deleteBtn+`.click()`, nil))
	s.waitSelector(t, "the confirm row again", `#rules-list tr[data-confirm]`)
	settled(t, s, "the confirm row again")
	s.click(t, "Delete", `#rules-list tr[data-confirm] .btn-danger`)
	s.waitFor(t, "the rule gone", rowActions("Copy of Java crash")+` === ""`)
	s.mustContain(t, "after deleting", "Rule deleted.")
}
