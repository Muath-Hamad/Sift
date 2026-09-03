package files

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type failingReader struct {
	data string
	fail int // fail after this many bytes
	read int
}

func (f *failingReader) Read(p []byte) (int, error) {
	if f.read >= f.fail {
		return 0, errors.New("disk on fire")
	}
	n := copy(p, f.data[f.read:])
	if f.read+n > f.fail {
		n = f.fail - f.read
	}
	f.read += n
	return n, nil
}

func TestWriteAtomicFailureLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "log.txt")

	_, err := WriteAtomic(target, &failingReader{data: strings.Repeat("x", 1000), fail: 500})
	if err == nil {
		t.Fatal("expected an error")
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Errorf("target exists after a failed write")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("directory not clean after failed write: %v", names(entries))
	}
}

func TestWriteAtomicFailureKeepsPrevious(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "log.txt")
	if _, err := WriteAtomic(target, strings.NewReader("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteAtomic(target, &failingReader{data: "second-but-broken", fail: 3}); err == nil {
		t.Fatal("expected an error")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "first" {
		t.Errorf("previous content lost: %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("stray files: %v", names(entries))
	}
}

func TestWriteAtomicReplacesAndIsExact(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "log.txt")
	n, err := WriteAtomic(target, strings.NewReader("hello\n"))
	if err != nil || n != 6 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, err := WriteAtomic(target, strings.NewReader("replaced\n")); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "replaced\n" {
		t.Errorf("content = %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "log.txt" {
		t.Errorf("temp file left behind: %v", names(entries))
	}
}

func TestLayoutAndSubmissionDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	d, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{root, d.FilesDir(), d.TmpDir()} {
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			t.Errorf("%s not a directory: %v", p, err)
		}
	}
	id := NewULID()
	sub, err := d.SubmissionDir(id)
	if err != nil || sub != filepath.Join(root, "files", id) {
		t.Errorf("SubmissionDir = %q, %v", sub, err)
	}
	for _, bad := range []string{"", "..", "../x", "abc", strings.Repeat("A", 26), "8" + strings.Repeat("0", 25)} {
		if _, err := d.SubmissionDir(bad); err == nil {
			t.Errorf("SubmissionDir accepted %q", bad)
		}
		if err := d.Remove(bad); err == nil {
			t.Errorf("Remove accepted %q", bad)
		}
	}

	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteAtomic(filepath.Join(sub, "log.txt"), strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if err := d.Remove(id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sub); !os.IsNotExist(err) {
		t.Error("submission dir still exists after Remove")
	}

	// ClearTmp
	if err := os.WriteFile(filepath.Join(d.TmpDir(), "stale"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := d.ClearTmp(); err != nil {
		t.Fatal(err)
	} else if n != 1 {
		t.Errorf("ClearTmp removed %d entries, want 1", n)
	}
	if entries, _ := os.ReadDir(d.TmpDir()); len(entries) != 0 {
		t.Errorf("tmp not cleared: %v", names(entries))
	}
}

func TestULID(t *testing.T) {
	a := NewULID()
	if !ValidULID(a) {
		t.Fatalf("NewULID produced an invalid id %q", a)
	}
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		u := NewULID()
		if seen[u] {
			t.Fatal("duplicate ULID")
		}
		seen[u] = true
	}

	// time-sortable: ids from later milliseconds sort after earlier ones
	t1 := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	early := ulidAt(t1)
	later := ulidAt(t1.Add(time.Millisecond))
	if !(early < later) {
		t.Errorf("not time-sortable: %s !< %s", early, later)
	}
	// the time prefix is deterministic for the same millisecond
	if ulidAt(t1)[:10] != early[:10] {
		t.Error("time prefix differs for the same millisecond")
	}

	for _, bad := range []string{"", "01ARZ3NDEKTSV4RRFFQ69G5FA", "01ARZ3NDEKTSV4RRFFQ69G5FAVX", "01ARZ3NDEKTSV4RRFFQ69G5FAI", "8ZZZZZZZZZZZZZZZZZZZZZZZZZ", "01arz3ndektsv4rrffq69g5fav"} {
		if ValidULID(bad) {
			t.Errorf("ValidULID accepted %q", bad)
		}
	}
	if !ValidULID("01ARZ3NDEKTSV4RRFFQ69G5FAV") {
		t.Error("ValidULID rejected the spec example")
	}
}

func names(es []os.DirEntry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Name()
	}
	return out
}

var _ io.Reader = (*failingReader)(nil)
