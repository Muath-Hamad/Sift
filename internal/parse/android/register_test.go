package android

import (
	"bufio"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

const (
	mockPath          = "../../../testdata/android/debuglog-mock-5.24.7.40.txt"
	syntheticRowsPath = "../../../testdata/android/synthetic/prefix-rows.txt"
)

func TestDetectMockAsAndroidWithoutConsuming(t *testing.T) {
	reg := parse.NewRegistry()
	if err := Register(reg, Options{}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	raw, _ := os.ReadFile(mockPath)

	br := bufio.NewReaderSize(f, 4096)
	p, ok := reg.Detect(br)
	if !ok || p != parse.Android {
		t.Fatalf("Detect(mock) = %q %v, want android", p, ok)
	}
	rest, _ := io.ReadAll(br)
	if string(rest) != string(raw) {
		t.Errorf("stream after Detect differs from the file (%d vs %d bytes)", len(rest), len(raw))
	}
}

func TestSniff(t *testing.T) {
	cases := map[string]bool{
		"========= SYSINFO =========\nTime: 1\n":                                          true,
		"\n\n\n===== LOGGER =====\n":                                                      true,
		"[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I ApplicationContext: onCreate()\n": true,
		"random text\nmore random\n":                                                      false,
		"":                                                                                false,
		"== SYSINFO ==\n":                                                                 false, // too few '='
		"{\"json\": true}\n":                                                              false,
		"10-05 13:18:02.230 12345 12345 I Signal  : [main ] onCreate()\n": false, // logcat alone is not a debug log
		// the export's Feedback.txt is framed like a section but is the message
		"======== FEEDBACK =========\nReason: Something's not working\nComment:\nlate messages\n": false,
		"===== NOT A SECTION =====\nbody\n": false, // a banner needs a title the format defines
		"=====  =====\n":                    false,
	}
	for in, want := range cases {
		if got := Sniff([]byte(in)); got != want {
			t.Errorf("Sniff(%q) = %v, want %v", in, got, want)
		}
	}
	// the banner may be preceded by up to 20 non-empty lines of noise
	noisy := strings.Repeat("noise\n", 19) + "===== SYSINFO =====\n"
	if !Sniff([]byte(noisy)) {
		t.Error("banner within the first 20 non-empty lines not found")
	}
	tooDeep := strings.Repeat("noise\n", 20) + "===== SYSINFO =====\n"
	if Sniff([]byte(tooDeep)) {
		t.Error("banner beyond 20 non-empty lines should not count")
	}
}

func TestRegistryParserIsTheRealOne(t *testing.T) {
	reg := parse.NewRegistry()
	_ = Register(reg, Options{AppPrefix: "com.example"})
	p, ok := reg.Parser(parse.Android)
	if !ok {
		t.Fatal("no android parser")
	}
	if ap, ok := p.(*Parser); !ok || ap.opts.AppPrefix != "com.example" {
		t.Errorf("registry parser = %T with opts %+v", p, p)
	}
	if _, err := p.Parse(strings.NewReader("x"), parse.EntryFunc(func(*parse.Entry) error { return nil })); err == nil {
		t.Error("a file with no LOGGER section must be an error")
	}
}
