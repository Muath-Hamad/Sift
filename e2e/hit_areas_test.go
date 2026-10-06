//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// probeJS defines siftProbe(selector, kind): for every control on screen
// that matches, it asks the browser what a click at a handful of points
// inside the control's border would land on, and lists the points that
// land elsewhere (task 12.3). The points are the four corners, 3px in
// (further in on a rounded corner, so the point is inside the border),
// the middle of the left and right edges, 3px in, and the centre; and,
// where the control has them, its caption and its chevron or icon.
//
// What counts as a hit depends on the kind:
//
//	pill   the native <select> itself: it is what opens the picker, and a
//	       click on the caption only focuses it. The corners are exactly
//	       3px in, the rounding notwithstanding.
//	group  a button of a segmented control, including in the gaps
//	       between its buttons
//	chip-x the remove button of a removable chip, its last, anywhere on
//	       its end of the chip
//	inside the control or anything inside it
const probeJS = `window.siftProbe = (sel, kind) => {
	const name = (e) => !e ? "nothing" : e.tagName.toLowerCase() + (e.id ? "#" + e.id : "") +
		(typeof e.className === "string" && e.className.trim() ? "." + e.className.trim().split(/\s+/).join(".") : "");
	const what = (e) => (e.getAttribute("aria-label") || e.textContent || "").trim().replace(/\s+/g, " ").slice(0, 32);
	const out = { probed: 0, misses: [] };
	for (const box of document.querySelectorAll(sel)) {
		if (!box.getClientRects().length) continue;
		box.scrollIntoView({ block: "center", inline: "nearest" });
		const b = box.getBoundingClientRect();
		const r = Math.min(parseFloat(getComputedStyle(box).borderTopLeftRadius) || 0, b.width / 2, b.height / 2);
		const d = kind === "pill" ? 3 : Math.max(3, Math.ceil(r * (1 - Math.SQRT1_2)) + 1);
		const mid = b.top + b.height / 2;
		const pts = [];
		const at = (n, e) => { if (!e) return; const q = e.getBoundingClientRect(); pts.push([n, q.left + q.width / 2, q.top + q.height / 2]); };
		let ok = (h) => box.contains(h);
		if (kind === "chip-x") {
			const x = box.querySelector(":scope > button:last-child");
			pts.push(["top-right", b.right - d, b.top + d], ["bottom-right", b.right - d, b.bottom - d], ["right edge", b.right - 3, mid]);
			at("icon", x);
			ok = (h) => !!x && x.contains(h);
		} else {
			pts.push(["top-left", b.left + d, b.top + d], ["top-right", b.right - d, b.top + d],
				["bottom-left", b.left + d, b.bottom - d], ["bottom-right", b.right - d, b.bottom - d],
				["left edge", b.left + 3, mid], ["right edge", b.right - 3, mid], ["centre", b.left + b.width / 2, mid]);
			if (kind === "pill") {
				const s = box.querySelector("select");
				at("caption", box.querySelector(".label"));
				at("chevron", box.querySelector(":scope > .icon"));
				ok = (h) => h === s;
			} else if (kind === "group") {
				const bs = [...box.querySelectorAll("button")];
				for (let i = 1; i < bs.length; i++) {
					const a = bs[i - 1].getBoundingClientRect(), c = bs[i].getBoundingClientRect();
					pts.push(["gap " + i, (a.right + c.left) / 2, mid]);
				}
				ok = (h) => !!h && !!h.closest("button") && box.contains(h.closest("button"));
			} else {
				at("icon", box.querySelector(".icon"));
			}
		}
		out.probed++;
		for (const [n, x, y] of pts) {
			const h = document.elementFromPoint(x, y);
			if (!ok(h)) out.misses.push(name(box) + " “" + what(box) + "” at its " + n + " (" + Math.round(x) + "," + Math.round(y) + ") hits " + name(h));
		}
	}
	return out;
}; true`

