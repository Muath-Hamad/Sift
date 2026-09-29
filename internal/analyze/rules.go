package analyze

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The closed vocabularies of §8.3.
var (
	Kinds      = []string{"crash", "anr", "blocked", "exception", "error", "rule"}
	Scopes     = []string{"logger", "logcat", "both", "section"}
	Severities = []string{"critical", "high", "medium", "low"}
	Platforms  = []string{"", "android", "ios"}
)

// Rank orders severities for worst-of: critical 4 … low 1, unknown 0.
func Rank(sev string) int {
	switch sev {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

// Compiled is a rule with its patterns compiled (§8.3).
type Compiled struct {
	store.Rule
	tag, msg *regexp.Regexp
	except   *regexp.Regexp // messages the rule never fires on (10.4)
}

// Compile validates a rule and compiles its patterns. The error is a
// sentence the rules page shows inline; pattern errors carry the
// compiler's message. The level set accepts F for logcat's fatal flag
// (§6.5 maps F onto E and keeps the flag).
func Compile(r store.Rule) (*Compiled, error) {
	if !has(Kinds, r.Kind) {
		return nil, fmt.Errorf("Kind must be one of %s.", strings.Join(Kinds, ", "))
	}
	if !has(Scopes, r.Scope) {
		return nil, fmt.Errorf("Scope must be one of %s.", strings.Join(Scopes, ", "))
	}
	if !has(Severities, r.Severity) {
		return nil, fmt.Errorf("Severity must be one of %s.", strings.Join(Severities, ", "))
	}
	if !has(Platforms, r.Platform) {
		return nil, fmt.Errorf("Platform must be android, ios, or empty for every platform.")
	}
	for _, ch := range r.LevelIn {
		if !strings.ContainsRune("VDIWEF", ch) {
			return nil, fmt.Errorf("Levels may only contain V, D, I, W, E and F (fatal).")
		}
	}
	if r.MinCount < 1 {
		return nil, fmt.Errorf("Minimum count must be at least 1.")
	}
	c := &Compiled{Rule: r}
	if r.TagRegex != "" {
		re, err := regexp.Compile(`^(?:` + r.TagRegex + `)$`)
		if err != nil {
			return nil, patternError("Tag pattern", err, r.TagRegex)
		}
		c.tag = re
	}
	if r.MsgRegex != "" {
		re, err := regexp.Compile(r.MsgRegex)
		if err != nil {
			return nil, patternError("Message pattern", err, r.MsgRegex)
		}
		c.msg = re
	}
	if r.MsgExcludeRegex != "" {
		re, err := regexp.Compile(r.MsgExcludeRegex)
		if err != nil {
			return nil, patternError("Except pattern", err, r.MsgExcludeRegex)
		}
		c.except = re
	}
	return c, nil
}

// patternError is a pattern's compile error as the rules page shows it:
// "Message pattern: missing closing ) in `(abc`." — the compiler's
// complaint without its "error parsing regexp:" prefix, pointing at what
// the admin typed rather than at the anchors Compile wraps a tag in.
func patternError(field string, err error, typed string) error {
	var se *syntax.Error
	if !errors.As(err, &se) {
		return fmt.Errorf("%s: the regular expression is not valid.", field)
	}
	expr := se.Expr
	if !strings.Contains(typed, expr) {
		expr = typed
	}
	return fmt.Errorf("%s: %s in `%s`.", field, se.Code.String(), expr)
}

// Validate is Compile for the rules page: it keeps nothing.
func Validate(r store.Rule) error {
	_, err := Compile(r)
	return err
}

// Engine holds the enabled rules for one platform.
type Engine struct {
	entry   []*Compiled // scopes logger, logcat, both
	section []*Compiled // scope section
}

// NewEngine compiles the enabled rules. A rule that fails to compile is
// skipped and reported; the rest still run.
func NewEngine(rules []store.Rule) (*Engine, []error) {
	e := &Engine{}
	var errs []error
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		c, err := Compile(r)
		if err != nil {
			errs = append(errs, fmt.Errorf("rule %d %q: %w", r.ID, r.Name, err))
			continue
		}
		if r.Scope == "section" {
			e.section = append(e.section, c)
		} else {
			e.entry = append(e.entry, c)
		}
	}
	return e, errs
}

// Match returns the entry rules an entry satisfies. Threshold rules are
// included; the caller counts them.
func (e *Engine) Match(en *parse.Entry) []*Compiled {
	var out []*Compiled
	for _, c := range e.entry {
		if c.matches(en) {
			out = append(out, c)
		}
	}
	return out
}

// SectionRules are the rules that look at prefix sections, not entries.
func (e *Engine) SectionRules() []*Compiled { return e.section }

func (c *Compiled) matches(en *parse.Entry) bool {
	switch c.Scope {
	case "logger":
		if en.Section != parse.SectionLogger {
			return false
		}
	case "logcat":
		if en.Section != parse.SectionLogcat {
			return false
		}
	}
	if c.LevelIn != "" {
		if !strings.Contains(c.LevelIn, en.Level.String()) && !(en.Fatal && strings.Contains(c.LevelIn, "F")) {
			return false
		}
	}
	if c.HasStack != nil && *c.HasStack != en.HasStack {
		return false
	}
	if c.tag != nil && !c.tag.MatchString(en.Tag) {
		return false
	}
	if c.msg != nil || c.except != nil {
		text := en.Msg
		if c.MatchContinuations {
			text = folded(en)
		}
		if c.msg != nil && !c.msg.MatchString(text) {
			return false
		}
		if c.except != nil && c.except.MatchString(text) {
			return false
		}
	}
	return true
}

// folded is the entry's full text, first line and continuations.
func folded(en *parse.Entry) string {
	if len(en.Lines) <= 1 {
		return en.Msg
	}
	var b strings.Builder
	b.WriteString(en.Msg)
	for _, ln := range en.Lines[1:] {
		b.WriteByte('\n')
		b.WriteString(ln.Text)
	}
	return b.String()
}

// SeverityFor is the severity a rule assigns to an entry: exception rules
// map the level (§8.2: E high, W medium, else low); every other rule uses
// its own.
func (c *Compiled) SeverityFor(en *parse.Entry) string {
	if c.Kind == "exception" {
		switch en.Level.String() {
		case "E":
			return "high"
		case "W":
			return "medium"
		}
		return "low"
	}
	return c.Severity
}

// MatchSection reports whether a section-scope rule fires on a prefix
// section: the tag pattern names the section title; the message pattern
// runs over the body, and without one the body must be present and not
// "None".
func (c *Compiled) MatchSection(title, body string) bool {
	if c.tag != nil && !c.tag.MatchString(title) {
		return false
	}
	body = strings.TrimSpace(body)
	if c.except != nil && c.except.MatchString(body) {
		return false
	}
	if c.msg != nil {
		return c.msg.MatchString(body)
	}
	return body != "" && !strings.EqualFold(body, "None")
}

// Builtins are the §8.2 rules: the nine Android ones of task 5.3, the
// six iOS ones of 5.3i and the three Android ones of 10.1, seeded at
// start (SeedRules writes whichever are missing). Rules whose match is Android grammar carry platform android,
// iOS shapes carry ios; the two whose predicates are shape only (a stack,
// a level) apply to every platform. §8.2's "or a logcat entry with the
// fatal flag" clause of the Java-crash rule lives in the native-crash
// rule as level F, since one row cannot OR its predicates.
//
// The iOS shapes come from docs/reference/ios-debuglog-anatomy.md §9–10
// and the 5.21.0.54 source. There is no iOS row for native crashes,
// hangs or watchdog kills: they leave nothing in the log (anatomy §9),
// and an uncaught exception is logged only by builds with the handler
// compiled in.
func Builtins() []store.Rule {
	yes, no := true, false
	const android, ios = "android", "ios"
	rules := []store.Rule{
		{Name: "Java crash", Kind: "crash", Scope: "both", Platform: android, TagRegex: "AndroidRuntime", MsgRegex: "FATAL EXCEPTION", Severity: "critical"},
		{Name: "Native crash", Kind: "crash", Scope: "logcat", Platform: android, LevelIn: "F", MsgRegex: `^\*\*\* \*\*\* \*\*\*|signal \d+ \(SIG`, Severity: "critical"},
		{Name: "ANR", Kind: "anr", Scope: "logcat", Platform: android, MsgRegex: "ANR in ", Severity: "critical"},
		{Name: "Blocked threads", Kind: "blocked", Scope: "section", Platform: android, TagRegex: "BLOCKED THREADS", Severity: "high"},
		{Name: "Exception with stack", Kind: "exception", Scope: "logger", HasStack: &yes, Severity: "high"},
		{Name: "Error line", Kind: "error", Scope: "both", LevelIn: "E", HasStack: &no, MsgExcludeRegex: androidSystemNoise, Severity: "medium"},
		{Name: "Job failed", Kind: "rule", Scope: "logger", Platform: android, TagRegex: "JobRunner", MsgRegex: "Job failed", Severity: "low"},
		{Name: "Job permanently failed", Kind: "rule", Scope: "logger", Platform: android, TagRegex: "JobRunner", MsgRegex: "Job failed with a permanent", Severity: "medium"},
		{Name: "WebSocket disconnect storm", Kind: "rule", Scope: "logger", Platform: android, TagRegex: "SignalWebSocket", MsgRegex: "Disconnected", MinCount: 10, Severity: "low"},
		// the shapes the real oracle shows behind "messages arrive late unless
		// I open the app" (task 10.1): a job that ran past its lifespan gives
		// up for good, the push registration job says so on the next line
		// under its obfuscated class as the tag (so the message alone), and
		// the websocket is opened again and again
		{Name: "Job lifespan exceeded", Kind: "rule", Scope: "logger", Platform: android, TagRegex: "JobRunner", MsgRegex: "Failing after surpassing its lifespan", Severity: "low"},
		{Name: "Push registration failed", Kind: "rule", Scope: "logger", Platform: android, MsgRegex: `^GCM reregistration failed`, Severity: "medium"},
		{Name: "WebSocket reconnect churn", Kind: "rule", Scope: "logger", Platform: android, TagRegex: "IncomingMessageObserver", MsgRegex: `^Making websocket connection`, MinCount: 10, Severity: "low"},
		// iOS (5.3i)
		{Name: "Uncaught exception", Kind: "crash", Scope: "logger", Platform: ios, TagRegex: "AppDelegate", MsgRegex: `^exception: `, Severity: "critical"},                                  // AppDelegate.m uncaughtExceptionHandler, folded with its stack (anatomy §9)
		{Name: "Assertion failed", Kind: "rule", Scope: "logger", Platform: ios, LevelIn: "E", MsgRegex: `^Assertion failed`, Severity: "medium"},                                             // owsFailDebug in a release build (anatomy §9)
		{Name: "Decryption failure", Kind: "rule", Scope: "logger", Platform: ios, TagRegex: "OWSMessageDecrypter", MsgRegex: `^Error while decrypting`, Severity: "medium"},                  // OWSMessageDecrypter.swift:293
		{Name: "Message processing failed", Kind: "rule", Scope: "logger", Platform: ios, TagRegex: "MessageProcessor|OWSWebSocket", MsgRegex: `^Failed to process message`, Severity: "low"}, // MessageProcessor.swift, OWSWebSocket.swift:543
		{Name: "Attachment download failed", Kind: "rule", Scope: "logger", Platform: ios, TagRegex: "OWSAttachmentDownloads", MsgRegex: `^Attachment download failed`, Severity: "low"},      // OWSAttachmentDownloads.swift:464
		{Name: "WebSocket failure storm", Kind: "rule", Scope: "logger", Platform: ios, TagRegex: "OWSWebSocket", MsgRegex: `^Websocket did fail`, MinCount: 10, Severity: "low"},             // OWSWebSocket.swift:1355; the counterpart of the Android storm
	}
	for i := range rules {
		rules[i].Enabled, rules[i].Builtin = true, true
		if rules[i].MinCount == 0 {
			rules[i].MinCount = 1
		}
	}
	return rules
}

// androidSystemNoise is what Android and its libraries write at E inside
// a healthy app's process, which the "Error line" built-in leaves alone
// (task 10.4): one anchored message per line, with who writes it. It is a
// list of messages and not of tags on purpose: ART logs the jdwp line
// under the app's own process name, and under that name it also logs an
// out-of-memory error that must still count.
var androidSystemNoise = strings.Join([]string{
	`^Not starting debugger since process cannot load the jdwp agent`, // ART, at every start of a build that is not debuggable
	`^Unable to cancel authentication\. BiometricFragment not found`,  // androidx.biometric, a prompt closed before it showed
}, "|")

func has(set []string, v string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}
