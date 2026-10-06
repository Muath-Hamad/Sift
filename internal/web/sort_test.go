package web

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/store"
)

// Task 12.4: a column header sorts its table, and a second click reverses
// it. These are the address's side of it — what sort= and dir= mean, what
// each header's next click asks for, and that the pager, the chips, the
// refresh and the filter form keep the sort. The browser's side is
// e2e/sort_test.go.

func TestReadSortFallsBackAndClicksReverse(t *testing.T) {
	q := func(kv ...string) url.Values {
		v := url.Values{}
		for i := 0; i+1 < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	for _, c := range []struct {
		q    url.Values
		cols []sortCol
		want store.Sort
	}{
		{q(), listCols, listDefaultSort},
		{q("sort", "span"), listCols, store.Sort{Key: "span"}},                          // most to least first
		{q("sort", "span", "dir", "asc"), listCols, store.Sort{Key: "span", Asc: true}}, // and the other way
		{q("sort", "device"), listCols, store.Sort{Key: "device", Asc: true}},           // a text column: A to Z first
		{q("sort", "device", "dir", "desc"), listCols, store.Sort{Key: "device"}},
		{q("sort", "span", "dir", "sideways"), listCols, store.Sort{Key: "span"}}, // an unknown dir is the column's first way
		{q("sort", "span;DROP TABLE submissions"), listCols, listDefaultSort},     // an unknown key is the default
		{q("sort", "review"), subsCols, listDefaultSort},                          // not a column of that table
		{q("sort", "files"), listCols, listDefaultSort},                           // nor is another table's
		{q("sort", "total"), recurringCols, store.Sort{Key: "total"}},             // the old "by occurrences" link
		{q("sort", "tag", "dir", "desc"), recurringCols, store.Sort{Key: "tag"}},  // Z to A
		{q("sort", "level", "dir", "asc"), recurringCols, store.Sort{Key: "level", Asc: true}},
	} {
		if got := readSort(c.q, c.cols, c.want); got != c.want {
			t.Errorf("readSort(%s) = %+v, want %+v", c.q.Encode(), got, c.want)
		}
	}

	// the default leaves the address plain; anything else names both
	v := url.Values{"sort": {"stale"}, "dir": {"asc"}}
	setSort(v, listDefaultSort, listDefaultSort)
	if len(v) != 0 {
		t.Errorf("the default sort writes %s", v.Encode())
	}
	setSort(v, store.Sort{Key: "span", Asc: true}, listDefaultSort)
	if v.Encode() != "dir=asc&sort=span" {
		t.Errorf("span ascending writes %s", v.Encode())
	}

	// a click reverses the sorted column and starts any other its own way
	span, device, crash := listCols[4], listCols[1], listCols[5]
	cur := store.Sort{Key: "span"}
	for _, c := range []struct {
		col  sortCol
		want store.Sort
	}{
		{span, store.Sort{Key: "span", Asc: true}},
		{device, store.Sort{Key: "device", Asc: true}},
		{crash, store.Sort{Key: "crash"}},
	} {
		if got := clickSort(cur, c.col); got != c.want {
			t.Errorf("clicking %s under span desc gives %+v, want %+v", c.col.Key, got, c.want)
		}
	}
	if got := clickSort(store.Sort{Key: "span", Asc: true}, span); got != (store.Sort{Key: "span"}) {
		t.Errorf("a third click gives %+v, want span descending again", got)
	}

	// the header's aria-sort and title follow the sort
	h := sortHeader{sortCol: span, Sorted: true}
	if h.AriaSort() != "descending" || h.Title() != "Sorted longest first. Click for shortest first." {
		t.Errorf("span descending: %q, %q", h.AriaSort(), h.Title())
	}
	h.Asc = true
	if h.AriaSort() != "ascending" || h.Title() != "Sorted shortest first. Click for longest first." {
		t.Errorf("span ascending: %q, %q", h.AriaSort(), h.Title())
	}
	if h := (sortHeader{sortCol: device}); h.AriaSort() != "" || h.Title() != "Sort A to Z" {
		t.Errorf("device unsorted: %q, %q", h.AriaSort(), h.Title())
	}
	if h := (sortHeader{sortCol: crash}); h.Title() != "Sort most first" {
		t.Errorf("crash unsorted: %q", h.Title())
	}

	// every header names a key the store orders by
	for _, c := range listCols {
		if !slices.Contains(store.SubmissionSorts, c.Key) {
			t.Errorf("the list's %s header sorts by %q, which the store does not know", c.Label, c.Key)
		}
	}
	for _, c := range recurringCols {
		if !slices.Contains(store.SignatureSorts, c.Key) {
			t.Errorf("the recurring problems' %s header sorts by %q, which the store does not know", c.Label, c.Key)
		}
	}
	if len(subsCols) != len(listCols)-1 || slices.ContainsFunc(subsCols, func(c sortCol) bool { return c.Key == "review" }) {
		t.Error("the signature page's report list should have the list's columns but Review")
	}
}

// ariaSorts is every th's aria-sort in a body, as "label=direction".
var ariaSortRe = regexp.MustCompile(`<th[^>]* aria-sort="(\w+)"><button[^>]*>([^<]+)<`)

func ariaSorts(body string) string {
	var out []string
	for _, m := range ariaSortRe.FindAllStringSubmatch(body, -1) {
		out = append(out, m[2]+"="+m[1])
	}
	return strings.Join(out, " ")
}

// sortButton is the hx-get of the header button with id.
func sortButton(t *testing.T, body, id string) string {
	t.Helper()
	m := regexp.MustCompile(`id="` + id + `"[^>]* hx-get="([^"]*)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no header button %s in:\n%.600s", id, body)
	}
	return html.UnescapeString(m[1])
}

func TestSubmissionsListSorts(t *testing.T) {
	s, c := newPipelineServer(t)
	ids := seedList(t, s)
	A, B, C, D := ids[0], ids[1], ids[2], ids[3]

	// A and D span the same 576 s from the same start, B an hour, C nothing
	for _, tc := range []struct {
		query, want, aria string
	}{
		{"", A + B + C + D, "Uploaded=descending"},
		{"sort=uploaded&dir=asc", D + C + B + A, "Uploaded=ascending"},
		{"sort=span", B + A + D + C, "Span=descending"},
		{"sort=span&dir=asc", A + D + B + C, "Span=ascending"},
		{"sort=severity", B + A + D + C, "Severity=descending"},
		{"sort=severity&dir=asc", D + A + B + C, "Severity=ascending"},
		{"sort=device", B + A + D + C, "Device=ascending"}, // Apple, Google, Samsung, then the failed one with none
		{"sort=app&dir=desc", A + B + D + C, "App=descending"},
		{"sort=nonsense&dir=asc", A + B + C + D, "Uploaded=descending"},
	} {
		body := getList(t, s, c, tc.query)
		if got := strings.Join(rowIDs(body), ""); got != tc.want {
			t.Errorf("?%s lists %s, want %s", tc.query, got, tc.want)
		}
		if got := ariaSorts(body); got != tc.aria {
			t.Errorf("?%s: aria-sort on %q, want only %q", tc.query, got, tc.aria)
		}
	}

	// sorted by span: Span's next click reverses it, another header starts
	// its own way, Uploaded's goes back to the plain address; every one
	// fetches the first page under the same filters
	body := getList(t, s, c, "sort=span&platform=android&page=2&limit=1")
	for id, want := range map[string]string{
		"sort-list-span":     "/submissions?dir=asc&limit=1&platform=android&sort=span",
		"sort-list-device":   "/submissions?dir=asc&limit=1&platform=android&sort=device",
		"sort-list-crash":    "/submissions?dir=desc&limit=1&platform=android&sort=crash",
		"sort-list-uploaded": "/submissions?limit=1&platform=android",
	} {
		if got := sortButton(t, body, id); got != want {
			t.Errorf("%s fetches %s, want %s", id, got, want)
		}
	}
	if !strings.Contains(body, `hx-target="#submissions-list" hx-swap="outerHTML" hx-push-url="true">Span<svg`) {
		t.Error("a header does not swap the list and push its address")
	}
	// the page, the refresh, the pager and the chips keep the sort
	if got := strings.Join(rowIDs(body), ""); got != D {
		t.Errorf("page 2 of the android reports by span is %s, want %s", got, D)
	}
	un := html.UnescapeString(body)
	for _, want := range []string{
		`hx-get="/submissions?dir=desc&limit=1&page=2&platform=android&sort=span" hx-trigger="submission-updated`, // the refresh
		`href="/submissions?dir=desc&limit=1&page=3&platform=android&sort=span"`,                                  // Older
		`href="/?dir=desc&limit=1&sort=span" title="Remove this filter">Platform:`,                                // the chip
		`href="/?dir=desc&sort=span">Clear all</a>`,
		// the filter form sends the sort with every change
		`<input type="hidden" name="sort" value="span" form="filters"><input type="hidden" name="dir" value="desc" form="filters">`,
	} {
		if !strings.Contains(un, want) {
			t.Errorf("the sorted list lacks %s", want)
		}
	}
	// the default sort carries nothing
	plain := html.UnescapeString(getList(t, s, c, "platform=android"))
	if strings.Contains(plain, `name="sort"`) || !strings.Contains(plain, `hx-get="/submissions?platform=android" hx-trigger=`) {
		t.Error("the default sort put sort= in the list")
	}
	if !strings.Contains(plain, `href="/">Clear all</a>`) {
		t.Error("Clear all under the default sort is not the plain list")
	}
	// the full page: the filter form the hidden inputs name is there
	page := readBody(do(t, s, "GET", "/?sort=severity&dir=asc", opts{cookie: c}))
	if !strings.Contains(page, `<form id="filters"`) || !strings.Contains(page, `name="sort" value="severity" form="filters"`) {
		t.Error("the page does not tie the sort to the filter form")
	}
	if got := strings.Join(rowIDs(page), ""); got != D+A+B+C {
		t.Errorf("a reload of severity ascending lists %s", got)
	}
}

func TestAnalysisSortsByItsHeaders(t *testing.T) {
	s, c := newAnalysisServer(t)
	ids := loadCorpus(t, s, c)
	ctx := context.Background()
	db := s.deps.DB

	frag := func(query string) string {
		t.Helper()
		return readBody(do(t, s, "GET", "/analysis/signatures?"+query, opts{cookie: c, htmx: true}))
	}
	storeOrder := func(sort store.Sort) string {
		t.Helper()
		stats, _, err := db.TopSignatures(ctx, store.AnalysisFilter{}, store.SignatureQuery{Levels: "WE", Section: 0, Sort: sort, Limit: sigPageSize})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, st := range stats {
			out = append(out, fmt.Sprint(st.ID))
		}
		return strings.Join(out, ",")
	}
	for _, tc := range []struct {
		query        string
		sort         store.Sort
		aria         string
		files, total bool // the by files / by occurrences toggle
		hidden       string
	}{
		{"range=all", store.Sort{Key: "files"}, "Files=descending", true, false, ""},
		{"range=all&sort=files&dir=desc", store.Sort{Key: "files"}, "Files=descending", true, false, ""},
		{"range=all&sort=total", store.Sort{Key: "total"}, "Total=descending", false, true, `value="total" form="analysis-filters"><input type="hidden" name="dir" value="desc"`},
		{"range=all&sort=total&dir=asc", store.Sort{Key: "total", Asc: true}, "Total=ascending", false, false, `value="total" form="analysis-filters"><input type="hidden" name="dir" value="asc"`},
		{"range=all&sort=level", store.Sort{Key: "level"}, "Lvl=descending", false, false, `value="level"`},
		{"range=all&sort=tag", store.Sort{Key: "tag", Asc: true}, "Tag=ascending", false, false, `value="tag"`},
		{"range=all&sort=signature&dir=desc", store.Sort{Key: "signature"}, "Signature=descending", false, false, `value="signature"`},
	} {
		body := frag(tc.query)
		if got, want := sigOrder(body), storeOrder(tc.sort); got != want || got == "" {
			t.Errorf("?%s lists %s, the store %s", tc.query, got, want)
		}
		if got := ariaSorts(body); got != tc.aria {
			t.Errorf("?%s: aria-sort on %q, want %q", tc.query, got, tc.aria)
		}
		if got := strings.Contains(body, `aria-pressed="true" hx-get="/analysis/signatures?range=all" hx-target="#signatures-list" hx-swap="outerHTML" hx-push-url="/analysis?range=all">by files`); got != tc.files {
			t.Errorf("?%s: by files pressed = %v, want %v", tc.query, got, tc.files)
		}
		if got := strings.Contains(body, `aria-pressed="true" hx-get="/analysis/signatures?dir=desc&amp;range=all&amp;sort=total"`); got != tc.total {
			t.Errorf("?%s: by occurrences pressed = %v, want %v", tc.query, got, tc.total)
		}
		if got := strings.Contains(body, `<input type="hidden" name="sort"`); got != (tc.hidden != "") || !strings.Contains(body, tc.hidden) {
			t.Errorf("?%s: the filter bar's sort inputs are wrong (want %q)", tc.query, tc.hidden)
		}
	}
	if storeOrder(store.Sort{Key: "tag", Asc: true}) == storeOrder(store.Sort{Key: "files"}) {
		t.Fatal("the corpus does not tell the tag order from the files order")
	}

	// sorted by tag: its next click is Z to A, Files' is the plain page
	body := frag("range=all&sort=tag")
	if got := sortButton(t, body, "sort-sig-tag"); got != "/analysis/signatures?dir=desc&range=all&sort=tag" {
		t.Errorf("Tag fetches %s", got)
	}
	if got := sortButton(t, body, "sort-sig-files"); got != "/analysis/signatures?range=all" {
		t.Errorf("Files fetches %s", got)
	}
	if !strings.Contains(html.UnescapeString(body), `hx-push-url="/analysis?dir=desc&range=all&sort=tag">Tag<svg`) {
		t.Error("the Tag header does not push the page's address")
	}
	// a page past the first keeps the sort both ways
	v := &filterView{Range: "all", Levels: defaultLevels, Sort: store.Sort{Key: "tag", Asc: true}}
	if got := v.sortLink("/analysis/signatures", v.Sort, 3); got != "/analysis/signatures?dir=asc&page=3&range=all&sort=tag" {
		t.Errorf("page 3 is %s", got)
	}

	// the page: the chips, the version rows and Clear all keep the sort,
	// a signature's own link does not take it along
	page := html.UnescapeString(readBody(do(t, s, "GET", "/analysis?range=all&platform=android&sort=tag&dir=asc", opts{cookie: c})))
	for _, want := range []string{
		`href="/analysis?dir=asc&range=all&sort=tag" title="Remove this filter">Platform:`,
		`href="/analysis?dir=asc&sort=tag">Clear all</a>`,
		`version=5.24.7.40`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the sorted analysis page lacks %s", want)
		}
	}
	for _, h := range hrefs(page, "/analysis?") {
		if strings.Contains(h, "version=") && !strings.Contains(h, "sort=tag") {
			t.Errorf("the version link %s drops the sort", h)
		}
	}
	for _, h := range hrefs(page, "/signatures/") {
		if strings.Contains(h, "sort=") {
			t.Errorf("the signature link %s carries the list's sort", h)
		}
	}
	// the tables whose rows are all on the page sort in the browser
	for _, want := range []string{
		`<script type="module" src="/static/js/sort.js"></script>`,
		`data-sort-table="exceptions"`, `data-sort-table="tags"`, `data-sort-table="versions"`,
		`<th class="num" aria-sort="descending"><button class="th-sort" type="button" data-sort="num">Files`,
		`<button class="th-sort" type="button" data-sort="lvl">Lvl`,
		`<button class="th-sort" type="button" data-sort="ver">Version`,
		`<button class="th-sort" type="button" data-sort="text" data-first="asc">Tag`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the analysis page lacks %s", want)
		}
	}

	// the signature page's report list sorts on the server, its two small
	// tables in the browser
	var sig int64
	queryRow(t, s, []any{&sig}, `SELECT signature_id FROM signature_occurrences GROUP BY signature_id ORDER BY COUNT(*) DESC, signature_id LIMIT 1`)
	subsOrder := func(body string) string {
		var out []string
		for _, m := range regexp.MustCompile(`<td><a href="/submissions/([0-9A-Z]{26})">`).FindAllStringSubmatch(body, -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, ",")
	}
	for _, sort := range []store.Sort{{Key: "uploaded"}, {Key: "uploaded", Asc: true}, {Key: "span", Asc: true}, {Key: "severity"}, {Key: "err"}} {
		q := url.Values{"range": {"all"}}
		setSort(q, sort, listDefaultSort)
		body := readBody(do(t, s, "GET", fmt.Sprintf("/signatures/%d?%s", sig, q.Encode()), opts{cookie: c}))
		subs, err := db.SignatureSubmissions(ctx, sig, store.AnalysisFilter{}, sort, 50)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, r := range subs {
			want = append(want, r.ID)
		}
		if got := subsOrder(body); got != strings.Join(want, ",") || len(want) < 2 {
			t.Errorf("%+v: the signature page lists %s, the store %v", sort, got, want)
		}
		if sort == (store.Sort{Key: "span", Asc: true}) {
			for _, want := range []string{
				`<div class="block" id="sig-subs">`,
				`<th aria-sort="ascending"><button class="th-sort" type="button" id="sort-subs-span"`,
				`hx-target="#sig-subs" hx-select="#sig-subs" hx-swap="outerHTML" hx-push-url="true">Span<svg`,
				`data-sort-table="sig-versions"`, `data-sort-table="sig-devices"`,
				`<script type="module" src="/static/js/sort.js"></script>`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("the sorted signature page lacks %s", want)
				}
			}
			if strings.Contains(body, `id="sort-subs-review"`) {
				t.Error("the signature page's report list has a Review header")
			}
		}
	}
	_ = ids
}

