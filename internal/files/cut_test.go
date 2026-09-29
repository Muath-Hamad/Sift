package files

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/android"
)

// TestCutEntryTailIsFlaggedContinued (task 9.2): the tail of an entry cut
// at parse.MaxEntryLines is indexed with the head's level and time and
// the Continued flag, and every one of its lines is reachable.
func TestCutEntryTailIsFlaggedContinued(t *testing.T) {
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(raw, []byte("========= LOGGER ==========\n"))
	var b bytes.Buffer
	b.Write(raw[:i+len("========= LOGGER ==========\n")])
	b.WriteString("[5.24.7.37] [9361 ] 2024-10-23 13:02:28.702 GMT+03:00 E HugeStack: java.lang.RuntimeException: boom\n")
	const frames = 4999
	for k := 0; k < frames; k++ {
		b.WriteString("\tat org.foo.Bar.baz(Bar.java:1)\n")
	}
	b.WriteString("[5.24.7.37] [main ] 2024-10-23 13:02:29.000 GMT+03:00 I ApplicationContext: onCreate()\n")

	idxPath := filepath.Join(t.TempDir(), "log.idx")
	w, err := NewIndexWriter(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := android.NewParser(android.Options{}).Parse(bytes.NewReader(b.Bytes()), w)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(rep.UTCOffsetMin); err != nil {
		t.Fatal(err)
	}
	ix, err := OpenIndex(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	// the LOGGER entries: the head, the tail, the ordinary line
	lg, _ := ix.Window(Filter{Section: parse.SectionLogger}, 0, 10)
	if len(lg) != 3 {
		t.Fatalf("LOGGER entries = %d, want 3", len(lg))
	}
	head, _ := ix.Entry(lg[0])
	tail, _ := ix.Entry(lg[1])
	if head.LineStart != 669 || head.LineCount != parse.MaxEntryLines || head.Flags&FlagHasStack == 0 || head.Flags&FlagContinued != 0 {
		t.Errorf("head = %+v", head)
	}
	if tail.LineStart != 669+parse.MaxEntryLines || int(tail.LineCount) != 1+frames-parse.MaxEntryLines || tail.Flags&FlagContinued == 0 || tail.Flags&FlagContinuationOnly != 0 {
		t.Errorf("tail = %+v", tail)
	}
	if tail.Level != head.Level || tail.TSMs != head.TSMs || tail.TagID != head.TagID || tail.ThreadID != head.ThreadID {
		t.Errorf("the tail does not carry the head's level, time, tag and thread: %+v vs %+v", tail, head)
	}
	// the E level filter keeps both, and the last frame line is addressable
	e, _ := ix.Window(Filter{Section: parse.SectionLogger, Levels: LevelMask("E")}, 0, 10)
	if len(e) != 2 {
		t.Errorf("levels=E entries = %d, want the head and its tail", len(e))
	}
	if _, ok := ix.Line(669 + frames); !ok {
		t.Errorf("line %d, the last frame, is not in the index", 669+frames)
	}
}
