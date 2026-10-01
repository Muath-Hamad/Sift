package android

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Task 11.11: the Android Device tab's facts, from the sections before the
// streams (anatomy §3.1).

// rowsOf flattens facts to "group|label|value|note" lines, a "!" before a
// warning's group.
func rowsOf(d *parse.DeviceFacts) []string {
	var out []string
	for _, g := range d.Groups {
		for _, r := range g.Rows {
			w := ""
			if r.Warn {
				w = "!"
			}
			out = append(out, w+g.Title+"|"+r.Label+"|"+r.Value+"|"+r.Note)
		}
	}
	return out
}

func TestDeviceReadsTheOracle(t *testing.T) {
	f, err := os.Open(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := Device(f)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Phone|Model|samsung SM-G988B|product z3sxxx",
		"Phone|Android|13|build TP1A.220624.014.G988BXXSLHXG1",
		"Phone|Screen|1080x2326, xxxhdpi (480), 120.00 hz|",
		"Phone|Font scale|0.9|",
		"Phone|CPU architectures|arm64-v8a, armeabi-v7a, armeabi|",
		"Phone|Locale|en_US|",
		"Message delivery|Google Play Services|Available|",
		"Message delivery|FCM push|On|",
		"Message delivery|Background restriction|None|",
		"Message delivery|App standby bucket|Active|",
		"Message delivery|Registered with the server|Yes|",
		"Message delivery|Account refused by the server|No|",
		"Message delivery|Message notifications|On|",
		"Message delivery|Messages channel|High|",
		"Message delivery|Notification permission|Granted|",
		"Message delivery|Network when sent|Connected|",
		"App|Version|5.24.7.40|build 9309 · commit 52cc5a8ef",
		"App|Package|com.example.app|",
		"App|Build variant|unsetProdRelease|production servers · release build",
		"App|Installed for|265 days|first build 9302",
		"App|Linked devices|None|",
		"App|Censorship circumvention|Off|",
		"App|Client deprecated|No|",
		"Memory|Phone memory|10.6 GB|5.4 GB free",
		"Memory|Low on memory|No|",
		"Memory|App memory|60 MB|14.84% of it free · up to 512 MB",
	}
	got := rowsOf(d)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the oracle's facts:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// prefixLog joins sections the way the export writes them: each banner
// after three blank lines.
func prefixLog(sections ...string) string {
	return strings.Join(sections, "\n\n\n\n") + "\n"
}

// unhealthy is a log in which every check of the delivery, app and memory
// groups fails, and two neutral rows are on.
var unhealthy = prefixLog(
	"========= SYSINFO =========\nManufacturer  : Example\nModel         : Phone 1\nAndroid       : 14 (abc)\n"+
		"MemInfo       : availMem: 300 mb, totalMem: 2900 mb, threshold: 216 mb, lowMemory: true\n"+
		"Play Services : false\nFCM           : false\nBkgRestricted : true\nCensored      : true\nLinked Devices: true\n"+
		"Memory        : 500 MB in use",
	"======= CONSTRAINTS =======\nNetworkConstraint             : false",
	"========== POWER ==========\nCurrent bucket: Working Set\nHighest bucket: Active\nLowest bucket : Rare",
	"====== NOTIFICATIONS ======\nMessage notifications: false\n\n-- calls_v3\nimportance          : HIGH (4)\n\n-- messages_2\nimportance          : LOW (2)",
	"===== KEY PREFERENCES =====\nClient Deprecated    : true\nPush Registered      : false\nUnauthorized Received: true",
	"======= PERMISSIONS =======\nandroid.permission.POST_NOTIFICATIONS: NO",
	"========= LOGGER ==========\n[5.24.7.40] [9361 ] 2024-10-23 13:02:29.634 GMT+03:00 I Tag: message",
)

func TestDeviceWarnsWhatDelaysMessages(t *testing.T) {
	d, err := Device(strings.NewReader(unhealthy))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Phone|Model|Example Phone 1|",
		"Phone|Android|14|build abc",
		"!Message delivery|Google Play Services|Missing|no FCM push: the app must keep its own connection open",
		"!Message delivery|FCM push|Off|messages arrive only while the app keeps its own connection open",
		"!Message delivery|Background restriction|Restricted|Android stops the app in the background: messages and calls arrive late",
		"!Message delivery|App standby bucket|Working Set|lowest lately: Rare · Android defers the app's background work in this bucket",
		"!Message delivery|Registered with the server|No|the app can neither send nor receive",
		"!Message delivery|Account refused by the server|Yes|the account was registered again elsewhere, or expired: the app must register again",
		"!Message delivery|Message notifications|Off|the app shows nothing for new messages",
		"!Message delivery|Messages channel|Low|new messages notify without sound or pop-up",
		"!Message delivery|Notification permission|Not granted|Android shows none of the app's notifications",
		"!Message delivery|Network when sent|None|the phone had no network when the log was sent",
		"App|Linked devices|Yes|",
		"App|Censorship circumvention|On|",
		"!App|Client deprecated|Yes|the server refuses this version: the app must be updated",
		"Memory|Phone memory|2.8 GB|300 MB free",
		"!Memory|Low on memory|Yes|Android was short of memory: it stops apps in the background",
		"Memory|App memory|500 MB in use|",
	}
	got := rowsOf(d)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the unhealthy log's facts:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestDeviceRowShapes: the bucket and channel words the format has, a value
// the format does not name, and a log with no prefix at all.
func TestDeviceRowShapes(t *testing.T) {
	for _, c := range []struct{ current, lowest, want string }{
		{"Active", "Active", "Active||false"},
		{"Frequent", "Working Set", "Frequent|lowest lately: Working Set|false"},
		{"Restricted", "", "Restricted|Android defers the app's background work in this bucket|true"},
	} {
		r := bucket(c.current, c.lowest)
		if got := r.Value + "|" + r.Note + "|" + map[bool]string{true: "true", false: "false"}[r.Warn]; got != c.want {
			t.Errorf("bucket(%q, %q) = %s, want %s", c.current, c.lowest, got, c.want)
		}
	}
	if r := bucket("", "Rare"); r.Value != "" {
		t.Errorf("no current bucket still made a row: %+v", r)
	}
	for imp, want := range map[string]string{"NONE (0)": "None|blocked: new messages show no notification|true", "MIN (1)": "Min|new messages notify without sound or pop-up|true", "DEFAULT (3)": "Default||false", "UNSPECIFIED (-1000)": "Unspecified||false", "high": "||false"} {
		r := messagesChannel(map[string]map[string]string{"NOTIFICATIONS/messages_1": {"importance": imp}}, []string{"messages_1"})
		if got := r.Value + "|" + r.Note + "|" + map[bool]string{true: "true", false: "false"}[r.Warn]; got != want {
			t.Errorf("a messages channel of %q = %s, want %s", imp, got, want)
		}
	}
	if r := boolRow("FCM push", "maybe", "On", "Off", "false", "note"); r.Value != "maybe" || r.Warn {
		t.Errorf("a value the format does not name = %+v, want it as written", r)
	}
	if got := granted("SOMETIMES"); got != "SOMETIMES" {
		t.Errorf("granted(SOMETIMES) = %q", got)
	}
	for in, want := range map[string]string{"1": "1 day", "0": "0 days", "x": ""} {
		if got := days(in); got != want {
			t.Errorf("days(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"216": "216 MB", "1024": "1.0 GB", "": ""} {
		if got := megabytes(in); got != want {
			t.Errorf("megabytes(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"websiteStagingDebug": "staging servers · debug build", "release": "", "": ""} {
		if got := variantNote(in); got != want {
			t.Errorf("variantNote(%q) = %q, want %q", in, got, want)
		}
	}
	if got := appNote(0, "Signal 5.24.7"); got != "" {
		t.Errorf("an App row without a code or commit notes %q", got)
	}
	if got := lastPart("7477783"); got != "7477783" {
		t.Errorf("lastPart without a comma = %q", got)
	}
	if got := titleCase(""); got != "" {
		t.Errorf("titleCase of nothing = %q", got)
	}
	d, err := Device(strings.NewReader("========= LOGGER ==========\n[5.24.7.40] [9361 ] 2024-10-23 13:02:29.634 GMT+03:00 I Tag: message\n"))
	if err != nil || !d.Empty() {
		t.Errorf("a log with no sections before its streams = %+v, %v; want no facts", d, err)
	}
}

// endless is a log whose LOGGER never ends: Device must stop at the first
// stream line, and reads only what the line scanner buffers past it.
type endless struct {
	head *strings.Reader
	read int64
}

func (e *endless) Read(p []byte) (int, error) {
	if e.head.Len() > 0 {
		return e.head.Read(p)
	}
	const line = "[5.24.7.40] [9361 ] 2024-10-23 13:02:29.634 GMT+03:00 I Tag: message\n"
	n := 0
	for n+len(line) <= len(p) {
		n += copy(p[n:], line)
	}
	e.read += int64(n)
	if e.read > 64<<20 { // a reader that never stopped would hang the test
		return n, io.EOF
	}
	return n, nil
}

func TestDeviceStopsAtTheStreams(t *testing.T) {
	r := &endless{head: strings.NewReader(strings.TrimSuffix(unhealthy, "[5.24.7.40] [9361 ] 2024-10-23 13:02:29.634 GMT+03:00 I Tag: message\n"))}
	d, err := Device(r)
	if err != nil {
		t.Fatal(err)
	}
	if d.Empty() {
		t.Error("no facts from the endless log's prefix")
	}
	if r.read > 1<<20 {
		t.Errorf("Device read %d bytes of the stream; it should stop at its first line", r.read)
	}
}

// failing errors after its prefix: an error reading the log is Device's.
type failing struct{ head *strings.Reader }

func (f failing) Read(p []byte) (int, error) {
	if f.head.Len() > 0 {
		return f.head.Read(p)
	}
	return 0, io.ErrUnexpectedEOF
}

func TestDeviceReportsAReadError(t *testing.T) {
	if _, err := Device(failing{strings.NewReader("========= SYSINFO =========\nModel : Phone 1")}); err == nil {
		t.Error("a log that failed to read gave facts and no error")
	}
}

func TestRegistryHasTheAndroidDeviceReader(t *testing.T) {
	reg := parse.NewRegistry()
	if err := Register(reg, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Device(parse.Android); !ok {
		t.Error("the Android registration has no Device reader")
	}
}
