//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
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

// unhealthyAndroidLog is the Android oracle with five things that keep
// messages from arriving turned on — FCM off, the background restriction,
// the Rare standby bucket, message notifications off, low memory — written
// as a plain-text log to upload (11.11).
func unhealthyAndroidLog(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../testdata/android/debuglog-mock-5.24.7.40.txt")
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	for _, r := range [][2]string{
		{"FCM           : true", "FCM           : false"},
		{"BkgRestricted : false", "BkgRestricted : true"},
		{"Current bucket: Active", "Current bucket: Rare"},
		{"Lowest bucket : Active", "Lowest bucket : Rare"}, // the worst bucket seen is never better than the current one
		{"lowMemory: false", "lowMemory: true"},
		{"Message notifications: true", "Message notifications: false"},
	} {
		if !strings.Contains(log, r[0]) {
			t.Fatalf("the oracle has no %q to change", r[0])
		}
		log = strings.Replace(log, r[0], r[1], 1)
	}
	p := filepath.Join(t.TempDir(), "DebugLogs.txt")
	if err := os.WriteFile(p, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestDeviceTabOnAnAndroidReport is task 11.11 in the browser: an Android
// report's Device tab reads the phone and what decides whether messages
// reach it; the oracle's healthy phone shows no warning, and a log with
// five delivery problems shows each as a warning.
func TestDeviceTabOnAnAndroidReport(t *testing.T) {
	s := newSession(t)
	s.login(t)
	id := s.uploadMock(t)
	s.waitReady(t, id)

	s.run(t, "opening the Android report", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.click(t, "opening the Device tab", "#tab-device")
	s.waitText(t, "the model", `document.querySelector('#device-facts [aria-label="Phone"] .fv')?.textContent ?? ""`, "samsung SM-G988B")
	s.waitText(t, "the background restriction", `[...document.querySelectorAll("#device-facts .fact")].find((f) => f.querySelector("dt").textContent === "Background restriction")?.querySelector(".fv").textContent ?? ""`, "None")
	if n := s.num(t, `document.querySelectorAll("#device-facts .fact.warn").length`); n != 0 {
		t.Errorf("the healthy phone shows %d warnings", n)
	}

	bad := s.uploadZip(t, unhealthyAndroidLog(t))
	s.waitReady(t, bad)
	s.run(t, "opening its Device tab", chromedp.Navigate(s.URL+"/submissions/"+bad+"?tab=device"))
	s.waitSelector(t, "the facts", "#device-facts .fact")
	var warned []string
	s.jsonEval(t, `[...document.querySelectorAll("#device-facts .fact.warn")].map((f) => f.querySelector("dt").textContent + ": " + f.querySelector(".fv").textContent)`, &warned)
	want := []string{"FCM push: Off", "Background restriction: Restricted", "App standby bucket: Rare", "Message notifications: Off", "Low on memory: Yes"}
	if strings.Join(warned, "; ") != strings.Join(want, "; ") {
		t.Errorf("the warnings read %q, want %q", warned, want)
	}
	stage(t, s.tab, "android-device-warnings")
}
