package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The analysis page's summary tiles and the reports behind them (task
// 12.5). Each tile says in an info pill what it counts and links to what
// it counts under the page's filter: the Submissions list for the
// submissions, and GET /analysis/events for the crashes, errors and
// exceptions — every report with one, and under it each event with a link
// that opens the report at its line. The list's totals are the tile's
// numbers: both count every event of the kind, dismissed or muted too.

// drillPageSize is how many reports one page of the drill-down lists; a
// variable so a test can page a small corpus.
var drillPageSize = 20

// drillPerReport is how many of one report's events the drill-down shows;
// the rest are a link to the report's own Events tab. A variable, as
// drillPageSize is.
var drillPerReport = 25

// drillKind is one kind of tile list: its key in the address, its title
// and sentence, the nouns its count takes, and the one its empty state
// takes.
type drillKind struct {
	Key   string
	Title string
	Lead  string
	One   string
	Many  string
	None  string
}

var drillKinds = []drillKind{
	{"crash", "Crashes and ANRs", "Every report under these filters that crashed or stopped responding (an ANR), and each crash and ANR in it; Go to line opens the report on the line it happened.", "crash or ANR", "crashes and ANRs", "crashes or ANRs"},
	{"error", "Errors", "Every report under these filters with an error the rules found, and each error in it; Go to line opens the report on that line.", "error", "errors", "errors"},
	{"exception", "Exceptions", "Every report under these filters with an exception and its stack trace, and each exception in it; Go to line opens the report on that line.", "exception", "exceptions", "exceptions"},
}

// kindNouns names each kind of event in a report's count.
var kindNouns = map[string][2]string{
	"crash": {"crash", "crashes"}, "anr": {"ANR", "ANRs"}, "error": {"error", "errors"}, "exception": {"exception", "exceptions"},
}

// kindCount is a report's count kind by kind, in the tile's order: "1
// crash · 2 ANRs".
func kindCount(kinds []string, by map[string]int) string {
	var parts []string
	for _, k := range kinds {
		if n := by[k]; n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+pluralize(n, kindNouns[k][0], kindNouns[k][1]))
		}
	}
	return strings.Join(parts, " · ")
}

// drillKindFor is the kind an address asks for. A missing or unknown kind
// is the crashes, the way every other unreadable parameter on the analysis
// pages falls back to its default rather than failing (readFilter).
func drillKindFor(key string) drillKind {
	for _, k := range drillKinds {
		if k.Key == key {
			return k
		}
	}
	return drillKinds[0]
}

// ---------------------------------------------------------- the tiles

// statTile is one tile of the analysis page's summary: its number, its
// label, the link to what it counts and the info pill's sentence.
type statTile struct {
	Key   string // "subs", "with-crashes", …: the pill's id
	Class string // the tile's colour bar
	N     int64
	Label string // "with crashes", as the tile reads
	Name  string // "With crashes", as the pill opens
	Info  string // what the number counts
	Href  string
	Title string // the link's tooltip: where it goes
}

// summaryTiles builds the five tiles for the analysis page under its
// filter. v.Options must be filled: the Submissions link names the device
// as the list does.
func (s *Server) summaryTiles(ctx context.Context, v *filterView, f store.AnalysisFilter, sum store.AnalysisSummary) ([]statTile, error) {
	subs, err := s.listLink(ctx, v, f)
	if err != nil {
		return nil, err
	}
	drill := func(kind string) string { return v.link("/analysis/events", "kind", kind) }
	return []statTile{
		{"subs", "stat-subs", sum.Submissions, "submissions", "Submissions",
			"how many reports match this page's filters and were read without a parse failure. Every other number here is counted over these reports.",
			subs, "List these reports"},
		{"with-crashes", "stat-crash", sum.WithCrashes, "with crashes", "With crashes",
			"how many of these reports have at least one crash or ANR (the app stopped responding). The page's filters apply.",
			drill("crash"), "List the reports with a crash or an ANR"},
		{"crashes", "stat-crash", sum.Crashes, "crashes", "Crashes",
			"every crash and ANR across these reports; one report can have several. The page's filters apply.",
			drill("crash"), "List every crash and ANR, report by report"},
		{"errors", "stat-error", sum.Errors, "errors", "Errors",
			"every error the rules found across these reports, mostly lines logged at the Error level without a stack trace. The page's filters apply.",
			drill("error"), "List every error, report by report"},
		{"exceptions", "stat-exception", sum.Exceptions, "exceptions", "Exceptions",
			"every exception with a stack trace the rules found across these reports; one report can have many. The page's filters apply.",
			drill("exception"), "List every exception, report by report"},
	}, nil
}

