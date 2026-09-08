package android

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// wantOrder is the 5.24.7 section order (docs/reference/signal-debuglog-anatomy.md
// §3) as the owner's fork writes it: TRACE, which upstream fills from
// debuglogs.org, is not written at all.
var wantOrder = []string{
	"SYSINFO", "JOBS", "CONSTRAINTS", "CAPABILITIES", "LOCAL METRICS", "FEATURE FLAGS", "PIN STATE",
	"POWER", "NOTIFICATIONS", "KEY PREFERENCES", "PERMISSIONS", "THREADS", "BLOCKED THREADS",
}

type collected struct {
	sections []string
	starts   []int
	bodies   map[string]string
	logcat   []parse.Line
	logger   []parse.Line
}

func runSplit(t *testing.T, input string) (collected, int) {
	t.Helper()
	c := collected{bodies: map[string]string{}}
	n, err := split(strings.NewReader(input), splitEvents{
		Section: func(title string, startLine int, body string) error {
			c.sections = append(c.sections, title)
			c.bodies[title] = body
			c.starts = append(c.starts, startLine)
			return nil
		},
		Body: func(section parse.Section, line parse.Line) error {
			if section == parse.SectionLogcat {
				c.logcat = append(c.logcat, line)
			} else {
				c.logger = append(c.logger, line)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, n
}

func TestSplitMock(t *testing.T) {
	raw, err := os.ReadFile(mockPath)
	if err != nil {
		t.Fatal(err)
	}
	c, lines := runSplit(t, string(raw))

	// 13 prefix sections + LOGCAT + LOGGER, LOGGER last
	if len(c.sections) != 13 {
		t.Fatalf("prefix sections = %d %v, want 13", len(c.sections), c.sections)
	}
	for i, want := range wantOrder {
		if c.sections[i] != want {
			t.Errorf("section %d = %q, want %q", i, c.sections[i], want)
		}
	}
	if len(c.logcat) != 200 {
		t.Errorf("logcat body lines = %d, want 200 (198 lines + 2 markers)", len(c.logcat))
	}
	if len(c.logger) != 400 {
		t.Errorf("logger body lines = %d, want 400", len(c.logger))
	}
	if lines != 1068 {
		t.Errorf("physical lines = %d, want 1068", lines)
	}
	if c.starts[0] != 2 || c.starts[1] != 32 {
		t.Errorf("section start lines = %v, want SYSINFO at 2 and JOBS at 32", c.starts[:2])
	}

	// bodies are trimmed of the separator blanks and otherwise exact
	if got := c.bodies["BLOCKED THREADS"]; got != "None" {
		t.Errorf("BLOCKED THREADS body = %q", got)
	}
	if _, ok := c.bodies["TRACE"]; ok {
		t.Error("the fork writes no TRACE section; the splitter invented one")
	}
	if got := c.bodies["SYSINFO"]; !strings.HasPrefix(got, "Time          : 1729677928403\n") || !strings.HasSuffix(got, "Package       : com.example.app (AbCdEfGhIjK)") {
		t.Errorf("SYSINFO body edges wrong: %q…%q", got[:40], got[len(got)-40:])
	}
	if strings.Count(c.bodies["THREADS"], "\n") != 93 {
		t.Errorf("THREADS has %d newlines, want 93 (94 rows)", strings.Count(c.bodies["THREADS"], "\n"))
	}

	// byte offsets address the file exactly
	for _, l := range append(c.logcat, c.logger...) {
		got := string(raw[l.Offset : l.Offset+int64(l.Length)])
		if got != l.Text {
			t.Fatalf("line %d: offset/length give %q, want %q", l.Number, got, l.Text)
		}
	}
	if c.logger[0].Number != 669 || c.logcat[0].Number != 465 {
		t.Errorf("first body line numbers = logcat %d, logger %d; want 465 and 669", c.logcat[0].Number, c.logger[0].Number)
	}
	if last := c.logger[len(c.logger)-1]; last.Number != 1068 || !strings.HasPrefix(last.Text, "[5.24.7.40] [9358 ] 2024-10-23 13:02:56.909 GMT+03:00") {
		t.Errorf("last logger line = %d %q", last.Number, last.Text)
	}
}

func TestBannerNeedsThreeBlankLines(t *testing.T) {
	input := "===== SYSINFO =====\nTime : 1\n\n===== JOBS =====\nlooks like a banner but only one blank before it\n\n\n\n===== TRACE =====\nx\n"
	c, _ := runSplit(t, input)
	if len(c.sections) != 2 || c.sections[0] != "SYSINFO" || c.sections[1] != "TRACE" {
		t.Fatalf("sections = %v, want [SYSINFO TRACE]", c.sections)
	}
	if !strings.Contains(c.bodies["SYSINFO"], "===== JOBS =====") {
		t.Error("the look-alike banner should stay inside SYSINFO's body")
	}
}

func TestBannerWidthIsNotAssumed(t *testing.T) {
	// a 31-wide banner set (different longest title), and a file that
	// starts with blank lines before the first banner
	input := "\n\n==================== SYSINFO ======================\nTime : 1\n\n\n\n===== SOME NEW LONG SECTION NAME =====\nbody\n\n\n\n===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I A: b\n"
	c, _ := runSplit(t, input)
	if len(c.sections) != 2 || c.sections[1] != "SOME NEW LONG SECTION NAME" {
		t.Fatalf("sections = %v", c.sections)
	}
	if len(c.logger) != 1 {
		t.Errorf("logger lines = %d", len(c.logger))
	}
}

func TestLoggerBodyIgnoresBanners(t *testing.T) {
	input := "===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I A: b\n\n\n\n===== NOT A SECTION =====\n[5.24.7] [main ] 2021-10-05 13:10:04.012 EDT I A: c\n"
	c, _ := runSplit(t, input)
	if len(c.sections) != 0 {
		t.Errorf("sections after LOGGER = %v, want none", c.sections)
	}
	if len(c.logger) != 6 {
		t.Errorf("logger lines = %d, want 6 (every line to EOF, blanks included)", len(c.logger))
	}
}

func TestLogcatSeparatorBlanksAreNotBodyLines(t *testing.T) {
	input := "===== LOGCAT =====\n--------- beginning of main\n10-05 13:18:02.230 12345 12345 I Signal  : x\n\n\n\n===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I A: b\n"
	c, _ := runSplit(t, input)
	if len(c.logcat) != 2 {
		t.Errorf("logcat lines = %d, want 2 (the three separator blanks dropped)", len(c.logcat))
	}
	// a blank line inside the logcat body is kept, as a continuation
	input = "===== LOGCAT =====\n10-05 13:18:02.230 12345 12345 I Signal  : x\n\n10-05 13:18:02.231 12345 12345 I Signal  : y\n"
	c, _ = runSplit(t, input)
	if len(c.logcat) != 3 {
		t.Errorf("logcat lines with an inner blank = %d, want 3", len(c.logcat))
	}
}

func TestCRLFOffsetsCountTheCR(t *testing.T) {
	input := "===== LOGGER =====\r\n[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I A: b\r\nnext\r\n"
	c, _ := runSplit(t, input)
	if len(c.logger) != 2 {
		t.Fatalf("logger lines = %d", len(c.logger))
	}
	l := c.logger[1]
	if input[l.Offset:l.Offset+int64(l.Length)] != "next\r" {
		t.Errorf("CRLF: offset/length address %q, want the bytes before \\n including \\r", input[l.Offset:l.Offset+int64(l.Length)])
	}
	if l.Text != "next" {
		t.Errorf("Text should have the \\r stripped, got %q", l.Text)
	}
}

func TestEmptyAndNoNewlineAtEOF(t *testing.T) {
	c, n := runSplit(t, "")
	if n != 0 || len(c.sections) != 0 {
		t.Errorf("empty input: lines=%d sections=%v", n, c.sections)
	}
	c, n = runSplit(t, "===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I A: no newline at end")
	if n != 2 || len(c.logger) != 1 || c.logger[0].Length != len("[5.24.7] [main ] 2021-10-05 13:10:04.011 EDT I A: no newline at end") {
		t.Errorf("no trailing newline: lines=%d logger=%d", n, len(c.logger))
	}
}

// TestJobsRowsThatDoNotParseAreWarnings (task 7.6): a job, constraint or
// dependency row that is not "k: v | k: v" with its id, or a "None"
// group, adds a warning and nothing else; a dependency may name its
// target as dependsOnJobSpecId or dependsOn.
func TestJobsRowsThatDoNotParseAreWarnings(t *testing.T) {
	body := `-- Jobs
id: JOB::a | factoryKey: PushProcessMessageJob | queueKey: q | createTime: 5 | nextRunAttemptTime: 0 | runAttempt: 1 | maxAttempts: -1 | lifespan: 7 | isRunning: true | memoryOnly: false
this is not a row
factoryKey: NoIdJob | queueKey: q

-- Constraints
jobSpecId: JOB::a | factoryKey: NetworkConstraint | memoryOnly: true
factoryKey: NetworkConstraint | memoryOnly: true
None

-- Dependencies
jobSpecId: JOB::a | dependsOnJobSpecId: JOB::b
jobSpecId: JOB::a | dependsOn: JOB::c
jobSpecId: JOB::a
None`
	st := &prefixState{rep: &parse.Report{}}
	st.jobs(1, body)
	rep := st.rep
	if len(rep.Jobs) != 1 || rep.Jobs[0].ID != "JOB::a" || !rep.Jobs[0].IsRunning || rep.Jobs[0].Lifespan != 7 || rep.Jobs[0].MaxAttempts != -1 {
		t.Errorf("jobs = %+v", rep.Jobs)
	}
	if len(rep.Constraints) != 1 || rep.Constraints[0].JobID != "JOB::a" || !rep.Constraints[0].MemoryOnly {
		t.Errorf("constraints = %+v", rep.Constraints)
	}
	if len(rep.Dependencies) != 2 || rep.Dependencies[0].DependsOn != "JOB::b" || rep.Dependencies[1].DependsOn != "JOB::c" {
		t.Errorf("dependencies = %+v", rep.Dependencies)
	}
	var texts []string
	for _, w := range rep.Warnings {
		texts = append(texts, w.Reason)
	}
	want := []string{"job row did not parse", "job row did not parse", "constraint row did not parse", "dependency row did not parse"}
	if fmt.Sprint(texts) != fmt.Sprint(want) {
		t.Errorf("warnings = %v, want %v", texts, want)
	}
	if firstNonEmpty("", "", "x", "y") != "x" || firstNonEmpty() != "" || firstNonEmpty("", "") != "" {
		t.Error("firstNonEmpty is wrong")
	}
}
