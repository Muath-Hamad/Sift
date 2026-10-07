package web

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The analysis page (6.1) and its cross-links (6.2), plus the mute half
// of 5.6. Every list on the page is driven by the same filter, and every
// filter lives in the URL: the page is reachable, shareable and
// back-buttonable with nothing but links and form submissions.

// sigPageSize is how many signature rows one page of a top list holds.
const sigPageSize = 25

// tagLimit is how many rows the tags panel shows.
const tagLimit = 10

// excLimit is how many rows the exceptions panel shows.
const excLimit = 10

// ranges are the presets on the Range select, in order. An empty From
// means "every submission".
var ranges = []struct {
	Key   string
	Label string
	Days  int
}{
	{"7d", "Last 7 days", 7},
	{"30d", "Last 30 days", 30},
	{"90d", "Last 90 days", 90},
	{"all", "All time", 0},
}

// defaultRange is what the page opens on (design spec §7.4).
const defaultRange = "30d"

// filterView is the filter bar's state: what the selects show, and what
// every link on the page has to carry so the filter survives a click.
type filterView struct {
	Admin     bool // the request is the admin's (task 1.2); copied onto every row
	Platform  string
	Range     string
	From, To  string // YYYY-MM-DD; set only for a custom range
	Version   string
	OS        string
	Device    string
	ShowMuted bool
	Levels    string // letters, "" = every level
	Section   int    // 0 logger, 1 logcat, store.SectionAny
	Page      int

	// Sort is the recurring problems' column (12.4); by files is the default
	Sort store.Sort

	Options store.AnalysisOptions
	Ranges  []rangeOption
}

type rangeOption struct {
	Key, Label string
	Current    bool
}

// Filtered reports whether the admin narrowed anything, so the empty
// states can offer to clear it.
func (f *filterView) Filtered() bool {
	return f.Platform != "" || f.Version != "" || f.OS != "" || f.Device != "" ||
		f.From != "" || f.To != "" || (f.Range != "" && f.Range != "all")
}

// values is the filter as query parameters, with the defaults left out so
// a plain /analysis link stays plain.
func (f *filterView) values() url.Values {
	q := url.Values{}
	set := func(k, v, def string) {
		if v != def {
			q.Set(k, v)
		}
	}
	set("platform", f.Platform, "")
	set("range", f.Range, defaultRange)
	set("from", f.From, "")
	set("to", f.To, "")
	set("version", f.Version, "")
	set("os", f.OS, "")
	set("device", f.Device, "")
	if f.ShowMuted {
		q.Set("show_muted", "1")
	}
	set("levels", f.Levels, defaultLevels)
	if f.Section != 0 {
		q.Set("section", sectionKey(f.Section))
	}
	return q
}

