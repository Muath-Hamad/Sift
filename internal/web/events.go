package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/store"
)

// eventsPageSize is how many events a list renders at a time (task 8.19).
// An error-dense log carries tens of thousands; the Events tab and the
// docked panel show this many and offer the next page on request.
const eventsPageSize = 200

// maxDismissNote caps the note the admin can attach to a dismissal. It is
// a reminder to a future reader, not a document.
const maxDismissNote = 200

// eventsView feeds the "events-list" fragment: the Events tab of the
// submission page, and the same list returned on its own after a toggle.
// It also feeds the docked panel beside the viewer, always in the default
// view. Events is one page of the list; the counts cover all of it.
type eventsView struct {
	Admin  bool   // the request is the admin's: Dismiss and Restore buttons
	ID     string // submission id
	Events []store.Event
	Counts store.EventCounts

	// Total is how many events the list holds across all its pages; Next
	// is the cursor of the page after this one, empty on the last.
	Total int
	Next  string

	tally store.EventTally // what the counts were derived from

	ShowDismissed bool
	ShowMuted     bool

	// ShownDismissed and ShownMuted count what a toggle revealed, so the
	// foot can offer to hide it again.
	ShownDismissed int
	ShownMuted     int

	// DefaultCount is the number of events this submission shows with no
	// toggles on — what the tab strip counts (§7.3).
	DefaultCount int

	// Query carries the toggles onto the row actions, so a dismiss made
	// while dismissed events are on screen comes back with them still on.
	Query string

	// OOB asks the fragment to refresh the tab strip's count as well.
	// Only responses to htmx set it; the first page render does not.
	OOB bool

	// File is the log of several the docked panel lists, Log N as the
	// viewer's tabs number them (13.2); 0 lists every log's events.
	File int
}

// MoreURL fetches the Events tab's next page under the same toggles.
func (v eventsView) MoreURL() string {
	q := url.Values{"after": {v.Next}}
	if v.ShowDismissed {
		q.Set("show_dismissed", "1")
	}
	if v.ShowMuted {
		q.Set("show_muted", "1")
	}
	return "/submissions/" + v.ID + "/events?" + q.Encode()
}

// PanelMoreURL fetches the docked panel's next page, of the same log.
func (v eventsView) PanelMoreURL() string {
	q := url.Values{"after": {v.Next}}
	if v.File > 0 {
		q.Set("file", strconv.Itoa(v.File))
	}
	return "/submissions/" + v.ID + "/events/panel?" + q.Encode()
}

// formatCursor and parseCursor carry a store.EventCursor in a query
// string as "line:id".
func formatCursor(c store.EventCursor) string { return fmt.Sprintf("%d:%d", c.Line, c.ID) }

func parseCursor(s string) (store.EventCursor, bool) {
	line, id, ok := strings.Cut(s, ":")
	if !ok {
		return store.EventCursor{}, false
	}
	l, err1 := strconv.ParseInt(line, 10, 64)
	i, err2 := strconv.ParseInt(id, 10, 64)
	if err1 != nil || err2 != nil || l < 0 || i < 0 {
		return store.EventCursor{}, false
	}
	return store.EventCursor{Line: l, ID: i}, true
}

// EventsURL is this list's own URL with the two toggles set as given —
// what the "Show" and "Hide" links in the foot point at.
func (v eventsView) EventsURL(showDismissed, showMuted bool) string {
	return "/submissions/" + v.ID + "/events" + eventsQuery(showDismissed, showMuted)
}

