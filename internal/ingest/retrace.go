package ingest

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/retrace"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The retrace (task 13.1): each ready Android report whose lines carry a
// version with a mapping gets a retrace.idx sidecar saying what its lines,
// tags and prefix sections read with the source's names. A report's key —
// which mapping each of its versions has — is compared with the key its
// sidecar was written under, and a report whose key moved is queued. That
// comparison runs when a mapping arrives or goes, when a report finishes
// parsing, when a retrace finishes (a mapping may have moved under it) and
// at start, so the work is durable without a queue table: the database
// says what should be, the sidecar what is.

// maxRetraceLine is the longest line the retrace reads; a longer one is
// left as the log wrote it. A stack frame is a few hundred bytes.
const maxRetraceLine = 1 << 20

// ReconcileRetraces queues every report whose sidecar does not match the
// mappings, and drops the sidecar of every report no mapping applies to
// any more. It returns how many reports it queued.
func (p *Pipeline) ReconcileRetraces(ctx context.Context) int {
	shaOf, err := p.mappingHashes(ctx)
	if err != nil {
		slog.Warn("reading the mappings to retrace reports", "err", err)
		return 0
	}
	ts, err := p.DB.RetraceTargets(ctx)
	if err != nil {
		slog.Warn("listing the reports to retrace", "err", err)
		return 0
	}
	n := 0
	for i := range ts {
		if p.reconcile(ctx, &ts[i], shaOf) {
			n++
		}
	}
	return n
}

// reconcileOne is ReconcileRetraces for one report.
func (p *Pipeline) reconcileOne(ctx context.Context, id string) {
	t, err := p.DB.RetraceTargetFor(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return // not a ready Android report
	}
	if err != nil {
		slog.Warn("reading a report to retrace", "id", id, "err", err)
		return
	}
	shaOf, err := p.mappingHashes(ctx)
	if err != nil {
		slog.Warn("reading the mappings to retrace a report", "id", id, "err", err)
		return
	}
	p.reconcile(ctx, t, shaOf)
}

func (p *Pipeline) mappingHashes(ctx context.Context) (map[string]string, error) {
	ms, err := p.DB.Mappings(ctx)
	if err != nil {
		return nil, err
	}
	shaOf := make(map[string]string, len(ms))
	for _, m := range ms {
		shaOf[m.Version] = m.SHA256
	}
	return shaOf, nil
}

// reconcile queues one report when its key moved; true when it did.
func (p *Pipeline) reconcile(ctx context.Context, t *store.RetraceTarget, shaOf map[string]string) bool {
	key := store.MappingKey(t.Versions, shaOf)
	cur := ""
	if t.Retrace != nil {
		cur = t.Retrace.Key
	}
	if key == cur {
		return false
	}
	if key == "" {
		// its mapping went: the log reads as it was written again
		p.dropRetrace(ctx, t.ID)
		return false
	}
	return p.queueRetrace(t.ID)
}

// queueRetrace puts a report on the retrace queue unless it is waiting
// there already. One being retraced right now is checked again when it
// finishes.
func (p *Pipeline) queueRetrace(id string) bool {
	p.retraceMu.Lock()
	defer p.retraceMu.Unlock()
	if p.retracing[id] {
		return false
	}
	select {
	case p.retraceQ <- id:
		p.retracing[id] = true
		return true
	default:
		slog.Warn("retrace queue full; the report is retraced at the next start or mapping change", "id", id)
		return false
	}
}

// Retracing reports whether a report is waiting for or in its retrace.
func (p *Pipeline) Retracing(id string) bool {
	p.retraceMu.Lock()
	defer p.retraceMu.Unlock()
	return p.retracing[id]
}

