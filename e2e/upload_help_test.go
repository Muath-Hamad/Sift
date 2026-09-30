//go:build e2e

package e2e

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestADroppedFolderIsExplained is task 11.7 in the browser: a folder
// dropped on the upload section gets a row saying to upload the app's zip
// (the drop is dispatched with a directory entry, which is what a real
// folder drop carries: a test cannot drag one in), and the section's guide
// says what to upload.
func TestADroppedFolderIsExplained(t *testing.T) {
	s := newSession(t)
	s.login(t)
	s.run(t, "opening the upload section", chromedp.Navigate(s.URL+"/?upload=1"))
	s.waitSelector(t, "the dropzone", "form.upload .dropzone")
	s.run(t, "dropping a folder", chromedp.Evaluate(`(() => {
		const ev = new Event("drop", { bubbles: true, cancelable: true });
		Object.defineProperty(ev, "dataTransfer", { value: {
			items: [{ webkitGetAsEntry: () => ({ isDirectory: true, name: "Android_report" }) }],
			files: [new File([""], "Android_report")],
		} });
		document.querySelector("form.upload .dropzone").dispatchEvent(ev);
		return true;
	})()`, nil))
	s.waitFor(t, "the folder's row", `[...document.querySelectorAll(".upload-row")].some((r) => r.querySelector(".name").textContent === "Android_report")`)
	got := s.str(t, `[...document.querySelectorAll(".upload-row")].find((r) => r.querySelector(".name").textContent === "Android_report").querySelector(".result").textContent`)
	if !strings.HasPrefix(got, "This is a folder. Upload the zip the app made for the report") {
		t.Errorf("the folder's row reads %q", got)
	}
	if n := s.num(t, `document.querySelectorAll(".upload-row").length`); n != 1 {
		t.Errorf("%d rows after dropping one folder; the folder itself was sent", n)
	}

	s.click(t, "opening the guide", "details.upload-help > summary")
	if got := s.str(t, `document.querySelector("details.upload-help").open ? document.querySelector("details.upload-help .intro-list").innerText : ""`); !strings.Contains(got, "Upload that zip as it is.") {
		t.Errorf("the guide reads %q", got)
	}
}

// wrongUploads writes four files an admin uploads by mistake — a
// screenshot, a 7z archive, an adb logcat dump and two reports' zips
// packed in one — and returns their paths.
func wrongUploads(t *testing.T) []string {
	t.Helper()
	appZip, err := os.ReadFile(mockZip)
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	zw := zip.NewWriter(&packed)
	for _, name := range []string{"Android_report_1.zip", "Android_report_2.zip"} {
		w, err := zw.Create(name)
		if err == nil {
			_, err = w.Write(appZip)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var paths []string
	for _, f := range []struct {
		name string
		body []byte
	}{
		{"screenshot.png", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")},
		{"logs.7z", []byte("7z\xbc\xaf\x27\x1c\x00\x04")},
		{"logcat.txt", []byte("--------- beginning of main\n10-23 13:02:28.499  6572  6572 I com.example.app: start\n")},
		{"two-reports.zip", packed.Bytes()},
	} {
		p := filepath.Join(dir, f.name)
		if err := os.WriteFile(p, f.body, 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

// TestARefusalIsReadInFull is task 11.9: a refused upload's row shows its
// whole sentence — what the file was and how to upload it right — wrapped
// over as many lines as it needs, never cut off with an ellipsis.
func TestARefusalIsReadInFull(t *testing.T) {
	s := newSession(t)
	s.login(t)
	s.run(t, "choosing four wrong files",
		chromedp.Navigate(s.URL+"/?upload=1"),
		chromedp.WaitVisible(`form.upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`form.upload input[type="file"]`, wrongUploads(t), chromedp.ByQuery),
	)
	s.waitFor(t, "four refusals", `document.querySelectorAll(".upload-row .result.reject").length === 4`)
	var clipped []string
	s.jsonEval(t, `[...document.querySelectorAll(".upload-row .result.reject")]
		.filter((r) => r.scrollWidth > r.clientWidth + 1 || r.scrollHeight > r.clientHeight + 1)
		.map((r) => r.closest(".upload-row").querySelector(".name").textContent)`, &clipped)
	if len(clipped) > 0 {
		t.Errorf("the refusals for %v are cut short", clipped)
	}
	if got := s.str(t, `[...document.querySelectorAll(".upload-row")].find((r) => r.querySelector(".name").textContent === "screenshot.png").querySelector(".result").innerText`); !strings.HasSuffix(got, "upload the zip it makes, as it is.") {
		t.Errorf("the screenshot's refusal reads %q, without how to upload it right", got)
	}
}
