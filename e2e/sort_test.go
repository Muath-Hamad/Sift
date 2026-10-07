//go:build e2e

package e2e

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Task 12.4 in a browser: a column header sorts its table, a second click
// reverses it, the sorted header says so (aria-sort and its arrow), and
// on the paged lists the sort survives the next page, a filter change and
// a reload.

// seedSorted inserts five parsed reports whose spans and severities each
// put them in a different order than their uploads do.
func seedSorted(t *testing.T, s *session) {
	t.Helper()
	now := time.Now()
	minute := int64(60 * 1000)
	for i, r := range []struct {
		id, platform, worst string
		span                int64 // minutes
	}{
		{"01SRT0000000000000000000S1", "android", "medium", 10},
		{"01SRT0000000000000000000S2", "ios", "critical", 3 * 24 * 60},
		{"01SRT0000000000000000000S3", "android", "", 60},
		{"01SRT0000000000000000000S4", "android", "high", 2 * 24 * 60},
		{"01SRT0000000000000000000S5", "ios", "low", 5},
	} {
		up := now.Add(-time.Duration(i+1) * time.Hour).UnixMilli()
		start := up - 7*24*60*minute
		if _, err := s.DB.Writer().ExecContext(context.Background(),
			`INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, platform, parse_status,
				manufacturer, model, os_version, app_version, content_start, content_end, worst_severity)
			 VALUES (?, ?, ?, 'zip', ?, 100, ?, 'ready', 'Google', 'Pixel 7', '14', '7.15.0', ?, ?, NULLIF(?, ''))`,
			r.id, up, r.id+".zip", "sha-"+r.id, r.platform, start, start+r.span*minute, r.worst); err != nil {
			t.Fatal(err)
		}
	}
}

// listRows is the submission ids the list shows, by their last two letters.
const listRows = `[...document.querySelectorAll("#submissions-list tr[data-id]")].map(r => r.dataset.id.slice(-2)).join(" ")`

// sortedBy is "label=direction" for every header of the table under sel
// that carries aria-sort.
func sortedBy(sel string) string {
	return `[...document.querySelectorAll(` + quote(sel+` thead th[aria-sort]`) + `)].map(th => th.textContent.trim() + "=" + th.getAttribute("aria-sort")).join(" ")`
}

