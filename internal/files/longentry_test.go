package files

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// TestLinesPastTheU16AreReachable is n35: an entry record keeps its line
// count in a u16, so an entry of more than 65 535 lines (an index written
// before the parsers bounded entries, task 8.11) hid every line after the
// 65 535th from EntryLines, Line, Locate and Scan. The count is recovered
// from the line table; the file format is unchanged.
func TestLinesPastTheU16AreReachable(t *testing.T) {
	const n = 70_000
	dir := t.TempDir()
	var log bytes.Buffer
	lines := make([]parse.Line, 0, n)
	for i := 1; i <= n; i++ {
		text := "line " + strconv.Itoa(i)
		lines = append(lines, parse.Line{Number: i, Offset: int64(log.Len()), Length: len(text), Text: text})
		log.WriteString(text + "\n")
	}
	tail := "after"
	tailLine := parse.Line{Number: n + 1, Offset: int64(log.Len()), Length: len(tail), Text: tail}
	log.WriteString(tail + "\n")
	logPath := filepath.Join(dir, "log.txt")
	if err := os.WriteFile(logPath, log.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	idxPath := filepath.Join(dir, "log.idx")
	w, err := NewIndexWriter(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []*parse.Entry{
		{Section: parse.SectionLogger, Level: parse.LevelE, Tag: "T", TS: "x", Lines: lines},
		{Section: parse.SectionLogger, Level: parse.LevelI, Tag: "T", TS: "y", Lines: []parse.Line{tailLine}},
	} {
		if err := w.Entry(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Finish(0); err != nil {
		t.Fatal(err)
	}

	ix, err := OpenIndex(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := ix.Entry(0); e.LineCount != n {
		t.Errorf("entry 0 spans %d lines, want %d", e.LineCount, n)
	}
	if got := len(ix.EntryLines(0)); got != n {
		t.Errorf("EntryLines(0) = %d lines, want %d", got, n)
	}
	if rec, ok := ix.Line(n); !ok || rec.Entry != 0 {
		t.Errorf("Line(%d) = %+v %v", n, rec, ok)
	}
	if i, ok := ix.EntryAt(n + 1); !ok || i != 1 {
		t.Errorf("EntryAt(%d) = %d %v, want entry 1", n+1, i, ok)
	}
	if e, pos, ok := ix.Locate(Filter{Section: parse.SectionLogger}, n-1); !ok || e != 0 || pos != 0 {
		t.Errorf("Locate(%d) = %d %d %v", n-1, e, pos, ok)
	}
	f, err := os.Open(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := []byte("line " + strconv.Itoa(n-1))
	m, _, err := ix.Scan(f, parse.SectionLogger, 10, func(l []byte) bool { return bytes.Equal(l, want) })
	if err != nil || len(m) != 1 || m[0].N != n-1 {
		t.Errorf("Scan for line %d = %+v %v", n-1, m, err)
	}
}
