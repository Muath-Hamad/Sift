package ingest

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/android"
	"github.com/Muath-Hamad/sift/internal/parse/ios"
)

const (
	mockTxt = "../../testdata/android/debuglog-mock-5.24.7.txt"
	mockGz  = "../../testdata/android/debuglog-mock-5.24.7.gz"
	mockZip = "../../testdata/android/mock-submission.zip"
)

func registry(t *testing.T) *parse.Registry {
	t.Helper()
	reg := parse.NewRegistry()
	if err := android.Register(reg, android.Options{}); err != nil {
		t.Fatal(err)
	}
	return reg
}

func mockBytes(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(mockTxt)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// writeZip builds a zip in a temp dir from name→content pairs (in order).
func writeZip(t *testing.T, members ...[2]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "up.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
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
	f.Close()
	return p
}

func writeFile(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func readAll(t *testing.T, r *Result) []byte {
	t.Helper()
	b, err := io.ReadAll(r.Log)
	if err != nil {
		t.Fatalf("reading log: %v", err)
	}
	r.Log.Close()
	return b
}

func TestDetectContainer(t *testing.T) {
	cases := map[string]Container{
		"PK\x03\x04rest": Zip,
		"\x1f\x8b\x08":   Gzip,
		"===== SYS":      Text,
		"":               Text,
		"PK":             Text,
	}
	for in, want := range cases {
		if got := DetectContainer([]byte(in)); got != want {
			t.Errorf("DetectContainer(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestExtractMockZip(t *testing.T) {
	res, err := Extract(mockZip, registry(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if res.Container != Zip || res.Platform != parse.Android {
		t.Errorf("container/platform = %s/%s", res.Container, res.Platform)
	}
	if res.Message != "Attachments keep failing to download on wifi" {
		t.Errorf("message = %q", res.Message)
	}
	if got := readAll(t, res); !bytes.Equal(got, mockBytes(t)) {
		t.Errorf("log bytes differ from the mock (%d vs %d)", len(got), len(mockBytes(t)))
	}
}

func TestExtractMockGzip(t *testing.T) {
	res, err := Extract(mockGz, registry(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if res.Container != Gzip || res.Platform != parse.Android || res.Message != "" {
		t.Errorf("container/platform/message = %s/%s/%q", res.Container, res.Platform, res.Message)
	}
	if got := readAll(t, res); !bytes.Equal(got, mockBytes(t)) {
		t.Error("gunzipped log differs from the mock")
	}
}

func TestExtractMockText(t *testing.T) {
	res, err := Extract(mockTxt, registry(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if res.Container != Text || res.Platform != parse.Android {
		t.Errorf("container/platform = %s/%s", res.Container, res.Platform)
	}
	if got := readAll(t, res); !bytes.Equal(got, mockBytes(t)) {
		t.Error("text log differs from the mock")
	}
}

func TestRejectTextThatIsNotALog(t *testing.T) {
	p := writeFile(t, "notes.txt", []byte("just some notes\nnothing here\n"))
	if _, err := Extract(p, registry(t), DefaultLimits); !errors.Is(err, ErrNotLog) {
		t.Errorf("err = %v, want ErrNotLog", err)
	}
	// extension is irrelevant: a .zip that is not a zip is judged by content
	p = writeFile(t, "fake.zip", []byte("plain text pretending\n"))
	if _, err := Extract(p, registry(t), DefaultLimits); !errors.Is(err, ErrNotLog) {
		t.Errorf("fake .zip: err = %v, want ErrNotLog", err)
	}
	// corrupt gzip
	p = writeFile(t, "bad.gz", []byte{0x1f, 0x8b, 0xff, 0xff, 0xff})
	if _, err := Extract(p, registry(t), DefaultLimits); !errors.Is(err, ErrNotLog) {
		t.Errorf("corrupt gzip: err = %v, want ErrNotLog", err)
	}
}

func TestZipWithTwoLogsIsRejected(t *testing.T) {
	mock := string(mockBytes(t))
	p := writeZip(t, [2]string{"a.txt", mock}, [2]string{"b.txt", mock})
	if _, err := Extract(p, registry(t), DefaultLimits); !errors.Is(err, ErrMultipleLogs) {
		t.Errorf("err = %v, want ErrMultipleLogs", err)
	}
}

func TestZipWithUnsafePathIsRejected(t *testing.T) {
	mock := string(mockBytes(t))
	for _, bad := range []string{"../evil.txt", "a/../../evil.txt", "/abs.txt", `C:\win.txt`} {
		p := writeZip(t, [2]string{"log.txt", mock}, [2]string{bad, "x"})
		if _, err := Extract(p, registry(t), DefaultLimits); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("%q: err = %v, want ErrUnsafePath", bad, err)
		}
	}
}

func TestZipWithoutALog(t *testing.T) {
	p := writeZip(t, [2]string{"message.txt", "hello"}, [2]string{"photo.bin", "\x00\x01\x02"})
	if _, err := Extract(p, registry(t), DefaultLimits); !errors.Is(err, ErrNoLogInZip) {
		t.Errorf("err = %v, want ErrNoLogInZip", err)
	}
}

func TestMemberSelectionByContentNotName(t *testing.T) {
	mock := string(mockBytes(t))
	// the log is named like a message, the message like a log, plus decoys
	p := writeZip(t,
		[2]string{"message.txt", mock},
		[2]string{"debuglog.txt", "Attachments keep failing"},
		[2]string{"README", "a smaller note"},
		[2]string{"big.md", strings.Repeat("x", 70<<10)}, // over 64 KB: not a candidate
		[2]string{"dir/", ""},
		[2]string{"inner.zip", "PK\x03\x04not really"},
		[2]string{"binary.bin", "\x00\xff\xfe"},
	)
	res, err := Extract(p, registry(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if res.Message != "Attachments keep failing" {
		t.Errorf("message = %q, want the largest small text member", res.Message)
	}
	if got := readAll(t, res); !bytes.Equal(got, mockBytes(t)) {
		t.Error("wrong member chosen as the log")
	}
}

func TestGzipMemberInsideZip(t *testing.T) {
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	w.Write(mockBytes(t))
	w.Close()
	p := writeZip(t, [2]string{"log.gz", gz.String()}, [2]string{"message.txt", "hi"})
	res, err := Extract(p, registry(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if res.Platform != parse.Android || res.Message != "hi" {
		t.Errorf("platform/message = %s/%q", res.Platform, res.Message)
	}
	if got := readAll(t, res); !bytes.Equal(got, mockBytes(t)) {
		t.Error("gzip member not decompressed to the mock")
	}
}

func TestDecompressionBombIsRejected(t *testing.T) {
	// A log that is genuinely a log but expands past the absolute cap:
	// the mock followed by many megabytes of a repeated LOGGER line.
	line := "[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I ApplicationContext: onCreate()\n"
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	w.Write(mockBytes(t))
	for i := 0; i < 40_000; i++ { // ≈ 3 MB
		w.Write([]byte(line))
	}
	w.Close()
	p := writeFile(t, "bomb.gz", gz.Bytes())

	small := DefaultLimits
	small.MaxDecompressed = 1 << 20
	res, err := Extract(p, registry(t), small)
	if err != nil {
		t.Fatalf("Extract should succeed and the read should fail: %v", err)
	}
	_, err = io.ReadAll(res.Log)
	res.Log.Close()
	if err == nil || !strings.Contains(err.Error(), "expands to more than 1 MB") {
		t.Errorf("read err = %v, want the size sentence", err)
	}

	// The ratio rule: 8× applies only above the floor, so a highly
	// compressible real log under the floor is fine…
	ratio := DefaultLimits
	ratio.RatioFloor = 64 << 20
	res, err = Extract(p, registry(t), ratio)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(res.Log); err != nil {
		t.Errorf("compressible log under the floor rejected: %v", err)
	}
	res.Log.Close()
	// …and rejected once it is over the floor.
	ratio.RatioFloor = 1 << 10
	res, err = Extract(p, registry(t), ratio)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(res.Log)
	res.Log.Close()
	if err == nil || !strings.Contains(err.Error(), "expands to more than 8×") {
		t.Errorf("ratio: read err = %v, want the ratio sentence", err)
	}
}

func TestRealSubmissionZipHasSaneLimitsByDefault(t *testing.T) {
	// The mock zip through the defaults must not trip any guard.
	res, err := Extract(mockZip, registry(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(res.Log); err != nil {
		t.Errorf("default limits rejected the mock: %v", err)
	}
	res.Log.Close()
}

// ---- iOS (task 2i.0b): the real submission layout through the shared extractor ----

const (
	iosMockTxt = "../../testdata/ios/debuglog-mock-5.21.27.txt"
	iosMockZip = "../../testdata/ios/mock-submission.zip"
)

// bothPlatforms is the production registry shape once iOS is wired in.
func bothPlatforms(t *testing.T) *parse.Registry {
	t.Helper()
	reg := registry(t)
	if err := ios.Register(reg, ios.Options{}); err != nil {
		t.Fatal(err)
	}
	return reg
}

// TestExtractIOSMockZip: the zip the app produces — a top-level folder
// with a "message_description_…txt" member and the log under its
// CocoaLumberjack name with spaces — is a submission without any change to
// ingest: content picks the log, the .txt rule picks the message.
func TestExtractIOSMockZip(t *testing.T) {
	want, err := os.ReadFile(iosMockTxt)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Extract(iosMockZip, bothPlatforms(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if res.Container != Zip || res.Platform != parse.IOS {
		t.Errorf("container %q platform %q; want zip / ios", res.Container, res.Platform)
	}
	if res.Message != "Notifications stop arriving until I open the app" {
		t.Errorf("message = %q; want the description member's text", res.Message)
	}
	if got := readAll(t, res); !bytes.Equal(got, want) {
		t.Errorf("log differs from the mock: %d bytes vs %d", len(got), len(want))
	}
	// with only Android registered the same zip is refused, as a sentence
	if _, err := Extract(iosMockZip, registry(t), DefaultLimits); !errors.Is(err, ErrNoLogInZip) {
		t.Errorf("without the iOS platform: err = %v; want ErrNoLogInZip", err)
	}
}

// TestIOSZipWithSeveralLogsIsRejectedUntilDecided pins today's behaviour on
// the layout the app really produces — five log members — which §5.2's
// one-log rule refuses. docs/reference/ios-debuglog-anatomy.md §11.1 holds
// the decision that will change this test.
func TestIOSZipWithSeveralLogsIsRejectedUntilDecided(t *testing.T) {
	log, err := os.ReadFile(iosMockTxt)
	if err != nil {
		t.Fatal(err)
	}
	dir := "iOS_Other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1/"
	p := writeZip(t,
		[2]string{dir + "message_description_other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1.txt", "hello"},
		[2]string{dir + "com.example.app 2026-09-05--13-26-53-658.log", string(log)},
		[2]string{dir + "com.example.app.SignalNSE 2026-09-05--13-26-48-346.log", string(log)},
	)
	if _, err := Extract(p, bothPlatforms(t), DefaultLimits); !errors.Is(err, ErrMultipleLogs) {
		t.Errorf("err = %v; want ErrMultipleLogs", err)
	}
}
