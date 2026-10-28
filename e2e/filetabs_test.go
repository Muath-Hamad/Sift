//go:build e2e

package e2e

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// iosFilesZip writes an iOS report of four logs, as the app zips them —
// two rolled main-app files, the notification extension, the share
// extension — cut from the iOS mock at entry starts (13.2), and returns
// its path and where each log starts in the joined log.txt. The first
// main-app file is the day before's, as a rolled log is.
func iosFilesZip(t *testing.T) (string, []int) {
	t.Helper()
	raw, err := os.ReadFile("../testdata/ios/debuglog-mock-5.21.27.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	// the first entry start at or after each cut
	cut := func(at int) int {
		for at < len(lines) && !bytes.HasPrefix(lines[at], []byte("20")) {
			at++
		}
		return at
	}
	cuts := []int{0, cut(220), cut(360), cut(480), len(lines)}
	dir := "iOS_Other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1/"
	names := []string{
		"com.example.app 2026-09-04--09-12-30-114.log",
		"com.example.app 2026-09-05--13-26-53-658.log",
		"com.example.app.SignalNSE 2026-09-05--13-26-48-346.log",
		"com.example.app.shareextension 2026-09-07--10-36-07-198.log",
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(dir + "message_description_other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1.txt")
	w.Write([]byte("Notifications stop arriving until I open the app"))
	var starts []int
	line := 1
	for i, name := range names {
		w, err := zw.Create(dir + name)
		if err != nil {
			t.Fatal(err)
		}
		body := bytes.Join(lines[cuts[i]:cuts[i+1]], nil)
		if i == 0 {
			body = bytes.ReplaceAll(body, []byte("2026/09/05 "), []byte("2026/09/04 "))
		}
		w.Write(body)
		starts = append(starts, line+1) // after the file's banner
		line += 1 + cuts[i+1] - cuts[i]
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "iOS_Other_report.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p, starts
}

// TestOneTabPerLog is 13.2 in the browser: a report of four logs opens on
// the first of four tabs, each named for the process that wrote it and
// when its first line was written, plus All files; a tab shows that log
// alone and the address keeps it; the arrow keys move along the tabs; a
// link to a line opens the log holding it.
func TestOneTabPerLog(t *testing.T) {
	s := newSession(t)
	s.login(t)
	zipPath, starts := iosFilesZip(t)
	id := s.uploadZip(t, zipPath)
	s.waitReady(t, id)

	s.run(t, "opening the report", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.waitSelector(t, "the file tabs", "[data-file-tabs] .file-tab")
	var labels []string
	s.jsonEval(t, `[...document.querySelectorAll("[data-file-tabs] .file-tab")].map((e) => e.textContent.replace(/\s+/g, " ").trim())`, &labels)
	if strings.Join(labels, "|") != "Main app · Sep 4 13:26|Main app · Sep 5 13:26|Notifications · Sep 5 13:26|Share extension · Sep 5 13:46|All files" {
		t.Errorf("the tabs read %q", labels)
	}
	firstThread := `document.querySelector("#viewer .rows .row[data-e] .thr")?.textContent ?? ""`
	s.waitText(t, "the first log's lines", firstThread, "[main]")
	if got := s.str(t, `document.querySelector('[data-file-tabs] [aria-selected="true"]').id + " " + new URL(location.href).searchParams.get("file")`); got != "file-tab-1 1" {
		t.Errorf("the page opened on %q, want the first tab and file=1", got)
	}
	first := s.str(t, entryCount)

	// the docked Events panel lists the open log's events alone: once the
	// tab has drawn it again, every row and its count are that log's
	panelOf := func(from, to int) string {
		return `(() => {
			const p = document.querySelector("#viewer-wrap .events");
			if (!p || p.dataset.stale || p.hidden) return false;
			const lines = [...p.querySelectorAll(".event[data-line]")].map((r) => Number(r.dataset.line));
			return lines.length === Number(p.querySelector(".events-head .mono").textContent) &&
				lines.every((l) => l >= ` + strconv.Itoa(from) + ` && l <= ` + strconv.Itoa(to) + `);
		})()`
	}
	staleEvents := `document.querySelector("#viewer-wrap .events").dataset.stale = "1"`
	s.waitFor(t, "the first log's events", panelOf(starts[0], starts[1]-2))
	s.run(t, "marking the panel", chromedp.Evaluate(staleEvents, nil))

	s.click(t, "the NSE tab", "#file-tab-3")
	s.waitText(t, "the notification extension's lines", firstThread, "[NSE]")
	s.waitFor(t, "the notification extension's events", panelOf(starts[2], starts[3]-2))
	nseEvents := s.num(t, `Number(document.querySelector("#viewer-wrap .events .events-head .mono").textContent)`)
	if got := s.str(t, `new URL(location.href).searchParams.get("file")`); got != "3" {
		t.Errorf("the address says file=%q, want 3", got)
	}
	if n := s.num(t, `Number(document.querySelector("#viewer .rows .row[data-e]").dataset.n)`); n < starts[2] || n >= starts[3] {
		t.Errorf("the NSE tab's first line is %d, want one in %d–%d", n, starts[2], starts[3]-1)
	}
	// the tab's time is its log's first line's
	if ts := s.str(t, `document.querySelector("#viewer .rows .row[data-e] .ts").textContent`); !strings.HasPrefix(ts, "13:26:") {
		t.Errorf("the NSE log starts at %q; its tab says 13:26", ts)
	}
	stage(t, s.tab, "nse-tab")

	// the arrow keys move along the tabs
	s.run(t, "focusing the tab", chromedp.Focus("#file-tab-3", chromedp.ByID))
	s.run(t, "pressing →", chromedp.KeyEvent(kb.ArrowRight))
	s.waitText(t, "the share extension's lines", firstThread, "[SAE]")
	if got := s.str(t, `document.activeElement.id`); got != "file-tab-4" {
		t.Errorf("→ focused %q, want the next tab", got)
	}

	s.run(t, "marking the panel", chromedp.Evaluate(staleEvents, nil))
	s.click(t, "All files", "#file-tab-all")
	s.waitText(t, "every log from its start", firstThread, "[main]")
	if all := s.str(t, entryCount); all == first {
		t.Errorf("All files counts %q, the same as the first log alone", all)
	}
	s.waitFor(t, "every log's events", `!document.querySelector("#viewer-wrap .events").dataset.stale`)
	if all := s.num(t, `Number(document.querySelector("#viewer-wrap .events .events-head .mono").textContent)`); all <= nseEvents {
		t.Errorf("All files lists %d events, the NSE log alone %d", all, nseEvents)
	}
	if got := s.str(t, `new URL(location.href).searchParams.get("file")`); got != "all" {
		t.Errorf("the address says file=%q, want all", got)
	}

	// a link to a line in the second log opens that log on that line
	s.run(t, "opening a line of the second log", chromedp.Navigate(s.URL+"/submissions/"+id+"?line="+strconv.Itoa(starts[1])))
	s.waitFor(t, "the cursor on the line", `document.querySelector("#viewer .rows .row.cursor")?.dataset.n === "`+strconv.Itoa(starts[1])+`"`)
	if got := s.str(t, `document.querySelector('[data-file-tabs] [aria-selected="true"]').id`); got != "file-tab-2" {
		t.Errorf("?line=%d opened on %q, want the second log's tab", starts[1], got)
	}

	// on a phone the row is wider than the screen: it scrolls to the open
	// tab, and keeps up as the arrows move along it
	inView := `(() => {
		const tab = document.querySelector('[data-file-tabs] [aria-selected="true"]');
		const row = tab.parentElement.getBoundingClientRect(), r = tab.getBoundingClientRect();
		return r.left >= row.left - 1 && r.right <= row.right + 1;
	})()`
	s.run(t, "a phone's width", chromedp.EmulateViewport(390, 844), chromedp.Navigate(s.URL+"/submissions/"+id+"?file=4"))
	s.waitSelector(t, "the file tabs", "[data-file-tabs] .file-tab")
	if !s.holds(`document.querySelector("[data-file-tabs]").scrollWidth > document.querySelector("[data-file-tabs]").clientWidth`, 0) {
		t.Fatal("the row of tabs fits a phone; this test needs it wider")
	}
	s.waitFor(t, "the share extension's tab in view", inView)
	s.run(t, "focusing the tab", chromedp.Focus("#file-tab-4", chromedp.ByID))
	s.run(t, "pressing Home", chromedp.KeyEvent(kb.Home))
	s.waitFor(t, "the first tab in view", `document.activeElement.id === "file-tab-1" && `+inView)
}
