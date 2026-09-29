package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/store"
)

// ---- 5.5 rules page ----

// rulesServer is a server whose database holds the nine built-ins.
func rulesServer(t *testing.T) (*Server, *http.Cookie) {
	t.Helper()
	s := newTestServer(t)
	n, err := s.deps.DB.SeedRules(context.Background(), analyze.Builtins())
	if err != nil {
		t.Fatal(err)
	}
	if n != len(analyze.Builtins()) {
		t.Fatalf("seeded %d rules, want %d", n, len(analyze.Builtins()))
	}
	return s, login(t, s)
}

func allRules(t *testing.T, s *Server) []store.Rule {
	t.Helper()
	rules, err := s.deps.DB.Rules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func ruleNamed(t *testing.T, s *Server, name string) store.Rule {
	t.Helper()
	for _, r := range allRules(t, s) {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no rule named %q", name)
	return store.Rule{}
}

// validRule is a form that saves: the mockup's CDN rule, regex fixed.
func validRule() url.Values {
	return url.Values{
		"name":      {"CDN 5xx"},
		"kind":      {"rule"},
		"scope":     {"logger"},
		"severity":  {"medium"},
		"platform":  {"android"},
		"tag_regex": {""},
		"msg_regex": {`cdn.*HTTP 5\d\d`},
		"has_stack": {""},
		"min_count": {"1"},
		"enabled":   {"1"},
		"level":     {"W", "E"},
	}
}

// TestRulesPageListsBuiltins: the page is the §7.6 table — built-in rows
// offer Clone and nothing else, and the empty state names the way in.
func TestRulesPageListsBuiltins(t *testing.T) {
	s, c := rulesServer(t)

	body := readBody(do(t, s, "GET", "/rules", opts{cookie: c}))
	for _, want := range []string{
		"Java crash", "Exception with stack", "Job failed",
		`data-fragment="rules-list"`, `class="switch"`, "built-in", ">Clone<",
		"No custom rules. Clone a built-in or add a new one.",
		"Apply to existing submissions", "New rule",
		"tag AndroidRuntime, msg FATAL EXCEPTION", "has stack",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /rules is missing %q", want)
		}
	}
	for _, unwanted := range []string{">Edit<", ">Delete<"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("GET /rules offers %q on a page with only built-ins", unwanted)
		}
	}

	// An htmx request gets the pane, not the whole document (§10).
	frag := readBody(do(t, s, "GET", "/rules", opts{cookie: c, htmx: true}))
	if !strings.HasPrefix(strings.TrimSpace(frag), `<div id="rules-pane"`) || strings.Contains(frag, "<!doctype") {
		t.Errorf("htmx GET /rules did not answer with the pane fragment: %s", clipBody(frag))
	}

	// A built-in cannot be edited, so ?edit= on one opens nothing.
	java := ruleNamed(t, s, "Java crash")
	if b := readBody(do(t, s, "GET", fmt.Sprintf("/rules?edit=%d", java.ID), opts{cookie: c, htmx: true})); strings.Contains(b, `class="rule-editor"`) {
		t.Error("?edit= on a built-in opened the editor")
	}
}

