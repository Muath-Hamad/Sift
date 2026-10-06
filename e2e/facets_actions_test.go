//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// The filters panel's Only and Hide (task 12.2): every level, tag, thread
// and version row carries two buttons beside its own, shown on hover and
// on focus within the row, always on a phone.

// facetKey selects one of the panel's controls by its data-facet-key.
func facetKey(key string) string { return `#facets [data-facet-key="` + key + `"]` }

// facetShown is whether a row's actions are drawn: opaque, not just there.
func facetShown(key string) string {
	return `getComputedStyle(document.querySelector('` + facetKey(key) + `').parentElement).opacity === "1"`
}

// hover moves the mouse over the middle of a selector's box, as a person
// pointing at a row does before clicking.
func (s *session) hover(t *testing.T, what, sel string) {
	t.Helper()
	var at struct{ X, Y float64 }
	s.jsonEval(t, `(() => { const r = document.querySelector('`+sel+`').getBoundingClientRect(); return {X: r.left + r.width / 2, Y: r.top + r.height / 2}; })()`, &at)
	s.run(t, what, chromedp.MouseEvent(input.MouseMoved, at.X, at.Y))
}

// apiJSON fetches a same-origin API path in the page, with its session,
// and decodes the answer into out.
func (s *session) apiJSON(t *testing.T, path string, out any) {
	t.Helper()
	var raw string
	if err := chromedp.Run(s.ctx, chromedp.Evaluate(fmt.Sprintf(`fetch(%q, {headers: {Accept: "application/json"}}).then((r) => r.text())`, path), &raw, awaitPromise)); err != nil {
		t.Fatalf("fetching %s: %v", path, err)
	}
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		t.Fatalf("decoding %s = %s: %v", path, raw, err)
	}
}

