package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The submissions page (task 3.1, §10, design spec §7.2): the upload
// section, the timeline toolbar, the filter bar and the paginated list.
// GET / and GET /submissions render the whole page; an htmx GET of
// /submissions answers the list fragment alone. Every filter lives in
// the query string, so the URL round-trips and the back button works.

const (
	listDefaultSize = 50
	listMaxSize     = 200
)

// listQuery is the filter bar's state as parsed from the request.
type listQuery struct {
	store.ListFilter
	Range string // 7d | 30d | 90d | all
}

// listParams parses the query string. Unknown values fall back to the
// defaults rather than erroring: a stale link still renders a page.
func listParams(r *http.Request) listQuery {
	q := r.URL.Query()
	lq := listQuery{Range: q.Get("range")}
	f := &lq.ListFilter
	f.Mode = "upload"
	if q.Get("mode") == "content" {
		f.Mode = "content"
	}
	f.Platform = oneOf(q.Get("platform"), "android", "ios")
	f.Version = q.Get("version")
	f.OS = q.Get("os")
	f.Device = q.Get("device")
	f.Severity = oneOf(q.Get("severity"), "clean", "low", "medium", "high", "critical")
	f.Reason = strings.TrimSpace(q.Get("reason"))
	f.Review = oneOf(q.Get("review"), "new", "reviewing", "reviewed")
	f.Kind = oneOf(q.Get("kind"), store.KindMessages, store.KindAll) // "" is the reports with a log (13.4)
	f.NewOnly = q.Get("unseen") == "1"                               // the reader is the session's, never the address's (11.13)
	f.Query = strings.TrimSpace(q.Get("q"))
	f.Sort = readSort(q, listCols, listDefaultSort) // a column header's (12.4)
	f.Page = intParam(q.Get("page"), 1)
	if f.Page < 1 {
		f.Page = 1
	}
	f.PageSize = intParam(q.Get("limit"), listDefaultSize)
	if f.PageSize < 1 {
		f.PageSize = listDefaultSize
	}
	if f.PageSize > listMaxSize {
		f.PageSize = listMaxSize
	}
	f.From, f.To = timeParam(q.Get("from")), timeParam(q.Get("to"))
	if f.From == 0 && f.To == 0 {
		switch lq.Range {
		case "7d", "30d", "90d":
			days, _ := strconv.Atoi(strings.TrimSuffix(lq.Range, "d"))
			f.From = time.Now().AddDate(0, 0, -days).UnixMilli()
		case "all":
		default:
			lq.Range = "all"
		}
	} else if lq.Range == "" {
		lq.Range = "custom"
	}
	return lq
}

// timeParam accepts epoch milliseconds or a YYYY-MM-DD day (its start).
func timeParam(s string) int64 {
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.UnixMilli()
	}
	return 0
}

func oneOf(v string, allowed ...string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return ""
}

// Values renders the filter and the sort back into a query string, for
// the pager, the chips and the fragment's polling URL.
func (lq listQuery) Values(page int) url.Values {
	v := url.Values{}
	set := func(k, s string) {
		if s != "" {
			v.Set(k, s)
		}
	}
	if lq.Mode == "content" {
		v.Set("mode", "content")
	}
	if lq.Range != "all" && lq.Range != "custom" {
		set("range", lq.Range)
	}
	if lq.Range == "custom" {
		if lq.From != 0 {
			v.Set("from", strconv.FormatInt(lq.From, 10))
		}
		if lq.To != 0 {
			v.Set("to", strconv.FormatInt(lq.To, 10))
		}
	}
	set("platform", lq.Platform)
	set("version", lq.Version)
	set("os", lq.OS)
	set("device", lq.Device)
	set("severity", lq.Severity)
	set("reason", lq.Reason)
	set("review", lq.Review)
	set("kind", lq.Kind)
	if lq.NewOnly {
		v.Set("unseen", "1")
	}
	set("q", lq.Query)
	setSort(v, lq.Sort, listDefaultSort)
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	if lq.PageSize != listDefaultSize {
		v.Set("limit", strconv.Itoa(lq.PageSize))
	}
	return v
}

// filterChip is one filter that narrows a list, shown above it as a chip
// with the link that drops it (task 11.1).
type filterChip struct {
	Label, Value, Href string
	// From and To are a date window's ends in epoch ms, To exclusive,
	// so the page can name the window in the viewer's zone; Value is the
	// same window in UTC for a page without scripts.
	From, To int64
}

