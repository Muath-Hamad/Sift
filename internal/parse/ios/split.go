package ios

import (
	"bufio"
	"bytes"
	"io"
	"regexp"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// The structure splitter (task 2i.1). An iOS log has no banner-delimited
// prefix (docs/reference/ios-debuglog-anatomy.md §2): it is one stream of
// entries, and the only structured metadata is the launch block — the run
// of "AppVersion startupLogging" lines every process launch writes (§7).
// The splitter streams the file once, hands every physical line with its
// byte position to Body, and hands each launch block to Section as a
// generic (title, body) the way the Android splitter hands over its
// prefix sections. The first block is "LAUNCH", the next "LAUNCH 2", and
// so on, so a file with several launches keeps them all. When ingest
// joined several members into the file (a zip with the app's five logs,
// task 2i.7), each member sits behind a parse.FileBanner line; the
// splitter reports those to File and keeps them out of the body.

// maxLine is the scanner's per-line buffer (§Working rules: 1 MB).
const maxLine = 1 << 20

// launchTitle is the section title of the first launch block; later ones
// carry a number.
const launchTitle = "LAUNCH"

// startupRe matches one line of a launch block: an entry line whose
// location is AppVersion.m's startupLogging method (§7). The line number
// is not fixed — it moves with the build — so only the file and method
// are keyed on. The message is "Key: value".
var startupRe = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d:\d{3}  \S+ \[AppVersion\.m:\d+ -\[AppVersion startupLogging\]\]: (.*)$`)

// splitEvents receives what the splitter finds.
type splitEvents struct {
	// File is called for each parse.FileBanner line — the marker ingest
	// writes before every member of a zip that carried several logs
	// (task 2i.7) — with the member's name and the banner's file line.
	// The banner is not a log line: Body does not see it.
	File func(name string, line int) error
	// Section is called once per launch block with its title, the file
	// line of its first line, and its body: the block's "Key: value"
	// messages, one per line, in file order.
	Section func(title string, startLine int, body string) error
	// Body is called for every physical line, in order, with the line's
	// position in the file; launch-block lines included, since they are
	// log lines too.
	Body func(line parse.Line) error
}

// split reads r once and drives ev. It returns the number of physical
// lines in the file. It holds one line and one launch block at a time.
func split(r io.Reader, ev splitEvents) (lines int, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	var advance int
	sc.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if atEOF && len(data) == 0 {
			return 0, nil, nil
		}
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			advance = i + 1
			return i + 1, data[:i], nil
		}
		if atEOF {
			advance = len(data)
			return len(data), data, nil
		}
		return 0, nil, nil // need more data
	})

	var (
		offset     int64
		lineNo     int
		block      []string // messages of the open launch block
		blockStart int
		blocks     int
	)
	flush := func() error {
		if block == nil {
			return nil
		}
		blocks++
		title := launchTitle
		if blocks > 1 {
			title += " " + itoa(blocks)
		}
		body := strings.Join(block, "\n")
		block = nil
		if ev.Section == nil {
			return nil
		}
		return ev.Section(title, blockStart, body)
	}

	for sc.Scan() {
		lineNo++
		text := sc.Text()
		ln := parse.Line{Number: lineNo, Offset: offset, Length: len(text), Text: strings.TrimSuffix(text, "\r")}
		offset += int64(advance)

		if name, ok := parse.FileBannerName(ln.Text); ok {
			if err := flush(); err != nil {
				return lineNo, err
			}
			if ev.File != nil {
				if err := ev.File(name, lineNo); err != nil {
					return lineNo, err
				}
			}
			continue
		}
		if ev.Body != nil {
			if err := ev.Body(ln); err != nil {
				return lineNo, err
			}
		}
		if m := startupRe.FindStringSubmatch(ln.Text); m != nil {
			if block == nil {
				blockStart = lineNo
			}
			block = append(block, m[1])
			continue
		}
		if err := flush(); err != nil {
			return lineNo, err
		}
	}
	if err := sc.Err(); err != nil {
		return lineNo, err
	}
	if err := flush(); err != nil {
		return lineNo, err
	}
	return lineNo, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
