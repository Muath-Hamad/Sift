package android

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Line grammars from docs/03-system-architecture.md §6.4 (LOGGER) and §6.5
// (LOGCAT). Compiled once. Both parse functions are total: any input
// returns ok=false rather than panicking, which the fuzz tests enforce.

var (
	loggerRe = regexp.MustCompile(`^\[([^\]]+)\] \[(.{5})\] (\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3} \S+) ([VDIWE]) ([^:]*): (.*)$`)
	logcatRe = regexp.MustCompile(`^(\d\d-\d\d) (\d\d:\d\d:\d\d\.\d{3}) +(\d+) +(\d+) ([VDIWEF]) (.*?) *: (.*)$`)
	// logcatScrubbedRe is a threadtime line whose "tag: " lost its colon to
	// the app's scrubber: its crude e-mail pattern eats "ViewRootImpl@1a2b3c[MainActivity]:"
	// whole and leaves "V...@..." (docs/reference/signal-debuglog-anatomy.md
	// §8). The first token is the tag and the rest the message, so the line
	// keeps its own time, pid, tid and level instead of hanging off the entry
	// before it; 56 of the oracle's 200 LOGCAT lines are of this kind. Two
	// more (L553, L638) carry a scrubbed tag but a ": " later in the
	// message, so logcatRe takes them: 58 scrubbed tags in all.
	logcatScrubbedRe = regexp.MustCompile(`^(\d\d-\d\d) (\d\d:\d\d:\d\d\.\d{3}) +(\d+) +(\d+) ([VDIWEF]) (\S+) ?(.*)$`)
)

const logcatMarkerPrefix = "--------- beginning of "

// loggerLine is one parsed LOGGER line.
type loggerLine struct {
	Version string
	Thread  string // "main" or the numeric id, trimmed
	TS      string // "2021-10-05 13:12:44.517 EDT"
	Level   parse.Level
	Tag     string
	Msg     string
}

// parseLogger matches a LOGGER line. Non-matching lines are continuations.
func parseLogger(s string) (loggerLine, bool) {
	m := loggerRe.FindStringSubmatch(s)
	if m == nil {
		return loggerLine{}, false
	}
	lvl, _ := levelOf(m[4])
	return loggerLine{
		Version: m[1],
		Thread:  strings.TrimSpace(m[2]),
		TS:      m[3],
		Level:   lvl,
		Tag:     m[5],
		Msg:     m[6],
	}, true
}

// logcatLine is one parsed LOGCAT (threadtime) line.
type logcatLine struct {
	MonthDay string // "10-05"
	Time     string // "13:18:02.230"
	PID      int
	TID      int
	Level    parse.Level
	Fatal    bool // level F, mapped to E
	Tag      string
	Msg      string
}

// parseLogcat matches a LOGCAT line. Buffer markers are not lines: check
// isLogcatMarker first.
func parseLogcat(s string) (logcatLine, bool) {
	m := logcatRe.FindStringSubmatch(s)
	if m == nil {
		m = logcatScrubbedRe.FindStringSubmatch(s)
	}
	if m == nil {
		return logcatLine{}, false
	}
	pid, err1 := strconv.Atoi(m[3])
	tid, err2 := strconv.Atoi(m[4])
	if err1 != nil || err2 != nil {
		return logcatLine{}, false
	}
	lvl, fatal := levelOf(m[5])
	return logcatLine{
		MonthDay: m[1],
		Time:     m[2],
		PID:      pid,
		TID:      tid,
		Level:    lvl,
		Fatal:    fatal,
		Tag:      m[6],
		Msg:      m[7],
	}, true
}

// isLogcatMarker recognises "--------- beginning of <buffer>".
func isLogcatMarker(s string) bool {
	return strings.HasPrefix(s, logcatMarkerPrefix)
}

// levelOf maps a level letter; F is fatal, reported as E with the flag.
func levelOf(letter string) (parse.Level, bool) {
	switch letter {
	case "V":
		return parse.LevelV, false
	case "D":
		return parse.LevelD, false
	case "I":
		return parse.LevelI, false
	case "W":
		return parse.LevelW, false
	case "E":
		return parse.LevelE, false
	case "F":
		return parse.LevelE, true
	}
	return parse.LevelV, false
}
