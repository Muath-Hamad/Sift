//go:build e2e

package e2e

import (
	"testing"

	"github.com/chromedp/chromedp"
)

// TestLearnedTagNameInTheViewer (task 10.3): the oracle's stack frames
// name g7 UpdateApkJob, so its g7 lines read "g7 (UpdateApkJob)" in the
// viewer; an Alt-click on the tag still filters by g7, the tag the lines
// carry. The p line at start-up belongs to another class the build also
// named p, and single letters are never named.
func TestLearnedTagNameInTheViewer(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)

	s.run(t, "opening line 741", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=741"))
	s.waitFor(t, "the row for line 741", `document.querySelector('#viewer .rows .row[data-n="741"] .tag') !== null`)
	const tag = `document.querySelector('#viewer .rows .row[data-n="741"] .tag')`
	if got := s.str(t, tag+`.textContent`); got != "g7 (UpdateApkJob)" {
		t.Errorf("the g7 tag cell reads %q, want %q", got, "g7 (UpdateApkJob)")
	}
	if got := s.str(t, tag+`.title`); got != "Filter by tag g7 · UpdateApkJob, as this log's stack frames name it" {
		t.Errorf("the tag's title = %q", got)
	}
	stage(t, s.tab, "tag-name")

	// the filter takes the tag, not the name
	s.run(t, "Alt-clicking the tag", chromedp.Evaluate(tag+`.dispatchEvent(new MouseEvent("click", { bubbles: true, altKey: true }))`, nil))
	s.waitFor(t, "the g7 chip", `document.querySelector('#tag-chips [data-remove-tag="g7"]') !== null`)
	s.waitFor(t, "only g7 rows", `(() => { const tags = [...document.querySelectorAll("#viewer .rows .row[data-n] .tag")]; return tags.length > 0 && tags.every(t => t.dataset.tag === "g7" && t.textContent === "g7 (UpdateApkJob)"); })()`)

	s.run(t, "opening line 670", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=670"))
	s.waitFor(t, "the row for line 670", `document.querySelector('#viewer .rows .row[data-n="670"] .tag') !== null`)
	if got := s.str(t, `document.querySelector('#viewer .rows .row[data-n="670"] .tag').textContent`); got != "p" {
		t.Errorf("the p tag cell reads %q; a single letter is never named", got)
	}
}
