package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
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

	Sections []sectionView
	Jobs     []store.Job
	JobDeps  []string // "JOB::a → JOB::b"
	Metrics  []store.Metric
	Warnings []store.Warning

	// Events is what the viewer's gutter and docked panel show: never a
	// dismissed event, never one on a muted signature (§8.5). EventsTab
	// is the same list under the tab's own toggles, which may reveal them.
	Events    []store.Event
	Counts    store.EventCounts
	Tab       string // initial tab
	EventsTab eventsView

	// Data blocks for viewer.js: thread id → name, and events for the gutter.
	Threads       map[string]string
	ThreadOptions []threadOption // the Thread filter's choices; none hides the filter (task 4.5)
	Logs          []logRow       // only when the upload held several logs
	EventsJSON    []eventJSON
	MetricEvents  int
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

type eventJSON struct {
	ID        int64  `json:"id"`
	LineStart int64  `json:"line_start"`
	LineEnd   int64  `json:"line_end"`
	Section   int    `json:"section"`
	Severity  string `json:"severity"`
	Kind      string `json:"kind"`
	Summary   string `json:"summary"`
	Rule      string `json:"rule,omitempty"`
	Dismissed bool   `json:"dismissed"`
}

var validTabs = map[string]bool{"log": true, "logcat": true, "events": true, "sections": true, "jobs": true, "metrics": true}

// submission renders GET /submissions/{id}.
func (s *Server) submission(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sub, err := s.deps.DB.GetSubmission(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, "There is no submission with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not load the submission.", err)
		return
	}

	p := submissionPage{
		pageData: pageData{Admin: auth.IsAdmin(r.Context()), Viewer: auth.IsViewer(r.Context()),
			Title:   heading(sub),
			Nav:     "submissions",
			Version: s.deps.Version,
			CSRF:    auth.CSRFToken(auth.TokenFromContext(r.Context())),
			Fixed:   sub.ParseStatus == "ready",
		},
		S:          sub,
		Heading:    heading(sub),
		HasLogcat:  sub.Platform == "android" && !hasFlag(sub.Flags, "logcat_missing"),
		HasJobs:    sub.Platform == "android",
		HasMetrics: sub.Platform == "android",
		Tab:        "log",
	}
	if t := r.URL.Query().Get("tab"); validTabs[t] && (t != "logcat" || p.HasLogcat) && (t != "jobs" || p.HasJobs) && (t != "metrics" || p.HasMetrics) {
		p.Tab = t
	}

	if sub.ParseStatus == "ready" {
		ctx := r.Context()
		if err := s.loadChildren(ctx, &p); err != nil {
			s.fail(w, "Could not load the submission's details.", err)
			return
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
	if p.Events, p.Counts, err = db.EventsFor(ctx, id, store.EventFilter{}); err != nil {
		return err
	}
	p.EventsTab = eventsView{
		Admin: auth.IsAdmin(ctx),
		ID:    id, Events: p.Events, Counts: p.Counts, DefaultCount: len(p.Events),
	}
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
	for _, e := range p.Events {
		p.EventsJSON = append(p.EventsJSON, eventJSON{
			ID: e.ID, LineStart: e.LineStart, LineEnd: e.LineEnd, Section: e.Section,
			Severity: e.Severity, Kind: e.Kind, Summary: e.Summary, Rule: e.RuleName, Dismissed: e.Dismissed,
		})
	}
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
	p.Sections = buildSections(secs, kv, len(p.Jobs), len(threads))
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

func heading(s *store.Submission) string {
	parts := []string{}
	dev := strings.TrimSpace(s.Manufacturer + " " + s.Model)
	if dev != "" {
		parts = append(parts, dev)
	}
	if s.OSVersion != "" {
		parts = append(parts, osName(s.Platform)+" "+s.OSVersion)
	}
	if s.AppVersion != "" {
		app := "Signal " + s.AppVersion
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
		s.notFound(w, "There is no submission with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not load the submission.", err)
		return
	}
	dir, err := s.deps.Files.SubmissionDir(id)
	if err != nil {
		s.notFound(w, "There is no submission with that id.")
		return
	}
	f, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		s.notFound(w, "The log file for this submission is not on disk.")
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
	if name == "main" {
		return "main"
	}
	return fmt.Sprint(tid)
}