// TestFacetOnlyAndHideOnALevel: one click shows only the warnings, the
// focus stays on the button pressed, and Hide turns a level off as the
// row's own click does; the last level on stays on.
func TestFacetOnlyAndHideOnALevel(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)
	s.waitText(t, "the warnings counted", `document.querySelector('`+facetKey("level-W")+` .fn')?.textContent ?? ""`, "24")

	// two buttons beside the row's, named for what they do, not inside it
	for key, want := range map[string]string{
		"only-level-W": "Show only Warning", "hide-level-W": "Hide Warning",
		"only-tag-JobRunner": "Show only tag JobRunner", "hide-tag-JobRunner": "Hide tag JobRunner",
		"only-thread-main": "Show only thread main", "hide-thread-main": "Hide thread main",
		"only-version-5.24.7.40": "Show only version 5.24.7.40", "hide-version-5.24.7.40": "Hide version 5.24.7.40",
	} {
		if got := s.str(t, `document.querySelector('`+facetKey(key)+`')?.getAttribute("aria-label") ?? "missing"`); got != want {
			t.Errorf("%s is named %q, want %q", key, got, want)
		}
	}
	if n := s.num(t, `document.querySelectorAll("#facets .facet-item .facet-act, #facets .facet-item button").length`); n != 0 {
		t.Errorf("%d buttons sit inside a row's button", n)
	}
	if !s.truth(t, `document.querySelector('`+facetKey("level-W")+`').getAttribute("aria-pressed") === "true"`) {
		t.Error("the Warning row lost its pressed state")
	}

	// out of sight until the row is pointed at or focused
	if s.truth(t, facetShown("only-level-W")) {
		t.Error("the Warning row's actions show before anything points at it")
	}
	s.hover(t, "pointing at the JobRunner row", facetKey("tag-JobRunner"))
	s.waitFor(t, "JobRunner's actions on hover", facetShown("only-tag-JobRunner"))
	stage(t, s.tab, "actions-on-hover")
	s.hover(t, "pointing away", `#viewer`)
	s.run(t, "focusing the Warning row", chromedp.Focus(facetKey("level-W"), chromedp.ByQuery))
	s.waitFor(t, "Warning's actions on focus", facetShown("only-level-W"))
	stage(t, s.tab, "actions-on-focus")
	for _, theme := range []string{"dark", "contrast", "light"} {
		s.run(t, "the "+theme+" theme", chromedp.Evaluate(`document.documentElement.setAttribute("data-theme", "`+theme+`")`, nil))
		if theme != "light" {
			stage(t, s.tab, "actions-on-focus-"+theme)
		}
	}

	// Only: one click, just the warnings
	s.click(t, "showing only warnings", facetKey("only-level-W"))
	s.waitText(t, "the warnings alone", entryCount, "24 of 340 entries")
	s.waitText(t, "the toolbar's levels", `[...document.querySelectorAll('#viewer-toolbar [data-level]')].map((b) => b.dataset.level + b.getAttribute("aria-pressed")).join(" ")`,
		"Vfalse Dfalse Ifalse Wtrue Efalse")
	if !strings.Contains(s.str(t, `location.search`), "levels=W") {
		t.Error("the address does not carry levels=W")
	}
	// the panel redraws under the new filter; focus stays on Only
	s.waitText(t, "the tag counts under W", `document.querySelector('`+facetKey("tag-EmojiFiles")+` .fn')?.textContent ?? ""`, "2")
	s.waitText(t, "focus on the button pressed", `document.activeElement?.dataset.facetKey ?? ""`, "only-level-W")
	// the level counts are not narrowed by their own filter
	if got := s.str(t, `document.querySelector('`+facetKey("level-I")+` .fn').textContent`); got == "0" {
		t.Errorf("Info counts %s under levels=W", got)
	}

	// Hide on the last level on: it stays on, and says so
	s.click(t, "hiding the only level on", facetKey("hide-level-W"))
	s.waitFor(t, "the notice", `[...document.querySelectorAll("#viewer-toolbar .notice")].some((n) => n.textContent.includes("At least one level stays on."))`)
	if got := s.str(t, entryCount); got != "24 of 340 entries" {
		t.Errorf("the count moved to %q", got)
	}

	// Hide on one of all five: that level off, as the row's click does
	s.click(t, "clearing the filters", facetKey("clear"))
	s.waitText(t, "every entry back", entryCount, "340 entries")
	s.click(t, "hiding warnings", facetKey("hide-level-W"))
	s.waitText(t, "the warnings gone", entryCount, "316 of 340 entries")
	s.waitFor(t, "the Warning row unpressed", `document.querySelector('`+facetKey("level-W")+`').getAttribute("aria-pressed") === "false"`)
	s.waitText(t, "focus on Hide", `document.activeElement?.dataset.facetKey ?? ""`, "hide-level-W")
	// the row's own click keeps its meaning: it turns the level back on
	s.click(t, "the Warning row's checkbox", facetKey("level-W")+` .box`)
	s.waitText(t, "the warnings back", entryCount, "340 entries")
}

