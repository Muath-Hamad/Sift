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

	"github.com/Muath-Hamad/sift/internal/parse"
)

// The sidecar index (log.idx) from docs/03-system-architecture.md §7: per
// line, the byte range in log.txt; per entry, the fields the viewer
// filters on. It is derived data — regenerable from log.txt — and it is
// what lets Sift page through a 15 MB log without a table of lines.
//
//	header      32 B   magic, version, flags, line count, entry count,
//	                   utc_offset_min (i32), reserved
//	lines       12 B × lines    offset u32, length u32, entry u32
//	entries     32 B × entries  see EntryRec
//	tag table   u16 count, then count × (u8 len, bytes)
//	version table               same
//
// Line records cover the LOGCAT and LOGGER bodies only; prefix sections
// live in the database. Entry records store their first line record's
// index so Line(n) is a binary search over entries plus an offset.

var (
	indexMagic = [8]byte{'S', 'I', 'F', 'T', 'I', 'D', 'X', 0}

	// ErrBadIndex means the file is missing, truncated, or not ours; the
	// caller rebuilds it from log.txt.
	ErrBadIndex = errors.New("the sidecar index is missing or corrupt")
)

const (
	indexVersion = 1
	// maxDiskLineCount is the most an entry record's u16 line count holds.
	maxDiskLineCount = 0xFFFF
	headerSize       = 32
	lineRecSize      = 12
	entryRecSize     = 32
	mainThreadID     = parse.MainThreadID
	maxTableString   = 255

	// entry flags
	FlagHasStack         = 1 << 0
	FlagFatal            = 1 << 1
	FlagContinuationOnly = 1 << 2
	FlagContinued        = 1 << 3 // the tail of a cut entry (task 9.2)
)

// LineRec locates one physical line in log.txt.
type LineRec struct {
	Offset uint32
	Length uint32
	Entry  uint32 // index into the entry table
}

// EntryRec is one entry's index record.
type EntryRec struct {
	LineStart uint32 // 1-based file line of the first line
	// LineCount is how many lines the entry spans. On disk it is a u16,
	// clamped at 0xFFFF; OpenIndex recovers a longer entry's true count
	// from the line table (task 8.12, n35), so old index files need no
	// rebuild.
	LineCount uint32
	Section   uint8 // 0 LOGGER 1 LOGCAT
	Level     uint8 // parse.Level
	TagID     uint16
	VersionID uint16
	Flags     uint16
	ThreadID  uint32 // numeric thread id; mainThreadID for "main"; tid for logcat
	LineRec   uint32 // index of the first line record
	TSMs      int64  // resolved epoch ms, 0 if unknown
}

// Header is the fixed part of the index.
type Header struct {
	Lines        uint32
	Entries      uint32
	UTCOffsetMin int32
}

// ---------- writer ----------

// IndexWriter implements parse.EntrySink. Line records stream to a temp
// file as entries arrive; entry records stay in memory (32 B each) because
// their timestamps can only be resolved once the parse is over.
type IndexWriter struct {
	path     string
	tmp      *os.File
	tmpW     *bufio.Writer
	lines    uint32
	entries  []EntryRec
	tags     *table
	versions *table
	done     bool
}

// NewIndexWriter prepares to write path. Nothing appears at path until
// Finish succeeds.
func NewIndexWriter(path string) (*IndexWriter, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".idx-lines-*")
	if err != nil {
		return nil, err
	}
	return &IndexWriter{
		path:     path,
		tmp:      tmp,
		tmpW:     bufio.NewWriterSize(tmp, 64<<10),
		tags:     newTable(),
		versions: newTable(),
	}, nil
}

