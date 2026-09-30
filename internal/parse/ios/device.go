package ios

import (
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Device reads what an iOS log says about the phone and the app build that
// wrote it, for the report's Device tab (task 11.3). It runs on the stored
// log when the tab opens, so a report parsed before the tab existed shows
// it too. Everything comes from lines the anatomy names (§7, §7.1):
//
//   - the launch block — model, iOS, locale, country, language, the app's
//     versions, the build — from the first block, as the submission's
//     columns are, with the number of blocks as the number of launches;
//   - JBDetectionHelper's checkJB() line: "This device is not jailbroken"
//     passes; any other message from that check is shown in the app's
//     own words as a warning (only the passing one has been seen);
//   - SDSDatabaseStorage's logFileSizes(): the database, WAL and SHM file
//     sizes, the last measurement;
//   - "memoryUsage: N": the highest while MessageProcessor drained a
//     batch, and the highest at the notification extension's start.
func Device(r io.Reader) (*parse.DeviceFacts, error) {
	var (
		blocks   int
		first    map[string]string
		jb       string // the check's message; "" when none was logged
		jbWarn   bool
		db       []int64 // database, WAL, SHM
		memMain  int64
		memMainN int
		memNSE   int64
		procs    []string
		seen     = map[string]bool{}
	)
	_, err := split(r, splitEvents{
		File: func(name string, _ int) error {
			if p := processOf(name); !seen[p] {
				seen[p] = true
				procs = append(procs, p)
			}
			return nil
		},
		Section: func(_ string, _ int, body string) error {
			blocks++
			if first != nil {
				return nil
			}
			first = map[string]string{}
			for _, row := range strings.Split(body, "\n") {
				if m := kvRe.FindStringSubmatch(row); m != nil {
					first[strings.TrimSpace(m[1])] = strings.TrimSpace(m[2])
				}
			}
			return nil
		},
		Body: func(ln parse.Line) error {
			t := ln.Text
			switch {
			case strings.Contains(t, "[JBDetectionHelper.swift:"):
				if m := jbRe.FindStringSubmatch(t); m != nil {
					msg := strings.TrimSpace(m[1])
					if msg == jbPassed {
						if !jbWarn {
							jb = msg
						}
					} else if msg != "" {
						jb, jbWarn = msg, true // a failed check outweighs any pass
					}
				}
			case strings.Contains(t, "[SDSDatabaseStorage.swift:"):
				if m := dbSizeRe.FindStringSubmatch(t); m != nil {
					db = []int64{atoi64(m[1]), atoi64(m[2]), atoi64(m[3])}
				}
			case strings.Contains(t, "memoryUsage: "):
				if m := memMainRe.FindStringSubmatch(t); m != nil {
					memMainN++
					if n := atoi64(m[1]); n > memMain {
						memMain = n
					}
				} else if m := memNSERe.FindStringSubmatch(t); m != nil {
					if n := atoi64(m[1]); n > memNSE {
						memNSE = n
					}
				}
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}

	d := &parse.DeviceFacts{}
	group := func(title string, rows []parse.Fact) {
		if len(rows) > 0 {
			d.Groups = append(d.Groups, parse.FactGroup{Title: title, Rows: rows})
		}
	}
	get := func(k string) string { return first[k] }

	var phone []parse.Fact
	if m := deviceModelRe.FindStringSubmatch(get("Device Model")); m != nil {
		machine, board := strings.TrimSpace(m[2]), strings.TrimSpace(m[3])
		if name := ModelName(machine); name != "" {
			phone = append(phone, parse.Fact{Label: "Model", Value: name, Note: machine + " · board " + board})
		} else {
			phone = append(phone, parse.Fact{Label: "Model", Value: machine, Note: strings.TrimSpace(m[1]) + " · board " + board})
		}
	} else if v := get("Device Model"); v != "" {
		phone = append(phone, parse.Fact{Label: "Model", Value: v})
	}
	if m := iosVersionRe.FindStringSubmatch(get("iOS Version")); m != nil && m[1] != "" {
		f := parse.Fact{Label: "iOS", Value: m[1]}
		if m[2] != "" {
			f.Note = "build " + m[2]
		}
		phone = append(phone, f)
	}
	for _, kv := range [][2]string{{"Locale", "Locale Identifier"}, {"Country", "Country Code"}, {"Language", "Language Code"}} {
		if v := get(kv[1]); v != "" {
			phone = append(phone, parse.Fact{Label: kv[0], Value: v})
		}
	}
	switch {
	case jbWarn:
		phone = append(phone, parse.Fact{Label: "Jailbreak check", Value: "Failed", Note: "the app logged: " + jb, Warn: true})
	case jb != "":
		phone = append(phone, parse.Fact{Label: "Jailbreak check", Value: "Passed", Note: "the app found no sign of a jailbreak"})
	}
	group("Phone", phone)

	var app []parse.Fact
	if v := get("currentAppReleaseVersion"); v != "" {
		f := parse.Fact{Label: "Version", Value: v}
		if b := get("currentAppBuildVersion"); b != "" {
			f.Note = "build " + b
		}
		app = append(app, f)
	}
	if v := get("firstAppVersion"); v != "" {
		app = append(app, parse.Fact{Label: "First installed", Value: v})
	}
	for _, p := range [][2]string{
		{"Main app, last full launch", "lastCompletedLaunchMainAppVersion"},
		{"Notifications, last full launch", "lastCompletedLaunchNSEAppVersion"},
		{"Share extension, last full launch", "lastCompletedLaunchSAEAppVersion"},
	} {
		if v := get(p[1]); v != "" {
			app = append(app, parse.Fact{Label: p[0], Value: v})
		}
	}
	if v := get("Build Date/Time"); v != "" {
		f := parse.Fact{Label: "Built", Value: v}
		if x := get("Build XCode Version"); x != "" {
			f.Note = "Xcode " + x
		}
		app = append(app, f)
	}
	if blocks > 0 {
		f := parse.Fact{Label: "Launches in this log", Value: strconv.Itoa(blocks)}
		if len(procs) > 1 {
			names := make([]string, len(procs))
			for i, p := range procs {
				names[i] = processName(p)
			}
			f.Note = "across " + strings.Join(names, ", ")
		}
		app = append(app, f)
	}
	group("App", app)

	var health []parse.Fact
	if db != nil {
		health = append(health, parse.Fact{Label: "Database", Value: Bytes(db[0]), Note: "WAL " + Bytes(db[1]) + " · SHM " + Bytes(db[2]) + " · the last measurement"})
	}
	if memMain > 0 {
		note := "the highest of " + strconv.Itoa(memMainN) + " measurements"
		if memMainN == 1 {
			note = "one measurement"
		}
		health = append(health, parse.Fact{Label: "Memory while processing messages", Value: "up to " + Bytes(memMain), Note: note})
	}
	if memNSE > 0 {
		health = append(health, parse.Fact{Label: "Notification extension at start", Value: "up to " + Bytes(memNSE)})
	}
	group("Storage and memory", health)
	return d, nil
}

// jbPassed is the one checkJB() message seen in real logs.
const jbPassed = "This device is not jailbroken"

var (
	// JBDetectionHelper.swift:78 checkJB() — the fork's jailbreak check
	jbRe = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d:\d{3}  \S+ \[JBDetectionHelper\.swift:\d+ checkJB\(\)\]: (.*)$`)
	// SDSDatabaseStorage.swift logFileSizes(): "Database: N, WAL: N, SHM: N"
	dbSizeRe = regexp.MustCompile(`\[SDSDatabaseStorage\.swift:\d+ logFileSizes\(\)\]: Database: (\d+), WAL: (\d+), SHM: (\d+)`)
	// MessageProcessor.swift drainNextBatch(): "… (memoryUsage: N"
	memMainRe = regexp.MustCompile(`\[MessageProcessor\.swift:\d+ drainNextBatch\(\)\]: .*\(memoryUsage: (\d+)`)
	// NSEEnvironment.swift at the extension's start: "pid: N, memoryUsage: N"
	memNSERe = regexp.MustCompile(`\[NSEEnvironment\.swift:\d+ [^\]]*\]: pid: \d+, memoryUsage: (\d+)`)
)

// processName is how the Device tab names a process of a joined report.
func processName(p string) string {
	switch p {
	case "NSE":
		return "notifications"
	case "SAE":
		return "share extension"
	}
	return "main app"
}

// Bytes says a size the way Apple's own screens do: decimal units, one
// decimal place from KB up.
func Bytes(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10) + " B"
	case n < 1000*1000:
		return strconv.FormatFloat(float64(n)/1e3, 'f', 1, 64) + " KB"
	case n < 1000*1000*1000:
		return strconv.FormatFloat(float64(n)/1e6, 'f', 1, 64) + " MB"
	}
	return strconv.FormatFloat(float64(n)/1e9, 'f', 1, 64) + " GB"
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// ModelName is the name Apple sells a device under, from the machine
// identifier a launch block's Device Model carries ("iPhone18,1"), or ""
// for one the table does not know — the tab then shows the identifier as
// the log wrote it. The table covers the iPhones from the iPhone 11 on
// (EveryMac's identifier list, checked 2026-09-30); older and newer ones
// are added as reports from them arrive.
func ModelName(machine string) string { return appleModels[machine] }

var appleModels = map[string]string{
	"iPhone12,1": "iPhone 11",
	"iPhone12,3": "iPhone 11 Pro",
	"iPhone12,5": "iPhone 11 Pro Max",
	"iPhone12,8": "iPhone SE (2nd generation)",
	"iPhone13,1": "iPhone 12 mini",
	"iPhone13,2": "iPhone 12",
	"iPhone13,3": "iPhone 12 Pro",
	"iPhone13,4": "iPhone 12 Pro Max",
	"iPhone14,2": "iPhone 13 Pro",
	"iPhone14,3": "iPhone 13 Pro Max",
	"iPhone14,4": "iPhone 13 mini",
	"iPhone14,5": "iPhone 13",
	"iPhone14,6": "iPhone SE (3rd generation)",
	"iPhone14,7": "iPhone 14",
	"iPhone14,8": "iPhone 14 Plus",
	"iPhone15,2": "iPhone 14 Pro",
	"iPhone15,3": "iPhone 14 Pro Max",
	"iPhone15,4": "iPhone 15",
	"iPhone15,5": "iPhone 15 Plus",
	"iPhone16,1": "iPhone 15 Pro",
	"iPhone16,2": "iPhone 15 Pro Max",
	"iPhone17,1": "iPhone 16 Pro",
	"iPhone17,2": "iPhone 16 Pro Max",
	"iPhone17,3": "iPhone 16",
	"iPhone17,4": "iPhone 16 Plus",
	"iPhone17,5": "iPhone 16e",
	"iPhone18,1": "iPhone 17 Pro",
	"iPhone18,2": "iPhone 17 Pro Max",
	"iPhone18,3": "iPhone 17",
	"iPhone18,4": "iPhone Air",
	"iPhone18,5": "iPhone 17e",
}
