package ios

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// foldAll runs the splitter into a folder and returns the entries.
func foldAll(t *testing.T, input []byte, appPrefix string) []*parse.Entry {
	t.Helper()
	var out []*parse.Entry
	f := &folder{appPrefix: appPrefix, sink: parse.EntryFunc(func(e *parse.Entry) error { out = append(out, e); return nil })}
	if _, err := split(bytes.NewReader(input), splitEvents{Body: f.line}); err != nil {
		t.Fatal(err)
	}
	if err := f.flush(); err != nil {
		t.Fatal(err)
	}
	return out
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestFoldMock: 578 entries, the 22 continuation lines on their entries,
// no stacks, tags and levels carried over.
func TestFoldMock(t *testing.T) {
	entries := foldAll(t, readFixture(t, mockPath), "App")
	if len(entries) != 578 {
		t.Fatalf("entries = %d, want 578", len(entries))
	}
	lines := 0
	for _, e := range entries {
		lines += e.LineCount()
		if e.HasStack || len(e.ExceptionChain) != 0 || e.TopAppFrame != "" {
			t.Errorf("entry at line %d claims a stack: %+v", e.LineStart(), e)
		}
		if e.Section != parse.SectionLogger || e.Thread != "" || e.Fatal {
			t.Errorf("entry at line %d: section %d thread %q fatal %v", e.LineStart(), e.Section, e.Thread, e.Fatal)
		}
	}
	if lines != 600 {
		t.Errorf("lines covered = %d, want 600", lines)
	}
	first := entries[0]
	if first.LineStart() != 1 || first.Level != parse.LevelW || first.Tag != "AppDelegate" || first.TS != "2026/09/05 13:26:53:658" || first.TSMs != time.Date(2026, 9, 5, 13, 26, 53, 658_000_000, time.UTC).UnixMilli() {
		t.Errorf("first entry = %+v", first)
	}
	var dump *parse.Entry
	for _, e := range entries {
		if e.LineStart() == 551 {
			dump = e
		}
	}
	if dump == nil || dump.LineCount() != 23 || dump.Level != parse.LevelW || dump.Tag != "HTTPUtils" || !strings.HasPrefix(dump.Lines[1].Text, "    \"Content-Length\"") {
		t.Errorf("the header dump at 551 = %+v", dump)
	}
	if e := entries[577]; e.LineStart() != 600 || e.LineCount() != 1 {
		t.Errorf("last entry = %+v", e)
	}
}

// TestFoldUncaughtException is the 2i.4 acceptance on the synthetic
// fixture: the five handler lines and the stack fold into one entry with
// the chain and the top app frame, and the next line is its own entry.
func TestFoldUncaughtException(t *testing.T) {
	raw := readFixture(t, exceptionPath)
	after := "2026/09/05 13:27:12:400  💛 [AppDelegate.m:205 -[AppDelegate application:didFinishLaunchingWithOptions:]]: application: didFinishLaunchingWithOptions.\n"
	entries := foldAll(t, append(append([]byte{}, raw...), []byte(after)...), "App")
	if len(entries) != 62 { // 60 real lines are 60 entries, the report is 1, the relaunch 1
		t.Fatalf("entries = %d, want 62", len(entries))
	}
	crash := entries[60]
	if crash.LineStart() != 61 || crash.LineCount() != 28 || crash.Level != parse.LevelE || crash.Tag != "AppDelegate" {
		t.Errorf("crash entry = start %d count %d level %s tag %q", crash.LineStart(), crash.LineCount(), crash.Level, crash.Tag)
	}
	if !crash.HasStack || strings.Join(crash.ExceptionChain, ",") != "NSInvalidArgumentException" {
		t.Errorf("stack %v chain %v", crash.HasStack, crash.ExceptionChain)
	}
	if crash.TopAppFrame != "-[ConversationViewController updateNavigationTitle]" {
		t.Errorf("top_app_frame = %q", crash.TopAppFrame)
	}
	if !strings.HasPrefix(crash.Msg, "exception: ") {
		t.Errorf("msg = %q", crash.Msg)
	}
	if next := entries[61]; next.LineCount() != 1 || next.Tag != "AppDelegate" || next.Level != parse.LevelI {
		t.Errorf("the line after the report must be its own entry: %+v", next)
	}
	// no app prefix: the top frame falls back to the first frame
	entries = foldAll(t, raw, "")
	if e := entries[60]; e.TopAppFrame != "__exceptionPreprocess" {
		t.Errorf("fallback top frame = %q", e.TopAppFrame)
	}
	// a prefix that matches nothing also falls back
	entries = foldAll(t, raw, "Nope")
	if e := entries[60]; e.TopAppFrame != "__exceptionPreprocess" {
		t.Errorf("unmatched prefix top frame = %q", e.TopAppFrame)
	}
}

// TestTwoCrashesAreTwoEntries: back-to-back reports stay separate.
func TestTwoCrashesAreTwoEntries(t *testing.T) {
	raw := readFixture(t, exceptionPath)
	block := string(raw[bytes.Index(raw, []byte("2026/09/05 13:27:12:004")):])
	second := strings.ReplaceAll(strings.ReplaceAll(block, "13:27:12:004", "13:27:12:900"), "13:27:12:005", "13:27:12:901")
	second = strings.Replace(second, "name: NSInvalidArgumentException", "name: NSRangeException", 1)
	entries := foldAll(t, []byte(block+second), "App")
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if strings.Join(entries[0].ExceptionChain, ",") != "NSInvalidArgumentException" || strings.Join(entries[1].ExceptionChain, ",") != "NSRangeException" {
		t.Errorf("chains = %v / %v", entries[0].ExceptionChain, entries[1].ExceptionChain)
	}
	if entries[0].LineCount() != 28 || entries[1].LineCount() != 28 || !entries[1].HasStack {
		t.Errorf("counts %d / %d, stack %v", entries[0].LineCount(), entries[1].LineCount(), entries[1].HasStack)
	}
	// more than 2 s apart the handler lines are separate entries
	late := strings.ReplaceAll(block, "13:27:12:005", "13:27:15:000")
	if n := len(foldAll(t, []byte(late), "App")); n != 2 {
		t.Errorf("a handler line 3 s later must start a new entry: got %d entries", n)
	}
}

// TestJoinedStackWithoutQuotes: owsFail logs Thread.callStackSymbols
// joined by newlines — frames without the NSArray quoting — on an error
// line whose message is the first frame.
func TestJoinedStackWithoutQuotes(t *testing.T) {
	input := "2026/09/05 13:30:00:000  ❤️ [OWSSwiftUtils.swift:68 owsFail(_:file:function:line:)]: 0   App                                 0x0000000104b0f1e0 -[SignalApp presentConversationForThread:animated:] + 412\n" +
		"1   UIKitCore                           0x00000001a5a8e04c -[UIApplication _run] + 888\n" +
		"2   dyld                                0x00000001c2f4c268 start + 2192\n" +
		"2026/09/05 13:30:00:001  ❤️ [OWSSwiftUtils.swift:69 owsFail(_:file:function:line:)]: Assertion failed: boom\n"
	entries := foldAll(t, []byte(input), "App")
	if len(entries) != 2 || entries[0].LineCount() != 3 || !entries[0].HasStack || entries[0].TopAppFrame != "-[SignalApp presentConversationForThread:animated:]" || len(entries[0].ExceptionChain) != 0 {
		t.Errorf("joined stack: %+v", entries[0])
	}
	if entries[1].HasStack || entries[1].LineCount() != 1 {
		t.Errorf("the assertion line is not a stack: %+v", entries[1])
	}
}

func TestFoldStartsMidEntry(t *testing.T) {
	entries := foldAll(t, []byte("    \"Content-Length\" =     (\n2026/09/05 13:26:53:658  💛 [A.swift:1 f()]: x\n"), "")
	if len(entries) != 2 || entries[0].Level != parse.LevelV || entries[0].LineCount() != 1 || entries[1].Tag != "A" {
		t.Errorf("orphan continuation: %+v", entries)
	}
}

func TestNaiveMs(t *testing.T) {
	if ms, ok := naiveMs("2026/09/05 13:26:53:658"); !ok || ms != time.Date(2026, 9, 5, 13, 26, 53, 658_000_000, time.UTC).UnixMilli() {
		t.Errorf("naiveMs = %d %v", ms, ok)
	}
	for _, bad := range []string{"", "2026/09/05 13:26:53.658", "2026-09-05 13:26:53:658", "2026/09/05 13:26:53:65", "2026/13/05 13:26:53:658"} {
		if _, ok := naiveMs(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}
