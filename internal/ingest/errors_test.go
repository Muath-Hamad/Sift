package ingest

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// logBuffer collects the server log while a test runs; workers write to it
// concurrently.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// captureLog points slog at a buffer for the rest of the test.
func captureLog(t *testing.T) *logBuffer {
	t.Helper()
	buf := &logBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// corruptZip builds a one-member deflated zip of text and damages its
// compressed bytes near the end, past what content sniffing reads, so the
// upload is recognised as a log and fails only when it is extracted.
func corruptZip(t *testing.T, members ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, m := range members {
		w, err := zw.Create(m[0])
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
	raw := b.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	// damage the largest member
	var big *zip.File
	for _, f := range zr.File {
		if big == nil || f.CompressedSize64 > big.CompressedSize64 {
			big = f
		}
	}
	off, err := big.DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	at := off + int64(big.CompressedSize64)*19/20
	for i := at; i < at+64 && i < off+int64(big.CompressedSize64); i++ {
		raw[i] ^= 0x5A
	}
	return raw
}

// assertSentence is the copy rule for what ingest hands the admin: one
// sentence, no server path, no Go error text.
func assertSentence(t *testing.T, h *harness, got string) {
	t.Helper()
	if !strings.HasSuffix(got, ".") || strings.Contains(got, "\n") {
		t.Errorf("%q is not one sentence", got)
	}
	for _, leak := range []string{h.dir.Root, filepath.ToSlash(h.dir.Root), "tmp", ".txt:", "EOF", "zip:", "flate", "gzip:", "%!", "%v", "rename into", "no such file", "cannot find", "\\", "/"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaks %q to the admin", got, leak)
		}
	}
}

// TestIngestFailuresAreSentences is task 8.10's acceptance: a corrupt member,
// a truncated gzip, a zip bomb, a gzip bomb and an unwritable staging
// directory each give the admin a sentence without a path, and the server
// log keeps the raw error.
func TestIngestFailuresAreSentences(t *testing.T) {
	mock := mockBytes(t)
	gz, err := os.ReadFile(mockGz)
	if err != nil {
		t.Fatal(err)
	}
	zipped, err := os.ReadFile(mockZip)
	if err != nil {
		t.Fatal(err)
	}
	iosMain, _, _ := iosParts(t)
	iosFull, err := os.ReadFile(iosMockTxt)
	if err != nil {
		t.Fatal(err)
	}
	// the decompression guards, tightened so the mock trips them only
	// after sniffing has recognised it: 2× its size, past 70 KB
	bomb := Limits{MaxDecompressed: 256 << 20, MaxRatio: 2, RatioFloor: 70 << 10, MaxMessage: 64 << 10}

	cases := []struct {
		name  string
		file  string
		body  []byte
		lim   *Limits
		setup func(t *testing.T, h *harness)
		want  string
	}{
		{name: "corrupt member", file: "damaged.zip", body: corruptZip(t, [2]string{"debug/DebugLogs.txt", string(mock)}), want: msgDamaged},
		{name: "corrupt member of several", file: "ios.zip", body: corruptZip(t,
			[2]string{"r/" + iosMainName, string(iosFull)},
			[2]string{"r/" + iosSAEName, string(iosMain)}),
			want: "Could not read " + iosMainName + " inside the zip; it is damaged or incomplete. Export the report again and upload it."},
		{name: "truncated gzip", file: "cut.gz", body: gz[:len(gz)-256], want: msgDamaged},
		// a zip cut short has no central directory: still a zip, not
		// "not a log" (task 9.10, N17)
		{name: "truncated zip", file: "cut.zip", body: zipped[:len(zipped)-512], want: msgDamaged},
		{name: "zip bomb", file: "bomb.zip", body: zipped, lim: &bomb, want: "The report expands to more than 2× its size; that is not a debug log."},
		{name: "gzip bomb", file: "bomb.gz", body: gz, lim: &bomb, want: "The report expands to more than 2× its size; that is not a debug log."},
		{name: "unwritable tmp", file: "report.txt", body: mock, setup: func(t *testing.T, h *harness) {
			// staging replaced by a file: nothing can be created in it
			if err := os.RemoveAll(h.dir.TmpDir()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(h.dir.TmpDir(), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: msgUploadDisk},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logs := captureLog(t)
			h := newHarness(t, 1)
			if c.lim != nil {
				h.p.Limits = *c.lim
			}
			if c.setup != nil {
				c.setup(t, h)
			}
			rc := h.p.Receive(context.Background(), c.file, bytes.NewReader(c.body))
			if rc.Err == nil || rc.ID != "" {
				t.Fatalf("receipt = %+v", rc)
			}
			got := rc.Err.Error()
			if got != c.want {
				t.Errorf("the admin is told %q, want %q", got, c.want)
			}
			assertSentence(t, h, got)
			cause := Cause(rc.Err)
			if cause == "" || cause == got {
				t.Errorf("no raw detail behind %q for the log", got)
			}
			line := logs.String()
			if !strings.Contains(line, "upload rejected") || !strings.Contains(line, "name="+c.file) || !strings.Contains(line, "err=") {
				t.Errorf("no structured log line for the rejection:\n%s", line)
			}
		})
	}
}

// TestDuplicateUploadIsLogged: a duplicate writes one line naming what it
// duplicates (n1).
func TestDuplicateUploadIsLogged(t *testing.T) {
	logs := captureLog(t)
	h := newHarness(t, 1)
	first := receiveFile(t, h, mockZip)
	if first.Err != nil {
		t.Fatal(first.Err)
	}
	h.waitDone(t, first.ID)
	second := receiveFile(t, h, mockZip)
	if !second.Duplicate {
		t.Fatalf("receipt = %+v", second)
	}
	if line := logs.String(); !strings.Contains(line, "duplicate upload") || !strings.Contains(line, "duplicate_of="+first.ID) {
		t.Errorf("no log line for the duplicate:\n%s", line)
	}
}

// TestFailedParseIsLoggedWithTheRawError: a parse that fails on a read
// error shows the sentence and logs id, name and the raw error.
func TestFailedParseIsLoggedWithTheRawError(t *testing.T) {
	logs := captureLog(t)
	h := newHarness(t, 1)
	rc := h.p.Receive(context.Background(), "broken.txt", strings.NewReader("===== SYSINFO =====\nTime : 1\n"))
	if rc.Err != nil {
		t.Fatal(rc.Err)
	}
	if st := h.waitDone(t, rc.ID); st != "failed" {
		t.Fatalf("status = %s", st)
	}
	line := logs.String()
	if !strings.Contains(line, "parse failed") || !strings.Contains(line, "id="+rc.ID) || !strings.Contains(line, "name=broken.txt") {
		t.Errorf("no structured log line for the failed parse:\n%s", line)
	}

	// the log file vanishes: the admin reads a sentence, the log the path
	dir, _ := h.dir.SubmissionDir(rc.ID)
	if err := os.Remove(filepath.Join(dir, "log.txt")); err != nil {
		t.Fatal(err)
	}
	if err := h.p.Retry(context.Background(), rc.ID); err != nil {
		t.Fatal(err)
	}
	if st := h.waitDone(t, rc.ID); st != "failed" {
		t.Fatalf("status = %s", st)
	}
	sub, err := h.db.GetSubmission(context.Background(), rc.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertSentence(t, h, sub.ParseError)
	if !strings.Contains(logs.String(), "log.txt") {
		t.Errorf("the server log lost the raw error:\n%s", logs.String())
	}
}

func TestParseErrorWording(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{parse.Sentence("The log has no LOGGER section."), "The log has no LOGGER section."},
		{fmt.Errorf("wrapped: %w", parse.Sentence("The log has no entries.")), "The log has no entries."},
		{fmt.Errorf("read the log: %w", io.ErrUnexpectedEOF), msgParseRead},
		{errors.New("write /data/files/x/log.idx: disk full"), msgParseRead},
		{ErrNotLog, ErrNotLog.Error()},
	}
	for _, c := range cases {
		got := parseError(c.err)
		if got.Error() != c.want {
			t.Errorf("parseError(%v) = %q, want %q", c.err, got, c.want)
		}
		if !errors.Is(got, c.err) {
			t.Errorf("parseError(%v) dropped the raw error", c.err)
		}
	}
	if Cause(nil) != "" {
		t.Error("Cause(nil) is not empty")
	}
	if Cause(ErrNotLog) != ErrNotLog.Error() {
		t.Error("Cause of a plain error is not its text")
	}
}

// TestIngestSourcesInterpolateNoErrors pins every user-facing sentence in
// the package's sources: a capitalised fmt.Errorf literal is a sentence and
// may not carry %v, %w or %s of an error, and a receipt's Err is never a raw
// error assigned as it is.
func TestIngestSourcesInterpolateNoErrors(t *testing.T) {
	srcs, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	sentenceLit := regexp.MustCompile(`fmt\.(?:Errorf|Sprintf)\("([A-Z](?:[^"\\]|\\.)*)"`)
	rawAssign := regexp.MustCompile(`rc\.Err = err\b`)
	n := 0
	for _, f := range srcs {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range sentenceLit.FindAllStringSubmatch(string(b), -1) {
			n++
			if strings.Contains(m[1], "%v") || strings.Contains(m[1], "%w") {
				t.Errorf("%s: %q interpolates an error into a sentence", f, m[1])
			}
		}
		if loc := rawAssign.FindIndex(b); loc != nil {
			t.Errorf("%s: a raw error is handed to the admin as it is", f)
		}
	}
	if n < 3 {
		t.Errorf("only %d sentences found; the pattern no longer matches", n)
	}
}
