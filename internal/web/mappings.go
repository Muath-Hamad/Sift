package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The Mappings page (task 13.1): the admin uploads the mapping.txt each
// Android release build wrote, for the app version its logs carry, and
// Sift reads every report with lines of that version with the names in
// the source. The page lists every version the reports carry, so a
// version with reports and no mapping is offered first.
//
//	GET  /mappings          the page
//	GET  /mappings/table    the versions table, polled while retraces run
//	POST /mappings          multipart: _csrf, version, mapping (the file)
//	POST /mappings/delete   version

type mappingsPage struct {
	pageData
	Table mappingsTable
	// Unmapped are the versions the reports carry with no mapping yet,
	// the newest report first; Suggest is the one the form starts on.
	Unmapped []store.AppVersion
	Suggest  string
	// CanUpload is whether the pipeline is wired to retrace with it.
	CanUpload bool
	Notice    *noticeView
}

// mappingsTable is the versions table and whether it is still changing.
type mappingsTable struct {
	Rows []mappingRow
	Busy bool // a retrace is queued or running: the table polls
	CSRF string
}

// mappingRow is one version: its reports and its mapping, if any.
type mappingRow struct {
	Version string
	Reports int
	Mapping *store.Mapping
	// Done, Failed and Pending count the version's reports by how far the
	// current mapping has reached them; Error is the first failure's
	// sentence.
	Done, Failed, Pending int
	Error                 string
}

type noticeView struct {
	Kind, Text string
}

func (s *Server) mappings(w http.ResponseWriter, r *http.Request) {
	p, err := s.mappingsData(r)
	if err != nil {
		s.fail(w, "Could not read the mappings.", err)
		return
	}
	// the redirect after an upload or a delete names the version; an
	// address that names something else says nothing
	q := r.URL.Query()
	if v := q.Get("uploaded"); ingest.ValidVersion(v) {
		p.Notice = &noticeView{Kind: "ok", Text: "The mapping for " + v + " is stored. Reports with " + v + " lines are being translated."}
	}
	if v := q.Get("deleted"); ingest.ValidVersion(v) {
		p.Notice = &noticeView{Kind: "ok", Text: "The mapping for " + v + " is deleted. Its reports read as the log wrote them again."}
	}
	s.renderPage(w, "mappings", p)
}

func (s *Server) mappingsTable(w http.ResponseWriter, r *http.Request) {
	p, err := s.mappingsData(r)
	if err != nil {
		s.fail(w, "Could not read the mappings.", err)
		return
	}
	s.renderFragment(w, "mappings-table", p.Table)
}

func (s *Server) mappingsData(r *http.Request) (*mappingsPage, error) {
	ctx := r.Context()
	csrf := auth.CSRFToken(auth.TokenFromContext(ctx))
	p := &mappingsPage{
		pageData: pageData{Here: here(r), Admin: auth.IsAdmin(ctx), Viewer: auth.IsViewer(ctx), Name: auth.NameOf(ctx),
			Title: pageTitles["mappings"], Nav: "mappings", Version: s.deps.Version, CSRF: csrf},
		CanUpload: s.deps.Pipeline != nil,
	}
	p.Table.CSRF = csrf
	versions, err := s.deps.DB.AndroidVersions(ctx)
	if err != nil {
		return nil, err
	}
	ms, err := s.deps.DB.Mappings(ctx)
	if err != nil {
		return nil, err
	}
	targets, err := s.deps.DB.RetraceTargets(ctx)
	if err != nil {
		return nil, err
	}
	byVersion := map[string]*store.Mapping{}
	for i := range ms {
		byVersion[ms[i].Version] = &ms[i]
	}
	at := map[string]int{}
	for _, v := range versions {
		at[v.Version] = len(p.Table.Rows)
		p.Table.Rows = append(p.Table.Rows, mappingRow{Version: v.Version, Reports: v.Reports, Mapping: byVersion[v.Version]})
		if byVersion[v.Version] == nil {
			p.Unmapped = append(p.Unmapped, v)
		}
	}
	// a mapping uploaded ahead of its reports still has a row, after the
	// versions that have reports
	var ahead []mappingRow
	for i := range ms {
		if _, ok := at[ms[i].Version]; !ok {
			ahead = append(ahead, mappingRow{Version: ms[i].Version, Mapping: &ms[i]})
		}
	}
	sort.SliceStable(ahead, func(i, j int) bool { return ahead[i].Mapping.UploadedAt > ahead[j].Mapping.UploadedAt })
	p.Table.Rows = append(p.Table.Rows, ahead...)

	for _, t := range targets {
		for _, v := range t.Versions {
			m := byVersion[v]
			if m == nil {
				continue
			}
			row := &p.Table.Rows[at[v]]
			mine := v + "@" + m.SHA256
			switch {
			case t.Retrace != nil && keyHas(t.Retrace.Key, mine) && t.Retrace.State == store.RetraceDone:
				row.Done++
			case t.Retrace != nil && keyHas(t.Retrace.Key, mine):
				row.Failed++
				if row.Error == "" {
					row.Error = t.Retrace.Error
				}
			default:
				row.Pending++
			}
		}
	}
	if s.deps.Pipeline != nil {
		st, err := s.deps.Pipeline.Status(ctx)
		if err == nil {
			p.Table.Busy = st.Retracing > 0
		}
	}
	if len(p.Unmapped) > 0 {
		p.Suggest = p.Unmapped[0].Version
	}
	return p, nil
}

