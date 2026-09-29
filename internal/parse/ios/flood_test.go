package ios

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

// flood is one entry line followed by n lines without a timestamp head,
// generated as it is read (task 8.11).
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

// TestContinuationFloodIsBounded is 8.11's acceptance for iOS: folding
// there appended every headless line to the open entry the same way, so
// 20 M of them (40 MB) must parse inside the 40 MB per-worker budget with
// every line delivered and no entry over parse.MaxEntryLines.
func TestContinuationFloodIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: the 40 MB flood")
	}
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	head := raw[:bytes.IndexByte(raw, '\n')+1]
	const n = 20_000_000

	var entries, lines, biggest int
	var perr error
	peak := peakHeap(func() {
		_, perr = NewParser(Options{}).Parse(&flood{head: head, line: []byte("x\n"), n: n}, parse.EntryFunc(func(e *parse.Entry) error {
			entries++
			lines += len(e.Lines)
			biggest = max(biggest, len(e.Lines))
			return nil
		}))
	})
	if perr != nil {
		t.Fatal(perr)
	}
	t.Logf("%d flood lines: %d entries, peak heap %.1f MB", n, entries, float64(peak)/(1<<20))
	if lines != n+1 {
		t.Errorf("the sink saw %d lines, want %d", lines, n+1)
	}
	if biggest > parse.MaxEntryLines {
		t.Errorf("an entry holds %d lines, bound %d", biggest, parse.MaxEntryLines)
	}
	if peak > 40<<20 {
		t.Errorf("peak heap %.1f MB, budget 40 MB", float64(peak)/(1<<20))
	}
}

// TestFoldSplitsAnEntryAtItsBound: past the bound, headless lines go to a
// continuation-only entry and a handler line no longer folds.
func TestFoldSplitsAnEntryAtItsBound(t *testing.T) {
	var got []*parse.Entry
	f := &folder{sink: parse.EntryFunc(func(e *parse.Entry) error { got = append(got, e); return nil })}
	n := 0
	feed := func(text string) {
		n++
		if err := f.line(parse.Line{Number: n, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	feed(string(raw[:bytes.IndexByte(raw, '\n')]))
	for i := 0; i < parse.MaxEntryLines+4; i++ {
		feed("junk")
	}
	if err := f.flush(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0].Lines) != parse.MaxEntryLines || len(got[1].Lines) != 5 {
		t.Fatalf("entries = %d", len(got))
	}
	// the tail continues the entry (9.2): the same level, tag and time,
	// marked Continued
	if tail := got[1]; !tail.Continued || tail.TS != got[0].TS || tail.Level != got[0].Level || tail.Tag != got[0].Tag || got[0].Continued {
		t.Errorf("the tail = %+v, head %+v", got[1], got[0])
	}
	if got[1].LineStart() != parse.MaxEntryLines+1 {
		t.Errorf("the continuation starts at line %d", got[1].LineStart())
	}
}
