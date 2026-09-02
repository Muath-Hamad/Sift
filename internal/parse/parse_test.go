package parse

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

type stubParser struct{ calls int }

func (s *stubParser) Parse(r io.Reader, sink EntrySink) (*Report, error) {
	s.calls++
	_ = sink.Entry(&Entry{Msg: "stub", Lines: []Line{{Number: 1}}})
	return &Report{Platform: "stub"}, nil
}

func TestRegistryRoundTrip(t *testing.T) {
	reg := NewRegistry()
	err := reg.Register(Registration{
		Platform: "stub",
		Sniff:    func(head []byte) bool { return bytes.HasPrefix(head, []byte("STUB ")) },
		New:      func() Parser { return &stubParser{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := reg.Platforms(); len(got) != 1 || got[0] != "stub" {
		t.Errorf("Platforms = %v", got)
	}

	input := "STUB log line one\nline two\n"
	br := bufio.NewReaderSize(strings.NewReader(input), 4096)
	p, ok := reg.Detect(br)
	if !ok || p != "stub" {
		t.Fatalf("Detect = %q %v", p, ok)
	}
	// the stream is untouched
	rest, _ := io.ReadAll(br)
	if string(rest) != input {
		t.Errorf("Detect consumed bytes: %q", rest)
	}

	parser, ok := reg.Parser(p)
	if !ok {
		t.Fatal("no parser for detected platform")
	}
	var got []string
	rep, err := parser.Parse(strings.NewReader(input), EntryFunc(func(e *Entry) error {
		got = append(got, e.Msg)
		return nil
	}))
	if err != nil || rep.Platform != "stub" || len(got) != 1 || got[0] != "stub" {
		t.Errorf("parse round trip: rep=%+v got=%v err=%v", rep, got, err)
	}

	if _, ok := reg.Parser("nope"); ok {
		t.Error("Parser returned something for an unknown platform")
	}
	if p, ok := reg.Detect(bufio.NewReader(strings.NewReader("random text\n"))); ok {
		t.Errorf("Detect claimed random text as %q", p)
	}
	if p, ok := reg.Detect(bufio.NewReader(strings.NewReader(""))); ok {
		t.Errorf("Detect claimed an empty file as %q", p)
	}
}

func TestRegistryRejectsBadRegistrations(t *testing.T) {
	reg := NewRegistry()
	sniff := func([]byte) bool { return false }
	mk := func() Parser { return &stubParser{} }
	if err := reg.Register(Registration{Platform: "a", Sniff: sniff, New: mk}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(Registration{Platform: "a", Sniff: sniff, New: mk}); err == nil {
		t.Error("duplicate platform accepted")
	}
	if err := reg.Register(Registration{Platform: "b", New: mk}); err == nil {
		t.Error("registration without Sniff accepted")
	}
	if err := reg.Register(Registration{Platform: "c", Sniff: sniff}); err == nil {
		t.Error("registration without New accepted")
	}
	if err := reg.Register(Registration{Sniff: sniff, New: mk}); err == nil {
		t.Error("registration without Platform accepted")
	}
}

func TestDetectWithSmallBufferStillSeesTheHead(t *testing.T) {
	reg := NewRegistry()
	_ = reg.Register(Registration{
		Platform: "x",
		Sniff:    func(head []byte) bool { return bytes.Contains(head, []byte("MARK")) },
		New:      func() Parser { return &stubParser{} },
	})
	// bufio's minimum buffer is 16 bytes; the marker sits inside it
	br := bufio.NewReaderSize(strings.NewReader("ab MARK cd"+strings.Repeat("z", 100)), 16)
	if p, ok := reg.Detect(br); !ok || p != "x" {
		t.Errorf("Detect with a 16-byte buffer = %q %v", p, ok)
	}
}

func TestLevelString(t *testing.T) {
	want := map[Level]string{LevelV: "V", LevelD: "D", LevelI: "I", LevelW: "W", LevelE: "E", LevelMarker: "M", Level(9): "?"}
	for l, s := range want {
		if l.String() != s {
			t.Errorf("Level(%d).String() = %q, want %q", l, l.String(), s)
		}
	}
}

func TestEntryLineHelpers(t *testing.T) {
	e := &Entry{Lines: []Line{{Number: 380}, {Number: 381}, {Number: 382}}}
	if e.LineStart() != 380 || e.LineCount() != 3 {
		t.Errorf("LineStart/LineCount = %d/%d", e.LineStart(), e.LineCount())
	}
	if (&Entry{}).LineStart() != 0 {
		t.Error("empty entry LineStart should be 0")
	}
}
