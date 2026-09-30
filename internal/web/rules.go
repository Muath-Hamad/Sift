package web

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/store"
)

// The rules page (§7.6, task 5.5): the table of detectors with a switch
// each, and one inline editor under it. Everything the page can do —
// open the editor, save, clone, delete — answers with the whole
// "rules-pane" fragment, so the row highlight, the table and the notice
// can never disagree with the editor. Toggling swaps its own row.
//
// Routes are §10's: GET /rules, POST /rules, PUT /rules/{id},
// POST /rules/{id}/toggle, DELETE /rules/{id}, POST /rules/{id}/clone.

// savedNotice is §10's copy: editing a rule changes nothing already
// analyzed until the admin says so (§8.4 — rescan is never automatic).
const savedNotice = "Saved. Apply to existing submissions to update past reports."

const deletedNotice = "Rule deleted. Apply to existing submissions to update past reports."

// rulesPageData feeds rules.html.
type rulesPageData struct {
	pageData
	Pane rulesPane
}

// rulesPane is one swap target: the notice, the table and the editor.
type rulesPane struct {
	Rows   []ruleRow
	Custom int       // how many rules are not built-in
	Editor *ruleForm // nil when the editor is closed
	Notice string    // "Saved. …" after a write
}

// ruleRow is one table row.
type ruleRow struct {
	store.Rule
	Match   string // "tag AndroidRuntime, msg FATAL EXCEPTION"
	Editing bool
}

// levelChip is one letter of level_in in the editor's chip row.
type levelChip struct {
	L  string
	On bool
}

// selectOpt is one <option>; Value is what posts, Label what reads.
type selectOpt struct {
	Value, Label string
}

// ruleForm is the editor's state: the values on screen, which after a
// refused save are the ones the admin typed and could not store.
type ruleForm struct {
	ID                 int64 // 0 = a new rule
	Name               string
	Kind               string
	Scope              string
	Platform           string
	Severity           string
	Levels             []levelChip
	TagRegex           string
	MsgRegex           string
	MsgExcludeRegex    string // messages the rule never fires on (10.4)
	HasStack           string // "" any, "yes", "no"
	MatchContinuations bool
	MinCount           string // as typed, so a bad value comes back
	Enabled            bool

	Err   string // the sentence analyze.Validate gave, or a field's own
	Field string // name | tag | msg | except | min | platform | "" for general
	Hint  string // what to do about it, in the editor's action row

	// Recheck is the URL the editor re-validates itself with while it is
	// invalid, so fixing the regex re-enables Save without a round trip
	// the admin has to think about. Empty when the form is valid.
	Recheck string

	Kinds      []selectOpt
	Scopes     []selectOpt
	Severities []selectOpt
	PlatformOf []selectOpt
	CSRF       string
}

// ---------------------------------------------------------------- reads

// rulesPage renders GET /rules. An htmx request gets the pane fragment,
// a plain one the whole page (§10). `?edit=<id>` opens the editor on a
// custom rule and `?edit=new` a blank one; adding `&check=1` rebuilds
// the editor from the values in the query and re-validates them.
func (s *Server) rulesPage(w http.ResponseWriter, r *http.Request) {
	editor := s.editorFor(r)
	htmx := r.Header.Get("HX-Request") == "true"
	// A re-validation replaces the editor and nothing else: the table has
	// not changed, and re-rendering it under the admin's cursor would be
	// work for its own sake.
	if htmx && r.URL.Query().Get("check") == "1" {
		s.renderFragment(w, "rule-editor", rulesPane{Editor: editor})
		return
	}
	pane, err := s.buildPane(r, editor, "")
	if err != nil {
		s.fail(w, "Could not load the rules.", err)
		return
	}
	if htmx {
		s.renderFragment(w, "rules-pane", pane)
		return
	}
	s.renderPage(w, "rules", rulesPageData{
		pageData: pageData{Here: here(r), Admin: auth.IsAdmin(r.Context()), Viewer: auth.IsViewer(r.Context()), Name: auth.NameOf(r.Context()),
			Title:   pageTitles["rules"],
			Nav:     "rules",
			Version: s.deps.Version,
			CSRF:    auth.CSRFToken(auth.TokenFromContext(r.Context())),
		},
		Pane: pane,
	})
}

