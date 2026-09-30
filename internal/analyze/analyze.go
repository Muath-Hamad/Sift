package analyze

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Analyzer replays a parsed submission through the rules and writes its
// signatures, events and counters. It is ingest's Analyzer hook after a
// parse, and what a rescan runs.
type Analyzer struct {
	DB       *store.DB
	Files    *files.Dir
	Registry *parse.Registry
}

// Analyze runs one full pass over a ready submission (§8, §8.4): the
// platform parser streams log.txt again into a sink that records
// signatures and evaluates rules; the result replaces whatever the last
// pass wrote. Errors are sentences for the admin.
func (a *Analyzer) Analyze(ctx context.Context, id string) error {
	sub, err := a.DB.GetSubmission(ctx, id)
	if err != nil {
		return fmt.Errorf("Could not load the submission: %v", err)
	}
	rules, err := a.DB.RulesFor(ctx, sub.Platform)
	if err != nil {
		return fmt.Errorf("Could not load the rules: %v", err)
	}
	eng, errs := NewEngine(rules)
	for _, e := range errs {
		slog.Warn("rule skipped", "id", id, "err", e)
	}
	parser, ok := a.Registry.Parser(parse.Platform(sub.Platform))
	if !ok {
		return fmt.Errorf("No parser is registered for platform %q.", sub.Platform)
	}
	dir, err := a.Files.SubmissionDir(id)
	if err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		return fmt.Errorf("The log file is missing from disk: %v", err)
	}
	defer f.Close()

	start := time.Now()
	r := newRun(eng, sub)
	rep, err := parser.Parse(f, r)
	if err != nil {
		return fmt.Errorf("Could not replay the log: %v", err)
	}
	r.sections(rep)
	res := r.result()
	if err := a.DB.WriteAnalysis(ctx, id, res); err != nil {
		return fmt.Errorf("Could not store the analysis: %v", err)
	}
	// the viewer's "Hide lines like this" (11.4); without the file it
	// builds one from the log on first use, so a failure here only costs time
	if err := files.WriteSigIndex(filepath.Join(dir, files.SigIndexName), r.keys.keys, r.keys.ids); err != nil {
		slog.Warn("could not write the signature index", "id", id, "err", err)
	}
	slog.Info("analyzed", "id", id, "signatures", len(res.Signatures), "events", len(res.Events), "worst", res.WorstSeverity, "took", time.Since(start).Round(time.Millisecond))
	return nil
}

// run is one pass's state: signatures by hash in first-seen order, the
// events so far, and the threshold rules' counters.
type run struct {
	eng      *Engine
	offsetMs int64 // entries stream naive (§6.7); instant = naive − offset
	version  string
	sigs     map[string]*store.SignatureOcc
	order    []string
	events   []store.NewEvent
	counts   map[int64]*threshold
	thOrder  []int64
	tags     *tagLearner // the names the log's frames give its short tags (10.3)
	versions []store.VersionStart
	seenVer  map[string]bool
	keys     sigRecorder // every entry's signature, for sigs.idx (11.4)
}

type threshold struct {
	min   int
	n     int
	first store.NewEvent
}

func newRun(eng *Engine, sub *store.Submission) *run {
	return &run{
		eng:      eng,
		offsetMs: sub.UTCOffsetMin * 60_000,
		version:  sub.AppVersion,
		sigs:     map[string]*store.SignatureOcc{},
		counts:   map[int64]*threshold{},
		tags:     newTagLearner(),
		seenVer:  map[string]bool{},
	}
}