// Entry records one entry and its lines. Timestamps arrive naive.
func (w *IndexWriter) Entry(e *parse.Entry) error {
	if len(e.Lines) == 0 {
		return nil
	}
	rec := EntryRec{
		LineStart: uint32(e.Lines[0].Number),
		LineCount: uint32(len(e.Lines)),
		Section:   uint8(e.Section),
		Level:     uint8(e.Level),
		TagID:     w.tags.id(e.Tag),
		VersionID: w.versions.id(e.Version),
		ThreadID:  threadID(e.Section, e.Thread),
		LineRec:   w.lines,
		TSMs:      e.TSMs,
	}
	if e.HasStack {
		rec.Flags |= FlagHasStack
	}
	if e.Fatal {
		rec.Flags |= FlagFatal
	}
	if e.Level != parse.LevelMarker && e.Tag == "" && e.TS == "" {
		rec.Flags |= FlagContinuationOnly
	}
	if e.Continued {
		rec.Flags |= FlagContinued
	}
	entryIdx := uint32(len(w.entries))
	w.entries = append(w.entries, rec)

	var buf [lineRecSize]byte
	for _, ln := range e.Lines {
		binary.LittleEndian.PutUint32(buf[0:], uint32(ln.Offset))
		binary.LittleEndian.PutUint32(buf[4:], uint32(ln.Length))
		binary.LittleEndian.PutUint32(buf[8:], entryIdx)
		if _, err := w.tmpW.Write(buf[:]); err != nil {
			return err
		}
		w.lines++
	}
	return nil
}

// Finish resolves every timestamp with the device's offset and writes the
// index atomically.
func (w *IndexWriter) Finish(utcOffsetMin int) (err error) {
	if w.done {
		return errors.New("index writer already finished")
	}
	w.done = true
	defer func() {
		_ = w.tmp.Close()
		_ = os.Remove(w.tmp.Name())
	}()
	if err := w.tmpW.Flush(); err != nil {
		return err
	}
	if _, err := w.tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}

	var hdr [headerSize]byte
	copy(hdr[0:], indexMagic[:])
	binary.LittleEndian.PutUint16(hdr[8:], indexVersion)
	binary.LittleEndian.PutUint16(hdr[10:], 0)
	binary.LittleEndian.PutUint32(hdr[12:], w.lines)
	binary.LittleEndian.PutUint32(hdr[16:], uint32(len(w.entries)))
	binary.LittleEndian.PutUint32(hdr[20:], uint32(int32(utcOffsetMin)))

	ents := make([]byte, len(w.entries)*entryRecSize)
	for i, e := range w.entries {
		if e.TSMs != 0 {
			e.TSMs -= int64(utcOffsetMin) * 60_000
		}
		putEntry(ents[i*entryRecSize:], e)
	}
	tables := append(w.tags.encode(), w.versions.encode()...)

	whole := io.MultiReader(bytes.NewReader(hdr[:]), w.tmp, bytes.NewReader(ents), bytes.NewReader(tables))
	_, err = WriteAtomic(w.path, whole)
	return err
}

// Abort discards everything; safe after Finish.
func (w *IndexWriter) Abort() {
	if !w.done {
		w.done = true
		_ = w.tmp.Close()
		_ = os.Remove(w.tmp.Name())
	}
}

func putEntry(b []byte, e EntryRec) {
	le := binary.LittleEndian
	le.PutUint32(b[0:], e.LineStart)
	le.PutUint16(b[4:], uint16(min(e.LineCount, maxDiskLineCount)))
	b[6] = e.Section
	b[7] = e.Level
	le.PutUint16(b[8:], e.TagID)
	le.PutUint16(b[10:], e.VersionID)
	le.PutUint16(b[12:], e.Flags)
	le.PutUint16(b[14:], 0)
	le.PutUint32(b[16:], e.ThreadID)
	le.PutUint32(b[20:], e.LineRec)
	le.PutUint64(b[24:], uint64(e.TSMs))
}

func getEntry(b []byte) EntryRec {
	le := binary.LittleEndian
	return EntryRec{
		LineStart: le.Uint32(b[0:]),
		LineCount: uint32(le.Uint16(b[4:])),
		Section:   b[6],
		Level:     b[7],
		TagID:     le.Uint16(b[8:]),
		VersionID: le.Uint16(b[10:]),
		Flags:     le.Uint16(b[12:]),
		ThreadID:  le.Uint32(b[16:]),
		LineRec:   le.Uint32(b[20:]),
		TSMs:      int64(le.Uint64(b[24:])),
	}
}

// threadID is parse.ThreadID: the writer and the filter must agree, and
// a parser that names its threads (iOS processes) needs the same mapping
// for its Report.Threads.
func threadID(section parse.Section, thread string) uint32 {
	return parse.ThreadID(section, thread)
}

