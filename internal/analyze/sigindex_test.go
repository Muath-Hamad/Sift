package analyze

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
)

// TestSigIndexOnTheOracle is task 11.4's sidecar: the analysis pass writes
// one key per log.idx entry, in the index's order, each the first eight
// bytes of the entry's signature hash; the builder the viewer uses for an
// older report produces the same file from the log alone.
func TestSigIndexOnTheOracle(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	sub := h.ingest(t, "mock.txt", readFile(t, mockPath))
	dir, err := h.an.Files.SubmissionDir(sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	si, err := files.OpenSigIndex(filepath.Join(dir, files.SigIndexName))
	if err != nil {
		t.Fatal(err)
	}
	ix, err := files.OpenIndex(filepath.Join(dir, "log.idx"))
	if err != nil {
		t.Fatal(err)
	}
	if len(si.IDs) != int(ix.Header.Entries) || len(si.IDs) != 540 {
		t.Fatalf("%d keys for %d entries, want one per entry (540)", len(si.IDs), ix.Header.Entries)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signature_occurrences WHERE submission_id = ?`, sub.ID); len(si.Keys) != n {
		t.Errorf("%d distinct keys, the analysis found %d signatures", len(si.Keys), n)
	}

	// the W exception at line 924 carries its signature's hash prefix
	var hash string
	if err := h.db.Reader().QueryRowContext(ctx, `SELECT hash FROM signatures WHERE tag = 'p' AND level = 'W' AND is_exception = 1`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	e, ok := ix.EntryAt(924)
	if !ok {
		t.Fatal("no entry at line 924")
	}
	if k, _ := si.Key(e); k != KeyOf(hash) || KeyOf(hash) == 0 {
		t.Errorf("entry at line 924 has key %016x, its signature's hash is %s", k, hash)
	}
	// the JobRunner "Job failed" lines share one key, apart from any other
	same := 0
	for i := range si.IDs {
		if k, _ := si.Key(i); k == KeyOf(hash) {
			same++
		}
	}
	if same != 1 {
		t.Errorf("%d entries share the exception's key, want 1", same)
	}

	// the builder reads the same file off the log
	parser, _ := h.an.Registry.Parser(parse.Android)
	f, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	keys, ids, err := BuildSigIndex(parser, f)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys, si.Keys) || !slices.Equal(ids, si.IDs) {
		t.Errorf("the builder gives %d keys / %d ids, the pass wrote %d / %d", len(keys), len(ids), len(si.Keys), len(si.IDs))
	}
}

func TestKeyOfAndTheRecorder(t *testing.T) {
	h := Hash("W", "JobRunner", "Job failed")
	if got, want := KeyOf(h), h[:16]; got == 0 || len(want) != 16 {
		t.Fatalf("KeyOf(%s) = %x", h, got)
	}
	if KeyOf("abc") != 0 {
		t.Error("a short hash has a key")
	}
	var r sigRecorder
	r.cont() // a tail before any head: a key of its own
	r.add(7)
	r.cont()
	r.add(9)
	r.add(7)
	if !slices.Equal(r.keys, []uint64{0, 7, 9}) || !slices.Equal(r.ids, []uint32{0, 1, 1, 2, 1}) {
		t.Errorf("keys %v ids %v", r.keys, r.ids)
	}
}
