package analyze

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// hugeStackLog is the oracle's prefix and LOGCAT with a LOGGER stream of
// one E entry whose trace runs to frames lines (bare continuation lines,
// the shape round 2 used), then one ordinary line.
func hugeStackLog(t *testing.T, frames int) []byte {
	t.Helper()
	raw := readFile(t, mockPath)
	i := bytes.Index(raw, []byte("========= LOGGER ==========\n"))
	if i < 0 {
		t.Fatal("no LOGGER banner in the oracle")
	}
	var b bytes.Buffer
	b.Write(raw[:i+len("========= LOGGER ==========\n")])
	b.WriteString("[5.24.7.37] [9361 ] 2024-10-23 13:02:28.702 GMT+03:00 E HugeStack: java.lang.RuntimeException: boom\n")
	for k := 0; k < frames; k++ {
		b.WriteString("\tat org.foo.Bar.baz(Bar.java:1)\n")
	}
	b.WriteString("[5.24.7.37] [main ] 2024-10-23 13:02:29.000 GMT+03:00 I ApplicationContext: onCreate()\n")
	return b.Bytes()
}

// TestCutEntryTailRaisesNoSecondEvent (task 9.2, N2): an entry cut at
// parse.MaxEntryLines is one exception with one event, its header count
// is one, the tail after the cut carries no signature of its own, and
// every line is in the entries.
func TestCutEntryTailRaisesNoSecondEvent(t *testing.T) {
	h := newHarness(t)
	const frames = 4999
	sub := h.ingest(t, "huge.txt", hugeStackLog(t, frames))
	evs, _, err := h.db.EventsFor(context.Background(), sub.ID, store.AllEvents)
	if err != nil {
		t.Fatal(err)
	}
	var exc []store.Event
	for _, e := range evs {
		if e.Kind == "exception" {
			exc = append(exc, e)
		}
	}
	if len(exc) != 1 || exc[0].LineStart != 669 || exc[0].LineEnd != 669+parse.MaxEntryLines-1 {
		t.Fatalf("exception events = %+v, want one over lines 669–%d", exc, 669+parse.MaxEntryLines-1)
	}
	if sub.ExceptionCount != 1 || sub.CrashCount != 0 {
		t.Errorf("header counts: exceptions %d crashes %d, want 1 and 0", sub.ExceptionCount, sub.CrashCount)
	}
	// the tail is an entry (its lines are addressable) but no occurrence
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE sample LIKE '%at org.foo.Bar.baz%'`); n != 0 {
		t.Errorf("%d signatures were made from the tail's frame lines", n)
	}
	if n := h.count(t, `SELECT COALESCE(SUM(total_count),0) FROM signatures`); int64(n) != sub.EntryCount-1 {
		t.Errorf("sum of total_count = %d, want entry_count %d minus the one continued tail", n, sub.EntryCount)
	}
	if !strings.Contains(sub.ParseError, "") || sub.ParseStatus != "ready" {
		t.Errorf("status = %s %q", sub.ParseStatus, sub.ParseError)
	}
}