// table interns strings into small ids in first-seen order.
type table struct {
	ids  map[string]uint16
	strs []string
}

// newTable reserves id 0 for "" so an entry without a tag or version maps
// to the same id regardless of file order.
func newTable() *table {
	return &table{ids: map[string]uint16{"": 0}, strs: []string{""}}
}

func (t *table) id(s string) uint16 {
	if len(s) > maxTableString {
		s = s[:maxTableString]
	}
	if id, ok := t.ids[s]; ok {
		return id
	}
	if len(t.strs) >= 0xFFFF {
		return 0xFFFF // overflow bucket; unrealistic for tags/versions
	}
	id := uint16(len(t.strs))
	t.ids[s] = id
	t.strs = append(t.strs, s)
	return id
}

func (t *table) encode() []byte {
	var b bytes.Buffer
	var n [2]byte
	binary.LittleEndian.PutUint16(n[:], uint16(len(t.strs)))
	b.Write(n[:])
	for _, s := range t.strs {
		b.WriteByte(byte(len(s)))
		b.WriteString(s)
	}
	return b.Bytes()
}

func decodeTable(b []byte) ([]string, []byte, error) {
	if len(b) < 2 {
		return nil, nil, ErrBadIndex
	}
	n := int(binary.LittleEndian.Uint16(b))
	b = b[2:]
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		if len(b) < 1 {
			return nil, nil, ErrBadIndex
		}
		l := int(b[0])
		if len(b) < 1+l {
			return nil, nil, ErrBadIndex
		}
		out = append(out, string(b[1:1+l]))
		b = b[1+l:]
	}
	return out, b, nil
}

// ---------- reader ----------

// Index is a loaded sidecar. The line table and entry table are read in
// full (≈ 12 B and 32 B per record) for the life of the request.
type Index struct {
	Header   Header
	lines    []byte
	entries  []EntryRec
	tags     []string
	versions []string
}

// OpenIndex reads and validates path. A missing or foreign file is
// ErrBadIndex so the caller can rebuild.
func OpenIndex(path string) (*Index, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrBadIndex
		}
		return nil, err
	}
	return parseIndex(b)
}

// CheckIndex reports whether path is a usable sidecar without loading it:
// it reads the 32-byte header and compares the file's length with what the
// header claims. That is cheap enough to run over every ready submission at
// startup (task 7.2), where OpenIndex would read every index into memory.
// A missing, truncated or foreign file is ErrBadIndex — the caller
// rebuilds; anything else is a real I/O error worth surfacing.
func CheckIndex(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrBadIndex
		}
		return err
	}
	defer f.Close()

	var h [headerSize]byte
	if _, err := io.ReadFull(f, h[:]); err != nil {
		return ErrBadIndex
	}
	le := binary.LittleEndian
	if !bytes.Equal(h[:8], indexMagic[:]) || le.Uint16(h[8:]) != indexVersion {
		return ErrBadIndex
	}
	st, err := f.Stat()
	if err != nil {
		return err
	}
	lines := int64(le.Uint32(h[12:]))
	entries := int64(le.Uint32(h[16:]))
	// +4: the tag and version tables are at least their two u16 counts.
	if st.Size() < headerSize+lines*lineRecSize+entries*entryRecSize+4 {
		return ErrBadIndex
	}
	return nil
}

func parseIndex(b []byte) (*Index, error) {
	if len(b) < headerSize || !bytes.Equal(b[:8], indexMagic[:]) {
		return nil, ErrBadIndex
	}
	le := binary.LittleEndian
	if le.Uint16(b[8:]) != indexVersion {
		return nil, ErrBadIndex
	}
	ix := &Index{Header: Header{
		Lines:        le.Uint32(b[12:]),
		Entries:      le.Uint32(b[16:]),
		UTCOffsetMin: int32(le.Uint32(b[20:])),
	}}
	p := headerSize
	ln := int(ix.Header.Lines) * lineRecSize
	en := int(ix.Header.Entries) * entryRecSize
	if len(b) < p+ln+en {
		return nil, ErrBadIndex
	}
	ix.lines = b[p : p+ln]
	p += ln
	ix.entries = make([]EntryRec, ix.Header.Entries)
	for i := range ix.entries {
		ix.entries[i] = getEntry(b[p+i*entryRecSize:])
	}
	// an entry of 0xFFFF lines or more was clamped on disk; its lines run
	// to the next entry's first line record
	for i := range ix.entries {
		e := &ix.entries[i]
		if e.LineCount < maxDiskLineCount {
			continue
		}
		next := ix.Header.Lines
		if i+1 < len(ix.entries) {
			next = ix.entries[i+1].LineRec
		}
		if next > e.LineRec && next-e.LineRec > e.LineCount {
			e.LineCount = next - e.LineRec
		}
	}
	p += en
	var err error
	rest := b[p:]
	if ix.tags, rest, err = decodeTable(rest); err != nil {
		return nil, err
	}
	if ix.versions, _, err = decodeTable(rest); err != nil {
		return nil, err
	}
	return ix, nil
}

