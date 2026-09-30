package web

import (
	"strings"
	"testing"
)

// TestTheUploadPanelSaysWhatToUpload is task 11.7's guide: the upload
// section says what each platform's app makes and what is not a log.
func TestTheUploadPanelSaysWhatToUpload(t *testing.T) {
	s := newTestServer(t)
	body := readBody(do(t, s, "GET", "/?upload=1", opts{cookie: login(t, s)}))
	for _, want := range []string{
		`<details class="intro upload-help" data-intro="upload">`, "What to upload, and how",
		"<code>Android_…zip</code> with <code>DebugLogs.txt</code> and <code>Feedback.txt</code> inside. Upload that zip as it is.",
		"<code>iOS_…zip</code>", "One zip per report, up to twenty at once",
		"No need to unzip, zip again or rename anything.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the upload panel lacks %s", want)
		}
	}
}