// Entry implements parse.EntrySink: every entry of both streams gets a
// signature (§8.1) and is matched against the rules (§8.3).
func (r *run) Entry(e *parse.Entry) error {
	// the tail of a cut entry still holds frames worth reading (10.3)
	r.tags.entry(e)
	if e.Continued {
		// the tail of a cut entry (task 9.2): the entry before it already
		// carries the signature and any event; this is not a second one
		r.keys.cont()
		return nil
	}
	if e.Version != "" && !r.seenVer[e.Version] {
		// the versions the log's lines carry, where each starts (10.5)
		r.seenVer[e.Version] = true
		r.versions = append(r.versions, store.VersionStart{Version: e.Version, Line: int64(e.LineStart()), TSMs: e.TSMs})
	}
	ts := e.TSMs
	if ts != 0 {
		ts -= r.offsetMs
	}
	norm, isExc := Signature(e)
	level := e.Level.String()
	h := Hash(level, e.Tag, norm)
	r.keys.add(KeyOf(h))
	s := r.sigs[h]
	if s == nil {
		ver := e.Version
		if ver == "" {
			ver = r.version
		}
		s = &store.SignatureOcc{Hash: h, Section: int(e.Section), Level: level, Tag: e.Tag, Normalized: norm, Sample: e.Msg,
			IsException: isExc, FirstLine: e.LineStart(), FirstSeen: ts, LastSeen: ts, AppVersion: ver}
		r.sigs[h] = s
		r.order = append(r.order, h)
	}
	s.Count++
	if ts != 0 {
		if s.FirstSeen == 0 || ts < s.FirstSeen {
			s.FirstSeen = ts
		}
		if ts > s.LastSeen {
			s.LastSeen = ts
		}
	}
	for _, c := range r.eng.Match(e) {
		ev := store.NewEvent{RuleID: c.ID, Kind: c.Kind, Severity: c.SeverityFor(e), Section: int(e.Section),
			LineStart: e.LineStart(), LineEnd: e.LineStart() + e.LineCount() - 1, TSMs: ts, SigHash: h, Summary: summary(e.Msg)}
		if c.MinCount > 1 {
			th := r.counts[c.ID]
			if th == nil {
				th = &threshold{min: c.MinCount, first: ev}
				r.counts[c.ID] = th
				r.thOrder = append(r.thOrder, c.ID)
			}
			th.n++
			continue
		}
		r.events = append(r.events, ev)
	}
	return nil
}

// sections applies the section-scope rules to the prefix sections. Those
// events carry no line range: the sidecar covers only the body streams.
func (r *run) sections(rep *parse.Report) {
	for _, c := range r.eng.SectionRules() {
		for _, sec := range rep.Sections {
			if c.MatchSection(sec.Title, sec.Body) {
				r.events = append(r.events, store.NewEvent{RuleID: c.ID, Kind: c.Kind, Severity: c.Severity,
					Summary: summary(sec.Title + ": " + firstLine(sec.Body))})
			}
		}
	}
}

// result closes the pass: threshold rules that reached their count emit
// one event at their first occurrence; the counters and worst severity
// come from the events (§8.2).
func (r *run) result() *store.Analysis {
	a := &store.Analysis{Signatures: make([]store.SignatureOcc, 0, len(r.order))}
	for _, h := range r.order {
		a.Signatures = append(a.Signatures, *r.sigs[h])
	}
	a.Events = r.events
	a.TagNames = r.tags.names()
	a.Versions = versionsInTime(r.versions)
	for _, id := range r.thOrder {
		if th := r.counts[id]; th.n >= th.min {
			a.Events = append(a.Events, th.first)
		}
	}
	for _, ev := range a.Events {
		switch ev.Kind {
		case "crash", "anr":
			a.CrashCount++
		case "error":
			a.ErrorCount++
		case "exception":
			a.ExceptionCount++
		}
		if Rank(ev.Severity) > Rank(a.WorstSeverity) {
			a.WorstSeverity = ev.Severity
		}
	}
	return a
}

// summary is the first 200 characters of a message (§8.2).
func summary(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 200 {
		s = string([]rune(s)[:200])
	}
	return s
}

func firstLine(body string) string {
	body = strings.TrimSpace(body)
	if i := strings.IndexByte(body, '\n'); i >= 0 {
		body = body[:i]
	}
	return strings.TrimSpace(body)
}

// versionsInTime orders the versions a log carries by when each first
// wrote, so an update reads old → new. An Android log is in time order
// already; an iOS report joins its logs file by file, and a rolled file
// from before an update can come after the newer one. A version with no
// time keeps its place in the file.
func versionsInTime(vs []store.VersionStart) []store.VersionStart {
	for _, v := range vs {
		if v.TSMs == 0 {
			return vs
		}
	}
	out := append([]store.VersionStart(nil), vs...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].TSMs < out[j].TSMs })
	return out
}
