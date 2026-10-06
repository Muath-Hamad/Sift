package web

import (
	"net/url"
	"strconv"

	"github.com/Muath-Hamad/sift/internal/store"
)

// Sorting a table by its column headers (task 12.4). Each header is a
// button. Its first click sorts the column most to least — newest,
// highest, longest, worst first; a text column A to Z — the next click on
// the same column reverses it, and a click on another column starts that
// one its own first way. The paged lists sort on the server and the
// address carries the sort as sort=<key>&dir=asc|desc, left out while it
// is the list's default. The tables whose rows are all on the page sort
// in the browser (static/js/sort.js).

// sortCol is one column of a server-sorted table.
type sortCol struct {
	Key      string // what sort= says; a key the store knows
	Label    string // the header's text
	Class    string // the th's class: num for a count
	FirstAsc bool   // a text column: the first click sorts A to Z
	Down, Up string // what each way puts first, for the header's title
}

// listCols are the submissions list's columns (store.SubmissionSorts).
var listCols = []sortCol{
	{Key: "uploaded", Label: "Uploaded", Down: "newest first", Up: "oldest first"},
	{Key: "device", Label: "Device", FirstAsc: true, Down: "Z to A", Up: "A to Z"},
	{Key: "os", Label: "OS", Down: "newest first", Up: "oldest first"},
	{Key: "app", Label: "App", Down: "newest first", Up: "oldest first"},
	{Key: "span", Label: "Span", Down: "longest first", Up: "shortest first"},
	{Key: "crash", Label: "Crash", Class: "num", Down: "most first", Up: "fewest first"},
	{Key: "err", Label: "Err", Class: "num", Down: "most first", Up: "fewest first"},
	{Key: "exc", Label: "Exc", Class: "num", Down: "most first", Up: "fewest first"},
	{Key: "status", Label: "Status", Down: "failed first", Up: "ready first"},
	{Key: "severity", Label: "Severity", Down: "worst first", Up: "clean first"},
	{Key: "review", Label: "Review", Down: "in review first", Up: "not reviewed first"},
}

// subsCols are the signature page's report list: the list's columns but
// Review, which that table does not show.
var subsCols = listCols[:len(listCols)-1]

// recurringCols are the recurring problems' columns (store.SignatureSorts).
var recurringCols = []sortCol{
	{Key: "files", Label: "Files", Class: "num", Down: "most reports first", Up: "fewest reports first"},
	{Key: "total", Label: "Total", Class: "num", Down: "most lines first", Up: "fewest lines first"},
	{Key: "level", Label: "Lvl", Class: "lvl-cell", Down: "worst level first", Up: "mildest level first"},
	{Key: "tag", Label: "Tag", FirstAsc: true, Down: "Z to A", Up: "A to Z"},
	{Key: "signature", Label: "Signature", FirstAsc: true, Down: "Z to A", Up: "A to Z"},
}

// The default sorts: the newest upload first, and the signatures in the
// most reports first — what the tables showed before they could sort.
var (
	listDefaultSort      = store.Sort{Key: "uploaded"}
	recurringDefaultSort = store.Sort{Key: "files"}
)

// readSort reads a table's sort from the address. A sort= naming none of
// the table's columns is the table's default, so a stale or hand-edited
// link still shows the page; a dir= other than asc or desc is the
// column's first way.
func readSort(q url.Values, cols []sortCol, def store.Sort) store.Sort {
	key := q.Get("sort")
	for _, c := range cols {
		if c.Key != key {
			continue
		}
		s := store.Sort{Key: c.Key, Asc: c.FirstAsc}
		switch q.Get("dir") {
		case "asc":
			s.Asc = true
		case "desc":
			s.Asc = false
		}
		return s
	}
	return def
}

// setSort writes s into v, or leaves sort= and dir= out when s is the
// default, so the default address stays plain.
func setSort(v url.Values, s, def store.Sort) {
	v.Del("sort")
	v.Del("dir")
	if s == def || s.Key == "" {
		return
	}
	v.Set("sort", s.Key)
	v.Set("dir", dirWord(s.Asc))
}

func dirWord(asc bool) string {
	if asc {
		return "asc"
	}
	return "desc"
}

// clickSort is the sort a click on c's header gives while cur is the
// sort: the other way round on the sorted column, c's first way on any
// other.
func clickSort(cur store.Sort, c sortCol) store.Sort {
	if cur.Key == c.Key {
		return store.Sort{Key: c.Key, Asc: !cur.Asc}
	}
	return store.Sort{Key: c.Key, Asc: c.FirstAsc}
}

