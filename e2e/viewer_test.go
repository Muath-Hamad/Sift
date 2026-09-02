//go:build e2e

package e2e

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// TestViewer checks the log viewer against the Android oracle: the first
// LOGGER row, the level chips, a tag chip, and the LOGCAT stream.
func TestViewer(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)

	// --- rows -------------------------------------------------------
	s.openViewer(t, id)
	stage(t, s.tab, "viewer")

	const firstRow = `document.querySelector("#viewer .rows .row")`
	for _, c := range []struct{ what, expr, want string }{
		{"line number", firstRow + `.querySelector(".n").textContent`, "358"},
		{"timestamp", firstRow + `.querySelector(".ts").textContent`, "13:10:04.011"},
		{"thread", firstRow + `.querySelector(".thr").textContent`, "[main]"},
		{"level", firstRow + `.querySelector(".lvl").textContent`, "I"},
		{"tag", firstRow + `.querySelector(".tag").textContent`, "ApplicationContext"},
		{"message", firstRow + `.querySelector(".msg").textContent`, "onCreate()"},
	} {
		if got := s.str(t, c.expr); got != c.want {
			t.Errorf("first LOGGER row %s = %q, want %q", c.what, got, c.want)
		}
	}
	// The raw line is on the row, which is what Ctrl+C copies.
	if got := s.str(t, firstRow+`.dataset.raw`); got != "[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I ApplicationContext: onCreate()" {
		t.Errorf("first row data-raw = %q", got)
	}
	s.waitText(t, "the entry count", `document.querySelector("#entry-count").textContent`, "31 entries")

	// --- level chips ------------------------------------------------
	// Turn off everything but W: the three warning entries remain.
	for _, lvl := range []string{"V", "D", "I", "E"} {
		sel := `#viewer-toolbar [data-level="` + lvl + `"]`
		s.clickUntil(t, "turning off level "+lvl, sel,
			`document.querySelector(`+quote(sel)+`).getAttribute("aria-pressed") === "false"`)
	}
	s.waitRows(t, "the three W rows", 3, `r.querySelector(".lvl")?.textContent === "W"`)
	s.waitText(t, "the entry count under levels=W", `document.querySelector("#entry-count").textContent`, "3 of 31 entries")
	if got := s.str(t, firstRow+`.querySelector(".n").textContent`); got != "380" {
		t.Errorf("first W row = line %q, want 380", got)
	}
	// The folded stack of the exception is offered on that row.
	if got := s.str(t, firstRow+`.querySelector("[data-fold]").textContent`); got != "+4 frames" {
		t.Errorf("fold button = %q, want %q", got, "+4 frames")
	}
	stage(t, s.tab, "levels-w")

	// Turning a level back on brings its rows back.
	s.clickUntil(t, "turning level I back on", `#viewer-toolbar [data-level="I"]`,
		`document.querySelector('#viewer-toolbar [data-level="I"]').getAttribute("aria-pressed") === "true"`)
	// 26 I entries plus the 3 W entries; the 2 D entries stay hidden.
	s.waitRows(t, "the I and W rows", 29, `["I", "W"].includes(r.querySelector(".lvl")?.textContent)`)
	s.waitText(t, "the entry count under levels=IW", `document.querySelector("#entry-count").textContent`, "29 of 31 entries")

	// --- tag chip ---------------------------------------------------
	s.openViewer(t, id) // a fresh URL, so no filters carry over
	s.clickUntil(t, "opening the tag input", `#viewer-toolbar [data-add-tag]`,
		`document.querySelector("#tag-chips input.chip-input") !== null`)
	s.run(t, "naming the tag to filter by",
		chromedp.SendKeys(`#tag-chips input.chip-input`, "AttachmentDownloadJob"+kb.Enter, chromedp.ByQuery))
	s.waitRows(t, "the rows under the tag filter", 2, `r.querySelector(".tag")?.textContent === "AttachmentDownloadJob"`)
	s.waitText(t, "the entry count under the tag filter", `document.querySelector("#entry-count").textContent`, "2 of 31 entries")
	if n := s.num(t, `document.querySelectorAll("#tag-chips .chip:not(.chip-add)").length`); n != 1 {
		t.Errorf("%d tag chips are shown, want 1", n)
	}
	if got := s.str(t, `new URL(location.href).searchParams.get("tags")`); got != "AttachmentDownloadJob" {
		t.Errorf("the URL records tags=%q", got)
	}
	stage(t, s.tab, "tag-chip")

	// Removing the chip restores the full stream.
	s.clickUntil(t, "removing the tag chip", `#tag-chips [data-remove-tag]`,
		`document.querySelectorAll("#tag-chips .chip:not(.chip-add)").length === 0`)
	s.waitRows(t, "the unfiltered rows", 31, `true`)
	s.waitText(t, "the entry count after removing the chip", `document.querySelector("#entry-count").textContent`, "31 entries")

	// --- LOGCAT tab -------------------------------------------------
	s.openViewer(t, id)
	s.clickUntil(t, "switching to the Logcat tab", `#tabs [data-tab="logcat"]`,
		`document.querySelector("#viewer").classList.contains("logcat")`)
	// The logger rows stay on screen until the logcat window arrives, so
	// wait for the new stream, not merely for the class to flip.
	s.waitRows(t, "the 16 logcat rows", 16, `true`)
	// The buffer marker is line 338 and renders as a message-only row.
	if got := s.str(t, firstRow+`.querySelector(".n").textContent`); got != "338" {
		t.Errorf("first LOGCAT row = line %q, want 338", got)
	}
	if got := s.str(t, firstRow+`.querySelector(".msg.marker").textContent`); got != "--------- beginning of system" {
		t.Errorf("first LOGCAT row = %q, want the buffer marker", got)
	}
	const secondRow = `document.querySelector("#viewer .rows .row:nth-child(2)")`
	for _, c := range []struct{ what, expr, want string }{
		{"line number", secondRow + `.querySelector(".n").textContent`, "339"},
		{"tag", secondRow + `.querySelector(".tag").textContent`, "ActivityTaskManager"},
		{"thread", secondRow + `.querySelector(".thr").textContent`, " 1204  1290"},
		{"level", secondRow + `.querySelector(".lvl").textContent`, "I"},
	} {
		if got := s.str(t, c.expr); got != c.want {
			t.Errorf("second LOGCAT row %s = %q, want %q", c.what, got, c.want)
		}
	}
	s.waitText(t, "the logcat entry count", `document.querySelector("#entry-count").textContent`, "16 entries")
	if got := s.str(t, `document.querySelector("#viewer").getAttribute("aria-label")`); got != "LOGCAT" {
		t.Errorf("viewer aria-label = %q, want LOGCAT", got)
	}
	stage(t, s.tab, "logcat")
}