// editorFor reads the ?edit / ?check pair. An id that names nothing, or
// names a built-in, simply leaves the editor closed.
func (s *Server) editorFor(r *http.Request) *ruleForm {
	if s.deps.DB == nil {
		return nil
	}
	q := r.URL.Query()
	edit := q.Get("edit")
	if !q.Has("edit") || edit == "" {
		return nil
	}
	if q.Get("check") == "1" {
		f := formFromValues(q, s.csrfFor(r))
		f.validate()
		return f
	}
	if edit == "new" {
		return blankForm(s.csrfFor(r))
	}
	id, err := strconv.ParseInt(edit, 10, 64)
	if err != nil {
		return nil
	}
	rule, err := s.deps.DB.GetRule(r.Context(), id)
	if err != nil || rule.Builtin {
		return nil
	}
	return formFromRule(*rule, s.csrfFor(r))
}

// buildPane reads every rule and pairs it with the editor's state.
func (s *Server) buildPane(r *http.Request, editor *ruleForm, notice string) (rulesPane, error) {
	if s.deps.DB == nil { // the test-only wiring with no database
		return rulesPane{}, nil
	}
	rules, err := s.deps.DB.Rules(r.Context())
	if err != nil {
		return rulesPane{}, err
	}
	p := rulesPane{Editor: editor, Notice: notice}
	for _, rule := range rules {
		row := ruleRow{Rule: rule, Match: matchSummary(rule)}
		if editor != nil && editor.ID != 0 && editor.ID == rule.ID {
			row.Editing = true
		}
		if !rule.Builtin {
			p.Custom++
		}
		p.Rows = append(p.Rows, row)
	}
	return p, nil
}

// renderPane answers a rules action. htmx gets the pane; a browser that
// posted the form itself gets a page — the editor again when the rule was
// refused, and otherwise the rules page, because a bare fragment in the
// address bar is a dead end.
func (s *Server) renderPane(w http.ResponseWriter, r *http.Request, editor *ruleForm, notice string) {
	if r.Header.Get("HX-Request") != "true" {
		if editor == nil {
			http.Redirect(w, r, "/rules", http.StatusSeeOther)
			return
		}
		pane, err := s.buildPane(r, editor, notice)
		if err != nil {
			s.fail(w, "Could not load the rules.", err)
			return
		}
		s.renderPage(w, "rules", rulesPageData{
			pageData: pageData{Here: here(r), Admin: auth.IsAdmin(r.Context()), Viewer: auth.IsViewer(r.Context()), Name: auth.NameOf(r.Context()),
				Title: pageTitles["rules"], Nav: "rules",
				Version: s.deps.Version, CSRF: s.csrfFor(r),
			},
			Pane: pane,
		})
		return
	}
	pane, err := s.buildPane(r, editor, notice)
	if err != nil {
		s.fail(w, "Could not load the rules.", err)
		return
	}
	s.renderFragment(w, "rules-pane", pane)
}

func (s *Server) csrfFor(r *http.Request) string {
	return auth.CSRFToken(auth.TokenFromContext(r.Context()))
}

// matchSummary is the Match column: the rule's predicates as one phrase.
func matchSummary(r store.Rule) string {
	var p []string
	if r.TagRegex != "" {
		p = append(p, "tag "+r.TagRegex)
	}
	if r.MsgRegex != "" {
		p = append(p, "msg "+r.MsgRegex)
	}
	if r.LevelIn != "" {
		p = append(p, "level "+r.LevelIn)
	}
	if r.HasStack != nil {
		if *r.HasStack {
			p = append(p, "has stack")
		} else {
			p = append(p, "no stack")
		}
	}
	if r.MatchContinuations {
		p = append(p, "with continuations")
	}
	if r.MinCount > 1 {
		p = append(p, fmt.Sprintf("≥ %d times", r.MinCount))
	}
	if r.Platform != "" {
		p = append(p, r.Platform+" only")
	}
	// last: an except pattern can be long, and the cell truncates (10.4)
	if r.MsgExcludeRegex != "" {
		p = append(p, "except msg "+r.MsgExcludeRegex)
	}
	if len(p) == 0 {
		return "every entry in scope"
	}
	return strings.Join(p, ", ")
}

