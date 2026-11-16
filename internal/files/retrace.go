package files

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// The retrace sidecar (retrace.idx, task 13.1): what a log reads with the
// names in its build's mapping.txt, beside log.txt and never in it — the raw
// log is not mutated (docs/02 constraint 7). Only what changed is stored: a
// line whose text the mapping changed, a tag the mapping names for every
// line of a version, a tag it names for one entry only (letters several
// classes share, settled by that entry's own stack), and a prefix section
// whose body it changed. It is regenerated from log.txt and
// the mappings whenever either changes, and deleted when no mapping applies.
//
//	header     32 B   magic, version, flags, line count, tag count,
//	                  section count, blob offset, entry-tag count
//	lines      12 B × lines     file line u32 (1-based), blob offset u32, length u32; by line
//	tags       per tag          u8 len + version, u8 len + tag, u8 len + name
//	entry tags per entry        first file line u32, u8 len + name
//	sections   12 B × sections  ordinal u32, blob offset u32, length u32
//	blob                        the texts, back to back

var retraceMagic = [8]byte{'S', 'I', 'F', 'T', 'R', 'T', 'R', 0}

const (
	retraceVersion    = 1
	retraceHeaderSize = 32
	retraceRecSize    = 12
)

// RetraceFile is the sidecar's name in a submission's directory.
const RetraceFile = "retrace.idx"

// RetraceTag is one tag the mapping names, for the lines of one version.
type RetraceTag struct {
	Version, Tag, Name string
}

// RetraceWriter writes a retrace sidecar. Lines must arrive in file order.
// Nothing appears at the path until Finish.
type RetraceWriter struct {
	path     string
	blob     *os.File
	blobW    *bufio.Writer
	off      uint32
	lines    []byte // 12 B records
	last     uint32
	tags     []RetraceTag
	entry    []byte // entry tags, encoded
	entries  int
	sections []byte
	done     bool
}

// NewRetraceWriter prepares to write path.
func NewRetraceWriter(path string) (*RetraceWriter, error) {
	blob, err := os.CreateTemp(filepath.Dir(path), ".rtr-blob-*")
	if err != nil {
		return nil, err
	}
	return &RetraceWriter{path: path, blob: blob, blobW: bufio.NewWriterSize(blob, 64<<10)}, nil
}

func (w *RetraceWriter) text(s string) (off, n uint32, err error) {
	if uint64(w.off)+uint64(len(s)) > 0xFFFFFFFF {
		return 0, 0, errors.New("the retraced text passes 4 GB")
	}
	if _, err := w.blobW.WriteString(s); err != nil {
		return 0, 0, err
	}
	off, n = w.off, uint32(len(s))
	w.off += n
	return off, n, nil
}

// Line records what file line n (1-based) reads with original names.
func (w *RetraceWriter) Line(n int, text string) error {
	if n < 1 || uint32(n) <= w.last {
		return fmt.Errorf("retrace line %d is out of order", n)
	}
	off, l, err := w.text(text)
	if err != nil {
		return err
	}
	w.last = uint32(n)
	w.lines = binary.LittleEndian.AppendUint32(w.lines, uint32(n))
	w.lines = binary.LittleEndian.AppendUint32(w.lines, off)
	w.lines = binary.LittleEndian.AppendUint32(w.lines, l)
	return nil
}

// Tag records the name the mapping gives a tag in one version's lines.
// Strings over 255 bytes cannot be stored and are skipped.
func (w *RetraceWriter) Tag(t RetraceTag) {
	if len(t.Version) > maxTableString || len(t.Tag) > maxTableString || len(t.Name) > maxTableString {
		return
	}
	w.tags = append(w.tags, t)
}

// EntryTag records the name the mapping gives the tag of the entry whose
// first line is line: letters several classes share, which the entry's
// own stack settles. A name over 255 bytes is skipped.
func (w *RetraceWriter) EntryTag(line int, name string) {
	if len(name) > maxTableString || line < 1 {
		return
	}
	w.entry = binary.LittleEndian.AppendUint32(w.entry, uint32(line))
	w.entry = append(w.entry, byte(len(name)))
	w.entry = append(w.entry, name...)
	w.entries++
}