// TestRuleCreateShowsCompilerMessage is the 5.5 acceptance: an invalid
// regex comes back as the compiler's own sentence, under the field, with
// Save disabled — and nothing is written.
func TestRuleCreateShowsCompilerMessage(t *testing.T) {
	s, c := rulesServer(t)
	before := len(allRules(t, s))

	form := validRule()
	form.Set("msg_regex", `cdn.*HTTP 5\d\d(`)
	res := do(t, s, "POST", "/rules", opts{cookie: c, htmx: true, form: form})
	body := readBody(res)
	if res.StatusCode != 200 {
		t.Fatalf("POST /rules with a bad regex = %d", res.StatusCode)
	}
	for _, want := range []string{
		"Message pattern: missing closing ) in `",
		`id="r-msg"`, `aria-invalid="true"`,
		`class="notice notice-error"`,
		`class="btn btn-primary" disabled>Save`,
		"Fix the message regex to save.",
		`value="cdn.*HTTP 5\d\d("`, // what was typed comes back
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the refused save is missing %q\n%s", want, clipBody(body))
		}
	}
	if res.Header.Get("HX-Trigger") != "" {
		t.Error("a refused save announced rules-changed")
	}
	if n := len(allRules(t, s)); n != before {
		t.Errorf("a rule with a bad regex was written: %d rules, want %d", n, before)
	}

	// An empty name is refused the same way, by the field it belongs to.
	form = validRule()
	form.Set("name", "  ")
	if b := readBody(do(t, s, "POST", "/rules", opts{cookie: c, htmx: true, form: form})); !strings.Contains(b, "Name is required.") {
		t.Errorf("an unnamed rule was not refused by name: %s", clipBody(b))
	}
	if n := len(allRules(t, s)); n != before {
		t.Errorf("an unnamed rule was written: %d rules, want %d", n, before)
	}

	// Fixing it saves, announces the change and says what to do next.
	res = do(t, s, "POST", "/rules", opts{cookie: c, htmx: true, form: validRule()})
	body = readBody(res)
	if res.StatusCode != 200 || res.Header.Get("HX-Trigger") != "rules-changed" {
		t.Fatalf("POST /rules = %d, HX-Trigger %q", res.StatusCode, res.Header.Get("HX-Trigger"))
	}
	if !strings.Contains(body, savedNotice) {
		t.Errorf("a saved rule does not say %q", savedNotice)
	}
	if n := len(allRules(t, s)); n != before+1 {
		t.Fatalf("rules = %d, want %d", n, before+1)
	}
	got := ruleNamed(t, s, "CDN 5xx")
	if got.Builtin || !got.Enabled || got.Platform != "android" || got.LevelIn != "WE" || got.MsgRegex != `cdn.*HTTP 5\d\d` {
		t.Errorf("the saved rule is %+v", got)
	}
	// and the row now offers Edit and Delete, with the empty state gone
	page := readBody(do(t, s, "GET", "/rules", opts{cookie: c}))
	if !strings.Contains(page, ">Edit<") || !strings.Contains(page, ">Delete<") {
		t.Error("the custom row has no Edit/Delete controls")
	}
	if strings.Contains(page, "No custom rules.") {
		t.Error("the empty state is still shown with a custom rule present")
	}
}

// TestRuleEditorRechecks: while the form is invalid it carries the
// re-validation trigger, so fixing the regex re-enables Save without a
// second refused save.
func TestRuleEditorRechecks(t *testing.T) {
	s, c := rulesServer(t)
	q := validRule()
	q.Set("msg_regex", `cdn.*HTTP 5\d\d(`)
	q.Set("edit", "new")
	q.Set("check", "1")

	body := readBody(do(t, s, "GET", "/rules?"+q.Encode(), opts{cookie: c, htmx: true}))
	if !strings.Contains(body, "missing closing )") || !strings.Contains(body, `hx-get="/rules?edit=new&amp;check=1"`) {
		t.Errorf("the invalid editor does not re-validate itself: %s", clipBody(body))
	}
	q.Set("msg_regex", `cdn.*HTTP 5\d\d`)
	body = readBody(do(t, s, "GET", "/rules?"+q.Encode(), opts{cookie: c, htmx: true}))
	if strings.Contains(body, "disabled>Save") || strings.Contains(body, "check=1") {
		t.Errorf("the fixed editor still refuses to save: %s", clipBody(body))
	}
	if n := len(allRules(t, s)); n != len(analyze.Builtins()) {
		t.Errorf("re-validating wrote something: %d rules", n)
	}
}

