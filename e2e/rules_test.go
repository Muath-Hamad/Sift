//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/Muath-Hamad/sift/internal/analyze"
)

// TestRules is the 5.5 acceptance in a browser: an invalid regex shows
// the compiler's own message and refuses to save, fixing it re-enables
// Save, and a cloned built-in becomes an ordinary editable rule.
func TestRules(t *testing.T) {
	s := newSession(t)
	s.login(t)

	s.run(t, "opening the rules page", chromedp.Navigate(s.URL+"/rules"))
	s.waitSelector(t, "the rules table", "#rules-list")
	if n := s.num(t, `document.querySelectorAll("#rules-list tbody tr").length`); n != len(analyze.Builtins()) {
		t.Errorf("the table has %d rows, want the %d built-ins", n, len(analyze.Builtins()))
	}
	s.mustContain(t, "the rules page", "Java crash")
	s.mustContain(t, "the rules page", "No custom rules. Clone a built-in or add a new one.")
	if n := s.num(t, `[...document.querySelectorAll("#rules-list .row-actions .btn")].filter(b => b.textContent.trim() !== "Clone").length`); n != 0 {
		t.Errorf("%d built-in rows offer something other than Clone", n)
	}
	stage(t, s.tab, "rules")

	// ---- an invalid message regex is refused with the compiler's words

	s.click(t, "opening a new rule", `.title-row .btn-primary`)
	s.waitSelector(t, "the rule editor", "#rule-editor form")
	s.run(t, "filling the editor in",
		chromedp.SendKeys("#r-name", "CDN 5xx", chromedp.ByID),
		chromedp.SendKeys("#r-msg", `cdn.*HTTP 5\d\d(`, chromedp.ByID),
	)
	settled(t, s, "the editor before saving")
	s.click(t, "saving a rule with a bad regex", `#rule-editor button[type="submit"]`)
	s.waitSelector(t, "the regex error", "#rule-editor .notice-error")

	msg := strings.TrimSpace(s.str(t, `document.querySelector("#rule-editor .notice-error").textContent`))
	if !strings.Contains(msg, "Message pattern: missing closing ) in") || strings.Contains(msg, "error parsing regexp") {
		t.Errorf("the regex error reads %q, want the compiler's message", msg)
	}
	if got := s.str(t, `document.querySelector("#r-msg").getAttribute("aria-invalid")`); got != "true" {
		t.Errorf(`#r-msg aria-invalid = %q, want "true"`, got)
	}
	if !s.holds(`document.querySelector('#rule-editor button[type="submit"]').disabled`, 0) {
		t.Error("Save is not disabled while the regex does not compile")
	}
	s.mustContain(t, "the invalid editor", "Fix the message regex to save.")
	if n := s.num(t, `document.querySelectorAll("#rules-list tbody tr").length`); n != len(analyze.Builtins()) {
		t.Errorf("a rule that does not compile was written: %d rows", n)
	}
	stage(t, s.tab, "bad-regex")

	// Fixing it re-enables Save without another refused attempt: the
	// editor re-validates itself while it is invalid.
	s.run(t, "correcting the regex",
		chromedp.Clear("#r-msg", chromedp.ByID),
		chromedp.SendKeys("#r-msg", `cdn.*HTTP 5\d\d`, chromedp.ByID),
	)
	s.waitFor(t, "Save to come back", `!document.querySelector('#rule-editor button[type="submit"]').disabled`)
	settled(t, s, "the re-validated editor")
	s.click(t, "saving the corrected rule", `#rule-editor button[type="submit"]`)
	s.waitSelector(t, "the saved notice", "#rules-pane .notice-ok")
	s.mustContain(t, "after saving", "Saved. Apply to existing submissions to update past reports.")
	if got := s.str(t, rowActions("CDN 5xx")); got != "Edit,Delete" {
		t.Errorf("the saved rule's row offers %q, want Edit,Delete", got)
	}

	// ---- a cloned built-in is an ordinary custom rule

	if name := strings.TrimSpace(s.str(t, `document.querySelector("#rule-1 td:nth-child(3)").textContent`)); name != "Java crash" {
		t.Fatalf("#rule-1 is %q, expected the first built-in", name)
	}
	settled(t, s, "the table before cloning")
	s.click(t, "cloning a built-in", `#rule-1 .row-actions .btn`)
	s.waitFor(t, "the copy to appear", rowActions("Copy of Java crash")+` !== ""`)
	if got := s.str(t, rowActions("Copy of Java crash")); got != "Edit,Delete" {
		t.Errorf("the cloned row offers %q, want Edit,Delete", got)
	}
	if got := s.str(t, rowActions("Java crash")); got != "Clone" {
		t.Errorf("the original row offers %q, want Clone", got)
	}
	// cloning opens the editor on the copy, so it can be changed at once
	if got := s.str(t, `document.querySelector("#rule-editor form").getAttribute("aria-label")`); got != "Edit rule Copy of Java crash" {
		t.Errorf("the editor is labelled %q after cloning", got)
	}
	stage(t, s.tab, "cloned")

	// ---- and rule changes reach past reports only when asked (§8.4)

	settled(t, s, "the page before rescanning")
	s.click(t, "applying the rules to existing submissions", `.title-row .actions .btn:not(.btn-primary)`)
	s.waitSelector(t, "the rescan job fragment", `#jobs[data-fragment="jobs"]`)
}

