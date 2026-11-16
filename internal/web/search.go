package web

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Search and related-lines from docs/03-system-architecture.md §10 (4.4).
//
//	GET /api/submissions/{id}/search?section=&q=&regex=0|1&case=0|1&limit=500
//	    plus the viewer's filter params, so each match says whether the
//	    current filters would show it
//	  → { matches: [{n, e, v}], total, visible, truncated }
//	GET /api/submissions/{id}/related?job=JOB::…  |  ?recipient=42
//	  → { jobs: [...], lines: [item…] }

type searchMatch struct {
	N int  `json:"n"`
	E int  `json:"e"`
	V bool `json:"v"` // passes the request's filters
}

type searchResponse struct {
	Matches   []searchMatch `json:"matches"`
	Total     int           `json:"total"`
	Visible   int           `json:"visible"`
	Truncated bool          `json:"truncated"`
}

const (
	searchDefaultLimit = 500
	searchMaxLimit     = 5000
)

// searchMatcher compiles a query. Plain queries are substring tests, ASCII
// case-folded when insensitive; regex queries are RE2 with (?i) when
// insensitive. An invalid expression is the compiler's message.
func searchMatcher(q string, regex, caseSensitive bool) (func([]byte) bool, error) {
	if regex {
		flags := ""
		if !caseSensitive {
			flags = "(?i)"
		}
		re, err := regexp.Compile(flags + q)
		if err != nil {
			return nil, regexpSentence(err, flags)
		}
		return re.Match, nil
	}
	needle := []byte(q)
	if caseSensitive {
		return func(l []byte) bool { return bytes.Contains(l, needle) }, nil
	}
	if isASCII(q) {
		lower := bytes.ToLower(needle)
		return func(l []byte) bool { return files.ContainsFold(l, lower) }, nil
	}
	re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(q))
	if err != nil {
		return nil, err
	}
	return re.Match, nil
}

// regexpSentence turns the compiler's error into what the admin reads:
// no "error parsing regexp:" prefix, none of the flags the search added
// itself, and a full stop — "The regular expression is not valid:
// missing closing ) in `(abc`."
func regexpSentence(err error, flags string) error {
	var se *syntax.Error
	if !errors.As(err, &se) {
		return errors.New("The regular expression is not valid.")
	}
	expr := strings.TrimPrefix(se.Expr, flags)
	msg := "The regular expression is not valid: " + se.Code.String()
	if expr != "" {
		msg += " in `" + expr + "`"
	}
	return errors.New(msg + ".")
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// openForScan loads a ready submission's index and log for a scan.
func (s *Server) openForScan(w http.ResponseWriter, r *http.Request) (sub *store.Submission, ix *files.Index, logf *os.File, ok bool) {
	id := r.PathValue("id")
	sub, err := s.deps.DB.GetSubmission(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "There is no submission with that id.")
		return nil, nil, nil, false
	}
	if err != nil {
		s.apiFail(w, "Could not load the submission.", err)
		return nil, nil, nil, false
	}
	if sub.ParseStatus != "ready" {
		apiError(w, http.StatusConflict, "The submission is not parsed yet; its status is "+sub.ParseStatus+".")
		return nil, nil, nil, false
	}
	dir, err := s.deps.Files.SubmissionDir(id)
	if err != nil {
		apiError(w, http.StatusNotFound, "There is no submission with that id.")
		return nil, nil, nil, false
	}
	ix, err = s.openIndex(r, id, dir)
	if err != nil {
		s.apiFail(w, "Could not open the log index.", err)
		return nil, nil, nil, false
	}
	logf, err = os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		apiError(w, http.StatusNotFound, "The log file for this submission is not on disk.")
		return nil, nil, nil, false
	}
	return sub, ix, logf, true
}

func sectionParam(q string) (parse.Section, bool) {
	switch q {
	case "", "logger":
		return parse.SectionLogger, true
	case "logcat":
		return parse.SectionLogcat, true
	}
	return 0, false
}

