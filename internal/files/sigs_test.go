package files

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

func TestSigIndexRoundTripsAndRefusesDamage(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, SigIndexName)
	keys := []uint64{0x0123456789abcdef, 0xfedcba9876543210, 0}
	ids := []uint32{0, 1, 1, 2, 0}
	if err := WriteSigIndex(p, keys, ids); err != nil {
		t.Fatal(err)
	}
	si, err := OpenSigIndex(p)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(si.Keys, keys) || !slices.Equal(si.IDs, ids) {
		t.Fatalf("read back %v %v", si.Keys, si.IDs)
	}
	if k, ok := si.Key(2); !ok || k != 0xfedcba9876543210 {
		t.Errorf("Key(2) = %x %v", k, ok)
	}
	if _, ok := si.Key(5); ok {
		t.Error("Key past the end is ok")
	}
	if _, ok := si.Key(-1); ok {
		t.Error("Key(-1) is ok")
	}
	if got := si.Local(map[uint64]bool{0xfedcba9876543210: true, 42: true}); len(got) != 1 || !got[1] {
		t.Errorf("Local = %v, want {1}", got)
	}
	// the keys keep the hash's byte order: the file holds the hex's bytes
	raw, _ := os.ReadFile(p)
	if raw[20] != 0x01 || raw[27] != 0xef {
		t.Errorf("key bytes % x, want big-endian", raw[20:28])
	}

	// what cannot be read is ErrBadSigIndex, so the caller builds it again
	if _, err := OpenSigIndex(filepath.Join(dir, "missing.idx")); !errors.Is(err, ErrBadSigIndex) {
		t.Errorf("missing file: %v", err)
	}
	for name, damage := range map[string]func([]byte) []byte{
		"short":        func(b []byte) []byte { return b[:10] },
		"magic":        func(b []byte) []byte { c := slices.Clone(b); c[0] = 'X'; return c },
		"version":      func(b []byte) []byte { c := slices.Clone(b); c[8] = 9; return c },
		"cut":          func(b []byte) []byte { return b[:len(b)-1] },
		"id past keys": func(b []byte) []byte { c := slices.Clone(b); c[len(c)-4] = 7; return c },
	} {
		q := filepath.Join(dir, name)
		if err := os.WriteFile(q, damage(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenSigIndex(q); !errors.Is(err, ErrBadSigIndex) {
			t.Errorf("%s: %v, want ErrBadSigIndex", name, err)
		}
	}
	if err := WriteSigIndex(filepath.Join(dir, "bad"), []uint64{1}, []uint32{0, 1}); err == nil {
		t.Error("an id past the keys was written")
	}
}

// TestHiddenEntriesLeaveEveryCount is 11.4 in the index: a hidden tag and
// a skipped entry drop out of the window, the positions and every facet
// count, and Facets says how many were hidden.
func TestHiddenEntriesLeaveEveryCount(t *testing.T) {
	idxPath, _, _ := buildMockIndex(t)
	ix, err := OpenIndex(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	logger := Filter{Section: parse.SectionLogger}
	hideJobs := logger
	hideJobs.HideTags = map[string]bool{"JobRunner": true}
	if _, matched := ix.Window(hideJobs, 0, 1); matched != 340-57 {
		t.Errorf("hiding JobRunner leaves %d, want %d", matched, 340-57)
	}
	fc := ix.Facets(hideJobs)
	if fc.Total != 340 || fc.Hidden != 57 || fc.Matched != 283 {
		t.Errorf("facets: total %d hidden %d matched %d", fc.Total, fc.Hidden, fc.Matched)
	}
	for id, n := range fc.Tags {
		if ix.Tag(id) == "JobRunner" && n != 0 {
			t.Errorf("the hidden tag still counts %d in the tag facet", n)
		}
	}
	// a hidden tag outweighs picking it
	both := hideJobs
	both.Tags = map[string]bool{"JobRunner": true}
	if _, matched := ix.Window(both, 0, 1); matched != 0 {
		t.Errorf("a tag both picked and hidden shows %d", matched)
	}

	// Skip drops the entries it names, wherever they fall
	first, _ := ix.Window(logger, 0, 3)
	skip := logger
	skip.Skip = func(i int) bool { return i == first[0] || i == first[2] }
	idx, matched := ix.Window(skip, 0, 2)
	if matched != 338 || idx[0] != first[1] {
		t.Errorf("skipping two: matched %d, first %d, want 338 from %d", matched, idx[0], first[1])
	}
	// line 700 comes after the three first entries, two of them skipped
	_, before, _ := ix.Locate(logger, 700)
	if _, pos, _ := ix.Locate(skip, 700); pos != before-2 {
		t.Errorf("line 700 sits at %d with two skipped, %d without", pos, before)
	}
	if fc := ix.Facets(skip); fc.Hidden != 2 || fc.Matched != 338 {
		t.Errorf("skip facets: hidden %d matched %d", fc.Hidden, fc.Matched)
	}
	if m := ix.Matcher(skip); m(first[0], ix.Entries()[first[0]]) || !m(first[1], ix.Entries()[first[1]]) {
		t.Error("the matcher disagrees with Skip")
	}
}
