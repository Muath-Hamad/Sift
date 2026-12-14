package web

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/ingest"
)

// The admin's import from MinIO (task 11.14). A panel on the Submissions
// page starts SIFT_MINIO_COMMAND for a range of days and follows the run.
// Each file the command fetched is read as an upload, so the results are
// the upload's rows.

// importView feeds the import-run fragment.
type importView struct {
	Run     *ingest.ImportRun
	Range   string // the run's days, "Sep 25 – Oct 1", in UTC
	Summary string // "3 added, 1 already here, 1 refused"
	Notice  string // about the request: wrong dates, an import already running
}

// importOn is whether the import is configured.
func (s *Server) importOn() bool { return s.deps.Importer.On() }

// importCommand is the command as the panel and Settings show it.
func (s *Server) importCommand() string { return config.MaskCredentials(s.deps.Config.MinioCommand) }

func (s *Server) importViewOf(run *ingest.ImportRun, notice string) importView {
	v := importView{Run: run, Notice: notice}
	if run == nil {
		return v
	}
	v.Range = chipDates(run.From.UnixMilli(), run.To.UnixMilli())
	added, messages, dup, refused := 0, 0, 0, 0
	for _, rc := range run.Receipts {
		switch {
		case rc.Err != nil:
			refused++
		case rc.Duplicate:
			dup++
		default:
			added++
			if rc.MessageOnly {
				messages++
			}
		}
	}
	v.Summary = strconv.Itoa(added) + " added, "
	if messages > 0 {
		// the reports without a log, kept apart on the list (13.4)
		v.Summary = strconv.Itoa(added) + " added (" + strconv.Itoa(messages) + " message only), "
	}
	v.Summary += strconv.Itoa(dup) + " already here, " + strconv.Itoa(refused) + " refused"
	return v
}

// importStart answers POST /imports: days=1|7|30 for the last days up to
// now, or from and to as dates, whole UTC days with the last included.
func (s *Server) importStart(w http.ResponseWriter, r *http.Request) {
	if !s.importOn() {
		http.Error(w, "The import from MinIO is off: SIFT_MINIO_COMMAND is not set.", http.StatusNotFound)
		return
	}
	from, to, notice := importRange(r, time.Now())
	if notice == "" {
		by := auth.NameOf(r.Context())
		if by == "" {
			by = "the admin"
		}
		if _, err := s.deps.Importer.Start(by, from, to); errors.Is(err, ingest.ErrImportRunning) {
			notice = "An import is already running; it is shown below. Start another when it ends."
		}
	}
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, "/?import=1", http.StatusSeeOther)
		return
	}
	s.renderFragment(w, "import-run", s.importViewOf(s.deps.Importer.Last(), notice))
}

// importLatest answers GET /imports/latest: the last run, which the panel
// polls while it runs. A finished run tells the list to refresh, so the
// reports it added show.
func (s *Server) importLatest(w http.ResponseWriter, r *http.Request) {
	if !s.importOn() {
		http.Error(w, "The import from MinIO is off: SIFT_MINIO_COMMAND is not set.", http.StatusNotFound)
		return
	}
	run := s.deps.Importer.Last()
	if run != nil && !run.Running() {
		w.Header().Set("HX-Trigger", "submission-updated")
	}
	s.renderFragment(w, "import-run", s.importViewOf(run, ""))
}

// importRange reads the request's range; notice is the sentence when it
// cannot.
func importRange(r *http.Request, now time.Time) (from, to time.Time, notice string) {
	if d := r.FormValue("days"); d != "" {
		n, err := strconv.Atoi(d)
		if err != nil || n < 1 || n > 366 {
			return from, to, "Pick one of the ranges offered, or two dates."
		}
		return now.Add(-time.Duration(n) * 24 * time.Hour), now, ""
	}
	a, errA := time.Parse("2006-01-02", r.FormValue("from"))
	b, errB := time.Parse("2006-01-02", r.FormValue("to"))
	switch {
	case errA != nil || errB != nil:
		return from, to, "Give both dates, from and to, or pick one of the ranges."
	case b.Before(a):
		return from, to, "The second date is before the first."
	case a.After(now):
		return from, to, "The first date is in the future: nothing was uploaded then yet."
	case b.Sub(a) > 366*24*time.Hour:
		return from, to, "Import at most a year at a time."
	}
	return a, b.Add(24 * time.Hour), ""
}
