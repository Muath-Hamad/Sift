package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/store"
)

// reviewBox feeds the review-box fragment (task 11.5): a report's review,
// who has opened it, and what this reader may do about it.
type reviewBox struct {
	ID        string
	CanReview bool // a signed-in reader: the admin or a viewer (11.6)
	Named     bool // the session carries a name
	Review    *store.Review
	Views     []store.View
	Error     string
}

// maxNote is the longest review note kept, in characters.
const maxNote = 200

func (s *Server) reviewBoxFor(ctx context.Context, id string) (reviewBox, error) {
	b := reviewBox{ID: id, CanReview: auth.IsAdmin(ctx) || auth.IsViewer(ctx), Named: auth.NameOf(ctx) != ""}
	var err error
	if b.Review, err = s.deps.DB.ReviewFor(ctx, id); err != nil {
		return b, err
	}
	b.Views, err = s.deps.DB.ViewsFor(ctx, id)
	return b, err
}

// recordView notes that the reader opened the report, when the reader has
// a name; a failure costs only the note.
func (s *Server) recordView(ctx context.Context, id string) {
	name := auth.NameOf(ctx)
	if name == "" {
		return
	}
	if err := s.deps.DB.RecordView(ctx, id, name, time.Now().UnixMilli()); err != nil {
		slog.Warn("could not note the view", "id", id, "err", err)
	}
}

// reviewPost answers POST /submissions/{id}/review: state=reviewing,
// reviewed (with an optional note) or none, under the session's name — or
// the name the form carries when the session has none yet.
func (s *Server) reviewPost(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := s.deps.DB.GetSubmission(ctx, id); errors.Is(err, store.ErrNotFound) {
		http.Error(w, "There is no submission with that id.", http.StatusNotFound)
		return
	} else if err != nil {
		s.fail(w, "Could not load the submission.", err)
		return
	}
	state := r.FormValue("state")
	if state != store.ReviewReviewing && state != store.ReviewReviewed && state != "none" {
		http.Error(w, "A review is started, marked reviewed, or taken back.", http.StatusBadRequest)
		return
	}
	name := auth.NameOf(ctx)
	if name == "" {
		n, err := auth.CleanName(r.FormValue("name"))
		if err == nil && n == "" {
			err = errors.New("Give your name first, so others know who reviewed it.")
		}
		if err != nil {
			box, _ := s.reviewBoxFor(ctx, id)
			box.Error = err.Error()
			s.renderFragment(w, "review-box", box)
			return
		}
		if err := s.sessions.SetName(ctx, auth.TokenFromContext(ctx), n); err != nil {
			s.fail(w, "Could not keep the name.", err)
			return
		}
		s.setNameCookie(w, n)
		name = n
		ctx = auth.WithName(ctx, n)
	}
	var err error
	if state == "none" {
		err = s.deps.DB.ClearReview(ctx, id)
	} else {
		err = s.deps.DB.SetReview(ctx, id, state, name, clipRunes(strings.TrimSpace(r.FormValue("note")), maxNote), time.Now().UnixMilli())
	}
	if err != nil {
		s.fail(w, "Could not keep the review.", err)
		return
	}
	slog.Info("review", "id", id, "state", state)
	box, err := s.reviewBoxFor(ctx, id)
	if err != nil {
		s.fail(w, "Could not load the review.", err)
		return
	}
	s.renderFragment(w, "review-box", box)
}