// listLink is the Submissions list under the analysis filter. The list
// names an OS with its platform ("Android 13") and a device with its maker
// ("samsung SM-G988B"); its `to` is the last moment counted in, where the
// analysis page's is the first left out. A bare OS version that two
// platforms share cannot be said to the list without a platform, so it is
// left out then; the list shows more reports than the tile, never fewer.
func (s *Server) listLink(ctx context.Context, v *filterView, f store.AnalysisFilter) (string, error) {
	q := url.Values{}
	switch {
	case v.From != "" || v.To != "":
		if f.From != 0 {
			q.Set("from", strconv.FormatInt(f.From, 10))
		}
		if f.To != 0 {
			q.Set("to", strconv.FormatInt(f.To-1, 10))
		}
	case v.Range != "" && v.Range != "all":
		q.Set("range", v.Range)
	}
	if v.Platform != "" {
		q.Set("platform", v.Platform)
	}
	if v.Version != "" {
		q.Set("version", v.Version)
	}
	if v.OS != "" {
		platform := v.Platform
		if platform == "" {
			plats, err := s.deps.DB.OSPlatforms(ctx, v.OS)
			if err != nil {
				return "", err
			}
			if len(plats) == 1 {
				platform = plats[0]
			}
		}
		if platform != "" {
			q.Set("os", platformName(platform)+" "+v.OS)
		}
	}
	if v.Device != "" {
		device := v.Device
		for _, d := range v.Options.Devices {
			if d.Model == v.Device {
				device = d.Label
			}
		}
		q.Set("device", device)
	}
	if len(q) == 0 {
		return "/", nil
	}
	return "/?" + q.Encode(), nil
}

// platformName is a platform as people write it.
func platformName(p string) string {
	if p == "ios" {
		return "iOS"
	}
	return "Android"
}

// ---------------------------------------------------------- the list

type drillPage struct {
	pageData
	F        *filterView
	Kind     drillKind
	Kinds    []drillTab
	Chips    []filterChip
	ClearURL string // Clear all: the kind, every filter dropped
	Count    string // "2 reports · 3 crashes"
	Reports  []drillReport
	Pager    string // "Reports 1–20 of 41", only when there is more than one page
	PrevURL  string
	NextURL  string
	Empty    string
	Action   string // the button under the empty state
	Label    string
}

// drillTab is one of the three kinds, as a link that keeps the filter.
type drillTab struct {
	Title   string
	Href    string
	Current bool
}

// drillReport is one report on the list: what it is, how many of the
// kind it has, its first events and the way to the rest.
type drillReport struct {
	ID       string
	Device   string
	OS       string
	App      string
	Uploaded int64
	Href     string // the report
	Count    string // "2 crashes"
	Events   []drillEvent
	More     string // "3 more errors", when not every one is shown
	MoreURL  string // the report's Events tab, showing everything
}

// drillEvent is one event under its report, with the link that opens the
// report on its line; an event over a whole section has none.
type drillEvent struct {
	store.Event
	What string // "Crash · Java crash"
	Href string // "" for a whole-section event
}

