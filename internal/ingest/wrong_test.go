package ingest

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// zipOf builds a zip from name→content pairs, in order; a name ending in
// "!" is written with the encrypted flag set, as a password-protected zip
// marks its members.
func zipOf(t *testing.T, members ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, m := range members {
		h := &zip.FileHeader{Name: strings.TrimSuffix(m[0], "!"), Method: zip.Deflate}
		if strings.HasSuffix(m[0], "!") {
			h.Flags |= 0x1
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(m[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestWrongUploadsSayWhatTheyAreAndWhatToDo is task 11.7: each common
// mistake is refused with a sentence naming it and the fix, over the
// sentinel it always was.
func TestWrongUploadsSayWhatTheyAreAndWhatToDo(t *testing.T) {
	mock := string(mockBytes(t))
	iosLog, err := os.ReadFile(iosMockTxt)
	if err != nil {
		t.Fatal(err)
	}
	appZip, err := os.ReadFile(mockZip)
	if err != nil {
		t.Fatal(err)
	}
	var tgz bytes.Buffer
	gw := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gw)
	_ = tw.WriteHeader(&tar.Header{Name: "DebugLogs.txt", Mode: 0o600, Size: int64(len(mock))})
	_, _ = tw.Write([]byte(mock))
	tw.Close()
	gw.Close()
	var tarOnly bytes.Buffer
	tw = tar.NewWriter(&tarOnly)
	_ = tw.WriteHeader(&tar.Header{Name: "DebugLogs.txt", Mode: 0o600, Size: 5})
	_, _ = tw.Write([]byte("hello"))
	tw.Close()
	var gzText bytes.Buffer
	gw = gzip.NewWriter(&gzText)
	_, _ = gw.Write([]byte("just notes\n"))
	gw.Close()

	for _, c := range []struct {
		name     string
		body     []byte
		sentinel error
		want     string
	}{
		{"empty.zip", nil, ErrNotLog, "The file is empty. "},
		{"screenshot.png", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"), ErrNotLog, "This file is a PNG image, not a debug log. "},
		{"photo.jpg", []byte("\xff\xd8\xff\xe0\x00\x10JFIF"), ErrNotLog, "This file is a JPEG photo, not a debug log. "},
		{"IMG_1234.HEIC", []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00"), ErrNotLog, "This file is a HEIC photo, not a debug log. "},
		{"recording.mov", []byte("\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00"), ErrNotLog, "This file is a video, not a debug log. "},
		{"report.pdf", []byte("%PDF-1.7\n%âãÏÓ\n"), ErrNotLog, "This file is a PDF document, not a debug log. "},
		{"logs.rar", []byte("Rar!\x1a\x07\x01\x00"), ErrNotLog, "This file is a RAR archive, not a debug log. "},
		{"logs.7z", []byte("7z\xbc\xaf\x27\x1c\x00\x04"), ErrNotLog, "This file is a 7z archive, not a debug log. "},
		{"logs.tar", tarOnly.Bytes(), ErrNotLog, "This file is a tar archive, not a debug log. "},
		{"logs.tar.gz", tgz.Bytes(), ErrNotLog, "This file is a tar.gz archive, not a debug log. "},
		{"notes.txt.gz", gzText.Bytes(), ErrNotLog, "This text file is not an Android or iOS debug log. "},
		{"broken.gz", []byte("\x1f\x8b\x08\x00garbage"), ErrNotLog, "This .gz file is damaged or cut short."},
		{"logcat.txt", []byte("--------- beginning of main\n10-23 13:02:28.499  6572  6572 I com.example.app: start\n"), ErrNotLog, "This is Android's system log (logcat), not the app's debug log. "},
		{"notes.txt", []byte("just notes\nwith two lines\n"), ErrNotLog, "This text file is not an Android or iOS debug log. "},
		{"blob.bin", []byte{0x00, 0x01, 0x02, 0xfe, 0xff}, ErrNotLog, "This file does not look like an Android or iOS debug log. "},
		{"locked.zip", zipOf(t, [2]string{"DebugLogs.txt!", mock}), ErrNoLogInZip, "This zip is password-protected, so Sift cannot read it. "},
		{"two-reports.zip", zipOf(t, [2]string{"a.zip", "PK\x03\x04x"}, [2]string{"b.zip", "PK\x03\x04y"}), ErrNoLogInZip, "This zip holds 2 zips — several reports packed together. Upload each report's zip on its own; you can select them all at once."},
		{"android-twice.zip", zipOf(t, [2]string{"one/DebugLogs.txt", mock}, [2]string{"two/DebugLogs.txt", mock}), ErrMultipleLogs, "This zip holds 2 Android debug logs — several reports packed together."},
		{"mixed.zip", zipOf(t, [2]string{"DebugLogs.txt", mock}, [2]string{"app.log", string(iosLog)}), ErrMultipleLogs, "This zip holds 1 Android and 1 iOS debug logs — several reports packed together."},
		{"notes.docx", zipOf(t, [2]string{"[Content_Types].xml", "<x/>"}, [2]string{"word/document.xml", "<w/>"}), ErrNotLog, "This file is a Word document, not a debug log. "},
		{"message-only.zip", zipOf(t, [2]string{"Feedback.txt", "======== FEEDBACK =========\nReason: Other\n"}), ErrNoLogInZip, "This zip holds the tester's message (Feedback.txt) but no log. "},
		{"pictures.zip", zipOf(t, [2]string{"one.png", "\x89PNG"}, [2]string{"two.pdf", "%PDF"}, [2]string{"notes.txt", "hi"}), ErrNoLogInZip, "This zip holds no debug log, only one.png, two.pdf and notes.txt. "},
		{"zip-in-zip-empty.zip", zipOf(t, [2]string{"inner.zip", string(zipOf(t, [2]string{"a.png", "\x89PNG"}))}), ErrNoLogInZip, "This zip holds no debug log, only a.png. "},
	} {
		p := writeFile(t, c.name, c.body)
		_, err := Extract(p, bothPlatforms(t), DefaultLimits)
		if !errors.Is(err, c.sentinel) || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%s: %v\n want %q… over %v", c.name, err, c.want, c.sentinel)
			continue
		}
		// every refusal of the file itself ends with what to do instead
		if s := err.Error(); !strings.Contains(s, "Upload") && !strings.Contains(s, "upload") {
			t.Errorf("%s says what is wrong but not what to do: %s", c.name, s)
		}
	}

	// the app's zip zipped again is read as the app's zip, and the copy
	// it was read from goes when the result is closed
	dir := t.TempDir()
	p := filepath.Join(dir, "zipped-again.zip")
	if err := os.WriteFile(p, zipOf(t, [2]string{"Android_report.zip", string(appZip)}), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Extract(p, bothPlatforms(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if res.Platform != "android" || len(res.Members) != 1 || res.Message == "" {
		t.Errorf("zipped again: platform %s, %d members, message %q", res.Platform, len(res.Members), res.Message)
	}
	rc, err := res.Members[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	_, _ = got.ReadFrom(rc)
	rc.Close()
	if got.String() != mock {
		t.Errorf("the inner log reads %d bytes, the mock is %d", got.Len(), len(mock))
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("while open: %d files beside the upload, want the upload and the copy", len(entries))
	}
	if err := res.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("after Close: %d files beside the upload, want only the upload", len(entries))
	}
}

func TestListNames(t *testing.T) {
	for n, want := range map[int]string{1: "a.png", 2: "a.png and b.png", 3: "a.png, b.png and c.png", 5: "a.png, b.png and 3 more files"} {
		names := []string{"x/a.png", "b.png", "c.png", "d.png", "e.png"}[:n]
		if got := listNames(names); got != want {
			t.Errorf("listNames(%d) = %q, want %q", n, got, want)
		}
	}
}
