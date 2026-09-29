package analyze

import (
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// TestErrorLineLeavesAndroidNoiseAlone is task 10.4: the "Error line"
// built-in no longer fires on the two lines Android writes at E in a
// healthy app, and still fires on every other E line — the runtime's
// out-of-memory error under the same process-name tag included.
func TestErrorLineLeavesAndroidNoiseAlone(t *testing.T) {
	var errorLine store.Rule
	for _, r := range Builtins() {
		if r.Name == "Error line" {
			errorLine = r
		}
	}
	c, err := Compile(errorLine)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tag, msg string
		want     bool
	}{
		{"com.example.app", "Not starting debugger since process cannot load the jdwp agent.", false},
		{"BiometricPromptCompat", "Unable to cancel authentication. BiometricFragment not found.", false},
		{"com.example.app", `Throwing OutOfMemoryError "Failed to allocate a 24 byte allocation"`, true},
		{"BiometricPromptCompat", "Authentication failed with an unexpected error.", true},
		{"ApplicationContext", "Unable to cancel authentication. BiometricFragment not found.", false}, // the message, whoever writes it
		{"ApplicationContext", "Something failed", true},
	} {
		en := &parse.Entry{Section: parse.SectionLogcat, Level: parse.LevelE, Tag: tc.tag, Msg: tc.msg}
		if got := c.matches(en); got != tc.want {
			t.Errorf("Error line on %s: %q = %v, want %v", tc.tag, tc.msg, got, tc.want)
		}
	}
}

// TestExceptPattern: a custom rule's except pattern keeps it off the
// messages it names — on the first line, on the folded text when the rule
// reads continuations, and on a section's body — and a broken one is
// refused as a sentence the editor puts under its field.
func TestExceptPattern(t *testing.T) {
	c, err := Compile(store.Rule{Name: "x", Kind: "rule", Scope: "logger", Severity: "low", MinCount: 1, MsgRegex: `^Job failed`, MsgExcludeRegex: `retryable`})
	if err != nil {
		t.Fatal(err)
	}
	for msg, want := range map[string]bool{
		"Job failed with a permanent exception.": true,
		"Job failed with a retryable exception.": false,
		"Job finished.":                          false,
	} {
		if got := c.matches(&parse.Entry{Section: parse.SectionLogger, Msg: msg}); got != want {
			t.Errorf("%q = %v, want %v", msg, got, want)
		}
	}

	folded, err := Compile(store.Rule{Name: "x", Kind: "rule", Scope: "logger", Severity: "low", MinCount: 1, MatchContinuations: true, MsgExcludeRegex: `RateLimitException`})
	if err != nil {
		t.Fatal(err)
	}
	en := &parse.Entry{Section: parse.SectionLogger, Msg: "Encountered a retryable exception.",
		Lines: []parse.Line{{Text: "I p: Encountered a retryable exception."}, {Text: "I p: org.whispersystems.signalservice.api.push.exceptions.RateLimitException: [413]"}}}
	if folded.matches(en) {
		t.Error("an except pattern over continuations let a matching continuation through")
	}

	sec, err := Compile(store.Rule{Name: "x", Kind: "blocked", Scope: "section", Severity: "high", MinCount: 1, TagRegex: "BLOCKED THREADS", MsgExcludeRegex: `FinalizerDaemon`})
	if err != nil {
		t.Fatal(err)
	}
	if sec.MatchSection("BLOCKED THREADS", "-- [9] FinalizerDaemon (BLOCKED)") || !sec.MatchSection("BLOCKED THREADS", "-- [26] SignalExecutors.UNBOUNDED-1 (BLOCKED)") {
		t.Error("the except pattern does not apply to a section's body")
	}

	err = Validate(store.Rule{Name: "x", Kind: "rule", Scope: "logger", Severity: "low", MinCount: 1, MsgExcludeRegex: "(abc"})
	if err == nil || err.Error() != "Except pattern: missing closing ) in `(abc`." {
		t.Errorf("a broken except pattern = %v", err)
	}
}
