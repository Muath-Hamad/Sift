package android

import (
	"bufio"
	"bytes"
	"io"
	"regexp"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// The banner splitter from docs/03-system-architecture.md §6.2.
//
// A banner is "===== TITLE =====" on a line of its own, preceded by three
// blank lines (or only blank lines since the file start). Its width is
// version-dependent and never assumed. Prefix sections are delivered whole;
// the LOGCAT and LOGGER bodies are delivered line by line with byte
// offsets so the sidecar can address them later. Once LOGGER is seen,
// banner matching stops and everything to EOF is its body.

// maxLine is the scanner's per-line buffer (§Working rules: 1 MB).
const maxLine = 1 << 20

// bannerRe is the §6.2 banner; shared with Sniff.
var bannerRe = regexp.MustCompile(`^={5,} (.+?) ={5,}$`)

// knownSections is every banner title the 5.24.7 export writes, the two
// streams included (docs/reference/signal-debuglog-anatomy.md §3). The
// splitter accepts any banner, so a fork's new section still lands in
// Report.Sections; Sniff accepts only these, because the export's
// Feedback.txt opens with a "======== FEEDBACK =========" banner of the
// same shape and is the user's message, not a log.
var knownSections = map[string]bool{
	"SYSINFO": true, "JOBS": true, "CONSTRAINTS": true, "CAPABILITIES": true, "LOCAL METRICS": true,
	"FEATURE FLAGS": true, "PIN STATE": true, "POWER": true, "NOTIFICATIONS": true, "KEY PREFERENCES": true,
	"PERMISSIONS": true, "TRACE": true, "THREADS": true, "BLOCKED THREADS": true, "LOGCAT": true, "LOGGER": true,
}

// bannerTitle reports whether s is a banner line and returns its title.
// A whitespace-only title ("=====  =====") matches the regex but names
// no section, so it is not a banner; the fuzzer found that one.
func bannerTitle(s string) (string, bool) {
	m := bannerRe.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	title := strings.TrimSpace(m[1])
	return title, title != ""
}

// splitEvents receives what the splitter finds.
type splitEvents struct {
	// Section is called once per prefix section with its raw body, trailing
	// blank lines trimmed. startLine is the file line of the body's first
	// line, so warnings can cite file lines.
	Section func(title string, startLine int, body string) error
	// Body is called for every physical line of the LOGCAT and LOGGER
	// bodies, in order, with the line's position in the file.
	Body func(section parse.Section, line parse.Line) error
}

// split reads r once and drives ev. It returns the number of physical
// lines in the file.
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
		title      string // current prefix section title; "" before the first banner
		titleLine  int    // file line of the current section's banner
		body       []string
		inBody     parse.Section
		bodyMode   bool
		loggerSeen bool
		blankRun   int // blank lines immediately before this one
		allBlank   = true
		pending    []parse.Line // blank lines held back in body mode
	)

	flushSection := func() error {
		if title == "" || ev.Section == nil {
			return nil
		}
		// trailing blank lines are the separator before the next banner
		for len(body) > 0 && strings.TrimSpace(body[len(body)-1]) == "" {
			body = body[:len(body)-1]
		}
		err := ev.Section(title, titleLine+1, strings.Join(body, "\n"))
		body = body[:0]
		return err
	}
	emitPending := func() error {
		for _, l := range pending {
			if err := ev.Body(inBody, l); err != nil {
				return err
			}
		}
		pending = pending[:0]
		return nil
	}

	for sc.Scan() {
		lineNo++
		text := sc.Text()
		ln := parse.Line{Number: lineNo, Offset: offset, Length: len(text), Text: strings.TrimSuffix(text, "\r")}
		offset += int64(advance)
		isBlank := strings.TrimSpace(ln.Text) == ""

		if !loggerSeen {
			if newTitle, ok := bannerTitle(ln.Text); ok && (blankRun >= 3 || allBlank) {
				if bodyMode {
					pending = pending[:0] // the separator blanks are not body lines
				} else if err := flushSection(); err != nil {
					return lineNo, err
				}
				bodyMode = false
				switch newTitle {
				case "LOGCAT":
					bodyMode, inBody, title = true, parse.SectionLogcat, ""
				case "LOGGER":
					bodyMode, inBody, title, loggerSeen = true, parse.SectionLogger, "", true
				default:
					title, titleLine = newTitle, lineNo
				}
				blankRun = 0
				allBlank = false
				continue
			}
		}

		if isBlank {
			blankRun++
		} else {
			blankRun = 0
			allBlank = false
		}

		switch {
		case bodyMode && ev.Body != nil:
			if isBlank && !loggerSeen {
				pending = append(pending, ln)
				continue
			}
			if err := emitPending(); err != nil {
				return lineNo, err
			}
			if err := ev.Body(inBody, ln); err != nil {
				return lineNo, err
			}
		case bodyMode:
			// no body consumer; nothing to do
		case title != "":
			body = append(body, ln.Text)
		default:
			// text before the first banner: not part of any section
		}
	}
	if err := sc.Err(); err != nil {
		return lineNo, err
	}
	if !bodyMode {
		if err := flushSection(); err != nil {
			return lineNo, err
		}
	}
	// blank lines at the very end of a LOGCAT body are dropped, like the
	// separator they would have been
	return lineNo, nil
}
