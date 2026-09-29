package analyze

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/android"
	"github.com/Muath-Hamad/sift/internal/parse/ios"
	"github.com/Muath-Hamad/sift/internal/store"
)

const (
	mockPath     = "../../testdata/android/debuglog-mock-5.24.7.40.txt"
	iosMockPath  = "../../testdata/ios/debuglog-mock-5.21.27.txt"
	iosCrashPath = "../../testdata/ios/synthetic/uncaught-exception.txt"
)

// harness is the production wiring on a temp DATA_DIR: store, files,
// registry, pipeline with the analyzer hooked in, built-in rules seeded.
type harness struct {
	db   *store.DB
	pipe *ingest.Pipeline
	an   *Analyzer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	dir, err := files.New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := db.SeedRules(ctx, Builtins()); err != nil || n != len(Builtins()) {
		t.Fatalf("seed: n=%d err=%v", n, err)
	}
	if n, _ := db.SeedRules(ctx, Builtins()); n != 0 {
		t.Fatalf("seeding twice wrote %d rules", n)
	}
	reg := parse.NewRegistry()
	if err := android.Register(reg, android.Options{AppPrefix: "org.thoughtcrime.securesms"}); err != nil {
		t.Fatal(err)
	}
	if err := ios.Register(reg, ios.Options{AppPrefix: "App"}); err != nil {
		t.Fatal(err)
	}
	an := &Analyzer{DB: db, Files: dir, Registry: reg}
	pipe := ingest.New(db, dir, reg, 1, 64<<20, ingest.DefaultLimits)
	pipe.Analyzer = an
	cctx, cancel := context.WithCancel(ctx)
	if err := pipe.Start(cctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		pipe.Stop(sctx)
		db.Close()
	})
	return &harness{db: db, pipe: pipe, an: an}
}

