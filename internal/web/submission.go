package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/store"
)

// submissionPage feeds submission.html.
type submissionPage struct {
	pageData
	S         *store.Submission
	Heading   string // "Google Pixel 4a · Android 11 · Signal 5.24.7 (927)"
	HasLogcat bool
	// HasJobs and HasMetrics say whether the platform's logs can fill
	// those tabs at all (4.1: a tab whose data the platform does not
	// produce is absent, not empty). Android's prefix carries JOBS and
	// LOCAL METRICS sections; iOS has neither (task 4.5).
	HasJobs    bool
	HasMetrics bool
	// HasDevice says the platform can read device facts from the log
	// (task 11.3, iOS); Device holds them when the page opens on that tab.
	HasDevice bool
	Device    *deviceView
	// ReviewBox is who has seen and reviewed the report (task 11.5)
	ReviewBox reviewBox
	// Retrace is how the build's mappings translated the report (task
	// 13.1), nil when none applies; Mapped says the sidecar is there for
	// the viewer, which then offers the Names toggle; Retracing that the
	// report waits for, or is in, its retrace.
	Retrace        *store.Retrace
	MappedVersions []string
	Mapped         bool
	Retracing      bool

	Sections []sectionView
	Jobs     []store.Job
	JobDeps  []string // "JOB::a → JOB::b"
	Metrics  []store.Metric
	Warnings []store.Warning

	// Panel is the docked list beside the viewer: never a dismissed event,
	// never one on a muted signature (§8.5). EventsTab is the same list
	// under the tab's own toggles, which may reveal them. Both hold one
	// page; the viewer's gutter reads its events from the lines API, a
	// window at a time (task 8.19).
	Panel     eventsView
	Tab       string // initial tab
	EventsTab eventsView

	// Data block for viewer.js: thread id → name.
	Threads       map[string]string
	ThreadOptions []threadOption // the Thread filter's choices; none hides the filter (task 4.5)
	Logs          []logRow       // only when the upload held several logs
	MetricEvents  int
	// FileTabs are the viewer's tabs, one per log, when the upload joined
	// several (13.2); File is the one it opens on, 0 for every file.
	FileTabs []fileTab
	File     int
}

type sectionView struct {
	Title  string
	Raw    string
	Count  int
	Groups []kvGroup // non-empty when the section parsed into key/values
	Empty  bool      // body is the single word None
}

type kvGroup struct {
	Sub  string // "" for the section itself, else the subsection (e.g. Memory)
	Rows []store.KV
}

var validTabs = map[string]bool{"log": true, "logcat": true, "events": true, "sections": true, "jobs": true, "metrics": true, "device": true}

// submission renders GET /submissions/{id}.
func (s *Server) submission(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sub, err := s.deps.DB.GetSubmission(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.errorPage(w, r, http.StatusNotFound, "There is no submission with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not load the submission.", err)
		return
	}

	p := submissionPage{
		pageData: pageData{Here: here(r), Admin: auth.IsAdmin(r.Context()), Viewer: auth.IsViewer(r.Context()), Name: auth.NameOf(r.Context()),
			Title:   heading(sub, s.deps.Config.AppName),
			Nav:     "submissions",
			Version: s.deps.Version,
			CSRF:    auth.CSRFToken(auth.TokenFromContext(r.Context())),
			Fixed:   sub.ParseStatus == "ready",
		},
		S:          sub,
		Heading:    heading(sub, s.deps.Config.AppName),
		HasLogcat:  sub.Platform == "android" && !hasFlag(sub.Flags, "logcat_missing"),
		HasJobs:    sub.Platform == "android",
		HasMetrics: sub.Platform == "android",
		HasDevice:  s.hasDevice(sub),
		Tab:        "log",
	}
	if t := r.URL.Query().Get("tab"); validTabs[t] && (t != "logcat" || p.HasLogcat) && (t != "jobs" || p.HasJobs) && (t != "metrics" || p.HasMetrics) && (t != "device" || p.HasDevice) {
		p.Tab = t
	}
	// opening the report is seeing it (11.5)
	s.recordView(r.Context(), sub.ID)
	if p.ReviewBox, err = s.reviewBoxFor(r.Context(), sub.ID); err != nil {
		s.fail(w, "Could not load the report's review.", err)
		return
	}
	if p.Tab == "device" && sub.ParseStatus == "ready" {
		// a link straight to the tab shows it at once; otherwise the tab
		// fetches its body the first time it shows
		d := s.deviceFor(r.Context(), sub)
		p.Device = &d
	}

	if sub.ParseStatus == "ready" {
		ctx := r.Context()
		if err := s.loadChildren(ctx, &p); err != nil {
			s.fail(w, "Could not load the submission's details.", err)
			return
		}
		if p.FileTabs != nil {
			s.timeFileTabs(r, sub, p.FileTabs)
		}
		p.File = openFile(p.FileTabs, r.URL.Query())
		// the docked panel lists the open log's events (13.2); the Events
		// tab keeps the whole report's
		for _, t := range p.FileTabs {
			if t.N != p.File {
				continue
			}
			if p.Panel, err = s.eventsView(ctx, sub.ID, store.EventFilter{FromLine: t.From, ToLine: t.To}); err != nil {
				s.fail(w, "Could not load this submission's events.", err)
				return
			}
			p.Panel.File = t.N
		}
		// ?show_dismissed=1 / ?show_muted=1 open the Events tab with what
		// it normally hides; the viewer's gutter and docked panel keep the
		// default view either way.
		if f := eventFilter(r.URL.Query()); f.ShowDismissed || f.ShowMuted {
			if p.EventsTab, err = s.eventsView(ctx, sub.ID, f); err != nil {
				s.fail(w, "Could not load this submission's events.", err)
				return
			}
		}
	}
	s.renderPage(w, "submission", p)
}

