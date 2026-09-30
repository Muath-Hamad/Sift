//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestHideLinesLikeThisOne is task 11.4 in the browser: h on a row opens
// its menu with counts; hiding the shape drops its lines and leaves a chip
// with the count; × brings them back; hiding the tag drops the tag; the
// URL carries it across a reload; Clear filters clears it.
func TestHideLinesLikeThisOne(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.run(t, "opening the log at line 743", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=743"))
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitSelector(t, "line 743", `#viewer .rows .row[data-n="743"]`)
	s.clickUntil(t, "putting the cursor on line 743", `#viewer .rows .row[data-n="743"] .ts`,
		`document.querySelector('#viewer .rows .row.cursor')?.dataset.n === "743"`)

	s.run(t, "pressing h", chromedp.KeyEvent("h"))
	s.waitFor(t, "the menu with its counts", `[...document.querySelectorAll(".row-menu .rm-l")].map((e) => e.textContent).join("|") === "Hide 3 lines like this|Hide 57 lines tagged JobRunner|Show only the 3 lines like this"`)
	s.click(t, "hiding the lines like this", `.row-menu .rm-item`)
	s.waitText(t, "three lines fewer", entryCount, "337 of 340 entries")
	s.waitFor(t, "the chip with its count", `(() => { const c = document.querySelector("#hide-chips .chip-sig"); return !!c && c.querySelector(".ch-n").textContent === "3" && c.querySelector(".ch-v").textContent.startsWith("JobRunner: [JOB::"); })()`)
	if !strings.Contains(s.str(t, `location.search`), "hide=") {
		t.Error("the address does not carry the hide")
	}
	stage(t, s.tab, "hidden-shape")

	// the chip's × brings them back
	s.click(t, "showing them again", `#hide-chips .chip-sig button`)
	s.waitText(t, "every line back", entryCount, "340 entries")
	s.waitFor(t, "no chip", `document.querySelector("#hide-chips").hidden`)

	// the tag, from the same menu
	s.clickUntil(t, "the cursor on line 743 again", `#viewer .rows .row[data-n="743"] .ts`,
		`document.querySelector('#viewer .rows .row.cursor')?.dataset.n === "743"`)
	s.run(t, "pressing h", chromedp.KeyEvent("h"))
	s.waitSelector(t, "the menu", ".row-menu .rm-item + .rm-item")
	s.click(t, "hiding the tag", `.row-menu .rm-item + .rm-item`)
	s.waitText(t, "JobRunner gone", entryCount, "283 of 340 entries")

	// a reload keeps it, named, from the address alone
	s.run(t, "reloading", chromedp.Reload())
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitText(t, "still hidden after a reload", entryCount, "283 of 340 entries")
	s.waitFor(t, "the tag chip named and counted", `(() => { const c = document.querySelector("#hide-chips .chip-tag"); return !!c && c.querySelector(".ch-v").textContent === "JobRunner" && c.querySelector(".ch-n").textContent === "57"; })()`)

	s.click(t, "clearing the filters", `#viewer-toolbar [data-clear-filters]`)
	s.waitText(t, "every line back", entryCount, "340 entries")
	if strings.Contains(s.str(t, `location.search`), "xtags=") {
		t.Error("Clear filters left the hidden tag in the address")
	}
}
