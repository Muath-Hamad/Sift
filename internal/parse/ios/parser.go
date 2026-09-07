package ios

import (
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Parser implements parse.Parser for the owner's build of Signal iOS
// (docs/reference/ios-debuglog-anatomy.md). One pass over the file: the
// splitter streams every line into the folder and every launch block into
// the prefix parser; the Report is assembled at the end.
//
// Time (task 2i.5, anatomy §4): every timestamp in an iOS log is UTC and
// carries no zone token, so the device's offset is exactly 0 and every
// naive value is already the instant. Nothing is flagged unresolved; the
// wall clock the user saw is simply not in the log.
//
// Versions (§6.8 by analogy): a log has no per-line version. Each launch
// block names the running version once; every entry from that line on
// carries it, until the next launch names another. Entries before the
// first block of a file — a file rolled mid-session — carry no version
// and fall back to the submission's.

// ErrNoEntries is the sentence for a file with no entry line at all.
var ErrNoEntries = errors.New("The log has no entries.")

// versionKey is the launch-block row that names the running version.
const versionKey = "currentAppReleaseVersion: "

// Parse reads r once and streams the entries to sink.
func (p *Parser) Parse(r io.Reader, sink parse.EntrySink) (*parse.Report, error) {
	st := &prefixState{rep: &parse.Report{Platform: parse.IOS}}
	rep := st.rep
	f := &folder{sink: sink, appPrefix: p.opts.AppPrefix}
	var minMs, maxMs int64
	seen := map[string]bool{}

	// A file banner (task 2i.7) closes the open entry, names the process
	// that wrote what follows, and starts that file without a version
	// until its own launch block names one.
	file := func(name string, line int) error {
		if err := f.flush(); err != nil {
			return err
		}
		proc := processOf(name)
		f.thread, f.version = proc, ""
		if !seen[proc] {
			seen[proc] = true
			rep.Threads = append(rep.Threads, parse.Thread{ID: int(parse.ThreadID(parse.SectionLogger, proc)), Name: proc})
		}
		return st.file(name, proc, line)
	}
	body := func(ln parse.Line) error {
		if m := startupRe.FindStringSubmatch(ln.Text); m != nil {
			if v, ok := strings.CutPrefix(m[1], versionKey); ok {
				f.version = strings.TrimSpace(v)
			}
		}
		if err := f.line(ln); err != nil {
			return err
		}
		if ms := f.curMs; f.cur != nil && ms != 0 {
			if minMs == 0 || ms < minMs {
				minMs = ms
			}
			if ms > maxMs {
				maxMs = ms
			}
		}
		return nil
	}
	lines, err := split(r, splitEvents{Section: st.section, Body: body, File: file})
	if err != nil {
		return nil, fmt.Errorf("Could not read the log: %v", err)
	}
	if err := f.flush(); err != nil {
		return nil, err
	}
	if f.count == 0 || minMs == 0 {
		return nil, ErrNoEntries
	}
	rep.UTCOffsetMin = 0
	rep.ContentStart = minMs // the earliest and latest instants: joined
	rep.ContentEnd = maxMs   // files need not be in time order
	rep.LineCount = lines
	rep.EntryCount = f.count
	return rep, nil
}

// processOf names the process that wrote a member, from the bundle id
// that leads the member's name (anatomy §1): "<bundle>.SignalNSE <stamp>.log"
// is the notification service extension, "<bundle>.shareextension <stamp>.log"
// the share extension, anything else the main app.
func processOf(name string) string {
	bundle, _, _ := strings.Cut(path.Base(name), " ")
	switch {
	case strings.HasSuffix(bundle, ".SignalNSE"):
		return "NSE"
	case strings.HasSuffix(bundle, ".shareextension"):
		return "SAE"
	}
	return "main"
}
