//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestUploadRows drops three files at once through the dropzone's input
// (task 3.2): one that parses, one the server already has, one that is
// not a log. Three rows appear and settle independently with the
// server's own copy, the list refreshes without a reload, and nothing
// on the page is rebuilt in between.
func TestUploadRows(t *testing.T) {
	s := newSession(t)
	s.login(t)
	s.readyMock(t) // the mock is now a known upload

	mock, _ := filepath.Abs(mockZip)
	crash, _ := filepath.Abs("../testdata/android/synthetic/crash.txt")
	junk := filepath.Join(t.TempDir(), "screenshot.png")
	if err := os.WriteFile(junk, []byte("\x89PNG\r\n\x1a\nnot a log at all"), 0o644); err != nil {
		t.Fatal(err)
	}

	s.run(t, "opening the upload section",
		chromedp.Navigate(s.URL+"/?upload=1"),
		chromedp.WaitVisible(`form.upload`, chromedp.ByQuery),
		chromedp.Evaluate(`window.__sift_marker = 42`, nil),
		chromedp.SetUploadFiles(`form.upload input[type="file"]`, []string{crash, mock, junk}, chromedp.ByQuery),
	)
	s.waitFor(t, "three rows with settled results", `(() => {
		const rows = [...document.querySelectorAll('form.upload [data-rows] .upload-row')];
		return rows.length === 3 && rows.every(r => !/Waiting|Uploading/.test(r.querySelector('.result').textContent));
	})()`)
	stage(t, s.tab, "rows")

	results := map[string]string{}
	s.jsonEval(t, `Object.fromEntries([...document.querySelectorAll('form.upload [data-rows] .upload-row')].map(r => [r.querySelector('.name').textContent, r.querySelector('.result').textContent.trim()]))`, &results)
	if !strings.Contains(results["crash.txt"], "Queued") || !strings.Contains(results["crash.txt"], "Open") {
		t.Errorf("crash.txt row = %q, want Queued — Open", results["crash.txt"])
	}
	if !strings.Contains(results["mock-submission.zip"], "Already uploaded on") {
		t.Errorf("mock row = %q, want the duplicate sentence", results["mock-submission.zip"])
	}
	// named for what it is, with what to upload instead (11.7)
	if !strings.Contains(results["screenshot.png"], "This file is a PNG image, not a debug log. In the app, send the debug log") {
		t.Errorf("junk row = %q, want a rejection sentence", results["screenshot.png"])
	}
	if n := s.num(t, `document.querySelectorAll('form.upload [data-rows] .upload-row .result.reject').length`); n != 1 {
		t.Errorf("%d rejected rows, want 1", n)
	}
	if n := s.num(t, `document.querySelectorAll('form.upload [data-rows] .upload-row .progress i').length`); n != 3 {
		t.Errorf("%d progress bars, want 3", n)
	}

	// the list picked up the new submission without a page load
	// one refresh after the batch settles brings in the new row without a reload
	s.waitFor(t, "the list to show two submissions", `document.querySelectorAll('#submissions-list tr[data-id]').length === 2`)
	if v := s.num(t, `window.__sift_marker || 0`); v != 42 {
		t.Error("the page reloaded during the upload")
	}
	if status := s.str(t, `document.querySelector('#upload-status').hidden ? 'hidden' : document.querySelector('#upload-status').textContent`); status != "hidden" {
		t.Errorf("the status line should clear when all uploads settle, got %q", status)
	}
}
