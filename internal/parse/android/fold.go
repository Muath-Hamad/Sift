package android

import (
	"regexp"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Entry folding from docs/03-system-architecture.md §6.6: a streaming state
// machine that turns physical lines into entries. Rules, in order:
//
//  1. A line that does not match the grammar → continuation.
//  2. A matching line whose message is a stack frame (at …, Caused by:,
//     Suppressed:, … N more) with the same thread and tag as the current
//     entry and a timestamp within 2 s → continuation.
//  3. A matching line whose message is an exception header, when the
//     current entry's first line is prose, same thread/tag/≤ 2 s →
//     continuation (the exploded-Throwable pattern).
//  4. Otherwise → a new entry.

var (
	frameRe     = regexp.MustCompile(`^\s*(?:at |Caused by: |Suppressed: |\.\.\. \d+ more)`)
	atFrameRe   = regexp.MustCompile(`^\s*at ([\w.$<>]+)\(`)
	causedByRe  = regexp.MustCompile(`^\s*Caused by: ([\w.$]+(?:Exception|Error|Throwable))`)
	excHeaderRe = regexp.MustCompile(`^[\w.$]+(?:Exception|Error|Throwable)(?:: .*)?$`)
	excClassRe  = regexp.MustCompile(`^[\w.$]+(?:Exception|Error|Throwable)$`)
)

const foldWindowMs = 2_000

// lineInfo is what the folder needs from a parsed line.
type lineInfo struct {
	ok      bool // matched the grammar
	marker  bool
	level   parse.Level
	fatal   bool
	tag     string
	thread  string
	version string
	ts      string
	naiveMs int64
	msg     string
}

type firstKind uint8

const (
	kindProse firstKind = iota
	kindFrame
	kindHeader
	kindMarker
	kindContinuation // entry started with a non-matching line
)

type folder struct {
	section   parse.Section
	sink      parse.EntrySink
	appPrefix string

	cur   *parse.Entry
	kind  firstKind
	text  int // bytes of line text the current entry holds
	count int
}

// full says the current entry has reached the bound on what one entry
// may hold (parse.MaxEntryLines, parse.MaxEntryText).
func (f *folder) full() bool {
	return len(f.cur.Lines) >= parse.MaxEntryLines || f.text >= parse.MaxEntryText
}

// add folds ln into the current entry.
func (f *folder) add(ln parse.Line) {
	f.cur.Lines = append(f.cur.Lines, ln)
	f.text += len(ln.Text)
}

// line feeds one physical line.
func (f *folder) line(ln parse.Line, li lineInfo) error {
	switch {
	case li.marker:
		if err := f.flush(); err != nil {
			return err
		}
		f.cur = &parse.Entry{Section: f.section, Level: parse.LevelMarker, Msg: ln.Text, Lines: []parse.Line{ln}}
		f.kind = kindMarker
		return f.flush()

	case !li.ok:
		if f.cur != nil && f.full() {
			// the entry is at its bound: the rest continues in an entry
			// that keeps its level, tag, thread and time (tasks 8.11, 9.2)
			prev := f.cur
			if err := f.flush(); err != nil {
				return err
			}
			f.cur = &parse.Entry{Section: f.section, Level: prev.Level, Fatal: prev.Fatal, Tag: prev.Tag, Thread: prev.Thread,
				Version: prev.Version, TS: prev.TS, TSMs: prev.TSMs, Msg: ln.Text, Lines: []parse.Line{ln}, Continued: true}
			f.kind, f.text = kindContinuation, len(ln.Text)
			f.absorbFrame(ln.Text)
			return nil
		}
		if f.cur == nil {
			f.cur = &parse.Entry{Section: f.section, Level: parse.LevelV, Msg: ln.Text, Lines: []parse.Line{ln}}
			f.kind, f.text = kindContinuation, len(ln.Text)
			return nil
		}
		f.add(ln)
		f.absorbFrame(ln.Text)
		return nil
	}

	if f.cur != nil && f.kind != kindMarker && f.sameContext(li) {
		if frameRe.MatchString(li.msg) {
			if f.full() {
				// the trace runs past the bound: it goes on in an entry
				// marked Continued, which the analyzer counts as nothing
				// new (task 9.2)
				if err := f.flush(); err != nil {
					return err
				}
				f.cur = &parse.Entry{Section: f.section, Level: li.level, Fatal: li.fatal, Tag: li.tag, Thread: li.thread, Version: li.version,
					TS: li.ts, TSMs: li.naiveMs, Msg: li.msg, Lines: []parse.Line{ln}, Continued: true}
				f.kind, f.text = kindFrame, len(ln.Text)
				f.absorbFrame(li.msg)
				return nil
			}
			f.add(ln)
			f.absorbFrame(li.msg)
			return nil
		}
		if f.kind == kindProse && !f.full() && excHeaderRe.MatchString(li.msg) {
			f.add(ln)
			f.cur.ExceptionChain = append(f.cur.ExceptionChain, headerChain(li.msg)...)
			return nil
		}
	}

	if err := f.flush(); err != nil {
		return err
	}
	e := &parse.Entry{
		Section: f.section,
		Level:   li.level,
		Fatal:   li.fatal,
		Tag:     li.tag,
		Thread:  li.thread,
		Version: li.version,
		TS:      li.ts,
		TSMs:    li.naiveMs,
		Msg:     li.msg,
		Lines:   []parse.Line{ln},
	}
	f.cur, f.text = e, len(ln.Text)
	switch {
	case frameRe.MatchString(li.msg):
		f.kind = kindFrame
		f.absorbFrame(li.msg)
	case excHeaderRe.MatchString(li.msg):
		f.kind = kindHeader
		e.ExceptionChain = headerChain(li.msg)
	default:
		f.kind = kindProse
	}
	return nil
}

// sameContext: same thread and tag, timestamps within the fold window.
func (f *folder) sameContext(li lineInfo) bool {
	if f.cur.Thread != li.thread || f.cur.Tag != li.tag {
		return false
	}
	d := li.naiveMs - f.cur.TSMs
	return d >= -foldWindowMs && d <= foldWindowMs
}

// absorbFrame records what a continuation line contributes.
func (f *folder) absorbFrame(text string) {
	if m := atFrameRe.FindStringSubmatch(text); m != nil {
		f.cur.HasStack = true
		if f.cur.TopAppFrame == "" && f.appPrefix != "" && strings.HasPrefix(m[1], f.appPrefix) {
			f.cur.TopAppFrame = m[1]
		}
		return
	}
	if m := causedByRe.FindStringSubmatch(text); m != nil {
		f.cur.ExceptionChain = append(f.cur.ExceptionChain, m[1])
	}
}

// headerChain extracts every leading exception class from "A: B: message".
func headerChain(msg string) []string {
	var chain []string
	rest := msg
	for {
		cls, after, found := strings.Cut(rest, ": ")
		if !found {
			cls = rest
		}
		if !excClassRe.MatchString(cls) {
			break
		}
		chain = append(chain, cls)
		if !found {
			break
		}
		rest = after
	}
	return chain
}

// flush emits the current entry.
func (f *folder) flush() error {
	if f.cur == nil {
		return nil
	}
	e := f.cur
	f.cur = nil
	f.count++
	return f.sink.Entry(e)
}
