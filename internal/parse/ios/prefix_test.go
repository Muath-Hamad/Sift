package ios

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// prefixOf runs the splitter into a prefixState and returns the Report.
func prefixOf(t *testing.T, input []byte) *parse.Report {
	t.Helper()
	st := &prefixState{rep: &parse.Report{Platform: parse.IOS}}
	if _, err := split(bytes.NewReader(input), splitEvents{Section: st.section}); err != nil {
		t.Fatal(err)
	}
	return st.rep
}

func mockReport(t *testing.T) *parse.Report {
	t.Helper()
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	return prefixOf(t, raw)
}

func byKV(kv []parse.KV, section, key string) string {
	for _, r := range kv {
		if r.Section == section && r.Key == key {
			return r.Value
		}
	}
	return ""
}

func countKV(kv []parse.KV, section string) int {
	n := 0
	for _, r := range kv {
		if r.Section == section {
			n++
		}
	}
	return n
}

// TestLaunchBlockFields is the 2i.2 acceptance on the oracle: the exact
// denormalized columns, so the submissions list and analysis pages need
// no iOS branch (anatomy §7 mapping table).
func TestLaunchBlockFields(t *testing.T) {
	rep := mockReport(t)
	f := rep.Fields
	want := parse.Fields{
		Manufacturer:   "Apple",
		Model:          "iPhone18,1",
		Product:        "V53AP",
		OSVersion:      "26.6.1",
		OSBuild:        "23G83",
		AppVersion:     "5.21.27",
		AppVersionCode: 2,
		Locale:         "en_SA@calendar=gregorian",
	}
	if f != want {
		t.Errorf("fields = %+v\n           want %+v", f, want)
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("the mock should parse without warnings, got %+v", rep.Warnings)
	}
}

// TestLaunchBlockKV: every row of the block is a kv row under LAUNCH, in
// file order, including the ones that have no column.
func TestLaunchBlockKV(t *testing.T) {
	rep := mockReport(t)
	if len(rep.Sections) != 1 || rep.Sections[0].Title != "LAUNCH" || rep.Sections[0].Ordinal != 0 {
		t.Fatalf("sections = %+v", rep.Sections)
	}
	if n := countKV(rep.KV, "LAUNCH"); n != 16 {
		t.Errorf("LAUNCH kv rows = %d, want 16", n)
	}
	for k, v := range map[string]string{
		"firstAppVersion":                  "5.21.11",
		"lastAppVersion":                   "5.21.27",
		"currentAppReleaseVersion":         "5.21.27",
		"currentAppBuildVersion":           "2",
		"currentAppVersion4":               "5_21_27_2",
		"lastCompletedLaunchSAEAppVersion": "5.21.26",
		"iOS Version":                      "26.6.1 (23G83)",
		"Country Code":                     "SA",
		"Language Code":                    "en",
		"Device Model":                     "iPhone (iPhone18,1; V53AP)",
		"Build XCode Version":              "2600.2660",
		"Build Date/Time":                  "Wed Aug 19 12:48:03 UTC 2026",
	} {
		if got := byKV(rep.KV, "LAUNCH", k); got != v {
			t.Errorf("kv %q = %q, want %q", k, got, v)
		}
	}
	if rep.KV[0].Key != "firstAppVersion" || rep.KV[15].Key != "Build Date/Time" {
		t.Errorf("kv order: first %q, last %q", rep.KV[0].Key, rep.KV[15].Key)
	}
}