// link builds a URL that carries the whole filter, plus any overrides
// given as key/value pairs. An empty value removes the parameter. A link
// back to the page keeps the recurring problems' sort (12.4).
func (f *filterView) link(path string, kv ...string) string {
	q := f.values()
	if path == "/analysis" {
		setSort(q, f.Sort, recurringDefaultSort)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			q.Del(kv[i])
		} else {
			q.Set(kv[i], kv[i+1])
		}
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// Chips lists the filters that narrow the page (task 11.1), each with the
// link that drops it; the range shows when it is not the default.
func (f *filterView) Chips() []filterChip { return f.chipsAt("/analysis") }

// chipsAt is Chips for a page at path, each link keeping the key/value
// pairs in keep: the drill-down's chips stay on it, kind and all (12.5).
func (f *filterView) chipsAt(path string, keep ...string) []filterChip {
	var out []filterChip
	add := func(label, value string, keys ...string) {
		kv := append(make([]string, 0, len(keep)+2*len(keys)), keep...)
		for _, k := range keys {
			kv = append(kv, k, "")
		}
		out = append(out, filterChip{Label: label, Value: value, Href: f.link(path, kv...)})
	}
	if f.From != "" || f.To != "" {
		v := f.From + " – " + f.To
		if f.From == "" {
			v = "until " + f.To
		} else if f.To == "" {
			v = "from " + f.From
		}
		add("Dates", v, "from", "to", "range")
	} else if f.Range != "" && f.Range != defaultRange {
		for _, rg := range ranges {
			if rg.Key == f.Range {
				add("Range", rg.Label, "range")
			}
		}
	}
	switch f.Platform {
	case "android":
		add("Platform", "Android", "platform")
	case "ios":
		add("Platform", "iOS", "platform")
	}
	if f.Version != "" {
		add("Version", f.Version, "version")
	}
	if f.OS != "" {
		add("OS", f.OS, "os")
	}
	if f.Device != "" {
		label := f.Device
		for _, d := range f.Options.Devices {
			if d.Model == f.Device {
				label = d.Label
			}
		}
		add("Device", label, "device")
	}
	if f.ShowMuted {
		add("Muted", "shown", "show_muted")
	}
	return out
}

// Analysis is the "back to the list" link the signature page needs.
func (f *filterView) Analysis() string { return f.link("/analysis") }

// DefaultRange is what the Range select falls back to when the URL says
// nothing, so analysis.js can restore the bar from the URL alone.
func (f *filterView) DefaultRange() string { return defaultRange }

// defaultLevels is §14's default for the top lists: warnings and errors.
// The page is called "Recurring problems", not "recurring lines".
const defaultLevels = "WE"

func sectionKey(n int) string {
	switch n {
	case 1:
		return "logcat"
	case store.SectionAny:
		return "all"
	default:
		return "logger"
	}
}

func sectionFromKey(s string) int {
	switch s {
	case "logcat":
		return 1
	case "all":
		return store.SectionAny
	default:
		return 0
	}
}

// readFilter turns the query string into the store filter and the view.
// Anything unparseable falls back to the default rather than failing: a
// hand-edited URL should still show a page.
func (s *Server) readFilter(r *http.Request) (store.AnalysisFilter, *filterView) {
	q := r.URL.Query()
	v := &filterView{
		Admin:     auth.IsAdmin(r.Context()),
		Platform:  pick(q.Get("platform"), "android", "ios"),
		Range:     q.Get("range"),
		From:      day(q.Get("from")),
		To:        day(q.Get("to")),
		Version:   trim(q.Get("version")),
		OS:        trim(q.Get("os")),
		Device:    trim(q.Get("device")),
		ShowMuted: q.Get("show_muted") == "1",
		Levels:    levelSet(q.Get("levels")),
		Section:   sectionFromKey(q.Get("section")),
		Sort:      readSort(q, recurringCols, recurringDefaultSort), // ?sort=total is the old "by occurrences" link, and still is
		Page:      1,
	}
	if !q.Has("levels") {
		v.Levels = defaultLevels
	}
	if n, err := strconv.Atoi(q.Get("page")); err == nil && n > 1 {
		v.Page = n
	}
	if v.Range == "" {
		v.Range = defaultRange
	}
	if !knownRange(v.Range) {
		v.Range = defaultRange
	}
	if v.From != "" || v.To != "" {
		v.Range = "" // a custom window wins over the preset
	}

	f := store.AnalysisFilter{
		Platform:  v.Platform,
		Version:   v.Version,
		OS:        v.OS,
		Device:    v.Device,
		ShowMuted: v.ShowMuted,
	}
	f.From, f.To = window(v, time.Now())

	for _, rg := range ranges {
		v.Ranges = append(v.Ranges, rangeOption{Key: rg.Key, Label: rg.Label, Current: rg.Key == v.Range})
	}
	return f, v
}

// window turns the range preset or the custom dates into epoch bounds.
// `to` is exclusive and covers the whole named day.
func window(v *filterView, now time.Time) (from, to int64) {
	if v.From != "" {
		if t, err := time.Parse("2006-01-02", v.From); err == nil {
			from = t.UnixMilli()
		}
	}
	if v.To != "" {
		if t, err := time.Parse("2006-01-02", v.To); err == nil {
			to = t.AddDate(0, 0, 1).UnixMilli()
		}
	}
	if from != 0 || to != 0 {
		return from, to
	}
	for _, rg := range ranges {
		if rg.Key == v.Range && rg.Days > 0 {
			return now.AddDate(0, 0, -rg.Days).UnixMilli(), 0
		}
	}
	return 0, 0
}

func knownRange(k string) bool {
	for _, rg := range ranges {
		if rg.Key == k {
			return true
		}
	}
	return false
}

func pick(v string, allowed ...string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return ""
}

func trim(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 120 {
		return v[:120]
	}
	return v
}

// day keeps a YYYY-MM-DD parameter only when it is one.
func day(v string) string {
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return ""
	}
	return v
}

