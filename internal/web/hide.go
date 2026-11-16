package web

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The viewer's "Hide lines like this" (task 11.4). A viewer request may
// carry, beside its filters:
//
//	hide=<key>,<key>      drop every entry of these shapes
//	only=<key>            keep only the entries of this shape
//	xtags=<tag>,<tag>     drop every entry under these tags
//	xthreads=<t>,<t>      drop every entry of these threads (12.2)
//	xversions=<v>,<v>     drop every entry of these versions (12.2)
//
// A shape is the analysis's signature — level, tag and message with ids,
// numbers and times taken out — and its key the first 16 hex characters
// of the signature's hash, which sigs.idx holds per entry. The tags,
// threads and versions are dropped by the index's own filter
// (files.Filter.HideTags, HideThreads, HideVersions); a thread is named
// as the thread= filter takes it.

// hiddenItem names one of the request's hide filters for the viewer's
// chips: a sample of what it hides and how many entries of the stream.
type hiddenItem struct {
	Kind  string `json:"kind"` // "sig", "tag", "thread", "version", or "only"
	Key   string `json:"key"`  // the shape's key, the tag, the thread or the version
	Label string `json:"label"`
	N     int    `json:"n"` // entries of the stream it hides (keeps, for only)
}

// hideKeys is a request's shape filters.
type hideKeys struct {
	Hide map[uint64]bool
	Only map[uint64]bool
}

func (h hideKeys) active() bool { return len(h.Hide) > 0 || len(h.Only) > 0 }

// readHideKeys reads hide= and only=; a key that is not 16 hex digits is
// dropped, as an unknown tag is.
func readHideKeys(q url.Values) hideKeys {
	var h hideKeys
	for _, k := range splitList(q.Get("hide")) {
		if key, ok := parseSigKey(k); ok {
			if h.Hide == nil {
				h.Hide = map[uint64]bool{}
			}
			h.Hide[key] = true
		}
	}
	if key, ok := parseSigKey(strings.TrimSpace(q.Get("only"))); ok {
		h.Only = map[uint64]bool{key: true}
	}
	return h
}

func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func parseSigKey(s string) (uint64, bool) {
	if len(s) != 16 {
		return 0, false
	}
	k, err := strconv.ParseUint(s, 16, 64)
	return k, err == nil
}

func sigKeyText(k uint64) string { return fmt.Sprintf("%016x", k) }

// applyHide narrows f by the request's shape filters, through the
// report's sigs.idx; the tags are already in f. It returns the sidecar
// when one was needed.
func (s *Server) applyHide(r *http.Request, sub *store.Submission, dir string, ix *files.Index, h hideKeys, f *files.Filter) (*files.SigIndex, error) {
	if !h.active() {
		return nil, nil
	}
	si, err := s.sigIndex(r, sub, dir, ix)
	if err != nil {
		return nil, err
	}
	hide := si.Local(h.Hide)
	var only map[uint32]bool
	if len(h.Only) > 0 {
		only = si.Local(h.Only) // a shape this log lacks keeps nothing
	}
	f.Skip = func(i int) bool {
		id := si.IDs[i]
		return (only != nil && !only[id]) || hide[id]
	}
	return si, nil
}

// sigIndex opens the report's sigs.idx, building it from the log when the
// report was analysed before sidecars existed or the file no longer fits
// the index — the way a missing log.idx is rebuilt, and without a rescan,
// which would re-create the report's events.
func (s *Server) sigIndex(r *http.Request, sub *store.Submission, dir string, ix *files.Index) (*files.SigIndex, error) {
	p := filepath.Join(dir, files.SigIndexName)
	si, err := files.OpenSigIndex(p)
	if err == nil && len(si.IDs) == len(ix.Entries()) {
		return si, nil
	}
	if err != nil && !errors.Is(err, files.ErrBadSigIndex) {
		return nil, err
	}
	parser, ok := s.deps.Pipeline.Registry.Parser(parse.Platform(sub.Platform))
	if !ok {
		return nil, fmt.Errorf("no parser is registered for platform %q", sub.Platform)
	}
	logf, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	keys, ids, err := analyze.BuildSigIndex(parser, logf)
	if err != nil {
		return nil, err
	}
	if len(ids) != len(ix.Entries()) {
		return nil, fmt.Errorf("the log has %d entries, its index %d", len(ids), len(ix.Entries()))
	}
	if err := files.WriteSigIndex(p, keys, ids); err != nil {
		slog.Warn("could not keep the signature index", "id", sub.ID, "err", err)
	} else {
		slog.Info("built the signature index", "id", sub.ID, "entries", len(ids))
	}
	return &files.SigIndex{Keys: keys, IDs: ids}, nil
}

// hidesAny says whether a request hides anything (11.4, 12.2).
func hidesAny(h hideKeys, f files.Filter) bool {
	return h.active() || len(f.HideTags) > 0 || len(f.HideThreads) > 0 || len(f.HideVersions) > 0
}

