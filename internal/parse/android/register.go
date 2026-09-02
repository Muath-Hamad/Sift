package android

import (
	"bytes"
	"errors"
	"io"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Register adds the Android platform to a registry.
func Register(r *parse.Registry) error {
	return r.Register(parse.Registration{
		Platform: parse.Android,
		Sniff:    Sniff,
		New:      func() parse.Parser { return &Parser{} },
	})
}

// Sniff reports whether head is the start of an Android debug log: one of
// the first few non-empty lines is a section banner (§6.2, bannerRe in
// sections.go) or a LOGGER line (§6.4, loggerRe in lines.go).
func Sniff(head []byte) bool {
	const maxLines = 20
	seen := 0
	for len(head) > 0 && seen < maxLines {
		var line []byte
		if i := bytes.IndexByte(head, '\n'); i >= 0 {
			line, head = head[:i], head[i+1:]
		} else {
			line, head = head, nil
		}
		line = bytes.TrimRight(line, "\r")
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		seen++
		if _, ok := bannerTitle(string(line)); ok || loggerRe.Match(line) {
			return true
		}
	}
	return false
}

// Parser implements parse.Parser for Android. The grammar lands in tasks
// 2.3–2.7; until then Parse says so rather than pretending.
type Parser struct{}

var errNotYet = errors.New("the Android parser is not implemented yet (tasks 2.3–2.7)")

// Parse is filled in by task 2.3 onward.
func (p *Parser) Parse(r io.Reader, sink parse.EntrySink) (*parse.Report, error) {
	return nil, errNotYet
}