// keyHas reports whether a retrace key holds one version@sha part.
func keyHas(key, part string) bool {
	for _, k := range strings.Split(key, ",") {
		if k == part {
			return true
		}
	}
	return false
}

// mappingUpload is POST /mappings. The parts are read in order, as the
// report upload reads them (upload.go): the token and the version come
// before the file in the form, so the file streams straight to disk.
func (s *Server) mappingUpload(w http.ResponseWriter, r *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		s.mappingsRefused(w, r, http.StatusBadRequest, "The upload must be a form with the mapping file in it.", "")
		return
	}
	verified := r.Header.Get("HX-Request") == "true"
	want := auth.CSRFToken(auth.TokenFromContext(r.Context()))
	version := ""
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.mappingsRefused(w, r, http.StatusBadRequest, "The upload could not be read to the end. Try again.", version)
			return
		}
		if part.FileName() == "" {
			b, _ := io.ReadAll(io.LimitReader(part, 256))
			switch part.FormName() {
			case "_csrf":
				verified = verified || string(b) == want
			case "version":
				version = strings.TrimSpace(string(b))
			}
			part.Close()
			continue
		}
		if !verified {
			part.Close()
			http.Error(w, "The form token is missing or stale; reload the page and try again.", http.StatusForbidden)
			return
		}
		if part.FormName() != "mapping" {
			part.Close()
			continue
		}
		name := part.FileName()
		if version == "" {
			version = s.guessVersion(r.Context(), name)
		}
		m, err := s.deps.Pipeline.ReceiveMapping(context.WithoutCancel(r.Context()), version, name, part, auth.NameOf(r.Context()))
		part.Close()
		if err != nil {
			slog.Info("mapping refused", "version", version, "name", name, "reason", err.Error(), "err", ingest.Cause(err))
			s.mappingsRefused(w, r, http.StatusUnprocessableEntity, err.Error(), version)
			return
		}
		http.Redirect(w, r, "/mappings?uploaded="+url.QueryEscape(m.Version), http.StatusSeeOther)
		return
	}
	s.mappingsRefused(w, r, http.StatusBadRequest, "Choose the mapping file to upload.", version)
}

// guessVersion picks a version for an upload that named none: the one
// the file's name carries ("mapping-5.24.7.40.txt"), the longest such
// when several match, preferring a version that has no mapping yet.
func (s *Server) guessVersion(ctx context.Context, name string) string {
	vs, err := s.deps.DB.AndroidVersions(ctx)
	if err != nil {
		return ""
	}
	ms, _ := s.deps.DB.Mappings(ctx)
	mapped := map[string]bool{}
	for _, m := range ms {
		mapped[m.Version] = true
	}
	best, bestFree := "", false
	for _, v := range vs {
		if !strings.Contains(name, v.Version) {
			continue
		}
		free := !mapped[v.Version]
		if best == "" || free && !bestFree || free == bestFree && len(v.Version) > len(best) {
			best, bestFree = v.Version, free
		}
	}
	return best
}

// mappingsRefused shows the page again with the sentence that says why.
func (s *Server) mappingsRefused(w http.ResponseWriter, r *http.Request, status int, sentence, version string) {
	p, err := s.mappingsData(r)
	if err != nil {
		s.fail(w, "Could not read the mappings.", err)
		return
	}
	p.Notice = &noticeView{Kind: "error", Text: sentence}
	if version != "" {
		p.Suggest = version
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.pages["mappings"].ExecuteTemplate(w, "layout", p); err != nil {
		slog.Error("render", "page", "mappings", "err", err)
	}
}

// mappingDelete is POST /mappings/delete.
func (s *Server) mappingDelete(w http.ResponseWriter, r *http.Request) {
	version := strings.TrimSpace(r.PostFormValue("version"))
	err := s.deps.Pipeline.DeleteMapping(r.Context(), version)
	if errors.Is(err, store.ErrNotFound) {
		s.mappingsRefused(w, r, http.StatusNotFound, "There is no mapping for "+version+".", "")
		return
	}
	if err != nil {
		s.fail(w, "Could not delete the mapping.", err)
		return
	}
	http.Redirect(w, r, "/mappings?deleted="+url.QueryEscape(version), http.StatusSeeOther)
}