// TestFacetOnlyAndHideOnATag: one click hides just JobRunner, every other
// tag staying, and the entry count, the facets and search's "hidden by
// filters" agree; Undo brings it back; Only replaces the picked tags.
func TestFacetOnlyAndHideOnATag(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)
	s.waitText(t, "JobRunner counted", `document.querySelector('`+facetKey("tag-JobRunner")+` .fn')?.textContent ?? ""`, "57")
	tagRows := `document.querySelectorAll("#facets [data-facet-tag]").length`
	before := s.num(t, tagRows)

	// the notice's Undo takes it back
	undo := `[...document.querySelectorAll("#viewer-toolbar .notice")].find((n) => n.textContent.startsWith("Hid 57 lines tagged JobRunner."))?.querySelector("button.btn")`
	s.click(t, "hiding JobRunner", facetKey("hide-tag-JobRunner"))
	s.waitText(t, "JobRunner gone", entryCount, "283 of 340 entries")
	s.waitFor(t, "the notice with Undo", undo+`?.textContent === "Undo"`)
	s.run(t, "undoing", chromedp.Evaluate(undo+`.click()`, nil))
	s.waitText(t, "JobRunner back", entryCount, "340 entries")
	s.waitFor(t, "no hide chip", `document.querySelector("#hide-chips").hidden`)

	s.hover(t, "pointing at the JobRunner row", facetKey("tag-JobRunner"))
	s.click(t, "hiding JobRunner again", facetKey("hide-tag-JobRunner"))
	s.waitText(t, "JobRunner gone", entryCount, "283 of 340 entries")
	s.waitFor(t, "the chip with its count", `(() => { const c = document.querySelector("#hide-chips .chip-tag"); return !!c && c.querySelector(".ch-v").textContent === "JobRunner" && c.querySelector(".ch-n")?.textContent === "57"; })()`)
	s.waitFor(t, "JobRunner in the Hidden list, not in Tags", `!document.querySelector('`+facetKey("tag-JobRunner")+`') && !!document.querySelector('`+facetKey("unhide-tag-JobRunner")+`')`)
	// every other tag stays on offer, none picked
	if n := s.num(t, tagRows); n < before-1 || n == 0 {
		t.Errorf("%d tag rows after hiding one of %d", n, before)
	}
	if s.truth(t, `!!document.querySelector('#facets [data-facet-tag][aria-pressed="true"]')`) {
		t.Error("hiding a tag picked another")
	}
	if !strings.Contains(s.str(t, `location.search`), "xtags=JobRunner") {
		t.Error("the address does not carry xtags=JobRunner")
	}
	// focus went where the tag went: its way back
	s.waitText(t, "focus on the way back", `document.activeElement?.dataset.facetKey ?? ""`, "unhide-tag-JobRunner")

	// the count, the facets and search agree
	s.waitText(t, "the panel's Hidden head", `document.querySelector("#facets .facet h3")?.textContent ?? ""`, "Hidden · 57 lines")
	s.waitFor(t, "the level counts adding to 283", `[...document.querySelectorAll('#facets [data-facet-level] .fn')].reduce((a, e) => a + Number(e.textContent.replace(/,/g, "")), 0) === 283`)
	var under struct{ Visible, Total int }
	s.apiJSON(t, "/api/submissions/"+id+"/search?section=logger&q=Job&tags=JobRunner", &under)
	if under.Visible == 0 {
		t.Fatalf("no JobRunner line matches Job: %+v", under)
	}
	s.run(t, "searching for Job", chromedp.SendKeys("#search-input", "Job", chromedp.ByID))
	s.waitFor(t, "the matches named", `/hidden by filters/.test(document.querySelector("#search-matches").textContent)`)
	if got, want := s.str(t, `document.querySelector("#search-matches").textContent.trim()`), fmt.Sprintf("%d matches, %d hidden by filters", under.Total, under.Visible); !strings.Contains(got, want) {
		t.Errorf("search says %q, want it to contain %q", got, want)
	}
	stage(t, s.tab, "hidden-tag")
	s.run(t, "clearing the search", chromedp.Evaluate(`document.querySelector("[data-search-clear]").click()`, nil))

	// the Hidden list's × puts it back
	s.click(t, "showing JobRunner again", facetKey("unhide-tag-JobRunner"))
	s.waitText(t, "JobRunner back", entryCount, "340 entries")
	s.waitFor(t, "no hide chip", `document.querySelector("#hide-chips").hidden`)
	s.waitText(t, "focus where the tag went", `document.activeElement?.dataset.facetKey ?? ""`, "tag-JobRunner")

	// Only: just JobRunner, then just another tag in its place
	s.hover(t, "pointing at the JobRunner row", facetKey("tag-JobRunner"))
	s.click(t, "showing only JobRunner", facetKey("only-tag-JobRunner"))
	s.waitText(t, "only JobRunner", entryCount, "57 of 340 entries")
	s.waitText(t, "its chip in the toolbar", `[...document.querySelectorAll("#tag-chips [data-remove-tag]")].map((c) => c.dataset.removeTag).join(",")`, "JobRunner")
	s.waitText(t, "focus on Only", `document.activeElement?.dataset.facetKey ?? ""`, "only-tag-JobRunner")
	other := s.str(t, `[...document.querySelectorAll("#facets [data-facet-tag]")].map((b) => b.dataset.facetTag).find((t) => t !== "JobRunner")`)
	n := s.str(t, `document.querySelector('`+facetKey("tag-"+other)+` .fn').textContent`)
	s.click(t, "showing only "+other, facetKey("only-tag-"+other))
	s.waitText(t, "only the other tag", entryCount, n+" of 340 entries")
	s.waitText(t, "one chip, the other tag's", `[...document.querySelectorAll("#tag-chips [data-remove-tag]")].map((c) => c.dataset.removeTag).join(",")`, other)
	if got := s.str(t, `new URLSearchParams(location.search).get("tags")`); got != other {
		t.Errorf("the address carries tags=%q, want %q", got, other)
	}
}

