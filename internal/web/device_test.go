package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeviceTab is tasks 11.3 and 11.11 in the web: an iOS or Android
// report has a Device tab that fetches its body the first time it shows
// (or has it at once when the link opens on it); the body reads the stored
// log and says so when it cannot.
func TestDeviceTab(t *testing.T) {
	s, c := newPipelineServer(t)
	android := uploadMock(t, s, c)
	ios := uploadFile(t, s, c, iosMockZipPath)

	for platform, id := range map[string]string{"iOS": ios, "Android": android} {
		page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
		for _, want := range []string{
			`<button role="tab" type="button" id="tab-device" aria-controls="panel-device" data-tab="device" aria-selected="false">Device</button>`,
			`<div class="tabpanel scroll" role="tabpanel" id="panel-device" aria-labelledby="tab-device" data-panel="device" hidden>`,
			`hx-get="/submissions/` + id + `/device" hx-trigger="intersect once"`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("the %s report lacks %s", platform, want)
			}
		}
	}

	body := readBody(do(t, s, "GET", "/submissions/"+ios+"/device", opts{cookie: c}))
	for _, want := range []string{
		`<section class="device-group" aria-label="Phone"><h2 class="card-title">Phone</h2>`,
		`<dt>Model</dt><dd><span class="fv">iPhone 17 Pro</span><span class="fnote">iPhone18,1 · board V53AP</span></dd>`,
		`<dt>iOS</dt><dd><span class="fv">26.6.1</span><span class="fnote">build 23G83</span></dd>`,
		`<div class="fact"><dt>Jailbreak check</dt><dd><span class="fv">Passed</span>`,
		`<dt>Version</dt><dd><span class="fv">5.21.27</span><span class="fnote">build 2</span></dd>`,
		`<dt>Database</dt><dd><span class="fv">33.4 MB</span>`,
		`<dt>Memory while processing messages</dt><dd><span class="fv">up to 56.9 MB</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the device body lacks %s", want)
		}
	}

	// a link straight to the tab carries the body in the page
	direct := readBody(do(t, s, "GET", "/submissions/"+ios+"?tab=device", opts{cookie: c}))
	if !strings.Contains(direct, `data-panel="device">`) || !strings.Contains(direct, "iPhone 17 Pro") || strings.Contains(direct, `hx-trigger="intersect once"`) {
		t.Error("?tab=device does not open on the Device tab with its facts")
	}

	// the Android report's facts, from the sections before its streams
	// (11.11): a healthy phone, so no warning
	body = readBody(do(t, s, "GET", "/submissions/"+android+"/device", opts{cookie: c}))
	for _, want := range []string{
		`<section class="device-group" aria-label="Message delivery"><h2 class="card-title">Message delivery</h2>`,
		`<dt>Model</dt><dd><span class="fv">samsung SM-G988B</span><span class="fnote">product z3sxxx</span></dd>`,
		`<div class="fact"><dt>Background restriction</dt><dd><span class="fv">None</span></dd></div>`,
		`<dt>App standby bucket</dt><dd><span class="fv">Active</span>`,
		`<dt>Version</dt><dd><span class="fv">5.24.7.40</span><span class="fnote">build 9309 · commit 52cc5a8ef</span></dd>`,
		`<dt>Phone memory</dt><dd><span class="fv">10.6 GB</span><span class="fnote">5.4 GB free</span></dd>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the Android device body lacks %s", want)
		}
	}
	if strings.Contains(body, "fact warn") {
		t.Error("the oracle's healthy phone shows a warning")
	}
	if direct := readBody(do(t, s, "GET", "/submissions/"+android+"?tab=device", opts{cookie: c})); !strings.Contains(direct, `data-tab="device" aria-selected="true"`) || !strings.Contains(direct, "samsung SM-G988B</span>") ||
		!strings.Contains(direct, "whether messages can reach the phone (push, background limits, notifications)") {
		t.Error("?tab=device does not open an Android report on its Device tab, with its facts and its intro")
	}

	if res := do(t, s, "GET", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/device", opts{cookie: c}); res.StatusCode != 404 {
		t.Errorf("device body of an unknown report = %d, want 404", res.StatusCode)
	}

	// the log gone from disk: a sentence, not a blank tab
	dir, err := s.deps.Files.SubmissionDir(ios)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "log.txt")); err != nil {
		t.Fatal(err)
	}
	if body := readBody(do(t, s, "GET", "/submissions/"+ios+"/device", opts{cookie: c})); !strings.Contains(body, `<div class="notice notice-error" role="alert">The log file is missing from disk.</div>`) {
		t.Errorf("a missing log reads: %s", body)
	}
}

// TestNoDeviceTabWithoutAReader: a server with no platform readers (no
// pipeline) offers no Device tab and answers its body with a 404.
func TestNoDeviceTabWithoutAReader(t *testing.T) {
	s := newTestServer(t)
	c := login(t, s)
	ids := seedList(t, s)
	if res := do(t, s, "GET", "/submissions/"+ids[0]+"/device", opts{cookie: c}); res.StatusCode != 404 {
		t.Errorf("device body without a reader = %d, want 404", res.StatusCode)
	}
}

// TestDeviceFactsFragmentStates: the words for a log that says nothing.
func TestDeviceFactsFragmentStates(t *testing.T) {
	s := newTestServer(t)
	var b strings.Builder
	if err := s.fragments.ExecuteTemplate(&b, "device-facts", deviceView{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "This log says nothing about the device that wrote it.") {
		t.Errorf("empty facts read: %s", b.String())
	}
}
