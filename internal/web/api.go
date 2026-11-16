package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
	N     int       `json:"n"`
	E     int       `json:"e"`
	Lvl   string    `json:"lvl"`
	Tag   string    `json:"tag"`
	Thr   string    `json:"thr"`
	Ver   string    `json:"ver"`
	TS    string    `json:"ts"`
	TSMs  int64     `json:"ts_ms"`
	Msg   string    `json:"msg"`
	Stack int       `json:"stack"`
	Ev    []int64   `json:"ev"`
	Dot   *eventDot `json:"dot,omitempty"`
	Raw   string    `json:"raw"`
	Frame bool      `json:"frame,omitempty"`
	Cont  bool      `json:"cont,omitempty"` // the tail of a cut entry (task 9.2)
	// TagName is what the log's stack frames name an obfuscated tag (task
	// 10.3); Tag stays as the line wrote it, for the filter and a copy.
	TagName string `json:"tagName,omitempty"`
	// TagMapped says TagName is the class the build's mapping names, not
	// a guess from the frames (task 13.1); the viewer shows it in place of
	// the letters.
	TagMapped bool `json:"tagMapped,omitempty"`
}

// eventDot is what the viewer's gutter draws for a line: the first event
// the default view shows on it (§8.5).
type eventDot struct {
	ID       int64  `json:"id"`
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
}

type linesResponse struct {
	Total    int        `json:"total"`
	Matched  int        `json:"matched"`
	Offset   int        `json:"offset"`
	Lines    []lineItem `json:"lines"`
	Tags     []string   `json:"tags,omitempty"`
	Versions []string   `json:"versions,omitempty"`
	// Hidden names the request's hide filters (11.4) on the first page
	Hidden []hiddenItem `json:"hidden,omitempty"`
	// Mapped says the lines read with the names in the build's mapping
	// (task 13.1); names=raw asks for them as the log wrote them.
	Mapped bool `json:"mapped,omitempty"`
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
	// one log of several, its tab (13.2): the stream is that log's lines
	if f.FromLine, f.ToLine, err = s.fileLines(r, id, q); err != nil {
		s.apiFail(w, "Could not load the report's logs.", err)
		return
	}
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
	rt := s.openRetrace(id, dir, q.Get("names"))
	if rt != nil {
		defer rt.Close()
	}

	split := s.deps.Pipeline.Registry.Split(parse.Platform(sub.Platform))
	names := s.threadNames(r, id)
	hide := readHideKeys(q)
	si, err := s.applyHide(r, sub, dir, ix, hide, &f)
	if err != nil {
		s.apiFail(w, "Could not read the shapes of the log's lines.", err)
		return
	}

	resp := linesResponse{Lines: []lineItem{}, Mapped: rt != nil}
	_, resp.Total = ix.Window(files.Filter{Section: f.Section, FromLine: f.FromLine, ToLine: f.ToLine}, 0, 0)

	// one entry, unfolded
	if e := q.Get("entry"); e != "" {
		ei := intParam(e, -1)
		rec, ok := ix.Entry(ei)
		if !ok {
			apiError(w, http.StatusNotFound, "There is no entry with that index.")
			return
		}
		events := s.gutterFor(r, id, int(f.Section), []lineSpan{entrySpan(rec, false)})
		items, err := s.entryItems(ix, logf, rt, split, events, names, ei, rec, false)
		if err != nil {
			s.apiFail(w, "Could not read the log.", err)
			return
		}
		resp.Matched, resp.Offset, resp.Lines = 1, 0, items
		s.nameTags(r, id, ix, resp.Lines, rt, sub.AppVersion)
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
	// the gutter needs only the events on the lines this window shows
	spans := make([]lineSpan, 0, len(indices))
	for _, i := range indices {
		rec, _ := ix.Entry(i)
		spans = append(spans, entrySpan(rec, fold))
	}
	events := s.gutterFor(r, id, int(f.Section), spans)
	for _, i := range indices {
		rec, _ := ix.Entry(i)
		items, err := s.entryItems(ix, logf, rt, split, events, names, i, rec, fold)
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
	if (offset == 0 || q.Get("line") != "") && hidesAny(hide, f) {
		resp.Hidden = hiddenItems(ix, logf, split, si, hide, f, names)
	}
	s.nameTags(r, id, ix, resp.Lines, rt, sub.AppVersion)
	writeJSON(w, resp)
}

// nameTags gives each item the name its tag stands for: the class the
// build's mapping names for the item's entry or its line's version (task
// 13.1), else the one the submission's stack frames give it (task 10.3) —
// a reading aid, so when the names cannot be read the lines go out without
// them. A LOGCAT line carries no version and runs the header's, app.
func (s *Server) nameTags(r *http.Request, id string, ix *files.Index, items []lineItem, rt *files.Retrace, app string) {
	names, err := s.deps.DB.TagNamesFor(r.Context(), id)
	if err != nil {
		names = nil
	}
	for i := range items {
		if rt != nil {
			if rec, ok := ix.Entry(items[i].E); ok {
				if n, ok := rt.EntryTag(int(rec.LineStart)); ok {
					items[i].TagName, items[i].TagMapped = n, true
					continue
				}
			}
			v := items[i].Ver
			if v == "" {
				v = app
			}
			if n, ok := rt.Tag(v, items[i].Tag); ok {
				items[i].TagName, items[i].TagMapped = n, true
				continue
			}
		}
		items[i].TagName = names[items[i].Tag]
	}
}

// openRetrace opens a report's retrace sidecar (task 13.1) unless the
// reader asked for the names as the log wrote them (names=raw). A report
// without one, or with one that cannot be read, reads as written.
func (s *Server) openRetrace(id, dir, names string) *files.Retrace {
	if names == "raw" {
		return nil
	}
	rt, err := files.OpenRetrace(filepath.Join(dir, files.RetraceFile))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("retrace sidecar unreadable; the log reads as written", "id", id, "err", err)
		}
		return nil
	}
	return rt
}

