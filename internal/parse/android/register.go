package android

import (
	"bytes"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Register adds the Android platform to a registry.
func Register(r *parse.Registry, opts Options) error {
	return r.Register(parse.Registration{
		Platform: parse.Android,
		Sniff:    Sniff,
		New:      func() parse.Parser { return NewParser(opts) },
		Split:    Split,
		Device:   Device,
	})
}

// Split breaks a raw LOGGER or LOGCAT line into display parts.
func Split(section parse.Section, raw string) parse.LineParts {
	if section == parse.SectionLogcat {
		if isLogcatMarker(raw) {
			return parse.LineParts{OK: true, Marker: true, Msg: raw}
		}
		l, ok := parseLogcat(raw)
		if !ok {
			return parse.LineParts{Msg: raw}
		}
		return parse.LineParts{OK: true, TS: l.MonthDay + " " + l.Time, Thread: fmtPidTid(l.PID, l.TID), Tag: l.Tag, Msg: l.Msg}
	}
	l, ok := parseLogger(raw)
	if !ok {
		return parse.LineParts{Msg: raw}
	}
	return parse.LineParts{OK: true, TS: l.TS, Thread: l.Thread, Tag: l.Tag, Msg: l.Msg}
}

// fmtPidTid renders "pid tid" the way logcat prints it (right-aligned to 5).
func fmtPidTid(pid, tid int) string {
	return pad5(pid) + " " + pad5(tid)
}

func pad5(n int) string {
	s := itoa(n)
	for len(s) < 5 {
		s = " " + s
	}
	return s
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Sniff reports whether head is the start of an Android debug log: one of
// the first few non-empty lines is a section banner with a title the
// format defines (§6.2, bannerTitle and knownSections in sections.go) or
// a LOGGER line (§6.4, loggerRe in lines.go). A banner with any other
// title is not enough: the export's Feedback.txt is framed the same way.
func Sniff(head []byte) bool {
	const maxLines = 20
	seen := 0
	for len(head) > 0 && seen < maxLines {
		var line []byte
		if i := bytes.IndexByte(head, '\n'); i >= 0 {
			line, head = head[:i], head[i+1:]
		} else {
			line, head = head, nil
		}
		line = bytes.TrimRight(line, "\r")
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		seen++
		if title, ok := bannerTitle(string(line)); ok && knownSections[title] || loggerRe.Match(line) {
			return true
		}
	}
	return false
}