// hiddenItems names the request's hide filters for the viewer's chips,
// counting each over the section's entries; threads names the report's
// threads, for a hidden thread's label.
func hiddenItems(ix *files.Index, logf *os.File, split func(parse.Section, string) parse.LineParts, si *files.SigIndex, h hideKeys, f files.Filter, threads map[uint32]string) []hiddenItem {
	section := f.Section
	var out []hiddenItem
	shape := func(kind string, key uint64) {
		it := hiddenItem{Kind: kind, Key: sigKeyText(key)}
		first := -1
		if si != nil {
			for i, e := range ix.Entries() {
				if parse.Section(e.Section) != section {
					continue
				}
				if k, _ := si.Key(i); k == key {
					if first < 0 {
						first = i
					}
					it.N++
				}
			}
		}
		if first >= 0 {
			it.Label = entryLabel(ix, logf, split, first)
		}
		out = append(out, it)
	}
	for _, k := range sortedKeys(h.Only) {
		shape("only", k)
	}
	for _, k := range sortedKeys(h.Hide) {
		shape("sig", k)
	}
	for _, t := range sortedNames(f.HideTags) {
		it := hiddenItem{Kind: "tag", Key: t, Label: t}
		for _, e := range ix.Entries() {
			if parse.Section(e.Section) == section && ix.Tag(e.TagID) == t {
				it.N++
			}
		}
		out = append(out, it)
	}
	// a thread is labelled as the panel's Thread facet labels it (12.2)
	for _, t := range sortedNames(f.HideThreads) {
		tid := parse.ThreadID(section, t)
		it := hiddenItem{Kind: "thread", Key: t, Label: threadFacet(section, tid, threads).Label}
		if it.Label == "" {
			it.Label = t
		}
		for _, e := range ix.Entries() {
			if parse.Section(e.Section) == section && e.ThreadID == tid {
				it.N++
			}
		}
		out = append(out, it)
	}
	for _, v := range sortedNames(f.HideVersions) {
		it := hiddenItem{Kind: "version", Key: v, Label: v}
		for _, e := range ix.Entries() {
			if parse.Section(e.Section) == section && ix.Version(e.VersionID) == v {
				it.N++
			}
		}
		out = append(out, it)
	}
	return out
}

func sortedNames(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedKeys(m map[uint64]bool) []uint64 {
	out := make([]uint64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// entryLabel is an entry's first line as a chip says it: "tag: message",
// cut to one line.
func entryLabel(ix *files.Index, logf *os.File, split func(parse.Section, string) parse.LineParts, i int) string {
	rec, ok := ix.Entry(i)
	if !ok {
		return ""
	}
	recs := ix.EntryLines(i)
	if len(recs) == 0 {
		return ""
	}
	raws, err := files.ReadLines(logf, recs[:1])
	if err != nil || len(raws) == 0 {
		return ""
	}
	parts := split(parse.Section(rec.Section), raws[0])
	tag := parts.Tag
	if tag == "" {
		tag = ix.Tag(rec.TagID)
	}
	label := parts.Msg
	if tag != "" {
		label = tag + ": " + label
	}
	return clipRunes(label, 90)
}

// likeResponse is what a row's menu offers (task 11.4): the row's shape
// and tag, and how many entries of its stream each would hide; and the
// shape's signature across every report (11.12), when the analysis has
// one for it.
type likeResponse struct {
	Sig     string `json:"sig"`
	Label   string `json:"label"`
	N       int    `json:"n"`
	Tag     string `json:"tag"`
	TagN    int    `json:"tagN"`
	SigID   int64  `json:"sigId,omitempty"`
	Reports int    `json:"reports,omitempty"`
	Lines   int    `json:"lines,omitempty"`
}

// apiLike answers GET /api/submissions/{id}/like?e=<entry>.
func (s *Server) apiLike(w http.ResponseWriter, r *http.Request) {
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
	ei := intParam(r.URL.Query().Get("e"), -1)
	rec, ok := ix.Entry(ei)
	if !ok {
		apiError(w, http.StatusNotFound, "There is no entry with that index.")
		return
	}
	si, err := s.sigIndex(r, sub, dir, ix)
	if err != nil {
		s.apiFail(w, "Could not read the shapes of the log's lines.", err)
		return
	}
	logf, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		apiError(w, http.StatusNotFound, "The log file for this submission is not on disk.")
		return
	}
	defer logf.Close()
	key, _ := si.Key(ei)
	resp := likeResponse{Sig: sigKeyText(key), Tag: ix.Tag(rec.TagID)}
	// in one log of several, the counts are that log's (13.2)
	var scope files.Filter
	if scope.FromLine, scope.ToLine, err = s.fileLines(r, id, r.URL.Query()); err != nil {
		s.apiFail(w, "Could not load the report's logs.", err)
		return
	}
	for i, e := range ix.Entries() {
		if e.Section != rec.Section || !scope.InScope(e) {
			continue
		}
		if k, _ := si.Key(i); k == key {
			resp.N++
		}
		if e.TagID == rec.TagID {
			resp.TagN++
		}
	}
	resp.Label = entryLabel(ix, logf, s.deps.Pipeline.Registry.Split(parse.Platform(sub.Platform)), ei)
	switch ref, err := s.deps.DB.SignatureByKey(r.Context(), resp.Sig); {
	case err == nil:
		resp.SigID, resp.Reports, resp.Lines = ref.ID, ref.Reports, ref.Lines
	case !errors.Is(err, store.ErrNotFound):
		slog.Warn("could not find the line's signature", "id", id, "sig", resp.Sig, "err", err) // the menu still hides
	}
	writeJSON(w, resp)
}