// levelSet keeps the known level letters in a stable order.
func levelSet(v string) string {
	var b strings.Builder
	for _, l := range "VDIWEF" {
		if strings.ContainsRune(v, l) {
			b.WriteRune(l)
		}
	}
	return b.String()
}

// ---------------------------------------------------------------- rows

// sigRow is one row of a top list, with everything the template needs
// pre-built: the link that carries the filter, the display text with its
// placeholders marked, and the mute action.
type sigRow struct {
	store.SignatureStat
	Admin     bool // the request is the admin's: Mute and Unmute
	Href      string
	MuteURL   string
	UnmuteURL string
	Text      template.HTML // shortened, placeholders marked — for a table cell
	Full      template.HTML // the whole normalized form, placeholders marked
	Title     string
	Exc       excParts // an exception signature's chain and frame, for the Exceptions panel
}

// excParts splits "exc: A <- B @ frame" for the Exceptions panel, where
// the chain and the frame each get a line (task 8.22).
type excParts struct {
	Chain string // "PushNetworkException <- SocketTimeoutException"
	Frame string // "AttachmentDownloadJob.retrieveAttachment"
}

func splitException(normalized string) excParts {
	rest, ok := strings.CutPrefix(normalized, "exc: ")
	if !ok {
		return excParts{}
	}
	chain, frame, _ := strings.Cut(rest, " @ ")
	parts := strings.Split(frame, ".")
	if len(parts) > 2 {
		frame = strings.Join(parts[len(parts)-2:], ".")
	}
	return excParts{Chain: pkgRe.ReplaceAllStringFunc(chain, lastSegment), Frame: frame}
}

func (f *filterView) row(st store.SignatureStat) sigRow {
	id := strconv.FormatInt(st.ID, 10)
	return sigRow{
		SignatureStat: st,
		Admin:         f.Admin,
		Href:          f.link("/signatures/" + id),
		MuteURL:       f.link("/signatures/" + id + "/mute"),
		UnmuteURL:     f.link("/signatures/" + id + "/unmute"),
		Text:          sigText(shorten(st.Normalized)),
		Full:          sigText(st.Normalized),
		Title:         st.Normalized,
		Exc:           splitException(st.Normalized),
	}
}

// excRow is a row of the Exceptions panel: its mute answers with the
// panel's own row shape, not the recurring list's.
func (f *filterView) excRow(st store.SignatureStat) sigRow {
	row := f.row(st)
	id := strconv.FormatInt(st.ID, 10)
	row.MuteURL = f.link("/signatures/"+id+"/mute", "from", "exceptions")
	row.UnmuteURL = f.link("/signatures/"+id+"/unmute", "from", "exceptions")
	return row
}

func (f *filterView) rows(stats []store.SignatureStat) []sigRow {
	out := make([]sigRow, 0, len(stats))
	for _, st := range stats {
		out = append(out, f.row(st))
	}
	return out
}

// sigList is the "Recurring problems" block: its rows, its sort toggle,
// its pager, and the sentence to show when it is empty.
type sigList struct {
	Rows []sigRow
	F    *filterView
	// the toggle is two of the headers' sorts: by files is Files most
	// first, by occurrences Total most first (12.4)
	ByFiles bool
	ByTotal bool
	Heads   []sortHeader
	Page    int
	More    bool
	// the sort toggle: the fragment to fetch and the page URL to push
	FilesURL     string
	TotalURL     string
	FilesPushURL string
	TotalPushURL string
	PrevURL      string
	NextURL      string
	Empty        string
	Action       string // href of the button under an empty state
	Label        string
}

// ------------------------------------------------------------ the page

type analysisPage struct {
	pageData
	F          *filterView
	Summary    store.AnalysisSummary
	Tiles      []statTile // the summary as tiles that open their reports (12.5)
	Signatures sigList
	Exceptions []sigRow
	Tags       []store.TagStat
	Versions   []versionRow
}

type versionRow struct {
	store.VersionStat
	Href    string
	Current bool
}

