package ios

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/android"
)

const (
	mockPath        = "../../../testdata/ios/debuglog-mock-5.21.27.txt"
	androidMockPath = "../../../testdata/android/debuglog-mock-5.24.7.txt"
	exceptionPath   = "../../../testdata/ios/synthetic/uncaught-exception.txt"
)

// bothPlatforms is the production registry shape: Android first, iOS second.
func bothPlatforms(t *testing.T) *parse.Registry {
	t.Helper()
	reg := parse.NewRegistry()
	if err := android.Register(reg, android.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := Register(reg, Options{}); err != nil {
		t.Fatal(err)
	}
	return reg
}

// TestDetectMockAsIOSWithoutConsuming is the 2i.0b acceptance: Detect
// answers ios for the mock, and the parser then reads from byte 0.
func TestDetectMockAsIOSWithoutConsuming(t *testing.T) {
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	reg := bothPlatforms(t)
	br := bufio.NewReaderSize(bytes.NewReader(raw), 64<<10)
	p, ok := reg.Detect(br)
	if !ok || p != parse.IOS {
		t.Fatalf("Detect(mock) = %q, %v; want ios", p, ok)
	}
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rest, raw) {
		t.Fatalf("Detect consumed bytes: %d after vs %d before", len(rest), len(raw))
	}
}

// TestPlatformsDoNotClaimEachOther: the Android oracle stays Android with
// iOS registered, and the iOS mock is not Android.
func TestPlatformsDoNotClaimEachOther(t *testing.T) {
	reg := bothPlatforms(t)
	for _, c := range []struct {
		path string
		want parse.Platform
	}{{androidMockPath, parse.Android}, {mockPath, parse.IOS}, {exceptionPath, parse.IOS}} {
		f, err := os.Open(c.path)
		if err != nil {
			t.Fatal(err)
		}
		p, ok := reg.Detect(bufio.NewReaderSize(f, 64<<10))
		f.Close()
		if !ok || p != c.want {
			t.Errorf("Detect(%s) = %q, %v; want %s", c.path, p, ok, c.want)
		}
	}
	if _, ok := reg.Detect(bufio.NewReader(strings.NewReader("just some text\nand more\n"))); ok {
		t.Error("random text was claimed by a platform")
	}
}

func TestSniff(t *testing.T) {
	cases := []struct {
		name string
		head string
		want bool
	}{
		{"info line", "2026/09/05 13:26:53:662  💛 [CallManagerGlobal.swift:98 initFieldTrials(_:)]: Initialized\n", true},
		{"warning line first", "2026/09/05 13:26:53:658  🧡 [AppDelegate.m:205 -[AppDelegate application:didFinishLaunchingWithOptions:]]: application: didFinishLaunchingWithOptions.\n", true},
		{"error line, two code points", "2026/09/05 13:27:00:309  ❤️ [SSKProto.swift:354 setSourceE164(_:)]: Assertion failed.\n", true},
		{"debug and verbose exist in debug builds", "2026/09/05 13:27:00:309  💚 [A.swift:1 f()]: x\n", true},
		{"leading blank lines and CRLF", "\r\n\r\n2026/09/05 13:26:53:667  💙 [call_manager.rs:457 ringrtc]: RingRTC v2.36.0\r\n", true},
		{"rust space variant", "2026/09/05 13:27:00:302  💛 [rust/protocol/src/sealed_sender.rs:427] deserialized\n", true},
		{"bare message", "2026/09/05 13:46:50:143  💛 Will try to refresh access token from websocket\n", true},
		{"continuation before any entry", "    \"Content-Length\" =     (\n        49\n    );\n", false},
		{"android banner", "========= SYSINFO =========\nTime          : 1633454389012\n", false},
		{"android logger line", "[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I ApplicationContext: onCreate()\n", false},
		{"timestamp without emoji", "2026/09/05 13:26:53:662  [A.swift:1 f()]: x\n", false},
		{"one space, not two", "2026/09/05 13:26:53:662 💛 [A.swift:1 f()]: x\n", false},
		{"dot before millis", "2026/09/05 13:26:53.662  💛 [A.swift:1 f()]: x\n", false},
		{"empty", "", false},
	}
	for _, c := range cases {
		if got := Sniff([]byte(c.head)); got != c.want {
			t.Errorf("%s: Sniff = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestEveryMockLineIsAnEntryOrContinuation pins the two-shape rule of
// anatomy §6 on the oracle: a line either starts an entry or continues
// one, and the mock's counts are committed here.
func TestEveryMockLineIsAnEntryOrContinuation(t *testing.T) {
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	entries, cont := 0, 0
	for _, l := range lines {
		if lineStart.MatchString(l) {
			entries++
		} else {
			cont++
		}
	}
	if len(lines) != 600 || entries != 578 || cont != 22 {
		t.Errorf("mock = %d lines, %d entries, %d continuations; want 600, 578, 22 (a parser changed, or the fixture did)", len(lines), entries, cont)
	}
	if !lineStart.MatchString(lines[0]) {
		t.Error("the mock must start with an entry line")
	}
}

func TestParseIsNotImplementedYet(t *testing.T) {
	_, err := NewParser(Options{}).Parse(strings.NewReader(""), parse.EntryFunc(func(*parse.Entry) error { return nil }))
	if err != ErrNotImplemented {
		t.Errorf("Parse = %v, want ErrNotImplemented", err)
	}
	reg := bothPlatforms(t)
	if p, ok := reg.Parser(parse.IOS); !ok || p == nil {
		t.Error("the registry has no iOS parser")
	}
}