func TestSortTheList(t *testing.T) {
	s := newSession(t)
	s.login(t)
	seedSorted(t, s)

	s.run(t, "opening the list two at a time", chromedp.Navigate(s.URL+"/?limit=2"))
	s.waitSelector(t, "the list", "#submissions-list tr[data-id]")
	s.waitText(t, "the default sort", sortedBy("#submissions-list"), "Uploaded=descending")
	s.waitText(t, "the newest first", listRows, "S1 S2")

	// Span: longest first, then shortest first
	s.click(t, "sorting by span", "#sort-list-span")
	s.waitText(t, "the longest first", listRows, "S2 S4")
	s.waitText(t, "the Span header", sortedBy("#submissions-list"), "Span=descending")
	if q := s.str(t, `location.search`); !strings.Contains(q, "sort=span") || !strings.Contains(q, "dir=desc") {
		t.Errorf("the address after sorting by span is %q", q)
	}
	if got := s.str(t, `document.activeElement?.id ?? ""`); got != "sort-list-span" {
		t.Errorf("the focus went to %q after the list was redrawn, want the Span header", got)
	}
	s.click(t, "reversing it", "#sort-list-span")
	s.waitText(t, "the shortest first", listRows, "S5 S1")
	s.waitText(t, "the Span header", sortedBy("#submissions-list"), "Span=ascending")

	// Severity: critical first, then clean first
	s.click(t, "sorting by severity", "#sort-list-severity")
	s.waitText(t, "the worst first", listRows, "S2 S4")
	s.waitText(t, "the Severity header", sortedBy("#submissions-list"), "Severity=descending")
	s.click(t, "reversing it", "#sort-list-severity")
	s.waitText(t, "clean first", listRows, "S3 S5")
	s.waitText(t, "the Severity header", sortedBy("#submissions-list"), "Severity=ascending")

	// the next page goes on in the same order
	s.click(t, "the next page", `#submissions-list .pager a`)
	s.waitText(t, "page 2, clean first", listRows, "S1 S4")
	s.waitText(t, "the Severity header on page 2", sortedBy("#submissions-list"), "Severity=ascending")

	// a filter change keeps it
	s.run(t, "choosing Android", chromedp.Evaluate(`(() => { const sel = document.querySelector('#filters select[name="platform"]'); sel.value = "android"; sel.dispatchEvent(new Event("change", { bubbles: true })); })()`, nil))
	s.waitText(t, "the Android reports, clean first", listRows, "S3 S1 S4")
	s.waitText(t, "the Severity header after the filter", sortedBy("#submissions-list"), "Severity=ascending")
	if q := s.str(t, `location.search`); !strings.Contains(q, "sort=severity") || !strings.Contains(q, "dir=asc") || !strings.Contains(q, "platform=android") {
		t.Errorf("the address after the filter change is %q", q)
	}
	if href := s.str(t, `document.querySelector("#submissions-list .chip-filter")?.getAttribute("href") ?? ""`); !strings.Contains(href, "sort=severity") {
		t.Errorf("the Platform chip drops the sort: %q", href)
	}
	stage(t, s.tab, "list-sorted")

	// and so does a reload
	s.run(t, "reloading", chromedp.Reload())
	s.waitSelector(t, "the list", "#submissions-list tr[data-id]")
	s.waitText(t, "the same order after the reload", listRows, "S3 S1 S4")
	s.waitText(t, "the Severity header after the reload", sortedBy("#submissions-list"), "Severity=ascending")

	// a click on Uploaded goes back to the default, and the address with it
	s.click(t, "sorting by upload again", "#sort-list-uploaded")
	s.waitText(t, "the newest first", listRows, "S1 S3 S4")
	s.waitFor(t, "the plain address", `!new URLSearchParams(location.search).has("sort")`)

	// a phone keeps the headers as a row of sort pills
	s.run(t, "a phone's width", chromedp.EmulateViewport(390, 844))
	s.waitFor(t, "the sort pills", `getComputedStyle(document.querySelector("#sort-list-span")).display !== "none" && document.querySelector("#sort-list-span").getBoundingClientRect().height > 0`)
	s.click(t, "sorting by span on a phone", "#sort-list-span")
	s.waitText(t, "the longest first on a phone", listRows, "S4 S3 S1")
	// the row of pills scrolls to show the sorted one
	s.waitFor(t, "the Span pill in view", `(() => { const p = document.querySelector("#sort-list-span").getBoundingClientRect(), row = document.querySelector("#submissions-list thead tr").getBoundingClientRect(); return p.left >= row.left && p.right <= row.right; })()`)
	s.run(t, "scrolling to the list", chromedp.Evaluate(`document.querySelector(".active-filters").scrollIntoView()`, nil))
	stage(t, s.tab, "list-sorted-phone")
}

// columnNumbers is a JavaScript expression for the numbers in column col
// of the table under sel, top to bottom.
func columnNumbers(sel string, col int) string {
	return `[...document.querySelectorAll(` + quote(sel+` tbody tr`) + `)].map(r => Number(r.cells[` + strconv.Itoa(col) + `].textContent.replace(/[^0-9]/g, "")))`
}

