package web

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSubmissionsFilterChips is 11.1's "Filtered by" row on the list: one
// chip per filter that narrows it, in the bar's order, each linking to the
// list with every other filter kept.
func TestSubmissionsFilterChips(t *testing.T) {
	sep12 := time.Date(2026, 9, 12, 0, 0, 0, 0, time.UTC).UnixMilli()
	sep19 := time.Date(2026, 9, 19, 0, 0, 0, 0, time.UTC).UnixMilli()
	ms := func(n int64) string { return strconv.FormatInt(n, 10) }
	for _, c := range []struct {
		url  string
		want []filterChip
	}{
		{"/", nil},
		{"/?range=all", nil},
		{"/?platform=android&severity=critical&q=late", []filterChip{
			{Label: "Search", Value: "late", Href: "/?platform=android&severity=critical"},
			{Label: "Platform", Value: "Android", Href: "/?q=late&severity=critical"},
			{Label: "Severity", Value: "critical", Href: "/?platform=android&q=late"},
		}},
		{"/?range=7d&mode=content&version=5.24.7.40&os=13&device=SM-G988B&reason=Other&platform=ios", []filterChip{
			{Label: "Log date", Value: "last 7 days", Href: "/?device=SM-G988B&mode=content&os=13&platform=ios&reason=Other&version=5.24.7.40"},
			{Label: "Platform", Value: "iOS", Href: "/?device=SM-G988B&mode=content&os=13&range=7d&reason=Other&version=5.24.7.40"},
			{Label: "Version", Value: "5.24.7.40", Href: "/?device=SM-G988B&mode=content&os=13&platform=ios&range=7d&reason=Other"},
			{Label: "OS", Value: "13", Href: "/?device=SM-G988B&mode=content&platform=ios&range=7d&reason=Other&version=5.24.7.40"},
			{Label: "Device", Value: "SM-G988B", Href: "/?mode=content&os=13&platform=ios&range=7d&reason=Other&version=5.24.7.40"},
			{Label: "Reason", Value: "Other", Href: "/?device=SM-G988B&mode=content&os=13&platform=ios&range=7d&version=5.24.7.40"},
		}},
		// the timeline's window: to is the exclusive end, so Sep 12 to 19 is a week ending Sep 18
		{"/?from=" + ms(sep12) + "&to=" + ms(sep19), []filterChip{{Label: "Uploaded", Value: "Sep 12 – Sep 18", Href: "/", From: sep12, To: sep19}}},
		{"/?from=" + ms(sep12) + "&to=" + ms(sep12+24*3600*1000), []filterChip{{Label: "Uploaded", Value: "Sep 12", Href: "/", From: sep12, To: sep12 + 24*3600*1000}}},
		{"/?from=" + ms(sep12) + "&platform=android", []filterChip{
			{Label: "Uploaded", Value: "from Sep 12", Href: "/?platform=android", From: sep12},
			{Label: "Platform", Value: "Android", Href: "/?from=" + ms(sep12)},
		}},
		{"/?to=" + ms(sep19), []filterChip{{Label: "Uploaded", Value: "until Sep 18", Href: "/", To: sep19}}},
	} {
		got := listParams(httptest.NewRequest("GET", c.url, nil)).Chips()
		if len(got) != len(c.want) {
			t.Errorf("%s: %d chips %+v, want %+v", c.url, len(got), got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: chip %d = %+v, want %+v", c.url, i, got[i], c.want[i])
			}
		}
	}
}

// TestFilterChipsOnThePages: the list and the analysis page show the row
// with Clear all only while a filter narrows them, a date window names
// itself for the viewer's zone, and the pill of a set filter says so.
func TestFilterChipsOnThePages(t *testing.T) {
	s := newTestServer(t)
	c := login(t, s)

	plain := readBody(do(t, s, "GET", "/", opts{cookie: c}))
	if strings.Contains(plain, `class="active-filters"`) || strings.Contains(plain, `select is-set`) {
		t.Error("the unfiltered list shows filter chips or a set pill")
	}
	body := readBody(do(t, s, "GET", "/?platform=android&from=1757635200000&to=1758240000000", opts{cookie: c}))
	for _, want := range []string{
		`<div class="active-filters" aria-label="Active filters">`,
		`<a class="chip chip-filter" href="/?from=1757635200000&amp;to=1758240000000" title="Remove this filter">Platform: <strong>Android</strong>`,
		`<strong data-local-window data-from="1757635200000" data-to="1758240000000">Sep 12 – Sep 18</strong>`,
		`<a class="btn btn-quiet btn-sm" href="/">Clear all</a>`,
		`<label class="select is-set"><span class="label">Platform</span>`,
		`<label class="select"><span class="label">Version</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the filtered list lacks %s", want)
		}
	}

	if a := readBody(do(t, s, "GET", "/analysis", opts{cookie: c})); strings.Contains(a, `class="active-filters"`) {
		t.Error("the default analysis page shows filter chips")
	}
	a := readBody(do(t, s, "GET", "/analysis?platform=ios&range=all", opts{cookie: c}))
	for _, want := range []string{
		`href="/analysis?platform=ios" title="Remove this filter">Range: <strong>All time</strong>`,
		`href="/analysis?range=all" title="Remove this filter">Platform: <strong>iOS</strong>`,
		`<a class="btn btn-quiet btn-sm" href="/analysis">Clear all</a>`,
		`<label class="select is-set"><span class="label">Range</span>`,
	} {
		if !strings.Contains(a, want) {
			t.Errorf("the filtered analysis page lacks %s", want)
		}
	}
	if a := readBody(do(t, s, "GET", "/analysis?from=2026-09-01", opts{cookie: c})); !strings.Contains(a, `Dates: <strong>from 2026-09-01</strong>`) {
		t.Error("an open-ended window does not read \"from 2026-09-01\"")
	}
}
