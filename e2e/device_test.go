//go:build e2e

package e2e

import (
	"testing"

	"github.com/chromedp/chromedp"
)

// TestDeviceTabOnAnIOSReport is task 11.3 in the browser: the Device tab
// fetches its facts the first time it shows — the model by name, the
// jailbreak check, the database size — and a link to the tab opens there.
func TestDeviceTabOnAnIOSReport(t *testing.T) {
	s := newSession(t)
	s.login(t)
	id := s.uploadZip(t, iosMockZip)
	s.waitReady(t, id)

	s.run(t, "opening the iOS report", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.waitSelector(t, "the Device tab", "#tab-device")
	if got := s.str(t, `document.querySelector("#device-facts .fv")?.textContent ?? "not loaded"`); got != "not loaded" {
		t.Errorf("the hidden Device tab read the log before it showed: %q", got)
	}
	s.click(t, "opening the Device tab", "#tab-device")
	s.waitText(t, "the model by name", `document.querySelector('#device-facts [aria-label="Phone"] .fv')?.textContent ?? ""`, "iPhone 17 Pro")
	s.waitText(t, "the jailbreak check", `[...document.querySelectorAll("#device-facts .fact")].find((f) => f.querySelector("dt").textContent === "Jailbreak check")?.querySelector(".fv").textContent ?? ""`, "Passed")
	s.waitText(t, "the database size", `[...document.querySelectorAll("#device-facts .fact")].find((f) => f.querySelector("dt").textContent === "Database")?.querySelector(".fv").textContent ?? ""`, "33.4 MB")
	if got := s.str(t, `new URL(location.href).searchParams.get("tab") ?? ""`); got != "device" {
		t.Errorf("the address says tab=%q, want device", got)
	}
	stage(t, s.tab, "device-tab")

	// a reload lands on the tab with its facts already in the page
	s.run(t, "reloading", chromedp.Reload())
	s.waitText(t, "the model after a reload", `document.querySelector('#device-facts [aria-label="Phone"] .fv')?.textContent ?? ""`, "iPhone 17 Pro")
}