// Entries is the full entry table in file order.
func (ix *Index) Entries() []EntryRec { return ix.entries }

// Entry returns entry i.
func (ix *Index) Entry(i int) (EntryRec, bool) {
	if i < 0 || i >= len(ix.entries) {
		return EntryRec{}, false
	}
	return ix.entries[i], true
}

// Tag and Version resolve interned ids; unknown ids are "".
func (ix *Index) Tag(id uint16) string {
	if int(id) < len(ix.tags) {
		return ix.tags[id]
	}
	return ""
}

// Version resolves a version id.
func (ix *Index) Version(id uint16) string {
	if int(id) < len(ix.versions) {
		return ix.versions[id]
	}
	return ""
}

// Tags and Versions list the interned strings, in first-seen order.
func (ix *Index) Tags() []string     { return ix.tags }
func (ix *Index) Versions() []string { return ix.versions }

// LineRec returns line record i.
func (ix *Index) LineRec(i int) (LineRec, bool) {
	if i < 0 || i >= int(ix.Header.Lines) {
		return LineRec{}, false
	}
	le := binary.LittleEndian
	b := ix.lines[i*lineRecSize:]
	return LineRec{Offset: le.Uint32(b), Length: le.Uint32(b[4:]), Entry: le.Uint32(b[8:])}, true
}

// EntryLines returns the line records of entry i.
func (ix *Index) EntryLines(i int) []LineRec {
	e, ok := ix.Entry(i)
	if !ok {
		return nil
	}
	out := make([]LineRec, 0, e.LineCount)
	for k := 0; k < int(e.LineCount); k++ {
		r, ok := ix.LineRec(int(e.LineRec) + k)
		if !ok {
			break
		}
		out = append(out, r)
	}
	return out
}

// EntryAt returns the index of the entry containing file line n.
func (ix *Index) EntryAt(n int) (int, bool) {
	i := sort.Search(len(ix.entries), func(i int) bool { return int(ix.entries[i].LineStart) > n }) - 1
	if i < 0 {
		return 0, false
	}
	e := ix.entries[i]
	if n >= int(e.LineStart)+int(e.LineCount) {
		return 0, false
	}
	return i, true
}

// Line locates file line n, if it is a body line.
func (ix *Index) Line(n int) (LineRec, bool) {
	i, ok := ix.EntryAt(n)
	if !ok {
		return LineRec{}, false
	}
	e := ix.entries[i]
	return ix.LineRec(int(e.LineRec) + n - int(e.LineStart))
}

// Filter selects entries for a Window. Zero values mean "any".
type Filter struct {
	Section  parse.Section
	Levels   uint8 // bitmask: 1<<Level; 0 = all
	Tags     map[string]bool
	Thread   string // "main", a numeric id, or a logcat tid
	Version  string
	AllSects bool // ignore Section

	// HideTags drops every entry under these tags, and Skip every entry
	// whose index it answers yes for — the viewer's "Hide this tag" and
	// "Hide lines like this" (task 11.4). They narrow the stream before
	// the other filters: a hidden entry shows in no facet count.
	HideTags map[string]bool
	Skip     func(i int) bool
	// HideThreads and HideVersions drop every entry of these threads (as
	// Thread takes them) and versions, the filters panel's Hide (12.2);
	// they narrow the stream as HideTags does.
	HideThreads  map[string]bool
	HideVersions map[string]bool

	// FromLine and ToLine keep the entries that start on these file lines,
	// both included: one log of a report that joined several, its tab in
	// the viewer (13.2). A ToLine of 0 keeps every line. An entry out of
	// the range is out of the stream: no window, facet or total counts it.
	FromLine, ToLine int
}