func (s *Server) loadChildren(ctx context.Context, p *submissionPage) error {
	db := s.deps.DB
	id := p.S.ID
	secs, err := db.SectionsFor(ctx, id)
	if err != nil {
		return err
	}
	kv, err := db.KVFor(ctx, id)
	if err != nil {
		return err
	}
	if p.Jobs, err = db.JobsFor(ctx, id); err != nil {
		return err
	}
	if p.Metrics, err = db.MetricsFor(ctx, id); err != nil {
		return err
	}
	threads, err := db.ThreadsFor(ctx, id)
	if err != nil {
		return err
	}
	if p.Panel, err = s.eventsView(ctx, id, store.EventFilter{}); err != nil {
		return err
	}
	p.EventsTab = p.Panel
	if p.Warnings, err = db.WarningsFor(ctx, id); err != nil {
		return err
	}

	p.Threads = make(map[string]string, len(threads))
	for _, t := range threads {
		p.Threads[fmt.Sprint(t.TID)] = t.Name
		// a real tid is worth showing beside its name; a named process
		// (iOS, keyed by parse.ThreadID's hash) is only its name
		label := fmt.Sprint(t.TID) + " " + t.Name
		if uint32(t.TID)&(1<<31) != 0 {
			label = t.Name
		}
		p.ThreadOptions = append(p.ThreadOptions, threadOption{Value: threadFilterValue(t.TID, t.Name), Label: label})
	}
	sort.SliceStable(p.ThreadOptions, func(i, j int) bool { return threadRank(p.ThreadOptions[i]) < threadRank(p.ThreadOptions[j]) })
	// the logs a zip carried (task 2i.7); one log is the file itself
	logs, err := db.LogsFor(ctx, id)
	if err != nil {
		return err
	}
	if len(logs) > 1 {
		for _, l := range logs {
			p.Logs = append(p.Logs, logRow{N: l.Ordinal + 1, Name: l.Name, LineStart: l.LineStart, LineEnd: l.LineStart + l.LineCount - 1, DuplicateOf: l.DuplicateOf})
		}
	}
	p.FileTabs = fileTabs(logs, kv)
	for _, m := range p.Metrics {
		if m.Split == "" {
			p.MetricEvents++
		}
	}
	for _, j := range p.Jobs {
		for _, dep := range j.DependsOn {
			p.JobDeps = append(p.JobDeps, j.JobID+" → "+dep)
		}
	}
	if err := s.loadRetrace(ctx, p, secs); err != nil {
		return err
	}
	p.Sections = buildSections(secs, kv, len(p.Jobs), len(threads))
	return nil
}