// TestFacetOnlyAndHideOnAThreadAndAVersion: a thread and a version can
// be hidden — several at once, kept by the address across a reload, each
// named in the Hidden list and as a chip with the way back — and Only
// picks one; hiding the one picked drops the pick.
func TestFacetOnlyAndHideOnAThreadAndAVersion(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)
	s.waitSelector(t, "the thread rows", facetKey("hide-thread-main"))

	s.click(t, "hiding main", facetKey("hide-thread-main"))
	s.waitText(t, "main gone", entryCount, "254 of 340 entries")
	s.waitFor(t, "the notice with Undo", `[...document.querySelectorAll("#viewer-toolbar .notice")].some((n) => n.textContent.startsWith("Hid 86 lines of thread main.") && n.querySelector("button")?.textContent === "Undo")`)
	s.waitFor(t, "the thread chip", `(() => { const c = document.querySelector("#hide-chips .chip-thread"); return !!c && c.querySelector(".ch-k").textContent === "Hidden thread" && c.querySelector(".ch-v").textContent === "main" && c.querySelector(".ch-n")?.textContent === "86"; })()`)
	if got := s.str(t, `document.querySelector("#hide-chips .chip-thread button").getAttribute("aria-label")`); got != "Show again: thread main" {
		t.Errorf("the chip's × is named %q", got)
	}
	s.waitFor(t, "main out of the Thread list", `!document.querySelector('`+facetKey("thread-main")+`')`)
	// a version too, at the same time
	s.click(t, "hiding 5.24.7.40", facetKey("hide-version-5.24.7.40"))
	s.waitFor(t, "two hides in the address", `(() => { const p = new URLSearchParams(location.search); return p.get("xthreads") === "main" && p.get("xversions") === "5.24.7.40"; })()`)
	var both struct{ Matched int }
	s.apiJSON(t, "/api/submissions/"+id+"/lines?section=logger&limit=1&xthreads=main&xversions=5.24.7.40", &both)
	left := both.Matched
	if left == 0 || left >= 254 {
		t.Fatalf("the lines API leaves %d entries under both hides", left)
	}
	s.waitText(t, "both gone", entryCount, fmt.Sprintf("%d of 340 entries", left))

	// a reload keeps both, named and counted, from the address alone
	s.run(t, "reloading", chromedp.Reload())
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitText(t, "still hidden after a reload", entryCount, fmt.Sprintf("%d of 340 entries", left))
	s.waitFor(t, "both chips", `!!document.querySelector("#hide-chips .chip-thread") && document.querySelector("#hide-chips .chip-version .ch-n")?.textContent === "52"`)
	s.waitText(t, "the Hidden list", `[...document.querySelectorAll("#facets .facet-hidden .fl")].map((e) => e.textContent).join("|")`, "Thread: main|Version: 5.24.7.40")
	stage(t, s.tab, "hidden-thread-chip")

	// the Hidden list brings each back
	s.click(t, "showing the version again", facetKey("unhide-version-5.24.7.40"))
	s.waitText(t, "the version back", entryCount, "254 of 340 entries")
	s.waitText(t, "focus where the version went", `document.activeElement?.dataset.facetKey ?? ""`, "version-5.24.7.40")
	s.click(t, "showing main again", facetKey("unhide-thread-main"))
	s.waitText(t, "main back", entryCount, "340 entries")
	if q := s.str(t, `location.search`); strings.Contains(q, "xthreads") || strings.Contains(q, "xversions") {
		t.Errorf("the address still hides: %s", q)
	}

	// Only picks one thread, as the select would
	s.click(t, "showing only 9362", facetKey("only-thread-9362"))
	s.waitText(t, "only 9362", entryCount, "30 of 340 entries")
	s.waitText(t, "the select follows", `document.querySelector("#thread-select").value`, "9362")
	// hiding the thread picked drops the pick
	s.click(t, "hiding 9362", facetKey("hide-thread-9362"))
	s.waitText(t, "9362 hidden, nothing picked", entryCount, "310 of 340 entries")
	if got := s.str(t, `document.querySelector("#thread-select").value + "|" + (new URLSearchParams(location.search).get("thread") ?? "")`); got != "|" {
		t.Errorf("the pick survived its hide: %q", got)
	}
	// picking a hidden thread from the toolbar shows it again
	s.run(t, "picking 9362 in the select", chromedp.SetValue("#thread-select", "9362", chromedp.ByID), chromedp.Evaluate(`document.querySelector("#thread-select").dispatchEvent(new Event("change", {bubbles: true}))`, nil))
	s.waitText(t, "9362 shown again", entryCount, "30 of 340 entries")
	s.waitFor(t, "no thread chip", `!document.querySelector("#hide-chips .chip-thread")`)

	// Clear all resets the hides with the rest
	s.click(t, "hiding main", facetKey("hide-thread-main"))
	s.waitFor(t, "main hidden", `new URLSearchParams(location.search).get("xthreads") === "main"`)
	s.click(t, "clearing the filters", `#viewer-toolbar [data-clear-filters]`)
	s.waitText(t, "every entry back", entryCount, "340 entries")
	if q := s.str(t, `location.search`); strings.Contains(q, "xthreads") || strings.Contains(q, "thread=") {
		t.Errorf("Clear filters left %s", q)
	}
}

