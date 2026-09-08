package web

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Muath-Hamad/sift/internal/auth"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/store"
)

// maxDismissNote caps the note the admin can attach to a dismissal. It is
// a reminder to a future reader, not a document.
const maxDismissNote = 200

// eventsView feeds the "events-list" fragment: the Events tab of the
// submission page, and the same list returned on its own after a toggle,
// a dismiss or a restore.
type eventsView struct {
	Admin  bool   // the request is the admin's: Dismiss and Restore buttons
	ID     string // submission id
	Events []store.Event
	Counts store.EventCounts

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

// eventsView loads one submission's events under f and derives everything
// the fragment needs from them.
func (s *Server) eventsView(ctx context.Context, id string, f store.EventFilter) (eventsView, error) {
	evs, counts, err := s.deps.DB.EventsFor(ctx, id, f)
	if err != nil {
		return eventsView{}, err
	}
	v := eventsView{
		Admin:         auth.IsAdmin(ctx),
		ID:            id,
		Events:        evs,
		Counts:        counts,
		ShowDismissed: f.ShowDismissed,
		ShowMuted:     f.ShowMuted,
		Query:         eventsQuery(f.ShowDismissed, f.ShowMuted),
	}
	for _, e := range evs {
		switch {
		case e.Dismissed:
			v.ShownDismissed++
		case e.Muted:
			v.ShownMuted++
		default:
			v.DefaultCount++
		}
	}
	return v, nil
}

// events renders GET /submissions/{id}/events?show_dismissed&show_muted.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.deps.DB.GetSubmission(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, "There is no submission with that id.")
		} else {
			s.fail(w, "Could not load the submission.", err)
		}
		return
	}
	v, err := s.eventsView(r.Context(), id, eventFilter(r.URL.Query()))
	if err != nil {
		s.fail(w, "Could not load this submission's events.", err)
		return
	}
	v.OOB = true
	s.renderFragment(w, "events-list", v)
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
	f := eventFilter(r.URL.Query())
	v, err := s.eventsView(ctx, sub, f)
	if err != nil {
		s.fail(w, "The event was updated, but its list could not be reloaded.", err)
		return
	}
	// The viewer's gutter and its docked panel show the default view, which
	// is not necessarily the one being rendered here, so the trigger carries
	// the default view's numbers for submission.js to apply (§13).
	def := v
	if f != (store.EventFilter{}) {
		if def, err = s.eventsView(ctx, sub, store.EventFilter{}); err != nil {
			s.fail(w, "The event was updated, but its list could not be reloaded.", err)
			return
		}
	}
	v.OOB = true
	w.Header().Set("HX-Trigger", submissionUpdated(def))
	s.renderFragment(w, "events-list", v)
}

// submissionUpdated is the HX-Trigger header value: the event name htmx
// dispatches, plus what the default view now shows.
func submissionUpdated(def eventsView) string {
	shown := make([]int64, 0, len(def.Events))
	for _, e := range def.Events {
		shown = append(shown, e.ID)
	}
	body, err := json.Marshal(map[string]any{"submission-updated": map[string]any{
		"shown":            shown,
		"hidden_dismissed": def.Counts.HiddenDismissed,
		"hidden_muted":     def.Counts.HiddenMuted,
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
