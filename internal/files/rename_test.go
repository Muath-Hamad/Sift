package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// scanner stands in for an antivirus holding a just-written file: the
// first n renames fail the way Windows fails them, then the real one runs.
func scanner(t *testing.T, n int, fail error) *int {
	t.Helper()
	calls := 0
	prevRename, prevDelays := renameFile, renameDelays
	renameFile = func(from, to string) error {
		calls++
		if calls <= n {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: fail}
		}
		return os.Rename(from, to)
	}
	renameDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { renameFile, renameDelays = prevRename, prevDelays })
	return &calls
}

// TestWriteAtomicWaitsOutAScanner is n39: a rename refused with a sharing
// violation or access denied is retried, and the write lands.
func TestWriteAtomicWaitsOutAScanner(t *testing.T) {
	for _, fail := range []error{errSharingViolation, errAccessDenied} {
		calls := scanner(t, 2, fail)
		p := filepath.Join(t.TempDir(), "log.txt")
		if _, err := WriteAtomic(p, strings.NewReader("hello\n")); err != nil {
			t.Fatalf("%v: WriteAtomic = %v", fail, err)
		}
		if b, _ := os.ReadFile(p); string(b) != "hello\n" || *calls != 3 {
			t.Errorf("%v: file %q after %d renames", fail, b, *calls)
		}
	}
}

// TestRenameGivesUpOnAPersistentHold: a hold that never ends is reported
// after the retries, and any other error is reported at once.
func TestRenameGivesUpOnAPersistentHold(t *testing.T) {
	calls := scanner(t, 100, errSharingViolation)
	dir := t.TempDir()
	if err := Rename(filepath.Join(dir, "a"), filepath.Join(dir, "b")); !errors.Is(err, errSharingViolation) || *calls != 4 {
		t.Errorf("Rename = %v after %d calls, want the sharing violation after 4", err, *calls)
	}
	calls = scanner(t, 100, os.ErrPermission)
	if err := Rename(filepath.Join(dir, "a"), filepath.Join(dir, "b")); err == nil || *calls != 1 {
		t.Errorf("Rename = %v after %d calls, want an immediate error", err, *calls)
	}
}