// TestTablesOnThePageSortInTheBrowser: the Rules table and the report's
// Jobs and Metrics tabs carry the headers sort.js drives, with what the
// cells compare by.
func TestTablesOnThePageSortInTheBrowser(t *testing.T) {
	s, c := newAnalysisServer(t)
	rules := readBody(do(t, s, "GET", "/rules", opts{cookie: c}))
	for _, want := range []string{
		`<script type="module" src="/static/js/sort.js"></script>`,
		`<table class="table" id="rules-list" data-fragment="rules-list" data-sort-table="rules">`,
		`<th><button class="th-sort" type="button" data-sort="num">On`,
		`<button class="th-sort" type="button" data-sort="sev">Severity`,
		`<button class="th-sort" type="button" data-sort="text" data-first="asc">Name`,
		`<td data-sort-value="1"><button class="switch"`, // a switch ranks by whether it is on
		`<th class="row-actions"></th>`,                  // the actions column does not sort
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("the rules page lacks %s", want)
		}
	}

	id := uploadFile(t, s, c, "../../testdata/android/synthetic/prefix-rows.txt")
	sub := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	for _, want := range []string{
		`<script type="module" src="/static/js/sort.js"></script>`,
		`data-sort-table="jobs"`, `data-sort-table="metrics"`,
		`<button class="th-sort" type="button" data-sort="bool">Running`,
		`<th class="num"><button class="th-sort" type="button" data-sort="num">p99`,
		`<tr class="split">`, // a metric's steps move with it
	} {
		if !strings.Contains(sub, want) {
			t.Errorf("the report page lacks %s", want)
		}
	}

	js := readBody(do(t, s, "GET", "/static/js/sort.js", opts{}))
	if !strings.Contains(js, `table[data-sort-table]`) || !strings.Contains(js, `aria-sort`) {
		t.Error("/static/js/sort.js is not the table sorter")
	}
}
