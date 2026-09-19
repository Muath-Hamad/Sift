package android

import (
	"fmt"
	"io"
	"strconv"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Options configures the Android parser.
type Options struct {
	// AppPrefix identifies the app's own stack frames; the first frame under
	// it becomes an entry's TopAppFrame. Defaults to org.thoughtcrime.securesms.
	AppPrefix string
}

const defaultAppPrefix = "org.thoughtcrime.securesms"

// Parser implements parse.Parser for Signal-format Android logs.
type Parser struct {
	opts Options
}

// NewParser returns a parser with opts.
func NewParser(opts Options) *Parser {
	if opts.AppPrefix == "" {
		opts.AppPrefix = defaultAppPrefix
	}
	return &Parser{opts: opts}
}

// ErrNoLogger is returned for a file with no LOGGER section.
var ErrNoLogger error = parse.Sentence("The log has no LOGGER section.")

// Parse reads r once: prefix sections into the Report, LOGCAT and LOGGER
// bodies through the folder to sink. Timestamps reach the sink naive (see
// time.go); the Report carries the resolved offset and content span.
func (p *Parser) Parse(r io.Reader, sink parse.EntrySink) (*parse.Report, error) {
	st := &prefixState{rep: &parse.Report{Platform: parse.Android}}
	rep := st.rep

	var (
		logcat = &folder{section: parse.SectionLogcat, sink: sink, appPrefix: p.opts.AppPrefix}
		logger = &folder{section: parse.SectionLogger, sink: sink, appPrefix: p.opts.AppPrefix}
		first, last int64 // naive ms of the first and last LOGGER lines
		lastTS      string
		logcatLines int
		lastSection parse.Section = 255
	)

	body := func(section parse.Section, ln parse.Line) error {
		// switching streams ends the previous one's open entry
		if section != lastSection {
			if lastSection == parse.SectionLogcat {
				if err := logcat.flush(); err != nil {
					return err
				}
			}
			lastSection = section
		}
		if section == parse.SectionLogcat {
			st.sawLogcat = true
			logcatLines++
			li := lineInfo{}
			if isLogcatMarker(ln.Text) {
				li.marker = true
			} else if l, ok := parseLogcat(ln.Text); ok {
				naive, _ := logcatNaiveMs(l.MonthDay, l.Time, rep.Fields.SysinfoTime)
				li = lineInfo{ok: true, level: l.Level, fatal: l.Fatal, tag: l.Tag, thread: strconv.Itoa(l.PID) + " " + strconv.Itoa(l.TID),
					ts: l.MonthDay + " " + l.Time, naiveMs: naive, msg: l.Msg}
			} else if logcatLines == 1 && containsFold(ln.Text, "Failed to retrieve") {
				st.logcatFail = true
			}
			return logcat.line(ln, li)
		}
		st.sawLogger = true
		li := lineInfo{}
		if l, ok := parseLogger(ln.Text); ok {
			naive, _ := naiveMs(l.TS)
			li = lineInfo{ok: true, level: l.Level, tag: l.Tag, thread: l.Thread, version: l.Version, ts: l.TS, naiveMs: naive, msg: l.Msg}
			if naive != 0 {
				if first == 0 {
					first = naive
				}
				last, lastTS = naive, l.TS
			}
		}
		return logger.line(ln, li)
	}

	lines, err := split(r, splitEvents{Section: st.section, Body: body})
	if err != nil {
		return nil, fmt.Errorf("read the log: %w", err)
	}
	if err := logcat.flush(); err != nil {
		return nil, err
	}
	if err := logger.flush(); err != nil {
		return nil, err
	}
	if !st.sawLogger {
		return nil, ErrNoLogger
	}

	// §6.7: the offset from the anchor and the last LOGGER line, else from
	// the zone token, else UTC with a flag.
	// An anchor offset outside every real zone (a log that ends long before
	// or after its export) is no offset at all (task 8.12, n23): the zone
	// token decides, or the time stays unresolved.
	offset := 0
	anchored := false
	if rep.Fields.SysinfoTime != 0 && last != 0 {
		if off := resolveOffset(rep.Fields.SysinfoTime, last); plausibleOffset(off) {
			offset, anchored = off, true
		}
	}
	if !anchored {
		if off, ok := abbrevOffset(zoneAbbrev(lastTS)); ok {
			offset = off
		} else {
			rep.Flags = append(rep.Flags, "time_unresolved")
		}
	}
	rep.UTCOffsetMin = offset
	rep.ContentStart = resolve(first, offset)
	rep.ContentEnd = resolve(last, offset)
	for i := range rep.PowerHistory {
		rep.PowerHistory[i].At = resolve(rep.PowerHistory[i].At, offset)
	}
	if !st.sawLogcat || st.logcatFail {
		rep.Flags = append(rep.Flags, "logcat_missing")
	}
	rep.LineCount = lines
	rep.EntryCount = logcat.count + logger.count
	return rep, nil
}

func containsFold(s, sub string) bool {
	return len(s) >= len(sub) && (indexFold(s, sub) >= 0)
}

func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if equalFold(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
