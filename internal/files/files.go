package files

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Dir is the DATA_DIR layout from docs/03-system-architecture.md §4:
//
//	$DATA_DIR/app.db
//	$DATA_DIR/tmp/               upload staging, cleared at startup
//	$DATA_DIR/files/<ulid>/      original.*, log.txt, message.txt, log.idx, retrace.idx
//	$DATA_DIR/mappings/<sha256>.txt  an Android build's mapping.txt (task 13.1)
type Dir struct {
	Root string
}

// New ensures the layout exists under root.
func New(root string) (*Dir, error) {
	d := &Dir{Root: root}
	for _, p := range []string{root, d.FilesDir(), d.TmpDir(), d.MappingsDir()} {
		if err := os.MkdirAll(p, 0o750); err != nil {
			return nil, fmt.Errorf("SIFT_DATA_DIR %s cannot be created: %v", p, err)
		}
	}
	return d, nil
}

// CheckWritable proves this process can write where it has to before
// anything else runs (8.6): each directory of the layout takes a probe file,
// and the database with its -wal and -shm companions, where they exist,
// open for writing. A data directory copied back as another user (a
// restore into the container, which runs as uid 65532) otherwise surfaces
// as SQLite's "attempt to write a readonly database" deep in startup, and
// compose restarts the container forever. The error is one sentence that
// names the path and the fix.
func (d *Dir) CheckWritable() error {
	for _, dir := range []string{d.Root, d.FilesDir(), d.TmpDir(), d.MappingsDir()} {
		f, err := os.CreateTemp(dir, ".write-check-*")
		if err != nil {
			return notWritable(dir, "directory")
		}
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		p := d.DBPath() + suffix
		f, err := os.OpenFile(p, os.O_WRONLY, 0)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return notWritable(p, "file")
		}
		_ = f.Close()
	}
	return nil
}

func notWritable(path, kind string) error {
	who := "the user Sift runs as"
	if uid := os.Getuid(); uid >= 0 {
		who = fmt.Sprintf("the user Sift runs as (uid %d)", uid)
	}
	return fmt.Errorf("the data directory is not writable: the %s %s refuses writes from %s; give the data directory back to that user (in the container, uid 65532: chown -R 65532:65532 on the volume, as README › Operating with compose › Restore shows) and start again", kind, path, who)
}

// DBPath is the SQLite file.
func (d *Dir) DBPath() string { return filepath.Join(d.Root, "app.db") }

// FilesDir holds one directory per submission.
func (d *Dir) FilesDir() string { return filepath.Join(d.Root, "files") }

// TmpDir is upload staging.
func (d *Dir) TmpDir() string { return filepath.Join(d.Root, "tmp") }

// MappingsDir holds the uploaded mapping files (task 13.1).
func (d *Dir) MappingsDir() string { return filepath.Join(d.Root, "mappings") }

// MappingPath is where the mapping with this content hash is stored. The
// name is the hash, never the version the admin typed, so no input
// reaches a path.
func (d *Dir) MappingPath(sha string) (string, error) {
	if len(sha) != 64 || strings.Trim(sha, "0123456789abcdef") != "" {
		return "", fmt.Errorf("mapping hash %q is not a lower-case SHA-256", sha)
	}
	return filepath.Join(d.MappingsDir(), sha+".txt"), nil
}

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

// Usage totals what DATA_DIR holds, for the settings page (§7.7): the
// database with its WAL and shared-memory companions, and every byte under
// files/. The walk is one stat per file, which is fine for the thousands of
// files a single-admin install holds.
func (d *Dir) Usage() (db, logs int64, err error) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if st, serr := os.Stat(d.DBPath() + suffix); serr == nil {
			db += st.Size()
		}
	}
	err = filepath.WalkDir(d.FilesDir(), func(_ string, e fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if e.IsDir() {
			return nil
		}
		info, ierr := e.Info()
		if ierr != nil {
			return ierr
		}
		logs += info.Size()
		return nil
	})
	return db, logs, err
}

// ClearTmp empties the staging directory and reports how many entries it
// removed. Nothing under tmp/ outlives the process that put it there (§4):
// whatever is found at startup is the wreckage of an upload a killed
// process was in the middle of. Only the startup sequence may call this —
// a second Sift over the same DATA_DIR would delete a live upload — which
// is why cmd/sift owns the call and neither New nor the pipeline does it.
func (d *Dir) ClearTmp() (removed int, err error) {
	entries, err := os.ReadDir(d.TmpDir())
	if err != nil {
		return 0, err
	}
	var errs []error
	for _, e := range entries {
		if rerr := os.RemoveAll(filepath.Join(d.TmpDir(), e.Name())); rerr != nil {
			errs = append(errs, rerr)
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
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
	if err := Rename(tmpName, path); err != nil {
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
