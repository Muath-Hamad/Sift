package ios

import (
	"bytes"
	"regexp"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Options configures the iOS parser.
type Options struct {
	// AppPrefix identifies the app's own frames in a logged call stack; the
	// first frame under it becomes an entry's TopAppFrame. It comes from
	// SIFT_IOS_APP_PREFIX and has no default yet (anatomy §11).
	AppPrefix string
}

// lineStart is the head of every entry line (anatomy §3): the 23-character
// UTC timestamp, two spaces, one level emoji, one space. It is the prefix
// of entryRe in lines.go, kept separate so Sniff never pays for the rest.
var lineStart = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d:\d{3}  (?:💛|🧡|❤️|💚|💙) `)

// Sniff reports whether head is the start of an Signal iOS log: one of
// the first few non-empty lines is an entry line. An Android log never is —
// its lines open with a banner or "[version] [thread]" — so the two sniffs
// cannot claim each other's files.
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
		if lineStart.Match(line) {
			return true
		}
	}
	return false
}

// Parser implements parse.Parser for the owner's build of Signal iOS; see
// parser.go.
type Parser struct {
	opts Options
}

// NewParser returns a parser with opts.
func NewParser(opts Options) *Parser { return &Parser{opts: opts} }

// Register adds the iOS platform to a registry. main wires it in with task
// 2i.6, once the end-to-end path is verified.
func Register(r *parse.Registry, opts Options) error {
	return r.Register(parse.Registration{
		Platform: parse.IOS,
		Sniff:    Sniff,
		New:      func() parse.Parser { return NewParser(opts) },
		Split:    Split,
		MultiLog: true, // an iOS report zips up to five logs (anatomy §1)
		Device:   Device,
	})
}
