//go:build e2e

package e2e

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// truth reads a JavaScript boolean out of the page.
func (s *session) truth(t *testing.T, expr string) bool {
	t.Helper()
	var b bool
	s.eval(t, expr, &b)
	return b
}

// the command palette is open while its dialog shows
const paletteOpen = `(() => { const p = document.querySelector(".palette"); return !!p && !p.hidden; })()`

// ctrlKey presses Ctrl and a letter as a keyboard does: one keyDown that
// carries the letter, then keyUp. chromedp.KeyEvent also sends a separate
// char event, which skips the page's preventDefault, so Windows Chrome
// types the letter into whatever the shortcut focused, and the palette
// opened by Ctrl+K reads "k" (12.1). It first waits for shell.js to mark
// the page ready: right after a navigation the page can be drawn before
// the module that listens for the shortcut has run, and a key pressed then
// is lost (12.3).
func ctrlKey(k string) chromedp.Action {
	up := strings.ToUpper(k)
	code, vk := "Key"+up, int64(up[0])
	return chromedp.ActionFunc(func(ctx context.Context) error {
		for deadline := time.Now().Add(10 * time.Second); ; {
			var ready bool
			if err := chromedp.Evaluate(`document.documentElement.dataset.shell === "ready"`, &ready).Do(ctx); err != nil {
				return err
			}
			if ready {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("shell.js never marked the page ready for its shortcuts")
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err := input.DispatchKeyEvent(input.KeyDown).WithKey(k).WithCode(code).WithText(k).WithUnmodifiedText(k).
			WithWindowsVirtualKeyCode(vk).WithModifiers(input.ModifierCtrl).Do(ctx); err != nil {
			return err
		}
		return input.DispatchKeyEvent(input.KeyUp).WithKey(k).WithCode(code).
			WithWindowsVirtualKeyCode(vk).WithModifiers(input.ModifierCtrl).Do(ctx)
	})
}

// TestCommandPaletteFindsAndOpens is 11.1's command palette: Ctrl+K from
// any page opens it with the input focused; typing finds the reports
// that match; Enter opens the first; a page's name goes to that page;
// Esc closes it and gives focus back.
func TestCommandPaletteFindsAndOpens(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.run(t, "opening the analysis page", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the analysis page", "main")

	s.run(t, "pressing Ctrl+K", ctrlKey("k"))
	s.waitFor(t, "the palette", paletteOpen)
	if !s.truth(t, `document.activeElement === document.querySelector(".palette-input input")`) {
		t.Error("the palette opened without focusing its input")
	}
	s.run(t, "typing a device", chromedp.SendKeys(".palette-input input", "samsung", chromedp.ByQuery))
	s.waitFor(t, "the report among the results", `!!document.querySelector('.palette-item[href="/submissions/`+id+`"]')`)
	if got := s.str(t, `document.querySelector('.palette-item[href="/submissions/`+id+`"] .pi-hint').textContent`); got != "medium" {
		t.Errorf("the report's hint reads %q, want its worst severity, medium", got)
	}
	if got := s.str(t, `document.querySelector('.palette-item[aria-selected="true"]')?.getAttribute("href") ?? ""`); got != "/submissions/"+id {
		t.Errorf("the selected item is %q, want the report", got)
	}
	s.run(t, "pressing Enter", chromedp.KeyEvent("\r"))
	s.waitFor(t, "the report page", `location.pathname === "/submissions/`+id+`"`)
	s.waitSelector(t, "the report header", "#header-panel")

	// a page by its name, and Esc gives focus back to where it was
	s.run(t, "opening the palette again", ctrlKey("k"))
	s.waitFor(t, "the palette", paletteOpen)
	s.run(t, "pressing Esc", chromedp.KeyEvent("\x1b"))
	s.waitFor(t, "the palette closed", `!`+paletteOpen)
	s.click(t, "the Search or jump to button", `.palette-trigger`)
	s.waitFor(t, "the palette", paletteOpen)
	s.run(t, "typing a page", chromedp.SendKeys(".palette-input input", "rules", chromedp.ByQuery))
	s.waitFor(t, "the Rules page first", `document.querySelector('.palette-item[aria-selected="true"]')?.getAttribute("href") === "/rules"`)
	s.run(t, "pressing Enter", chromedp.KeyEvent("\r"))
	s.waitFor(t, "the rules page", `location.pathname === "/rules"`)
}

// TestThemeMenuSwitchesAndRemembers is 11.1's themes: Match the system
// follows the browser's scheme; Light, Dark and High contrast are kept in
// this browser and applied before the page paints on the next one.
func TestThemeMenuSwitchesAndRemembers(t *testing.T) {
	s := newSession(t)
	s.login(t)
	theme := `document.documentElement.dataset.theme + "/" + document.documentElement.dataset.themePick`
	scheme := func(v string) chromedp.Action {
		return emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: v}})
	}

	s.run(t, "a browser that prefers dark", scheme("dark"))
	s.run(t, "opening the list", chromedp.Navigate(s.URL+"/"))
	s.waitText(t, "the system's dark theme", theme, "dark/system")
	s.run(t, "the browser turning light", scheme("light"))
	s.waitText(t, "the theme following it", theme, "light/system")

	pick := func(choice string) {
		t.Helper()
		s.clickUntil(t, "opening the theme menu", `[data-theme-menu] [data-menu-button]`, `document.querySelector('[data-theme-menu] [data-menu-button]').getAttribute("aria-expanded") === "true"`)
		s.click(t, "choosing "+choice, `[data-theme-choice="`+choice+`"]`)
	}
	pick("contrast")
	s.waitText(t, "high contrast", theme, "contrast/contrast")
	if got := s.str(t, `getComputedStyle(document.body).backgroundColor`); got != "rgb(0, 0, 0)" {
		t.Errorf("the high-contrast page is %s, want black", got)
	}
	pick("dark")
	s.waitText(t, "dark", theme, "dark/dark")
	if got := s.str(t, `document.querySelector('[data-theme-choice="dark"]').getAttribute("aria-checked")`); got != "true" {
		t.Errorf("Dark is not checked in the menu: %q", got)
	}
	// the choice outlives the page, and the system no longer decides
	s.run(t, "opening another page", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the analysis page", "main")
	s.waitText(t, "dark kept", theme, "dark/dark")
	s.run(t, "the browser turning light", scheme("light"))
	if got := s.str(t, theme); got != "dark/dark" {
		t.Errorf("a chosen theme followed the system: %s", got)
	}
	pick("system")
	s.waitText(t, "the system's theme again", theme, "light/system")
}

// TestFacetsPanelFilters is 11.1's facets panel: counts beside every level
// and tag, a click filters the log exactly as the toolbar would, the
// counts follow the other filters, and Clear puts everything back.
func TestFacetsPanelFilters(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)
	facet := func(key string) string { return `#facets [data-facet-key="` + key + `"]` }
	count := func(key string) string {
		return `(document.querySelector('` + facet(key) + ` .fn')?.textContent ?? "")`
	}

	s.waitFor(t, "the facets panel", `!document.querySelector("#facets").hidden && !!document.querySelector('`+facet("level-W")+`')`)
	s.waitText(t, "the warnings counted", count("level-W"), "24")
	s.waitText(t, "the busiest tag counted", count("tag-JobRunner"), "57")

	// a row is clicked by its checkbox: under the pointer, the middle of a
	// row holds its Only and Hide (12.2)
	s.click(t, "picking JobRunner", facet("tag-JobRunner")+" .box")
	s.waitText(t, "the log narrowed to it", entryCount, "57 of 340 entries")
	s.waitFor(t, "the tag chip in the toolbar", `[...document.querySelectorAll("#tag-chips [data-remove-tag]")].some((c) => c.dataset.removeTag === "JobRunner")`)
	s.waitFor(t, "the tag shown picked", `document.querySelector('`+facet("tag-JobRunner")+`').getAttribute("aria-pressed") === "true"`)
	if !strings.Contains(s.str(t, `location.search`), "tags=JobRunner") {
		t.Error("the URL does not carry the tag")
	}
	// the level counts are now the tag's; the tag counts are not narrowed by the tag
	s.waitFor(t, "the level counts following the tag", `(() => {
		const n = [...document.querySelectorAll('#facets [data-facet-level] .fn')].reduce((a, e) => a + Number(e.textContent.replace(/,/g, "")), 0);
		return n === 57;
	})()`)
	if got := s.str(t, count("tag-JobRunner")); got != "57" {
		t.Errorf("JobRunner counts %s under its own filter, want 57", got)
	}

	s.click(t, "hiding warnings", facet("level-W")+" .box")
	s.waitFor(t, "W off in the toolbar too", `document.querySelector('#viewer-toolbar [data-level="W"]').getAttribute("aria-pressed") === "false"`)
	s.waitFor(t, "the Clear button", `!document.querySelector('#viewer-toolbar [data-clear-filters]').hidden`)

	s.click(t, "clearing the filters", `#viewer-toolbar [data-clear-filters]`)
	s.waitText(t, "every entry back", entryCount, "340 entries")
	s.waitFor(t, "nothing picked", `!document.querySelector('#facets [aria-pressed="true"][data-facet-tag]') && document.querySelector('#viewer-toolbar [data-clear-filters]').hidden`)

	// the panel folds away, and stays folded on the next report
	s.click(t, "hiding the panel", `#viewer-toolbar [data-facets-toggle]`)
	s.waitFor(t, "the panel hidden", `document.querySelector("#facets").hidden`)
	s.openViewer(t, id)
	if !s.truth(t, `document.querySelector("#facets").hidden`) {
		t.Error("the hidden panel came back on the next page")
	}
}

// TestCopyLinkCopiesTheViewAsShown: a report's Copy link copies the page's
// address with the filters it shows, and says so.
func TestCopyLinkCopiesTheViewAsShown(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.run(t, "opening the log filtered to warnings", chromedp.Navigate(s.URL+"/submissions/"+id+"?levels=W"))
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitText(t, "the warnings", entryCount, "24 of 340 entries")
	s.eval(t, `(() => { window.__copied = []; navigator.clipboard.writeText = (t) => { window.__copied.push(t); return Promise.resolve(); }; return true; })()`, nil)

	s.click(t, "copying the link", `[data-copy-link]`)
	s.waitFor(t, "the toast", `[...document.querySelectorAll(".toast")].some((e) => e.textContent.includes("Link copied"))`)
	got := s.str(t, `window.__copied[0] ?? ""`)
	if !strings.HasPrefix(got, s.URL+"/submissions/"+id+"?") || !strings.Contains(got, "levels=W") {
		t.Errorf("copied %q, want this report's address with levels=W", got)
	}
}
