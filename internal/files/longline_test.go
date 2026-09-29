package files

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// TestReadLinesCutsAnOverLongLine (task 9.8): a line of parse.MaxLine and
// over comes back as its LongLineText-byte head and the parser's marker,
// exactly what the parser gave the entry; shorter lines come back whole.
func TestReadLinesCutsAnOverLongLine(t *testing.T) {
	long := bytes.Repeat([]byte("y"), parse.MaxLine+7)
	file := append(append([]byte("short\n"), long...), "\nafter\r\n"...)
	recs := []LineRec{
		{Offset: 0, Length: 5},
		{Offset: 6, Length: uint32(len(long))},
		{Offset: uint32(6 + len(long) + 1), Length: 6},
	}
	got, err := ReadLines(bytes.NewReader(file), recs)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "short" || got[2] != "after" {
		t.Errorf("short lines = %q %q", got[0], got[2])
	}
	want := strings.Repeat("y", parse.LongLineText) + parse.LongLineMarker(len(long))
	if got[1] != want {
		t.Errorf("long line = %d bytes ending %q, want the %d-byte head and the marker", len(got[1]), got[1][len(got[1])-40:], parse.LongLineText)
	}
}
