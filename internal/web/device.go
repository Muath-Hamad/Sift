package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// deviceView feeds the device-facts fragment: the report's Device tab
// (task 11.3), what its log says about the phone and the app build.
type deviceView struct {
	Groups []parse.FactGroup
	Error  string // the sentence when the log could not be read
}

// hasDevice is whether the report's platform can read device facts.
func (s *Server) hasDevice(sub *store.Submission) bool {
	if s.deps.Pipeline == nil || s.deps.Pipeline.Registry == nil {
		return false
	}
	_, ok := s.deps.Pipeline.Registry.Device(parse.Platform(sub.Platform))
	return ok
}

// deviceFor reads the device facts from the report's stored log, with its
// platform's reader; a report parsed before the tab existed reads the same.
func (s *Server) deviceFor(_ context.Context, sub *store.Submission) deviceView {
	read, ok := s.deps.Pipeline.Registry.Device(parse.Platform(sub.Platform))
	if !ok {
		return deviceView{Error: "This report's platform says nothing about its device."}
	}
	dir, err := s.deps.Files.SubmissionDir(sub.ID)
	if err != nil {
		return deviceView{Error: "The report's files are missing."}
	}
	f, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		return deviceView{Error: "The log file is missing from disk."}
	}
	defer f.Close()
	d, err := read(f)
	if err != nil {
		return deviceView{Error: "Could not read the log: " + err.Error()}
	}
	return deviceView{Groups: d.Groups}
}

// submissionDevice answers GET /submissions/{id}/device: the Device tab's
// body, fetched when the tab first shows.
func (s *Server) submissionDevice(w http.ResponseWriter, r *http.Request) {
	sub, err := s.deps.DB.GetSubmission(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && (sub.ParseStatus != "ready" || !s.hasDevice(sub))) {
		http.Error(w, "There is no device tab for that submission.", http.StatusNotFound)
		return
	}
	if err != nil {
		s.fail(w, "Could not load the submission.", err)
		return
	}
	s.renderFragment(w, "device-facts", s.deviceFor(r.Context(), sub))
}
