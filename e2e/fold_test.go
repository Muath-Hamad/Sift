//go:build e2e

package e2e

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestExpandedHugeEntryStaysWindowed (task 9.2, N3): expanding an entry
// with 4 095 folded frames keeps the page near the viewer's ~300-row
// guide, wherever the reader scrolls inside it, and the tail the cut
// left says it continues the entry.
func TestExpandedHugeEntryStaysWindowed(t *testing.T) {
	raw, err := os.ReadFile("../testdata/android/debuglog-mock-5.24.7.40.txt")
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(raw, []byte("========= LOGGER ==========\n"))
	var b bytes.Buffer
	b.Write(raw[:i+len("========= LOGGER ==========\n")])
	b.WriteString("[5.24.7.37] [9361 ] 2024-10-23 13:02:28.702 GMT+03:00 E HugeStack: java.lang.RuntimeException: boom\n")
	for k := 0; k < 4999; k++ {
		b.WriteString("\tat org.foo.Bar.baz(Bar.java:1)\n")
	}
	b.WriteString("[5.24.7.37] [main ] 2024-10-23 13:02:29.000 GMT+03:00 I ApplicationContext: onCreate()\n")
	path := filepath.Join(t.TempDir(), "huge-stack.txt")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	s := newSession(t)
	s.login(t)
	id := s.uploadZip(t, path)
	s.waitReady(t, id)

	s.run(t, "opening the log at the huge entry", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=669"))
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitSelector(t, "the huge entry's fold control", `#viewer .rows .row[data-n="669"] .fold`)
	s.clickUntil(t, "expanding the huge entry", `#viewer .rows .row[data-n="669"] .fold`,
		`document.querySelector('#viewer .rows .row[data-n="669"] .fold[aria-expanded="true"]') !== null`)
	s.waitFor(t, "frame rows", `document.querySelectorAll("#viewer .rows .row.frame").length > 0`)
	const guide = 400
	if n := s.num(t, `document.querySelectorAll("#viewer .rows .row").length`); n > guide {
		t.Errorf("the page holds %d rows with the entry expanded, want under %d", n, guide)
	}
	if n := s.num(t, `document.querySelector("#viewer").getAttribute("aria-rowcount") | 0`); n < 4095 {
		t.Errorf("aria-rowcount = %d, want the frames counted", n)
	}

	// deep inside the stack the window is still a window
	s.run(t, "scrolling into the stack", chromedp.Evaluate(`document.querySelector("#viewer").scrollTop += 2000 * 20; true`, nil))
	s.waitFor(t, "frame rows deep in the stack", `[...document.querySelectorAll("#viewer .rows .row.frame")].some(r => +r.dataset.n > 2500)`)
	if n := s.num(t, `document.querySelectorAll("#viewer .rows .row").length`); n > guide {
		t.Errorf("the page holds %d rows scrolled into the stack, want under %d", n, guide)
	}
	stage(t, s.tab, "huge-stack-expanded")

	// the tail the cut left continues the entry: same level, a time, and it says so
	s.run(t, "opening the log at the tail", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=4765"))
	s.waitSelector(t, "the tail row", `#viewer .rows .row[data-n="4765"] .fold`)
	if got := s.str(t, `document.querySelector('#viewer .rows .row[data-n="4765"] .fold').textContent`); got != "+903 frames, continued" {
		t.Errorf("the tail's fold control reads %q, want \"+903 frames, continued\"", got)
	}
}