// TestMalformedRowWarnsAndContinues: one bad row in the block yields one
// warning naming the file line, and the rest of the block still fills the
// fields.
func TestMalformedRowWarnsAndContinues(t *testing.T) {
	input := "2026/09/05 13:26:53:670  💛 [AppVersion.m:108 -[AppVersion startupLogging]]: firstAppVersion: 5.21.11\n" +
		"2026/09/05 13:26:53:670  💛 [AppVersion.m:110 -[AppVersion startupLogging]]: this row has no separator\n" +
		"2026/09/05 13:26:53:670  💛 [AppVersion.m:123 -[AppVersion startupLogging]]: iOS Version: 26.6.1 (23G83)\n" +
		"2026/09/05 13:26:53:670  💛 [AppVersion.m:138 -[AppVersion startupLogging]]: Device Model: iPhone (iPhone18,1; V53AP)\n" +
		"2026/09/05 13:26:53:671  💛 [Other.swift:1 f()]: not part of the block\n"
	rep := prefixOf(t, []byte(input))
	if len(rep.Warnings) != 1 {
		t.Fatalf("warnings = %+v, want exactly one", rep.Warnings)
	}
	if w := rep.Warnings[0]; w.Section != "LAUNCH" || w.Line != 2 || !strings.Contains(w.Reason, "key: value") {
		t.Errorf("warning = %+v (want LAUNCH line 2)", w)
	}
	if rep.Fields.OSVersion != "26.6.1" || rep.Fields.OSBuild != "23G83" || rep.Fields.Model != "iPhone18,1" || rep.Fields.Manufacturer != "Apple" {
		t.Errorf("the rest of the block did not parse: %+v", rep.Fields)
	}
	if countKV(rep.KV, "LAUNCH") != 3 {
		t.Errorf("kv rows = %d, want 3 (the bad row is skipped)", countKV(rep.KV, "LAUNCH"))
	}
}

// TestLaterLaunchesKeepTheirOwnRowsButNotTheColumns: the second block goes
// to kv under LAUNCH 2; the columns come from the first block only.
func TestLaterLaunchesKeepTheirOwnRowsButNotTheColumns(t *testing.T) {
	first := "2026/09/05 13:26:53:670  💛 [AppVersion.m:110 -[AppVersion startupLogging]]: currentAppReleaseVersion: 5.21.26\n" +
		"2026/09/05 13:26:53:670  💛 [AppVersion.m:123 -[AppVersion startupLogging]]: iOS Version: 26.6 (23G71)\n"
	second := "2026/09/06 09:00:00:000  💛 [AppVersion.m:110 -[AppVersion startupLogging]]: currentAppReleaseVersion: 5.21.27\n" +
		"2026/09/06 09:00:00:000  💛 [AppVersion.m:123 -[AppVersion startupLogging]]: iOS Version: 26.6.1 (23G83)\n"
	rep := prefixOf(t, []byte(first+"2026/09/05 13:26:54:000  💛 [Other.swift:1 f()]: between\n"+second))
	if len(rep.Sections) != 2 || rep.Sections[1].Title != "LAUNCH 2" {
		t.Fatalf("sections = %+v", rep.Sections)
	}
	if rep.Fields.AppVersion != "5.21.26" || rep.Fields.OSVersion != "26.6" {
		t.Errorf("columns must come from the first block: %+v", rep.Fields)
	}
	if byKV(rep.KV, "LAUNCH 2", "currentAppReleaseVersion") != "5.21.27" || byKV(rep.KV, "LAUNCH 2", "iOS Version") != "26.6.1 (23G83)" {
		t.Errorf("second block rows missing: %+v", rep.KV)
	}
}

// TestValueShapes pins the two value grammars the columns are cut from.
func TestValueShapes(t *testing.T) {
	line := func(k, v string) string {
		return "2026/09/05 13:26:53:670  💛 [AppVersion.m:1 -[AppVersion startupLogging]]: " + k + ": " + v + "\n"
	}
	// iOS Version without a build, Device Model in an unexpected shape
	rep := prefixOf(t, []byte(line("iOS Version", "17.5")+line("Device Model", "iPad")+line("currentAppBuildVersion", "x")))
	if rep.Fields.OSVersion != "17.5" || rep.Fields.OSBuild != "" {
		t.Errorf("iOS Version without build: %+v", rep.Fields)
	}
	if rep.Fields.Model != "iPad" || rep.Fields.Product != "" || rep.Fields.Manufacturer != "Apple" {
		t.Errorf("odd Device Model should land whole in model: %+v", rep.Fields)
	}
	if rep.Fields.AppVersionCode != 0 || len(rep.Warnings) != 2 {
		t.Errorf("code %d warnings %+v; want 0 and two warnings (model shape, build number)", rep.Fields.AppVersionCode, rep.Warnings)
	}
	// an unknown section title is raw only
	st := &prefixState{rep: &parse.Report{}}
	if err := st.section("SOMETHING ELSE", 1, "a: b"); err != nil {
		t.Fatal(err)
	}
	if len(st.rep.Sections) != 1 || len(st.rep.KV) != 0 || len(st.rep.Warnings) != 0 {
		t.Errorf("unknown title must be raw only: %+v %+v %+v", st.rep.Sections, st.rep.KV, st.rep.Warnings)
	}
}