// --------------------------------------------------------------- writes

// ruleCreate handles POST /rules. A rule that does not validate comes
// straight back into the editor with the compiler's message under the
// field; nothing is written.
func (s *Server) ruleCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.fail(w, "Could not read the form.", err)
		return
	}
	f := formFromValues(r.Form, s.csrfFor(r))
	f.ID = 0
	if !f.validate() {
		s.renderPane(w, r, f, "")
		return
	}
	id, err := s.deps.DB.InsertRule(r.Context(), f.rule())
	if err != nil {
		s.fail(w, "Could not save the rule.", err)
		return
	}
	slog.Info("rule created", "id", id, "name", f.Name)
	w.Header().Set("HX-Trigger", "rules-changed")
	s.renderPane(w, r, nil, savedNotice)
}

// ruleUpdate handles PUT /rules/{id}. Built-ins refuse it (409).
func (s *Server) ruleUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := s.ruleID(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, "Could not read the form.", err)
		return
	}
	f := formFromValues(r.Form, s.csrfFor(r))
	f.ID = id
	if !f.validate() {
		s.renderPane(w, r, f, "")
		return
	}
	switch err := s.deps.DB.UpdateRule(r.Context(), f.rule()); {
	case errors.Is(err, store.ErrBuiltinRule):
		s.ruleConflict(w, "Built-in rules cannot be edited. Clone this one and change the copy.")
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, "There is no rule with that id.")
	case err != nil:
		s.fail(w, "Could not save the rule.", err)
	default:
		slog.Info("rule updated", "id", id, "name", f.Name)
		w.Header().Set("HX-Trigger", "rules-changed")
		s.renderPane(w, r, nil, savedNotice)
	}
}

// ruleDelete handles DELETE /rules/{id}. Built-ins refuse it (409).
func (s *Server) ruleDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := s.ruleID(w, r)
	if !ok {
		return
	}
	switch err := s.deps.DB.DeleteRule(r.Context(), id); {
	case errors.Is(err, store.ErrBuiltinRule):
		s.ruleConflict(w, "Built-in rules cannot be deleted. Turn this one off instead.")
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, "There is no rule with that id.")
	case err != nil:
		s.fail(w, "Could not delete the rule.", err)
	default:
		slog.Info("rule deleted", "id", id)
		w.Header().Set("HX-Trigger", "rules-changed")
		s.renderPane(w, r, nil, deletedNotice)
	}
}

// ruleDeleteConfirm handles GET /rules/{id}/delete-confirm: the inline
// question a rule's Delete asks first, a table row under the rule's own —
// the same shape a submission's delete takes (§10, task 8.22).
func (s *Server) ruleDeleteConfirm(w http.ResponseWriter, r *http.Request) {
	id, ok := s.ruleID(w, r)
	if !ok {
		return
	}
	rule, err := s.deps.DB.GetRule(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, "There is no rule with that id.")
	case err != nil:
		s.fail(w, "Could not load the rule.", err)
	case rule.Builtin:
		s.ruleConflict(w, "Built-in rules cannot be deleted. Turn this one off instead.")
	default:
		s.renderFragment(w, "rule-delete-confirm", rule)
	}
}

// ruleClone handles POST /rules/{id}/clone and opens the editor on the
// copy: cloning is what you do when you want to change something.
func (s *Server) ruleClone(w http.ResponseWriter, r *http.Request) {
	id, ok := s.ruleID(w, r)
	if !ok {
		return
	}
	newID, err := s.deps.DB.CloneRule(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, "There is no rule with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not clone the rule.", err)
		return
	}
	rule, err := s.deps.DB.GetRule(r.Context(), newID)
	if err != nil {
		s.fail(w, "Could not load the cloned rule.", err)
		return
	}
	slog.Info("rule cloned", "from", id, "id", newID, "name", rule.Name)
	w.Header().Set("HX-Trigger", "rules-changed")
	s.renderPane(w, r, formFromRule(*rule, s.csrfFor(r)), "")
}

