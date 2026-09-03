package android

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Muath-Hamad/sift/internal/parse"
)

func mockLines(t *testing.T) (logcat, logger []string) {
	t.Helper()
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = split(strings.NewReader(string(raw)), splitEvents{
		Body: func(section parse.Section, line parse.Line) error {
			if section == parse.SectionLogcat {
				logcat = append(logcat, line.Text)
			} else {
				logger = append(logger, line.Text)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return logcat, logger
}

func TestEveryMockLoggerLineParses(t *testing.T) {
	_, logger := mockLines(t)
	if len(logger) != 35 {
		t.Fatalf("logger lines = %d", len(logger))
	}
	for _, l := range logger {
		if _, ok := parseLogger(l); !ok {
			t.Errorf("LOGGER line does not parse: %q", l)
		}
	}
	got, _ := parseLogger(logger[0])
	want := loggerLine{Version: "5.24.7", Thread: "main", TS: "2021-10-05 13:10:04.011 EDT", Level: parse.LevelI, Tag: "ApplicationContext", Msg: "onCreate()"}
	if got != want {
		t.Errorf("first line = %+v, want %+v", got, want)
	}
	got, _ = parseLogger("[5.24.7] [25   ] 2021-10-05 13:12:44.518 EDT W AttachmentDownloadJob: \tat org.whispersystems.signalservice.internal.push.PushServiceSocket.downloadFromCdn(PushServiceSocket.java:1122)")
	if got.Thread != "25" || got.Level != parse.LevelW || !strings.HasPrefix(got.Msg, "\tat org.whispersystems") {
		t.Errorf("frame line = %+v", got)
	}
}

func TestEveryMockLogcatLineParsesOrIsMarker(t *testing.T) {
	logcat, _ := mockLines(t)
	if len(logcat) != 16 {
		t.Fatalf("logcat lines = %d", len(logcat))
	}
	markers := 0
	for _, l := range logcat {
		if isLogcatMarker(l) {
			markers++
			continue
		}
		if _, ok := parseLogcat(l); !ok {
			t.Errorf("LOGCAT line does not parse: %q", l)
		}
	}
	if markers != 2 {
		t.Errorf("markers = %d, want 2", markers)
	}
	got, _ := parseLogcat("10-05 13:18:02.230 12345 12345 I Signal  : [main ] onCreate()")
	want := logcatLine{MonthDay: "10-05", Time: "13:18:02.230", PID: 12345, TID: 12345, Level: parse.LevelI, Tag: "Signal", Msg: "[main ] onCreate()"}
	if got != want {
		t.Errorf("logcat line = %+v, want %+v", got, want)
	}
	got, _ = parseLogcat("10-05 13:18:02.114  1204  1290 I ActivityTaskManager: START u0 {cmp=org.thoughtcrime.securesms/.MainActivity} from uid 10142")
	if got.PID != 1204 || got.TID != 1290 || got.Tag != "ActivityTaskManager" || !strings.HasPrefix(got.Msg, "START u0") {
		t.Errorf("padded pid/tid line = %+v", got)
	}
}

func TestFatalMapsToErrorWithFlag(t *testing.T) {
	got, ok := parseLogcat("10-05 13:18:02.230 12345 12345 F libc    : Fatal signal 11 (SIGSEGV)")
	if !ok || got.Level != parse.LevelE || !got.Fatal || got.Tag != "libc" {
		t.Errorf("F line = %+v ok=%v", got, ok)
	}
	if _, ok := parseLogger("[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT F A: b"); ok {
		t.Error("LOGGER has no F level")
	}
}

func TestNonMatchingLines(t *testing.T) {
	for _, s := range []string{"", "\tat org.foo.Bar(Bar.java:1)", "Caused by: java.io.IOException", "random", "[5.24.7] [main ] not a timestamp I A: b", "10-05 13:18:02.230 x y I A: b"} {
		if _, ok := parseLogger(s); ok {
			t.Errorf("parseLogger accepted %q", s)
		}
		if _, ok := parseLogcat(s); ok {
			t.Errorf("parseLogcat accepted %q", s)
		}
	}
}

// ---- fuzz: no panics, and any accepted line round-trips sanely ----

func FuzzLoggerLine(f *testing.F) {
	f.Add("[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I ApplicationContext: onCreate()")
	f.Add("[5.24.7] [25   ] 2021-10-05 13:12:44.518 EDT W AttachmentDownloadJob: \tat org.x.Y(Y.java:1)")
	f.Add("[] [     ] 0000-00-00 00:00:00.000 X V : ")
	f.Add("")
	f.Add("[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I A: \xff\xfe")
	f.Fuzz(func(t *testing.T, s string) {
		l, ok := parseLogger(s)
		if ok {
			if l.Level > parse.LevelE || !utf8.ValidString(l.Tag) && utf8.ValidString(s) {
				t.Errorf("bad parse of %q: %+v", s, l)
			}
			// §6.4's thread column is five characters wide, and the
			// grammar's (.{5}) counts runes; a five-rune thread is longer
			// than five bytes, which the fuzzer found and is not a fault.
			if n := utf8.RuneCountInString(l.Thread); n > 5 {
				t.Errorf("thread longer than 5 characters: %q (%d)", l.Thread, n)
			}
		}
	})
}

func FuzzLogcatLine(f *testing.F) {
	f.Add("10-05 13:18:02.230 12345 12345 I Signal  : [main ] onCreate()")
	f.Add("10-05 13:18:02.114  1204  1290 F DEBUG   : *** *** ***")
	f.Add("--------- beginning of main")
	f.Add("00-00 00:00:00.000 99999999999999999999 1 I a: b")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		_ = isLogcatMarker(s)
		l, ok := parseLogcat(s)
		if ok && (l.PID < 0 || l.TID < 0 || l.Level > parse.LevelE) {
			t.Errorf("bad parse of %q: %+v", s, l)
		}
	})
}

func FuzzBanner(f *testing.F) {
	f.Add("===== SYSINFO =====")
	f.Add("========= LOGGER ==========")
	f.Add("== X ==")
	f.Add("===== =====")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		title, ok := bannerTitle(s)
		if ok && (strings.TrimSpace(title) == "" || !strings.HasPrefix(s, "=====")) {
			t.Errorf("bad banner accepted: %q → %q", s, title)
		}
		if !ok && title != "" {
			t.Errorf("title returned without ok: %q", s)
		}
	})
}

func FuzzSplit(f *testing.F) {
	f.Add("===== SYSINFO =====\nTime : 1\n\n\n\n===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I A: b\n")
	f.Add("\n\n\n===== A =====\n\n\n\n===== B =====\n")
	f.Add("no banner at all\n\n\n\n")
	f.Fuzz(func(t *testing.T, s string) {
		_, err := split(strings.NewReader(s), splitEvents{
			Section: func(string, int, string) error { return nil },
			Body:    func(parse.Section, parse.Line) error { return nil },
		})
		if err != nil {
			t.Errorf("split returned an error on arbitrary input: %v", err)
		}
	})
}
