package ios

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Muath-Hamad/sift/internal/parse"
)

func mockLines(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

// TestEveryMockLineParsesOrContinues is the 2i.3 acceptance on the oracle:
// each line is an entry in one of the three forms or a continuation, with
// the counts committed.
func TestEveryMockLineParsesOrContinues(t *testing.T) {
	lines := mockLines(t)
	var forms [3]int
	var levels [6]int
	cont := 0
	for i, s := range lines {
		l, ok := parseLine(s)
		if !ok {
			cont++
			if lineStart.MatchString(s) {
				t.Errorf("line %d looks like an entry but did not parse: %q", i+1, s)
			}
			continue
		}
		forms[l.Form]++
		levels[l.Level]++
		if len(l.TS) != 23 || l.Emoji == "" {
			t.Errorf("line %d: ts %q emoji %q", i+1, l.TS, l.Emoji)
		}
		if l.Form != formBare && (l.File == "" || l.Line == 0) {
			t.Errorf("line %d: location without file or line: %+v", i+1, l)
		}
	}
	if forms[formColon] != 573 || forms[formSpace] != 4 || forms[formBare] != 1 || cont != 22 {
		t.Errorf("forms colon/space/bare = %d/%d/%d, continuations %d; want 573/4/1, 22", forms[formColon], forms[formSpace], forms[formBare], cont)
	}
	if levels[parse.LevelI] != 491 || levels[parse.LevelW] != 44 || levels[parse.LevelE] != 43 || levels[parse.LevelD] != 0 || levels[parse.LevelV] != 0 {
		t.Errorf("levels I/W/E/D/V = %d/%d/%d/%d/%d; want 491/44/43/0/0", levels[parse.LevelI], levels[parse.LevelW], levels[parse.LevelE], levels[parse.LevelD], levels[parse.LevelV])
	}
}

// TestMockLineShapes pins the fields on the lines the anatomy cites.
func TestMockLineShapes(t *testing.T) {
	lines := mockLines(t)
	cases := []struct {
		n    int
		lvl  parse.Level
		form locForm
		file string
		line int
		fn   string
		tag  string
		msg  string
	}{
		{1, parse.LevelW, formColon, "AppDelegate.m", 205, "-[AppDelegate application:didFinishLaunchingWithOptions:]", "AppDelegate", "application: didFinishLaunchingWithOptions."},
		{2, parse.LevelI, formColon, "CallManagerGlobal.swift", 98, "initFieldTrials(_:)", "CallManagerGlobal", ""},
		{3, parse.LevelI, formColon, "call_manager.rs", 457, "ringrtc", "call_manager", "RingRTC v2.36.0"},
		{4, parse.LevelI, formColon, "DeviceTransferService+Restore.swift", 339, "launchCleanup()", "DeviceTransferService+Restore", "hasBeenRestored: true"},
		{24, parse.LevelI, formColon, "AppDelegate.m", 1486, "-[AppDelegate setupNSEInteroperation]", "AppDelegate", ""},
		{46, parse.LevelE, formColon, "RemoteConfigManager.swift", 578, "cachedConfig", "RemoteConfigManager", "CachedConfig not yet set."},
		{76, parse.LevelI, formColon, "RemoteConfigManager.swift", 369, "", "RemoteConfigManager", "Config.SupportedIsEnabled: share = false"},
		{85, parse.LevelI, formColon, "OWSContactsManager.m", 81, "-[OWSContactsManager setup]_block_invoke", "OWSContactsManager", "loading 0 signal accounts from cache."},
		{428, parse.LevelI, formSpace, "rust/protocol/src/sealed_sender.rs", 427, "", "sealed_sender", ""},
		{430, parse.LevelE, formColon, "SSKProto.swift", 354, "setSourceE164(_:)", "SSKProto", "Assertion failed."},
		{551, parse.LevelW, formColon, "HTTPUtils.swift", 79, "buildServiceError(request:requestUrl:responseStatus:responseHeaders:responseError:responseData:)", "HTTPUtils", ""},
		{592, parse.LevelI, formBare, "", 0, "", "", "Will try to refresh access token from websocket"},
	}
	for _, c := range cases {
		l, ok := parseLine(lines[c.n-1])
		if !ok {
			t.Errorf("L%d did not parse", c.n)
			continue
		}
		if l.Level != c.lvl || l.Form != c.form || l.File != c.file || l.Line != c.line || l.Func != c.fn || l.Tag() != c.tag {
			t.Errorf("L%d = level %s form %d file %q line %d func %q tag %q; want %s %d %q %d %q %q", c.n, l.Level, l.Form, l.File, l.Line, l.Func, l.Tag(), c.lvl, c.form, c.file, c.line, c.fn, c.tag)
		}
		if c.msg != "" && l.Msg != c.msg {
			t.Errorf("L%d msg = %q, want %q", c.n, l.Msg, c.msg)
		}
		if c.n == 428 && !strings.HasPrefix(l.Msg, "deserialized UnidentifiedSenderMessageContent from ") {
			t.Errorf("L428 msg = %q", l.Msg)
		}
		if c.n == 551 && !strings.HasPrefix(l.Msg, "The server returned an error about the authorization header: URL: ") {
			t.Errorf("L551 msg = %q", l.Msg)
		}
	}
	// the continuation right after L551 is not an entry
	if _, ok := parseLine(lines[551]); ok {
		t.Errorf("L552 %q must be a continuation", lines[551])
	}
}

func TestLevelsAndNonMatching(t *testing.T) {
	head := "2026/09/05 13:26:53:658  "
	for emoji, want := range map[string]parse.Level{"💛": parse.LevelI, "🧡": parse.LevelW, "❤️": parse.LevelE, "💚": parse.LevelD, "💙": parse.LevelV} {
		l, ok := parseLine(head + emoji + " [A.swift:1 f()]: x")
		if !ok || l.Level != want || l.Emoji != emoji {
			t.Errorf("%s → %+v %v", emoji, l, ok)
		}
	}
	for _, s := range []string{
		"",
		"    \"Content-Length\" =     (",
		head + "💜 [A.swift:1 f()]: unknown heart is a continuation (anatomy §5)",
		head + "[A.swift:1 f()]: no emoji",
		"2026/09/05 13:26:53:658 💛 [A.swift:1 f()]: one space",
		"2026/09/05 13:26:53.658  💛 [A.swift:1 f()]: dot before millis",
		"[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I ApplicationContext: onCreate()",
		"========= SYSINFO =========",
	} {
		if _, ok := parseLine(s); ok {
			t.Errorf("%q parsed as an entry", s)
		}
	}
	// a message containing "]: " keeps the first "]: " as the location end
	l, ok := parseLine(head + "💛 [A.swift:1 f()]: value [x]: y")
	if !ok || l.File != "A.swift" || l.Func != "f()" || l.Msg != "value [x]: y" {
		t.Errorf("nested brackets: %+v", l)
	}
	// CR is not part of the grammar: the splitter strips it before parsing
	if _, ok := parseLine(head + "💛 [A.swift:1 f()]: x\r"); !ok {
		t.Error("a trailing CR must not break the line (the regexp's .* absorbs it)")
	}
}

func TestSplitForDisplay(t *testing.T) {
	p := Split(parse.SectionLogger, "2026/09/05 13:27:00:302  💛 [rust/protocol/src/sealed_sender.rs:427] deserialized X")
	if !p.OK || p.Marker || p.TS != "2026/09/05 13:27:00:302" || p.Thread != "" || p.Tag != "sealed_sender" || p.Msg != "deserialized X" {
		t.Errorf("rust line parts = %+v", p)
	}
	p = Split(parse.SectionLogger, "    \"Content-Type\" =     (")
	if p.OK || p.Msg != "    \"Content-Type\" =     (" {
		t.Errorf("continuation parts = %+v", p)
	}
	p = Split(parse.SectionLogger, "2026/09/05 13:46:50:143  💛 Will try to refresh access token from websocket")
	if !p.OK || p.Tag != "" || p.Msg != "Will try to refresh access token from websocket" {
		t.Errorf("bare parts = %+v", p)
	}
}

// ---- fuzz: the parsers are total and internally consistent ----

func FuzzLine(f *testing.F) {
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		f.Fatal(err)
	}
	for _, s := range strings.SplitN(string(raw), "\n", 6)[:5] {
		f.Add(s)
	}
	f.Add("2026/09/05 13:27:00:302  💛 [rust/protocol/src/sealed_sender.rs:427] deserialized")
	f.Add("2026/09/05 13:46:50:143  💛 Will try to refresh access token from websocket")
	f.Add("2026/09/05 13:26:53:670  💛 [AppVersion.m:108 -[AppVersion startupLogging]]: firstAppVersion: 5.21.11")
	f.Add("    \"Content-Length\" =     (")
	f.Fuzz(func(t *testing.T, s string) {
		l, ok := parseLine(s)
		if !ok {
			if lineStart.MatchString(s) && !strings.ContainsAny(s, "\n") {
				t.Fatalf("looks like an entry but did not parse: %q", s)
			}
			return
		}
		if !strings.HasPrefix(s, l.TS+"  "+l.Emoji+" ") {
			t.Fatalf("fields do not reconstruct the head of %q: %+v", s, l)
		}
		if l.Level > parse.LevelE {
			t.Fatalf("level out of the shared set: %+v", l)
		}
		if l.Form != formBare && (l.File == "" || l.Line < 0) {
			t.Fatalf("location form without file: %+v", l)
		}
		if !utf8.ValidString(l.Msg) && utf8.ValidString(s) {
			t.Fatalf("message lost validity: %q", l.Msg)
		}
		_ = l.Tag()
		_ = Split(parse.SectionLogger, s)
	})
}

func FuzzStartup(f *testing.F) {
	f.Add("2026/09/05 13:26:53:670  💛 [AppVersion.m:108 -[AppVersion startupLogging]]: firstAppVersion: 5.21.11")
	f.Add("2026/09/05 13:26:54:529  💛 [TSAccountManager.swift:171 f()]: Skipping; lastAppVersion: x")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		m := startupRe.FindStringSubmatch(s)
		if m != nil && (!strings.Contains(s, "startupLogging") || !strings.HasPrefix(s, m[0][:23])) {
			t.Fatalf("startup match without the method or the timestamp: %q", s)
		}
		_ = Sniff([]byte(s))
	})
}
