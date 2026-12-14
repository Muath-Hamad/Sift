package ingest

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Container is the wrapper an upload arrived in, detected by magic bytes
// (docs/03-system-architecture.md §5.2), never by extension.
type Container string

const (
	Zip  Container = "zip"
	Gzip Container = "gzip"
	Text Container = "text"
)

// Sentences shown to the admin. Copy from docs/05-design-spec.md §10 where
// it has one.
var (
	ErrNotLog       = errors.New("This file does not look like an Android or iOS debug log.")
	ErrNoLogInZip   = errors.New("Zip contains no debug log.")
	ErrMultipleLogs = errors.New("Zip contains more than one log.")
	ErrUnsafePath   = errors.New("Zip contains an unsafe path; refusing to read it.")
	ErrTooManyLogs  = fmt.Errorf("Zip contains more than %d logs, which is more than one report holds. Upload each report on its own.", MaxLogMembers)
)

// MaxLogMembers caps the logs one zip may hold (task 8.12, n40). An iOS
// report carries up to five (docs/reference/ios-debuglog-anatomy.md); a
// zip of ten thousand was accepted and rendered an 8.6 MB page.
const MaxLogMembers = 16

// Limits are the decompression guards from §11.
type Limits struct {
	// MaxDecompressed is the absolute cap on a log's decompressed size.
	MaxDecompressed int64
	// MaxRatio rejects a log whose decompressed size exceeds MaxRatio ×
	// its compressed size — but only once it is also larger than
	// RatioFloor, because ordinary log text compresses 10–20× and the
	// ratio alone would reject real reports. See docs/DECISIONS.md.
	MaxRatio   int64
	RatioFloor int64
	// MaxMessage is the largest member considered as the user message.
	MaxMessage int64
}

// DefaultLimits: 256 MB absolute, 8× ratio applied above 32 MB, 64 KB message.
var DefaultLimits = Limits{
	MaxDecompressed: 256 << 20,
	MaxRatio:        8,
	RatioFloor:      32 << 20,
	MaxMessage:      64 << 10,
}

// Member is one log inside an upload. Open yields its decompressed text
// with the size guard applied; the caller reads it to the end and closes
// it. A member may be opened more than once.
type Member struct {
	Name string // the zip member's base name; empty for a loose text or gzip upload
	Path string // the member's full path in the zip, which is unique where Name need not be (n2)
	Open func() (io.ReadCloser, error)
}

// Result is an extracted upload: its log members in archive order — one
// for a text or gzip upload, one or more for a zip whose platform allows
// several (§5.2) — and the user's message. Close releases the archive once
// every member has been read.
type Result struct {
	Container Container
	Platform  parse.Platform
	Message   string
	// Reason is the reason picked in the Android feedback form, when the
	// message came from a Feedback.txt that carries one (task 10.2).
	Reason  string
	Members []Member
	// MessagePath is the message member's path in the zip when the report
	// holds the message alone, no log (task 13.4); Members is then empty.
	MessagePath string
	closer      io.Closer
}

// Close releases what Extract holds open. It is safe to call more than once:
// Receive releases the upload before filing it and closes again on return.
func (r *Result) Close() error {
	if r.closer == nil {
		return nil
	}
	c := r.closer
	r.closer = nil
	return c.Close()
}

// DetectContainer classifies by the first bytes.
func DetectContainer(head []byte) Container {
	switch {
	case bytes.HasPrefix(head, []byte{0x50, 0x4B, 0x03, 0x04}):
		return Zip
	case bytes.HasPrefix(head, []byte{0x1F, 0x8B}):
		return Gzip
	default:
		return Text
	}
}

