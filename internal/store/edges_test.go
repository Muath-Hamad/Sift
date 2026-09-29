package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestDeletingARuleRemovesItsEvents is n3: a deleted custom rule's events
// stayed with a null rule, showed as `rule ""` and kept counting until the
// next rescan. They go with the rule, and the counters follow.
func TestDeletingARuleRemovesItsEvents(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertSubmission(ctx, NewSubmission{ID: "01A", UploadedAt: 1, OriginalName: "a", ContainerType: "text", SHA256: "a", Platform: "android"}); err != nil {
		t.Fatal(err)
	}
	gone, err := db.InsertRule(ctx, Rule{Name: "Gone", Kind: "error", Scope: "logger", MsgRegex: "x", Severity: "critical", Enabled: true, MinCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := db.InsertRule(ctx, Rule{Name: "Kept", Kind: "exception", Scope: "logger", MsgRegex: "y", Severity: "low", Enabled: true, MinCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.WriteAnalysis(ctx, "01A", &Analysis{
		Events: []NewEvent{
			{RuleID: gone, Kind: "error", Severity: "critical", LineStart: 1, LineEnd: 1, Summary: "x"},
			{RuleID: gone, Kind: "error", Severity: "critical", LineStart: 2, LineEnd: 2, Summary: "x"},
			{RuleID: kept, Kind: "exception", Severity: "low", LineStart: 3, LineEnd: 3, Summary: "y"},
		},
		ErrorCount: 2, ExceptionCount: 1, WorstSeverity: "critical",
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.DeleteRule(ctx, gone); err != nil {
		t.Fatal(err)
	}
	var events, nullRule int
	if err := db.r.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE rule_id IS NULL) FROM events WHERE submission_id = '01A'`).Scan(&events, &nullRule); err != nil {
		t.Fatal(err)
	}
	if events != 1 || nullRule != 0 {
		t.Errorf("after the delete: %d events, %d without a rule; want 1, 0", events, nullRule)
	}
	s, _ := db.GetSubmission(ctx, "01A")
	if s.ErrorCount != 0 || s.ExceptionCount != 1 || s.CrashCount != 0 || s.WorstSeverity != "low" {
		t.Errorf("counters = crash %d error %d exception %d worst %q; want 0 0 1 low", s.CrashCount, s.ErrorCount, s.ExceptionCount, s.WorstSeverity)
	}

	// a built-in is still refused, and its events stay
	builtin := Rule{Name: "B", Kind: "crash", Scope: "logger", MsgRegex: "b", Severity: "high", Enabled: true, MinCount: 1}
	if _, err := db.SeedRules(ctx, []Rule{builtin}); err != nil {
		t.Fatal(err)
	}
	all, _ := db.Rules(ctx)
	var bid int64
	for _, r := range all {
		if r.Builtin {
			bid = r.ID
		}
	}
	if err := db.WriteAnalysis(ctx, "01A", &Analysis{Events: []NewEvent{{RuleID: bid, Kind: "crash", Severity: "high", Summary: "b"}}, CrashCount: 1, WorstSeverity: "high"}); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteRule(ctx, bid); !errors.Is(err, ErrBuiltinRule) {
		t.Errorf("deleting a built-in = %v", err)
	}
	if s, _ := db.GetSubmission(ctx, "01A"); s.CrashCount != 1 {
		t.Errorf("a refused delete changed the counters: %+v", s)
	}
	if err := db.DeleteRule(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting an unknown rule = %v", err)
	}
}

// TestRequeueFailedOnlyTakesFailed is n4's store half.
func TestRequeueFailedOnlyTakesFailed(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertSubmission(ctx, NewSubmission{ID: "01A", UploadedAt: 1, OriginalName: "a", ContainerType: "text", SHA256: "a", Platform: "android"}); err != nil {
		t.Fatal(err)
	}
	for _, st := range []string{"queued", "parsing", "ready"} {
		if err := db.SetParseStatus(ctx, "01A", st, ""); err != nil {
			t.Fatal(err)
		}
		if err := db.RequeueFailed(ctx, "01A"); !errors.Is(err, ErrNotFailed) {
			t.Errorf("retry of %s = %v, want ErrNotFailed", st, err)
		}
	}
	if err := db.SetParseStatus(ctx, "01A", "failed", "The log has no LOGGER section."); err != nil {
		t.Fatal(err)
	}
	if err := db.RequeueFailed(ctx, "01A"); err != nil {
		t.Fatal(err)
	}
	if st, msg, _ := db.SubmissionStatus(ctx, "01A"); st != "queued" || msg != "" {
		t.Errorf("after the retry: %q %q", st, msg)
	}
	if err := db.RequeueFailed(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("retry of an unknown id = %v", err)
	}
}

// TestReclaimSpaceShrinksTheFile is c11: deletes never shrank the
// database; once enough of it is free pages, startup reclaims them.
func TestReclaimSpaceShrinksTheFile(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if ran, err := db.ReclaimSpace(ctx); err != nil || ran {
		t.Fatalf("a fresh database was vacuumed: %v %v", ran, err)
	}
	body := strings.Repeat("x", 4000)
	for i := 0; i < 600; i++ {
		id := "01" + strings.Repeat("0", 4) + string(rune('A'+i%26)) + string(rune('A'+i/26))
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: int64(i), OriginalName: "a", ContainerType: "text", SHA256: id, UserMessage: body, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.w.ExecContext(ctx, `DELETE FROM submissions`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.w.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(db.Path)
	if err != nil {
		t.Fatal(err)
	}
	before := st.Size()
	prev := reclaimMinBytes
	reclaimMinBytes = 1 << 20
	t.Cleanup(func() { reclaimMinBytes = prev })
	var logs bytes.Buffer
	prevLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLog) })
	ran, err := db.ReclaimSpace(ctx)
	if err != nil || !ran {
		t.Fatalf("ReclaimSpace = %v %v", ran, err)
	}
	if _, err := db.w.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	st, _ = os.Stat(db.Path)
	if st.Size()*2 > before {
		t.Errorf("the file is %d bytes after reclaiming, %d before", st.Size(), before)
	}
	if ran, _ := db.ReclaimSpace(ctx); ran {
		t.Error("a compact database was vacuumed again")
	}
	// task 9.9: the log says what is happening before it happens, with
	// the size, then what it reached
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "reclaiming free space in the database") || !strings.Contains(lines[1], "reclaimed free space in the database") {
		t.Fatalf("the reclaim logged:\n%s", logs.String())
	}
	if !strings.Contains(lines[0], "size="+strconv.Quote(MB(before))) || !strings.Contains(lines[0], "free=") {
		t.Errorf("the line before the VACUUM should name the size (%s) and the free space: %s", MB(before), lines[0])
	}
	if !strings.Contains(lines[1], "size="+strconv.Quote(MB(st.Size()))) || !strings.Contains(lines[1], "freed=") || !strings.Contains(lines[1], "took=") {
		t.Errorf("the line after should name the new size (%s), what was freed and how long it took: %s", MB(st.Size()), lines[1])
	}
}

// TestReclaimAboveTheBoundIsTheOperators (task 9.9): above ReclaimMaxBytes
// startup does not hold writes for a VACUUM; it says so in one sentence
// with the sizes, and Reclaim — what `sift -reclaim` runs — does it on
// request.
func TestReclaimAboveTheBoundIsTheOperators(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("x", 4000)
	for i := 0; i < 600; i++ {
		id := "01" + strings.Repeat("0", 4) + string(rune('A'+i%26)) + string(rune('A'+i/26))
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: int64(i), OriginalName: "a", ContainerType: "text", SHA256: id, UserMessage: body, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.w.ExecContext(ctx, `DELETE FROM submissions`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.w.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(db.Path)
	before := st.Size()
	prevMin, prevMax := reclaimMinBytes, ReclaimMaxBytes
	reclaimMinBytes, ReclaimMaxBytes = 1<<20, 1<<20
	t.Cleanup(func() { reclaimMinBytes, ReclaimMaxBytes = prevMin, prevMax })

	ran, err := db.ReclaimSpace(ctx)
	if ran || !errors.Is(err, ErrTooLargeToReclaim) {
		t.Fatalf("ReclaimSpace above the bound = %v %v", ran, err)
	}
	if want := "the database is " + MB(before) + " with "; !strings.HasPrefix(err.Error(), want) || !strings.HasSuffix(err.Error(), " free, too large to reclaim at startup") {
		t.Errorf("the sentence = %q", err)
	}
	if st, _ := os.Stat(db.Path); st.Size() != before {
		t.Errorf("the file changed size (%d → %d) without a reclaim", before, st.Size())
	}
	if err := db.Reclaim(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.w.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(db.Path); st.Size()*2 > before {
		t.Errorf("Reclaim left the file at %d bytes, %d before", st.Size(), before)
	}
	if s := MB(84_400_000); s != "84 MB" {
		t.Errorf("MB(84_400_000) = %q", s)
	}
}