// Chips lists the filters that narrow the submissions list, in the order
// the bar shows them, each with the page URL that keeps every other one.
func (lq listQuery) Chips() []filterChip {
	base := lq.Values(1)
	without := func(keys ...string) string {
		v := url.Values{}
		for k, vs := range base {
			v[k] = vs
		}
		for _, k := range keys {
			v.Del(k)
		}
		if q := v.Encode(); q != "" {
			return "/?" + q
		}
		return "/"
	}
	var out []filterChip
	add := func(label, value string, keys ...string) {
		out = append(out, filterChip{Label: label, Value: value, Href: without(keys...)})
	}
	when := "Uploaded"
	if lq.Mode == "content" {
		when = "Log date"
	}
	switch lq.Range {
	case "7d", "30d", "90d":
		add(when, "last "+strings.TrimSuffix(lq.Range, "d")+" days", "range")
	case "custom":
		add(when, chipDates(lq.From, lq.To), "from", "to", "range")
		out[len(out)-1].From, out[len(out)-1].To = lq.From, lq.To
	}
	if lq.Query != "" {
		add("Search", lq.Query, "q")
	}
	switch lq.Platform {
	case "android":
		add("Platform", "Android", "platform")
	case "ios":
		add("Platform", "iOS", "platform")
	}
	if lq.Version != "" {
		add("Version", lq.Version, "version")
	}
	if lq.OS != "" {
		add("OS", lq.OS, "os")
	}
	if lq.Device != "" {
		add("Device", lq.Device, "device")
	}
	if lq.Severity != "" {
		add("Severity", lq.Severity, "severity")
	}
	if lq.Reason != "" {
		add("Reason", lq.Reason, "reason")
	}
	if lq.Review != "" {
		add("Review", map[string]string{"new": "not reviewed", "reviewing": "in review", "reviewed": "reviewed"}[lq.Review], "review")
	}
	if lq.NewOnly {
		add("Showing", "new to you", "unseen")
	}
	if lq.Kind != "" {
		add("Kind", kindLabel(lq.Kind), "kind")
	}
	return out
}

// chipDates names a custom window in UTC days, "Sep 12 – Sep 18"; to is
// the window's exclusive end, as the timeline sets it. time.js's
// formatWindow says the same in the viewer's zone.
func chipDates(from, to int64) string {
	day := func(ms int64) string { return time.UnixMilli(ms).UTC().Format("Jan 2") }
	switch {
	case from != 0 && to != 0:
		if a, b := day(from), day(to-1); a != b {
			return a + " – " + b
		}
		return day(from)
	case from != 0:
		return "from " + day(from)
	case to != 0:
		return "until " + day(to-1)
	}
	return "custom"
}

// Active is whether any narrowing filter is set (the empty state differs).
func (lq listQuery) Active() bool {
	return lq.Platform != "" || lq.Version != "" || lq.OS != "" || lq.Device != "" || lq.Severity != "" || lq.Reason != "" || lq.Query != "" || lq.Range != "all" || lq.NewOnly || lq.Kind != ""
}

// kindLabel names a list kind as its select and chip say it (13.4).
func kindLabel(kind string) string {
	switch kind {
	case store.KindMessages:
		return "messages only"
	case store.KindAll:
		return "reports and messages"
	}
	return "reports with logs"
}

// ListData is what the list fragment renders.
type ListData struct {
	Manage     bool // the request is the admin's: Delete and Retry buttons, the upload prompt (named apart from pageData.Admin, which the page embeds too)
	Filter     listQuery
	List       *store.ListResult
	Any        bool   // the database has submissions at all
	RefreshURL string // this page under the current filters
	Poll       bool   // rows are queued or parsing: poll
	NextURL    string // set while another page exists
	NewCount   int    // how many reports are new to the reader (11.13); 0 without a name
	// Messages is how many message-only reports the default kind leaves
	// out, set when that leaves the list empty, so the empty state can
	// point to them (13.4).
	Messages    int
	MessagesURL string // the same filters, messages only

	Heads []sortHeader // the column headers, each a sort (12.4)
}

