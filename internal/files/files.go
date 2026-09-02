package files

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Dir is the DATA_DIR layout from docs/03-system-architecture.md §4:
//
//	$DATA_DIR/app.db
//	$DATA_DIR/tmp/               upload staging, cleared at startup
//	$DATA_DIR/files/<ulid>/      original.*, log.txt, message.txt, log.idx
type Dir struct {
	Root string
}

// New ensures the layout exists under root.
func New(root string) (*Dir, error) {
	d := &Dir{Root: root}
	for _, p := range []string{root, d.FilesDir(), d.TmpDir()} {
		if err := os.MkdirAll(p, 0o750); err != nil {
			return nil, fmt.Errorf("SIFT_DATA_DIR %s cannot be created: %v", p, err)
		}
	}
	return d, nil
}

// DBPath is the SQLite file.
func (d *Dir) DBPath() string { return filepath.Join(d.Root, "app.db") }

// FilesDir holds one directory per submission.
func (d *Dir) FilesDir() string { return filepath.Join(d.Root, "files") }

// TmpDir is upload staging.
func (d *Dir) TmpDir() string { return filepath.Join(d.Root, "tmp") }

// SubmissionDir is the directory for one submission. The id must be a
// ULID so a caller can never escape files/.
func (d *Dir) SubmissionDir(id string) (string, error) {
	if !ValidULID(id) {
		return "", fmt.Errorf("submission id %q is not a ULID", id)
	}
	return filepath.Join(d.FilesDir(), id), nil
}

// Remove deletes a submission's directory and everything in it.
func (d *Dir) Remove(id string) error {
	p, err := d.SubmissionDir(id)
	if err != nil {
		return err
	}
	return os.RemoveAll(p)
}

// ClearTmp empties the staging directory; called at startup.
func (d *Dir) ClearTmp() error {
	entries, err := os.ReadDir(d.TmpDir())
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, os.RemoveAll(filepath.Join(d.TmpDir(), e.Name())))
	}
	return errors.Join(errs...)
}

// WriteAtomic writes r to path so that a reader never sees a partial file:
// the bytes go to a temporary file in the same directory, are fsynced,
// and the temp file is renamed over path. On any failure the temp file is
// removed and path is left as it was.
func WriteAtomic(path string, r io.Reader) (n int64, err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return 0, fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	n, err = io.Copy(tmp, r)
	if err != nil {
		cleanup()
		return n, fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return n, fmt.Errorf("fsync %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return n, fmt.Errorf("close %s: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return n, fmt.Errorf("rename into %s: %w", path, err)
	}
	syncDir(dir)
	return n, nil
}

// syncDir makes the rename durable where the platform supports fsync on
// directories; Windows does not, and that is fine.
func syncDir(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = f.Sync()
	_ = f.Close()
}
