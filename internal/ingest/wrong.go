package ingest

import (
	"archive/zip"
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// What a wrong upload was, and how to upload it right (task 11.7). Every
// refusal names the mistake — a screenshot, another kind of archive, a
// zip of several reports — and ends with what to upload instead. The
// sentences wrap the sentinel errors, so errors.Is still tells them apart.

// howToUpload ends every refusal: what the app makes and what to do with it.
const howToUpload = "In the app, send the debug log (Submit debug log on Android, Share debug log on iOS) and upload the zip it makes, as it is."

// wrong is a refusal: a sentence for the admin over the sentinel it is.
func wrong(sentinel error, format string, a ...any) error {
	return &UserError{Sentence: fmt.Sprintf(format, a...), Err: sentinel}
}

// kindOf names what a file is from its first bytes, when it is one of the
// things a person uploads by mistake: a picture, a video, a document,
// another kind of archive. "" when it is none of them.
func kindOf(head []byte) string {
	has := func(off int, sig string) bool {
		return len(head) >= off+len(sig) && string(head[off:off+len(sig)]) == sig
	}
	switch {
	case has(0, "\x89PNG\r\n\x1a\n"):
		return "a PNG image"
	case has(0, "\xff\xd8\xff"):
		return "a JPEG photo"
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return "a GIF image"
	case has(0, "RIFF") && has(8, "WEBP"):
		return "a WebP image"
	case has(4, "ftyp"):
		switch string(head[8:min(12, len(head))]) {
		case "heic", "heix", "hevc", "heim", "heis", "mif1", "msf1", "avif":
			return "a HEIC photo"
		}
		return "a video"
	case has(0, "%PDF-"):
		return "a PDF document"
	case has(0, "Rar!\x1a\x07"):
		return "a RAR archive"
	case has(0, "7z\xbc\xaf\x27\x1c"):
		return "a 7z archive"
	case has(0, "\xfd7zXZ\x00"):
		return "an xz archive"
	case has(0, "BZh"):
		return "a bzip2 archive"
	case has(0, "\x28\xb5\x2f\xfd"):
		return "a Zstandard archive"
	case has(257, "ustar"):
		return "a tar archive"
	}
	return ""
}

// logcatLine is a line of Android's own system log as `adb logcat` prints
// it — date, time, pid, tid, level, tag — which the app's debug log only
// ever holds inside its LOGCAT section.
var logcatLine = regexp.MustCompile(`(?m)^(\d\d-\d\d \d\d:\d\d:\d\d\.\d{3}\s+\d+\s+\d+ [VDIWEFA] |--------- beginning of )`)

// notLog explains a file no platform claims, from its first bytes.
func notLog(head []byte) error {
	if what := kindOf(head); what != "" {
		return wrong(ErrNotLog, "This file is %s, not a debug log. %s", what, howToUpload)
	}
	text := textish(head)
	switch {
	case text && feedbackOnly(head):
		return wrong(ErrNotLog, "This is the message the app writes beside the log (Feedback.txt), without the log. Upload the whole zip the app makes, as it is.")
	case text && logcatLine.Match(head):
		return wrong(ErrNotLog, "This is Android's system log (logcat), not the app's debug log. %s", howToUpload)
	case text:
		return wrong(ErrNotLog, "This text file is not an Android or iOS debug log. %s", howToUpload)
	}
	return wrong(ErrNotLog, "This file does not look like an Android or iOS debug log. %s", howToUpload)
}

// textish: no NUL byte, and valid UTF-8 once a character the prefix cut
// in two is dropped from its end.
func textish(head []byte) bool {
	if bytes.IndexByte(head, 0) >= 0 {
		return false
	}
	for i := 0; i < 3 && len(head) > 0 && !utf8.Valid(head); i++ {
		head = head[:len(head)-1]
	}
	return utf8.Valid(head)
}

// feedbackOnly is the Feedback.txt the Android export writes beside the
// log, uploaded on its own.
func feedbackOnly(head []byte) bool {
	first, _, _ := bytes.Cut(bytes.TrimSpace(head), []byte("\n"))
	return feedbackBanner.Match(bytes.TrimSpace(first))
}

// emptyFile is an upload with no bytes at all.
func emptyFile() error {
	return wrong(ErrNotLog, "The file is empty. %s", howToUpload)
}

// encryptedZip is a zip whose members need a password.
func encryptedZip() error {
	return wrong(ErrNoLogInZip, "This zip is password-protected, so Sift cannot read it. %s", howToUpload)
}

// packageKind names a zip that is really an office document or an app.
func packageKind(names []string) string {
	has := func(prefix string) bool {
		for _, n := range names {
			if strings.HasPrefix(n, prefix) {
				return true
			}
		}
		return false
	}
	switch {
	case has("word/"):
		return "a Word document"
	case has("xl/"):
		return "an Excel workbook"
	case has("ppt/"):
		return "a PowerPoint presentation"
	case has("AndroidManifest.xml") && has("classes"):
		return "an Android app (APK)"
	case has("Payload/"):
		return "an iOS app (IPA)"
	}
	return ""
}

// noLogIn explains a zip with no log in it: several reports' zips packed
// together, a document, the message without its log, or other files.
// others names every member that is neither a log nor a zip, the message
// among them.
func noLogIn(names []string, nested []*zip.File, msg *zip.File, others []string) error {
	switch {
	case len(nested) > 1:
		return wrong(ErrNoLogInZip, "This zip holds %d zips — several reports packed together. Upload each report's zip on its own; you can select them all at once.", len(nested))
	case len(nested) == 1:
		return wrong(ErrNoLogInZip, "This zip holds another zip with no log inside. %s", howToUpload)
	}
	if what := packageKind(names); what != "" {
		return wrong(ErrNotLog, "This file is %s, not a debug log. %s", what, howToUpload)
	}
	switch {
	case msg != nil && len(others) == 1:
		return wrong(ErrNoLogInZip, "This zip holds the tester's message (%s) but no log. %s", path.Base(msg.Name), howToUpload)
	case len(others) > 0:
		return wrong(ErrNoLogInZip, "This zip holds no debug log, only %s. %s", listNames(others), howToUpload)
	}
	return wrong(ErrNoLogInZip, "This zip holds no debug log. %s", howToUpload)
}

// listNames is "a.png", "a.png and b.pdf", "a.png, b.pdf and 3 more files".
func listNames(names []string) string {
	base := make([]string, len(names))
	for i, n := range names {
		base[i] = path.Base(n)
	}
	switch {
	case len(base) == 1:
		return base[0]
	case len(base) == 2:
		return base[0] + " and " + base[1]
	case len(base) == 3:
		return base[0] + ", " + base[1] + " and " + base[2]
	}
	return fmt.Sprintf("%s, %s and %d more files", base[0], base[1], len(base)-2)
}

// severalReports explains a zip holding logs from more than one report:
// several Android logs, or Android and iOS together.
func severalReports(plats []parse.Platform) error {
	count := map[parse.Platform]int{}
	for _, p := range plats {
		count[p]++
	}
	var parts []string
	for _, p := range []parse.Platform{parse.Android, parse.IOS} {
		if n := count[p]; n > 0 {
			name := "Android"
			if p == parse.IOS {
				name = "iOS"
			}
			parts = append(parts, fmt.Sprintf("%d %s", n, name))
		}
	}
	what := strings.Join(parts, " and ")
	logs := "logs"
	if len(plats) == 1 {
		logs = "log"
	}
	return wrong(ErrMultipleLogs, "This zip holds %s debug %s — several reports packed together. Upload each report's zip on its own; you can select them all at once.", what, logs)
}