// analysis renders GET /analysis (§10). Every number on it comes from the
// same filter; the lists below the panel are §14's queries.
func (s *Server) analysis(w http.ResponseWriter, r *http.Request) {
	f, v := s.readFilter(r)
	ctx := r.Context()
	db := s.deps.DB

	p := analysisPage{
		pageData: pageData{Here: here(r), Admin: auth.IsAdmin(r.Context()), Viewer: auth.IsViewer(r.Context()), Name: auth.NameOf(r.Context()),
			Title:   "Analysis",
			Nav:     "analysis",
			Version: s.deps.Version,
			CSRF:    auth.CSRFToken(auth.TokenFromContext(ctx)),
		},
		F: v,
	}
	// The tags panel aggregates every occurrence in the window, the one
	// query that scans them all (~220 ms at 1 000 submissions). It runs on
	// its own reader connection while the rest of the page is read, so the
	// page costs about the slowest query rather than their sum (task 8.24).
	type tagsResult struct {
		tags []store.TagStat
		err  error
	}
	tagsCh := make(chan tagsResult, 1)
	go func() {
		t, err := db.TopTags(ctx, f, tagLimit)
		tagsCh <- tagsResult{t, err}
	}()

	var err error
	if p.Summary, err = db.Summary(ctx, f); err != nil {
		s.fail(w, "Could not count the submissions in this range.", err)
		return
	}
	if v.Options, err = db.FilterOptions(ctx); err != nil {
		s.fail(w, "Could not read the list of versions and devices.", err)
		return
	}
	if p.Tiles, err = s.summaryTiles(ctx, v, f, p.Summary); err != nil {
		s.fail(w, "Could not link the summary to its reports.", err)
		return
	}
	list, err := s.signatureList(r, f, v)
	if err != nil {
		s.fail(w, "Could not load the recurring problems.", err)
		return
	}
	p.Signatures = list

	exc, _, err := db.TopSignatures(ctx, f, store.SignatureQuery{
		Section: store.SectionAny, Exceptions: true, Limit: excLimit,
	})
	if err != nil {
		s.fail(w, "Could not load the exceptions.", err)
		return
	}
	for _, st := range exc {
		p.Exceptions = append(p.Exceptions, v.excRow(st))
	}

	tags := <-tagsCh
	if tags.err != nil {
		s.fail(w, "Could not load the tags.", tags.err)
		return
	}
	p.Tags = tags.tags
	versions, err := db.VersionTable(ctx, f)
	if err != nil {
		s.fail(w, "Could not load the version table.", err)
		return
	}
	for _, ver := range versions {
		row := versionRow{VersionStat: ver, Current: ver.Version == v.Version}
		if row.Current {
			row.Href = v.link("/analysis", "version", "", "page", "")
		} else {
			row.Href = v.link("/analysis", "version", ver.Version, "page", "")
		}
		p.Versions = append(p.Versions, row)
	}
	s.renderPage(w, "analysis", p)
}

// analysisSignatures answers GET /analysis/signatures — the top-signature
// fragment behind the by files / by occurrences toggle and the pager.
func (s *Server) analysisSignatures(w http.ResponseWriter, r *http.Request) {
	f, v := s.readFilter(r)
	list, err := s.signatureList(r, f, v)
	if err != nil {
		s.fail(w, "Could not load the recurring problems.", err)
		return
	}
	s.renderFragment(w, "signatures-list", list)
}

// signatureList runs the top-signature query and wraps it in everything
// the fragment needs.
func (s *Server) signatureList(r *http.Request, f store.AnalysisFilter, v *filterView) (sigList, error) {
	q := store.SignatureQuery{
		Levels:  v.Levels,
		Section: v.Section,
		Sort:    v.Sort,
		Limit:   sigPageSize,
		Offset:  (v.Page - 1) * sigPageSize,
	}
	stats, more, err := s.deps.DB.TopSignatures(r.Context(), f, q)
	if err != nil {
		return sigList{}, err
	}
	byFiles, byTotal := store.Sort{Key: "files"}, store.Sort{Key: "total"}
	list := sigList{
		Rows:         v.rows(stats),
		F:            v,
		ByFiles:      v.Sort == byFiles,
		ByTotal:      v.Sort == byTotal,
		Heads:        v.recurringHeads(),
		Page:         v.Page,
		More:         more,
		FilesURL:     v.sortLink("/analysis/signatures", byFiles, 1),
		TotalURL:     v.sortLink("/analysis/signatures", byTotal, 1),
		FilesPushURL: v.sortLink("/analysis", byFiles, 1),
		TotalPushURL: v.sortLink("/analysis", byTotal, 1),
	}
	if more {
		list.NextURL = v.sortLink("/analysis/signatures", v.Sort, v.Page+1)
	}
	if v.Page > 1 {
		list.PrevURL = v.sortLink("/analysis/signatures", v.Sort, v.Page-1)
	}
	if len(list.Rows) == 0 {
		switch {
		case v.Filtered():
			list.Empty = "No recurring problems match these filters."
			list.Action, list.Label = "/analysis?range=all", "Clear filters"
		default:
			list.Empty = "No reports yet. Drop a zip to get started."
			list.Action, list.Label = "/", "Upload reports"
		}
	}
	return list, nil
}

