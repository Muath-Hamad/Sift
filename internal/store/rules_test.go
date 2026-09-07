package store

import (
	"context"
	"errors"
	"testing"
)

// TestRuleWritesRefuseBuiltins covers the 5.5 store surface: a custom
// rule can be rewritten, cloned and removed; a built-in can only be
// switched off, and says so.
func TestRuleWritesRefuseBuiltins(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	yes := true
	builtin := Rule{
		Name: "Java crash", Kind: "crash", Scope: "both", Platform: "android",
		TagRegex: "AndroidRuntime", MsgRegex: "FATAL EXCEPTION", HasStack: &yes,
		Severity: "critical", Enabled: true, Builtin: true, MinCount: 1,
	}
	if _, err := db.SeedRules(ctx, []Rule{builtin}); err != nil {
		t.Fatal(err)
	}
	all, err := db.Rules(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("rules = %d (%v)", len(all), err)
	}
	id := all[0].ID

	// a built-in refuses every write but the switch
	edit := all[0]
	edit.Name = "Mine now"
	if err := db.UpdateRule(ctx, edit); !errors.Is(err, ErrBuiltinRule) {
		t.Errorf("UpdateRule on a built-in = %v, want ErrBuiltinRule", err)
	}
	if err := db.DeleteRule(ctx, id); !errors.Is(err, ErrBuiltinRule) {
		t.Errorf("DeleteRule on a built-in = %v, want ErrBuiltinRule", err)
	}
	if err := db.SetRuleEnabled(ctx, id, false); err != nil {
		t.Errorf("SetRuleEnabled on a built-in = %v, want it to be allowed", err)
	}
	if got, _ := db.GetRule(ctx, id); got.Name != "Java crash" || got.Enabled {
		t.Errorf("the built-in is %+v", got)
	}

	// an unknown id is not found, whichever write names it
	if err := db.DeleteRule(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteRule on an unknown id = %v, want ErrNotFound", err)
	}
	if err := db.UpdateRule(ctx, Rule{ID: 9999, Name: "x", Kind: "rule", Scope: "logger", Severity: "low"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateRule on an unknown id = %v, want ErrNotFound", err)
	}
	if _, err := db.CloneRule(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("CloneRule on an unknown id = %v, want ErrNotFound", err)
	}

	// the copy keeps every predicate and is editable and removable
	cloneID, err := db.CloneRule(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	clone, err := db.GetRule(ctx, cloneID)
	if err != nil {
		t.Fatal(err)
	}
	if clone.Name != "Copy of Java crash" || clone.Builtin || !clone.Enabled ||
		clone.Platform != "android" || clone.TagRegex != "AndroidRuntime" ||
		clone.MsgRegex != "FATAL EXCEPTION" || clone.HasStack == nil || !*clone.HasStack {
		t.Fatalf("the clone is %+v", clone)
	}
	edit = *clone
	edit.Name, edit.Severity, edit.Platform, edit.HasStack, edit.MinCount = "Ours", "low", "", nil, 4
	if err := db.UpdateRule(ctx, edit); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetRule(ctx, cloneID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Ours" || got.Severity != "low" || got.Platform != "" || got.HasStack != nil || got.MinCount != 4 {
		t.Errorf("the edited clone is %+v", got)
	}
	// platform "" means every platform, so it now reaches an iOS log too
	if ios, err := db.RulesFor(ctx, "ios"); err != nil || len(ios) != 1 || ios[0].ID != cloneID {
		t.Errorf("RulesFor(ios) = %+v (%v)", ios, err)
	}
	if err := db.DeleteRule(ctx, cloneID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetRule(ctx, cloneID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the deleted rule is still there: %v", err)
	}
}

// TestQueueCountsWithNoSubmissions: SUM over no rows is NULL, and the
// rules page's rescan button is reachable on a fresh install.
func TestQueueCountsWithNoSubmissions(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	queued, parsing, err := db.QueueCounts(ctx)
	if err != nil || queued != 0 || parsing != 0 {
		t.Fatalf("QueueCounts on an empty database = %d, %d, %v; want 0, 0, nil", queued, parsing, err)
	}
}

// TestSeedRulesWritesOnlyMissingBuiltins: a later release can add
// built-ins (5.3i); seeding then writes the new rows, leaves the old ones
// as the admin set them, and a repeat writes nothing.
func TestSeedRulesWritesOnlyMissingBuiltins(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	a := Rule{Name: "A", Kind: "rule", Scope: "logger", MsgRegex: "a", Severity: "low", Enabled: true, MinCount: 1}
	b := Rule{Name: "B", Kind: "rule", Scope: "logger", MsgRegex: "b", Severity: "low", Enabled: true, MinCount: 1}
	if n, err := db.SeedRules(ctx, []Rule{a}); err != nil || n != 1 {
		t.Fatalf("first seed: n=%d err=%v", n, err)
	}
	all, _ := db.Rules(ctx)
	if err := db.SetRuleEnabled(ctx, all[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if n, err := db.SeedRules(ctx, []Rule{a, b}); err != nil || n != 1 {
		t.Fatalf("seed with one new rule: n=%d err=%v", n, err)
	}
	all, _ = db.Rules(ctx)
	if len(all) != 2 || all[0].Name != "A" || all[0].Enabled || !all[0].Builtin || all[1].Name != "B" || !all[1].Enabled || !all[1].Builtin {
		t.Errorf("rules after the second seed = %+v", all)
	}
	if n, err := db.SeedRules(ctx, []Rule{a, b}); err != nil || n != 0 {
		t.Errorf("third seed: n=%d err=%v", n, err)
	}
	// an admin's own rule with a built-in's name does not count as seeded
	if _, err := db.InsertRule(ctx, Rule{Name: "C", Kind: "rule", Scope: "logger", MsgRegex: "c", Severity: "low", Enabled: true, MinCount: 1}); err != nil {
		t.Fatal(err)
	}
	c := Rule{Name: "C", Kind: "rule", Scope: "logger", MsgRegex: "c", Severity: "low", Enabled: true, MinCount: 1}
	if n, err := db.SeedRules(ctx, []Rule{c}); err != nil || n != 1 {
		t.Errorf("seed beside a same-named admin rule: n=%d err=%v", n, err)
	}
}