// Extract opens the uploaded file at p, works out what it is, finds the
// log inside it, and asks the registry which platform produced it. The
// file's name plays no part.
func Extract(p string, reg *parse.Registry, lim Limits) (*Result, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if st.Size() == 0 {
		f.Close()
		return nil, emptyFile()
	}
	head := make([]byte, 4)
	n, _ := io.ReadFull(f, head)
	head = head[:n]

	switch DetectContainer(head) {
	case Zip:
		f.Close()
		return extractZip(p, st.Size(), reg, lim, 0)
	case Gzip:
		return extractGzip(p, f, st.Size(), reg, lim)
	default:
		return extractText(p, f, reg)
	}
}

func extractText(p string, f *os.File, reg *parse.Registry) (*Result, error) {
	defer f.Close()
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(f, 64<<10)
	platform, ok := reg.Detect(br)
	if !ok {
		head, _ := br.Peek(4096)
		return nil, notLog(head)
	}
	open := func() (io.ReadCloser, error) { return os.Open(p) }
	return &Result{Container: Text, Platform: platform, Members: []Member{{Open: open}}}, nil
}

func extractGzip(p string, f *os.File, compressed int64, reg *parse.Registry, lim Limits) (*Result, error) {
	defer f.Close()
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, wrong(ErrNotLog, "This .gz file is damaged or cut short. Export the report again and upload it.")
	}
	guarded := &guard{r: gz, compressed: compressed, lim: lim}
	br := bufio.NewReaderSize(guarded, 64<<10)
	platform, ok := reg.Detect(br)
	if !ok {
		head, perr := br.Peek(4096)
		if perr != nil && perr != io.EOF && perr != bufio.ErrBufferFull {
			if _, known := known(perr); known {
				return nil, explain(perr, "") // the size guard's own sentence
			}
			return nil, wrong(ErrNotLog, "This .gz file is damaged or cut short. Export the report again and upload it.")
		}
		if kindOf(head) == "a tar archive" {
			return nil, wrong(ErrNotLog, "This file is a tar.gz archive, not a debug log. %s", howToUpload)
		}
		return nil, notLog(head)
	}
	open := func() (io.ReadCloser, error) {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		gz, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			return nil, ErrNotLog
		}
		return readCloser{&guard{r: gz, compressed: compressed, lim: lim}, f}, nil
	}
	return &Result{Container: Gzip, Platform: platform, Members: []Member{{Open: open}}}, nil
}

