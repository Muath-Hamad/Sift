package android

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// parseMock runs the full parser over the mock and collects entries.
func parseMock(t *testing.T) (*parse.Report, []*parse.Entry) {
	t.Helper()
	f, err := os.Open(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return parseInput(t, f)
}

func parseInput(t *testing.T, r interface{ Read([]byte) (int, error) }) (*parse.Report, []*parse.Entry) {
	t.Helper()
	var entries []*parse.Entry
	rep, err := NewParser(Options{}).Parse(r, parse.EntryFunc(func(e *parse.Entry) error {
		entries = append(entries, e)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return rep, entries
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

// ---- 2.4 ----

// The oracle is the owner's real export from a fork of 5.24.7 (task 2.12,
// docs/reference/signal-debuglog-anatomy.md): a Samsung on Android 13,
// the App line with a two-word label and a four-part version, no TRACE
// section, and empty JOBS and FEATURE FLAGS groups. The rows those two
// sections can carry are pinned on the synthetic fixture below.
func TestPrefixSysinfo(t *testing.T) {
	rep, _ := parseMock(t)
	f := rep.Fields
	if f.AppVersion != "5.24.7.40" || f.AppVersionCode != 9309 {
		t.Errorf("App → %q / %d, want 5.24.7.40 / 9309", f.AppVersion, f.AppVersionCode)
	}
	if f.SysinfoTime != 1729677928403 || f.Manufacturer != "samsung" || f.Model != "SM-G988B" || f.Product != "z3sxxx" {
		t.Errorf("sysinfo fields: %+v", f)
	}
	if f.OSVersion != "13" || f.OSBuild != "G988BXXSLHXG1, TP1A.220624.014.G988BXXSLHXG1" {
		t.Errorf("Android → os_version %q os_build %q", f.OSVersion, f.OSBuild)
	}
	if f.BuildVariant != "unsetProdRelease" || f.Locale != "en_US" || f.DaysInstalled != 265 || f.FirstVersion != 9302 || f.Package != "com.example.app" {
		t.Errorf("variant/locale/days/first/package: %+v", f)
	}
	if f.TraceURL != "" {
		t.Errorf("trace_url = %q, want none: the fork writes no TRACE section", f.TraceURL)
	}
	if n := countKV(rep.KV, "SYSINFO"); n != 26 {
		t.Errorf("SYSINFO kv rows = %d, want 26", n)
	}
	if v := byKV(rep.KV, "SYSINFO", "MemInfo"); v != "availMem: 5541 mb, totalMem: 10901 mb, threshold: 216 mb, lowMemory: false" {
		t.Errorf("a value containing colons must keep them: %q", v)
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("the mock should parse without warnings, got %+v", rep.Warnings)
	}
}

func TestPrefixJobsMetricsThreadsPower(t *testing.T) {
	rep, _ := parseMock(t)
	// every JOBS group is "None" in the real export
	if len(rep.Jobs) != 0 || len(rep.Constraints) != 0 || len(rep.Dependencies) != 0 {
		t.Fatalf("JOBS → %d jobs, %d constraints, %d deps; want none", len(rep.Jobs), len(rep.Constraints), len(rep.Dependencies))
	}

	events, splits := 0, 0
	for _, m := range rep.Metrics {
		if m.Split == "" {
			events++
		} else {
			splits++
		}
	}
	if events != 3 || splits != 10 {
		t.Errorf("LOCAL METRICS → %d events, %d splits; want 3, 10", events, splits)
	}
	if m := rep.Metrics[0]; m.Event != "cold-start-other" || m.Count != 2 || m.P50 != 143 || m.P90 != 143 || m.P99 != 143 {
		t.Errorf("metric 0 = %+v", m)
	}
	if m := rep.Metrics[1]; m.Split != "application-create" || m.P50 != 115 || m.P99 != 115 || m.Count != 0 {
		t.Errorf("metric 1 = %+v", m)
	}
	if m := rep.Metrics[4]; m.Event != "conversation-open" || m.Count != 6 || m.P50 != 164 || m.P90 != 194 {
		t.Errorf("metric 4 = %+v", m)
	}

	if len(rep.Threads) != 94 || rep.Threads[0].ID != 2 || rep.Threads[0].Name != "main" || rep.Threads[1].ID != 9330 || rep.Threads[1].Name != "Signal Catcher" || rep.Threads[93].ID != 9526 || rep.Threads[93].Name != "signal-unbounded-2" {
		t.Errorf("THREADS → %d rows: %+v", len(rep.Threads), rep.Threads)
	}

	if len(rep.PowerHistory) != 1 {
		t.Fatalf("POWER → %d history rows, want 1", len(rep.PowerHistory))
	}
	// "Wed Oct 23 13:02:29 GMT+03:00 2024" is 2024-10-23T10:02:29Z
	if rep.PowerHistory[0].At != 1729677749000 || rep.PowerHistory[0].Event != "Bucket Change: Active" {
		t.Errorf("power 0 = %+v, want At 1729677749000", rep.PowerHistory[0])
	}
	if v := byKV(rep.KV, "POWER", "Lowest bucket"); v != "Active" {
		t.Errorf("POWER kv = %q", v)
	}
}

// TestPrefixJobsFlagsAndPowerOnSyntheticRows pins the JOBS, FEATURE FLAGS
// and POWER rows the real export leaves empty. The fixture is the oracle's
// prefix with those three sections filled from the 5.24.7 grammar (the
// 2021 mock's bodies, POWER rezoned to the log's GMT+03:00), then a few
// lines of each stream.
func TestPrefixJobsFlagsAndPowerOnSyntheticRows(t *testing.T) {
	f, err := os.Open(syntheticRowsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rep, _ := parseInput(t, f)
	if len(rep.Warnings) != 0 {
		t.Errorf("the fixture should parse without warnings, got %+v", rep.Warnings)
	}
	if len(rep.Jobs) != 3 || len(rep.Constraints) != 2 || len(rep.Dependencies) != 0 {
		t.Fatalf("JOBS → %d jobs, %d constraints, %d deps; want 3, 2, 0", len(rep.Jobs), len(rep.Constraints), len(rep.Dependencies))
	}
	j := rep.Jobs[1]
	if j.ID != "JOB::b8e2c4d6-1a3f-4b5c-9d7e-2f4a6b8c0d1e" || j.FactoryKey != "AttachmentDownloadJob" || j.RunAttempt != 1 || j.MaxAttempts != -1 || j.Lifespan != 86400000 || j.NextRun != 1633456762456 || j.IsRunning || j.MemoryOnly {
		t.Errorf("job 1 = %+v", j)
	}
	if rep.Jobs[0].IsRunning != true || rep.Jobs[2].MemoryOnly != true || rep.Jobs[2].MaxAttempts != 3 {
		t.Errorf("jobs 0/2 booleans wrong: %+v %+v", rep.Jobs[0], rep.Jobs[2])
	}
	if c := rep.Constraints[1]; c.JobID != "JOB::c9f3d5e7-2b4a-4c6d-8e9f-3a5b7c9d1e2f" || c.FactoryKey != "NetworkConstraint" || !c.MemoryOnly {
		t.Errorf("constraint 1 = %+v", c)
	}

	for _, sub := range []string{"Memory", "Current Disk", "Pending Disk"} {
		if n := countKV(rep.KV, "FEATURE FLAGS/"+sub); n != 12 {
			t.Errorf("FEATURE FLAGS/%s rows = %d, want 12", sub, n)
		}
	}
	if n := countKV(rep.KV, "FEATURE FLAGS/Forced"); n != 0 {
		t.Errorf("FEATURE FLAGS/Forced (None) rows = %d", n)
	}
	if v := byKV(rep.KV, "FEATURE FLAGS/Pending Disk", "android.groupCallRinging"); v != "true" {
		t.Errorf("pending disk value = %q", v)
	}

	if len(rep.PowerHistory) != 4 {
		t.Fatalf("POWER → %d history rows, want 4", len(rep.PowerHistory))
	}
	// Date.toString() rows are read as wall time in the log's offset:
	// "Sun Oct 03 22:14:07 GMT+03:00 2021" is 2021-10-03T19:14:07Z
	if rep.PowerHistory[0].At != 1633288447000 || rep.PowerHistory[0].Event != "Bucket Change: Working Set" {
		t.Errorf("power 0 = %+v, want At 1633288447000", rep.PowerHistory[0])
	}
	// "Tue Oct 05 08:11:26 GMT+03:00 2021" is 2021-10-05T05:11:26Z
	if rep.PowerHistory[3].At != 1633410686000 || rep.PowerHistory[3].Event != "Bucket Change: Active" {
		t.Errorf("power 3 = %+v, want At 1633410686000", rep.PowerHistory[3])
	}
	if v := byKV(rep.KV, "POWER", "Lowest bucket"); v != "Working Set" {
		t.Errorf("POWER kv = %q", v)
	}
	if rep.LineCount != 524 || rep.EntryCount != 14 || len(rep.Threads) != 94 {
		t.Errorf("fixture counts = %d lines, %d entries, %d threads; want 524, 14, 94", rep.LineCount, rep.EntryCount, len(rep.Threads))
	}
}

func TestPrefixSubsectionsAndFlags(t *testing.T) {
	rep, _ := parseMock(t)
	if n := countKV(rep.KV, "CAPABILITIES/Local"); n != 5 {
		t.Errorf("CAPABILITIES/Local rows = %d", n)
	}
	if v := byKV(rep.KV, "CAPABILITIES/Global", "Sender Key"); v != "SUPPORTED" {
		t.Errorf("CAPABILITIES/Global Sender Key = %q", v)
	}
	// every FEATURE FLAGS group is empty in the real export: no rows, no warnings
	for _, sub := range []string{"Memory", "Current Disk", "Pending Disk", "Forced"} {
		if n := countKV(rep.KV, "FEATURE FLAGS/"+sub); n != 0 {
			t.Errorf("FEATURE FLAGS/%s rows = %d, want none", sub, n)
		}
	}
	if n := countKV(rep.KV, "NOTIFICATIONS"); n != 6 {
		t.Errorf("NOTIFICATIONS header rows = %d, want 6", n)
	}
	if v := byKV(rep.KV, "NOTIFICATIONS/messages_1", "importance"); v != "HIGH (4)" {
		t.Errorf("channel row = %q", v)
	}
	if n := countKV(rep.KV, "PERMISSIONS"); n != 70 {
		t.Errorf("PERMISSIONS rows = %d, want 70", n)
	}
	if v := byKV(rep.KV, "PERMISSIONS", "android.permission.READ_SMS"); v != "NO" {
		t.Errorf("READ_SMS = %q", v)
	}
	if n := countKV(rep.KV, "PIN STATE"); n != 11 {
		t.Errorf("PIN STATE rows = %d", n)
	}
	if n := countKV(rep.KV, "CONSTRAINTS"); n != 8 {
		t.Errorf("CONSTRAINTS rows = %d", n)
	}
	if n := countKV(rep.KV, "KEY PREFERENCES"); n != 12 {
		t.Errorf("KEY PREFERENCES rows = %d", n)
	}
	for _, f := range rep.Flags {
		if f == "blocked_threads_present" || f == "logcat_missing" || f == "time_unresolved" {
			t.Errorf("unexpected flag %q on the mock", f)
		}
	}
	if len(rep.Sections) != 13 || rep.Sections[12].Title != "BLOCKED THREADS" || rep.Sections[12].Body != "None" {
		t.Errorf("raw sections = %d, last = %+v", len(rep.Sections), rep.Sections[len(rep.Sections)-1])
	}
}

func TestMalformedSysinfoLineWarnsAndContinues(t *testing.T) {
	input := "===== SYSINFO =====\nTime          : 1633456789012\nthis line has no separator\nModel         : Pixel 4a\nApp           : Signal 5.24.7 (927, 92702) (0bc2d68f6)\n\n\n\n===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:19:40.455 EDT I A: b\n"
	rep, _ := parseInput(t, strings.NewReader(input))
	if len(rep.Warnings) != 1 {
		t.Fatalf("warnings = %+v, want exactly one", rep.Warnings)
	}
	w := rep.Warnings[0]
	if w.Section != "SYSINFO" || w.Line != 3 || !strings.Contains(w.Reason, "key: value") {
		t.Errorf("warning = %+v (want SYSINFO line 3)", w)
	}
	if rep.Fields.Model != "Pixel 4a" || rep.Fields.AppVersion != "5.24.7" {
		t.Error("the rest of SYSINFO did not parse after the bad line")
	}
}

func TestUnknownSectionIsRawOnly(t *testing.T) {
	input := "===== SYSINFO =====\nTime : 1633456789012\n\n\n\n===== NEW THING =====\nwhatever: this is\nnot: parsed\n\n\n\n===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:19:40.455 EDT I A: b\n"
	rep, _ := parseInput(t, strings.NewReader(input))
	if len(rep.Sections) != 2 || rep.Sections[1].Title != "NEW THING" || rep.Sections[1].Body != "whatever: this is\nnot: parsed" {
		t.Errorf("sections = %+v", rep.Sections)
	}
	if countKV(rep.KV, "NEW THING") != 0 || len(rep.Warnings) != 0 {
		t.Errorf("unknown section produced kv rows or warnings: %d, %+v", countKV(rep.KV, "NEW THING"), rep.Warnings)
	}
}

func TestBlockedThreadsAndLogcatFlags(t *testing.T) {
	input := "===== SYSINFO =====\nTime : 1633456789012\n\n\n\n===== BLOCKED THREADS =====\n-- [25] SignalExecutors.BOUNDED-2 (BLOCKED)\n\tat foo.Bar(Bar.java:1)\n\n\n\n===== LOGCAT =====\nFailed to retrieve\n\n\n\n===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:19:40.455 EDT I A: b\n"
	rep, _ := parseInput(t, strings.NewReader(input))
	want := map[string]bool{"blocked_threads_present": true, "logcat_missing": true}
	for _, f := range rep.Flags {
		delete(want, f)
	}
	if len(want) != 0 {
		t.Errorf("missing flags %v (got %v)", want, rep.Flags)
	}
	input = "===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:19:40.455 EDT I A: b\n"
	rep, _ = parseInput(t, strings.NewReader(input))
	if len(rep.Flags) != 2 || rep.Flags[0] != "time_unresolved" || rep.Flags[1] != "logcat_missing" {
		t.Errorf("no SYSINFO, no LOGCAT → flags %v, want [time_unresolved logcat_missing]", rep.Flags)
	}
}

func TestNoLoggerSectionIsAnError(t *testing.T) {
	_, err := NewParser(Options{}).Parse(strings.NewReader("===== SYSINFO =====\nTime : 1\n"), parse.EntryFunc(func(*parse.Entry) error { return nil }))
	if err == nil || err.Error() != "The log has no LOGGER section." {
		t.Errorf("err = %v", err)
	}
}

// ---- 2.6 ----

func loggerEntries(entries []*parse.Entry) []*parse.Entry {
	var out []*parse.Entry
	for _, e := range entries {
		if e.Section == parse.SectionLogger {
			out = append(out, e)
		}
	}
	return out
}

// TestFoldMockException: the oracle's three stack traces (lines 833, 924
// and 970) each fold into one entry; the W one at 924 is a job's failing
// exception logged under a ProGuard-shortened tag ("p"), its frames end
// at JobRunner.run, and the blank "p:" line the app logs after a trace
// stays a one-line entry of its own, before the JobRunner "Job failed".
func TestFoldMockException(t *testing.T) {
	_, entries := parseMock(t)
	lg := loggerEntries(entries)
	if len(lg) != 340 {
		t.Fatalf("logger entries = %d, want 340 (400 lines; stacks and continuations fold)", len(lg))
	}
	var exc, next, after *parse.Entry
	stacks := 0
	for i, e := range lg {
		if e.HasStack {
			stacks++
		}
		if strings.HasPrefix(e.Msg, "[JOB::c0d2429f") && strings.Contains(e.Msg, "Encountered a failing exception") {
			exc = e
			if i+2 < len(lg) {
				next, after = lg[i+1], lg[i+2]
			}
		}
	}
	if stacks != 3 {
		t.Errorf("entries with a stack = %d, want 3", stacks)
	}
	if exc == nil {
		t.Fatal("exception entry not found")
	}
	if exc.LineStart() != 924 || exc.LineCount() != 10 || !exc.HasStack || exc.Level != parse.LevelW || exc.Thread != "9362" || exc.Tag != "p" {
		t.Errorf("exception entry = start %d count %d stack %v level %s thr %q tag %q", exc.LineStart(), exc.LineCount(), exc.HasStack, exc.Level, exc.Thread, exc.Tag)
	}
	wantChain := []string{"org.whispersystems.signalservice.api.push.exceptions.NonSuccessfulResponseCodeException"}
	if strings.Join(exc.ExceptionChain, ",") != strings.Join(wantChain, ",") {
		t.Errorf("exception_chain = %v, want %v", exc.ExceptionChain, wantChain)
	}
	if exc.TopAppFrame != "org.thoughtcrime.securesms.jobmanager.JobRunner.run" {
		t.Errorf("top_app_frame = %q", exc.TopAppFrame)
	}
	if next == nil || next.Tag != "p" || next.LineStart() != 934 || next.LineCount() != 1 || next.HasStack || next.Msg != "" {
		t.Errorf("the empty line after the trace must be its own entry, got %+v", next)
	}
	if after == nil || after.Tag != "JobRunner" || after.LineStart() != 935 || after.LineCount() != 1 || !strings.Contains(after.Msg, "Job failed") {
		t.Errorf("the JobRunner line must be its own entry, got %+v", after)
	}
	// the two I-level traces are the same RateLimitException on one job
	for _, e := range lg {
		if e.HasStack && e.Level == parse.LevelI {
			if e.LineCount() != 13 || e.Thread != "9361" || len(e.ExceptionChain) != 1 || !strings.HasSuffix(e.ExceptionChain[0], ".RateLimitException") || !strings.HasPrefix(e.Msg, "[JOB::f61e01df") {
				t.Errorf("I trace at %d = count %d thr %q chain %v msg %.40q", e.LineStart(), e.LineCount(), e.Thread, e.ExceptionChain, e.Msg)
			}
		}
	}

	// W entries after folding
	w := 0
	for _, e := range lg {
		if e.Level == parse.LevelW {
			w++
		}
	}
	if w != 24 {
		t.Errorf("W entries = %d, want 24", w)
	}
}

func TestFoldBackToBackExceptionsAreTwoEntries(t *testing.T) {
	input := "===== LOGGER =====\n" +
		"[5.24.7] [25   ] 2021-10-05 13:12:44.517 EDT W T: java.io.IOException: first\n" +
		"[5.24.7] [25   ] 2021-10-05 13:12:44.518 EDT W T: \tat a.b.C(C.java:1)\n" +
		"[5.24.7] [25   ] 2021-10-05 13:12:44.518 EDT W T: \tat org.thoughtcrime.securesms.X.y(X.java:2)\n" +
		"[5.24.7] [25   ] 2021-10-05 13:12:44.519 EDT W T: java.lang.IllegalStateException: second\n" +
		"[5.24.7] [25   ] 2021-10-05 13:12:44.519 EDT W T: \tat a.b.D(D.java:3)\n" +
		"[5.24.7] [25   ] 2021-10-05 13:12:44.520 EDT W T: Caused by: java.lang.NullPointerException\n" +
		"[5.24.7] [25   ] 2021-10-05 13:12:44.520 EDT W T: \t... 3 more\n"
	_, entries := parseInput(t, strings.NewReader(input))
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	a, b := entries[0], entries[1]
	if a.LineCount() != 3 || !a.HasStack || a.TopAppFrame != "org.thoughtcrime.securesms.X.y" || strings.Join(a.ExceptionChain, ",") != "java.io.IOException" {
		t.Errorf("first = lines %d stack %v top %q chain %v", a.LineCount(), a.HasStack, a.TopAppFrame, a.ExceptionChain)
	}
	if b.LineCount() != 4 || !b.HasStack || strings.Join(b.ExceptionChain, ",") != "java.lang.IllegalStateException,java.lang.NullPointerException" {
		t.Errorf("second = lines %d stack %v chain %v", b.LineCount(), b.HasStack, b.ExceptionChain)
	}
}

func TestFoldRespectsThreadTagAndWindow(t *testing.T) {
	input := "===== LOGGER =====\n" +
		"[5.24.7] [25   ] 2021-10-05 13:12:44.517 EDT W T: prose\n" +
		"[5.24.7] [26   ] 2021-10-05 13:12:44.518 EDT W T: \tat other.thread(X.java:1)\n" + // different thread
		"[5.24.7] [25   ] 2021-10-05 13:12:44.518 EDT W U: \tat other.tag(X.java:1)\n" + // different tag
		"[5.24.7] [25   ] 2021-10-05 13:12:47.000 EDT W T: \tat too.late(X.java:1)\n" + // > 2 s after the prose entry
		"not a log line at all\n"
	_, entries := parseInput(t, strings.NewReader(input))
	if len(entries) != 4 {
		t.Fatalf("entries = %d, want 4 (prose, then three separate frame entries; the raw line folds into the last)", len(entries))
	}
	if entries[3].LineCount() != 2 {
		t.Errorf("a non-matching line must fold into the previous entry; got %d lines", entries[3].LineCount())
	}
}

func TestFoldLogcatMarkersAndContinuations(t *testing.T) {
	_, entries := parseMock(t)
	var lc []*parse.Entry
	for _, e := range entries {
		if e.Section == parse.SectionLogcat {
			lc = append(lc, e)
		}
	}
	if len(lc) != 200 {
		t.Fatalf("logcat entries = %d, want 200 (every line carries the threadtime head, 56 with a scrubbed tag)", len(lc))
	}
	scrubbed := 0
	for _, e := range lc {
		if e.Tag == "V...@..." {
			scrubbed++
		}
	}
	if scrubbed != 56 {
		t.Errorf("entries under the scrubbed ViewRootImpl tag = %d, want 56", scrubbed)
	}
	// 58 lines carry the scrubbed tag (anatomy §4, recounted 2026-09-19):
	// the other 2 keep a ": " in the message and the ordinary grammar
	// takes the text before it as their tag
	var relayout []int
	for _, e := range lc {
		if strings.HasPrefix(e.Tag, "V...@...") && e.Tag != "V...@..." {
			relayout = append(relayout, e.LineStart())
			if e.Tag != "V...@... Relayout returned" || !strings.HasPrefix(e.Msg, "old=(0,0,1080,2400)") {
				t.Errorf("scrubbed-tag line with a colon = tag %q msg %q", e.Tag, e.Msg)
			}
		}
	}
	if len(relayout) != 2 || relayout[0] != 553 || relayout[1] != 638 {
		t.Errorf("scrubbed-tag lines the ordinary grammar takes = %v, want [553 638]", relayout)
	}
	if lc[0].Level != parse.LevelMarker || lc[0].Msg != "--------- beginning of main" || lc[0].LineStart() != 465 {
		t.Errorf("first logcat entry = %+v", lc[0])
	}
	if lc[1].Thread != "6572 6572" || lc[1].Tag != "com.example.app" || lc[1].Level != parse.LevelI || lc[1].Msg != "Using CollectorTypeCC GC." {
		t.Errorf("logcat entry 1 = %+v", lc[1])
	}
	markers := 0
	for _, e := range lc {
		if e.Level == parse.LevelMarker {
			markers++
		}
	}
	if markers != 2 {
		t.Errorf("logcat markers = %d, want 2 (main and system)", markers)
	}
	input := "===== SYSINFO =====\nTime : 1633456789012\n\n\n\n===== LOGCAT =====\n10-05 13:18:02.230 12345 12345 F DEBUG   : *** *** ***\nBuild fingerprint: 'x'\npid: 1, tid: 2\n\n\n\n===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:19:40.455 EDT I A: b\n"
	_, entries = parseInput(t, strings.NewReader(input))
	if len(entries) != 2 || entries[0].LineCount() != 3 || !entries[0].Fatal || entries[0].Level != parse.LevelE {
		t.Errorf("native crash dump should fold into the F line: %+v", entries[0])
	}
}

func TestFoldBodyStartingWithContinuation(t *testing.T) {
	input := "===== LOGGER =====\n\tat orphan.frame(X.java:1)\n[5.24.7] [main ] 2021-10-05 13:19:40.455 EDT I A: b\n"
	_, entries := parseInput(t, strings.NewReader(input))
	if len(entries) != 2 || entries[0].Level != parse.LevelV || entries[0].Msg != "\tat orphan.frame(X.java:1)" {
		t.Errorf("orphan continuation should become its own entry: %+v", entries[0])
	}
}

// ---- 2.7 ----

func TestTimeResolutionOnMock(t *testing.T) {
	rep, entries := parseMock(t)
	// the zone token is "GMT+03:00", which resolves on its own (§6.5)
	if rep.UTCOffsetMin != 180 {
		t.Errorf("utc_offset_min = %d, want 180 (GMT+03:00)", rep.UTCOffsetMin)
	}
	// first LOGGER line 13:02:28.702 +03:00 = 10:02:28.702Z; last 13:02:56.909 = 10:02:56.909Z
	if rep.ContentStart != 1729677748702 || rep.ContentEnd != 1729677776909 {
		t.Errorf("content span = %d – %d, want 1729677748702 – 1729677776909", rep.ContentStart, rep.ContentEnd)
	}
	var lgAt, lcAt int64
	for _, e := range entries {
		if e.Section == parse.SectionLogger && e.TS == "2024-10-23 13:02:28.723 GMT+03:00" {
			lgAt = resolve(e.TSMs, rep.UTCOffsetMin)
		}
		if e.Section == parse.SectionLogcat && e.TS == "10-23 13:02:28.723" {
			lcAt = resolve(e.TSMs, rep.UTCOffsetMin)
		}
	}
	if lgAt == 0 || lcAt == 0 || lgAt != lcAt || lgAt != 1729677748723 {
		t.Errorf("LOGCAT 10-23 13:02:28.723 (%d) must resolve to the same instant as LOGGER 2024-10-23 13:02:28.723 GMT+03:00 (%d), 1729677748723", lcAt, lgAt)
	}
	if rep.LineCount != 1068 || rep.EntryCount != 540 {
		t.Errorf("counts = %d lines, %d entries; want 1068 and 540 (340 LOGGER + 200 LOGCAT)", rep.LineCount, rep.EntryCount)
	}
}

func TestTimeFallbacks(t *testing.T) {
	// no SYSINFO Time, zone GMT+05:30 → +330
	input := "===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:19:40.455 GMT+05:30 I A: b\n"
	rep, _ := parseInput(t, strings.NewReader(input))
	if rep.UTCOffsetMin != 330 {
		t.Errorf("GMT+05:30 → %d, want 330", rep.UTCOffsetMin)
	}
	if rep.ContentStart != 1633436380455-330*60000+330*60000-330*60000 { // naive − 330 min
		naive, _ := naiveMs("2021-10-05 13:19:40.455 GMT+05:30")
		if rep.ContentStart != naive-330*60000 {
			t.Errorf("content_start = %d, want naive−330min = %d", rep.ContentStart, naive-330*60000)
		}
	}
	for _, f := range rep.Flags {
		if f == "time_unresolved" {
			t.Error("GMT+05:30 should resolve without the flag")
		}
	}

	// unknown abbreviation, no anchor → UTC + flag
	input = "===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:19:40.455 XYZ I A: b\n"
	rep, _ = parseInput(t, strings.NewReader(input))
	if rep.UTCOffsetMin != 0 || rep.Flags[0] != "time_unresolved" {
		t.Errorf("unknown zone → offset %d flags %v", rep.UTCOffsetMin, rep.Flags)
	}

	if got := resolveOffset(1633456789012, 1633442380455); got != -240 {
		t.Errorf("resolveOffset(mock) = %d", got)
	}
	if got := resolveOffset(1000*minute, 1000*minute+7*minute); got != 0 {
		t.Errorf("7 min should round to 0, got %d", got)
	}
	if got := resolveOffset(1000*minute, 1000*minute+8*minute); got != 15 {
		t.Errorf("8 min should round to 15, got %d", got)
	}
	for in, want := range map[string]int{"GMT+05:30": 330, "GMT-3": -180, "UTC+0530": 330, "UTC": 0, "GMT": 0} {
		if got, ok := abbrevOffset(in); !ok || got != want {
			t.Errorf("abbrevOffset(%q) = %d %v, want %d", in, got, ok, want)
		}
	}
	if _, ok := abbrevOffset("QQQ"); ok {
		t.Error("QQQ resolved")
	}
}

// TestAnchorOffsetIsBounded is n23: the SYSINFO anchor minus the last
// LOGGER line is only an offset when it is one a zone can have. A log that
// ended days before its export gave −1,114 days; now the zone token
// decides, and without one the time is unresolved.
func TestAnchorOffsetIsBounded(t *testing.T) {
	const logger = "[5.24.7] [main ] 2021-10-05 13:19:40.455 %s I A: b\n"
	anchor := func(zone string, days int) string {
		naive, _ := naiveMs("2021-10-05 13:19:40.455 GMT")
		return "========= SYSINFO =========\nTime          : " + strconv.FormatInt(naive+int64(days)*24*60*minute, 10) +
			"\n\n\n\n========= LOGGER ==========\n" + fmt.Sprintf(logger, zone)
	}
	cases := []struct {
		name       string
		input      string
		want       int
		unresolved bool
	}{
		{"real offset", anchor("XYZ", 0), 0, false},
		{"days away, no zone", anchor("XYZ", -1114), 0, true},
		{"days away, zone token", anchor("GMT+05:30", 3), 330, false},
	}
	for _, c := range cases {
		rep, _ := parseInput(t, strings.NewReader(c.input))
		unresolved := false
		for _, f := range rep.Flags {
			unresolved = unresolved || f == "time_unresolved"
		}
		if rep.UTCOffsetMin != c.want || unresolved != c.unresolved {
			t.Errorf("%s: offset %d unresolved %v, want %d %v", c.name, rep.UTCOffsetMin, unresolved, c.want, c.unresolved)
		}
	}
	if !plausibleOffset(14*60) || !plausibleOffset(-14*60) || plausibleOffset(14*60+15) {
		t.Error("the bound is not ±14 h")
	}
}

func TestLogcatYearRollover(t *testing.T) {
	// anchor Jan 2 2022; a logcat line dated 12-31 must fall in 2021
	anchor := int64(1641081600000) // 2022-01-02T00:00:00Z
	ms, ok := logcatNaiveMs("12-31", "23:59:59.000", anchor)
	if !ok || ms >= anchor {
		t.Errorf("12-31 with a Jan 2 anchor → %d, should be in the previous year", ms)
	}
	ms, _ = logcatNaiveMs("01-01", "12:00:00.000", anchor)
	if ms != 1641038400000 {
		t.Errorf("01-01 12:00 → %d, want 2022-01-01T12:00Z", ms)
	}
	if _, ok := logcatNaiveMs("01-01", "12:00:00.000", 0); ok {
		t.Error("no anchor must fail rather than guess a year")
	}
}
