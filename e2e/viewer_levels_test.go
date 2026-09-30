//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// chipColor is the computed text colour of the viewer's level chip l.
func chipColor(l string) string {
	return `getComputedStyle(document.querySelector('#viewer-toolbar [data-level="` + l + `"]')).color`
}

// tokenColor is a colour token as getComputedStyle reports it in the
// page's current theme (11.1 has three), so the checks follow the tokens
// rather than one theme's values.
func tokenColor(name string) string {
	return `(() => { const p = document.createElement("span"); p.style.color = "var(` + name + `)"; document.body.appendChild(p); const c = getComputedStyle(p).color; p.remove(); return c; })()`
}

// TestLevelChipsShowTheirState is 8.13 (M7): the viewer's V D I W E chips
// are in their level colour while on and the quiet --fg-2 while off (11.1:
// --fg-3 is for decoration, not for text), and toggling one changes it;
// the rule editor's checkbox chips keep their own on/off look.
func TestLevelChipsShowTheirState(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)

	want := map[string]string{}
	for _, l := range []string{"V", "D", "I", "W", "E"} {
		want[l] = s.str(t, tokenColor("--lvl-"+strings.ToLower(l)))
	}
	fg2 := s.str(t, tokenColor("--fg-2"))
	for l, c := range want {
		if got := s.str(t, chipColor(l)); got != c {
			t.Errorf("chip %s is on but its colour is %s, want %s", l, got, c)
		}
	}
	onBg := s.str(t, `getComputedStyle(document.querySelector('#viewer-toolbar [data-level="D"]')).backgroundColor`)

	s.clickUntil(t, "turning D off", `#viewer-toolbar [data-level="D"]`,
		`document.querySelector('#viewer-toolbar [data-level="D"]').getAttribute("aria-pressed") === "false"`)
	if got := s.str(t, chipColor("D")); got != fg2 {
		t.Errorf("chip D is off but its colour is %s, want --fg-2 %s", got, fg2)
	}
	if got := s.str(t, `getComputedStyle(document.querySelector('#viewer-toolbar [data-level="D"]')).backgroundColor`); got == onBg {
		t.Errorf("chip D has the same background on and off: %s", got)
	}
	if got := s.str(t, chipColor("I")); got != want["I"] {
		t.Errorf("chip I changed with D: %s", got)
	}

	s.clickUntil(t, "turning D back on", `#viewer-toolbar [data-level="D"]`,
		`document.querySelector('#viewer-toolbar [data-level="D"]').getAttribute("aria-pressed") === "true"`)
	if got := s.str(t, chipColor("D")); got != want["D"] {
		t.Errorf("chip D is on again but its colour is %s", got)
	}

	// the rule editor's chips are labels around checkboxes: off is --fg-2
	s.run(t, "opening the rules page", chromedp.Navigate(s.URL+"/rules"))
	s.waitSelector(t, "the rules table", "#rules-list")
	s.click(t, "opening a new rule", `.title-row .btn-primary`)
	s.waitSelector(t, "the rule editor's level chips", "#rule-editor label.chip-lvl .chip-check")
	var got struct {
		Off string `json:"off"`
		On  string `json:"on"`
	}
	s.jsonEval(t, `(() => {
		const chip = document.querySelector("#rule-editor label.chip-lvl.lvl-W");
		const box = chip.querySelector(".chip-check");
		box.checked = false; const off = getComputedStyle(chip).color;
		box.checked = true; const on = getComputedStyle(chip).color;
		return {off, on};
	})()`, &got)
	if got.Off != fg2 {
		t.Errorf("an unchecked rule-editor chip is %s, want --fg-2 %s", got.Off, fg2)
	}
	if got.On != want["W"] {
		t.Errorf("a checked rule-editor W chip is %s, want %s", got.On, want["W"])
	}
}