// sortHeader is one header cell of a server-sorted table, as the
// "sort-th" template draws it: a button that fetches the table sorted by
// a click and leaves that address in the bar.
type sortHeader struct {
	sortCol
	ID     string // the same in every answer, so htmx gives the focus back to it
	Sorted bool   // the table is sorted by this column
	Asc    bool   // and that way, when it is
	Get    string // what a click fetches
	Push   string // the address it leaves in the bar; "true" is the fetched one
	Target string // the block the answer replaces
	Select string // the part of the answer that replaces it, when the answer is a whole page
}

// AriaSort is the th's aria-sort; only the sorted column carries one.
func (h sortHeader) AriaSort() string {
	switch {
	case !h.Sorted:
		return ""
	case h.Asc:
		return "ascending"
	}
	return "descending"
}

// Title says how the column is sorted and what a click does.
func (h sortHeader) Title() string {
	if !h.Sorted {
		if h.FirstAsc {
			return "Sort " + h.Up
		}
		return "Sort " + h.Down
	}
	now, next := h.Down, h.Up
	if h.Asc {
		now, next = h.Up, h.Down
	}
	return "Sorted " + now + ". Click for " + next + "."
}

// sortHeaders builds a table's header cells under the sort cur; urls
// gives what to fetch for the table sorted by s and the address to push,
// and prefix makes the buttons' ids.
func sortHeaders(cols []sortCol, cur store.Sort, prefix, target, sel string, urls func(s store.Sort) (get, push string)) []sortHeader {
	out := make([]sortHeader, 0, len(cols))
	for _, c := range cols {
		h := sortHeader{sortCol: c, ID: prefix + c.Key, Sorted: c.Key == cur.Key, Asc: cur.Asc, Target: target, Select: sel}
		h.Get, h.Push = urls(clickSort(cur, c))
		out = append(out, h)
	}
	return out
}

// pathQuery is path with q, or path alone when q is empty.
func pathQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// ---------------------------------------------------- the submissions list

// Sorted is whether the list is sorted some other way than its default;
// the fragment then carries the sort for the filter form (form="filters"),
// so a filter change keeps it.
func (lq listQuery) Sorted() bool { return lq.Sort != listDefaultSort && lq.Sort.Key != "" }

// SortDir is the sort's dir= word.
func (lq listQuery) SortDir() string { return dirWord(lq.Sort.Asc) }

// ClearURL is the list without its filters, in the order it has now.
func (lq listQuery) ClearURL() string {
	q := url.Values{}
	setSort(q, lq.Sort, listDefaultSort)
	return pathQuery("/", q)
}

// listHeads are the list's header cells: each fetches the first page of
// the list sorted by its column, under the same filters.
func listHeads(lq listQuery) []sortHeader {
	return sortHeaders(listCols, lq.Sort, "sort-list-", "#submissions-list", "", func(s store.Sort) (string, string) {
		next := lq
		next.Sort = s
		return "/submissions?" + next.Values(1).Encode(), "true"
	})
}

// ------------------------------------------------------- the analysis page

// sortLink is path under the filter with the recurring problems sorted by
// s, at page (the first leaves it out).
func (f *filterView) sortLink(path string, s store.Sort, page int) string {
	q := f.values()
	setSort(q, s, recurringDefaultSort)
	if page > 1 {
		q.Set("page", strconv.Itoa(page))
	}
	return pathQuery(path, q)
}

// SortKey and SortDir are the recurring problems' sort for the filter
// bar's form (form="analysis-filters"), so a filter change keeps it; both
// are empty under the default, which the bar leaves out of the address.
func (f *filterView) SortKey() string {
	if f.Sort == recurringDefaultSort {
		return ""
	}
	return f.Sort.Key
}

func (f *filterView) SortDir() string {
	if f.Sort == recurringDefaultSort {
		return ""
	}
	return dirWord(f.Sort.Asc)
}

// ClearURL is the analysis page without its filters, the recurring
// problems in the order they have now.
func (f *filterView) ClearURL() string {
	q := url.Values{}
	setSort(q, f.Sort, recurringDefaultSort)
	return pathQuery("/analysis", q)
}

// recurringHeads are the recurring problems' header cells: each fetches
// the block's first page sorted by its column.
func (f *filterView) recurringHeads() []sortHeader {
	return sortHeaders(recurringCols, f.Sort, "sort-sig-", "#signatures-list", "", func(s store.Sort) (string, string) {
		return f.sortLink("/analysis/signatures", s, 1), f.sortLink("/analysis", s, 1)
	})
}

// subsHeads are the signature page's report list header cells: each
// fetches the page sorted by its column and keeps its list.
func subsHeads(v *filterView, id string, cur store.Sort) []sortHeader {
	return sortHeaders(subsCols, cur, "sort-subs-", "#sig-subs", "#sig-subs", func(s store.Sort) (string, string) {
		q := v.values()
		setSort(q, s, listDefaultSort)
		return pathQuery("/signatures/"+id, q), "true"
	})
}