// Section records a prefix section's body with original names.
func (w *RetraceWriter) Section(ordinal int, body string) error {
	off, l, err := w.text(body)
	if err != nil {
		return err
	}
	w.sections = binary.LittleEndian.AppendUint32(w.sections, uint32(ordinal))
	w.sections = binary.LittleEndian.AppendUint32(w.sections, off)
	w.sections = binary.LittleEndian.AppendUint32(w.sections, l)
	return nil
}

// Count is how many lines, tags (for a version and for an entry) and
// sections the writer holds.
func (w *RetraceWriter) Count() (lines, tags, sections int) {
	return len(w.lines) / retraceRecSize, len(w.tags) + w.entries, len(w.sections) / retraceRecSize
}

// Finish writes the sidecar atomically.
func (w *RetraceWriter) Finish() (err error) {
	if w.done {
		return errors.New("retrace writer already finished")
	}
	w.done = true
	blobName := w.blob.Name()
	defer func() {
		_ = w.blob.Close()
		_ = os.Remove(blobName)
	}()
	if err := w.blobW.Flush(); err != nil {
		return err
	}
	if _, err := w.blob.Seek(0, io.SeekStart); err != nil {
		return err
	}
	var tags []byte
	for _, t := range w.tags {
		for _, s := range []string{t.Version, t.Tag, t.Name} {
			tags = append(tags, byte(len(s)))
			tags = append(tags, s...)
		}
	}
	le := binary.LittleEndian
	hdr := make([]byte, retraceHeaderSize)
	copy(hdr, retraceMagic[:])
	le.PutUint16(hdr[8:], retraceVersion)
	le.PutUint32(hdr[12:], uint32(len(w.lines)/retraceRecSize))
	le.PutUint32(hdr[16:], uint32(len(w.tags)))
	le.PutUint32(hdr[20:], uint32(len(w.sections)/retraceRecSize))
	le.PutUint32(hdr[24:], uint32(retraceHeaderSize+len(w.lines)+len(tags)+len(w.entry)+len(w.sections)))
	le.PutUint32(hdr[28:], uint32(w.entries))
	r := io.MultiReader(bytes.NewReader(hdr), bytes.NewReader(w.lines), bytes.NewReader(tags), bytes.NewReader(w.entry), bytes.NewReader(w.sections), w.blob)
	_, err = WriteAtomic(w.path, r)
	return err
}

// Abort drops everything written so far.
func (w *RetraceWriter) Abort() {
	if w.done {
		return
	}
	w.done = true
	_ = w.blob.Close()
	_ = os.Remove(w.blob.Name())
}

// Retrace is an open retrace sidecar. The tables are in memory; texts are
// read from the file when asked for. Close it when done.
type Retrace struct {
	f        *os.File
	lines    []byte
	blobOff  int64
	size     int64
	tags     map[[2]string]string // {version, tag} → name
	entry    map[int]string       // an entry's first line → its tag's name
	sections map[int][2]uint32
}

// ErrBadRetrace means the sidecar is not ours or is cut short; the caller
// treats the log as untranslated and the reconcile writes it again.
var ErrBadRetrace = errors.New("the retrace sidecar is corrupt")

