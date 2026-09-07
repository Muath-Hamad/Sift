package ios

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/parse"
)

func parseInput(t *testing.T, input string, opts Options) (*parse.Report, []*parse.Entry) {
	t.Helper()
	var entries []*parse.Entry
	rep, err := NewParser(opts).Parse(strings.NewReader(input), parse.EntryFunc(func(e *parse.Entry) error {
		entries = append(entries, e)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return rep, entries
}

func parseMock(t *testing.T) (*parse.Report, []*parse.Entry) {
	t.Helper()
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	return parseInput(t, string(raw), Options{AppPrefix: "App"})
}

// TestParseMock is the 2i.5 acceptance on the oracle: the offset is the
// log's true offset — 0, every timestamp being UTC (anatomy §4) — and the
// content span is the first and last timestamp exactly. The rest of the
// Report is what the earlier tasks produce, assembled in one pass.
func TestParseMock(t *testing.T) {
	rep, entries := parseMock(t)
	if rep.Platform != parse.IOS || rep.UTCOffsetMin != 0 {
		t.Errorf("platform %q offset %d", rep.Platform, rep.UTCOffsetMin)
	}
	start := time.Date(2026, 9, 5, 13, 26, 53, 658_000_000, time.UTC).UnixMilli()
	end := time.Date(2026, 9, 5, 13, 46, 50, 419_000_000, time.UTC).UnixMilli()
	if rep.ContentStart != start || rep.ContentEnd != end {
		t.Errorf("content span = %d – %d, want %d – %d", rep.ContentStart, rep.ContentEnd, start, end)
	}
	if rep.LineCount != 600 || rep.EntryCount != 578 || len(entries) != 578 {
		t.Errorf("counts = %d lines, %d entries (%d delivered); want 600, 578", rep.LineCount, rep.EntryCount, len(entries))
	}
	if len(rep.Sections) != 1 || len(rep.KV) != 16 || rep.Fields.AppVersion != "5.21.27" || rep.Fields.Model != "iPhone18,1" || len(rep.Warnings) != 0 || len(rep.Flags) != 0 {
		t.Errorf("report = sections %d kv %d fields %+v warnings %d flags %v", len(rep.Sections), len(rep.KV), rep.Fields, len(rep.Warnings), rep.Flags)
	}
	// entries arrive in file order, each line exactly once, timestamps monotonic
	next, prev := 1, int64(0)
	for _, e := range entries {
		if e.LineStart() != next {
			t.Fatalf("entry at line %d, expected %d", e.LineStart(), next)
		}
		next += e.LineCount()
		if e.TSMs < prev {
			t.Fatalf("entry at line %d goes back in time", e.LineStart())
		}
		prev = e.TSMs
	}
	if next != 601 {
		t.Errorf("entries cover lines up to %d, want 600", next-1)
	}
	// the version: none before the block names it, 5.21.27 from then on
	for _, e := range entries[:9] { // lines 1–9 precede "currentAppReleaseVersion" at line 10
		if e.Version != "" {
			t.Errorf("line %d carries version %q before the block named one", e.LineStart(), e.Version)
		}
	}
	for _, e := range entries[9:] {
		if e.Version != "5.21.27" {
			t.Fatalf("line %d carries version %q, want 5.21.27", e.LineStart(), e.Version)
		}
	}
	// the instant of a known line: L551, 13:46:49.162Z
	for _, e := range entries {
		if e.LineStart() == 551 {
			if want := time.Date(2026, 9, 5, 13, 46, 49, 162_000_000, time.UTC).UnixMilli(); e.TSMs != want {
				t.Errorf("L551 ts_ms = %d, want %d", e.TSMs, want)
			}
		}
	}
}

// TestZoneIsNeverInTheLog covers the other two 2i.5 bullets: a device in a
// non-zero, non-DST zone (Riyadh, the locale the samples carry) still logs
// UTC, so the offset stays 0; and a log "missing the zone" is every log —
// the documented rule is UTC, not a guess, and nothing is flagged.
func TestZoneIsNeverInTheLog(t *testing.T) {
	input := "2026/09/05 13:26:53:670  💛 [AppVersion.m:127 -[AppVersion startupLogging]]: Locale Identifier: ar_SA\n" +
		"2026/09/05 13:26:53:670  💛 [AppVersion.m:131 -[AppVersion startupLogging]]: Country Code: SA\n" +
		"2026/09/05 16:26:53:670  💛 [A.swift:1 f()]: three hours later\n"
	rep, entries := parseInput(t, input, Options{})
	if rep.UTCOffsetMin != 0 || len(rep.Flags) != 0 {
		t.Errorf("offset %d flags %v; want 0 and none", rep.UTCOffsetMin, rep.Flags)
	}
	if rep.ContentEnd-rep.ContentStart != 3*60*60*1000 {
		t.Errorf("span = %d ms, want three hours", rep.ContentEnd-rep.ContentStart)
	}
	if entries[2].TSMs != time.Date(2026, 9, 5, 16, 26, 53, 670_000_000, time.UTC).UnixMilli() {
		t.Errorf("the 16:26 line resolves to %d", entries[2].TSMs)
	}
}

// TestVersionFollowsLaunches: a file that rolled mid-session has no
// version until its first launch block; a later launch with another
// version takes over from its own line.
func TestVersionFollowsLaunches(t *testing.T) {
	input := "2026/09/05 13:00:00:000  💛 [A.swift:1 f()]: before any launch\n" +
		"2026/09/05 13:26:53:670  💛 [AppVersion.m:110 -[AppVersion startupLogging]]: currentAppReleaseVersion: 5.21.26\n" +
		"2026/09/05 13:26:54:000  💛 [A.swift:2 f()]: on 5.21.26\n" +
		"2026/09/06 09:00:00:000  💛 [AppVersion.m:110 -[AppVersion startupLogging]]: currentAppReleaseVersion: 5.21.27\n" +
		"2026/09/06 09:00:01:000  💛 [A.swift:3 f()]: on 5.21.27\n"
	rep, entries := parseInput(t, input, Options{})
	got := []string{}
	for _, e := range entries {
		got = append(got, e.Version)
	}
	if want := ",5.21.26,5.21.26,5.21.27,5.21.27"; strings.Join(got, ",") != want {
		t.Errorf("versions = %q, want %q", strings.Join(got, ","), want)
	}
	if rep.Fields.AppVersion != "5.21.26" || len(rep.Sections) != 2 {
		t.Errorf("submission version %q sections %d; want the first block's 5.21.26 and two sections", rep.Fields.AppVersion, len(rep.Sections))
	}
}

func TestParseRefusesAFileWithoutEntries(t *testing.T) {
	_, err := NewParser(Options{}).Parse(strings.NewReader("just text\nno entries\n"), parse.EntryFunc(func(*parse.Entry) error { return nil }))
	if err != ErrNoEntries {
		t.Errorf("err = %v, want ErrNoEntries", err)
	}
	if _, err := NewParser(Options{}).Parse(strings.NewReader(""), parse.EntryFunc(func(*parse.Entry) error { return nil })); err != ErrNoEntries {
		t.Errorf("empty: err = %v", err)
	}
}

// TestSyntheticFixtureParses: the uncaught-exception fixture parses end to
// end with one stacked entry, and the chain survives the assembled path.
func TestSyntheticFixtureParses(t *testing.T) {
	raw, err := os.ReadFile(exceptionPath)
	if err != nil {
		t.Fatal(err)
	}
	rep, entries := parseInput(t, string(raw), Options{AppPrefix: "App"})
	if rep.EntryCount != 61 || rep.LineCount != 88 {
		t.Errorf("counts = %d entries %d lines; want 61, 88", rep.EntryCount, rep.LineCount)
	}
	last := entries[len(entries)-1]
	if !last.HasStack || len(last.ExceptionChain) != 1 || last.Version != "5.21.27" {
		t.Errorf("crash entry = %+v", last)
	}
	if rep.ContentEnd != last.TSMs {
		t.Errorf("content_end %d must be the crash line's instant %d", rep.ContentEnd, last.TSMs)
	}
}

// joinedMock is the mock cut into three members behind file banners, the
// way ingest joins a report's logs (task 2i.7): lines 1–300 as the main
// app, 301–450 as the share extension, 451–600 as the notification
// extension.
func joinedMock(t *testing.T, order ...int) (string, []string) {
	t.Helper()
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(strings.TrimSuffix(string(raw), "\n"), "\n")
	parts := []string{strings.Join(lines[:300], ""), strings.Join(lines[300:450], ""), strings.Join(lines[450:], "") + "\n"}
	names := []string{
		"com.example.app 2026-09-05--13-26-53-658.log",
		"com.example.app.shareextension 2026-09-07--10-36-07-198.log",
		"com.example.app.SignalNSE 2026-09-05--13-26-48-346.log",
	}
	if len(order) == 0 {
		order = []int{0, 1, 2}
	}
	var b strings.Builder
	var used []string
	for _, i := range order {
		b.WriteString(parse.FileBanner(names[i]) + "\n")
		b.WriteString(parts[i])
		used = append(used, names[i])
	}
	return b.String(), used
}

func TestFileBannersNameProcessesAndSections(t *testing.T) {
	text, names := joinedMock(t)
	var entries []*parse.Entry
	rep, err := NewParser(Options{}).Parse(strings.NewReader(text), parse.EntryFunc(func(e *parse.Entry) error {
		cp := *e
		entries = append(entries, &cp)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if rep.LineCount != 603 || rep.EntryCount != 578 || len(entries) != 578 {
		t.Errorf("lines %d entries %d/%d", rep.LineCount, rep.EntryCount, len(entries))
	}
	var titles []string
	for _, s := range rep.Sections {
		titles = append(titles, s.Title)
	}
	if strings.Join(titles, "|") != "FILE "+names[0]+"|LAUNCH|FILE "+names[1]+"|FILE "+names[2] {
		t.Errorf("sections = %v", titles)
	}
	if rep.Sections[0].Body != "Process: main\nFile: "+names[0] {
		t.Errorf("file section body = %q", rep.Sections[0].Body)
	}
	if len(rep.Threads) != 3 || rep.Threads[0].Name != "main" || rep.Threads[1].Name != "SAE" || rep.Threads[2].Name != "NSE" ||
		rep.Threads[2].ID != int(parse.ThreadID(parse.SectionLogger, "NSE")) {
		t.Errorf("threads = %+v", rep.Threads)
	}
	procs := map[string]int{}
	for _, e := range entries {
		procs[e.Thread]++
		n := e.LineStart()
		switch {
		case n == 1 || n == 302 || n == 453:
			t.Errorf("banner line %d became an entry", n)
		case n < 302 && e.Thread != "main", n > 302 && n < 453 && e.Thread != "SAE", n > 453 && e.Thread != "NSE":
			t.Errorf("line %d has thread %q", n, e.Thread)
		}
		// a file starts without a version until its own launch block
		if n > 302 && e.Version != "" {
			t.Errorf("line %d carries version %q from another file", n, e.Version)
		}
		if n > 10 && n < 302 && e.Version != "5.21.27" {
			t.Errorf("line %d: version %q", n, e.Version)
		}
	}
	if procs["main"] == 0 || procs["SAE"] == 0 || procs["NSE"] == 0 {
		t.Errorf("entries per process = %v", procs)
	}
	// kv rows name the process and the file for each FILE section
	n := 0
	for _, kv := range rep.KV {
		if strings.HasPrefix(kv.Section, "FILE ") {
			n++
		}
	}
	if n != 6 {
		t.Errorf("FILE kv rows = %d, want 6", n)
	}
}

// TestSpanIsEarliestToLatest: joined files need not be in time order, so
// the content span is the earliest and latest instants, not the first and
// last lines.
func TestSpanIsEarliestToLatest(t *testing.T) {
	text, _ := joinedMock(t, 2, 0)
	rep, err := NewParser(Options{}).Parse(strings.NewReader(text), parse.EntryFunc(func(*parse.Entry) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 9, 5, 13, 26, 53, 658e6, time.UTC).UnixMilli()
	end := time.Date(2026, 9, 5, 13, 46, 50, 419e6, time.UTC).UnixMilli()
	if rep.ContentStart != start || rep.ContentEnd != end {
		t.Errorf("span %d–%d, want %d–%d", rep.ContentStart, rep.ContentEnd, start, end)
	}
}

func TestProcessOf(t *testing.T) {
	for name, want := range map[string]string{
		"com.example.app 2026-09-05--13-26-53-658.log":                "main",
		"folder/com.example.app 2026-09-05--13-26-53-658.log":         "main",
		"com.example.app.SignalNSE 2026-09-05--13-26-48-346.log":      "NSE",
		"com.example.app.shareextension 2026-09-07--10-36-07-198.log": "SAE",
		"whatever.log": "main",
	} {
		if got := processOf(name); got != want {
			t.Errorf("processOf(%q) = %q, want %q", name, got, want)
		}
	}
}
