package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The lines API from docs/03-system-architecture.md §10, read straight off
// the sidecar index — never the whole file.
//
//	GET /api/submissions/{id}/lines?section=logger|logcat&offset=0&limit=200
//	    &levels=WE&tags=a,b&thread=25&version=5.24.7&fold=1
//	    &entry=E   (fold=0: only that entry's lines)
//	    &line=N    (the window starting at the entry containing line N;
//	                offset in the response is that entry's filtered position)

type lineItem struct {
	N     int     `json:"n"`
	E     int     `json:"e"`
	Lvl   string  `json:"lvl"`
	Tag   string  `json:"tag"`
	Thr   string  `json:"thr"`
	Ver   string  `json:"ver"`
	TS    string  `json:"ts"`
	TSMs  int64   `json:"ts_ms"`
	Msg   string  `json:"msg"`
	Stack int     `json:"stack"`
	Ev    []int64 `json:"ev"`
	Raw   string  `json:"raw"`
	Frame bool    `json:"frame,omitempty"`
}

type linesResponse struct {
	Total    int        `json:"total"`
	Matched  int        `json:"matched"`
	Offset   int        `json:"offset"`
	Lines    []lineItem `json:"lines"`
	Tags     []string   `json:"tags,omitempty"`
	Versions []string   `json:"versions,omitempty"`
}

const (
	defaultLimit = 200
	maxLimit     = 1000
)

func (s *Server) apiLines(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sub, err := s.deps.DB.GetSubmission(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "There is no submission with that id.")
		return
	}
	if err != nil {
		s.apiFail(w, "Could not load the submission.", err)
		return
	}
	if sub.ParseStatus != "ready" {
		apiError(w, http.StatusConflict, "The submission is not parsed yet; its status is "+sub.ParseStatus+".")
		return
	}

	q := r.URL.Query()
	section, ok := sectionParam(q.Get("section"))
	if !ok {
		apiError(w, http.StatusBadRequest, "The section must be logger or logcat.")
		return
	}
	f := filterFromQuery(q, section)
	limit := intParam(q.Get("limit"), defaultLimit)
	if limit < 1 {
		limit = 1
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	offset := intParam(q.Get("offset"), 0)
	if offset < 0 {
		offset = 0
	}
	fold := q.Get("fold") != "0"

	dir, err := s.deps.Files.SubmissionDir(id)
	if err != nil {
		apiError(w, http.StatusNotFound, "There is no submission with that id.")
		return
	}
	ix, err := s.openIndex(r, id, dir)
	if err != nil {
		s.apiFail(w, "Could not open the log index.", err)
		return
	}
	logf, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		apiError(w, http.StatusNotFound, "The log file for this submission is not on disk.")
		return
	}
	defer logf.Close()

	split := s.deps.Pipeline.Registry.Split(parse.Platform(sub.Platform))
	events := s.eventsByLine(r, id, int(f.Section))
	names := s.threadNames(r, id)

	resp := linesResponse{Lines: []lineItem{}}
	_, resp.Total = ix.Window(files.Filter{Section: f.Section}, 0, 0)

	// one entry, unfolded
	if e := q.Get("entry"); e != "" {
		ei := intParam(e, -1)
		rec, ok := ix.Entry(ei)
		if !ok {
			apiError(w, http.StatusNotFound, "There is no entry with that index.")
			return
		}
		items, err := s.entryItems(ix, logf, split, events, names, ei, rec, false)
		if err != nil {
			s.apiFail(w, "Could not read the log.", err)
			return
		}
		resp.Matched, resp.Offset, resp.Lines = 1, 0, items
		writeJSON(w, resp)
		return
	}

	if ln := q.Get("line"); ln != "" {
		n := intParam(ln, -1)
		_, pos, ok := ix.Locate(f, n)
		if !ok {
			apiError(w, http.StatusNotFound, "That line is not in this stream.")
			return
		}
		offset = pos
	}

	indices, matched := ix.Window(f, offset, limit)
	resp.Matched, resp.Offset = matched, offset
	for _, i := range indices {
		rec, _ := ix.Entry(i)
		items, err := s.entryItems(ix, logf, split, events, names, i, rec, fold)
		if err != nil {
			s.apiFail(w, "Could not read the log.", err)
			return
		}
		resp.Lines = append(resp.Lines, items...)
	}
	if offset == 0 && q.Get("line") == "" {
		resp.Tags = nonEmpty(ix.Tags())
		resp.Versions = nonEmpty(ix.Versions())
	}
	writeJSON(w, resp)
}