// loadRetrace reads the report's retrace state (task 13.1) and, when its
// sidecar is there, puts the mapped text of the prefix sections in place
// of what the log wrote.
func (s *Server) loadRetrace(ctx context.Context, p *submissionPage, secs []store.Section) error {
	id := p.S.ID
	if s.deps.Pipeline != nil {
		p.Retracing = s.deps.Pipeline.Retracing(id)
	}
	r, err := s.deps.DB.RetraceFor(ctx, id)
	if err != nil || r == nil {
		return err
	}
	p.Retrace = r
	for _, part := range strings.Split(r.Key, ",") {
		if v, _, ok := strings.Cut(part, "@"); ok {
			p.MappedVersions = append(p.MappedVersions, v)
		}
	}
	if r.State != store.RetraceDone || s.deps.Files == nil {
		return nil
	}
	dir, err := s.deps.Files.SubmissionDir(id)
	if err != nil {
		return nil
	}
	rt := s.openRetrace(id, dir, "")
	if rt == nil {
		return nil
	}
	defer rt.Close()
	p.Mapped = true
	for i := range secs {
		if body, ok, err := rt.Section(secs[i].Ordinal); err == nil && ok {
			secs[i].Body = body
		}
	}
	return nil
}

// buildSections pairs each raw section with its key/value rows. kv rows
// belong to a section when their Section equals the title or starts with
// "TITLE/" (subsections such as FEATURE FLAGS/Memory).
func buildSections(secs []store.Section, kv []store.KV, jobs, threads int) []sectionView {
	out := make([]sectionView, 0, len(secs))
	for _, sec := range secs {
		v := sectionView{Title: sec.Title, Raw: sec.Body, Empty: strings.TrimSpace(sec.Body) == "None"}
		var groups []kvGroup
		idx := map[string]int{}
		for _, row := range kv {
			sub, ok := kvSub(row.Section, sec.Title)
			if !ok {
				continue
			}
			i, seen := idx[sub]
			if !seen {
				i = len(groups)
				idx[sub] = i
				groups = append(groups, kvGroup{Sub: sub})
			}
			groups[i].Rows = append(groups[i].Rows, row)
			v.Count++
		}
		v.Groups = groups
		switch sec.Title {
		case "JOBS":
			v.Count = jobs
		case "THREADS":
			v.Count = threads
		case "BLOCKED THREADS":
			if v.Empty {
				v.Count = 0
			} else {
				v.Count = 1
			}
		}
		out = append(out, v)
	}
	return out
}

func kvSub(section, title string) (string, bool) {
	if section == title {
		return "", true
	}
	if rest, ok := strings.CutPrefix(section, title+"/"); ok {
		return rest, true
	}
	return "", false
}

// heading is the report's title: device, OS, and the app as the
// configured name before its version (SIFT_APP_NAME, task 10.7).
func heading(s *store.Submission, appName string) string {
	parts := []string{}
	dev := strings.TrimSpace(s.Manufacturer + " " + s.Model)
	if dev != "" {
		parts = append(parts, dev)
	}
	if s.OSVersion != "" {
		parts = append(parts, osName(s.Platform)+" "+s.OSVersion)
	}
	if s.AppVersion != "" {
		app := strings.TrimSpace(appName + " " + s.AppVersion)
		if s.AppVersionCode != 0 {
			app += fmt.Sprintf(" (%d)", s.AppVersionCode)
		}
		parts = append(parts, app)
	}
	if len(parts) == 0 {
		return s.OriginalName
	}
	return strings.Join(parts, " · ")
}

func osName(platform string) string {
	switch platform {
	case "ios":
		return "iOS"
	default:
		return "Android"
	}
}

func hasFlag(flags []string, f string) bool {
	for _, x := range flags {
		if x == f {
			return true
		}
	}
	return false
}

// submissionStatus is the polling fragment for queued/parsing submissions.
// While work is in progress it returns the same notice; once the status
// settles it tells htmx to reload the page.
func (s *Server) submissionStatus(w http.ResponseWriter, r *http.Request) {
	status, _, err := s.deps.DB.SubmissionStatus(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		w.Header().Set("HX-Redirect", "/")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		s.fail(w, "Could not check the submission's status.", err)
		return
	}
	if status == "ready" && s.deps.Pipeline != nil && s.deps.Pipeline.Rescanning(r.PathValue("id")) {
		status = "rescanning"
	}
	if status == "queued" || status == "parsing" || status == "rescanning" {
		s.renderFragment(w, "job-status", map[string]any{"ID": r.PathValue("id"), "Status": status})
		return
	}
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusNoContent)
}

