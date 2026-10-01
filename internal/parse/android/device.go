package android

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Device reads what an Android log says about the phone and the app build
// that wrote it, for the report's Device tab (task 11.11). It runs on the
// stored log when the tab opens, so a report parsed before the tab existed
// shows it too. Every fact is a row of the sections before the streams,
// read by the parser's own section code — the rows the Sections tab shows
// (docs/reference/signal-debuglog-anatomy.md §3, §3.1):
//
//   - SYSINFO: the phone, Android, the app build, Play Services, FCM, the
//     background restriction and memory;
//   - KEY PREFERENCES: registration, a refused account, a deprecated
//     client;
//   - POWER: the app-standby bucket;
//   - NOTIFICATIONS: message notifications and the messages channel;
//   - PERMISSIONS: the notification permission, where the log lists it;
//   - CONSTRAINTS: whether the phone had a network when the log was sent.
//
// A warning marks what keeps messages from arriving, or arriving on time.
// Reading stops at the first stream line: a long log costs what a short
// one does.
func Device(r io.Reader) (*parse.DeviceFacts, error) {
	st := &prefixState{rep: &parse.Report{Platform: parse.Android}}
	_, err := split(r, splitEvents{
		Section: st.section,
		Body:    func(parse.Section, parse.Line) error { return errStreams },
	})
	if err != nil && !errors.Is(err, errStreams) {
		return nil, err
	}
	kv := map[string]map[string]string{}
	var channels []string // the NOTIFICATIONS channels, in the log's order
	for _, row := range st.rep.KV {
		if kv[row.Section] == nil {
			kv[row.Section] = map[string]string{}
			if ch, ok := strings.CutPrefix(row.Section, "NOTIFICATIONS/"); ok {
				channels = append(channels, ch)
			}
		}
		kv[row.Section][row.Key] = row.Value
	}
	f := st.rep.Fields
	sys, prefs, power, notif := kv["SYSINFO"], kv["KEY PREFERENCES"], kv["POWER"], kv["NOTIFICATIONS"]

	var d parse.DeviceFacts
	add := func(title string, rows ...parse.Fact) {
		g := parse.FactGroup{Title: title}
		for _, r := range rows {
			if r.Value != "" {
				g.Rows = append(g.Rows, r)
			}
		}
		if len(g.Rows) > 0 {
			d.Groups = append(d.Groups, g)
		}
	}

	add("Phone",
		parse.Fact{Label: "Model", Value: strings.TrimSpace(f.Manufacturer + " " + f.Model), Note: prefixed("product ", f.Product)},
		parse.Fact{Label: "Android", Value: f.OSVersion, Note: prefixed("build ", lastPart(f.OSBuild))},
		parse.Fact{Label: "Screen", Value: sys["Screen"]},
		parse.Fact{Label: "Font scale", Value: sys["Font Scale"]},
		parse.Fact{Label: "CPU architectures", Value: sys["ABIs"]},
		parse.Fact{Label: "Locale", Value: f.Locale},
	)

	mem := memInfo(sys["MemInfo"])
	add("Message delivery",
		boolRow("Google Play Services", sys["Play Services"], "Available", "Missing", "false", "no FCM push: the app must keep its own connection open"),
		boolRow("FCM push", sys["FCM"], "On", "Off", "false", "messages arrive only while the app keeps its own connection open"),
		boolRow("Background restriction", sys["BkgRestricted"], "Restricted", "None", "true", "Android stops the app in the background: messages and calls arrive late"),
		bucket(power["Current bucket"], power["Lowest bucket"]),
		boolRow("Registered with the server", prefs["Push Registered"], "Yes", "No", "false", "the app can neither send nor receive"),
		boolRow("Account refused by the server", prefs["Unauthorized Received"], "Yes", "No", "true", "the account was registered again elsewhere, or expired: the app must register again"),
		boolRow("Message notifications", notif["Message notifications"], "On", "Off", "false", "the app shows nothing for new messages"),
		messagesChannel(kv, channels),
		boolRow("Notification permission", granted(kv["PERMISSIONS"]["android.permission.POST_NOTIFICATIONS"]), "Granted", "Not granted", "false", "Android shows none of the app's notifications"),
		boolRow("Network when sent", kv["CONSTRAINTS"]["NetworkConstraint"], "Connected", "None", "false", "the phone had no network when the log was sent"),
	)

	add("App",
		parse.Fact{Label: "Version", Value: f.AppVersion, Note: appNote(f.AppVersionCode, sys["App"])},
		parse.Fact{Label: "Package", Value: f.Package},
		parse.Fact{Label: "Build variant", Value: f.BuildVariant, Note: variantNote(f.BuildVariant)},
		parse.Fact{Label: "Installed for", Value: days(sys["Days Installed"]), Note: prefixed("first build ", sys["First Version"])},
		boolRow("Linked devices", sys["Linked Devices"], "Yes", "None", "", ""),
		boolRow("Censorship circumvention", sys["Censored"], "On", "Off", "", ""),
		boolRow("Client deprecated", prefs["Client Deprecated"], "Yes", "No", "true", "the server refuses this version: the app must be updated"),
	)

	add("Memory",
		parse.Fact{Label: "Phone memory", Value: megabytes(mem["totalMem"]), Note: suffixed(megabytes(mem["availMem"]), " free")},
		boolRow("Low on memory", mem["lowMemory"], "Yes", "No", "true", "Android was short of memory: it stops apps in the background"),
		appMemory(sys["Memory"]),
	)
	return &d, nil
}

