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
	for _, p := range []string{root, d.FilesDir(), d.TmpDir(), d.MappingsDir()} {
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

// TestCheckWritable pins 8.6 (SIF-82): a data directory restored as
// another user is refused at startup with a sentence that names the path
// and the fix, instead of SQLite's "readonly database" error.
func TestCheckWritable(t *testing.T) {
	d, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckWritable(); err != nil {
		t.Fatalf("a fresh data directory: %v", err)
	}
	if entries, _ := os.ReadDir(d.Root); len(entries) != 3 { // files, mappings, tmp
		t.Errorf("the probe left files behind: %v", names(entries))
	}

	// a read-only database file: expressible on every OS (the read-only
	// attribute on Windows, mode 0444 elsewhere)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		t.Run("app.db"+suffix, func(t *testing.T) {
			p := d.DBPath() + suffix
			if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, 0o444); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Chmod(p, 0o600); _ = os.Remove(p) }()
			if f, err := os.OpenFile(p, os.O_WRONLY, 0); err == nil {
				_ = f.Close()
				t.Skip("this user can write a read-only file (root?), so the case cannot be expressed here")
			}
			err := d.CheckWritable()
			if err == nil {
				t.Fatal("a read-only database was accepted")
			}
			for _, want := range []string{"not writable", p, "chown -R 65532:65532", "start again"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
		})
	}
	if err := d.CheckWritable(); err != nil {
		t.Fatalf("after the read-only files are gone: %v", err)
	}

	// a read-only directory: Windows ignores the mode bits on directories
	// and root ignores them everywhere, so this case skips where the OS
	// cannot express it
	for _, dir := range []string{d.Root, d.FilesDir(), d.TmpDir(), d.MappingsDir()} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			if err := os.Chmod(dir, 0o555); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Chmod(dir, 0o750) }()
			if f, err := os.CreateTemp(dir, "probe-*"); err == nil {
				name := f.Name()
				_ = f.Close()
				_ = os.Remove(name)
				t.Skip("this OS or user writes into a directory with mode 0555, so the case cannot be expressed here")
			}
			err := d.CheckWritable()
			if err == nil || !strings.Contains(err.Error(), "directory "+dir) {
				t.Errorf("a read-only %s: %v", dir, err)
			}
		})
	}
}
