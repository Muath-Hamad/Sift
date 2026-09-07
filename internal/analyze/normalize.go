package analyze

import (
	"crypto/sha1"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// The §8.1 steps, in order. Within step 1 the domain shape runs before the
// generic scrub, which would otherwise swallow "***.com" whole; the
// integer step runs before the hex step so a 13-digit epoch is <n>, not
// <hex>. The iOS scrubber's shapes (docs/reference/ios-debuglog-anatomy.md
// §8, task 5.2i) sit in step 1 too: they are literal strings no Android
// line carries by accident, and left alone they made a signature per
// scrubbed id. The base64 shape runs before the hex one because "…abc="
// would otherwise lose its "=" to <hex>.
var normSteps = []struct {
	re  *regexp.Regexp
	tok string
}{
	{regexp.MustCompile(`\S+\.\.\.@\.\.\.`), "<email>"},
	{regexp.MustCompile(`\*\*\*\.[a-z]+`), "<domain>"},
	{regexp.MustCompile(`\*{3,}[^\s]*`), "<scrub>"},
	{regexp.MustCompile(`xxxx-xx-xx-xxx[0-9A-Fa-f]{3}`), "<uuid>"},  // iOS: UUID, ACI, recipient id, container path component
	{regexp.MustCompile(`…[A-Za-z0-9+/]{2,6}=+`), "<key>"},          // iOS: base64 key or group id ("g…8Lc=")
	{regexp.MustCompile(`…[0-9A-Fa-f]{3}`), "<hex>"},                // iOS: hex digest, key, profile key
	{regexp.MustCompile(`<[0-9A-Fa-f]{2}…>`), "<data>"},             // iOS: binary data
	{regexp.MustCompile(`\bx\.x\.x\.\d+\b`), "<dotted>"},            // iOS: IPv4 — and any dotted number, app versions included
	{regexp.MustCompile(`\[ READACTED \d+\.\.\.\d+ \]`), "<token>"}, // iOS: push token (sic)
	{regexp.MustCompile(`JOB::[0-9a-f-]+`), "<job>"},
	{regexp.MustCompile(`RecipientId::\d+`), "<recipient>"},
	{regexp.MustCompile(`\[[0-9a-f-]{36}\]`), "<uuid>"},
	{regexp.MustCompile(`\b\d+ ?(ms|s|sec|m|min|h)\b`), "<dur>"},
	{regexp.MustCompile(`\b\d+(\.\d+)?\b`), "<n>"},
	{regexp.MustCompile(`\b[0-9a-f]{6,}\b`), "<hex>"},
}

var wsRe = regexp.MustCompile(`\s+`)

// maxNormalized caps a signature's text (§8.1 step 6).
const maxNormalized = 512

// Normalize collapses one message to its shape (§8.1): scrubbed values,
// ids, durations, numbers and hex blobs become tokens; whitespace folds;
// the result is capped at 512 bytes on a rune boundary.
func Normalize(msg string) string {
	s := msg
	for _, st := range normSteps {
		s = st.re.ReplaceAllString(s, st.tok)
	}
	s = strings.TrimSpace(wsRe.ReplaceAllString(s, " "))
	if len(s) > maxNormalized {
		cut := maxNormalized
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	return s
}

// frameRe finds an "at X(" frame in a continuation line, whatever prefix
// the platform puts in front of it.
var frameRe = regexp.MustCompile(`(?:^|\s)at ([\w.$<>]+)\(`)

// ExceptionSignature is the §8.1 form for an entry with an exception
// chain: "exc: A <- B @ frame".
func ExceptionSignature(chain []string, frame string) string {
	s := "exc: " + strings.Join(chain, " <- ")
	if frame != "" {
		s += " @ " + frame
	}
	return s
}

// Signature returns an entry's normalized text and whether it took the
// exception form. The exception form locates the chain at the top app
// frame, or the first frame when no app frame was seen.
func Signature(e *parse.Entry) (normalized string, isException bool) {
	if len(e.ExceptionChain) > 0 {
		frame := e.TopAppFrame
		if frame == "" {
			frame = firstFrame(e)
		}
		return ExceptionSignature(e.ExceptionChain, frame), true
	}
	return Normalize(e.Msg), false
}

func firstFrame(e *parse.Entry) string {
	for i := 1; i < len(e.Lines); i++ {
		if m := frameRe.FindStringSubmatch(e.Lines[i].Text); m != nil {
			return m[1]
		}
	}
	return ""
}

// Hash is signatures.hash: SHA-1 of level|tag|normalized, so an I and a W
// with the same text are different signatures (§8.1).
func Hash(level, tag, normalized string) string {
	sum := sha1.Sum([]byte(level + "|" + tag + "|" + normalized))
	return hex.EncodeToString(sum[:])
}
