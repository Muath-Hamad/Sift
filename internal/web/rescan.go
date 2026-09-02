package web

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/Muath-Hamad/sift/internal/store"
)

// Rescan (§8.4, task 5.4) re-runs analysis on the worker pool; it never
// re-parses. One submission from its page, every parsed submission from
// the rules page. Both answer 202 with a fragment that polls until the
// work is done.

func (s *Server) rescan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	status, _, err := s.deps.DB.SubmissionStatus(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, "There is no submission with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not check the submission's status.", err)
		return
	}
	if status != "ready" {
		s.fragmentStatus(w, http.StatusConflict, "notice", map[string]any{"Kind": "error", "Text": "Only a parsed submission can be rescanned; this one is " + status + "."})
		return
	}
	s.deps.Pipeline.Rescan(id)
	slog.Info("rescan requested", "id", id)
	s.fragmentStatus(w, http.StatusAccepted, "job-status", map[string]any{"ID": id, "Status": "rescanning"})
}

func (s *Server) rescanAll(w http.ResponseWriter, r *http.Request) {
	n, err := s.deps.Pipeline.RescanAll(r.Context())
	if err != nil {
		s.fail(w, "Could not queue the rescan.", err)
		return
	}
	slog.Info("rescan of every submission requested", "count", n)
	s.renderJobs(w, r, http.StatusAccepted)
}

// jobs is the polling fragment for long actions (§10): it keeps polling
// while anything is queued, parsing or rescanning and stops on idle.
func (s *Server) jobs(w http.ResponseWriter, r *http.Request) {
	s.renderJobs(w, r, http.StatusOK)
}

func (s *Server) renderJobs(w http.ResponseWriter, r *http.Request, code int) {
	st, err := s.deps.Pipeline.Status(r.Context())
	if err != nil {
		s.fail(w, "Could not read the job queue.", err)
		return
	}
	s.fragmentStatus(w, code, "jobs", st)
}

// fragmentStatus writes one fragment with an explicit status code.
func (s *Server) fragmentStatus(w http.ResponseWriter, code int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	s.renderFragmentTo(w, name, data)
}