// TestFacetActionsOnAPhone: on a phone the panel opens over the log and
// every row's Only and Hide are drawn without a hover, inside the panel.
func TestFacetActionsOnAPhone(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.run(t, "sizing a phone", chromedp.EmulateViewport(390, 844))
	s.openViewer(t, id)
	s.click(t, "opening the filters", `#viewer-toolbar [data-facets-toggle]`)
	s.waitSelector(t, "the actions", facetKey("only-level-W"))
	s.waitFor(t, "the actions drawn without a hover", facetShown("only-level-W")+` && `+facetShown("hide-tag-JobRunner"))
	if got := s.str(t, `(() => {
		const p = document.querySelector("#facets").getBoundingClientRect();
		const out = [];
		for (const b of document.querySelectorAll("#facets .facet-act")) {
			const r = b.getBoundingClientRect();
			if (r.right > p.right + 0.5 || r.left < p.left - 0.5 || r.height < 24) out.push(b.dataset.facetKey);
		}
		return out.slice(0, 5).join(" ");
	})()`); got != "" {
		t.Errorf("actions outside the panel or under 24 px: %s", got)
	}
	// the counts line up, actions or not
	if got := s.num(t, `new Set([...document.querySelectorAll("#facets .has-acts .facet-item .fn")].map((e) => Math.round(e.getBoundingClientRect().right))).size`); got != 1 {
		t.Errorf("the counts end at %d different places", got)
	}
	stage(t, s.tab, "phone-actions")
	s.click(t, "showing only warnings", facetKey("only-level-W"))
	s.waitText(t, "the warnings alone", entryCount, "24 of 340 entries")
}
