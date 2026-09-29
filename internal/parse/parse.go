package parse

import (
	"errors"
	"io"
)

// Platform names which app produced a log. It selects the Parser and
// scopes which built-in rules may fire; nothing below parse sees it
// except for display and filtering. See docs/03-system-architecture.md §18.
type Platform string

const (
	Android Platform = "android"
	IOS     Platform = "ios"
)

// ErrUnknownFormat is the sentence shown when no platform claims a file.
var ErrUnknownFormat = errors.New("This file does not look like an Android or iOS debug log.")

// Sentence is a parse failure already worded for the admin ("The log has
// no LOGGER section."). A parser returns one for what is wrong with the
// file itself; any other error it returns — a read failure, a sink that
// could not write — is raw, and ingest words it before the admin sees it
// (task 8.10).
type Sentence string

func (s Sentence) Error() string { return string(s) }

// The most one entry holds in memory while it is folded (task 8.11). A
// line that does not match the grammar continues the open entry, so a
// malformed file — or a fork whose lines stop matching — could otherwise
// fold millions of lines into one entry and hold them all. An entry that
// reaches either bound is closed, and the lines after it continue in an
// entry marked Continued that keeps the first one's level, tag, thread
// and time (task 9.2): every line keeps its number and offset in the
// sidecar, so nothing the viewer shows is lost, and the log's counts do
// not move. Real entries (a stack trace, a crash report) stay far below
// both.
const (
	MaxEntryLines = 4096
	MaxEntryText  = 1 << 20 // bytes of line text
)

// Parser turns one decompressed log into a Report plus a stream of
// entries delivered to sink. It reads line by line and never holds the
// whole file; the sink receives each entry exactly once, in file order.
type Parser interface {
	Parse(r io.Reader, sink EntrySink) (*Report, error)
}

// EntrySink receives entries as they are folded. Returning an error stops
// the parse.
type EntrySink interface {
	Entry(e *Entry) error
}

// EntryFunc adapts a function to EntrySink.
type EntryFunc func(e *Entry) error

// Entry implements EntrySink.
func (f EntryFunc) Entry(e *Entry) error { return f(e) }

// Level is a log level in the shared set every platform maps onto.
type Level uint8

const (
	LevelV Level = iota
	LevelD
	LevelI
	LevelW
	LevelE
	LevelMarker // e.g. logcat "--------- beginning of main"
)

// String is the single-letter form used in filters and the sidecar.
func (l Level) String() string {
	switch l {
	case LevelV:
		return "V"
	case LevelD:
		return "D"
	case LevelI:
		return "I"
	case LevelW:
		return "W"
	case LevelE:
		return "E"
	case LevelMarker:
		return "M"
	}
	return "?"
}

// Section says which body stream an entry belongs to. Android has both;
// iOS has one and uses SectionLogger.
type Section uint8

const (
	SectionLogger Section = 0
	SectionLogcat Section = 1
)

// Line is one physical line of a body stream with its position in the
// raw file, so the sidecar can record byte ranges without re-reading.
type Line struct {
	Number int    // 1-based line number in the file
	Offset int64  // byte offset of the line start in the file
	Length int    // bytes excluding the newline
	Text   string // the line, without its newline
}

// Entry is one logical record: a line plus any continuations folded into
// it (stack frames, wrapped text). Fields are platform-neutral.
type Entry struct {
	Section Section
	Level   Level
	Fatal   bool // logcat F mapped to E with this set

	Tag     string
	Thread  string // "main" or a numeric id as written
	Version string // app version at write time, if the format carries it
	TS      string // wall-clock as written
	TSMs    int64  // resolved epoch ms; 0 if unknown

	Msg   string // message portion of the first line
	Lines []Line // first line and its continuations, in order

	HasStack       bool
	ExceptionChain []string // fully qualified class names, outermost first
	TopAppFrame    string   // first frame under the app prefix, if any

	// Continued marks the tail of an entry that reached MaxEntryLines or
	// MaxEntryText (task 9.2): it carries the level, tag, thread and time
	// of the entry before it, and it is no occurrence of its own — the
	// analyzer gives it neither a signature nor an event.
	Continued bool
}

// LineStart is the 1-based file line of the entry's first line.
func (e *Entry) LineStart() int {
	if len(e.Lines) == 0 {
		return 0
	}
	return e.Lines[0].Number
}

// LineCount is how many physical lines the entry spans.
func (e *Entry) LineCount() int { return len(e.Lines) }

// LineParts is a raw body line split for display: the viewer shows the
// timestamp, thread, tag and message in separate columns. OK is false for
// a continuation line (a stack frame in a native dump, wrapped text),
// which is shown as message only. Marker is a logcat buffer marker.
type LineParts struct {
	OK     bool
	Marker bool
	TS     string
	Thread string
	Tag    string
	Msg    string
}

// Report is everything a parser learns from the prefix sections, in the
// generic shapes the store keeps: raw sections, key/value rows, threads,
// metrics, and the denormalized submission fields. Android-only shapes
// (jobs, power history) are simply empty on other platforms.
type Report struct {
	Platform Platform

	Sections     []RawSection
	KV           []KV
	Threads      []Thread
	Metrics      []Metric
	Jobs         []Job
	Constraints  []JobConstraint
	Dependencies []JobDependency
	PowerHistory []PowerEvent
	Warnings     []Warning
	Flags        []string

	Fields Fields

	// Derived while streaming the body.
	UTCOffsetMin int
	ContentStart int64 // ms
	ContentEnd   int64 // ms
	LineCount    int
	EntryCount   int
}

// RawSection is a prefix section's text exactly as it appeared.
type RawSection struct {
	Ordinal int
	Title   string
	Body    string
}

// KV is one key/value row; Section is e.g. "SYSINFO" or "FEATURE FLAGS/Memory".
type KV struct {
	Section string
	Key     string
	Value   string
}

// Thread maps a thread id to its name.
type Thread struct {
	ID   int
	Name string
}

// Metric is one row of a metrics tree; Split is "" for the event-level row.
type Metric struct {
	Event string
	Split string
	Count int64
	P50   int64
	P90   int64
	P99   int64
}

// Job is one row of the Android JOBS section.
type Job struct {
	ID          string
	FactoryKey  string
	QueueKey    string
	CreateTime  int64
	NextRun     int64
	RunAttempt  int
	MaxAttempts int
	Lifespan    int64
	IsRunning   bool
	MemoryOnly  bool
}

// JobConstraint is one row of the JOBS constraints subsection.
type JobConstraint struct {
	JobID      string
	FactoryKey string
	MemoryOnly bool
}

// JobDependency is one row of the JOBS dependencies subsection.
type JobDependency struct {
	JobID     string
	DependsOn string
}

// PowerEvent is one row of the Android POWER history.
type PowerEvent struct {
	At    int64
	Event string
}

// Warning records a line a section parser could not make sense of. The
// section still parses; nothing aborts.
type Warning struct {
	Section string
	Line    int
	Reason  string
}

// Fields are the denormalized columns on submissions.
type Fields struct {
	SysinfoTime    int64
	Manufacturer   string
	Model          string
	Product        string
	OSVersion      string
	OSBuild        string
	AppVersion     string
	AppVersionCode int
	BuildVariant   string
	Locale         string
	DaysInstalled  int
	FirstVersion   int
	Package        string
	TraceURL       string
}