// threadNames is the submission's thread table keyed the way the sidecar
// keys entries. A platform whose lines carry no thread of their own — iOS
// names the process per file (task 2i.7) — gets the name from the entry
// record instead of the line.
func (s *Server) threadNames(r *http.Request, id string) map[uint32]string {
	threads, err := s.deps.DB.ThreadsFor(r.Context(), id)
	if err != nil || len(threads) == 0 {
		return nil
	}
	m := make(map[uint32]string, len(threads))
	for _, t := range threads {
		m[uint32(t.TID)] = t.Name
	}
	return m
}

// entryItems renders one entry: its first line only (fold) or every line.
func (s *Server) entryItems(ix *files.Index, logf *os.File, split func(parse.Section, string) parse.LineParts, events map[int][]int64, names map[uint32]string, i int, rec files.EntryRec, fold bool) ([]lineItem, error) {
	recs := ix.EntryLines(i)
	if fold && len(recs) > 1 {
		recs = recs[:1]
	}
	raws, err := files.ReadLines(logf, recs)
	if err != nil {
		return nil, err
	}
	section := parse.Section(rec.Section)
	items := make([]lineItem, 0, len(raws))
	for k, raw := range raws {
		n := int(rec.LineStart) + k
		parts := split(section, raw)
		it := lineItem{
			N:    n,
			E:    i,
			Lvl:  parse.Level(rec.Level).String(),
			Tag:  parts.Tag,
			Thr:  parts.Thread,
			Ver:  ix.Version(rec.VersionID),
			TS:   parts.TS,
			TSMs: rec.TSMs,
			Msg:  parts.Msg,
			Raw:  raw,
			Ev:   events[n],
		}
		if it.Ev == nil {
			it.Ev = []int64{}
		}
		if parts.Marker {
			it.Lvl = "M"
		}
		if k == 0 {
			if it.Thr == "" {
				it.Thr = names[rec.ThreadID]
			}
			if fold {
				it.Stack = int(rec.LineCount) - 1
			}
		} else {
			it.Frame = true
			if !parts.OK {
				it.Tag, it.Thr, it.TS = "", "", ""
			}
		}
		items = append(items, it)
	}
	return items, nil
}

// openIndex loads the sidecar, rebuilding it from log.txt when it is
// missing or corrupt (§17).
func (s *Server) openIndex(r *http.Request, id, dir string) (*files.Index, error) {
	p := filepath.Join(dir, "log.idx")
	ix, err := files.OpenIndex(p)
	if err == nil {
		return ix, nil
	}
	if !errors.Is(err, files.ErrBadIndex) {
		return nil, err
	}
	slog.Warn("sidecar index missing or corrupt; rebuilding", "id", id)
	if err := s.deps.Pipeline.RebuildIndex(r.Context(), id); err != nil {
		return nil, fmt.Errorf("rebuild index: %w", err)
	}
	return files.OpenIndex(p)
}

// eventsByLine maps every line covered by an event this section shows by
// default — not dismissed, not on a muted signature — to the event ids,
// for the gutter.
func (s *Server) eventsByLine(r *http.Request, id string, section int) map[int][]int64 {
	evs, _, err := s.deps.DB.EventsFor(r.Context(), id, store.EventFilter{})
	if err != nil {
		slog.Warn("events for lines api", "id", id, "err", err)
		return nil
	}
	m := map[int][]int64{}
	for _, e := range evs {
		if e.Section != section {
			continue
		}
		for n := e.LineStart; n <= e.LineEnd && n < e.LineStart+10_000; n++ {
			m[int(n)] = append(m[int(n)], e.ID)
		}
	}
	return m
}

func nonEmpty(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func intParam(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func apiError(w http.ResponseWriter, status int, sentence string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": sentence})
}

func (s *Server) apiFail(w http.ResponseWriter, sentence string, err error) {
	slog.Error(sentence, "err", err)
	apiError(w, http.StatusInternalServerError, sentence)
}

// timed wraps a handler with a debug log of its duration, for the §17
// budgets.
func timed(name string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h(w, r)
		slog.Debug(name, "took", time.Since(start).Round(time.Microsecond), "url", r.URL.RequestURI())
	}
}

// apiThreads answers §10's hover map: thread id → name.
func (s *Server) apiThreads(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.deps.DB.GetSubmission(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "There is no submission with that id.")
		return
	} else if err != nil {
		s.apiFail(w, "Could not load the submission.", err)
		return
	}
	threads, err := s.deps.DB.ThreadsFor(r.Context(), id)
	if err != nil {
		s.apiFail(w, "Could not load the threads.", err)
		return
	}
	m := make(map[string]string, len(threads))
	for _, t := range threads {
		m[fmt.Sprint(t.TID)] = t.Name
	}
	writeJSON(w, m)
}
