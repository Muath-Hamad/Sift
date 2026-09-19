package android

import (
	"bytes"
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// flood is a log whose one LOGGER entry is followed by n lines that do not
// match the grammar — the shape that made a 40 MB upload cost 1.5 GB and
// crash-loop the service (task 8.11). It is generated as it is read, so
// the test itself holds nothing.
type flood struct {
	head []byte
	line []byte
	n    int
}

func (f *flood) Read(p []byte) (int, error) {
	w := 0
	if len(f.head) > 0 {
		c := copy(p, f.head)
		f.head = f.head[c:]
		w += c
	}
	for f.n > 0 && len(p)-w >= len(f.line) {
		w += copy(p[w:], f.line)
		f.n--
	}
	if w == 0 && f.n == 0 {
		return 0, io.EOF
	}
	return w, nil
}

// peakHeap samples HeapInuse while run runs and returns the highest value.
func peakHeap(run func()) uint64 {
	runtime.GC()
	var peak atomic.Uint64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			if m.HeapInuse > peak.Load() {
				peak.Store(m.HeapInuse)
			}
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	run()
	close(stop)
	wg.Wait()
	return peak.Load()
}

// TestContinuationFloodIsBounded is 8.11's acceptance for Android: 20 M
// continuation lines (40 MB) parse inside the 40 MB per-worker budget,
// every line still reaches the sink with its number, and no entry holds
// more than parse.MaxEntryLines.
func TestContinuationFloodIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: the 40 MB flood")
	}
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(raw, []byte("========= LOGGER =========="))
	if i < 0 {
		t.Fatal("no LOGGER banner in the mock")
	}
	nl := bytes.IndexByte(raw[i:], '\n')
	first := bytes.IndexByte(raw[i+nl+1:], '\n')
	head := raw[:i+nl+1+first+1] // the prefix, the banner and one LOGGER line
	const n = 20_000_000

	var entries, lines, biggest, next int
	ordered := true
	var perr error
	peak := peakHeap(func() {
		_, perr = NewParser(Options{}).Parse(&flood{head: head, line: []byte("x\n"), n: n}, parse.EntryFunc(func(e *parse.Entry) error {
			entries++
			lines += len(e.Lines)
			biggest = max(biggest, len(e.Lines))
			if e.LineStart() <= next {
				ordered = false
			}
			next = e.LineStart() + len(e.Lines) - 1
			return nil
		}))
	})
	if perr != nil {
		t.Fatal(perr)
	}
	t.Logf("%d flood lines: %d entries, peak heap %.1f MB", n, entries, float64(peak)/(1<<20))
	if biggest > parse.MaxEntryLines {
		t.Errorf("an entry holds %d lines, bound %d", biggest, parse.MaxEntryLines)
	}
	if !ordered {
		t.Error("entries are out of file order")
	}
	loggerLines := n + 1
	if lines < loggerLines {
		t.Errorf("the sink saw %d lines, want at least the %d LOGGER lines", lines, loggerLines)
	}
	if peak > 40<<20 {
		t.Errorf("peak heap %.1f MB, budget 40 MB", float64(peak)/(1<<20))
	}
}

// TestFoldSplitsAnEntryAtItsBound: the line after the bound starts a
// continuation-only entry, and text bytes bound an entry as well as lines.
func TestFoldSplitsAnEntryAtItsBound(t *testing.T) {
	var got []*parse.Entry
	f := &folder{section: parse.SectionLogger, sink: parse.EntryFunc(func(e *parse.Entry) error { got = append(got, e); return nil })}
	n := 0
	feed := func(text string, li lineInfo) {
		n++
		if err := f.line(parse.Line{Number: n, Text: text}, li); err != nil {
			t.Fatal(err)
		}
	}
	feed("head", lineInfo{ok: true, level: parse.LevelE, tag: "T", thread: "main", ts: "x", msg: "java.lang.IllegalStateException: boom"})
	for i := 0; i < parse.MaxEntryLines+10; i++ {
		feed("junk", lineInfo{})
	}
	// a frame in the same context after the bound is a new entry, not a fold
	feed("frame", lineInfo{ok: true, level: parse.LevelE, tag: "T", thread: "main", ts: "x", msg: "at a.b.C.d(C.java:1)"})
	if err := f.flush(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || len(got[0].Lines) != parse.MaxEntryLines || len(got[1].Lines) != 11 || got[1].Tag != "" || got[1].TS != "" || got[2].Tag != "T" {
		t.Fatalf("entries = %d: %d/%d lines", len(got), len(got[0].Lines), len(got[1].Lines))
	}
	if got[1].LineStart() != parse.MaxEntryLines+1 {
		t.Errorf("the continuation starts at line %d", got[1].LineStart())
	}

	// text: two half-megabyte lines fill an entry
	got, n = nil, 0
	big := string(bytes.Repeat([]byte("y"), parse.MaxEntryText/2))
	feed(big, lineInfo{})
	feed(big, lineInfo{})
	feed("z", lineInfo{})
	if err := f.flush(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0].Lines) != 2 || len(got[1].Lines) != 1 {
		t.Errorf("text bound: %d entries", len(got))
	}
}

// TestOverLongLineDoesNotFailTheReport is n36 through the parser: a
// LOGGER line over parse.MaxLine is read, cut with a marker, and the lines
// after it keep their exact offsets.
func TestOverLongLineDoesNotFailTheReport(t *testing.T) {
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(raw, []byte("========= LOGGER =========="))
	nl := bytes.IndexByte(raw[i:], '\n')
	cut := i + nl + 1
	long := bytes.Repeat([]byte("z"), 2*parse.MaxLine)
	input := append(append(append(append([]byte{}, raw[:cut]...), long...), '\n'), raw[cut:]...)

	var got []parse.Line
	rep, err := NewParser(Options{}).Parse(bytes.NewReader(input), parse.EntryFunc(func(e *parse.Entry) error {
		got = append(got, e.Lines...)
		return nil
	}))
	if err != nil {
		t.Fatalf("a 2 MB line failed the report: %v", err)
	}
	if want := bytes.Count(input, []byte("\n")); rep.LineCount != want {
		t.Errorf("LineCount = %d, want %d", rep.LineCount, want)
	}
	for _, ln := range got {
		if ln.Length == len(long) {
			if len(ln.Text) > parse.LongLineText+64 {
				t.Errorf("the over-long line keeps %d bytes of text", len(ln.Text))
			}
			continue
		}
		if string(input[ln.Offset:ln.Offset+int64(ln.Length)]) != ln.Text {
			t.Fatalf("line %d at offset %d does not match the file", ln.Number, ln.Offset)
		}
	}
}