func eventsQuery(showDismissed, showMuted bool) string {
	q := url.Values{}
	if showDismissed {
		q.Set("show_dismissed", "1")
	}
	if showMuted {
		q.Set("show_muted", "1")
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// eventFilter reads the two toggles out of a query string.
func eventFilter(q url.Values) store.EventFilter {
	return store.EventFilter{
		ShowDismissed: q.Get("show_dismissed") == "1",
		ShowMuted:     q.Get("show_muted") == "1",
	}
}

// eventsCounts fills everything a list says about itself, without its
// rows: one aggregate read, however many events there are.
func (s *Server) eventsCounts(ctx context.Context, id string, f store.EventFilter) (eventsView, error) {
	tally, err := s.deps.DB.EventTallyLines(ctx, id, f.FromLine, f.ToLine)
	if err != nil {
		return eventsView{}, err
	}
	v := eventsView{
		Admin:         auth.IsAdmin(ctx),
		ID:            id,
		Counts:        tally.Hidden(f),
		Total:         tally.Listed(f),
		DefaultCount:  tally.Plain,
		ShowDismissed: f.ShowDismissed,
		ShowMuted:     f.ShowMuted,
		Query:         eventsQuery(f.ShowDismissed, f.ShowMuted),
		tally:         tally,
	}
	v.ShownDismissed, v.ShownMuted = tally.Shown(f)
	return v, nil
}

// eventsPage fills v.Events with the page after the cursor and sets
// v.Next when another page follows.
func (s *Server) eventsPage(ctx context.Context, v *eventsView, f store.EventFilter, after store.EventCursor) error {
	evs, err := s.deps.DB.EventsPage(ctx, v.ID, f, after, eventsPageSize+1)
	if err != nil {
		return err
	}
	v.Next = ""
	if len(evs) > eventsPageSize {
		evs = evs[:eventsPageSize]
		v.Next = formatCursor(evs[len(evs)-1].After())
	}
	v.Events = evs
	return nil
}

// eventsView loads one submission's counts and first page of events
// under f.
func (s *Server) eventsView(ctx context.Context, id string, f store.EventFilter) (eventsView, error) {
	v, err := s.eventsCounts(ctx, id, f)
	if err != nil {
		return eventsView{}, err
	}
	if err := s.eventsPage(ctx, &v, f, store.EventCursor{}); err != nil {
		return eventsView{}, err
	}
	return v, nil
}

// events renders GET /submissions/{id}/events?show_dismissed&show_muted.
// With after=line:id it answers only the next page of rows, which "Show
// more" puts in place of itself.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.submissionExists(w, r, id) {
		return
	}
	f := eventFilter(r.URL.Query())
	if a := r.URL.Query().Get("after"); a != "" {
		s.renderMore(w, r, id, f, 0, a, "event-rows")
		return
	}
	v, err := s.eventsView(r.Context(), id, f)
	if err != nil {
		s.fail(w, "Could not load this submission's events.", err)
		return
	}
	v.OOB = true
	s.renderFragment(w, "events-list", v)
}

// eventsPanel renders GET /submissions/{id}/events/panel?file=N, the
// docked panel (default view only) listing Log N's events, or every log's
// without one: the viewer asks for it when a file tab opens (13.2). With
// after=line:id it answers only the next page of rows.
func (s *Server) eventsPanel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.submissionExists(w, r, id) {
		return
	}
	q := r.URL.Query()
	from, to, err := s.fileLines(r, id, q)
	if err != nil {
		s.fail(w, "Could not load the report's logs.", err)
		return
	}
	f := store.EventFilter{FromLine: int64(from), ToLine: int64(to)}
	file := 0
	if to > 0 {
		file = intParam(q.Get("file"), 0)
	}
	if q.Has("after") {
		s.renderMore(w, r, id, f, file, q.Get("after"), "events-panel-rows")
		return
	}
	v, err := s.eventsView(r.Context(), id, f)
	if err != nil {
		s.fail(w, "Could not load this submission's events.", err)
		return
	}
	v.File = file
	s.renderFragment(w, "events-panel", v)
}

// renderMore answers a "Show more": the page of rows after the cursor.
func (s *Server) renderMore(w http.ResponseWriter, r *http.Request, id string, f store.EventFilter, file int, after, fragment string) {
	cur, ok := parseCursor(after)
	if !ok {
		s.badRequest(w, "The page to show next is not one this list gave out.")
		return
	}
	v := eventsView{
		Admin: auth.IsAdmin(r.Context()), ID: id,
		ShowDismissed: f.ShowDismissed, ShowMuted: f.ShowMuted,
		Query: eventsQuery(f.ShowDismissed, f.ShowMuted),
		File:  file,
	}
	if err := s.eventsPage(r.Context(), &v, f, cur); err != nil {
		s.fail(w, "Could not load this submission's events.", err)
		return
	}
	s.renderFragment(w, fragment, v)
}

// submissionExists answers 404 or 500 itself and reports false when the
// submission cannot be shown.
func (s *Server) submissionExists(w http.ResponseWriter, r *http.Request, id string) bool {
	_, err := s.deps.DB.GetSubmission(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, "There is no submission with that id.")
	case err != nil:
		s.fail(w, "Could not load the submission.", err)
	default:
		return true
	}
	return false
}

func (s *Server) badRequest(w http.ResponseWriter, sentence string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	s.renderFragmentTo(w, "notice", map[string]any{"Kind": "error", "Text": sentence})
}

// eventDismiss and eventUndismiss are the two halves of §8.5's reversible
// dismissal. Neither deletes anything; both answer with the refreshed
// list for the view the admin was looking at.
func (s *Server) eventDismiss(w http.ResponseWriter, r *http.Request) {
	s.setEventDismissed(w, r, true)
}

func (s *Server) eventUndismiss(w http.ResponseWriter, r *http.Request) {
	s.setEventDismissed(w, r, false)
}