// InScope is whether entry e starts within f's lines (13.2).
func (f Filter) InScope(e EntryRec) bool {
	return f.ToLine == 0 || (int(e.LineStart) >= f.FromLine && int(e.LineStart) <= f.ToLine)
}

// LevelMask builds a Levels bitmask from letters, e.g. "WE".
func LevelMask(letters string) uint8 {
	var m uint8
	for _, c := range letters {
		switch c {
		case 'V':
			m |= 1 << parse.LevelV
		case 'D':
			m |= 1 << parse.LevelD
		case 'I':
			m |= 1 << parse.LevelI
		case 'W':
			m |= 1 << parse.LevelW
		case 'E':
			m |= 1 << parse.LevelE
		}
	}
	return m
}

// Matcher compiles a Filter against this index's tables into a predicate.
func (ix *Index) Matcher(f Filter) func(i int, e EntryRec) bool { return ix.matcher(f) }

// Facets are the counts the viewer's facets panel shows (task 11.1): for
// each level, tag, thread and version, how many entries of the section
// would show if that value were chosen with every other filter kept —
// each dimension is counted under all the filters but its own, so a tag
// the level filter hides counts nothing, and picking a level never makes
// the level counts lie. Matched is the entries every filter lets through.
type Facets struct {
	Total    int            // entries in the section
	Hidden   int            // of those, the ones the hide filters drop (11.4, 12.2)
	Matched  int            // entries every filter lets through
	Levels   [8]int         // by parse.Level
	Tags     map[uint16]int // by tag id
	Threads  map[uint32]int // by thread id
	Versions map[uint16]int // by version id
}

// Facets counts f's section, one dimension at a time.
func (ix *Index) Facets(f Filter) Facets {
	out := Facets{Tags: map[uint16]int{}, Threads: map[uint32]int{}, Versions: map[uint16]int{}}
	p := ix.parts(f)
	for i, e := range ix.entries {
		if (!f.AllSects && parse.Section(e.Section) != f.Section) || !f.InScope(e) {
			continue
		}
		out.Total++
		if p.hidden(i, e) {
			out.Hidden++
			continue
		}
		lv, tg, vr, th := p.level(e), p.tag(e), p.version(e), p.thread(e)
		if tg && vr && th {
			out.Levels[e.Level&7]++
		}
		if lv && vr && th {
			out.Tags[e.TagID]++
		}
		if lv && tg && vr {
			out.Threads[e.ThreadID]++
		}
		if lv && tg && th {
			out.Versions[e.VersionID]++
		}
		if lv && tg && vr && th {
			out.Matched++
		}
	}
	return out
}

// filterParts is a Filter resolved against the index's interned names,
// one test per dimension; matcher and Facets share it.
type filterParts struct {
	f              Filter
	tagIDs         map[uint16]bool
	hideTagIDs     map[uint16]bool
	hideThreadIDs  map[uint32]bool
	hideVersionIDs map[uint16]bool
	versionID      int
	hasVersion     bool
	threadID       uint32
	hasThread      bool
}

func (ix *Index) parts(f Filter) filterParts {
	p := filterParts{f: f, versionID: -1, hasVersion: f.Version != "", hasThread: f.Thread != ""}
	if len(f.Tags) > 0 {
		p.tagIDs = map[uint16]bool{}
		for id, t := range ix.tags {
			if f.Tags[t] {
				p.tagIDs[uint16(id)] = true
			}
		}
	}
	if len(f.HideTags) > 0 {
		p.hideTagIDs = map[uint16]bool{}
		for id, t := range ix.tags {
			if f.HideTags[t] {
				p.hideTagIDs[uint16(id)] = true
			}
		}
	}
	if len(f.HideVersions) > 0 {
		p.hideVersionIDs = map[uint16]bool{}
		for id, v := range ix.versions {
			if f.HideVersions[v] {
				p.hideVersionIDs[uint16(id)] = true
			}
		}
	}
	if p.hasVersion {
		for id, v := range ix.versions {
			if v == f.Version {
				p.versionID = id
			}
		}
	}
	if p.hasThread {
		p.threadID = threadID(f.Section, f.Thread)
	}
	// a hidden thread resolves as the Thread filter does, so an iOS
	// process hides by its name and a logcat thread by its tid
	if len(f.HideThreads) > 0 {
		p.hideThreadIDs = map[uint32]bool{}
		for t := range f.HideThreads {
			p.hideThreadIDs[threadID(f.Section, t)] = true
		}
	}
	return p
}