// ingest feeds one log through the pipeline and waits for it to be ready.
func (h *harness) ingest(t *testing.T, name string, body []byte) *store.Submission {
	t.Helper()
	rc := h.pipe.Receive(context.Background(), name, bytes.NewReader(body))
	if rc.Err != nil {
		t.Fatalf("%s: %v", name, rc.Err)
	}
	if rc.Duplicate {
		t.Fatalf("%s: duplicate of %s", name, rc.DuplicateOf)
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		sub, err := h.db.GetSubmission(context.Background(), rc.ID)
		if err != nil {
			t.Fatal(err)
		}
		if sub.ParseStatus == "ready" {
			return sub
		}
		if sub.ParseStatus == "failed" {
			t.Fatalf("%s failed: %s", name, sub.ParseError)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never became ready", name)
	return nil
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func byKind(evs []store.Event) map[string][]store.Event {
	m := map[string][]store.Event{}
	for _, e := range evs {
		m[e.Kind] = append(m[e.Kind], e)
	}
	return m
}

func (h *harness) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := h.db.Reader().QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Distinct signatures the mock produces (5.2 acceptance: asserted exactly
// once computed). LOGGER: 400 body lines fold to 340 entries under 194
// signatures — job ids, durations and numbers are tokens, so the 28
// "Running job" lines are 14 signatures, one per obfuscated job tag and
// lifespan. LOGCAT: 200 entries under 105 signatures; 299 in all.
const (
	mockLoggerSignatures = 194
	mockAllSignatures    = 299
	mockLoggerEntries    = 340
)

// TestMockEvents is the 5.3 acceptance on the mock: three exceptions with
// a stack (the W one at line 924 medium, the two I-level RateLimit traces
// low), one "Job failed" rule event (low, line 935) and, since 10.1, the
// three jobs that outlived their lifespan (743, 749, 753) with the push
// registration failure each reports on its next line (744, 750, 754);
// zero crashes, worst medium. The LOGCAT stream also carries two E lines
// (the jdwp agent at 467, BiometricPromptCompat at 609), which §8.2's
// error rule reports. Twelve events in all.
func TestMockEvents(t *testing.T) {
	h := newHarness(t)
	sub := h.ingest(t, "mock.txt", readFile(t, mockPath))

	evs, _, err := h.db.EventsFor(context.Background(), sub.ID, store.AllEvents)
	if err != nil {
		t.Fatal(err)
	}
	k := byKind(evs)
	if len(k["crash"]) != 0 || len(k["anr"]) != 0 || len(k["blocked"]) != 0 {
		t.Errorf("unexpected crash-class events: %+v", evs)
	}
	if len(k["exception"]) != 3 {
		t.Fatalf("exception events = %d: %+v", len(k["exception"]), evs)
	}
	var exc store.Event
	for _, e := range k["exception"] {
		if e.Severity == "medium" {
			exc = e
		} else if e.Severity != "low" || (e.LineStart != 833 && e.LineStart != 970) {
			t.Errorf("unexpected exception event: %+v", e)
		}
	}
	if exc.LineStart != 924 || exc.LineEnd != 933 || exc.SignatureID == 0 || exc.RuleName != "Exception with stack" {
		t.Errorf("exception event = %+v", exc)
	}
	wantRules := map[int64][2]string{
		935: {"Job failed", "low"},
		743: {"Job lifespan exceeded", "low"}, 749: {"Job lifespan exceeded", "low"}, 753: {"Job lifespan exceeded", "low"},
		744: {"Push registration failed", "medium"}, 750: {"Push registration failed", "medium"}, 754: {"Push registration failed", "medium"},
	}
	if len(k["rule"]) != len(wantRules) {
		t.Errorf("rule events = %+v, want %d", k["rule"], len(wantRules))
	}
	for _, e := range k["rule"] {
		if w, ok := wantRules[e.LineStart]; !ok || e.RuleName != w[0] || e.Severity != w[1] {
			t.Errorf("rule event at line %d = %s/%s, want %v", e.LineStart, e.RuleName, e.Severity, w)
		}
	}
	// the churn rule is a threshold rule: two connections in this log are
	// not ten, so it stays quiet here
	for _, e := range evs {
		if e.RuleName == "WebSocket reconnect churn" {
			t.Errorf("the churn rule fired on two connections: %+v", e)
		}
	}
	if len(k["error"]) != 2 || k["error"][0].Section != 1 || k["error"][0].LineStart != 467 || k["error"][1].LineStart != 609 {
		t.Errorf("error events = %+v (want the two logcat E lines)", k["error"])
	}
	if sub.WorstSeverity != "medium" || sub.CrashCount != 0 || sub.ExceptionCount != 3 || sub.ErrorCount != 2 {
		t.Errorf("counters: worst=%q crash=%d exc=%d err=%d", sub.WorstSeverity, sub.CrashCount, sub.ExceptionCount, sub.ErrorCount)
	}
	// the event's timestamp is the resolved instant of line 924 (13:02:30.485 +03:00)
	if exc.TSMs != 1729677750485 {
		t.Errorf("exception ts_ms = %d, want 1729677750485", exc.TSMs)
	}

	// 5.2: signatures, occurrences, counts, FTS
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE section = 0`); n != mockLoggerSignatures {
		t.Errorf("LOGGER signatures = %d, want %d", n, mockLoggerSignatures)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures`); n != mockAllSignatures {
		t.Errorf("signatures = %d, want %d", n, mockAllSignatures)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE file_count != 1`); n != 0 {
		t.Errorf("%d signatures with file_count != 1 after one upload", n)
	}
	if n := h.count(t, `SELECT COALESCE(SUM(total_count),0) FROM signatures WHERE section = 0`); n != mockLoggerEntries {
		t.Errorf("sum of LOGGER total_count = %d, want the %d LOGGER entries", n, mockLoggerEntries)
	}
	if n := h.count(t, `SELECT COALESCE(SUM(total_count),0) FROM signatures`); int64(n) != sub.EntryCount {
		t.Errorf("sum of total_count = %d, want entry_count %d", n, sub.EntryCount)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signature_occurrences WHERE submission_id = ?`, sub.ID); n != mockAllSignatures {
		t.Errorf("occurrences = %d", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE is_exception = 1 AND normalized LIKE 'exc: %NonSuccessfulResponseCodeException%'`); n != 1 {
		t.Errorf("exception signature rows = %d", n)
	}
	// the two I-level RateLimit traces are one exception signature, seen twice
	if n := h.count(t, `SELECT total_count FROM signatures WHERE is_exception = 1 AND normalized LIKE 'exc: %RateLimitException @ org.thoughtcrime.securesms.jobmanager.JobRunner.run'`); n != 2 {
		t.Errorf("RateLimitException total_count = %d, want 2", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures_fts WHERE signatures_fts MATCH 'jdwp'`); n != 1 {
		t.Errorf("FTS rows for jdwp = %d", n)
	}
	// ids, durations and counts are tokens in the stored text; the repeated
	// line is counted, not duplicated
	if n := h.count(t, `SELECT total_count FROM signatures WHERE tag = 'JobRunner' AND normalized = '[<job>][g7][<n>] Running job. (Time Since Submission: <dur>, Lifespan: Immortal, Run Attempt: <n>/<n>)'`); n != 5 {
		t.Errorf("Running job [g7] total_count = %d, want 5", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE tag = 'JobRunner' AND normalized LIKE '[<job>][%][<n>] Running job.%'`); n != 14 {
		t.Errorf("Running job signatures = %d, want 14 (one per job tag and lifespan)", n)
	}
	if n := h.count(t, `SELECT total_count FROM signatures WHERE tag = 'i1' AND normalized = 'GCM reregistration failed after retry attempt exhaustion!'`); n != 3 {
		t.Errorf("GCM reregistration total_count = %d, want 3", n)
	}
	// first/last seen are resolved instants
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE section = 0 AND (first_seen IS NULL OR first_seen < 1729677748702 OR last_seen > 1729677776909)`); n != 0 {
		t.Errorf("%d LOGGER signatures with unresolved timestamps", n)
	}
}

// TestSharedSignatureCounts: the same log under a different hash counts
// twice; deleting one gives the counts back; deleting the other drops the
// rows (5.2 acceptance).
func TestSharedSignatureCounts(t *testing.T) {
	h := newHarness(t)
	raw := readFile(t, mockPath)
	a := h.ingest(t, "a.txt", raw)
	// one byte in SYSINFO: a different hash, the same body
	edited := bytes.Replace(raw, []byte("SM-G988B"), []byte("SM-G988C"), 1)
	if bytes.Equal(raw, edited) {
		t.Fatal("the edit did not apply; is 'SM-G988B' in SYSINFO?")
	}
	b := h.ingest(t, "b.txt", edited)

	if n := h.count(t, `SELECT COUNT(*) FROM signatures`); n != mockAllSignatures {
		t.Errorf("signatures after two uploads = %d, want %d (shared)", n, mockAllSignatures)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE file_count != 2`); n != 0 {
		t.Errorf("%d signatures without file_count=2", n)
	}
	if n := h.count(t, `SELECT COALESCE(SUM(total_count),0) FROM signatures WHERE tag = 'ApplicationContext'`); n != 20 {
		t.Errorf("ApplicationContext total_count = %d, want 20 (10 entries, twice)", n)
	}

	if err := h.db.DeleteSubmission(context.Background(), b.ID); err != nil {
		t.Fatal(err)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE file_count != 1`); n != 0 {
		t.Errorf("%d signatures without file_count=1 after one delete", n)
	}
	if n := h.count(t, `SELECT COALESCE(SUM(total_count),0) FROM signatures WHERE tag = 'ApplicationContext'`); n != 10 {
		t.Errorf("ApplicationContext total_count after delete = %d, want 10", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signature_occurrences WHERE submission_id = ?`, b.ID); n != 0 {
		t.Errorf("occurrences of the deleted submission remain: %d", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM events WHERE submission_id = ?`, b.ID); n != 0 {
		t.Errorf("events of the deleted submission remain: %d", n)
	}
	// the last delete leaves the rows at zero: ids and mute state stay
	// stable, housekeeping (7.3) prunes what nothing references
	if _, err := h.db.Writer().ExecContext(context.Background(), `UPDATE signatures SET muted = 1, muted_note = 'known' WHERE id = (SELECT MIN(id) FROM signatures WHERE tag = 'ApplicationContext')`); err != nil {
		t.Fatal(err)
	}
	if err := h.db.DeleteSubmission(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures`); n != mockAllSignatures {
		t.Errorf("signatures after deleting both = %d, want %d rows at zero", n, mockAllSignatures)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE file_count != 0 OR total_count != 0`); n != 0 {
		t.Errorf("%d signatures still carry counts", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE muted = 1 AND muted_note = 'known'`); n != 1 {
		t.Errorf("the mute did not survive: %d", n)
	}
}

// TestSyntheticFixtures is the rest of the 5.3 acceptance: crash, ANR,
// blocked threads, and the threshold rule on either side of its count.
func TestSyntheticFixtures(t *testing.T) {
	cases := []struct {
		file     string
		kind     string
		severity string
		want     int
		worst    string
		crashes  int64
	}{
		{"crash.txt", "crash", "critical", 1, "critical", 1},
		{"anr.txt", "anr", "critical", 1, "critical", 1},
		{"blocked.txt", "blocked", "high", 1, "high", 0},
		{"storm-12.txt", "rule", "low", 1, "low", 0},
		{"storm-9.txt", "rule", "low", 0, "", 0},
	}
	h := newHarness(t)
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			sub := h.ingest(t, c.file, readFile(t, filepath.Join("../../testdata/android/synthetic", c.file)))
			evs, _, err := h.db.EventsFor(context.Background(), sub.ID, store.AllEvents)
			if err != nil {
				t.Fatal(err)
			}
			got := byKind(evs)[c.kind]
			if len(got) != c.want {
				t.Fatalf("%s events = %d, want %d: %+v", c.kind, len(got), c.want, evs)
			}
			for _, e := range got {
				if e.Severity != c.severity {
					t.Errorf("severity = %s, want %s", e.Severity, c.severity)
				}
			}
			if sub.WorstSeverity != c.worst || sub.CrashCount != c.crashes {
				t.Errorf("worst=%q crash_count=%d, want %q/%d", sub.WorstSeverity, sub.CrashCount, c.worst, c.crashes)
			}
			switch c.file {
			case "crash.txt":
				if got[0].Section != 1 || got[0].RuleName != "Java crash" || got[0].LineStart == 0 {
					t.Errorf("crash event = %+v", got[0])
				}
			case "blocked.txt":
				if got[0].LineStart != 0 || got[0].Summary != "BLOCKED THREADS: -- [26] SignalExecutors.UNBOUNDED-1 (BLOCKED)" {
					t.Errorf("blocked event = %+v", got[0])
				}
			case "storm-12.txt":
				if got[0].RuleName != "WebSocket disconnect storm" {
					t.Errorf("storm event = %+v", got[0])
				}
			}
		})
	}
}

// TestPlatformFilter: only platform-neutral rules reach a foreign platform
// (5.3, both tracks).
func TestPlatformFilter(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if rs, _ := h.db.RulesFor(ctx, "android"); len(rs) != 12 { // 5.3's nine, 10.1's three
		t.Errorf("android rules = %d", len(rs))
	}
	iosRules, _ := h.db.RulesFor(ctx, "ios")
	if len(iosRules) != 8 {
		t.Fatalf("ios sees %d rules, want the 2 platform-neutral ones and the 6 iOS ones (5.3i): %+v", len(iosRules), iosRules)
	}
	for _, r := range iosRules {
		neutral := r.Name == "Exception with stack" || r.Name == "Error line"
		if (r.Platform == "" && !neutral) || (r.Platform != "" && r.Platform != "ios") {
			t.Errorf("ios rule %+v", r)
		}
	}
	// every built-in compiles
	for _, r := range Builtins() {
		if err := Validate(r); err != nil {
			t.Errorf("%s: %v", r.Name, err)
		}
	}
	// and a broken one is refused with the compiler's message
	err := Validate(store.Rule{Name: "x", Kind: "rule", Scope: "logger", Severity: "low", MinCount: 1, MsgRegex: "Job ("})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("missing closing )")) {
		t.Errorf("bad regex error = %v", err)
	}
	// as a sentence: no "error parsing regexp:", and the tag's own text
	// rather than the anchors Compile wraps it in (8.22)
	if err == nil || err.Error() != "Message pattern: missing closing ) in `Job (`." {
		t.Errorf("bad message pattern = %v", err)
	}
	err = Validate(store.Rule{Name: "x", Kind: "rule", Scope: "logger", Severity: "low", MinCount: 1, TagRegex: "Job ("})
	if err == nil || err.Error() != "Tag pattern: missing closing ) in `Job (`." {
		t.Errorf("bad tag pattern = %v", err)
	}
	if err := patternError("Tag pattern", errors.New("odd"), "x"); err.Error() != "Tag pattern: the regular expression is not valid." {
		t.Errorf("patternError of a foreign error = %v", err)
	}
}

// TestRescan is the 5.4 acceptance at the analyzer: disable "Job failed",
// rescan, the event is gone; enable, rescan, it is back under a new id;
// signature counts do not move.
func TestRescan(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	sub := h.ingest(t, "mock.txt", readFile(t, mockPath))

	rules, _ := h.db.Rules(ctx)
	var jobFailed int64
	for _, r := range rules {
		if r.Name == "Job failed" {
			jobFailed = r.ID
		}
	}
	find := func() *store.Event {
		evs, _, _ := h.db.EventsFor(ctx, sub.ID, store.AllEvents)
		for _, e := range evs {
			if e.RuleID == jobFailed {
				return &e
			}
		}
		return nil
	}
	before := find()
	if before == nil {
		t.Fatal("no Job failed event after ingest")
	}
	sigs := h.count(t, `SELECT COUNT(*) FROM signatures`)
	total := h.count(t, `SELECT SUM(total_count) FROM signatures`)

	if err := h.db.SetRuleEnabled(ctx, jobFailed, false); err != nil {
		t.Fatal(err)
	}
	if err := h.an.Analyze(ctx, sub.ID); err != nil {
		t.Fatal(err)
	}
	if find() != nil {
		t.Error("Job failed event survived a rescan with the rule disabled")
	}
	if err := h.db.SetRuleEnabled(ctx, jobFailed, true); err != nil {
		t.Fatal(err)
	}
	if err := h.an.Analyze(ctx, sub.ID); err != nil {
		t.Fatal(err)
	}
	after := find()
	if after == nil || after.ID <= before.ID {
		t.Errorf("after re-enable: %+v (before id %d)", after, before.ID)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures`); n != sigs {
		t.Errorf("signature rows changed across rescans: %d → %d", sigs, n)
	}
	if n := h.count(t, `SELECT SUM(total_count) FROM signatures`); n != total {
		t.Errorf("total_count changed across rescans: %d → %d", total, n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE file_count != 1`); n != 0 {
		t.Errorf("%d signatures with file_count != 1 after rescans", n)
	}

	// through the pipeline's queue, as the web layer does it
	if n := h.pipe.Rescan(sub.ID); n != 1 {
		t.Errorf("queued %d", n)
	}
	deadline := time.Now().Add(10 * time.Second)
	for h.pipe.Rescanning(sub.ID) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.pipe.Rescanning(sub.ID) {
		t.Fatal("rescan never finished")
	}
	if e := find(); e == nil || e.ID <= after.ID {
		t.Errorf("queued rescan: %+v", e)
	}
	st, _ := h.pipe.Status(ctx)
	if st.Busy() {
		t.Errorf("status busy after the rescan: %+v", st)
	}
}

// TestIOSMockEvents is 5.3i's acceptance on the iOS mock (anatomy §9): the
// 43 ❤️ lines are error events from the shared rule; the four
// "Assertion failed." lines (L430, L445, L457, L469) also fire the iOS
// rule; the one "Websocket did fail" (L590) stays under the storm
// threshold; nothing crashes; no Android rule fires.
func TestIOSMockEvents(t *testing.T) {
	h := newHarness(t)
	sub := h.ingest(t, "ios-mock.txt", readFile(t, iosMockPath))
	if sub.Platform != "ios" || sub.EntryCount != 578 {
		t.Fatalf("submission = %+v", sub)
	}
	ctx := context.Background()
	evs, _, err := h.db.EventsFor(ctx, sub.ID, store.AllEvents)
	if err != nil {
		t.Fatal(err)
	}
	k := byKind(evs)
	if len(k["crash"]) != 0 || len(k["anr"]) != 0 || len(k["blocked"]) != 0 || len(k["exception"]) != 0 {
		t.Errorf("unexpected crash-class or exception events: %+v", evs)
	}
	if len(k["error"]) != 43 {
		t.Errorf("error events = %d, want 43", len(k["error"]))
	}
	for _, e := range k["error"] {
		if e.Severity != "medium" || e.RuleName != "Error line" || e.Section != 0 || e.LineStart != e.LineEnd || e.TSMs == 0 || e.SignatureID == 0 {
			t.Errorf("error event = %+v", e)
		}
	}
	var lines []int
	for _, e := range k["rule"] {
		if e.RuleName != "Assertion failed" || e.Severity != "medium" || e.LineStart != e.LineEnd {
			t.Errorf("rule event = %+v", e)
		}
		lines = append(lines, int(e.LineStart))
	}
	sort.Ints(lines)
	if fmt.Sprint(lines) != "[430 445 457 469]" {
		t.Errorf("Assertion failed events at lines %v, want [430 445 457 469]", lines)
	}
	if sub.WorstSeverity != "medium" || sub.CrashCount != 0 || sub.ExceptionCount != 0 || sub.ErrorCount != 43 {
		t.Errorf("counters: worst=%q crash=%d exc=%d err=%d", sub.WorstSeverity, sub.CrashCount, sub.ExceptionCount, sub.ErrorCount)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM events e JOIN rules r ON r.id = e.rule_id WHERE e.submission_id = ? AND r.platform = 'android'`, sub.ID); n != 0 {
		t.Errorf("%d events from Android rules on an iOS log", n)
	}
	// every entry has a signature, counted once
	if n := h.count(t, `SELECT COALESCE(SUM(total_count),0) FROM signatures`); int64(n) != sub.EntryCount {
		t.Errorf("sum of total_count = %d, want entry_count %d", n, sub.EntryCount)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE section != 0 OR file_count != 1`); n != 0 {
		t.Errorf("%d signatures outside the one stream or counted in more than one file", n)
	}
	if n := h.count(t, `SELECT COALESCE(SUM(total_count),0) FROM signatures WHERE tag = 'SSKProto' AND level = 'E'`); n != 4 {
		t.Errorf("SSKProto error entries = %d, want the 4 assertion lines", n)
	}
}

// TestIOSSyntheticCrash: the uncaught-exception fixture yields one crash
// critical on the folded handler entry (lines 61–88). The shared
// "Exception with stack" rule reads the same entry as an exception, which
// §8.3 allows (every rule whose predicates pass emits), and the three ❤️
// lines of the real prefix are error events.
func TestIOSSyntheticCrash(t *testing.T) {
	h := newHarness(t)
	sub := h.ingest(t, "uncaught-exception.txt", readFile(t, iosCrashPath))
	evs, _, err := h.db.EventsFor(context.Background(), sub.ID, store.AllEvents)
	if err != nil {
		t.Fatal(err)
	}
	k := byKind(evs)
	if len(k["crash"]) != 1 {
		t.Fatalf("crash events = %d: %+v", len(k["crash"]), evs)
	}
	c := k["crash"][0]
	if c.RuleName != "Uncaught exception" || c.Severity != "critical" || c.Section != 0 || c.LineStart != 61 || c.LineEnd != 88 || c.SignatureID == 0 ||
		!strings.HasPrefix(c.Summary, "exception: -[NSNull length]") {
		t.Errorf("crash event = %+v", c)
	}
	if len(k["exception"]) != 1 || k["exception"][0].LineStart != 61 || k["exception"][0].Severity != "high" {
		t.Errorf("exception events = %+v", k["exception"])
	}
	if len(k["error"]) != 3 || len(k["rule"]) != 0 || len(k["anr"]) != 0 {
		t.Errorf("other events: error %d rule %d anr %d", len(k["error"]), len(k["rule"]), len(k["anr"]))
	}
	if sub.WorstSeverity != "critical" || sub.CrashCount != 1 || sub.ExceptionCount != 1 || sub.ErrorCount != 3 {
		t.Errorf("counters: worst=%q crash=%d exc=%d err=%d", sub.WorstSeverity, sub.CrashCount, sub.ExceptionCount, sub.ErrorCount)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE is_exception = 1 AND normalized LIKE 'exc: %NSInvalidArgumentException%'`); n != 1 {
		t.Errorf("exception signature rows = %d, want 1", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM events e JOIN rules r ON r.id = e.rule_id WHERE e.submission_id = ? AND r.platform = 'android'`, sub.ID); n != 0 {
		t.Errorf("%d events from Android rules on an iOS log", n)
	}
}

// TestIOSSocketStorm: ten "Websocket did fail" lines are one storm event
// at the first of them; nine are none (5.3i's threshold rule). The files
// are the mock's launch block followed by its real L590 repeated.
func TestIOSSocketStorm(t *testing.T) {
	raw := readFile(t, iosMockPath)
	lines := bytes.Split(bytes.TrimRight(raw, "\n"), []byte("\n"))
	fail := lines[589]
	if !bytes.Contains(fail, []byte("Websocket did fail")) {
		t.Fatalf("mock L590 is not the websocket failure: %q", fail)
	}
	build := func(n int) []byte {
		var b bytes.Buffer
		b.Write(bytes.Join(lines[:23], []byte("\n")))
		b.WriteByte('\n')
		for i := 0; i < n; i++ {
			b.Write(fail)
			b.WriteByte('\n')
		}
		return b.Bytes()
	}
	h := newHarness(t)
	for _, c := range []struct{ n, want int }{{10, 1}, {9, 0}} {
		sub := h.ingest(t, fmt.Sprintf("socket-storm-%d.txt", c.n), build(c.n))
		evs, _, err := h.db.EventsFor(context.Background(), sub.ID, store.AllEvents)
		if err != nil {
			t.Fatal(err)
		}
		var storm []store.Event
		for _, e := range evs {
			if e.RuleName == "WebSocket failure storm" {
				storm = append(storm, e)
			}
		}
		if len(storm) != c.want {
			t.Fatalf("%d failures: storm events = %d, want %d: %+v", c.n, len(storm), c.want, evs)
		}
		if c.want == 1 && (storm[0].Kind != "rule" || storm[0].Severity != "low" || storm[0].LineStart != 24) {
			t.Errorf("storm event = %+v", storm[0])
		}
		if len(evs) != c.want {
			t.Errorf("%d failures: %d events in all, want only the storm: %+v", c.n, len(evs), evs)
		}
	}
}

// TestAndroidMockFiresNoIOSRule is the other half of 5.3i's platform
// acceptance: an Android submission never meets an iOS rule.
func TestAndroidMockFiresNoIOSRule(t *testing.T) {
	h := newHarness(t)
	sub := h.ingest(t, "mock.txt", readFile(t, mockPath))
	if n := h.count(t, `SELECT COUNT(*) FROM events e JOIN rules r ON r.id = e.rule_id WHERE e.submission_id = ? AND r.platform = 'ios'`, sub.ID); n != 0 {
		t.Errorf("%d events from iOS rules on an Android log", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM events WHERE submission_id = ?`, sub.ID); n != 12 {
		t.Errorf("android mock events = %d, want the 12 of TestMockEvents", n)
	}
}

// TestSkippedLogIsNotCountedTwice (2.10): the main-app log arrives on its
// own, then again inside a report with two more logs; the report is
// analysed from its new logs only, so the signatures' totals are the two
// submissions' entries and nothing is counted twice.
func TestSkippedLogIsNotCountedTwice(t *testing.T) {
	h := newHarness(t)
	raw := readFile(t, iosMockPath)
	lines := bytes.SplitAfter(raw, []byte("\n"))
	main, sae, nse := bytes.Join(lines[:300], nil), bytes.Join(lines[300:450], nil), bytes.Join(lines[450:600], nil)
	first := h.ingest(t, "com.example.app 2026-09-05--13-26-53-658.log", main)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	dir := "iOS_Other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1/"
	for _, m := range []struct {
		name string
		body []byte
	}{
		{dir + "com.example.app 2026-09-05--13-26-53-658.log", main},
		{dir + "com.example.app.shareextension 2026-09-07--10-36-07-198.log", sae},
		{dir + "com.example.app.SignalNSE 2026-09-05--13-26-48-346.log", nse},
	} {
		w, _ := zw.Create(m.name)
		w.Write(m.body)
	}
	zw.Close()
	second := h.ingest(t, "report.zip", buf.Bytes())
	if second.EntryCount+first.EntryCount != 578 {
		t.Errorf("entries %d + %d, want 578: the skipped log was parsed again", second.EntryCount, first.EntryCount)
	}
	if n := h.count(t, `SELECT COALESCE(SUM(total_count),0) FROM signatures`); int64(n) != first.EntryCount+second.EntryCount {
		t.Errorf("sum of total_count = %d, want %d", n, first.EntryCount+second.EntryCount)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signature_occurrences WHERE submission_id = ?`, second.ID); n == 0 {
		t.Error("the report has no occurrences of its own")
	}
	if n := h.count(t, `SELECT COUNT(*) FROM submission_logs WHERE submission_id = ? AND duplicate_of = ?`, second.ID, first.ID); n != 1 {
		t.Errorf("skipped rows pointing at the first submission = %d, want 1", n)
	}
}

// TestIOSScrubShapesCollapse is 5.2i's acceptance on the mock: the 36
// "unexpected unparseable recipientId" lines are one signature, and no
// scrubbed value survives into any signature.
func TestIOSScrubShapesCollapse(t *testing.T) {
	h := newHarness(t)
	sub := h.ingest(t, "ios-mock.txt", readFile(t, iosMockPath))
	if sub.Platform != "ios" {
		t.Fatalf("submission = %+v", sub)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE tag = 'FullTextSearchFinder' AND level = 'E'`); n != 1 {
		t.Errorf("FullTextSearchFinder error signatures = %d, want 1", n)
	}
	if n := h.count(t, `SELECT COALESCE(SUM(total_count),0) FROM signatures WHERE tag = 'FullTextSearchFinder' AND level = 'E'`); n != 36 {
		t.Errorf("its total_count = %d, want 36", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE normalized = 'unexpected unparseable recipientId: <uuid>'`); n != 1 {
		t.Errorf("normalized form rows = %d, want 1", n)
	}
	for _, shape := range []string{"%xxxx-xx-xx-xxx%", "%…%", "%READACTED%", "%x.x.x.%"} {
		if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE normalized LIKE ?`, shape); n != 0 {
			t.Errorf("%d signatures still carry the shape %q", n, shape)
		}
	}
}

// TestRuleCanReadContinuations (task 7.6): a rule with
// match_continuations sees the folded text, so a pattern that only occurs
// in a stack frame still fires; without the flag the first line alone is
// matched.
func TestRuleCanReadContinuations(t *testing.T) {
	entry := &parse.Entry{Section: parse.SectionLogger, Level: parse.LevelW, Tag: "Job", Msg: "Job failed",
		Lines: []parse.Line{{Text: "Job failed"}, {Text: "\tat org.example.Deep.call(Deep.java:1)"}}}
	deep := store.Rule{ID: 1, Name: "deep", Kind: "rule", Scope: "logger", MsgRegex: `Deep\.call`, Severity: "low", Enabled: true, MinCount: 1, MatchContinuations: true}
	shallow := deep
	shallow.ID, shallow.MatchContinuations = 2, false
	eng, errs := NewEngine([]store.Rule{deep, shallow})
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	hits := eng.Match(entry)
	if len(hits) != 1 || hits[0].ID != 1 {
		t.Errorf("matches = %+v, want only the rule that reads continuations", hits)
	}
	if got := folded(entry); got != "Job failed\n\tat org.example.Deep.call(Deep.java:1)" {
		t.Errorf("folded = %q", got)
	}
	if got := folded(&parse.Entry{Msg: "one line", Lines: entry.Lines[:1]}); got != "one line" {
		t.Errorf("folded one line = %q", got)
	}
}
