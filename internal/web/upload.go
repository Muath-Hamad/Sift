package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/store"
)

// upload is POST /submissions: multipart, field files[] repeated, each part
// streamed straight into the pipeline (§5.1). It never buffers a file.
//
// CSRF: an htmx request is trusted by its header. A plain form must put
// its _csrf field before any file part, because the parts are consumed in
// order and a file is never read before the token is checked.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		s.notice(w, http.StatusBadRequest, "The upload must be a multipart form with a files[] field.")
		return
	}
	htmx := r.Header.Get("HX-Request") == "true"
	verified := htmx
	want := auth.CSRFToken(auth.TokenFromContext(r.Context()))

	var results []ingest.Receipt
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.notice(w, http.StatusBadRequest, "The upload could not be read to the end.")
			return
		}
		name := part.FormName()
		if part.FileName() == "" {
			if name == "_csrf" {
				b, _ := io.ReadAll(io.LimitReader(part, 256))
				verified = verified || string(b) == want
			}
			part.Close()
			continue
		}
		if !verified {
			part.Close()
			http.Error(w, "The form token is missing or stale; reload the page and try again.", http.StatusForbidden)
			return
		}
		if name != "files[]" && name != "file" && name != "files" {
			part.Close()
			continue
		}
		rc := s.deps.Pipeline.Receive(context.WithoutCancel(r.Context()), part.FileName(), part)
		part.Close()
		results = append(results, rc)
	}

	if len(results) == 0 {
		s.notice(w, http.StatusBadRequest, "No files were included in the upload.")
		return
	}

	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		type item struct {
			Name        string `json:"name"`
			Status      string `json:"status"`
			ID          string `json:"id,omitempty"`
			DuplicateOf string `json:"duplicate_of,omitempty"`
			Error       string `json:"error,omitempty"`
		}
		out := make([]item, 0, len(results))
		for _, rc := range results {
			it := item{Name: rc.Name}
			switch {
			case rc.Err != nil:
				it.Status, it.Error = "rejected", rc.Err.Error()
			case rc.Duplicate:
				it.Status, it.DuplicateOf = "duplicate", rc.DuplicateOf
			default:
				it.Status, it.ID = "queued", rc.ID
			}
			out = append(out, it)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("HX-Trigger", "submission-updated")
		_ = json.NewEncoder(w).Encode(out)
		return
	}

	w.Header().Set("HX-Trigger", "submission-updated")
	if htmx {
		s.renderFragment(w, "upload-results", results)
		return
	}
	// a plain form with one accepted file lands on that submission
	if len(results) == 1 && results[0].ID != "" {
		http.Redirect(w, r, "/submissions/"+results[0].ID, http.StatusSeeOther)
		return
	}
	s.submissionsPage(w, r, results)
}

// retry is POST /submissions/{id}/retry: requeue a failed parse and hand
// back the polling notice.
func (s *Server) retry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.deps.Pipeline.Retry(context.WithoutCancel(r.Context()), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, "There is no submission with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not requeue the submission.", err)
		return
	}
	slog.Info("retry requested", "id", id)
	if r.Header.Get("HX-Request") == "true" {
		s.renderFragment(w, "job-status", map[string]any{"ID": id, "Status": "queued"})
		return
	}
	http.Redirect(w, r, "/submissions/"+id, http.StatusSeeOther)
}

// notice writes one sentence with a status.
func (s *Server) notice(w http.ResponseWriter, status int, sentence string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	s.renderFragmentTo(w, "notice", map[string]any{"Kind": "error", "Text": sentence})
}

// submissionsPage is the home page: the upload form, any upload results,
// and the recent submissions. The filterable list and timeline are 3.1
// and 3.3; this is the bridge that makes uploads reachable until then.
type submissionsPage struct {
	pageData
	Results []ingest.Receipt
	Recent  []store.Submission
}

func (s *Server) submissionsPage(w http.ResponseWriter, r *http.Request, results []ingest.Receipt) {
	recent, err := s.deps.DB.RecentSubmissions(r.Context(), 50)
	if err != nil {
		s.fail(w, "Could not list submissions.", err)
		return
	}
	s.renderPage(w, "submissions", submissionsPage{
		pageData: pageData{Title: "Submissions", Nav: "submissions", Version: s.deps.Version, CSRF: auth.CSRFToken(auth.TokenFromContext(r.Context()))},
		Results:  results,
		Recent:   recent,
	})
}
