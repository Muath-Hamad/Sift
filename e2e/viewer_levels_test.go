//go:build e2e

package e2e

import (
	"testing"

	"github.com/chromedp/chromedp"
)

// chipColor is the computed text colour of the viewer's level chip l.
func chipColor(l string) string {
	return `getComputedStyle(document.querySelector('#viewer-toolbar [data-level="` + l + `"]')).color`
}

// fg3 is --fg-3 (#545b64) as getComputedStyle reports it.
const fg3 = "rgb(84, 91, 100)"

// TestLevelChipsShowTheirState is 8.13 (M7): the viewer's V D I W E chips
// are in their level colour while on and --fg-3 on --bg-1 while off, and
// toggling one changes it; the rule editor's checkbox chips keep their
// own on/off look.
func TestLevelChipsShowTheirState(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)

	want := map[string]string{
		"V": "rgb(154, 163, 173)", "D": "rgb(122, 166, 217)", "I": "rgb(143, 191, 127)",
		"W": "rgb(217, 185, 74)", "E": "rgb(240, 115, 110)",
	}
	for l, c := range want {
		if got := s.str(t, chipColor(l)); got != c {
			t.Errorf("chip %s is on but its colour is %s, want %s", l, got, c)
		}
	}
	onBg := s.str(t, `getComputedStyle(document.querySelector('#viewer-toolbar [data-level="D"]')).backgroundColor`)

	s.clickUntil(t, "turning D off", `#viewer-toolbar [data-level="D"]`,
		`document.querySelector('#viewer-toolbar [data-level="D"]').getAttribute("aria-pressed") === "false"`)
	if got := s.str(t, chipColor("D")); got != fg3 {
		t.Errorf("chip D is off but its colour is %s, want --fg-3 %s", got, fg3)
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

	// the rule editor's chips are labels around checkboxes: off is --fg-3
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
	if got.Off != fg3 {
		t.Errorf("an unchecked rule-editor chip is %s, want --fg-3 %s", got.Off, fg3)
	}
	if got.On != want["W"] {
		t.Errorf("a checked rule-editor W chip is %s, want %s", got.On, want["W"])
	}
}
