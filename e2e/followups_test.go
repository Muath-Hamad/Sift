//go:build e2e

package e2e

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// The 9.7 follow-ups from acceptance round 2 (N4–N7) and round 1's
// partly-fixed items, each walked in the browser.

// manyErrorsLog is the oracle's prefix and LOGCAT with a LOGGER stream of
// n E lines, so the docked events panel has more than one page.
func manyErrorsLog(t *testing.T, n int) string {
	t.Helper()
	raw, err := os.ReadFile("../testdata/android/debuglog-mock-5.24.7.40.txt")
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(raw, []byte("========= LOGGER ==========\n"))
	var b bytes.Buffer
	b.Write(raw[:i+len("========= LOGGER ==========\n")])
	for k := 0; k < n; k++ {
		b.WriteString("[5.24.7.37] [main ] 2024-10-23 13:02:28.702 GMT+03:00 E Sync: failure number " + strconv.Itoa(k) + "\n")
	}
	path := filepath.Join(t.TempDir(), "many-errors.txt")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestShowMoreEventsKeepsFocus (N4): pressing "Show more events" in the
// docked panel lands focus on the first row the page added, not on <body>.
func TestShowMoreEventsKeepsFocus(t *testing.T) {
	s := newSession(t)
	s.login(t)
	id := s.uploadZip(t, manyErrorsLog(t, 250))
	s.waitReady(t, id)
	s.openViewer(t, id)
	const more = `#viewer-wrap .events .events-more button`
	s.waitSelector(t, "the panel's Show more button", more)
	before := s.num(t, `document.querySelectorAll("#viewer-wrap .events .event").length`)
	s.run(t, "pressing Show more from the keyboard",
		chromedp.Focus(more, chromedp.ByQuery),
		chromedp.KeyEvent("\r"),
	)
	s.waitFor(t, "the next page of events", `document.querySelectorAll("#viewer-wrap .events .event").length > `+strconv.Itoa(before))
	s.waitFor(t, "focus on the first added row", `(() => { const a = document.activeElement; const rows = [...document.querySelectorAll("#viewer-wrap .events .event")]; return a && a.classList.contains("event") && rows.indexOf(a) === `+strconv.Itoa(before)+`; })()`)
}

// TestListRowKeepRestoresFocus (round 1's F12): Keep on a list row's delete
// confirm puts focus back on that row's Delete button.
func TestListRowKeepRestoresFocus(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.run(t, "opening the list", chromedp.Navigate(s.URL+"/"))
	del := `#submissions-list tr[data-id="` + id + `"] .row-actions button[aria-label="Delete"]`
	s.waitSelector(t, "the row's Delete button", del)
	s.run(t, "asking to delete from the keyboard", chromedp.Focus(del, chromedp.ByQuery), chromedp.KeyEvent("\r"))
	s.waitSelector(t, "the confirm row", `#submissions-list tr[data-confirm] [data-row-dismiss]`)
	s.run(t, "pressing Keep", chromedp.Focus(`#submissions-list tr[data-confirm] [data-row-dismiss]`, chromedp.ByQuery), chromedp.KeyEvent("\r"))
	s.waitFor(t, "the confirm row gone", `document.querySelector("#submissions-list tr[data-confirm]") === null`)
	s.waitFor(t, "focus back on the row's Delete", `document.activeElement === document.querySelector('`+del+`')`)
}

// TestDragCopyGivesRawLines (N6): a selection dragged across rows copies
// the raw log lines, one per line, not one cell per line.
func TestDragCopyGivesRawLines(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.openViewer(t, id)
	s.waitSelector(t, "row 671", `#viewer .rows .row[data-n="671"]`)
	var got string
	s.jsonEval(t, `(() => {
		const a = document.querySelector('#viewer .rows .row[data-n="669"] .ts');
		const z = document.querySelector('#viewer .rows .row[data-n="671"] .msg');
		const r = document.createRange(); r.setStartBefore(a); r.setEndAfter(z);
		const sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(r);
		const ev = new ClipboardEvent("copy", { bubbles: true, cancelable: true, clipboardData: new DataTransfer() });
		z.dispatchEvent(ev);
		return ev.defaultPrevented ? ev.clipboardData.getData("text/plain") : "NOT HANDLED";
	})()`, &got)
	want := "[5.24.7.37] [main ] 2024-10-23 13:02:28.702 GMT+03:00 I ApplicationContext: onCreate()\n" +
		"[5.24.7.37] [main ] 2024-10-23 13:02:28.723 GMT+03:00 I p: onOpen()\n" +
		"[5.24.7.37] [9344 ] 2024-10-23 13:02:28.742 GMT+03:00 D b0: ensureCustomChannelConsistency()"
	if got != want {
		t.Errorf("copied:\n%s\nwant the three raw lines", got)
	}
	// a selection inside one row stays the browser's
	s.jsonEval(t, `(() => {
		const a = document.querySelector('#viewer .rows .row[data-n="669"] .msg');
		const r = document.createRange(); r.selectNodeContents(a);
		const sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(r);
		const ev = new ClipboardEvent("copy", { bubbles: true, cancelable: true, clipboardData: new DataTransfer() });
		a.dispatchEvent(ev);
		return ev.defaultPrevented ? "HANDLED" : "native";
	})()`, &got)
	if got != "native" {
		t.Errorf("a one-row selection was %s, want left to the browser", got)
	}
}

// TestSearchMatchInsideAFoldedStackIsRevealed (N7): a search whose match is
// a frame of a folded stack expands the stack and lands on that frame,
// with the hit marked as the current one.
func TestSearchMatchInsideAFoldedStackIsRevealed(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.run(t, "opening the log with a search for a frame", chromedp.Navigate(s.URL+"/submissions/"+id+"?q=validateServiceResponse"))
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitText(t, "the match counter", matchBox, "1 of 2 matches")
	s.waitFor(t, "the frame row revealed with the current hit", `!!document.querySelector('#viewer .rows .row.frame[data-n="835"] mark.hit.cur')`)
	s.waitFor(t, "its entry expanded", `document.querySelector('#viewer .rows .row[data-n="833"] .fold')?.getAttribute("aria-expanded") === "true"`)
	stage(t, s.tab, "folded-match")
}

// TestTimelineHasAnAccessibleName (round 1's F13): the canvas is named by
// what it draws and each drawn column reads as its tooltip does.
func TestTimelineHasAnAccessibleName(t *testing.T) {
	s := newSession(t)
	s.readyMock(t)
	s.run(t, "opening the list", chromedp.Navigate(s.URL+"/"))
	s.waitFor(t, "a named timeline", `/^Submissions by (hour|day|week|month): 1 submission from /.test(document.querySelector("#timeline").getAttribute("aria-label") || "")`)
	if got := s.str(t, `document.querySelector("#timeline").getAttribute("role")`); got != "group" {
		t.Errorf("timeline role = %q, want group", got)
	}
	s.waitFor(t, "the drawn column named", `[...document.querySelectorAll("#timeline .tl-col")].some((c) => c.getAttribute("role") === "img" && /1 submission · 1 medium/.test(c.getAttribute("aria-label") || ""))`)
}

// TestControlsReachableOnANarrowWindow (round 1's F22): at 390 px, at
// 768 px and at 640 px (200 % zoom of a 1 280 px window) no page scrolls
// sideways and every control of the submission page sits inside the
// viewport.
func TestControlsReachableOnANarrowWindow(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	broken := filepath.Join(t.TempDir(), "broken.txt")
	if err := os.WriteFile(broken, []byte("===== SYSINFO =====\nTime : 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	failed := s.uploadZip(t, broken)
	s.run(t, "waiting for the broken upload to fail", chromedp.Navigate(s.URL+"/submissions/"+failed))
	s.waitFor(t, "the failed page", `document.querySelector("#header-panel .badge-status-failed") !== null`)

	const overflow = `(() => {
		const doc = document.documentElement;
		if (doc.scrollWidth <= doc.clientWidth + 1) return "";
		const bad = [...document.querySelectorAll("body *")].filter((e) => e.getBoundingClientRect().right > doc.clientWidth + 1 && e.offsetParent !== null).slice(0, 4);
		return "overflow " + doc.scrollWidth + " > " + doc.clientWidth + ": " + bad.map((e) => e.tagName + "." + String(e.className || "").split(" ")[0]).join(", ");
	})()`
	const controls = `(() => {
		const doc = document.documentElement;
		const sel = ['button[hx-post$="/rescan"]', 'button[hx-get$="/delete-confirm"]', '#thread-select', '#version-select', '#viewer-toolbar [data-wrap]', '#viewer-toolbar button[aria-controls]', '#events-tab-button', 'a[href$="/download"]'];
		const out = [];
		for (const q of sel) for (const e of document.querySelectorAll(q)) {
			const r = e.getBoundingClientRect();
			if (e.offsetParent !== null && (r.right > doc.clientWidth + 1 || r.left < -1)) out.push(q + " at " + Math.round(r.left) + "–" + Math.round(r.right));
		}
		return out.join("; ");
	})()`
	for _, width := range []int{390, 640, 768} {
		s.run(t, "sizing the window", chromedp.EmulateViewport(int64(width), 900))
		for _, page := range []string{"/", "/submissions/" + id, "/submissions/" + id + "?tab=events", "/analysis", "/rules", "/settings", "/submissions/" + failed, "/?upload=1"} {
			s.run(t, "opening "+page, chromedp.Navigate(s.URL+page))
			s.waitSelector(t, page, "main")
			if strings.HasPrefix(page, "/submissions/"+id) {
				s.waitFor(t, "the viewer's rows", `document.querySelectorAll("#viewer .rows .row").length > 0`)
			}
			if got := s.str(t, overflow); got != "" {
				t.Errorf("%d px, %s: %s", width, page, got)
			}
			if page == "/submissions/"+id {
				if got := s.str(t, controls); got != "" {
					t.Errorf("%d px, %s: controls outside the viewport: %s", width, page, got)
				}
			}
		}
	}
}

// TestFiltersThatHideEverythingSaySo (task 9.10, N16): a filter set that
// leaves no entry showed an empty grid under "0 of 340 entries"; it now
// says so, the way search says "No matches", with Clear filters beside it.
func TestFiltersThatHideEverythingSaySo(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)
	s.run(t, "opening the viewer filtered to a tag nothing carries", chromedp.Navigate(s.URL+"/submissions/"+id+"?tags=NoSuchTag"))
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitText(t, "the count", entryCount, "0 of 340 entries")
	s.waitText(t, "the empty-filter sentence", `document.querySelector("#viewer .viewer-notice")?.firstChild?.textContent.trim() ?? ""`, "No entries match these filters.")
	if got := s.str(t, `document.querySelector("#viewer").getAttribute("aria-rowcount")`); got != "0" {
		t.Errorf("aria-rowcount = %q while nothing matches, want 0", got)
	}
	s.click(t, "Clear filters", "#viewer .viewer-notice button")
	s.waitText(t, "the count after clearing", entryCount, "340 entries")
	s.waitFor(t, "the rows to come back", `document.querySelectorAll("#viewer .rows .row[data-n]").length > 0 && !document.querySelector("#viewer .viewer-notice")`)
	if got := s.str(t, `new URL(location.href).searchParams.get("tags") ?? ""`); got != "" {
		t.Errorf("the URL still carries tags=%q after Clear filters", got)
	}
}