// TestBuiltinRulesRefuseEditAndDelete: §10 — built-ins reject PUT and
// DELETE, as a sentence with 409.
func TestBuiltinRulesRefuseEditAndDelete(t *testing.T) {
	s, c := rulesServer(t)
	java := ruleNamed(t, s, "Java crash")

	res := do(t, s, "PUT", fmt.Sprintf("/rules/%d", java.ID), opts{cookie: c, htmx: true, form: validRule()})
	body := readBody(res)
	if res.StatusCode != http.StatusConflict || !strings.Contains(body, "Built-in rules cannot be edited.") {
		t.Errorf("PUT on a built-in = %d: %s", res.StatusCode, clipBody(body))
	}
	res = do(t, s, "DELETE", fmt.Sprintf("/rules/%d", java.ID), opts{cookie: c, htmx: true})
	body = readBody(res)
	if res.StatusCode != http.StatusConflict || !strings.Contains(body, "Built-in rules cannot be deleted.") {
		t.Errorf("DELETE on a built-in = %d: %s", res.StatusCode, clipBody(body))
	}
	if again := ruleNamed(t, s, "Java crash"); again.MsgRegex != java.MsgRegex || again.Name != java.Name {
		t.Errorf("the built-in changed: %+v", again)
	}

	// unknown ids are 404, and a plain POST still needs the form token
	if res := do(t, s, "DELETE", "/rules/9999", opts{cookie: c, htmx: true}); res.StatusCode != 404 {
		t.Errorf("DELETE /rules/9999 = %d, want 404", res.StatusCode)
	}
	if res := do(t, s, "POST", "/rules", opts{cookie: c, form: validRule()}); res.StatusCode != 403 {
		t.Errorf("a plain POST without a form token = %d, want 403", res.StatusCode)
	}
}

// TestRuleCloneToggleDelete: a clone is an ordinary custom rule — same
// predicates, editable, switchable and removable.
func TestRuleCloneToggleDelete(t *testing.T) {
	s, c := rulesServer(t)
	java := ruleNamed(t, s, "Java crash")

	res := do(t, s, "POST", fmt.Sprintf("/rules/%d/clone", java.ID), opts{cookie: c, htmx: true})
	body := readBody(res)
	if res.StatusCode != 200 || res.Header.Get("HX-Trigger") != "rules-changed" {
		t.Fatalf("clone = %d, HX-Trigger %q", res.StatusCode, res.Header.Get("HX-Trigger"))
	}
	clone := ruleNamed(t, s, "Copy of Java crash")
	if clone.Builtin || !clone.Enabled || clone.Kind != java.Kind || clone.Scope != java.Scope ||
		clone.Platform != java.Platform || clone.TagRegex != java.TagRegex || clone.MsgRegex != java.MsgRegex ||
		clone.Severity != java.Severity {
		t.Fatalf("the clone differs from its original:\n clone %+v\n orig  %+v", clone, java)
	}
	// the copy is offered for editing straight away
	for _, want := range []string{
		"Copy of Java crash",
		fmt.Sprintf(`hx-put="/rules/%d"`, clone.ID),
		fmt.Sprintf(`hx-get="/rules/%d/delete-confirm"`, clone.ID), // Delete asks first (8.22)
		`class="editing "`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the cloned row/editor is missing %q\n%s", want, clipBody(body))
		}
	}

	// editing the copy is allowed where editing the original was not
	form := validRule()
	form.Set("name", "Java crash, ours")
	res = do(t, s, "PUT", fmt.Sprintf("/rules/%d", clone.ID), opts{cookie: c, htmx: true, form: form})
	if res.StatusCode != 200 || !strings.Contains(readBody(res), savedNotice) {
		t.Fatalf("PUT on the clone = %d", res.StatusCode)
	}
	edited := ruleNamed(t, s, "Java crash, ours")
	if edited.ID != clone.ID || edited.MsgRegex != `cdn.*HTTP 5\d\d` || edited.Severity != "medium" {
		t.Errorf("the clone did not take the edit: %+v", edited)
	}

	// the switch swaps its own row and flips the stored flag
	res = do(t, s, "POST", fmt.Sprintf("/rules/%d/toggle", clone.ID), opts{cookie: c, htmx: true})
	body = readBody(res)
	if res.StatusCode != 200 || !strings.Contains(body, `aria-checked="false"`) || !strings.Contains(body, "muted-row") {
		t.Errorf("toggle = %d: %s", res.StatusCode, clipBody(body))
	}
	if strings.Contains(body, `id="rules-pane"`) {
		t.Error("toggle swapped the whole pane instead of its row")
	}
	if r, err := s.deps.DB.GetRule(context.Background(), clone.ID); err != nil || r.Enabled {
		t.Errorf("toggle did not disable the rule: %+v (%v)", r, err)
	}
	if b := readBody(do(t, s, "POST", fmt.Sprintf("/rules/%d/toggle", clone.ID), opts{cookie: c, htmx: true})); !strings.Contains(b, `aria-checked="true"`) {
		t.Error("toggling back did not re-enable the rule")
	}

	// and it can be deleted
	res = do(t, s, "DELETE", fmt.Sprintf("/rules/%d", clone.ID), opts{cookie: c, htmx: true})
	body = readBody(res)
	if res.StatusCode != 200 || res.Header.Get("HX-Trigger") != "rules-changed" || !strings.Contains(body, deletedNotice) {
		t.Fatalf("DELETE on the clone = %d: %s", res.StatusCode, clipBody(body))
	}
	if _, err := s.deps.DB.GetRule(context.Background(), clone.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the deleted rule is still there: %v", err)
	}
	if n := len(allRules(t, s)); n != len(analyze.Builtins()) {
		t.Errorf("rules after the delete = %d, want %d", n, len(analyze.Builtins()))
	}
}

