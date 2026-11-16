package web

import (
	"errors"
	"net/http"
	"sort"
	"strconv"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// facetsResponse is what the viewer's facets panel draws (task 11.1):
// for every level, tag, thread and version of the stream, how many
// entries choosing it would show with every other filter kept.
type facetsResponse struct {
	Total    int            `json:"total"`
	Hidden   int            `json:"hidden"` // entries the hide filters drop (11.4)
	Matched  int            `json:"matched"`
	Levels   map[string]int `json:"levels"`
	Tags     []facetTag     `json:"tags"`
	Threads  []facetValue   `json:"threads"`
	Versions []facetValue   `json:"versions"`
}

type facetTag struct {
	Tag  string `json:"tag"`
	Name string `json:"name,omitempty"` // what the stack frames name it (10.3)
	N    int    `json:"n"`
}

type facetValue struct {
	Value string `json:"value"` // what the filter takes
	Label string `json:"label"` // what the panel shows
	N     int    `json:"n"`
}

// apiFacets answers GET /api/submissions/{id}/facets with the viewer's
// filter parameters (section, levels, tags, thread, version) and its hides
// (hide, only, xtags, xthreads, xversions), which count in no facet.
func (s *Server) apiFacets(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sub, err := s.deps.DB.GetSubmission(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "There is no submission with that id.")
		return
	} else if err != nil {
		s.apiFail(w, "Could not load the submission.", err)
		return
	}
	q := r.URL.Query()
	section, ok := sectionParam(q.Get("section"))
	if !ok {
		apiError(w, http.StatusBadRequest, "The section must be logger or logcat.")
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
	f := filterFromQuery(q, section)
	// one log of several counts that log alone (13.2)
	if f.FromLine, f.ToLine, err = s.fileLines(r, id, q); err != nil {
		s.apiFail(w, "Could not load the report's logs.", err)
		return
	}
	if _, err := s.applyHide(r, sub, dir, ix, readHideKeys(q), &f); err != nil {
		s.apiFail(w, "Could not read the shapes of the log's lines.", err)
		return
	}
	fc := ix.Facets(f)
	writeJSON(w, s.facetsOf(r, id, ix, section, fc))
}

func (s *Server) facetsOf(r *http.Request, id string, ix *files.Index, section parse.Section, fc files.Facets) facetsResponse {
	resp := facetsResponse{Total: fc.Total, Hidden: fc.Hidden, Matched: fc.Matched, Levels: map[string]int{}}
	for l := parse.LevelV; l <= parse.LevelE; l++ {
		resp.Levels[l.String()] = fc.Levels[l]
	}
	names, _ := s.deps.DB.TagNamesFor(r.Context(), id)
	for tid, n := range fc.Tags {
		tag := ix.Tag(tid)
		if tag == "" || n == 0 {
			continue
		}
		resp.Tags = append(resp.Tags, facetTag{Tag: tag, Name: names[tag], N: n})
	}
	sort.Slice(resp.Tags, func(i, j int) bool {
		if resp.Tags[i].N != resp.Tags[j].N {
			return resp.Tags[i].N > resp.Tags[j].N
		}
		return resp.Tags[i].Tag < resp.Tags[j].Tag
	})
	threads := s.threadNames(r, id)
	for tid, n := range fc.Threads {
		if n == 0 {
			continue
		}
		v := threadFacet(section, tid, threads)
		if v.Value == "" {
			continue
		}
		v.N = n
		resp.Threads = append(resp.Threads, v)
	}
	sort.Slice(resp.Threads, func(i, j int) bool {
		if resp.Threads[i].N != resp.Threads[j].N {
			return resp.Threads[i].N > resp.Threads[j].N
		}
		return resp.Threads[i].Label < resp.Threads[j].Label
	})
	for vid, n := range fc.Versions {
		v := ix.Version(vid)
		if v == "" || n == 0 {
			continue
		}
		resp.Versions = append(resp.Versions, facetValue{Value: v, Label: v, N: n})
	}
	sort.Slice(resp.Versions, func(i, j int) bool { return resp.Versions[i].Value < resp.Versions[j].Value })
	if resp.Tags == nil {
		resp.Tags = []facetTag{}
	}
	if resp.Threads == nil {
		resp.Threads = []facetValue{}
	}
	if resp.Versions == nil {
		resp.Versions = []facetValue{}
	}
	return resp
}

// threadFacet is a thread id as the Thread filter takes it and as the
// panel names it: "main"; a process's name (iOS); a tid, with the name
// the THREADS section gives it when it has one.
func threadFacet(section parse.Section, tid uint32, names map[uint32]string) facetValue {
	switch {
	case tid == parse.MainThreadID:
		return facetValue{Value: "main", Label: "main"}
	case tid&(1<<31) != 0:
		name := names[tid]
		return facetValue{Value: name, Label: name}
	}
	v := strconv.FormatUint(uint64(tid), 10)
	label := v
	if name := names[tid]; name != "" && section == parse.SectionLogger {
		label = v + " " + name
	}
	return facetValue{Value: v, Label: label}
}