// extractZip applies the §5.2 member rules: content decides, names do not;
// the message is the largest small text member left over; nested zips and
// directories are ignored; unsafe paths reject the upload. One log member
// is the log. Several are kept, in archive order, only when they are all
// the same platform and that platform's registration allows it (an iOS
// report holds up to five); otherwise the zip is refused.
// A zip holding one other zip and no log — the app's zip zipped again —
// is opened once (depth 1) and read as that zip (task 11.7). A zip
// holding the tester's message alone is a message-only report, with no
// members (messageOnly, task 13.4).
func extractZip(p string, size int64, reg *parse.Registry, lim Limits, depth int) (*Result, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		// the magic bytes said zip, so this is a zip that cannot be read
		// — cut short in transfer, most often — not a file of another
		// kind (task 9.10, N17)
		return nil, sentence(msgDamaged, err)
	}
	// zr stays open for the members; closed on error or by Result.Close.

	type logMember struct {
		f    *zip.File
		plat parse.Platform
		gz   bool
	}
	var (
		logs      []logMember
		msgFile   *zip.File
		msgBytes  int64
		names     []string    // every member, for telling a document from a report
		nested    []*zip.File // zips inside the zip
		others    []*zip.File // members that are neither a log nor a zip
		encrypted bool
	)
	for _, m := range zr.File {
		if m.FileInfo().IsDir() {
			continue
		}
		if !safeMemberPath(m.Name) {
			zr.Close()
			return nil, ErrUnsafePath
		}
		if finderArtefact(m.Name) {
			continue
		}
		names = append(names, m.Name)
		if m.Flags&0x1 != 0 {
			encrypted = true // its bytes cannot be read without the password
			continue
		}
		isGz, isZip, plat, ok := sniffMember(m, reg, lim)
		if isZip {
			nested = append(nested, m) // followed only when nothing else is a log
			continue
		}
		if ok {
			logs = append(logs, logMember{m, plat, isGz})
			if len(logs) > MaxLogMembers {
				// no need to sniff the rest (n40)
				zr.Close()
				return nil, ErrTooManyLogs
			}
			continue
		}
		others = append(others, m)
		if isGz {
			continue // a gzip member that is not a log is not a message either
		}
		if isMessageCandidate(m, lim) && int64(m.UncompressedSize64) > msgBytes {
			msgFile, msgBytes = m, int64(m.UncompressedSize64)
		}
	}
	if len(logs) == 0 {
		switch {
		case encrypted:
			zr.Close()
			return nil, encryptedZip()
		case len(nested) == 1 && depth == 0:
			return unwrapNested(zr, nested[0], filepath.Dir(p), reg, lim)
		}
		if len(nested) == 0 && len(others) == 1 {
			res, err := messageOnly(others[0], lim)
			if res != nil || err != nil {
				zr.Close()
				return res, err
			}
		}
		rest := make([]string, len(others))
		for i, m := range others {
			rest[i] = m.Name
		}
		zr.Close()
		return nil, noLogIn(names, nested, rest)
	}
	plats := make([]parse.Platform, len(logs))
	for i, l := range logs {
		plats[i] = l.plat
	}
	plat := logs[0].plat
	for _, l := range logs[1:] {
		if l.plat != plat {
			zr.Close()
			return nil, severalReports(plats)
		}
	}
	if len(logs) > 1 && !reg.MultiLog(plat) {
		zr.Close()
		return nil, severalReports(plats)
	}

	message, reason := "", ""
	if msgFile != nil {
		message, reason = readMessage(msgFile, lim)
	}

	members := make([]Member, 0, len(logs))
	for _, l := range logs {
		l := l
		members = append(members, Member{
			Name: path.Base(l.f.Name),
			Path: l.f.Name,
			Open: func() (io.ReadCloser, error) { return openMember(l.f, l.gz, lim) },
		})
	}
	return &Result{Container: Zip, Platform: plat, Message: message, Reason: reason, Members: members, closer: zr}, nil
}

// openMember opens one log member: gunzipped if it is gzip, size-guarded
// either way.
func openMember(m *zip.File, isGz bool, lim Limits) (io.ReadCloser, error) {
	rc, err := m.Open()
	if err != nil {
		return nil, fmt.Errorf("open zip member: %w", err)
	}
	var r io.Reader = rc
	if isGz {
		gz, err := gzip.NewReader(rc)
		if err != nil {
			rc.Close()
			return nil, ErrNotLog
		}
		r = gz
	}
	return readCloser{&guard{r: r, compressed: int64(m.CompressedSize64), lim: lim}, rc}, nil
}

// sniffMember opens a member just far enough to classify it.
func sniffMember(m *zip.File, reg *parse.Registry, lim Limits) (isGzip, isZip bool, plat parse.Platform, ok bool) {
	rc, err := m.Open()
	if err != nil {
		return false, false, "", false
	}
	defer rc.Close()

	var r io.Reader = &guard{r: rc, compressed: int64(m.CompressedSize64), lim: lim}
	br := bufio.NewReaderSize(r, 64<<10)
	head, _ := br.Peek(4)
	switch DetectContainer(head) {
	case Zip:
		return false, true, "", false
	case Gzip:
		gz, err := gzip.NewReader(br)
		if err != nil {
			return true, false, "", false
		}
		br = bufio.NewReaderSize(gz, 64<<10)
		plat, ok = reg.Detect(br)
		return true, false, plat, ok
	}
	plat, ok = reg.Detect(br)
	return false, false, plat, ok
}