// hidden is the viewer's "hide" (11.4, 12.2): a hidden tag, thread or
// version, or an entry Skip names
func (p filterParts) hidden(i int, e EntryRec) bool {
	return p.hideTagIDs[e.TagID] || p.hideThreadIDs[e.ThreadID] || p.hideVersionIDs[e.VersionID] || (p.f.Skip != nil && p.f.Skip(i))
}

// markers and continuation-only entries follow the "all levels" rule
func (p filterParts) level(e EntryRec) bool {
	return p.f.Levels == 0 || e.Level > uint8(parse.LevelE) || p.f.Levels&(1<<e.Level) != 0
}
func (p filterParts) tag(e EntryRec) bool { return p.tagIDs == nil || p.tagIDs[e.TagID] }
func (p filterParts) version(e EntryRec) bool {
	return !p.hasVersion || int(e.VersionID) == p.versionID
}
func (p filterParts) thread(e EntryRec) bool { return !p.hasThread || e.ThreadID == p.threadID }

// matcher compiles a Filter against this index's tables; i is the
// entry's index, which Skip is asked about.
func (ix *Index) matcher(f Filter) func(i int, e EntryRec) bool {
	p := ix.parts(f)
	return func(i int, e EntryRec) bool {
		if (!f.AllSects && parse.Section(e.Section) != f.Section) || !f.InScope(e) {
			return false
		}
		return !p.hidden(i, e) && p.level(e) && p.tag(e) && p.version(e) && p.thread(e)
	}
}

// Window returns the indices of the matching entries from the offset-th
// match, at most limit of them, plus the total number of matches.
func (ix *Index) Window(f Filter, offset, limit int) (indices []int, matched int) {
	match := ix.matcher(f)
	for i, e := range ix.entries {
		if !match(i, e) {
			continue
		}
		if matched >= offset && len(indices) < limit {
			indices = append(indices, i)
		}
		matched++
	}
	return indices, matched
}

// Locate finds the entry containing file line n and its position among
// the entries f matches, so the viewer can scroll to it. When the entry
// itself does not match f, the position is that of the next match.
func (ix *Index) Locate(f Filter, n int) (entry, position int, ok bool) {
	i, ok := ix.EntryAt(n)
	if !ok {
		return 0, 0, false
	}
	match := ix.matcher(f)
	pos := 0
	for k := 0; k < i; k++ {
		if match(k, ix.entries[k]) {
			pos++
		}
	}
	return i, pos, true
}

// ReadLines reads line records from log.txt.
func ReadLines(log io.ReaderAt, recs []LineRec) ([]string, error) {
	out := make([]string, len(recs))
	for i, r := range recs {
		// a line the parser cut (parse.MaxLine and over) is served cut the
		// same way, head plus marker (task 9.8): the raw file keeps every
		// byte for the download, but no window carries a 20 MB line
		if r.Length >= parse.MaxLine {
			buf := make([]byte, parse.LongLineText)
			if _, err := log.ReadAt(buf, int64(r.Offset)); err != nil && !errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("read line at %d: %w", r.Offset, err)
			}
			out[i] = string(buf) + parse.LongLineMarker(int(r.Length))
			continue
		}
		buf := make([]byte, r.Length)
		if _, err := log.ReadAt(buf, int64(r.Offset)); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("read line at %d: %w", r.Offset, err)
		}
		out[i] = string(bytes.TrimSuffix(buf, []byte("\r")))
	}
	return out, nil
}

// Size is what an index with these counts occupies, before the tables.
func Size(lines, entries int) int {
	return headerSize + lines*lineRecSize + entries*entryRecSize
}