// ruleToggle handles POST /rules/{id}/toggle and swaps the row it is in.
func (s *Server) ruleToggle(w http.ResponseWriter, r *http.Request) {
	id, ok := s.ruleID(w, r)
	if !ok {
		return
	}
	rule, err := s.deps.DB.GetRule(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, "There is no rule with that id.")
		return
	}
	if err != nil {
		s.fail(w, "Could not load the rule.", err)
		return
	}
	if err := s.deps.DB.SetRuleEnabled(r.Context(), id, !rule.Enabled); err != nil {
		s.fail(w, "Could not turn the rule on or off.", err)
		return
	}
	rule.Enabled = !rule.Enabled
	slog.Info("rule toggled", "id", id, "enabled", rule.Enabled)
	w.Header().Set("HX-Trigger", "rules-changed")
	s.renderFragment(w, "rule-row", ruleRow{Rule: *rule, Match: matchSummary(*rule)})
}

// ruleID reads {id} and answers 404 when it is not a number.
func (s *Server) ruleID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.notFound(w, "There is no rule with that id.")
		return 0, false
	}
	return id, true
}

// ruleConflict is the 409 a built-in gives a write, as one sentence.
func (s *Server) ruleConflict(w http.ResponseWriter, sentence string) {
	s.fragmentStatus(w, http.StatusConflict, "notice", map[string]any{"Kind": "error", "Text": sentence})
}

// ----------------------------------------------------------- the editor

// levelOrder is the chip row: §8.3's five levels plus logcat's fatal
// flag, which analyze.Compile accepts and the native-crash built-in uses.
var levelOrder = []string{"V", "D", "I", "W", "E", "F"}

func blankForm(csrf string) *ruleForm {
	f := &ruleForm{
		Kind: "rule", Scope: "logger", Severity: "medium",
		MinCount: "1", Enabled: true, CSRF: csrf,
	}
	f.fill()
	return f
}

func formFromRule(r store.Rule, csrf string) *ruleForm {
	f := &ruleForm{
		ID: r.ID, Name: r.Name, Kind: r.Kind, Scope: r.Scope, Platform: r.Platform,
		Severity: r.Severity, TagRegex: r.TagRegex, MsgRegex: r.MsgRegex, MsgExcludeRegex: r.MsgExcludeRegex,
		MatchContinuations: r.MatchContinuations, MinCount: strconv.Itoa(max(r.MinCount, 1)),
		Enabled: r.Enabled, CSRF: csrf,
	}
	if r.HasStack != nil {
		if *r.HasStack {
			f.HasStack = "yes"
		} else {
			f.HasStack = "no"
		}
	}
	for _, l := range levelOrder {
		f.Levels = append(f.Levels, levelChip{L: l, On: strings.Contains(r.LevelIn, l)})
	}
	f.fill()
	return f
}

// formFromValues rebuilds the editor from a posted form or from the
// query string of a re-validation.
func formFromValues(v url.Values, csrf string) *ruleForm {
	f := &ruleForm{
		Name: strings.TrimSpace(v.Get("name")), Kind: v.Get("kind"), Scope: v.Get("scope"),
		Platform: v.Get("platform"), Severity: v.Get("severity"),
		TagRegex: v.Get("tag_regex"), MsgRegex: v.Get("msg_regex"), MsgExcludeRegex: v.Get("msg_exclude_regex"), HasStack: v.Get("has_stack"),
		MatchContinuations: v.Get("match_continuations") != "",
		MinCount:           strings.TrimSpace(v.Get("min_count")),
		Enabled:            v.Get("enabled") != "0",
		CSRF:               csrf,
	}
	if f.MinCount == "" {
		f.MinCount = "1"
	}
	on := make(map[string]bool, len(v["level"]))
	for _, l := range v["level"] {
		on[l] = true
	}
	for _, l := range levelOrder {
		f.Levels = append(f.Levels, levelChip{L: l, On: on[l]})
	}
	if id := v.Get("edit"); id != "" && id != "new" {
		f.ID, _ = strconv.ParseInt(id, 10, 64)
	}
	f.fill()
	return f
}

