package parse

import (
	"strings"
	"testing"
	"testing/iotest"
)

// TestLineScannerReadsOverLongLines is n36: a line past MaxLine used to
// fail the whole report with "bufio.Scanner: token too long". It is read:
// the text is cut with a marker, and every line's length and advance stay
// exact, so offsets computed from them match the file.
func TestLineScannerReadsOverLongLines(t *testing.T) {
	long := strings.Repeat("a", 3*MaxLine+17)
	for _, tc := range []struct {
		name, input string
	}{
		{"middle", "first\n" + long + "\nlast\n"},
		{"crlf", "first\r\n" + long + "\r\nlast"},
		{"at eof", "first\n" + long},
		{"exactly full", "first\n" + strings.Repeat("b", MaxLine) + "\nlast\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// a reader that hands out half of what is asked exercises the
			// buffer boundaries a plain reader does not
			for _, r := range []interface{ Read([]byte) (int, error) }{strings.NewReader(tc.input), iotest.HalfReader(strings.NewReader(tc.input))} {
				sc := NewLineScanner(r)
				var offset int
				var n int
				for sc.Scan() {
					n++
					text := sc.Text()
					line := tc.input[offset : offset+sc.Length]
					if sc.Length < MaxLine && text != line {
						t.Fatalf("line %d text %.20q, file %.20q", n, text, line)
					}
					if sc.Length >= MaxLine {
						if len(text) > LongLineText+64 || !strings.HasPrefix(line, text[:LongLineText]) || !strings.Contains(text, "line truncated") {
							t.Errorf("line %d: over-long text %d bytes, %q…", n, len(text), text[len(text)-40:])
						}
					}
					offset += sc.Advance
				}
				if err := sc.Err(); err != nil {
					t.Fatal(err)
				}
				if offset != len(tc.input) {
					t.Errorf("advanced %d bytes of %d", offset, len(tc.input))
				}
				if want := strings.Count(strings.TrimSuffix(tc.input, "\n"), "\n") + 1; n != want {
					t.Errorf("%d lines, want %d", n, want)
				}
			}
		})
	}
}