// isMessageCandidate: .txt, .md or no extension, small, and (checked when
// read) valid UTF-8 text.
func isMessageCandidate(m *zip.File, lim Limits) bool {
	if int64(m.UncompressedSize64) > lim.MaxMessage || m.UncompressedSize64 == 0 {
		return false
	}
	ext := strings.ToLower(path.Ext(m.Name))
	return ext == ".txt" || ext == ".md" || ext == ""
}

func readMessage(m *zip.File, lim Limits) (message, reason string) {
	b, err := readSmall(m, lim.MaxMessage)
	if err != nil || !messageBytes(b, lim) {
		return "", ""
	}
	return messageText(string(b))
}

// readSmall reads at most max+1 bytes of a member, so a caller can tell
// one larger than max.
func readSmall(m *zip.File, max int64) ([]byte, error) {
	rc, err := m.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, max+1))
}

// messageBytes: within the message bound, UTF-8 and free of NUL bytes.
func messageBytes(b []byte, lim Limits) bool {
	return int64(len(b)) <= lim.MaxMessage && utf8.Valid(b) && bytes.IndexByte(b, 0) < 0
}

// iosMessagePrefix starts the name of the message member the iOS support
// form writes (docs/reference/ios-debuglog-anatomy.md §1).
const iosMessagePrefix = "message_description_"

// messageOnly reads a zip whose one member is the tester's message, sent
// by the app's support form without a log (task 13.4): Android's
// Feedback.txt, known by its banner, or iOS's message_description_….txt,
// known by its name — the iOS message has no banner, so its name is all
// there is (docs/DECISIONS.md). A member that is neither is not a message
// and gets nil, nil; one that is, but holds no readable text, is refused.
func messageOnly(m *zip.File, lim Limits) (*Result, error) {
	b, err := readSmall(m, lim.MaxMessage)
	if err != nil {
		return nil, nil
	}
	var plat parse.Platform
	switch {
	case feedbackOnly(b):
		plat = parse.Android
	case strings.HasPrefix(path.Base(m.Name), iosMessagePrefix):
		plat = parse.IOS
	default:
		return nil, nil
	}
	if int64(len(b)) > lim.MaxMessage {
		return nil, wrong(ErrNoLogInZip, "This zip holds no debug log, and its one file (%s) is larger than %d KB, more than a tester's message. %s", path.Base(m.Name), lim.MaxMessage>>10, howToUpload)
	}
	message, reason := "", ""
	if messageBytes(b, lim) {
		message, reason = messageText(string(b))
	}
	if message == "" {
		return nil, wrong(ErrNoLogInZip, "This zip holds no debug log, and the tester's message in it (%s) is empty or not text, so there is nothing to keep. %s", path.Base(m.Name), howToUpload)
	}
	return &Result{Container: Zip, Platform: plat, Message: message, Reason: reason, MessagePath: m.Name}, nil
}

// feedbackBanner opens the Feedback.txt the Android export writes beside
// the log (docs/reference/signal-debuglog-anatomy.md §1): a banner, then
// "Reason: <the category the user picked>" and "Comment:" followed by
// what they typed, in whatever language. The message shown is the reason
// and the comment joined with a dash, as the owner asked (2026-09-08);
// any other member is its text, trimmed. The reason also comes back on
// its own, for the list's Reason filter (task 10.2).
var feedbackBanner = regexp.MustCompile(`^=+ *FEEDBACK *=+$`)

func messageText(text string) (message, reason string) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	first, rest, _ := strings.Cut(text, "\n")
	if !feedbackBanner.MatchString(strings.TrimSpace(first)) {
		return text, ""
	}
	var comment string
	inComment := false
	for _, line := range strings.Split(rest, "\n") {
		switch {
		case inComment:
			comment += line + "\n"
		case strings.HasPrefix(line, "Reason:"):
			reason = strings.TrimSpace(strings.TrimPrefix(line, "Reason:"))
		case strings.HasPrefix(line, "Comment:"):
			comment = strings.TrimSpace(strings.TrimPrefix(line, "Comment:"))
			if comment != "" {
				comment += "\n"
			}
			inComment = true
		}
	}
	comment = strings.TrimSpace(comment)
	switch {
	case reason != "" && comment != "":
		return reason + " — " + comment, reason
	case comment != "":
		return comment, ""
	}
	return reason, reason
}