// submissionDownload serves the raw log.txt.
func (s *Server) submissionDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sub, err := s.deps.DB.GetSubmission(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.errorPage(w, r, http.StatusNotFound, "There is no submission with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not load the submission.", err)
		return
	}
	dir, err := s.deps.Files.SubmissionDir(id)
	if err != nil {
		s.errorPage(w, r, http.StatusNotFound, "There is no submission with that id.")
		return
	}
	f, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		s.errorPage(w, r, http.StatusNotFound, "The log file for this submission is not on disk.")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.fail(w, "Could not read the log file.", err)
		return
	}
	name := strings.TrimSuffix(sub.OriginalName, filepath.Ext(sub.OriginalName)) + ".txt"
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	http.ServeContent(w, r, name, st.ModTime(), f)
}

// submissionDeleteConfirm swaps in the inline confirmation from §10.
func (s *Server) submissionDeleteConfirm(w http.ResponseWriter, r *http.Request) {
	name := "delete-confirm"
	if fromList(r) {
		name = "delete-confirm-row" // a table row under the submission's row
	}
	s.renderFragment(w, name, map[string]any{"ID": r.PathValue("id")})
}

// fromList is set by the submissions list's buttons: the answer refreshes
// the list in place instead of redirecting.
func fromList(r *http.Request) bool { return r.URL.Query().Get("from") == "list" }

// submissionDelete removes the row (children cascade) and then the files.
func (s *Server) submissionDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.deps.DB.DeleteSubmission(context.WithoutCancel(r.Context()), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, "There is no submission with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not delete the submission.", err)
		return
	}
	if err := s.deps.Files.Remove(id); err != nil {
		slog.Warn("remove submission files", "id", id, "err", err)
	}
	slog.Info("submission deleted", "id", id)
	if r.Header.Get("HX-Request") == "true" {
		if fromList(r) {
			w.Header().Set("HX-Trigger", "submission-updated")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("HX-Redirect", "/")
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// submissionNotYet answers the actions whose backend lands later (rescan in
// 5.4, retry in 2.9) with one honest sentence instead of a 404.
func (s *Server) submissionNotYet(what string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotImplemented)
		s.renderFragmentTo(w, "notice", map[string]any{
			"Kind": "error",
			"Text": what + " is not available in this build yet; it arrives with the parser pipeline.",
		})
	}
}

// notFound and fail render one sentence for pages and fragments alike.
func (s *Server) notFound(w http.ResponseWriter, sentence string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	s.renderFragmentTo(w, "notice", map[string]any{"Kind": "error", "Text": sentence})
}

func (s *Server) fail(w http.ResponseWriter, sentence string, err error) {
	slog.Error(sentence, "err", err)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	s.renderFragmentTo(w, "notice", map[string]any{"Kind": "error", "Text": sentence})
}

// logRow is one log of a submission that was a zip of several (2i.7):
// its place in log.txt, or the earlier submission that already held it
// (2.11).
type logRow struct {
	N           int
	Name        string
	LineStart   int64
	LineEnd     int64
	DuplicateOf string
}

// threadOption is one choice of the viewer's Thread filter.
type threadOption struct {
	Value string // the sidecar's thread id, what the lines API filters on
	Label string
}

// threadFilterValue is the thread= value that selects a THREADS row's
// entries. The main thread is written "main" on its log lines (Android's
// LOGGER, an iOS main-app file), which the sidecar keys as
// parse.MainThreadID, not as its tid; every other thread goes by its id
// (8.15).
func threadFilterValue(tid int64, name string) string {
	if name == "main" || uint32(tid)&(1<<31) != 0 {
		// a named process (iOS: main, NSE, SAE) goes by its name — the
		// sidecar keys it by parse.ThreadID's hash of that name, and the
		// filter hashes it the same way — so the URL reads ?thread=NSE,
		// not a number nobody can read (task 9.10, N18)
		return name
	}
	return fmt.Sprint(tid)
}

// threadRank orders the Thread filter's options: main first, then the
// iOS processes in the anatomy's order (NSE, SAE), then any other named
// thread; numbered threads keep their tid order after them.
func threadRank(o threadOption) int {
	switch o.Value {
	case "main":
		return 0
	case "NSE":
		return 1
	case "SAE":
		return 2
	}
	if _, err := strconv.ParseInt(o.Value, 10, 64); err != nil {
		return 3
	}
	return 4
}
