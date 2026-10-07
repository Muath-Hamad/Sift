//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestDrillDown is task 12.5 in a browser: an analysis tile's ⓘ opens its
// note on a click and on Enter, without leaving the page, and closes on
// Esc, on Tab away and on a click elsewhere; the Crashes tile opens the
// reports behind it, as many reports and events as the tiles say; and Go
// to line opens the report with that line selected.
func TestDrillDown(t *testing.T) {
	s := newSession(t)
	s.login(t)
	id := s.uploadZip(t, "../testdata/android/synthetic/crash.txt")
	s.waitReady(t, id)
	s.waitReady(t, s.uploadZip(t, "../testdata/android/synthetic/anr.txt"))

	s.run(t, "opening the analysis page", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the tiles", `.stats [data-tile="crashes"] .stat-link`)
	pill := `document.querySelector('[data-tile="with-crashes"] .info-pill')`
	note := `document.getElementById("tip-with-crashes")`
	if s.str(t, pill+`.getAttribute("aria-expanded")`) != "false" || s.str(t, note+`.hidden`) != "true" {
		t.Fatal("the With crashes note is open before anyone asked")
	}

	// a click opens it, on the page it was clicked on
	s.click(t, "the With crashes ⓘ", `[data-tile="with-crashes"] .info-pill`)
	s.waitFor(t, "the note to open", `!`+note+`.hidden && `+pill+`.getAttribute("aria-expanded") === "true"`)
	if got := s.str(t, note+`.textContent`); !strings.Contains(got, "at least one crash or ANR") {
		t.Errorf("the With crashes note says %q", got)
	}
	if p := s.path(t); p != "/analysis" {
		t.Errorf("the ⓘ navigated to %s", p)
	}
	// the note is laid out under its tile, not clipped by it
	if h := s.num(t, `Math.round(`+note+`.getBoundingClientRect().height)`); h < 30 {
		t.Errorf("the open note is %dpx tall", h)
	}
	stage(t, s.tab, "info-pill")

	// Esc closes it and gives focus back to the ⓘ
	s.run(t, "pressing Esc", chromedp.KeyEvent("\x1b"))
	s.waitFor(t, "Esc to close the note", note+`.hidden && document.activeElement === `+pill)
	// Enter opens it from the keyboard; Tab away closes it
	s.run(t, "pressing Enter on the ⓘ", chromedp.KeyEvent("\r"))
	s.waitFor(t, "Enter to open the note", `!`+note+`.hidden`)
	s.run(t, "tabbing away", chromedp.KeyEvent("\t"))
	s.waitFor(t, "the note to close as focus leaves it", note+`.hidden && `+pill+`.getAttribute("aria-expanded") === "false"`)
	// focus went on to the next tile's link, and the whole tile shows it
	s.waitFor(t, "the Crashes tile to take focus", `document.activeElement === document.querySelector('[data-tile="crashes"] .stat-link')`)
	if o := s.str(t, `getComputedStyle(document.querySelector('[data-tile="crashes"]')).outlineStyle`); o != "solid" {
		t.Errorf("the focused tile's outline is %q, want a visible ring", o)
	}
	stage(t, s.tab, "tile-focus")
	// a click elsewhere closes it too
	s.click(t, "the With crashes ⓘ again", `[data-tile="with-crashes"] .info-pill`)
	s.waitFor(t, "the note to open", `!`+note+`.hidden`)
	s.click(t, "the page's title", "h1")
	s.waitFor(t, "a click elsewhere to close the note", note+`.hidden`)
	// opened by a click that left focus where it was, as Safari's do, Esc
	// still closes it
	s.run(t, "opening it without focusing the ⓘ", chromedp.Evaluate(`document.activeElement?.blur?.(); `+pill+`.click(); true`, nil))
	s.waitFor(t, "the note to open", `!`+note+`.hidden && document.activeElement !== `+pill)
	s.run(t, "pressing Esc", chromedp.KeyEvent("\x1b"))
	s.waitFor(t, "Esc to close a note its button does not hold focus for", note+`.hidden`)

	// the Crashes tile opens the reports behind it
	withCrashes := s.str(t, `document.querySelector('[data-tile="with-crashes"] .n').textContent`)
	crashes := s.str(t, `document.querySelector('[data-tile="crashes"] .n').textContent`)
	if withCrashes != "2" {
		t.Errorf("With crashes reads %s, want the crash and the ANR reports", withCrashes)
	}
	s.click(t, "the Crashes tile", `[data-tile="crashes"] .stat-link`)
	s.waitSelector(t, "the crash list", "#drill-count")
	if p := s.path(t); p != "/analysis/events?kind=crash" {
		t.Fatalf("the Crashes tile opened %s", p)
	}
	if got := strconv.Itoa(s.num(t, `document.querySelectorAll(".drill-report").length`)); got != withCrashes {
		t.Errorf("the list shows %s reports, With crashes says %s", got, withCrashes)
	}
	if got := strconv.Itoa(s.num(t, `document.querySelectorAll(".drill-event").length`)); got != crashes {
		t.Errorf("the list shows %s events, Crashes says %s", got, crashes)
	}
	s.mustContain(t, "the list's count", withCrashes+" reports · "+crashes+" crashes and ANRs")
	s.mustContain(t, "the ANR report's count", "1 ANR")
	stage(t, s.tab, "drilldown")

	// Go to line opens the report on that line, selected
	link := `document.querySelector('.drill-report[data-report="` + id + `"] a.drill-line')`
	text := s.str(t, link+`.textContent.trim()`)
	line, ok := strings.CutPrefix(text, "Go to line ")
	if !ok {
		t.Fatalf("the crash's link reads %q", text)
	}
	s.click(t, "Go to line "+line, `.drill-report[data-report="`+id+`"] a.drill-line`)
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitText(t, "the row the viewer selected",
		`(document.querySelector("#viewer .row.sel")?.dataset.n ?? "")`, line)
	if p := s.path(t); !strings.HasPrefix(p, "/submissions/"+id+"?line="+line) {
		t.Errorf("Go to line opened %s", p)
	}
	stage(t, s.tab, "viewer-at-line")
}

// TestGalleryDrillDown photographs 12.5 for make gallery: the tiles with a
// note open and the crash list, at desktop and phone width, on a server of
// its own so the main gallery's lists keep their seven reports.
func TestGalleryDrillDown(t *testing.T) {
	dir, themes := galleryDir(t)
	s := newSession(t)
	g := &gallery{t: t, s: s, dir: dir}
	s.login(t)
	for _, f := range []string{mockZip, "../testdata/android/synthetic/crash.txt", "../testdata/android/synthetic/anr.txt"} {
		s.waitReady(t, s.uploadZip(t, f))
	}
	for _, w := range []struct {
		name string
		w, h int64
	}{{"", 1440, 900}, {"phone-", 390, 844}} {
		g.viewport(w.w, w.h)
		g.page("/analysis", `.stats [data-tile="crashes"] .stat-link`)
		s.click(t, "the Crashes ⓘ", `[data-tile="crashes"] .info-pill`)
		s.waitFor(t, "the note", `!document.getElementById("tip-crashes").hidden`)
		g.settle()
		g.snapAll("17b-"+w.name+"analysis-info-pill", false, themes)
		g.page("/analysis/events?kind=crash", "#drill-count")
		g.snapAll("17c-"+w.name+"analysis-crashes", true, themes)
	}
}
