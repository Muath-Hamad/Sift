package ios

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

type section struct {
	title string
	start int
	body  string
}

func splitAll(t *testing.T, input []byte) (int, []section, []parse.Line) {
	t.Helper()
	var secs []section
	var lines []parse.Line
	n, err := split(bytes.NewReader(input), splitEvents{
		Section: func(title string, start int, body string) error {
			secs = append(secs, section{title, start, body})
			return nil
		},
		Body: func(l parse.Line) error { lines = append(lines, l); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return n, secs, lines
}

// TestSplitMock is the 2i.1 acceptance on the oracle: the documented
// block — one launch block, anatomy §7 — in order, and every physical
// line delivered with a byte range that reads back the line exactly.
func TestSplitMock(t *testing.T) {
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	n, secs, lines := splitAll(t, raw)
	if n != 600 || len(lines) != 600 {
		t.Fatalf("lines = %d / %d, want 600", n, len(lines))
	}
	if len(secs) != 1 {
		t.Fatalf("sections = %d, want 1: %+v", len(secs), secs)
	}
	s := secs[0]
	if s.title != "LAUNCH" || s.start != 8 {
		t.Errorf("section = %q at line %d, want LAUNCH at 8", s.title, s.start)
	}
	body := strings.Split(s.body, "\n")
	if len(body) != 16 || body[0] != "firstAppVersion: 5.21.11" || body[15] != "Build Date/Time: Wed Aug 19 12:48:03 UTC 2026" {
		t.Errorf("block body = %d lines, first %q, last %q", len(body), body[0], body[len(body)-1])
	}
	if body[9] != "iOS Version: 26.6.1 (23G83)" || body[13] != "Device Model: iPhone (iPhone18,1; V53AP)" {
		t.Errorf("block rows 10 and 14 = %q, %q", body[9], body[13])
	}
	// byte ranges read back the raw line; offsets are contiguous
	var next int64
	for _, l := range lines {
		if l.Offset != next {
			t.Fatalf("line %d starts at %d, expected %d", l.Number, l.Offset, next)
		}
		got := string(raw[l.Offset : l.Offset+int64(l.Length)])
		if got != l.Text {
			t.Fatalf("line %d: range reads %q, text is %q", l.Number, got, l.Text)
		}
		next = l.Offset + int64(l.Length) + 1
	}
	if lines[599].Text != "2026/09/05 13:46:50:419  💛 [TokenRefreshManager.swift:32 tryToRefreshToken(request:remainingRetryCount:tokenRefreshRetryCount:error:networkManager:)]: Refreshed access token successfully" {
		t.Errorf("last line = %q", lines[599].Text)
	}
}

// TestLookAlikeIsNotABlock: a line that carries a launch-block key in its
// message but comes from elsewhere (mock L238, TSAccountManager) must not
// open a block, and a block interrupted by another line ends there.
func TestLookAlikeIsNotABlock(t *testing.T) {
	input := "2026/09/05 13:26:54:529  💛 [TSAccountManager.swift:171 updateAccountAttributesIfNecessaryAttempt()]: Skipping; lastAppVersion: Optional(\"x.x.x.2\"), currentAppVersion: 5.21.27\n" +
		"2026/09/05 13:26:53:670  💛 [AppVersion.m:108 -[AppVersion startupLogging]]: firstAppVersion: 5.21.11\n" +
		"2026/09/05 13:26:53:670  💛 [AppVersion.m:109 -[AppVersion startupLogging]]: lastAppVersion: 5.21.27\n" +
		"2026/09/05 13:26:53:671  💛 [Other.swift:1 f()]: firstAppVersion: not a block line\n" +
		"2026/09/05 13:26:53:672  💛 [AppVersion.m:123 -[AppVersion startupLogging]]: iOS Version: 26.6.1 (23G83)\n"
	_, secs, _ := splitAll(t, []byte(input))
	if len(secs) != 2 {
		t.Fatalf("sections = %+v, want the block then a second one after the interruption", secs)
	}
	if secs[0].title != "LAUNCH" || secs[0].start != 2 || secs[0].body != "firstAppVersion: 5.21.11\nlastAppVersion: 5.21.27" {
		t.Errorf("first = %+v", secs[0])
	}
	if secs[1].title != "LAUNCH 2" || secs[1].start != 5 || secs[1].body != "iOS Version: 26.6.1 (23G83)" {
		t.Errorf("second = %+v", secs[1])
	}
}

// TestTwoLaunchesAreTwoSections: the file for 5 September holds eight
// launches; two copies of the mock's block must come back as LAUNCH and
// LAUNCH 2, in order, with the right start lines.
func TestTwoLaunchesAreTwoSections(t *testing.T) {
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	first := bytes.Join(bytes.Split(raw, []byte("\n"))[:60], []byte("\n"))
	input := append(append(append([]byte{}, first...), '\n'), first...)
	input = append(input, '\n')
	_, secs, lines := splitAll(t, input)
	if len(lines) != 120 || len(secs) != 2 || secs[0].title != "LAUNCH" || secs[0].start != 8 || secs[1].title != "LAUNCH 2" || secs[1].start != 68 {
		t.Errorf("lines %d, sections %+v", len(lines), secs)
	}
}

func TestSplitEdges(t *testing.T) {
	// empty input
	n, secs, lines := splitAll(t, nil)
	if n != 0 || len(secs) != 0 || len(lines) != 0 {
		t.Errorf("empty: %d %d %d", n, len(secs), len(lines))
	}
	// CRLF: Length counts the CR, Text drops it, offsets stay exact
	crlf := "2026/09/05 13:26:53:670  💛 [AppVersion.m:108 -[AppVersion startupLogging]]: firstAppVersion: 5.21.11\r\n    continuation\r\nlast line without newline"
	n, secs, lines = splitAll(t, []byte(crlf))
	if n != 3 || len(lines) != 3 || lines[0].Text != strings.SplitN(crlf, "\r\n", 2)[0] || lines[0].Length != len(lines[0].Text)+1 || lines[2].Text != "last line without newline" {
		t.Errorf("crlf: n=%d lines=%+v", n, lines)
	}
	if len(secs) != 1 || secs[0].body != "firstAppVersion: 5.21.11" {
		t.Errorf("crlf sections = %+v", secs)
	}
	if lines[2].Offset+int64(lines[2].Length) != int64(len(crlf)) {
		t.Errorf("last line range does not end at EOF: %d+%d vs %d", lines[2].Offset, lines[2].Length, len(crlf))
	}
	// a block that ends the file is still flushed
	n, secs, _ = splitAll(t, []byte("2026/09/05 13:26:53:670  💛 [AppVersion.m:138 -[AppVersion startupLogging]]: Device Model: iPhone (iPhone18,1; V53AP)"))
	if n != 1 || len(secs) != 1 || secs[0].body != "Device Model: iPhone (iPhone18,1; V53AP)" {
		t.Errorf("eof block: %d %+v", n, secs)
	}
	// a body error stops the split
	_, err := split(strings.NewReader("a\nb\n"), splitEvents{Body: func(parse.Line) error { return os.ErrClosed }})
	if err != os.ErrClosed {
		t.Errorf("body error not propagated: %v", err)
	}
}
