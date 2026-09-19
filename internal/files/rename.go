package files

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// Windows refuses to rename a file another process holds open, and an
// antivirus scanner opens every file the moment it is written; the rename
// that ends WriteAtomic then fails with a sharing violation or access
// denied for the few milliseconds the scan takes (task 8.12, n39). Rename
// retries those two errors briefly before giving up. Neither errno comes
// back from a rename on Linux, where the retry never fires.
const (
	errSharingViolation = syscall.Errno(32) // ERROR_SHARING_VIOLATION
	errAccessDenied     = syscall.Errno(5)  // ERROR_ACCESS_DENIED
)

// renameFile and renameDelays are variables so a test can stand in for
// the scanner.
var (
	renameFile   = os.Rename
	renameDelays = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond,
		80 * time.Millisecond, 160 * time.Millisecond, 320 * time.Millisecond, 500 * time.Millisecond, 500 * time.Millisecond}
)

// Rename is os.Rename, retried while the file is briefly held by another
// process.
func Rename(from, to string) error {
	err := renameFile(from, to)
	for _, d := range renameDelays {
		if err == nil || !heldOpen(err) {
			return err
		}
		time.Sleep(d)
		err = renameFile(from, to)
	}
	return err
}

// heldOpen is the error a rename gets while someone else has the file open.
func heldOpen(err error) bool {
	return errors.Is(err, errSharingViolation) || errors.Is(err, errAccessDenied)
}
