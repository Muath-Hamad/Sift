package ios

import (
	"os"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

func facts(t *testing.T, d *parse.DeviceFacts) map[string]parse.Fact {
	t.Helper()
	out := map[string]parse.Fact{}
	for _, g := range d.Groups {
		for _, r := range g.Rows {
			out[g.Title+"/"+r.Label] = r
		}
	}
	return out
}

// TestDeviceOnTheMock is task 11.3 on the committed log: the launch block,
// the jailbreak check, the database sizes and the memory in use, as the
// Device tab shows them.
func TestDeviceOnTheMock(t *testing.T) {
	f, err := os.Open(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := Device(f)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, g := range d.Groups {
		titles = append(titles, g.Title)
	}
	if strings.Join(titles, ",") != "Phone,App,Storage and memory" {
		t.Errorf("groups = %v", titles)
	}
	got := facts(t, d)
	for key, want := range map[string]parse.Fact{
		"Phone/Model":                           {Label: "Model", Value: "iPhone 17 Pro", Note: "iPhone18,1 · board V53AP"},
		"Phone/iOS":                             {Label: "iOS", Value: "26.6.1", Note: "build 23G83"},
		"Phone/Locale":                          {Label: "Locale", Value: "en_SA@calendar=gregorian"},
		"Phone/Country":                         {Label: "Country", Value: "SA"},
		"Phone/Language":                        {Label: "Language", Value: "en"},
		"Phone/Jailbreak check":                 {Label: "Jailbreak check", Value: "Passed", Note: "the app found no sign of a jailbreak"},
		"App/Version":                           {Label: "Version", Value: "5.21.27", Note: "build 2"},
		"App/First installed":                   {Label: "First installed", Value: "5.21.11"},
		"App/Main app, last full launch":        {Label: "Main app, last full launch", Value: "5.21.27"},
		"App/Notifications, last full launch":   {Label: "Notifications, last full launch", Value: "5.21.27"},
		"App/Share extension, last full launch": {Label: "Share extension, last full launch", Value: "5.21.26"},
		"App/Built":                             {Label: "Built", Value: "Wed Aug 19 12:48:03 UTC 2026", Note: "Xcode 2600.2660"},
		"App/Launches in this log":              {Label: "Launches in this log", Value: "1"},
		// the last of the two measurements (L33, L36), not the first
		"Storage and memory/Database": {Label: "Database", Value: "33.4 MB", Note: "WAL 0 B · SHM 32.8 KB · the last measurement"},
		// the highest of L426, L441, L454, L466
		"Storage and memory/Memory while processing messages": {Label: "Memory while processing messages", Value: "up to 56.9 MB", Note: "the highest of 4 measurements"},
	} {
		if got[key] != want {
			t.Errorf("%s = %+v, want %+v", key, got[key], want)
		}
	}
	if len(got) != 15 {
		t.Errorf("%d rows, want 15: %v", len(got), got)
	}
}

// TestDeviceOnAJoinedReport: two members, two launches, a failed check in
// the app's own words, a model the table does not know, and the
// notification extension's memory at its start.
func TestDeviceOnAJoinedReport(t *testing.T) {
	const ts = "2026/09/05 13:26:53:670  💛 "
	log := strings.Join([]string{
		parse.FileBanner("com.example.app 2026-09-05--13-26-53-658.log"),
		ts + "[AppVersion.m:108 -[AppVersion startupLogging]]: currentAppReleaseVersion: 5.21.27",
		ts + "[AppVersion.m:138 -[AppVersion startupLogging]]: Device Model: iPhone (iPhone99,9; X99AP)",
		ts + "[JBDetectionHelper.swift:78 checkJB()]: This device is not jailbroken",
		"2026/09/05 13:26:54:001  ❤️ [JBDetectionHelper.swift:78 checkJB()]: Suspicious file found: /Applications/Cydia.app",
		ts + "[JBDetectionHelper.swift:78 checkJB()]: This device is not jailbroken",
		parse.FileBanner("com.example.app.SignalNSE 2026-09-05--13-26-48-346.log"),
		ts + "[NSEEnvironment.swift:157 setUpAfterCheckingForFirstDeviceUnlock(logger:)]: pid: 2867, memoryUsage: 4850416 {xxxx-xx-xx-xxxBD8}",
		ts + "[AppVersion.m:108 -[AppVersion startupLogging]]: currentAppReleaseVersion: 5.21.28",
		ts + "[MessageProcessor.swift:290 drainNextBatch()]: Processing batch of 1/1 received envelope(s). (memoryUsage: 999",
		"",
	}, "\n")
	d, err := Device(strings.NewReader(log))
	if err != nil {
		t.Fatal(err)
	}
	got := facts(t, d)
	for key, want := range map[string]parse.Fact{
		// an identifier the table does not know is shown as the log wrote it
		"Phone/Model": {Label: "Model", Value: "iPhone99,9", Note: "iPhone · board X99AP"},
		// any message but the passing one fails the check, and outweighs a pass
		"Phone/Jailbreak check": {Label: "Jailbreak check", Value: "Failed", Note: "the app logged: Suspicious file found: /Applications/Cydia.app", Warn: true},
		// the first block names the version, as the submission's columns do
		"App/Version":              {Label: "Version", Value: "5.21.27"},
		"App/Launches in this log": {Label: "Launches in this log", Value: "2", Note: "across main app, notifications"},
		"Storage and memory/Memory while processing messages": {Label: "Memory while processing messages", Value: "up to 999 B", Note: "one measurement"},
		"Storage and memory/Notification extension at start":  {Label: "Notification extension at start", Value: "up to 4.9 MB"},
	} {
		if got[key] != want {
			t.Errorf("%s = %+v, want %+v", key, got[key], want)
		}
	}
	if _, ok := got["Storage and memory/Database"]; ok {
		t.Error("a log without logFileSizes() shows a database size")
	}
}

func TestDeviceOnALogThatSaysNothing(t *testing.T) {
	d, err := Device(strings.NewReader("2026/09/05 13:26:53:670  💛 [Foo.swift:1 bar()]: hello\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !d.Empty() || len(d.Groups) != 0 {
		t.Errorf("groups = %+v, want none", d.Groups)
	}
	var none *parse.DeviceFacts
	if !none.Empty() {
		t.Error("a nil DeviceFacts is not empty")
	}
}

func TestBytesAndModelNames(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 999: "999 B", 12392: "12.4 KB", 33419264: "33.4 MB", 2_500_000_000: "2.5 GB"} {
		if got := Bytes(n); got != want {
			t.Errorf("Bytes(%d) = %q, want %q", n, got, want)
		}
	}
	for id, want := range map[string]string{"iPhone12,1": "iPhone 11", "iPhone18,1": "iPhone 17 Pro", "iPhone18,4": "iPhone Air", "iPhone17,5": "iPhone 16e", "iPhone99,9": "", "": ""} {
		if got := ModelName(id); got != want {
			t.Errorf("ModelName(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestRegistryOffersTheDeviceReader(t *testing.T) {
	reg := parse.NewRegistry()
	if err := Register(reg, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Device(parse.IOS); !ok {
		t.Error("the iOS registration has no Device reader")
	}
	if _, ok := reg.Device(parse.Android); ok {
		t.Error("an unregistered platform has a Device reader")
	}
}