// -------------------------------------------------------- signature page

type signaturePage struct {
	pageData
	F        *filterView
	Head     signatureHead
	Versions []store.SignatureVersion
	Devices  []store.SignatureDevice
	Subs     []signatureSubRow
	SubHeads []sortHeader // the report list's headers, each a sort (12.4)
}

type signatureSubRow struct {
	store.SignatureSubmission
	OpenURL string
	Span    string
}

// DeviceName is the row's device, empty when the report named none (the
// page then says "Unknown device" rather than an empty link, 8.22).
func (r signatureSubRow) DeviceName() string { return deviceName(&r.Submission) }

// signature renders GET /signatures/{id}: the sample, the breakdowns, and
// the submissions the signature occurs in, each with a link that opens
// the viewer at its first line with the search pre-filled (6.2).
func (s *Server) signature(w http.ResponseWriter, r *http.Request) {
	id, ok := signatureID(r)
	if !ok {
		s.errorPage(w, r, http.StatusNotFound, "There is no signature with that id.")
		return
	}
	f, v := s.readFilter(r)
	ctx := r.Context()
	db := s.deps.DB

	st, err := db.SignatureStatFor(ctx, id, f)
	if errors.Is(err, store.ErrNotFound) {
		s.errorPage(w, r, http.StatusNotFound, "There is no signature with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not load the signature.", err)
		return
	}

	head, err := s.head(r, v, *st)
	if err != nil {
		s.fail(w, "Could not read the signature's events.", err)
		return
	}
	p := signaturePage{
		pageData: pageData{Here: here(r), Admin: auth.IsAdmin(r.Context()), Viewer: auth.IsViewer(r.Context()), Name: auth.NameOf(r.Context()),
			Title:   sigName(*st),
			Nav:     "analysis",
			Version: s.deps.Version,
			CSRF:    auth.CSRFToken(auth.TokenFromContext(ctx)),
		},
		F:    v,
		Head: head,
	}
	if p.Versions, err = db.SignatureByVersion(ctx, id, f); err != nil {
		s.fail(w, "Could not break the signature down by version.", err)
		return
	}
	if p.Devices, err = db.SignatureByDevice(ctx, id, f); err != nil {
		s.fail(w, "Could not break the signature down by device.", err)
		return
	}
	sort := readSort(r.URL.Query(), subsCols, listDefaultSort)
	p.SubHeads = subsHeads(v, strconv.FormatInt(id, 10), sort)
	subs, err := db.SignatureSubmissions(ctx, id, f, sort, 50)
	if err != nil {
		s.fail(w, "Could not list the submissions this signature occurs in.", err)
		return
	}
	for _, sub := range subs {
		row := signatureSubRow{SignatureSubmission: sub, OpenURL: openAt(sub, *st)}
		row.Span = fmtSpan(&row.Submission)
		p.Subs = append(p.Subs, row)
	}
	s.renderPage(w, "signature", p)
}

// openAt builds the viewer link for one occurrence: the tab the signature
// lives in, the line to land on, and the search the viewer pre-fills.
// viewer.js reads all three (`tab`, `line`, `q`).
func openAt(sub store.SignatureSubmission, st store.SignatureStat) string {
	q := url.Values{}
	if st.Section == 1 {
		q.Set("tab", "logcat")
	} else {
		q.Set("tab", "log")
	}
	q.Set("line", strconv.FormatInt(sub.FirstLine, 10))
	if s := searchFor(st); s != "" {
		q.Set("q", s)
	}
	return "/submissions/" + sub.ID + "?" + q.Encode()
}

