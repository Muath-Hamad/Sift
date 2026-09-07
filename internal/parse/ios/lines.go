package ios

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// The line grammar (task 2i.3) from docs/reference/ios-debuglog-anatomy.md
// §3–§5. An entry line is the 23-character UTC timestamp, two spaces, one
// level emoji, one space, and then one of three forms:
//
//	[File:Line Function]: Message     the usual form; Function may hold "]"
//	[Path:Line] Message               libsignal's Rust logger, no colon
//	Message                           no location at all
//
// Everything else is a continuation of the entry before it. Both parse
// functions are total: any input returns ok=false rather than panicking,
// which the fuzz tests enforce.

var (
	entryRe    = regexp.MustCompile(`^(\d{4}/\d\d/\d\d \d\d:\d\d:\d\d:\d{3})  (💛|🧡|❤️|💚|💙) (.*)$`)
	locColonRe = regexp.MustCompile(`^\[([^\[\]:]+):(\d+)(?: (.*?))?\]: (.*)$`)
	locSpaceRe = regexp.MustCompile(`^\[([^\[\]:]+):(\d+)\] (.*)$`)
)

// locForm says which of the three shapes a line took.
type locForm uint8

const (
	formBare  locForm = iota // no location
	formColon                // [File:Line Function]: Message
	formSpace                // [Path:Line] Message
)

// line is one parsed entry line.
type line struct {
	TS    string      // "2026/09/05 13:26:53:658", UTC
	Level parse.Level // from the emoji
	Emoji string
	Form  locForm
	File  string // "AppDelegate.m", "rust/protocol/src/sealed_sender.rs"; "" for formBare
	Line  int    // source line; 0 for formBare
	Func  string // "-[AppDelegate application:didFinishLaunchingWithOptions:]", "initFieldTrials(_:)", "cachedConfig", or ""
	Msg   string // may be empty
}

// parseLine matches an entry line. Non-matching lines are continuations.
func parseLine(s string) (line, bool) {
	m := entryRe.FindStringSubmatch(s)
	if m == nil {
		return line{}, false
	}
	l := line{TS: m[1], Emoji: m[2], Level: levelOf(m[2])}
	rest := m[3]
	if lm := locColonRe.FindStringSubmatch(rest); lm != nil {
		l.Form = formColon
		l.File, l.Func, l.Msg = lm[1], lm[3], lm[4]
		l.Line, _ = strconv.Atoi(lm[2])
		return l, true
	}
	if lm := locSpaceRe.FindStringSubmatch(rest); lm != nil {
		l.Form = formSpace
		l.File, l.Msg = lm[1], lm[3]
		l.Line, _ = strconv.Atoi(lm[2])
		return l, true
	}
	l.Form, l.Msg = formBare, rest
	return l, true
}

// levelOf maps the emoji onto the shared level set (anatomy §5). ❤️ is
// two code points; the regexp alternation already normalised the match.
func levelOf(emoji string) parse.Level {
	switch emoji {
	case "💛":
		return parse.LevelI
	case "🧡":
		return parse.LevelW
	case "❤️":
		return parse.LevelE
	case "💚":
		return parse.LevelD
	case "💙":
		return parse.LevelV
	}
	return parse.LevelV
}

// Tag is the entry's tag: the location's file name without its directory
// and extension (anatomy §11.6, DECISIONS). "AppDelegate.m" → "AppDelegate",
// "rust/protocol/src/sealed_sender.rs" → "sealed_sender". Empty for a
// line without a location.
func (l line) Tag() string {
	f := l.File
	if i := strings.LastIndexByte(f, '/'); i >= 0 {
		f = f[i+1:]
	}
	if i := strings.LastIndexByte(f, '.'); i > 0 {
		f = f[:i]
	}
	return f
}

// Split breaks a raw body line into display parts for the lines API. iOS
// has no thread, so that column stays empty; a continuation line is
// message only.
func Split(_ parse.Section, raw string) parse.LineParts {
	l, ok := parseLine(raw)
	if !ok {
		return parse.LineParts{Msg: raw}
	}
	return parse.LineParts{OK: true, TS: l.TS, Tag: l.Tag(), Msg: l.Msg}
}