// OpenRetrace opens a sidecar; a missing one is os.ErrNotExist.
func OpenRetrace(path string) (*Retrace, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	rt, err := readRetrace(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return rt, nil
}

func readRetrace(f *os.File) (*Retrace, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	hdr := make([]byte, retraceHeaderSize)
	if _, err := f.ReadAt(hdr, 0); err != nil {
		return nil, ErrBadRetrace
	}
	le := binary.LittleEndian
	if [8]byte(hdr[:8]) != retraceMagic || le.Uint16(hdr[8:]) != retraceVersion {
		return nil, ErrBadRetrace
	}
	nl, nt, ns := int64(le.Uint32(hdr[12:])), int64(le.Uint32(hdr[16:])), int64(le.Uint32(hdr[20:]))
	ne := int64(le.Uint32(hdr[28:]))
	blobOff := int64(le.Uint32(hdr[24:]))
	if blobOff > st.Size() || retraceHeaderSize+nl*retraceRecSize+ns*retraceRecSize > blobOff {
		return nil, ErrBadRetrace
	}
	tables := make([]byte, blobOff-retraceHeaderSize)
	if _, err := f.ReadAt(tables, retraceHeaderSize); err != nil {
		return nil, ErrBadRetrace
	}
	rt := &Retrace{f: f, blobOff: blobOff, size: st.Size() - blobOff, tags: map[[2]string]string{}, entry: map[int]string{}, sections: map[int][2]uint32{}}
	rt.lines = tables[:nl*retraceRecSize]
	rest := tables[nl*retraceRecSize:]
	for i := int64(0); i < nt; i++ {
		var s [3]string
		for k := range s {
			if len(rest) < 1 || len(rest) < 1+int(rest[0]) {
				return nil, ErrBadRetrace
			}
			s[k] = string(rest[1 : 1+rest[0]])
			rest = rest[1+rest[0]:]
		}
		rt.tags[[2]string{s[0], s[1]}] = s[2]
	}
	for i := int64(0); i < ne; i++ {
		if len(rest) < 5 || len(rest) < 5+int(rest[4]) {
			return nil, ErrBadRetrace
		}
		rt.entry[int(le.Uint32(rest))] = string(rest[5 : 5+rest[4]])
		rest = rest[5+rest[4]:]
	}
	if int64(len(rest)) != ns*retraceRecSize {
		return nil, ErrBadRetrace
	}
	for i := 0; i < len(rest); i += retraceRecSize {
		rt.sections[int(le.Uint32(rest[i:]))] = [2]uint32{le.Uint32(rest[i+4:]), le.Uint32(rest[i+8:])}
	}
	return rt, nil
}

// Close closes the sidecar.
func (rt *Retrace) Close() error { return rt.f.Close() }

// Lines is how many lines the sidecar changes.
func (rt *Retrace) Lines() int { return len(rt.lines) / retraceRecSize }

func (rt *Retrace) read(off, n uint32) (string, error) {
	if int64(off)+int64(n) > rt.size {
		return "", ErrBadRetrace
	}
	b := make([]byte, n)
	if _, err := rt.f.ReadAt(b, rt.blobOff+int64(off)); err != nil {
		return "", err
	}
	return string(b), nil
}

// Line is what file line n reads with original names; false when the
// mapping changed nothing on it.
func (rt *Retrace) Line(n int) (string, bool, error) {
	le := binary.LittleEndian
	cnt := rt.Lines()
	i := sort.Search(cnt, func(i int) bool { return int(le.Uint32(rt.lines[i*retraceRecSize:])) >= n })
	if i >= cnt || int(le.Uint32(rt.lines[i*retraceRecSize:])) != n {
		return "", false, nil
	}
	rec := rt.lines[i*retraceRecSize:]
	s, err := rt.read(le.Uint32(rec[4:]), le.Uint32(rec[8:]))
	if err != nil {
		return "", false, err
	}
	return s, true, nil
}

// Tag is the name the mapping gives tag in version's lines.
func (rt *Retrace) Tag(version, tag string) (string, bool) {
	name, ok := rt.tags[[2]string{version, tag}]
	return name, ok
}

// EntryTag is the name the mapping gives the tag of the entry whose first
// line is line, when only that entry's own stack could settle it.
func (rt *Retrace) EntryTag(line int) (string, bool) {
	name, ok := rt.entry[line]
	return name, ok
}

// Section is a prefix section's body with original names.
func (rt *Retrace) Section(ordinal int) (string, bool, error) {
	rec, ok := rt.sections[ordinal]
	if !ok {
		return "", false, nil
	}
	s, err := rt.read(rec[0], rec[1])
	if err != nil {
		return "", false, err
	}
	return s, true, nil
}