// safeMemberPath rejects absolute paths, Windows drive letters, and any
// ".." component. Names are never used to write to disk, but a zip built
// to escape a directory is not one we want to read either. A colon
// elsewhere in a name is ordinary: the Android export names its folder
// with the time of day ("…_2026-06-24T12:44:20/DebugLogs.txt").
func safeMemberPath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") || driveLetter(name) {
		return false
	}
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return false
		}
	}
	return true
}

// guard enforces the decompression limits while streaming.
type guard struct {
	r          io.Reader
	compressed int64
	lim        Limits
	n          int64
}

func (g *guard) Read(p []byte) (int, error) {
	n, err := g.r.Read(p)
	g.n += int64(n)
	if g.n > g.lim.MaxDecompressed {
		return n, &UserError{Sentence: fmt.Sprintf("The report expands to more than %d MB; that is not a debug log.", g.lim.MaxDecompressed>>20)}
	}
	if g.compressed > 0 && g.n > g.lim.RatioFloor && g.n > g.lim.MaxRatio*g.compressed {
		return n, &UserError{Sentence: fmt.Sprintf("The report expands to more than %d× its size; that is not a debug log.", g.lim.MaxRatio)}
	}
	return n, err
}

type readCloser struct {
	io.Reader
	io.Closer
}

// finderArtefact is a member the Mac Finder adds when it zips a folder:
// the AppleDouble copies under __MACOSX/ ("._" prefixed, resource forks
// and metadata, binary). They belong to no export, and one is a small
// ".txt" that would otherwise compete with Feedback.txt for the message;
// the owner's real Android zip carries two.
func finderArtefact(name string) bool {
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == "__MACOSX" {
			return true
		}
	}
	return false
}

// driveLetter is "C:" or "C:\\…" at the start of a name.
func driveLetter(name string) bool {
	return len(name) >= 2 && name[1] == ':' && (name[0] >= 'A' && name[0] <= 'Z' || name[0] >= 'a' && name[0] <= 'z')
}

// unwrapNested reads the one zip a zip holds — the app's zip zipped again
// (task 11.7): the inner zip is copied beside the upload, under the same
// size guard, and read as the upload; the copy goes when the result is
// closed.
func unwrapNested(outer *zip.ReadCloser, m *zip.File, dir string, reg *parse.Registry, lim Limits) (*Result, error) {
	defer outer.Close()
	rc, err := m.Open()
	if err != nil {
		return nil, sentence(msgDamaged, err)
	}
	defer rc.Close()
	tmp, err := os.CreateTemp(dir, ".nested-*.zip")
	if err != nil {
		return nil, sentence(msgLogDisk, err)
	}
	name := tmp.Name()
	_, err = io.Copy(tmp, tagReads{&guard{r: rc, compressed: int64(m.CompressedSize64), lim: lim}})
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(name)
		return nil, copyError(err, msgDamaged, msgLogDisk)
	}
	st, err := os.Stat(name)
	if err != nil {
		os.Remove(name)
		return nil, err
	}
	res, err := extractZip(name, st.Size(), reg, lim, 1)
	if err != nil {
		os.Remove(name)
		return nil, err
	}
	inner := res.closer
	res.closer = onClose(func() error {
		var err error
		if inner != nil {
			err = inner.Close()
		}
		if rerr := os.Remove(name); err == nil && rerr != nil && !os.IsNotExist(rerr) {
			err = rerr
		}
		return err
	})
	return res, nil
}

// onClose is a function as an io.Closer.
type onClose func() error

func (f onClose) Close() error { return f() }
