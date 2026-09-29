package store

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

// TestBuiltinsRefreshAtStart is task 10.4 in the store: a built-in the
// table already holds is brought to the release's definition at start —
// an install from before 0010 gets the "Error line" except pattern —
// while whether it is on stays as the admin left it; an unchanged
// built-in is not touched; a custom rule keeps its own except pattern.
func TestBuiltinsRefreshAtStart(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	no := false
	builtins := []Rule{
		{Name: "Error line", Kind: "error", Scope: "both", LevelIn: "E", HasStack: &no, MsgExcludeRegex: `^Not starting debugger`, Severity: "medium", MinCount: 1, Enabled: true},
		{Name: "Job failed", Kind: "rule", Scope: "logger", Platform: "android", TagRegex: "JobRunner", MsgRegex: "Job failed", Severity: "low", MinCount: 1, Enabled: true},
	}
	if n, err := db.SeedRules(ctx, builtins); err != nil || n != 2 {
		t.Fatalf("first seed = %d %v", n, err)
	}
	rule := func(name string) Rule {
		t.Helper()
		rs, err := db.Rules(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			if r.Name == name {
				return r
			}
		}
		t.Fatalf("no rule %q", name)
		return Rule{}
	}
	if r := rule("Error line"); r.MsgExcludeRegex != `^Not starting debugger` || !r.Builtin {
		t.Fatalf("seeded Error line = %+v", r)
	}

	// an install from before: no except pattern, and the admin turned it off
	if _, err := db.w.ExecContext(ctx, `UPDATE rules SET msg_exclude_regex = NULL, enabled = 0, updated_at = 1 WHERE name = 'Error line'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.w.ExecContext(ctx, `UPDATE rules SET updated_at = 1 WHERE name = 'Job failed'`); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	if n, err := db.SeedRules(ctx, builtins); err != nil || n != 0 {
		t.Fatalf("second seed = %d %v", n, err)
	}
	if r := rule("Error line"); r.MsgExcludeRegex != `^Not starting debugger` || r.Enabled || r.UpdatedAt == 1 {
		t.Errorf("after the start: %+v; want the release's pattern, still off, a new updated_at", r)
	}
	if r := rule("Job failed"); r.UpdatedAt != 1 {
		t.Errorf("an unchanged built-in was rewritten: updated_at %d", r.UpdatedAt)
	}
	if got := logs.String(); strings.Count(got, "a built-in rule changed with this release") != 1 || !strings.Contains(got, `rule="Error line"`) {
		t.Errorf("the start logged:\n%s", got)
	}

	// a custom rule keeps its own except pattern through insert and update
	id, err := db.InsertRule(ctx, Rule{Name: "CDN", Kind: "rule", Scope: "logger", MsgRegex: "cdn", MsgExcludeRegex: "retry", Severity: "low", MinCount: 1, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := db.GetRule(ctx, id); r.MsgExcludeRegex != "retry" {
		t.Errorf("inserted except = %q", r.MsgExcludeRegex)
	}
	if err := db.UpdateRule(ctx, Rule{ID: id, Name: "CDN", Kind: "rule", Scope: "logger", MsgRegex: "cdn", MsgExcludeRegex: "", Severity: "low", MinCount: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if r, _ := db.GetRule(ctx, id); r.MsgExcludeRegex != "" {
		t.Errorf("cleared except = %q", r.MsgExcludeRegex)
	}
}