// retraced puts the mapped text of each line the sidecar changed in place
// of the raw one; first is the file line of raws[0].
func retraced(rt *files.Retrace, first int, raws []string) error {
	if rt == nil {
		return nil
	}
	for k := range raws {
		t, ok, err := rt.Line(first + k)
		if err != nil {
			return err
		}
		if ok {
			raws[k] = t
		}
	}
	return nil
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

// threadText is a thread id as the entry's own first line would show it:
// "main", the number for a numeric id, or the name for a hashed one (an
// iOS process, parse.ThreadID).
func threadText(id uint32, names map[uint32]string) string {
	switch {
	case id == parse.MainThreadID:
		return "main"
	case id&(1<<31) == 0:
		return strconv.FormatUint(uint64(id), 10)
	}
	return names[id]
}

// entryItems renders one entry: its first line only (fold) or every line.
func (s *Server) entryItems(ix *files.Index, logf *os.File, rt *files.Retrace, split func(parse.Section, string) parse.LineParts, events lineEvents, names map[uint32]string, i int, rec files.EntryRec, fold bool) ([]lineItem, error) {
	recs := ix.EntryLines(i)
	if fold && len(recs) > 1 {
		recs = recs[:1]
	}
	raws, err := files.ReadLines(logf, recs)
	if err != nil {
		return nil, err
	}
	if err := retraced(rt, int(rec.LineStart), raws); err != nil {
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
		}
		events.mark(&it)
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
			if rec.Flags&files.FlagContinued != 0 {
				// the tail of a cut entry: its first line is a continuation
				// line, so the tag, the thread and the time come from the
				// record, written as the head's own line shows them
				it.Cont = true
				if it.Tag == "" {
					it.Tag = ix.Tag(rec.TagID)
				}
				if parts.Thread == "" {
					it.Thr = threadText(rec.ThreadID, names)
				}
				if it.TS == "" && rec.TSMs != 0 {
					it.TS = time.UnixMilli(rec.TSMs).In(time.FixedZone("", int(ix.Header.UTCOffsetMin)*60)).Format("15:04:05.000")
				}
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

// lineSpan is a closed range of file lines.
type lineSpan struct{ From, To int64 }

// entrySpan is the lines of an entry the response shows: its first line
// when folded, all of them when not.
func entrySpan(rec files.EntryRec, fold bool) lineSpan {
	sp := lineSpan{From: int64(rec.LineStart), To: int64(rec.LineStart) + int64(rec.LineCount) - 1}
	if fold || sp.To < sp.From {
		sp.To = sp.From
	}
	return sp
}

// gutterGap is how many lines apart two spans may be and still be read in
// one query. A filtered window's entries can be scattered over the whole
// file; reading each cluster on its own keeps the cost with the lines
// shown instead of with every event in between.
const gutterGap = 256

// mergeSpans sorts spans and joins those less than gutterGap lines apart.
func mergeSpans(spans []lineSpan) []lineSpan {
	if len(spans) == 0 {
		return nil
	}
	sorted := slices.Clone(spans)
	slices.SortFunc(sorted, func(a, b lineSpan) int { return cmp.Compare(a.From, b.From) })
	out := []lineSpan{sorted[0]}
	for _, sp := range sorted[1:] {
		last := &out[len(out)-1]
		if sp.From <= last.To+gutterGap {
			last.To = max(last.To, sp.To)
			continue
		}
		out = append(out, sp)
	}
	return out
}

// lineEvents maps a line to the events the default view shows on it, in
// line order: the gutter's data for one response.
type lineEvents map[int][]store.Event

// mark fills an item's event ids and gutter dot.
func (m lineEvents) mark(it *lineItem) {
	evs := m[it.N]
	it.Ev = make([]int64, 0, len(evs))
	for _, e := range evs {
		it.Ev = append(it.Ev, e.ID)
	}
	if len(evs) > 0 {
		it.Dot = &eventDot{ID: evs[0].ID, Severity: evs[0].Severity, Summary: evs[0].Summary}
	}
}

// gutterFor reads the events that mark the given lines of one stream,
// never a dismissed event and never one on a muted signature (§8.5), with
// one indexed query per cluster of lines. It used to load every event of
// the submission for every window (task 8.19). An event marks at most its
// first store.GutterSpan lines.
func (s *Server) gutterFor(r *http.Request, id string, section int, spans []lineSpan) lineEvents {
	m := lineEvents{}
	seen := map[int64]bool{}
	for _, sp := range mergeSpans(spans) {
		evs, err := s.deps.DB.EventsInLines(r.Context(), id, section, sp.From, sp.To)
		if err != nil {
			slog.Warn("events for lines api", "id", id, "err", err)
			return m
		}
		for _, e := range evs {
			if seen[e.ID] {
				continue // an event across two clusters was marked by the first
			}
			seen[e.ID] = true
			end := min(e.LineEnd, e.LineStart+store.GutterSpan-1)
			for n := e.LineStart; n <= end; n++ {
				m[int(n)] = append(m[int(n)], e)
			}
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