// analysisEvents renders GET /analysis/events: the reports behind one of
// the analysis page's tiles, under its filter, a page at a time.
func (s *Server) analysisEvents(w http.ResponseWriter, r *http.Request) {
	f, v := s.readFilter(r)
	kind := drillKindFor(r.URL.Query().Get("kind"))
	ctx := r.Context()
	db := s.deps.DB

	var err error
	if v.Options, err = db.FilterOptions(ctx); err != nil {
		s.fail(w, "Could not read the list of versions and devices.", err)
		return
	}
	res, err := db.DrillDown(ctx, f, store.DrillQuery{
		Kinds: store.TileKinds(kind.Key), Limit: drillPageSize, Offset: (v.Page - 1) * drillPageSize, PerReport: drillPerReport,
	})
	if err != nil {
		s.fail(w, "Could not list the reports behind this number.", err)
		return
	}

	p := drillPage{
		pageData: pageData{Here: here(r), Admin: auth.IsAdmin(ctx), Viewer: auth.IsViewer(ctx), Name: auth.NameOf(ctx),
			Title:   kind.Title,
			Nav:     "analysis",
			Version: s.deps.Version,
			CSRF:    auth.CSRFToken(auth.TokenFromContext(ctx)),
		},
		F:        v,
		Kind:     kind,
		ClearURL: "/analysis/events?kind=" + kind.Key,
		Count: fmtInt(res.ReportTotal) + " " + pluralize(int(res.ReportTotal), "report", "reports") + " · " +
			fmtInt(res.EventTotal) + " " + pluralize(int(res.EventTotal), kind.One, kind.Many),
	}
	for _, k := range drillKinds {
		p.Kinds = append(p.Kinds, drillTab{Title: k.Title, Href: v.link("/analysis/events", "kind", k.Key), Current: k.Key == kind.Key})
	}
	// Show muted changes nothing here, as it changes no tile: no chip
	for _, c := range v.chipsAt("/analysis/events", "kind", kind.Key) {
		if c.Label != "Muted" {
			p.Chips = append(p.Chips, c)
		}
	}
	for _, rep := range res.Reports {
		p.Reports = append(p.Reports, drillRow(kind, rep))
	}

	first := (v.Page-1)*drillPageSize + 1
	if v.Page > 1 {
		p.PrevURL = v.link("/analysis/events", "kind", kind.Key, "page", pageParam(v.Page-1))
	}
	if int64(first-1+len(res.Reports)) < res.ReportTotal {
		p.NextURL = v.link("/analysis/events", "kind", kind.Key, "page", strconv.Itoa(v.Page+1))
	}
	if p.PrevURL != "" || p.NextURL != "" {
		p.Pager = fmt.Sprintf("Reports %d–%d of %s", first, first-1+len(res.Reports), fmtInt(res.ReportTotal))
	}
	if len(p.Reports) == 0 {
		switch {
		case res.ReportTotal > 0:
			p.Empty = "This page is past the last report."
			p.Action, p.Label = v.link("/analysis/events", "kind", kind.Key), "First page"
		case v.Filtered():
			p.Empty = "No reports with " + kind.None + " match these filters."
			p.Action, p.Label = "/analysis/events?kind="+kind.Key+"&range=all", "Clear filters"
		default:
			p.Empty = "None of the reports has any " + kind.None + "."
			p.Action, p.Label = v.Analysis(), "Back to Analysis"
		}
	}
	s.renderPage(w, "analysis_events", p)
}

// pageParam is a page number for the address; the first page leaves it out.
func pageParam(n int) string {
	if n <= 1 {
		return ""
	}
	return strconv.Itoa(n)
}

// drillRow shapes one report of the drill-down for the template.
func drillRow(kind drillKind, rep store.DrillReport) drillReport {
	sub := rep.Submission
	row := drillReport{
		ID:       sub.ID,
		Device:   deviceName(sub),
		OS:       osLabel(sub),
		App:      sub.AppVersion,
		Uploaded: sub.UploadedAt,
		Href:     "/submissions/" + sub.ID,
		Count:    kindCount(store.TileKinds(kind.Key), rep.ByKind),
	}
	for _, e := range rep.Events {
		row.Events = append(row.Events, drillEvent{Event: e, What: eventWhat(e), Href: lineURL(sub.ID, e)})
	}
	if more := rep.Count - len(rep.Events); more > 0 {
		row.More = strconv.Itoa(more) + " more " + pluralize(more, kind.One, kind.Many)
		row.MoreURL = "/submissions/" + sub.ID + "?tab=events&show_dismissed=1&show_muted=1"
	}
	return row
}

// eventWhat names an event by its kind and, when it differs, its rule.
func eventWhat(e store.Event) string {
	what := map[string]string{"crash": "Crash", "anr": "ANR", "error": "Error", "exception": "Exception"}[e.Kind]
	if what == "" {
		what = e.Kind
	}
	if e.RuleName != "" && e.RuleName != what {
		what += " · " + e.RuleName
	}
	return what
}

// lineURL opens a report on an event's first line, in the log the event
// is in (viewer.js reads `tab` and `line`); a whole-section event has no
// line, and no link.
func lineURL(id string, e store.Event) string {
	if e.LineStart <= 0 {
		return ""
	}
	q := url.Values{}
	q.Set("line", strconv.FormatInt(e.LineStart, 10))
	if e.Section == 1 {
		q.Set("tab", "logcat")
	}
	return "/submissions/" + id + "?" + q.Encode()
}
