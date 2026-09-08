package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/android"
)

const mockPath = "../../testdata/android/debuglog-mock-5.24.7.40.txt"

// buildMockIndex parses the mock straight into an index and returns the
// entries the parser produced for comparison.
func buildMockIndex(t *testing.T) (idxPath string, rep *parse.Report, entries []*parse.Entry) {
	t.Helper()
	f, err := os.Open(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	idxPath = filepath.Join(t.TempDir(), "log.idx")
	w, err := NewIndexWriter(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	sink := parse.EntryFunc(func(e *parse.Entry) error {
		entries = append(entries, e)
		return w.Entry(e)
	})
	rep, err = android.NewParser(android.Options{}).Parse(f, sink)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(rep.UTCOffsetMin); err != nil {
		t.Fatal(err)
	}
	return idxPath, rep, entries
}

func TestIndexRoundTripOnMock(t *testing.T) {
	idxPath, rep, entries := buildMockIndex(t)
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.Open(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()

	ix, err := OpenIndex(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	if int(ix.Header.Entries) != len(entries) || ix.Header.Entries != 540 || ix.Header.Lines != 600 || ix.Header.UTCOffsetMin != 180 {
		t.Fatalf("header = %+v, want 540 entries, 600 lines, offset 180", ix.Header)
	}
	if recs := ix.Entries(); len(recs) != 540 || recs[0].LineStart != uint32(entries[0].LineStart()) {
		t.Errorf("Entries() = %d records starting at line %d", len(recs), recs[0].LineStart)
	}

	// every entry's byte ranges read back exactly the lines the parser saw
	for i, e := range entries {
		rec, _ := ix.Entry(i)
		if int(rec.LineStart) != e.LineStart() || int(rec.LineCount) != e.LineCount() {
			t.Fatalf("entry %d: rec %d/%d vs parsed %d/%d", i, rec.LineStart, rec.LineCount, e.LineStart(), e.LineCount())
		}
		got, err := ReadLines(log, ix.EntryLines(i))
		if err != nil {
			t.Fatal(err)
		}
		for k, ln := range e.Lines {
			if got[k] != ln.Text {
				t.Fatalf("entry %d line %d: index gives %q, parser had %q", i, k, got[k], ln.Text)
			}
			if string(raw[ln.Offset:ln.Offset+int64(ln.Length)]) != ln.Text {
				t.Fatalf("entry %d line %d: raw file disagrees", i, k)
			}
		}
		if rec.Tag(ix) != e.Tag || ix.Version(rec.VersionID) != e.Version {
			t.Errorf("entry %d: tag/version %q/%q vs %q/%q", i, rec.Tag(ix), ix.Version(rec.VersionID), e.Tag, e.Version)
		}
		if uint8(e.Level) != rec.Level || uint8(e.Section) != rec.Section {
			t.Errorf("entry %d: level/section", i)
		}
		if e.TSMs != 0 && rec.TSMs != e.TSMs-int64(rep.UTCOffsetMin)*60_000 {
			t.Errorf("entry %d: ts not resolved: rec %d parser naive %d", i, rec.TSMs, e.TSMs)
		}
	}

	// Window(levels=W) on LOGGER: the 24 folded W entries in order; 33
	// lines, the W trace at 924 holding 10 of them as the 17th W entry
	idx, matched := ix.Window(Filter{Section: parse.SectionLogger, Levels: LevelMask("W")}, 0, 100)
	if matched != 24 || len(idx) != 24 {
		t.Fatalf("W window: %d matched, %d returned; want 24", matched, len(idx))
	}
	lines := 0
	for _, i := range idx {
		rec, _ := ix.Entry(i)
		lines += int(rec.LineCount)
	}
	if lines != 33 {
		t.Errorf("W entries span %d lines, want 33", lines)
	}
	first, _ := ix.Entry(idx[0])
	if first.LineStart != 724 || first.LineCount != 1 || first.Flags&FlagHasStack != 0 {
		t.Errorf("first W entry = %+v", first)
	}
	if got, _ := ix.Entry(idx[1]); got.LineStart != 743 {
		t.Errorf("second W entry starts at %d", got.LineStart)
	}
	exc, _ := ix.Entry(idx[16])
	if exc.LineStart != 924 || exc.LineCount != 10 || exc.Flags&FlagHasStack == 0 {
		t.Errorf("W trace entry = %+v, want line 924, 10 lines, stack flag", exc)
	}

	// all LOGGER entries; paging
	all, matched := ix.Window(Filter{Section: parse.SectionLogger}, 0, 1000)
	if matched != 340 || len(all) != 340 {
		t.Errorf("logger window = %d/%d, want 340", len(all), matched)
	}
	page, matched := ix.Window(Filter{Section: parse.SectionLogger}, 339, 10)
	if matched != 340 || len(page) != 1 || page[0] != all[339] {
		t.Errorf("paging: offset 339 → %v (matched %d)", page, matched)
	}
	lc, _ := ix.Window(Filter{Section: parse.SectionLogcat}, 0, 1000)
	if len(lc) != 200 {
		t.Errorf("logcat window = %d, want 200", len(lc))
	}
	if r, _ := ix.Entry(lc[0]); r.Level != uint8(parse.LevelMarker) {
		t.Errorf("first logcat entry should be a marker, got level %d", r.Level)
	}

	// tag, thread and version filters
	tagged, _ := ix.Window(Filter{Section: parse.SectionLogger, Tags: map[string]bool{"JobRunner": true}}, 0, 1000)
	if len(tagged) != 57 {
		t.Errorf("JobRunner entries = %d, want 57", len(tagged))
	}
	th, _ := ix.Window(Filter{Section: parse.SectionLogger, Thread: "9362"}, 0, 1000)
	if len(th) != 30 {
		t.Errorf("thread 9362 entries = %d, want 30", len(th))
	}
	mainTh, _ := ix.Window(Filter{Section: parse.SectionLogger, Thread: "main"}, 0, 1000)
	if len(mainTh) != 86 {
		t.Errorf("main thread entries = %d, want 86", len(mainTh))
	}
	// the app updated during the log: the bracketed version changes mid-stream
	ver, _ := ix.Window(Filter{Section: parse.SectionLogger, Version: "5.24.7.37"}, 0, 1000)
	if len(ver) != 288 {
		t.Errorf("version 5.24.7.37 entries = %d, want 288", len(ver))
	}
	ver, _ = ix.Window(Filter{Section: parse.SectionLogger, Version: "5.24.7.40"}, 0, 1000)
	if len(ver) != 52 {
		t.Errorf("version 5.24.7.40 entries = %d, want 52", len(ver))
	}
	none, _ := ix.Window(Filter{Section: parse.SectionLogger, Version: "9.9.9"}, 0, 100)
	if len(none) != 0 {
		t.Errorf("unknown version matched %d", len(none))
	}
	// id 0 is always ""; markers have no tag or version
	if ix.Tags()[0] != "" || ix.Tags()[1] != "com.example.app" || len(ix.Versions()) != 3 || ix.Versions()[1] != "5.24.7.37" || ix.Versions()[2] != "5.24.7.40" {
		t.Errorf("tables: tags %v versions %v", ix.Tags()[:3], ix.Versions())
	}

	// Line(n) and Locate
	rec, ok := ix.Line(924)
	if !ok {
		t.Fatal("Line(924) not found")
	}
	if got, _ := ReadLines(log, []LineRec{rec}); !strings.Contains(got[0], "Encountered a failing exception") {
		t.Errorf("Line(924) = %q", got[0])
	}
	if _, ok := ix.Line(5); ok {
		t.Error("prefix line 5 should not be in the index")
	}
	if _, ok := ix.Line(9999); ok {
		t.Error("line 9999 should not exist")
	}
	entry, pos, ok := ix.Locate(Filter{Section: parse.SectionLogger, Levels: LevelMask("W")}, 935)
	if !ok || pos != 18 || entry != idx[18] {
		t.Errorf("Locate(W, 935) = entry %d pos %d ok %v, want the 19th W entry at position 18", entry, pos, ok)
	}
	entry, pos, ok = ix.Locate(Filter{Section: parse.SectionLogger}, 926) // inside the folded exception
	if !ok || entry != idx[16] || pos != 225 {
		t.Errorf("Locate(all, 926) = entry %d pos %d ok %v, want the trace entry at position 225", entry, pos, ok)
	}

	// size formula
	st, _ := os.Stat(idxPath)
	if int(st.Size()) < Size(600, 540) || int(st.Size()) > Size(600, 540)+4096 {
		t.Errorf("index size %d, want 32 + 12·600 + 32·540 (%d) plus small tables", st.Size(), Size(600, 540))
	}
	_ = rep
}

// Tag resolves through the index; kept here to make the test read well.
func (e EntryRec) Tag(ix *Index) string { return ix.Tag(e.TagID) }

func TestIndexRejectsMissingAndCorrupt(t *testing.T) {
	if _, err := OpenIndex(filepath.Join(t.TempDir(), "nope.idx")); !errors.Is(err, ErrBadIndex) {
		t.Errorf("missing: %v", err)
	}
	p := filepath.Join(t.TempDir(), "bad.idx")
	os.WriteFile(p, []byte("NOTANIDX\x00\x00"), 0o600)
	if _, err := OpenIndex(p); !errors.Is(err, ErrBadIndex) {
		t.Errorf("bad magic: %v", err)
	}
	idxPath, _, _ := buildMockIndex(t)
	b, _ := os.ReadFile(idxPath)
	os.WriteFile(p, b[:len(b)/2], 0o600) // truncated
	if _, err := OpenIndex(p); !errors.Is(err, ErrBadIndex) {
		t.Errorf("truncated: %v", err)
	}
	b[9] = 9 // version 0x0901
	os.WriteFile(p, b, 0o600)
	if _, err := OpenIndex(p); !errors.Is(err, ErrBadIndex) {
		t.Errorf("wrong version: %v", err)
	}
}

func TestIndexWriterIsAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "log.idx")
	w, err := NewIndexWriter(p)
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Entry(&parse.Entry{Section: parse.SectionLogger, Level: parse.LevelI, Tag: "A", Lines: []parse.Line{{Number: 1, Offset: 0, Length: 5}}})
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("index visible before Finish")
	}
	w.Abort()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("index visible after Abort")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("temp files left after Abort: %d", len(entries))
	}

	w, _ = NewIndexWriter(p)
	_ = w.Entry(&parse.Entry{Section: parse.SectionLogger, Level: parse.LevelI, Tag: "A", TSMs: 1000, Lines: []parse.Line{{Number: 1, Length: 5}}})
	if err := w.Finish(-240); err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(-240); err == nil {
		t.Error("second Finish should fail")
	}
	ix, err := OpenIndex(p)
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := ix.Entry(0); e.TSMs != 1000+240*60_000 {
		t.Errorf("ts not resolved by Finish: %d", e.TSMs)
	}
	entries, _ = os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("stray files after Finish: %v", entries)
	}
}

func TestThreadIDMapping(t *testing.T) {
	cases := []struct {
		section parse.Section
		thread  string
		want    uint32
	}{
		{parse.SectionLogger, "main", mainThreadID},
		{parse.SectionLogger, "25", 25},
		{parse.SectionLogger, "", mainThreadID},
		{parse.SectionLogcat, "12345 12401", 12401},
		{parse.SectionLogcat, "1204 1290", 1290},
	}
	for _, c := range cases {
		if got := threadID(c.section, c.thread); got != c.want {
			t.Errorf("threadID(%v, %q) = %d, want %d", c.section, c.thread, got, c.want)
		}
	}
	// a named thread (an iOS process, 2i.7) is a stable id of its own, never main
	if got := threadID(parse.SectionLogger, "NSE"); got == mainThreadID || got != parse.ThreadID(parse.SectionLogger, "NSE") {
		t.Errorf("threadID(NSE) = %d", got)
	}
	if LevelMask("WE") != (1<<parse.LevelW)|(1<<parse.LevelE) || LevelMask("") != 0 || LevelMask("VDIWE") != 0b11111 {
		t.Error("LevelMask wrong")
	}
}