// sameLookJS measures every pill on screen twice, with its select
// stretched over it (.fit, controls.js) and without, and lists the pills
// whose box or value moved by more than half a pixel: the stretch makes
// the place a click opens the list bigger, never the pill.
const sameLookJS = `((sel) => {
	const out = { pills: 0, unfit: [], moved: [] };
	for (const pill of document.querySelectorAll(sel)) {
		if (!pill.getClientRects().length) continue;
		out.pills++;
		const name = (pill.querySelector(".label")?.textContent || pill.querySelector("select").name || "a pill").trim();
		if (!pill.classList.contains("fit")) { out.unfit.push(name); continue; }
		const s = pill.querySelector(":scope > select");
		const look = () => {
			const p = pill.getBoundingClientRect(), q = s.getBoundingClientRect(), cs = getComputedStyle(s);
			return { width: p.width, height: p.height, "value start": q.left + s.clientLeft + parseFloat(cs.paddingLeft) - p.left, "value end": q.right - s.clientLeft - parseFloat(cs.paddingRight) - p.left };
		};
		const a = look();
		pill.classList.remove("fit");
		const b = look();
		pill.classList.add("fit");
		for (const k of Object.keys(a)) if (Math.abs(a[k] - b[k]) > 0.5) out.moved.push(name + ": its " + k + " is " + a[k].toFixed(1) + "px, " + b[k].toFixed(1) + "px without the stretch");
	}
	return out;
})`

// checkSameLook fails the test for a pill the script did not stretch, or
// one the stretch changed the look of.
func (s *session) checkSameLook(t *testing.T, page, sel string, min int) {
	t.Helper()
	var got struct {
		Pills int
		Unfit []string
		Moved []string
	}
	s.jsonEval(t, sameLookJS+"("+quote(sel)+")", &got)
	if got.Pills < min {
		t.Errorf("%s: found %d pills, want at least %d", page, got.Pills, min)
	}
	for _, n := range got.Unfit {
		t.Errorf("%s: the %s pill's select was not stretched over it", page, n)
	}
	for _, m := range got.Moved {
		t.Errorf("%s: stretching the select moved the pill: %s", page, m)
	}
}

// drawn waits until the page has loaded and drawn twice since, so every
// module has run and every resize observer has reported.
func (s *session) drawn(t *testing.T) {
	t.Helper()
	s.run(t, "letting the page draw", chromedp.Evaluate(`new Promise((done) => {
		const twice = () => requestAnimationFrame(() => requestAnimationFrame(() => done(true)));
		if (document.readyState === "complete") twice(); else addEventListener("load", twice, { once: true });
	})`, nil, awaitPromise))
}

// probe is one kind of control a page must have, and how many at least.
type probe struct {
	sel, kind string
	min       int
}

// checkHits runs every probe on the page in the tab and fails the test
// with each point that missed its control.
func (s *session) checkHits(t *testing.T, page string, probes []probe) {
	t.Helper()
	s.drawn(t)
	s.run(t, "installing the hit probe", chromedp.Evaluate(probeJS, nil))
	for _, p := range probes {
		var got struct {
			Probed int
			Misses []string
		}
		s.jsonEval(t, fmt.Sprintf(`siftProbe(%s, %q)`, quote(p.sel), p.kind), &got)
		if got.Probed < p.min {
			t.Errorf("%s: found %d of %s on screen, want at least %d", page, got.Probed, p.sel, p.min)
		}
		for _, m := range got.Misses {
			t.Errorf("%s: a click inside %s lands outside it: %s", page, p.sel, m)
		}
	}
}