// dropRetrace removes a report's sidecar and its retrace row.
func (p *Pipeline) dropRetrace(ctx context.Context, id string) {
	if dir, err := p.Files.SubmissionDir(id); err == nil {
		if err := os.Remove(filepath.Join(dir, files.RetraceFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("could not remove a retrace sidecar", "id", id, "err", err)
		}
	}
	if err := p.DB.ClearRetrace(ctx, id); err != nil {
		slog.Warn("could not clear a retrace", "id", id, "err", err)
	}
}

func (p *Pipeline) doRetrace(ctx context.Context, id string) {
	defer func() {
		p.retraceMu.Lock()
		delete(p.retracing, id)
		p.retraceMu.Unlock()
		if ctx.Err() == nil {
			// a mapping may have arrived or gone while this one ran
			p.reconcileOne(ctx, id)
		}
		if p.onDone != nil {
			p.onDone(id, "retraced")
		}
	}()
	start := time.Now()
	res, key, err := p.retrace(ctx, id)
	if ctx.Err() != nil {
		return // shutdown: the start's reconcile queues it again
	}
	if errors.Is(err, store.ErrNotFound) {
		return // deleted, or no longer ready
	}
	if key == "" && err == nil {
		return // no mapping applies; retrace dropped what there was
	}
	r := store.Retrace{Key: key, State: store.RetraceDone, At: time.Now().UnixMilli()}
	if err != nil {
		// a sidecar from mappings that no longer hold must not stand in
		r.State, r.Error = store.RetraceFailed, err.Error()
		if dir, derr := p.Files.SubmissionDir(id); derr == nil {
			_ = os.Remove(filepath.Join(dir, files.RetraceFile))
		}
		slog.Warn("retrace failed", "id", id, "reason", err.Error(), "err", Cause(err))
	} else {
		r.Lines, r.Tags = int64(res.lines), int64(len(res.tags))
	}
	if serr := p.DB.SetRetrace(ctx, id, r, res.tags); serr != nil {
		slog.Warn("could not record a retrace", "id", id, "err", serr)
		return
	}
	if err == nil {
		slog.Info("retraced", "id", id, "mappings", key, "lines", res.lines, "tags", len(res.tags), "took", time.Since(start).Round(time.Millisecond))
	}
}

// retraceResult is what one retrace changed.
type retraceResult struct {
	lines int
	tags  map[string]string // tag → name, where every version agrees
}

// retrace writes one report's sidecar from the mappings its versions
// have. It returns the key it wrote under; an empty key with no error
// means no mapping applies.
func (p *Pipeline) retrace(ctx context.Context, id string) (res retraceResult, key string, err error) {
	t, err := p.DB.RetraceTargetFor(ctx, id)
	if err != nil {
		return res, "", err
	}
	ms, err := p.DB.Mappings(ctx)
	if err != nil {
		return res, "", sentence("Could not read the mappings from the database. The server log has the details.", err)
	}
	// only the versions the report records count, so the key and what the
	// sidecar holds agree; a report analysed before task 10.5 records only
	// its header's until a rescan
	byVersion := map[string]store.Mapping{}
	shaOf := map[string]string{}
	for _, m := range ms {
		if slices.Contains(t.Versions, m.Version) {
			byVersion[m.Version], shaOf[m.Version] = m, m.SHA256
		}
	}
	key = store.MappingKey(t.Versions, shaOf)
	if key == "" {
		p.dropRetrace(ctx, id)
		return res, "", nil
	}
	dir, err := p.Files.SubmissionDir(id)
	if err != nil {
		return res, key, sentence("The submission id is not valid, so its files cannot be found.", err)
	}
	ix, err := files.OpenIndex(filepath.Join(dir, "log.idx"))
	if errors.Is(err, files.ErrBadIndex) {
		if rerr := p.RebuildIndex(ctx, id); rerr != nil {
			return res, key, sentence("The log's line index is damaged and could not be rebuilt. Press Rebuild missing indexes on the Settings page.", rerr)
		}
		ix, err = files.OpenIndex(filepath.Join(dir, "log.idx"))
	}
	if err != nil {
		return res, key, sentence("Could not open the log's line index. The server log has the details.", err)
	}
	split := p.Registry.Split(parse.Android)
	logPath := filepath.Join(dir, "log.txt")

	// what each line's version is: its entry's, or the header's for a
	// prefix line and a LOGCAT line, which carry none
	versionOf := func(e files.EntryRec) string {
		if v := ix.Version(e.VersionID); v != "" {
			return v
		}
		return t.App
	}

	// pass 1: what each version's lines need from its mapping
	wants := map[string]*retrace.Want{}
	want := func(v string) *retrace.Want {
		if _, ok := byVersion[v]; !ok {
			return nil
		}
		w := wants[v]
		if w == nil {
			w = retrace.NewWant()
			wants[v] = w
		}
		return w
	}
	type tagKey struct{ version, tag string }
	tagSeen := map[tagKey]bool{}
	for _, e := range ix.Entries() {
		v, tag := versionOf(e), ix.Tag(e.TagID)
		if w := want(v); w != nil {
			w.Tag(tag)
		}
		// a version with no mapping is seen too: its letters may be
		// another class, so the tag gets no report-wide name
		tagSeen[tagKey{v, tag}] = true
	}
	err = eachLine(ctx, logPath, ix, versionOf, t.App, func(_, _ int, version, text string, _ parse.Section) error {
		if w := want(version); w != nil {
			w.Line(text)
		}
		return nil
	})
	if err != nil {
		return res, key, err
	}

	// pass 2: each version's part of its mapping, one stream per file
	mappings := map[string]*retrace.Mapping{}
	for v, w := range wants {
		m := byVersion[v]
		fp, err := p.Files.MappingPath(m.SHA256)
		if err != nil {
			return res, key, err
		}
		f, err := os.Open(fp)
		if err != nil {
			return res, key, sentence(fmt.Sprintf("The mapping file for %s is missing from the data directory. Upload it again on the Mappings page.", v), err)
		}
		mp, _, err := retrace.Read(bufio.NewReaderSize(f, 256<<10), w)
		f.Close()
		if err != nil {
			return res, key, sentence(fmt.Sprintf("The mapping for %s could not be read. Upload it again on the Mappings page.", v), err)
		}
		mappings[v] = mp
	}

	// tags a version's mapping names on every line: letters only one class
	// has, or classes that all share the name. Per report, a tag is named
	// where every version it logs in agrees.
	type named struct {
		name string
		ok   bool
	}
	byTag := map[tagKey]named{}
	names := map[string]string{}
	disagree := map[string]bool{}
	for k := range tagSeen {
		m := mappings[k.version]
		if m == nil {
			disagree[k.tag] = true // unmapped lines: the letters may be another class
			continue
		}
		name, ok := m.Tag(k.tag, nil)
		byTag[k] = named{name, ok}
		if !ok {
			disagree[k.tag] = true
			continue
		}
		if prev, seen := names[k.tag]; seen && prev != name {
			disagree[k.tag] = true
		}
		names[k.tag] = name
	}
	for tag := range disagree {
		delete(names, tag)
	}

	// pass 3: the sidecar
	sidecar := filepath.Join(dir, files.RetraceFile)
	w, err := files.NewRetraceWriter(sidecar)
	if err != nil {
		return res, key, sentence(msgIndexDisk, err)
	}
	finished := false
	defer func() {
		if !finished {
			w.Abort()
		}
	}()
	for k, n := range byTag {
		if n.ok {
			w.Tag(files.RetraceTag{Version: k.version, Tag: k.tag, Name: n.name})
		}
	}
	// letters several classes share are named per entry, when the classes
	// the entry's own lines mention pick one of them: the oracle's "p" is
	// BaseJob on the entry whose frames run through x3.p, and another class
	// where it logs onOpen()
	type shared struct {
		line         int
		tag, version string
		want         *retrace.Want
	}
	entries := ix.Entries()
	var open *shared
	curEntry := -1
	flush := func() {
		if open != nil {
			if name, ok := mappings[open.version].Tag(open.tag, open.want.Classes); ok {
				w.EntryTag(open.line, name)
			}
			open = nil
		}
	}
	err = eachLine(ctx, logPath, ix, versionOf, t.App, func(n, entry int, version, text string, section parse.Section) error {
		if entry != curEntry {
			flush()
			curEntry = entry
			if m := mappings[version]; m != nil && entry >= 0 {
				e := entries[entry]
				tag := ix.Tag(e.TagID)
				if !byTag[tagKey{version, tag}].ok && m.Shared(tag) {
					open = &shared{line: int(e.LineStart), tag: tag, version: version, want: retrace.NewWant()}
				}
			}
		}
		m := mappings[version]
		if m == nil || entry < 0 {
			return nil
		}
		parts := split(section, text)
		head, msg := "", text
		if parts.OK && strings.HasSuffix(text, parts.Msg) {
			head, msg = text[:len(text)-len(parts.Msg)], parts.Msg
		}
		if open != nil {
			open.want.Line(msg)
		}
		if out := m.Text(msg); out != msg {
			return w.Line(n, head+out)
		}
		return nil
	})
	if err != nil {
		return res, key, err
	}
	flush()

	// prefix sections, with the header's version
	if m := mappings[t.App]; m != nil {
		secs, err := p.DB.SectionsFor(ctx, id)
		if err != nil {
			return res, key, sentence("Could not read the report's sections from the database. The server log has the details.", err)
		}
		for _, s := range secs {
			if out := translateBody(m, s.Body); out != s.Body {
				if err := w.Section(s.Ordinal, out); err != nil {
					return res, key, sentence(msgIndexDisk, err)
				}
			}
		}
	}

	lines, _, _ := w.Count()
	if err := w.Finish(); err != nil {
		return res, key, sentence(msgIndexDisk, err)
	}
	finished = true
	return retraceResult{lines: lines, tags: names}, key, nil
}

// translateBody translates a section body line by line.
func translateBody(m *retrace.Mapping, body string) string {
	lines := strings.Split(body, "\n")
	changed := false
	for i, l := range lines {
		if len(l) > maxRetraceLine {
			continue
		}
		if out := m.Text(l); out != l {
			lines[i], changed = out, true
		}
	}
	if !changed {
		return body
	}
	return strings.Join(lines, "\n")
}

// eachLine streams log.txt and hands fn each line with its 1-based number,
// the index of the entry it belongs to (-1 for a prefix line), the version
// it ran and its section. A line over maxRetraceLine is skipped. The
// index's entries are in file order, so one cursor walks them beside the
// file.
func eachLine(ctx context.Context, path string, ix *files.Index, versionOf func(files.EntryRec) string, app string, fn func(n, entry int, version, text string, section parse.Section) error) error {
	f, err := os.Open(path)
	if err != nil {
		return sentence("The log file is missing from the data directory. Delete this submission and upload the report again.", err)
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 256<<10)
	entries := ix.Entries()
	cur := 0
	for n := 1; ; n++ {
		if n%4096 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		line, long, err := readLine(br)
		if errors.Is(err, io.EOF) && line == "" && !long {
			return nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return sentence("Could not read the log file. The server log has the details.", err)
		}
		for cur < len(entries) && int(entries[cur].LineStart)+int(entries[cur].LineCount) <= n {
			cur++
		}
		version, section, entry := app, parse.SectionLogger, -1
		if cur < len(entries) && int(entries[cur].LineStart) <= n {
			e := entries[cur]
			version, section, entry = versionOf(e), parse.Section(e.Section), cur
		}
		if !long {
			if ferr := fn(n, entry, version, strings.TrimSuffix(line, "\r"), section); ferr != nil {
				return sentence(msgIndexDisk, ferr)
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

// readLine reads one line without its newline. A line longer than
// maxRetraceLine is consumed and reported as long, with no text.
func readLine(br *bufio.Reader) (string, bool, error) {
	var b []byte
	long := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !long {
			if len(b)+len(chunk) > maxRetraceLine+1 {
				long, b = true, nil
			} else {
				b = append(b, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if long {
			return "", true, err
		}
		return strings.TrimSuffix(string(b), "\n"), false, err
	}
}