// errStreams stops the splitter at the first LOGCAT or LOGGER line: every
// fact the tab shows is in the sections before them.
var errStreams = errors.New("the prefix sections are read")

// boolRow is a true-or-false row in words. The value equal to warnWhen
// ("true" or "false"; "" for neither) is a warning with its note. A value
// the log does not have makes no row; one the format does not name is
// shown as the log wrote it.
func boolRow(label, value, whenTrue, whenFalse, warnWhen, note string) parse.Fact {
	r := parse.Fact{Label: label}
	switch value {
	case "":
		return parse.Fact{}
	case "true":
		r.Value = whenTrue
	case "false":
		r.Value = whenFalse
	default:
		r.Value = value
		return r
	}
	if value == warnWhen {
		r.Warn, r.Note = true, note
	}
	return r
}

// granted is a PERMISSIONS value, YES or NO, as true or false.
func granted(v string) string {
	switch v {
	case "YES":
		return "true"
	case "NO":
		return "false"
	}
	return v
}

// slowBuckets are the app-standby buckets in which Android defers an
// app's jobs and network until it is opened again.
var slowBuckets = map[string]bool{"Rare": true, "Restricted": true, "Never": true}

// bucket is the app-standby bucket now, with the lowest it fell to lately
// when that was another; either one being a slow bucket is a warning.
func bucket(current, lowest string) parse.Fact {
	if current == "" {
		return parse.Fact{}
	}
	r := parse.Fact{Label: "App standby bucket", Value: current}
	if lowest != "" && lowest != current {
		r.Note = "lowest lately: " + lowest
	}
	if slowBuckets[current] || slowBuckets[lowest] {
		r.Warn = true
		r.Note = strings.TrimPrefix(r.Note+" · Android defers the app's background work in this bucket", " · ")
	}
	return r
}

// importanceRe is a channel's importance: "HIGH (4)".
var importanceRe = regexp.MustCompile(`^([A-Z_]+) \((-?\d+)\)$`)

// messagesChannel is the importance of the channel new messages notify on
// ("messages_1": the number is the channel's version). Low (2) and below
// is a warning: no sound or pop-up, or nothing at all.
func messagesChannel(kv map[string]map[string]string, channels []string) parse.Fact {
	for _, ch := range channels {
		if !strings.HasPrefix(ch, "messages") {
			continue
		}
		m := importanceRe.FindStringSubmatch(kv["NOTIFICATIONS/"+ch]["importance"])
		if m == nil {
			return parse.Fact{}
		}
		level, _ := strconv.Atoi(m[2])
		r := parse.Fact{Label: "Messages channel", Value: titleCase(m[1])}
		switch {
		case level == 0:
			r.Warn, r.Note = true, "blocked: new messages show no notification"
		case level == 1 || level == 2:
			r.Warn, r.Note = true, "new messages notify without sound or pop-up"
		}
		return r
	}
	return parse.Fact{}
}