// TestFilterControlsReactInsideTheirBorder (task 12.3): every filter and
// sort control opens, or presses, from anywhere inside its border — a
// pill's caption, padding and chevron open its select as its value does —
// on the submissions list, the analysis page and a report, at desktop and
// phone width. A real click on the Severity pill's caption lands on the
// select, and choosing "critical" there narrows the list; a click on a
// search box's magnifier puts the caret in it.
func TestFilterControlsReactInsideTheirBorder(t *testing.T) {
	s := newSession(t)
	s.loginAs(t, "Reviewer A")
	mock := s.uploadMock(t)
	crash := s.uploadZip(t, "../testdata/android/synthetic/crash.txt")
	s.waitReady(t, crash)
	s.waitReady(t, mock)

	// --- the submissions list, filtered so its chips show -------------
	submissions := []probe{
		{"#filters .filter-bar .select", "pill", 6},
		{"#filters .seg", "group", 1},
		{"#filters .range", "group", 1},
		{"#filters .seg button, #filters .range button", "inside", 6},
		{"#filters .check", "inside", 1},
		{".active-filters .chip-filter", "inside", 1},
		{"[data-theme-menu] > [data-menu-button]", "inside", 1},
	}
	s.run(t, "opening the list filtered to Android", chromedp.Navigate(s.URL+"/?platform=android"))
	s.waitSelector(t, "the list", "#submissions-list table")
	stage(t, s.tab, "submissions")
	s.checkHits(t, "the submissions list", submissions)
	s.checkSameLook(t, "the submissions list", "#filters .select", 6)

	// --- the analysis page ---------------------------------------------
	s.run(t, "opening the analysis page filtered to Android", chromedp.Navigate(s.URL+"/analysis?platform=android"))
	s.waitSelector(t, "the recurring problems", "#signatures-list")
	stage(t, s.tab, "analysis")
	s.checkHits(t, "the analysis page", []probe{
		{"#analysis-filters .select", "pill", 5},
		// the sort toggle, while the page has one (12.4 sorts by the headers)
		{"#signatures-list .seg", "group", 0},
		{"#signatures-list .seg button", "inside", 0},
		{"#analysis-filters .check", "inside", 1},
		{".active-filters .chip-filter", "inside", 1},
	})
	s.checkSameLook(t, "the analysis page", "#analysis-filters .select", 5)

	// --- the rule editor's selects fill their field ---------------------
	s.run(t, "opening a new rule", chromedp.Navigate(s.URL+"/rules?edit=new"))
	s.waitSelector(t, "the rule editor", "#rule-editor form")
	s.checkHits(t, "the rule editor", []probe{{".rule-editor .select", "pill", 5}})
	s.checkSameLook(t, "the rule editor", ".rule-editor .select", 5)

	// --- a report: a tag filter and a hidden tag make the chips --------
	s.run(t, "opening the report with a tag shown and one hidden", chromedp.Navigate(s.URL+"/submissions/"+mock+"?tags=JobManager&xtags=Sync"))
	s.waitFor(t, "the viewer's rows", `document.querySelectorAll("#viewer .rows .row").length > 0`)
	s.waitSelector(t, "the facets", "#facets .facet-item")
	stage(t, s.tab, "report")
	s.checkHits(t, "the report", []probe{
		{"#viewer-toolbar .select", "pill", 1},
		{"#viewer-toolbar .chip-lvl", "inside", 5},
		{"#viewer-toolbar [data-add-tag]", "inside", 1},
		{"#tag-chips .chip:not(.chip-add)", "chip-x", 1},
		{"#hide-chips .chip", "chip-x", 1},
		{"#viewer-toolbar .btn", "inside", 3},
		{"#facets li:has(> .facet-item)", "inside", 5}, // a row, whatever buttons it holds
		{"#tabs [role=tab]", "inside", 3},
		{".review-pill", "inside", 1},
	})
	s.checkSameLook(t, "the report", "#viewer-toolbar .select", 1)

	// --- a phone: the pills wrap, and still open from anywhere ----------
	s.run(t, "narrowing to a phone", chromedp.EmulateViewport(390, 844), chromedp.Navigate(s.URL+"/"))
	s.waitSelector(t, "the list", "#submissions-list")
	s.checkHits(t, "the submissions list on a phone", []probe{{"#filters .filter-bar .select", "pill", 6}})
	s.checkSameLook(t, "the submissions list on a phone", "#filters .select", 6)
	s.run(t, "opening the analysis page", chromedp.Navigate(s.URL+"/analysis"))
	s.waitSelector(t, "the analysis filters", "#analysis-filters")
	s.checkHits(t, "the analysis page on a phone", []probe{{"#analysis-filters .select", "pill", 5}})
	s.checkSameLook(t, "the analysis page on a phone", "#analysis-filters .select", 5)
	s.run(t, "back to a desktop", chromedp.EmulateViewport(viewportW, viewportH))

	// --- a real click on the Severity pill's caption ---------------------
	s.run(t, "opening the list", chromedp.Navigate(s.URL+"/"))
	s.waitFor(t, "both reports listed", `document.querySelectorAll("#submissions-list tr[data-id]").length === 2`)
	s.drawn(t)
	var at struct{ X, Y float64 }
	s.jsonEval(t, `(() => {
		const q = document.querySelector('select[name="severity"]').closest(".select").querySelector(".label").getBoundingClientRect();
		window.siftDown = null;
		document.addEventListener("mousedown", (e) => { window.siftDown = e.target; }, { capture: true, once: true });
		return { x: q.left + q.width / 2, y: q.top + q.height / 2 };
	})()`, &at)
	s.run(t, "clicking the word Severity", chromedp.MouseClickXY(at.X, at.Y))
	if got := s.str(t, `(() => { const e = window.siftDown; return !e ? "nothing" : e.tagName.toLowerCase() + (e.name ? "[name=" + e.name + "]" : "") + "." + e.className; })()`); got != "select[name=severity]." {
		t.Errorf("a click on the word Severity lands on %s, not on the select that opens the list of severities", got)
	}
	s.waitFor(t, "the Severity select focused", `document.activeElement === document.querySelector('select[name="severity"]')`)
	// headless Edge draws no native list; close it if one opened, then
	// choose as the list would
	s.run(t, "closing the list", chromedp.KeyEvent("\x1b"))
	stage(t, s.tab, "severity-focused")
	s.run(t, "choosing critical", chromedp.Evaluate(`(() => { const sel = document.querySelector('select[name="severity"]'); sel.value = "critical"; sel.dispatchEvent(new Event("change", { bubbles: true })); })()`, nil))
	s.waitFor(t, "only the crash listed", `document.querySelectorAll("#submissions-list tr[data-id]").length === 1 && !!document.querySelector('#submissions-list tr[data-id="`+crash+`"]')`)
	if loc := s.location(t); !strings.Contains(loc, "severity=critical") {
		t.Errorf("the address does not carry the severity: %s", loc)
	}
	if !s.holds(`document.querySelector('select[name="severity"]').closest(".select").classList.contains("is-set")`, 0) {
		t.Error("the Severity pill does not show it is set after choosing critical")
	}
	stage(t, s.tab, "severity-critical")
	// back to the whole list: htmx brings the page back as it was, and the
	// pill says "any" without the accent
	s.run(t, "going back", chromedp.Evaluate(`history.back()`, nil))
	s.waitFor(t, "the whole list back", `!location.search.includes("severity") && document.querySelectorAll("#submissions-list tr[data-id]").length === 2`)
	s.drawn(t)
	if got := s.str(t, `(() => { const sel = document.querySelector('select[name="severity"]'); return sel.value + (sel.closest(".select").classList.contains("is-set") ? " set" : " unset") + (sel.closest(".select").classList.contains("fit") ? " fit" : ""); })()`); got != " unset fit" {
		t.Errorf("back on the whole list, the Severity pill reads %q, want the value any (\"\") unset and stretched", got)
	}

	// --- a click on a search box's magnifier puts the caret in it ---------
	clickIn := func(what, box, input string) {
		t.Helper()
		s.drawn(t)
		s.run(t, "leaving every field", chromedp.Evaluate(`document.activeElement?.blur?.()`, nil))
		var p struct{ X, Y float64 }
		s.jsonEval(t, `(() => { const q = document.querySelector(`+quote(box)+` + " > .icon").getBoundingClientRect(); return { x: q.left + q.width / 2, y: q.top + q.height / 2 }; })()`, &p)
		s.run(t, "clicking the magnifier of "+what, chromedp.MouseClickXY(p.X, p.Y))
		if !s.holds(`document.activeElement === document.querySelector(`+quote(input)+`)`, 0) {
			t.Errorf("a click on the magnifier of %s leaves the caret out of it (focus on %s)", what,
				s.str(t, `document.activeElement ? document.activeElement.tagName + "#" + document.activeElement.id : "nothing"`))
		}
		// and on its left padding
		s.run(t, "leaving the field", chromedp.Evaluate(`document.activeElement?.blur?.()`, nil))
		s.jsonEval(t, `(() => { const q = document.querySelector(`+quote(box)+`).getBoundingClientRect(); return { x: q.left + 4, y: q.top + q.height / 2 }; })()`, &p)
		s.run(t, "clicking the left padding of "+what, chromedp.MouseClickXY(p.X, p.Y))
		if !s.holds(`document.activeElement === document.querySelector(`+quote(input)+`)`, 0) {
			t.Errorf("a click on the left padding of %s leaves the caret out of it", what)
		}
	}
	clickIn("the list's search", "#filters .search", "#list-search")
	s.openViewer(t, mock)
	clickIn("the log's search", "#viewer-toolbar .search", "#search-input")
}