func (s *Server) setEventDismissed(w http.ResponseWriter, r *http.Request, dismissed bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.notFound(w, "There is no event with that id.")
		return
	}
	ctx := r.Context()
	var sub string
	if dismissed {
		sub, err = s.deps.DB.DismissEvent(ctx, id, clipNote(r.FormValue("note")))
	} else {
		sub, err = s.deps.DB.UndismissEvent(ctx, id)
	}
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, "There is no event with that id.")
		return
	}
	if err != nil {
		if dismissed {
			s.fail(w, "Could not dismiss the event.", err)
		} else {
			s.fail(w, "Could not restore the event.", err)
		}
		return
	}
	// The answer replaces only the row the button sat in, so a dismissal on
	// the fifth page leaves the four above it where they are (8.19): the
	// row again when the admin's view still shows it, nothing when it does
	// not, and the counts around the list out of band.
	f := eventFilter(r.URL.Query())
	ev, err := s.deps.DB.EventByID(ctx, id)
	if err == nil {
		var v eventsView
		if v, err = s.eventsCounts(ctx, sub, f); err == nil {
			s.answerRow(w, v, f, ev)
			return
		}
	}
	s.fail(w, "The event was updated, but its list could not be reloaded.", err)
}

// eventRowUpdate feeds the "event-row-update" fragment.
type eventRowUpdate struct {
	View eventsView
	Row  *store.Event // nil: the view no longer shows the event
}

func (s *Server) answerRow(w http.ResponseWriter, v eventsView, f store.EventFilter, ev store.Event) {
	// The viewer's gutter and its docked panel show the default view, which
	// is not necessarily the one being rendered here, so the trigger carries
	// the default view's numbers for submission.js to apply (§13).
	def := v.tally.Hidden(store.EventFilter{})
	w.Header().Set("HX-Trigger", submissionUpdated(ev, v.DefaultCount, def))
	if v.Total == 0 {
		// the last row left the list: the whole list says so instead
		w.Header().Set("HX-Retarget", "#events-tab")
		w.Header().Set("HX-Reswap", "outerHTML")
		v.OOB = true
		s.renderFragment(w, "events-list", v)
		return
	}
	u := eventRowUpdate{View: v}
	if (!ev.Dismissed || f.ShowDismissed) && (!ev.Muted || f.ShowMuted) {
		u.Row = &ev
	}
	s.renderFragment(w, "event-row-update", u)
}

// submissionUpdated is the HX-Trigger header value: the event name htmx
// dispatches, the event that changed and whether the default view now
// shows it, and that view's numbers. It names one event, not the list: a
// list of every shown id grew with the log and did not fit in a header.
func submissionUpdated(ev store.Event, defaultCount int, hidden store.EventCounts) string {
	body, err := json.Marshal(map[string]any{"submission-updated": map[string]any{
		"event":            ev.ID,
		"shown":            !ev.Dismissed && !ev.Muted,
		"default_count":    defaultCount,
		"hidden_dismissed": hidden.HiddenDismissed,
		"hidden_muted":     hidden.HiddenMuted,
	}})
	if err != nil {
		return "submission-updated"
	}
	return string(body)
}

// clipNote trims a dismissal note and cuts it to maxDismissNote runes.
func clipNote(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxDismissNote {
		return s
	}
	return strings.TrimSpace(string(r[:maxDismissNote]))
}

// apiNextEvent answers GET /api/submissions/{id}/events/next?section=
// logger|logcat&line=N&dir=1|-1 with {"line": L}: the first line of the
// nearest event the default view shows after (or before) line N, wrapping
// round, or 0 when the stream has none. It is what ] and [ ask, so the
// viewer never needs every event of the log in hand (task 8.19). With
// file=N it steps through Log N's events alone (13.2).
func (s *Server) apiNextEvent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.deps.DB.GetSubmission(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "There is no submission with that id.")
		return
	} else if err != nil {
		s.apiFail(w, "Could not load the submission.", err)
		return
	}
	q := r.URL.Query()
	section, ok := sectionParam(q.Get("section"))
	if !ok {
		apiError(w, http.StatusBadRequest, "The section must be logger or logcat.")
		return
	}
	dir := 1
	if q.Get("dir") == "-1" {
		dir = -1
	}
	from, to, err := s.fileLines(r, id, q)
	if err != nil {
		s.apiFail(w, "Could not load the report's logs.", err)
		return
	}
	line, _, err := s.deps.DB.NextEventLine(r.Context(), id, int(section), int64(intParam(q.Get("line"), 0)), dir, int64(from), int64(to))
	if err != nil {
		s.apiFail(w, "Could not look up the next event.", err)
		return
	}
	writeJSON(w, map[string]int64{"line": line})
}