// fill adds the closed vocabularies the selects offer (§8.3).
func (f *ruleForm) fill() {
	if f.Levels == nil {
		for _, l := range levelOrder {
			f.Levels = append(f.Levels, levelChip{L: l})
		}
	}
	for _, k := range analyze.Kinds {
		f.Kinds = append(f.Kinds, selectOpt{k, k})
	}
	for _, s := range analyze.Scopes {
		f.Scopes = append(f.Scopes, selectOpt{s, s})
	}
	for _, s := range analyze.Severities {
		f.Severities = append(f.Severities, selectOpt{s, s})
	}
	for _, p := range analyze.Platforms {
		if p == "" {
			f.PlatformOf = append(f.PlatformOf, selectOpt{"", "any"})
			continue
		}
		f.PlatformOf = append(f.PlatformOf, selectOpt{p, p})
	}
}

// rule is the store row the form describes.
func (f *ruleForm) rule() store.Rule {
	r := store.Rule{
		ID: f.ID, Name: f.Name, Kind: f.Kind, Scope: f.Scope, Platform: f.Platform,
		TagRegex: f.TagRegex, MsgRegex: f.MsgRegex, MsgExcludeRegex: f.MsgExcludeRegex, Severity: f.Severity,
		MatchContinuations: f.MatchContinuations, Enabled: f.Enabled,
	}
	var lv strings.Builder
	for _, c := range f.Levels {
		if c.On {
			lv.WriteString(c.L)
		}
	}
	r.LevelIn = lv.String()
	switch f.HasStack {
	case "yes":
		yes := true
		r.HasStack = &yes
	case "no":
		no := false
		r.HasStack = &no
	}
	r.MinCount, _ = strconv.Atoi(f.MinCount)
	return r
}

// validate reports whether the form can be saved, and if not fills in
// the sentence, the field it belongs under and the hint beside Save.
// The regex messages are the compiler's, through analyze.Validate.
func (f *ruleForm) validate() bool {
	f.Err, f.Field, f.Hint, f.Recheck = "", "", "", ""
	switch {
	case f.Name == "":
		f.refuse("Name is required.", "name")
	case !numeric(f.MinCount):
		f.refuse("Minimum count must be a whole number.", "min")
	default:
		if err := analyze.Validate(f.rule()); err != nil {
			f.refuse(err.Error(), fieldFor(err.Error()))
		}
	}
	return f.Err == ""
}

func numeric(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// fieldFor places one of analyze.Compile's sentences under a field.
func fieldFor(msg string) string {
	switch {
	case strings.HasPrefix(msg, "Message pattern:"):
		return "msg"
	case strings.HasPrefix(msg, "Tag pattern:"):
		return "tag"
	case strings.HasPrefix(msg, "Except pattern:"):
		return "except"
	case strings.HasPrefix(msg, "Minimum count"):
		return "min"
	case strings.HasPrefix(msg, "Platform"):
		return "platform"
	}
	return ""
}

var fieldHints = map[string]string{
	"name":     "Give the rule a name to save.",
	"tag":      "Fix the tag regex to save.",
	"msg":      "Fix the message regex to save.",
	"except":   "Fix the except regex to save.",
	"min":      "Fix the minimum count to save.",
	"platform": "Choose a platform to save.",
}

func (f *ruleForm) refuse(sentence, field string) {
	f.Err, f.Field = sentence, field
	if f.Hint = fieldHints[field]; f.Hint == "" {
		f.Hint = "Fix the highlighted field to save."
	}
	edit := "new"
	if f.ID != 0 {
		edit = strconv.FormatInt(f.ID, 10)
	}
	f.Recheck = "/rules?edit=" + edit + "&check=1"
}
