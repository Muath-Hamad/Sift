package parse

import (
	"bufio"
	"bytes"
	"io"
	"strconv"
)

// MaxLine is the scanner's buffer for one line (§Working rules: 1 MB). A
// longer line is not an error (task 8.12, n36): its text is cut to
// LongLineText bytes followed by a marker, and its length and offset stay
// exact, so the sidecar still addresses the whole line in the raw file.
const (
	MaxLine      = 1 << 20
	LongLineText = 64 << 10
)

// LineScanner reads a log one physical line at a time for the splitters,
// tracking each line's byte length and how far it advanced the reader.
type LineScanner struct {
	sc *bufio.Scanner
	// Length is the last line's length in the file, without its newline
	// (a trailing \r counts); Advance adds the newline, if there was one.
	Length  int
	Advance int

	long    []byte // head of an over-long line being skipped
	longLen int    // bytes of it consumed so far
}

// NewLineScanner scans r.
func NewLineScanner(r io.Reader) *LineScanner {
	s := &LineScanner{sc: bufio.NewScanner(r)}
	s.sc.Buffer(make([]byte, 64<<10), MaxLine)
	s.sc.Split(s.split)
	return s
}

// Scan advances to the next line; Text is only valid until the next call.
func (s *LineScanner) Scan() bool { return s.sc.Scan() }

// Text is the current line without its newline.
func (s *LineScanner) Text() string { return s.sc.Text() }

// Err is the first read error.
func (s *LineScanner) Err() error { return s.sc.Err() }

func (s *LineScanner) split(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		if s.long != nil {
			return i + 1, s.endLong(i, 1), nil
		}
		s.Length, s.Advance = i, i+1
		return i + 1, data[:i], nil
	}
	if atEOF {
		if s.long != nil {
			return len(data), s.endLong(len(data), 0), nil
		}
		if len(data) == 0 {
			return 0, nil, nil
		}
		s.Length, s.Advance = len(data), len(data)
		return len(data), data, nil
	}
	if len(data) >= MaxLine {
		// the buffer is full and holds no newline: keep the head, skip the
		// rest of the line as it arrives
		if s.long == nil {
			s.long = append([]byte(nil), data[:LongLineText]...)
		}
		s.longLen += len(data)
		return len(data), nil, nil
	}
	return 0, nil, nil // need more data
}

// endLong finishes an over-long line whose last n bytes are in the buffer,
// followed by nl newline bytes, and returns its marked, truncated text.
func (s *LineScanner) endLong(n, nl int) []byte {
	total := s.longLen + n
	s.Length, s.Advance = total, total+nl
	tok := append(s.long, LongLineMarker(total)...)
	s.long, s.longLen = nil, 0
	return tok
}

// LongLineMarker is what follows the LongLineText-byte head of a line of
// total bytes wherever the line is shown cut: the parser writes it into
// the entry's text, and files.ReadLines writes the same when it serves
// the line from the raw file (task 9.8), so the viewer and the sidecar
// agree and no request carries a 20 MB line.
func LongLineMarker(total int) string {
	return " …[line truncated: " + strconv.Itoa(total) + " bytes]"
}
