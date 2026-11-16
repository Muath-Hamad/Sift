package files

import (
	"os"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// TestALineScopeIsItsOwnStream is 13.2 in the index: a Filter's FromLine
// and ToLine keep the entries that start on those lines — one log of a
// report that joined several — out of everything else: the window, the
// facets with their totals, Locate and the scan.
func TestALineScopeIsItsOwnStream(t *testing.T) {
	idxPath, _, _ := buildMockIndex(t)
	ix, err := OpenIndex(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	scope := Filter{Section: parse.SectionLogger, FromLine: 700, ToLine: 799}
	var want, lines, before750 int
	for _, e := range ix.entries {
		if parse.Section(e.Section) != parse.SectionLogger || e.LineStart < 700 || e.LineStart > 799 {
			continue
		}
		want++
		lines += int(e.LineCount)
		if e.LineStart < 750 {
			before750++
		}
	}
	if want == 0 || want == 340 {
		t.Fatalf("the oracle has %d logger entries on lines 700–799; the test needs some, not all", want)
	}

	if _, matched := ix.Window(scope, 0, 0); matched != want {
		t.Errorf("the window matches %d, want the %d entries on lines 700–799", matched, want)
	}
	if idx, _ := ix.Window(scope, 0, 1); len(idx) != 1 || ix.entries[idx[0]].LineStart < 700 {
		t.Errorf("the scope's first entry is %v, before line 700", idx)
	}
	if fc := ix.Facets(scope); fc.Total != want || fc.Matched != want {
		t.Errorf("facets: total %d matched %d, want %d/%d", fc.Total, fc.Matched, want, want)
	}
	if e, pos, ok := ix.Locate(scope, 750); !ok || pos != before750 || ix.entries[e].LineStart > 750 {
		t.Errorf("Locate(750) = entry %d at %d (%v), want position %d", e, pos, ok, before750)
	}
	// a line after the scope places at its end
	if _, pos, ok := ix.Locate(scope, 900); !ok || pos != want {
		t.Errorf("Locate(900) = position %d (%v), want the scope's end, %d", pos, ok, want)
	}
	// the rest of the stream is untouched
	if _, all := ix.Window(Filter{Section: parse.SectionLogger}, 0, 0); all != 340 {
		t.Errorf("without a scope the window matches %d, want 340", all)
	}

	scan := func(from, to int) []Match {
		t.Helper()
		f, err := os.Open(mockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		m, truncated, err := ix.ScanLines(f, parse.SectionLogger, from, to, 100000, func(int, []byte) bool { return true })
		if err != nil || truncated {
			t.Fatalf("scan %d–%d: %v, truncated %v", from, to, err, truncated)
		}
		return m
	}
	in := scan(700, 799)
	if len(in) != lines {
		t.Errorf("the scan reads %d lines, want the %d lines of those entries", len(in), lines)
	}
	for _, m := range in {
		if s := int(ix.entries[m.E].LineStart); s < 700 || s > 799 {
			t.Fatalf("the scan matched line %d of an entry that starts on %d", m.N, s)
		}
	}
	whole := scan(0, 0)
	f, err := os.Open(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if old, _, err := ix.Scan(f, parse.SectionLogger, 100000, func([]byte) bool { return true }); err != nil || len(old) != len(whole) {
		t.Errorf("Scan reads %d lines and ScanLines(0, 0) %d; they should agree (%v)", len(old), len(whole), err)
	}
}
