//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// TestKeyboardReachesEverything is 7.4 (design spec §11): on the
// submissions page and on a submission's page, Tab visits every visible
// control, the control that has focus shows a ring, and the viewer's "?"
// overlay lists the shortcuts and closes on Escape.
func TestKeyboardReachesEverything(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)

	for _, page := range []struct{ name, path string }{
		{"the submissions page", "/"},
		{"the submission page", "/submissions/" + id},
	} {
		s.run(t, "opening "+page.name, chromedp.Navigate(s.URL+page.path))
		s.waitSelector(t, page.name, "main, #viewer, table.table")
		if page.path == "/" {
			// the timeline draws after its fetch; list the controls once it has
			s.waitFor(t, "the timeline to draw", `document.querySelector("#timeline .tl-col, #timeline .tl-empty") !== null`)
		} else {
			s.waitFor(t, "the viewer to render its rows", `document.querySelectorAll("#viewer .rows .row").length > 0`)
		}
		var want []string
		s.jsonEval(t, controlsExpr, &want)
		if len(want) < 5 {
			t.Fatalf("%s lists only %d visible controls: %v", page.name, len(want), want)
		}
		wanted := map[string]bool{}
		for _, w := range want {
			wanted[w] = true
		}
		reached := map[string]bool{}
		ringSeen := false
		s.run(t, "focusing the document", chromedp.Evaluate(`document.body.focus(); document.activeElement.blur && document.activeElement !== document.body && document.activeElement.blur(); true`, nil))
		// The log grid is a single Tab stop (8.18 n7): its id tokens and
		// fold controls are reached with the arrow keys, not Tab, so the
		// walk needs little more than one press per listed control. The
		// bound used to be 6×+60 while every id token was a stop.
		for i := 0; i < 2*len(want)+10 && len(reached) < len(wanted); i++ {
			s.run(t, "pressing Tab", chromedp.KeyEvent(kb.Tab))
			var cur struct {
				Key     string `json:"key"`
				Outline string `json:"outline"`
				Width   string `json:"width"`
			}
			s.jsonEval(t, `(() => { const a = document.activeElement; if (!a || a === document.body) return {key: "", outline: "", width: ""}; const cs = getComputedStyle(a); return {key: `+controlKey+`(a), outline: cs.outlineStyle, width: cs.outlineWidth}; })()`, &cur)
			if cur.Key == "" {
				continue
			}
			if wanted[cur.Key] {
				reached[cur.Key] = true
			}
			if cur.Outline != "none" && cur.Width != "0px" {
				ringSeen = true
			}
		}
		var missing []string
		for _, w := range want {
			if !reached[w] {
				missing = append(missing, w)
			}
		}
		if len(missing) > 0 {
			t.Errorf("%s: Tab never reached %d of %d controls: %s", page.name, len(missing), len(want), strings.Join(missing, " | "))
		}
		if !ringSeen {
			t.Errorf("%s: no focused control showed an outline", page.name)
		}
	}

	// the viewer's help overlay
	s.openViewer(t, id)
	s.run(t, "pressing ? in the viewer", chromedp.SendKeys("#viewer", "?", chromedp.ByID))
	s.waitSelector(t, "the keyboard overlay", ".kbd-overlay")
	if n := s.num(t, `document.querySelectorAll(".kbd-overlay kbd").length`); n < 8 {
		t.Errorf("the overlay lists %d shortcuts", n)
	}
	s.mustContain(t, "the keyboard overlay", "Next / previous event")
	s.run(t, "pressing Escape", chromedp.SendKeys("#viewer", kb.Escape, chromedp.ByID))
	s.waitFor(t, "the overlay to close", `document.querySelector(".kbd-overlay") === null`)
}

// TestReducedMotionIsHonoured is 7.4: with prefers-reduced-motion set,
// the timeline's bars and the viewer's drawer do not animate.
func TestReducedMotionIsHonoured(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.run(t, "asking for reduced motion",
		emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: "reduce"}}),
		chromedp.Navigate(s.URL+"/"),
	)
	s.waitSelector(t, "the timeline", ".tl-col")
	if got := s.str(t, `getComputedStyle(document.querySelector(".tl-col i") || document.querySelector(".tl-col")).transitionProperty`); got != "none" {
		t.Errorf("timeline bars still animate: transition-property %q", got)
	}
	s.openViewer(t, id)
	if got := s.str(t, `(() => { const d = document.createElement("div"); d.className = "drawer"; document.body.appendChild(d); const v = getComputedStyle(d).transitionDuration; d.remove(); return v; })()`); got != "0s" {
		t.Errorf("the drawer still slides: transition-duration %q", got)
	}
}

// controlKey names a control the way a person would find it again. A
// control with an id is named by it alone: its text can change while the
// walk runs (the timeline draws its axis after a fetch), and a key that
// includes live text never matches the one listed before (task 8.2).
const controlKey = `((a) => a.id ? (a.tagName + "#" + a.id) : (a.tagName + "." + String(a.className || "").replace(/\s+/g, ".") + "[" + (a.getAttribute("aria-label") || a.name || "") + "]:" + (a.textContent || "").trim().slice(0, 24)))`

// controlsExpr lists the visible controls in DOM order: links, buttons,
// inputs, selects and anything with a tab stop, none disabled, none
// inside a hidden panel.
const controlsExpr = `[...document.querySelectorAll('a[href], button, input, select, textarea, [tabindex]')]
  .filter(e => !e.disabled && e.tabIndex >= 0 && e.offsetParent !== null && !e.closest('[hidden]') && e.type !== 'hidden')
  .map(` + controlKey + `)`