func (s *Server) apiSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := q.Get("q")
	if utf8.RuneCountInString(query) < 2 {
		apiError(w, http.StatusBadRequest, "Type at least 2 characters to search.")
		return
	}
	section, ok := sectionParam(q.Get("section"))
	if !ok {
		apiError(w, http.StatusBadRequest, "The section must be logger or logcat.")
		return
	}
	match, err := searchMatcher(query, q.Get("regex") == "1", q.Get("case") == "1")
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit := intParam(q.Get("limit"), searchDefaultLimit)
	if limit < 1 {
		limit = 1
	}
	if limit > searchMaxLimit {
		limit = searchMaxLimit
	}

	sub, ix, logf, ok := s.openForScan(w, r)
	if !ok {
		return
	}
	defer logf.Close()
	// with a mapping, a line matches on the names it reads with or on the
	// ones it was written with (task 13.1)
	scan := func(_ int, line []byte) bool { return match(line) }
	if rt := s.openRetrace(sub.ID, filepath.Dir(logf.Name()), q.Get("names")); rt != nil {
		defer rt.Close()
		scan = func(n int, line []byte) bool {
			if t, ok, _ := rt.Line(n); ok && match([]byte(t)) {
				return true
			}
			return match(line)
		}
	}

	// one log of several searches that log alone (13.2)
	from, to, err := s.fileLines(r, sub.ID, q)
	if err != nil {
		s.apiFail(w, "Could not load the report's logs.", err)
		return
	}
	found, truncated, err := ix.ScanLines(logf, section, from, to, limit, scan)
	if err != nil {
		s.apiFail(w, "Could not scan the log.", err)
		return
	}

	// which matches the viewer's current filters would show; a hidden
	// shape counts among them (11.4)
	f := filterFromQuery(q, section)
	f.FromLine, f.ToLine = from, to
	if _, err := s.applyHide(r, sub, filepath.Dir(logf.Name()), ix, readHideKeys(q), &f); err != nil {
		s.apiFail(w, "Could not read the shapes of the log's lines.", err)
		return
	}
	visibleOf := ix.Matcher(f)
	resp := searchResponse{Matches: make([]searchMatch, 0, len(found)), Total: len(found), Truncated: truncated}
	for _, m := range found {
		rec, _ := ix.Entry(m.E)
		v := visibleOf(m.E, rec)
		if v {
			resp.Visible++
		}
		resp.Matches = append(resp.Matches, searchMatch{N: m.N, E: m.E, V: v})
	}
	writeJSON(w, resp)
}

// apiRelated: every line mentioning a JOB:: or RecipientId:: token, plus
// the JOBS row for a job.
func (s *Server) apiRelated(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	section, ok := sectionParam(q.Get("section"))
	if !ok {
		apiError(w, http.StatusBadRequest, "The section must be logger or logcat.")
		return
	}
	var match func([]byte) bool
	job := strings.TrimSpace(q.Get("job"))
	recipient := strings.TrimSpace(q.Get("recipient"))
	switch {
	case job != "":
		if !strings.HasPrefix(job, "JOB::") || len(job) > 64 {
			apiError(w, http.StatusBadRequest, "The job must be a JOB:: id.")
			return
		}
		needle := []byte(job)
		match = func(l []byte) bool { return bytes.Contains(l, needle) }
	case recipient != "":
		if !regexp.MustCompile(`^\d{1,12}$`).MatchString(recipient) {
			apiError(w, http.StatusBadRequest, "The recipient must be a number.")
			return
		}
		re := regexp.MustCompile(`RecipientId::` + recipient + `\b`)
		match = re.Match
	default:
		apiError(w, http.StatusBadRequest, "Pass job=JOB::… or recipient=N.")
		return
	}

	sub, ix, logf, ok := s.openForScan(w, r)
	if !ok {
		return
	}
	defer logf.Close()

	found, _, err := ix.Scan(logf, section, searchDefaultLimit, match)
	if err != nil {
		s.apiFail(w, "Could not scan the log.", err)
		return
	}
	rt := s.openRetrace(sub.ID, filepath.Dir(logf.Name()), q.Get("names"))
	if rt != nil {
		defer rt.Close()
	}
	split := s.deps.Pipeline.Registry.Split(parse.Platform(sub.Platform))
	spans := make([]lineSpan, 0, len(found))
	for _, m := range found {
		spans = append(spans, lineSpan{From: int64(m.N), To: int64(m.N)})
	}
	events := s.gutterFor(r, sub.ID, int(section), spans)
	lines := make([]lineItem, 0, len(found))
	for _, m := range found {
		it, err := s.lineItemAt(ix, logf, rt, split, events, m.N)
		if err != nil {
			s.apiFail(w, "Could not read the log.", err)
			return
		}
		lines = append(lines, it)
	}
	s.nameTags(r, sub.ID, ix, lines, rt, sub.AppVersion)

	type jobJSON struct {
		JobID       string `json:"job_id"`
		FactoryKey  string `json:"factory_key"`
		QueueKey    string `json:"queue_key"`
		CreateTime  int64  `json:"create_time"`
		NextRun     int64  `json:"next_run"`
		RunAttempt  int64  `json:"run_attempt"`
		MaxAttempts int64  `json:"max_attempts"`
		Lifespan    int64  `json:"lifespan"`
		IsRunning   bool   `json:"is_running"`
		MemoryOnly  bool   `json:"memory_only"`
		Constraints []struct {
			FactoryKey string `json:"factory_key"`
			MemoryOnly bool   `json:"memory_only"`
		} `json:"constraints"`
		DependsOn []string `json:"depends_on"`
	}
	jobs := []jobJSON{}
	if job != "" {
		all, err := s.deps.DB.JobsFor(r.Context(), sub.ID)
		if err != nil {
			s.apiFail(w, "Could not load jobs.", err)
			return
		}
		for _, j := range all {
			if j.JobID != job && !strings.HasPrefix(j.JobID, job) {
				continue
			}
			jj := jobJSON{JobID: j.JobID, FactoryKey: j.FactoryKey, QueueKey: j.QueueKey, CreateTime: j.CreateTime, NextRun: j.NextRun,
				RunAttempt: j.RunAttempt, MaxAttempts: j.MaxAttempts, Lifespan: j.Lifespan, IsRunning: j.IsRunning, MemoryOnly: j.MemoryOnly, DependsOn: j.DependsOn}
			for _, c := range j.Constraints {
				jj.Constraints = append(jj.Constraints, struct {
					FactoryKey string `json:"factory_key"`
					MemoryOnly bool   `json:"memory_only"`
				}{c.FactoryKey, c.MemoryOnly})
			}
			if jj.DependsOn == nil {
				jj.DependsOn = []string{}
			}
			jobs = append(jobs, jj)
		}
	}
	writeJSON(w, map[string]any{"jobs": jobs, "lines": lines})
}