// settled waits until no htmx request or swap is in flight. htmx binds
// swapped-in content during the settle step, ~20 ms after inserting it;
// a click that lands in that window is handled by the browser, not by
// htmx, and a person is never fast enough to see it.
func settled(t *testing.T, s *session, what string) {
	t.Helper()
	s.waitFor(t, what+" to settle", `document.querySelectorAll(".htmx-request, .htmx-swapping, .htmx-settling").length === 0`)
}

// rowActions is a JavaScript expression yielding the comma-joined labels
// of the action buttons on the rules row with that name.
func rowActions(name string) string {
	return `(() => {
		const row = [...document.querySelectorAll("#rules-list tbody tr")]
			.find(r => r.cells[2].textContent.trim() === ` + quote(name) + `);
		if (!row) return "";
		return [...row.querySelectorAll(".row-actions .btn")].map(b => b.textContent.trim()).join(",");
	})()`
}

// TestRuleExceptFieldInTheEditor (task 10.4): the editor's "Except
// messages" field refuses a pattern that does not compile under itself,
// Save comes back once it is fixed, and the saved rule's Match column
// names what it leaves alone.
func TestRuleExceptFieldInTheEditor(t *testing.T) {
	s := newSession(t)
	s.login(t)
	s.run(t, "opening the rules page", chromedp.Navigate(s.URL+"/rules"))
	s.waitSelector(t, "the rules table", "#rules-list")
	s.mustContain(t, "the Error line built-in", "except msg ^Not starting debugger since process cannot load the jdwp agent")

	s.click(t, "opening a new rule", `.title-row .btn-primary`)
	s.waitSelector(t, "the rule editor", "#rule-editor form")
	s.run(t, "filling the editor in",
		chromedp.SendKeys("#r-name", "Job failures", chromedp.ByID),
		chromedp.SendKeys("#r-msg", `^Job failed`, chromedp.ByID),
		chromedp.SendKeys("#r-except", `retryable(`, chromedp.ByID),
	)
	settled(t, s, "the editor before saving")
	s.click(t, "saving a rule with a bad except pattern", `#rule-editor button[type="submit"]`)
	s.waitSelector(t, "the except error", "#rule-editor .notice-error")
	if msg := strings.TrimSpace(s.str(t, `document.querySelector("#r-except").parentElement.querySelector(".notice-error").textContent`)); !strings.HasPrefix(msg, "Except pattern: missing closing ) in") {
		t.Errorf("the error under the except field reads %q", msg)
	}
	if got := s.str(t, `document.querySelector("#r-except").getAttribute("aria-invalid")`); got != "true" {
		t.Errorf(`#r-except aria-invalid = %q, want "true"`, got)
	}
	s.mustContain(t, "the invalid editor", "Fix the except regex to save.")
	stage(t, s.tab, "except-error")

	s.run(t, "correcting the except pattern",
		chromedp.Clear("#r-except", chromedp.ByID),
		chromedp.SendKeys("#r-except", `retryable`, chromedp.ByID),
	)
	s.waitFor(t, "Save to come back", `!document.querySelector('#rule-editor button[type="submit"]').disabled`)
	settled(t, s, "the re-validated editor")
	s.click(t, "saving the corrected rule", `#rule-editor button[type="submit"]`)
	s.waitSelector(t, "the saved notice", "#rules-pane .notice-ok")
	s.mustContain(t, "the saved rule's Match column", "except msg retryable")
}