// searchFor is what the viewer's search box is pre-filled with: something
// literal in every submission the signature occurs in, or nothing. The
// tag is literal everywhere (it is part of the signature's hash). Without
// a usable tag — the obfuscated build's is "p" — an exception's outermost
// class is literal in its stack, and a message's words before the first
// placeholder are literal in every occurrence. The sample's own values
// (durations, JOB:: ids, counts) are only the first report's, so they are
// never searched for (task 8.22).
func searchFor(st store.SignatureStat) string {
	if t := strings.TrimSpace(st.Tag); len(t) >= 2 {
		return t
	}
	if cls := exceptionClass(st.Normalized); len(cls) >= 2 {
		return cls
	}
	lead := literalLead(st.Normalized)
	if len(lead) < 2 || !strings.Contains(st.Sample, lead) {
		return ""
	}
	return lead
}

// sigName is the signature page's heading: the exception's outermost
// class, else the message's first literal words, else the name its
// reports' frames give the tag (10.3), else the tag.
func sigName(st store.SignatureStat) string {
	if cls := exceptionClass(st.Normalized); cls != "" {
		return lastSegment(cls)
	}
	if lead := literalLead(st.Normalized); lead != "" {
		return lead
	}
	if st.TagName != "" {
		return st.TagName
	}
	if t := strings.TrimSpace(st.Tag); t != "" {
		return t
	}
	return "Signature"
}

// exceptionClass is the outermost class of "exc: A <- B @ frame", in full.
func exceptionClass(normalized string) string {
	rest, ok := strings.CutPrefix(normalized, "exc: ")
	if !ok {
		return ""
	}
	cls, _, _ := strings.Cut(rest, " @ ")
	cls, _, _ = strings.Cut(cls, " <- ")
	return strings.TrimSpace(cls)
}

// literalLead is the first literal words of a normalized message: from
// the first word that carries three letters and no placeholder (so the
// "[<job>][o5][<n>]" a job line opens with is skipped, task 9.3) up to
// the next placeholder, the end of the sentence or an opening
// parenthesis, at most 60 bytes on a word boundary, trailing punctuation
// dropped. A message with no such word gives "" and the caller falls
// back to the tag.
func literalLead(normalized string) string {
	if strings.HasPrefix(normalized, "exc: ") {
		return ""
	}
	start := -1
	for _, loc := range wordRe.FindAllStringIndex(normalized, -1) {
		w := normalized[loc[0]:loc[1]]
		if phRe.MatchString(w) || letterCount(w) < 3 {
			continue
		}
		start = loc[0]
		break
	}
	if start < 0 {
		return ""
	}
	lead := normalized[start:]
	if loc := phRe.FindStringIndex(lead); loc != nil {
		lead = lead[:loc[0]]
	}
	for _, stop := range []string{". ", " ("} {
		if i := strings.Index(lead, stop); i > 0 && letterCount(lead[:i]) >= 3 {
			lead = lead[:i]
		}
	}
	if len(lead) > 60 {
		lead = lead[:60]
		if i := strings.LastIndexByte(lead, ' '); i > 20 {
			lead = lead[:i]
		}
		for len(lead) > 0 && !utf8.ValidString(lead) {
			lead = lead[:len(lead)-1]
		}
	}
	lead = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(lead), ":,;=-.([{"))
	if letterCount(lead) < 3 {
		return ""
	}
	return lead
}

// wordRe splits a message into whitespace-separated words.
var wordRe = regexp.MustCompile(`\S+`)

// letterCount is how many letters a word holds — digits, brackets and
// placeholders do not make a heading.
func letterCount(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

func signatureID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// ------------------------------------------------------------ mute (5.6)

// signatureMute and signatureUnmute set signatures.muted (§8.5). Nothing
// is deleted; the events that point at the signature are hidden by the
// events tab, which reads the same flag.
func (s *Server) signatureMute(w http.ResponseWriter, r *http.Request) {
	s.setMuted(w, r, true)
}

func (s *Server) signatureUnmute(w http.ResponseWriter, r *http.Request) {
	s.setMuted(w, r, false)
}

func (s *Server) setMuted(w http.ResponseWriter, r *http.Request, muted bool) {
	id, ok := signatureID(r)
	if !ok {
		s.notFound(w, "There is no signature with that id.")
		return
	}
	note := ""
	if muted {
		note = strings.TrimSpace(r.FormValue("note"))
		if len(note) > 500 {
			note = note[:500]
		}
	}
	err := s.deps.DB.SetSignatureMuted(r.Context(), id, muted, note)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, "There is no signature with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not save the mute.", err)
		return
	}

	f, v := s.readFilter(r)
	st, err := s.deps.DB.SignatureStatFor(r.Context(), id, f)
	if err != nil {
		s.fail(w, "The mute was saved but the row could not be redrawn; reload the page.", err)
		return
	}
	w.Header().Set("HX-Trigger", "signature-updated")

	// The signature page swaps its whole head; a row in a top list swaps
	// itself, and disappears when it no longer belongs in the list.
	if r.URL.Query().Get("from") == "signature" {
		head, err := s.head(r, v, *st)
		if err != nil {
			s.fail(w, "The mute was saved but the panel could not be redrawn; reload the page.", err)
			return
		}
		s.renderFragment(w, "signature-head", head)
		return
	}
	if st.Muted && !v.ShowMuted {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		return
	}
	if r.URL.Query().Get("from") == "exceptions" {
		s.renderFragment(w, "exception-row", v.excRow(*st))
		return
	}
	s.renderFragment(w, "signature-row", v.row(*st))
}