func clipBody(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= 700 {
		return s
	}
	return s[:700] + "…"
}

// TestRuleExceptField (task 10.4): the editor's "Except messages" field
// saves and reloads with the rule, a pattern that does not compile comes
// back under that field with Save disabled, and the Match column says
// what the rule leaves alone — the Error line built-in's Android noise
// included.
func TestRuleExceptField(t *testing.T) {
	s, c := rulesServer(t)

	form := validRule()
	form.Set("msg_exclude_regex", `retry(`)
	body := readBody(do(t, s, "POST", "/rules", opts{cookie: c, htmx: true, form: form}))
	for _, want := range []string{
		"Except pattern: missing closing ) in `retry(`.",
		`id="r-except" name="msg_exclude_regex" value="retry("`,
		"Fix the except regex to save.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the refused save lacks %q\n%s", want, clipBody(body))
		}
	}
	if !strings.Contains(between(body, `id="r-except"`, "</div>"), `aria-invalid="true"`) {
		t.Error("the except field is not marked invalid")
	}

	form.Set("msg_exclude_regex", `retryable`)
	res := do(t, s, "POST", "/rules", opts{cookie: c, htmx: true, form: form})
	if res.StatusCode != 200 || res.Header.Get("HX-Trigger") == "" {
		t.Fatalf("saving a rule with an except pattern = %d", res.StatusCode)
	}
	var saved store.Rule
	for _, r := range allRules(t, s) {
		if r.Name == "CDN 5xx" {
			saved = r
		}
	}
	if saved.MsgExcludeRegex != "retryable" {
		t.Fatalf("saved except = %q", saved.MsgExcludeRegex)
	}
	edit := readBody(do(t, s, "GET", "/rules?edit="+strconv.FormatInt(saved.ID, 10), opts{cookie: c, htmx: true}))
	if !strings.Contains(edit, `name="msg_exclude_regex" value="retryable"`) {
		t.Error("the editor does not reload the except pattern")
	}
	page := readBody(do(t, s, "GET", "/rules", opts{cookie: c}))
	if !strings.Contains(page, "except msg retryable") || !strings.Contains(page, "except msg ^Not starting debugger since process cannot load the jdwp agent") {
		t.Errorf("the Match column does not show the except patterns")
	}
}
