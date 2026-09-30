package ingest

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// The Android export writes Feedback.txt beside DebugLogs.txt (task 2.12,
// docs/reference/signal-debuglog-anatomy.md §1): a FEEDBACK banner, the
// reason the user picked and the comment they typed, in any language.
// The message shown is "reason — comment"; anything else is the text.
func TestMessageTextReadsTheFeedbackFile(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"reason and comment", "======== FEEDBACK =========\nReason: Something's not working\nComment:\nMessages arrive late unless I open the app\n",
			"Something's not working — Messages arrive late unless I open the app"},
		{"reason only", "======== FEEDBACK =========\nReason: Something's not working\nComment:\n", "Something's not working"},
		{"comment only, several lines", "======== FEEDBACK =========\nReason:\nComment:\nfirst line\nsecond line\n", "first line\nsecond line"},
		{"comment on the label's line", "======== FEEDBACK =========\nReason: Other\nComment: it crashed twice\n", "Other — it crashed twice"},
		{"CRLF", "======== FEEDBACK =========\r\nReason: Other\r\nComment:\r\nslow\r\n", "Other — slow"},
		{"any language", "======== FEEDBACK =========\nReason: شيء لا يعمل\nComment:\nالرسائل تصل متأخرة\n", "شيء لا يعمل — الرسائل تصل متأخرة"},
		{"nothing filled in", "======== FEEDBACK =========\nReason:\nComment:\n", ""},
		{"a wider banner", "==================== FEEDBACK ====================\nReason: R\nComment:\nC\n", "R — C"},
		{"no banner: the text itself, trimmed", "  just notes \n\n", "just notes"},
		{"a banner-less Reason line is text", "Reason: R\nComment: C\n", "Reason: R\nComment: C"},
		{"empty", "", ""},
	}
	for _, c := range cases {
		if got, _ := messageText(c.in); got != c.want {
			t.Errorf("%s: messageText(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
	// the reason comes back on its own for the list's filter (task 10.2):
	// only from the feedback form, with or without a comment
	for in, want := range map[string]string{
		"======== FEEDBACK =========\nReason: Something's not working\nComment:\nslow\n": "Something's not working",
		"======== FEEDBACK =========\nReason: Other\nComment: it crashed twice\n":        "Other",
		"======== FEEDBACK =========\r\nReason:  Other \r\nComment:\r\n":                 "Other",
		"======== FEEDBACK =========\nReason:\nComment:\nfirst line\n":                   "",
		"Reason: R\nComment: C\n": "", // no banner: not the form
		"just notes":              "",
	} {
		if _, got := messageText(in); got != want {
			t.Errorf("messageText(%q) reason = %q, want %q", in, got, want)
		}
	}
}

// TestFinderArtefactsAreNotMembers: a zip made in the Mac Finder carries
// AppleDouble copies under __MACOSX/. They are neither logs nor the
// message, even when "._Feedback.txt" is the larger ".txt", and a zip
// holding nothing else has no log.
func TestFinderArtefactsAreNotMembers(t *testing.T) {
	for _, c := range []struct {
		name string
		want bool
	}{
		{"__MACOSX/x/._DebugLogs.txt", true}, {"__MACOSX/._x", true}, {"x/__MACOSX/y.txt", true}, {"__MACOSX", true},
		{"x/DebugLogs.txt", false}, {"MACOSX/x.txt", false}, {"x/__macosx/y", false}, {"", false},
	} {
		if got := finderArtefact(c.name); got != c.want {
			t.Errorf("finderArtefact(%q) = %v, want %v", c.name, got, c.want)
		}
	}

	appleDouble := func(n int) []byte {
		b := append([]byte{0x00, 0x05, 0x16, 0x07, 0x00, 0x02, 0x00, 0x00}, []byte("Mac OS X        ")...)
		for len(b) < n {
			b = append(b, 0)
		}
		return b
	}
	const folder = "Android_Something's Not Working_a7b99048-5409-4602-a4de-f0f361cc00fd_2026-06-24T12:44:20/"
	feedback := []byte("======== FEEDBACK =========\nReason: Something's not working\nComment:\nMessages arrive late unless I open the app\n")
	build := func(t *testing.T, members map[string][]byte, order []string) string {
		t.Helper()
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, name := range order {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			w.Write(members[name])
		}
		zw.Close()
		p := filepath.Join(t.TempDir(), "upload.zip")
		if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	p := build(t, map[string][]byte{
		folder + "DebugLogs.txt":                 mockBytes(t),
		"__MACOSX/" + folder + "._DebugLogs.txt": appleDouble(280),
		folder + "Feedback.txt":                  feedback,
		"__MACOSX/" + folder + "._Feedback.txt":  appleDouble(474),
	}, []string{folder + "DebugLogs.txt", "__MACOSX/" + folder + "._DebugLogs.txt", folder + "Feedback.txt", "__MACOSX/" + folder + "._Feedback.txt"})
	res, err := Extract(p, registry(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	if res.Platform != parse.Android || len(res.Members) != 1 || res.Members[0].Name != "DebugLogs.txt" {
		t.Errorf("platform %s, members %+v; want one Android log", res.Platform, res.Members)
	}
	if res.Message != "Something's not working — Messages arrive late unless I open the app" {
		t.Errorf("message = %q; the AppleDouble ._Feedback.txt must not shadow Feedback.txt", res.Message)
	}

	only := build(t, map[string][]byte{"__MACOSX/" + folder + "._DebugLogs.txt": mockBytes(t)}, []string{"__MACOSX/" + folder + "._DebugLogs.txt"})
	// the refusal says so and what to upload instead (11.7)
	if _, err := Extract(only, registry(t), DefaultLimits); !errors.Is(err, ErrNoLogInZip) || !strings.HasPrefix(err.Error(), "This zip holds no debug log. ") {
		t.Errorf("a zip of Finder artefacts only: err = %v, want %v", err, ErrNoLogInZip)
	}
}

// TestFeedbackFileIsNotALog: on its own, Feedback.txt is not a debug log —
// its banner is framed like a section but names no section the Android
// format defines — and inside the real export it is the message.
func TestFeedbackFileIsNotALog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "Feedback.txt")
	if err := os.WriteFile(p, []byte("======== FEEDBACK =========\nReason: Something's not working\nComment:\nlate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// named for what it is (11.7)
	if _, err := Extract(p, registry(t), DefaultLimits); !errors.Is(err, ErrNotLog) || !strings.Contains(err.Error(), "the message the app writes beside the log (Feedback.txt), without the log") {
		t.Errorf("Feedback.txt alone: err = %v, want %v", err, ErrNotLog)
	}
}