type submissionsPage struct {
	pageData
	ListData
	Options    *store.FilterOptions
	Results    []ingest.Receipt
	UploadOpen bool
	// the import from MinIO (11.14), when it is configured
	ImportOn      bool
	ImportOpen    bool       // ?import=1, or a run to follow
	ImportCommand string     // SIFT_MINIO_COMMAND, credentials masked
	ImportFrom    string     // the date fields' first value: six days ago, UTC
	ImportTo      string     // and today
	Import        importView // the last run
}

// submissionsPage renders the home page; results, when set, come from a
// plain-form upload that landed here.
func (s *Server) submissionsPage(w http.ResponseWriter, r *http.Request, results []ingest.Receipt) {
	ld, err := s.ListData(r)
	if err != nil {
		s.fail(w, "Could not list submissions.", err)
		return
	}
	opts, err := s.deps.DB.SubmissionFilterOptions(r.Context())
	if err != nil {
		s.fail(w, "Could not list submissions.", err)
		return
	}
	page := submissionsPage{
		pageData:   pageData{Here: here(r), Admin: auth.IsAdmin(r.Context()), Viewer: auth.IsViewer(r.Context()), Name: auth.NameOf(r.Context()), Title: "Submissions", Nav: "submissions", Version: s.deps.Version, CSRF: auth.CSRFToken(auth.TokenFromContext(r.Context()))},
		ListData:   ld,
		Options:    opts,
		Results:    results,
		UploadOpen: len(results) > 0 || !ld.Any || r.URL.Query().Get("upload") == "1",
	}
	if page.Admin && s.importOn() {
		now := time.Now().UTC()
		run := s.deps.Importer.Last()
		page.ImportOn, page.ImportCommand = true, s.importCommand()
		page.ImportOpen = r.URL.Query().Get("import") == "1" || (run != nil && run.Running())
		page.ImportFrom, page.ImportTo = now.AddDate(0, 0, -6).Format("2006-01-02"), now.Format("2006-01-02")
		page.Import = s.importViewOf(run, "")
	}
	s.renderPage(w, "submissions", page)
}

// submissionsList is GET /submissions: the fragment for htmx, the page
// for a browser.
func (s *Server) submissionsList(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") != "true" {
		s.submissionsPage(w, r, nil)
		return
	}
	ld, err := s.ListData(r)
	if err != nil {
		s.fail(w, "Could not list submissions.", err)
		return
	}
	s.renderFragment(w, "submissions-list", ld)
}

func (s *Server) ListData(r *http.Request) (ListData, error) {
	lq := listParams(r)
	// what is new to the reader (11.13) needs a name; without one there is
	// nothing to mark and the filter is off
	lq.Reader = auth.NameOf(r.Context())
	lq.NewOnly = lq.NewOnly && lq.Reader != ""
	res, err := s.deps.DB.ListSubmissions(r.Context(), lq.ListFilter)
	if err != nil {
		return ListData{}, err
	}
	any, n, messages := res.Total > 0, 0, 0
	if !any {
		// an empty list is not an empty database: a filter, or the default
		// kind leaving out the message-only reports (13.4), may empty it
		if err := s.deps.DB.Reader().QueryRowContext(r.Context(), `SELECT COUNT(*) FROM submissions`).Scan(&n); err != nil {
			return ListData{}, err
		}
		any = n > 0
		if any && lq.Kind == "" {
			// the message-only reports these same filters would show
			mf := lq.ListFilter
			mf.Kind, mf.Page, mf.PageSize = store.KindMessages, 1, 1
			mr, err := s.deps.DB.ListSubmissions(r.Context(), mf)
			if err != nil {
				return ListData{}, err
			}
			messages = mr.Total
		}
	}
	ld := ListData{Manage: auth.IsAdmin(r.Context()), Filter: lq, List: res, Any: any, Messages: messages}
	if messages > 0 {
		mq := lq
		mq.Kind = store.KindMessages
		ld.MessagesURL = pathQuery("/", mq.Values(1))
	}
	if lq.Reader != "" {
		if ld.NewCount, err = s.deps.DB.CountNew(r.Context(), lq.Reader); err != nil {
			return ListData{}, err
		}
	}
	ld.RefreshURL = "/submissions?" + lq.Values(res.Page).Encode()
	ld.Heads = listHeads(lq)
	ld.Poll = res.Pending()
	if res.HasMore() {
		ld.NextURL = "/submissions?" + lq.Values(res.Page+1).Encode()
	}
	return ld, nil
}
