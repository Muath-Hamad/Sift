//go:build e2e

package e2e

import (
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