// lineItemAt renders one physical line as an item.
func (s *Server) lineItemAt(ix *files.Index, logf *os.File, rt *files.Retrace, split func(parse.Section, string) parse.LineParts, events lineEvents, n int) (lineItem, error) {
	i, ok := ix.EntryAt(n)
	if !ok {
		return lineItem{}, errors.New("line is not in the index")
	}
	rec, _ := ix.Entry(i)
	lr, ok := ix.LineRec(int(rec.LineRec) + n - int(rec.LineStart))
	if !ok {
		return lineItem{}, errors.New("line record missing")
	}
	raws, err := files.ReadLines(logf, []files.LineRec{lr})
	if err != nil {
		return lineItem{}, err
	}
	if err := retraced(rt, n, raws); err != nil {
		return lineItem{}, err
	}
	parts := split(parse.Section(rec.Section), raws[0])
	it := lineItem{
		N: n, E: i, Lvl: parse.Level(rec.Level).String(), Tag: parts.Tag, Thr: parts.Thread,
		Ver: ix.Version(rec.VersionID), TS: parts.TS, TSMs: rec.TSMs, Msg: parts.Msg, Raw: raws[0],
		Frame: n != int(rec.LineStart),
	}
	events.mark(&it)
	if parts.Marker {
		it.Lvl = "M"
	}
	return it, nil
}

// filterFromQuery builds the viewer's filter from its query params.
func filterFromQuery(q map[string][]string, section parse.Section) files.Filter {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
		return ""
	}
	f := files.Filter{Section: section}
	if lv := get("levels"); lv != "" {
		f.Levels = files.LevelMask(lv)
		if f.Levels == 0 {
			f.Levels = 1 << 7
		}
	}
	if tags := get("tags"); tags != "" {
		f.Tags = map[string]bool{}
		for _, t := range strings.Split(tags, ",") {
			if t = strings.TrimSpace(t); t != "" {
				f.Tags[t] = true
			}
		}
	}
	f.Thread = get("thread")
	f.Version = get("version")
	// the viewer's "Hide this tag" (11.4), and the filters panel's Hide on
	// a thread or a version (12.2)
	f.HideTags = listSet(get("xtags"))
	f.HideThreads = listSet(get("xthreads"))
	f.HideVersions = listSet(get("xversions"))
	return f
}

// listSet is a comma-separated parameter as a set; nil when it names
// nothing.
func listSet(s string) map[string]bool {
	var out map[string]bool
	for _, v := range splitList(s) {
		if out == nil {
			out = map[string]bool{}
		}
		out[v] = true
	}
	return out
}