func TestSortTheAnalysis(t *testing.T) {
	s := newSession(t)
	s.readyMock(t)
	s.run(t, "opening the analysis page", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the recurring problems", "#signatures-list tr[data-signature]")
	s.waitText(t, "by files, as before", sortedBy("#signatures-list"), "Files=descending")

	// Total: the most lines first; the "by occurrences" toggle agrees
	totals := columnNumbers("#signatures-list", 1)
	s.click(t, "sorting by total", "#sort-sig-total")
	s.waitText(t, "the Total header", sortedBy("#signatures-list"), "Total=descending")
	s.waitText(t, "by occurrences pressed", `[...document.querySelectorAll("#signatures-list .seg button")].map(b => b.getAttribute("aria-pressed")).join(" ")`, "false true")
	s.waitFor(t, "the most lines first", `(() => { const n = `+totals+`; return n.length > 1 && n.every((v, i) => i === 0 || n[i-1] >= v) && n[0] > n[n.length-1]; })()`)
	stage(t, s.tab, "analysis-sorted")

	// again: the fewest first, and neither toggle is pressed
	s.click(t, "reversing it", "#sort-sig-total")
	s.waitText(t, "the Total header", sortedBy("#signatures-list"), "Total=ascending")
	s.waitFor(t, "the fewest lines first", `(() => { const n = `+totals+`; return n.length > 1 && n.every((v, i) => i === 0 || n[i-1] <= v); })()`)
	s.waitText(t, "neither toggle pressed", `[...document.querySelectorAll("#signatures-list .seg button")].map(b => b.getAttribute("aria-pressed")).join(" ")`, "false false")

	// Tag: A to Z first
	s.click(t, "sorting by tag", "#sort-sig-tag")
	s.waitText(t, "the Tag header", sortedBy("#signatures-list"), "Tag=ascending")
	// as SQLite's NOCASE compares, and the rows with no tag last
	s.waitFor(t, "the tags A to Z", `(() => {
		const t = [...document.querySelectorAll("#signatures-list tbody tr td.nowrap")].map(c => (c.firstChild?.textContent ?? "").trim().toLowerCase());
		const end = t.indexOf("") < 0 ? t.length : t.indexOf("");
		const named = t.slice(0, end);
		return named.length > 1 && named.every((v, i) => i === 0 || named[i-1] <= v) && t.slice(end).every(x => x === "");
	})()`)

	// a filter change keeps the sort (the bar is a plain form)
	s.waitFor(t, "the filter bar to become live", `document.querySelector("#analysis-filters.js") !== null`)
	s.run(t, "choosing the widest range", chromedp.Evaluate(`(() => { const sel = document.querySelector('#analysis-filters select[name="range"]'); sel.value = "all"; sel.dispatchEvent(new Event("change", { bubbles: true })); })()`, nil))
	s.waitFor(t, "the page to reload with the filter", `new URL(location.href).searchParams.get("range") === "all"`)
	s.waitSelector(t, "the list", "#signatures-list tr[data-signature]")
	s.waitText(t, "the Tag header after the filter", sortedBy("#signatures-list"), "Tag=ascending")
	if q := s.str(t, `location.search`); !strings.Contains(q, "sort=tag") {
		t.Errorf("the address after the filter change is %q", q)
	}

	// "by files" is the Files header's first click
	s.click(t, "by files", `#signatures-list .seg button:first-child`)
	s.waitText(t, "the Files header", sortedBy("#signatures-list"), "Files=descending")
	s.waitFor(t, "the plain address", `!new URLSearchParams(location.search).has("sort")`)

	// the Tags panel sorts in the browser: Total, most first, then fewest
	tags := `table[data-sort-table="tags"]`
	s.waitText(t, "the tags by files", sortedBy(tags), "Files=descending")
	tagTotals := columnNumbers(tags, 2)
	s.click(t, "sorting the tags by total", tags+` thead th:nth-child(3) button`)
	s.waitText(t, "the tags' Total header", sortedBy(tags), "Total=descending")
	s.waitFor(t, "the busiest tags first", `(() => { const n = `+tagTotals+`; return n.length > 1 && n.every((v, i) => i === 0 || n[i-1] >= v); })()`)
	s.click(t, "reversing it", tags+` thead th:nth-child(3) button`)
	s.waitText(t, "the tags' Total header", sortedBy(tags), "Total=ascending")
	s.waitFor(t, "the quietest tags first", `(() => { const n = `+tagTotals+`; return n.length > 1 && n.every((v, i) => i === 0 || n[i-1] <= v); })()`)
	if got := s.str(t, `document.querySelector(`+quote(tags+` thead th:nth-child(3) button`)+`).title`); got != "Sorted fewest first. Click for most first." {
		t.Errorf("the tags' Total header says %q", got)
	}
	stage(t, s.tab, "analysis-tags-sorted")

	// a signature's report list sorts on the server and swaps itself
	s.click(t, "opening the first recurring problem", `#signatures-list tr[data-signature] td.trunc a`)
	s.waitSelector(t, "the signature's reports", "#sig-subs tbody tr")
	s.waitText(t, "the newest first", sortedBy("#sig-subs"), "Uploaded=descending")
	s.click(t, "sorting them by span", "#sort-subs-span")
	s.waitText(t, "the Span header", sortedBy("#sig-subs"), "Span=descending")
	s.waitFor(t, "the address", `new URLSearchParams(location.search).get("sort") === "span"`)
	if n := s.num(t, `document.querySelectorAll("#sig-subs").length`); n != 1 {
		t.Errorf("the swap left %d report lists", n)
	}
	if got := s.str(t, `document.activeElement?.id ?? ""`); got != "sort-subs-span" {
		t.Errorf("the focus went to %q after the list was redrawn, want the Span header", got)
	}
}

// TestSortTheRules: the Rules table sorts in the browser, a switch flipped
// in a row leaves the order alone, and the pane drawn again after a clone
// comes back sorted the same way.
func TestSortTheRules(t *testing.T) {
	s := newSession(t)
	s.login(t)
	s.run(t, "opening the rules page", chromedp.Navigate(s.URL+"/rules"))
	s.waitSelector(t, "the rules table", "#rules-list tbody tr")

	names := `[...document.querySelectorAll("#rules-list tbody tr:not(.sub) td:nth-child(3)")].map(c => c.textContent.trim())`
	aToZ := `(() => { const n = ` + names + `; return n.length > 1 && n.every((v, i) => i === 0 || n[i-1].localeCompare(v, undefined, { sensitivity: "base", numeric: true }) <= 0); })()`
	zToA := `(() => { const n = ` + names + `; return n.length > 1 && n.every((v, i) => i === 0 || n[i-1].localeCompare(v, undefined, { sensitivity: "base", numeric: true }) >= 0); })()`

	s.click(t, "sorting by name", `#rules-list thead th:nth-child(3) button`)
	s.waitText(t, "the Name header", sortedBy("#rules-list"), "Name=ascending")
	s.waitFor(t, "the rules A to Z", aToZ)
	s.click(t, "reversing it", `#rules-list thead th:nth-child(3) button`)
	s.waitText(t, "the Name header", sortedBy("#rules-list"), "Name=descending")
	s.waitFor(t, "the rules Z to A", zToA)
	order := s.str(t, `[...document.querySelectorAll("#rules-list tbody tr")].map(r => r.id).join(" ")`)

	// a switch swaps its own row in place: nothing moves
	first := s.str(t, `document.querySelector("#rules-list tbody tr").id`)
	s.click(t, "switching the first rule off", "#"+first+" .switch")
	s.waitText(t, "the switch", `document.querySelector("#`+first+` .switch").getAttribute("aria-checked")`, "false")
	if got := s.str(t, `[...document.querySelectorAll("#rules-list tbody tr")].map(r => r.id).join(" ")`); got != order {
		t.Errorf("switching a rule off moved the rows:\n%s\nwas\n%s", got, order)
	}

	// a clone draws the pane again; the table keeps its sort
	s.click(t, "cloning a built-in", `#rules-list .row-actions button`)
	s.waitSelector(t, "the editor of the copy", "#rule-editor form")
	s.waitText(t, "the Name header after the redraw", sortedBy("#rules-list"), "Name=descending")
	s.waitFor(t, "the rules still Z to A", zToA)
	stage(t, s.tab, "rules-sorted")
}

// TestSortTheMetrics: a metric's steps move with it when the Metrics tab
// is sorted.
func TestSortTheMetrics(t *testing.T) {
	s := newSession(t)
	s.login(t)
	id := s.uploadZip(t, syntheticRows)
	s.waitReady(t, id)
	s.run(t, "opening the Metrics tab", chromedp.Navigate(s.URL+"/submissions/"+id+"?tab=metrics"))
	s.waitSelector(t, "the metrics table", `table[data-sort-table="metrics"] tbody tr`)
	sel := `table[data-sort-table="metrics"]`
	// each step row's event, as the row above its group names it
	groups := `(() => { const out = []; let head = ""; for (const r of document.querySelectorAll('` + sel + ` tbody tr')) { if (r.classList.contains("split")) out.push(head + ">" + r.cells[0].textContent.trim()); else head = r.cells[0].textContent.trim(); } return out.sort().join("|"); })()`
	before := s.str(t, groups)
	if before == "" {
		t.Fatal("the synthetic report's metrics have no steps")
	}
	p50s := `[...document.querySelectorAll('` + sel + ` tbody tr:not(.split)')].map(r => Number(r.cells[2].textContent.replace(/[^0-9.]/g, "")))`
	s.click(t, "sorting by p50", sel+` thead th:nth-child(3) button`)
	s.waitText(t, "the p50 header", sortedBy(sel), "p50=descending")
	s.waitFor(t, "the slowest first", `(() => { const n = `+p50s+`; return n.length > 1 && n.every((v, i) => i === 0 || n[i-1] >= v); })()`)
	if got := s.str(t, groups); got != before {
		t.Errorf("sorting moved steps away from their metric:\n%s\nwas\n%s", got, before)
	}
}