// memInfoRe is one "key: value" of the MemInfo row: "availMem: 5541 mb".
var memInfoRe = regexp.MustCompile(`(\w+): ([\w.]+)`)

// memInfo splits "availMem: 5541 mb, totalMem: 10901 mb, threshold: 216
// mb, lowMemory: false" into its values, numbers without their unit.
func memInfo(v string) map[string]string {
	out := map[string]string{}
	for _, m := range memInfoRe.FindAllStringSubmatch(v, -1) {
		out[m[1]] = m[2]
	}
	return out
}

// heapRe is the app's own memory: "60M (14.84% free, 512M max)".
var heapRe = regexp.MustCompile(`^(\d+)M \(([\d.]+)% free, (\d+)M max\)$`)

// appMemory is the memory the app had taken and the most it may take;
// another shape of the row is shown as the log wrote it.
func appMemory(v string) parse.Fact {
	r := parse.Fact{Label: "App memory", Value: v}
	if m := heapRe.FindStringSubmatch(v); m != nil {
		r.Value = m[1] + " MB"
		r.Note = m[2] + "% of it free · up to " + m[3] + " MB"
	}
	return r
}

// megabytes is a count of MB the way people read it: "10.6 GB", "216 MB".
func megabytes(v string) string {
	n, err := strconv.Atoi(v)
	switch {
	case err != nil:
		return ""
	case n >= 1024:
		return fmt.Sprintf("%.1f GB", float64(n)/1024)
	}
	return fmt.Sprintf("%d MB", n)
}

// variantRe is a build variant: distribution, server environment, build
// type, as in "unsetProdRelease".
var variantRe = regexp.MustCompile(`^([a-z][a-zA-Z]*?)([A-Z][a-z]+)([A-Z][a-z]+)$`)

// variantNote says which servers the build talks to and what build it is.
func variantNote(v string) string {
	m := variantRe.FindStringSubmatch(v)
	if m == nil {
		return ""
	}
	env := strings.ToLower(m[2])
	if env == "prod" {
		env = "production"
	}
	return env + " servers · " + strings.ToLower(m[3]) + " build"
}

// commitRe is the git commit closing the App row: "… (52cc5a8ef) ".
var commitRe = regexp.MustCompile(`\(([0-9a-f]{7,40})\)\s*$`)

// appNote is the build code and the commit of the App row.
func appNote(code int, app string) string {
	var parts []string
	if code > 0 {
		parts = append(parts, "build "+strconv.Itoa(code))
	}
	if m := commitRe.FindStringSubmatch(app); m != nil {
		parts = append(parts, "commit "+m[1])
	}
	return strings.Join(parts, " · ")
}

// days is "265 days", "1 day"; empty for a value that is not a number.
func days(v string) string {
	n, err := strconv.Atoi(v)
	switch {
	case err != nil:
		return ""
	case n == 1:
		return "1 day"
	}
	return strconv.Itoa(n) + " days"
}

// lastPart is the display build of the Android row's parenthesis, "INCREMENTAL,
// DISPLAY": the part after the last comma.
func lastPart(build string) string {
	if i := strings.LastIndex(build, ","); i >= 0 {
		return strings.TrimSpace(build[i+1:])
	}
	return strings.TrimSpace(build)
}

func prefixed(prefix, v string) string {
	if v == "" {
		return ""
	}
	return prefix + v
}

func suffixed(v, suffix string) string {
	if v == "" {
		return ""
	}
	return v + suffix
}

// titleCase is "HIGH" as "High", "VERY_LOW" as "Very low".
func titleCase(s string) string {
	s = strings.ToLower(strings.ReplaceAll(s, "_", " "))
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