// head builds the signature page's title row and panel, which the mute
// and unmute actions swap in place.
func (s *Server) head(r *http.Request, v *filterView, st store.SignatureStat) (signatureHead, error) {
	kind, severity, err := s.deps.DB.SignatureEvent(r.Context(), st.ID)
	if err != nil {
		return signatureHead{}, err
	}
	if kind == "" {
		kind = "log line"
		if st.IsException {
			kind = "exception"
		}
	}
	id := strconv.FormatInt(st.ID, 10)
	return signatureHead{
		Admin:     auth.IsAdmin(r.Context()),
		F:         v,
		Sig:       v.row(st),
		Name:      sigName(st),
		Kind:      kind,
		Severity:  severity,
		CSRF:      auth.CSRFToken(auth.TokenFromContext(r.Context())),
		MuteURL:   v.link("/signatures/"+id+"/mute", "from", "signature"),
		UnmuteURL: v.link("/signatures/"+id+"/unmute", "from", "signature"),
	}, nil
}

// signatureHead is the fragment the signature page's mute button swaps:
// the title row, the muted notice and the panel.
type signatureHead struct {
	Admin     bool // the request is the admin's: the mute form and buttons
	F         *filterView
	Sig       sigRow
	Name      string // the heading: the exception class or the message's first words, never a bare tag
	Kind      string
	Severity  string
	CSRF      string
	MuteURL   string // carries from=signature so the answer is this fragment
	UnmuteURL string
}

// ------------------------------------------------------- display helpers

// phRe matches the normalizer's placeholder tokens (§8.1), which the
// design shows in --fg-2 so the real text stands out.
var phRe = regexp.MustCompile(`<(?:n|dur|hex|uuid|job|recipient|email|domain|scrub)>`)

// sigText marks the placeholders in a normalized signature. Everything is
// escaped; only the spans this function writes are markup.
func sigText(s string) template.HTML {
	var b strings.Builder
	last := 0
	for _, m := range phRe.FindAllStringIndex(s, -1) {
		b.WriteString(template.HTMLEscapeString(s[last:m[0]]))
		b.WriteString(`<span class="ph">`)
		b.WriteString(template.HTMLEscapeString(s[m[0]:m[1]]))
		b.WriteString(`</span>`)
		last = m[1]
	}
	b.WriteString(template.HTMLEscapeString(s[last:]))
	return template.HTML(b.String()) //nolint:gosec // every span is written here; the rest is escaped
}

// pkgRe matches a dotted Java name, so shorten can keep its last segment.
var pkgRe = regexp.MustCompile(`[\w$]+(?:\.[\w$]+)+`)

// shorten makes an exception signature readable in one table cell:
// "exc: org.…PushNetworkException <- java.net.SocketTimeoutException @
// org.thoughtcrime.securesms.jobs.AttachmentDownloadJob.retrieveAttachment"
// becomes "exc: PushNetworkException <- SocketTimeoutException @
// …retrieveAttachment". The full text stays in the cell's title.
func shorten(s string) string {
	if !strings.HasPrefix(s, "exc: ") {
		return s
	}
	chain, frame, hasFrame := strings.Cut(s, " @ ")
	chain = pkgRe.ReplaceAllStringFunc(chain, lastSegment)
	if !hasFrame {
		return chain
	}
	if i := strings.LastIndexByte(frame, '.'); i >= 0 {
		frame = "…" + frame[i+1:]
	}
	return chain + " @ " + frame
}

func lastSegment(s string) string {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return s
}
