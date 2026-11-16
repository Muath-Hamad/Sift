//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestMappingTranslatesTheLog (task 13.1): the Mappings tab sits after
// Settings and offers the oracle's two versions; choosing a mapping file
// whose name carries a version picks that version; the upload translates
// the report at once; the viewer then reads the 5.24.7.37 frames and tags
// with the source's names, leaves the letters two classes share alone
// where the line's own stack says nothing, and Names (or n) shows the log
// as written.
func TestMappingTranslatesTheLog(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)

	s.run(t, "opening Mappings", chromedp.Navigate(s.URL+"/mappings"))
	s.waitSelector(t, "the mapping form", "[data-mapping-form]")
	if got := s.str(t, `[...document.querySelectorAll(".nav-links a.nav-item")].map(a => a.textContent.trim()).join(",")`); !strings.HasSuffix(got, "Settings,Mappings") {
		t.Errorf("the nav reads %q; Mappings belongs after Settings", got)
	}
	if got := s.str(t, `document.querySelector("#mapping-version").value`); got != "5.24.7.40" {
		t.Errorf("the form starts on %q, want the newer version without a mapping", got)
	}
	stage(t, s.tab, "offered")

	// a click on the other version puts it in the field
	s.click(t, "the 5.24.7.37 chip", `.mapping-unmapped [data-pick-version="5.24.7.37"]`)
	s.waitText(t, "the version field", `document.querySelector("#mapping-version").value`, "5.24.7.37")
	s.click(t, "the 5.24.7.40 chip", `.mapping-unmapped [data-pick-version="5.24.7.40"]`)
	s.waitText(t, "the version field", `document.querySelector("#mapping-version").value`, "5.24.7.40")

	// the file's name carries 5.24.7.37: choosing it picks that version
	file, err := filepath.Abs("../testdata/android/synthetic/mapping-5.24.7.37.txt")
	if err != nil {
		t.Fatal(err)
	}
	s.run(t, "choosing the mapping file", chromedp.SetUploadFiles("#mapping-file", []string{file}, chromedp.ByQuery))
	s.waitText(t, "the version the file's name carries", `document.querySelector("#mapping-version").value`, "5.24.7.37")

	s.run(t, "uploading", chromedp.Evaluate(`document.querySelector("[data-mapping-form]").requestSubmit()`, nil))
	s.waitFor(t, "the stored notice", `location.search === "?uploaded=5.24.7.37" && document.body.innerText.includes("The mapping for 5.24.7.37 is stored.")`)
	// the table polls while the retrace runs, then says it reached the report
	for !s.truth(t, `!!document.querySelector('tr[data-version="5.24.7.37"] .mapping-done')`) {
		s.run(t, "reloading Mappings", chromedp.Navigate(s.URL+"/mappings"))
		s.waitSelector(t, "the versions table", "#mappings-table")
	}
	if got := s.str(t, `document.querySelector('tr[data-version="5.24.7.37"] .mapping-done').textContent.trim()`); got != "1 of 1" {
		t.Errorf("the 5.24.7.37 row says %q", got)
	}
	stage(t, s.tab, "mapped")

	// the viewer: the report's frames and tags with the source's names
	s.run(t, "opening line 842", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=842"))
	const row = `document.querySelector('#viewer .rows .row[data-n="%s"] %s')`
	q := func(n, sel string) string { return strings.Replace(strings.Replace(row, "%s", n, 1), "%s", sel, 1) }
	s.waitFor(t, "the mapped frame on line 842", q("842", ".msg")+` !== null && `+q("842", ".msg")+`.textContent.includes("org.thoughtcrime.securesms.jobs.UpdateApkJob.onRun(UpdateApkJob.java:113)")`)
	if got := s.str(t, q("842", ".tag")+`.textContent`); got != "BaseJob" {
		t.Errorf("line 842's tag reads %q; its entry's frames run through x3.p, BaseJob", got)
	}
	if got := s.str(t, q("842", ".tag")+`.dataset.tag`); got != "p" {
		t.Errorf("line 842's tag filters by %q; the filter keeps the letters", got)
	}
	if got := s.str(t, `document.querySelector("[data-names-toggle]").getAttribute("aria-pressed")`); got != "true" {
		t.Errorf("Names is %q, want pressed", got)
	}
	s.mustContain(t, "the header", "from the mapping for 5.24.7.37")
	stage(t, s.tab, "viewer-mapped")

	// Names: the log as written, in the address too. The stream reloads as
	// for a filter, so the stack is folded again: read its first line, 833
	s.click(t, "Names", "[data-names-toggle]")
	s.waitText(t, "line 833's tag as written", q("833", ".tag")+`?.textContent`, "p")
	if !strings.Contains(s.location(t), "names=raw") {
		t.Errorf("the address %q does not keep names=raw", s.location(t))
	}
	if got := s.str(t, `document.querySelector("[data-names-toggle]").getAttribute("aria-pressed")`); got != "false" {
		t.Errorf("Names is %q after the click, want unpressed", got)
	}
	// n turns it back
	s.run(t, "focusing the log", chromedp.Evaluate(`document.querySelector("#viewer").focus()`, nil))
	s.run(t, "pressing n", chromedp.KeyEvent("n"))
	s.waitText(t, "line 833's tag mapped again", q("833", ".tag")+`?.textContent`, "BaseJob")

	// p where it logs onOpen(): two classes share the letters, and the
	// line's own text names neither
	s.run(t, "opening line 670", chromedp.Navigate(s.URL+"/submissions/"+id+"?line=670"))
	s.waitFor(t, "the row for line 670", q("670", ".tag")+` !== null`)
	if got := s.str(t, q("670", ".tag")+`.textContent`); got != "p" {
		t.Errorf("line 670's tag reads %q, want the letters", got)
	}
}
