package store

import (
	"context"
	"reflect"
	"testing"
)

// seedDrill files five parsed reports and a failed one, with events of
// every tile's kinds, and sets their counters the way the analyzer does:
//
//	01A  android 5.24.7 Android 13  SM-G988B  uploaded 1000  crash (muted sig) · ANR on logcat · error · exception (dismissed)
//	01B  android 5.24.8 Android 14  Pixel 8   uploaded 2000  crash over a whole section · three errors
//	01C  ios     7.1    iOS 17.2    iPhone15  uploaded 3000  crash · exception
//	01D  android 5.24.7 Android 13  SM-G988B  uploaded 4000  failed: its crash counts nowhere
//	01E  ios     7.1    iOS 13      iPhone15  uploaded 5000  no events
func seedDrill(t *testing.T, db *DB) int64 {
	t.Helper()
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	w := db.Writer()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := w.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, s := range []struct {
		id, platform, status, version, os, maker, model string
		at                                              int64
	}{
		{"01A", "android", "ready", "5.24.7", "13", "samsung", "SM-G988B", 1000},
		{"01B", "android", "ready", "5.24.8", "14", "Google", "Pixel 8", 2000},
		{"01C", "ios", "ready", "7.1", "17.2", "Apple", "iPhone15", 3000},
		{"01D", "android", "failed", "5.24.7", "13", "samsung", "SM-G988B", 4000},
		{"01E", "ios", "ready", "7.1", "13", "Apple", "iPhone15", 5000},
	} {
		exec(`INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, platform, parse_status,
			app_version, os_version, manufacturer, model) VALUES (?, ?, ?, 'text', ?, 1, ?, ?, ?, ?, ?, ?)`,
			s.id, s.at, s.id+".txt", s.id, s.platform, s.status, s.version, s.os, s.maker, s.model)
	}
	rule, err := db.InsertRule(ctx, Rule{Name: "Java crash", Kind: "crash", Scope: "both", Severity: "critical", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO signatures (id, hash, section, level, tag, normalized, sample, muted) VALUES (21, 'hc', 0, 'E', 'AndroidRuntime', 'FATAL', 'FATAL', 1)`)
	exec(`INSERT INTO events (submission_id, rule_id, kind, severity, section, line_start, line_end, signature_id, summary, dismissed) VALUES
		('01A', ?, 'crash', 'critical', 0, 10, 14, 21, 'FATAL EXCEPTION: main', 0),
		('01A', NULL, 'anr', 'critical', 1, 5, 5, NULL, 'ANR in com.example', 0),
		('01A', NULL, 'error', 'medium', 0, 20, 20, NULL, 'Job failed', 0),
		('01A', NULL, 'exception', 'high', 0, 30, 33, NULL, 'IOException', 1),
		('01B', NULL, 'crash', 'critical', 0, 0, 0, NULL, 'TOMBSTONE: whole section', 0),
		('01B', NULL, 'error', 'medium', 0, 7, 7, NULL, 'e1', 0),
		('01B', NULL, 'error', 'medium', 0, 8, 8, NULL, 'e2', 0),
		('01B', NULL, 'error', 'medium', 0, 9, 9, NULL, 'e3', 0),
		('01C', NULL, 'crash', 'critical', 0, 40, 41, NULL, 'exception: NSInvalidArgument', 0),
		('01C', NULL, 'exception', 'high', 0, 50, 52, NULL, 'NSError', 0),
		('01D', NULL, 'crash', 'critical', 0, 3, 3, NULL, 'not counted', 0)`, rule)
	tx, err := w.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"01A", "01B", "01C", "01D", "01E"} {
		if err := recountEvents(ctx, tx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return rule
}

// TestDrillDownTotalsAreTheTiles is 12.5's acceptance in the store: under
// every analysis filter, the reports the drill-down lists and the events
// it counts are the summary's With crashes and Crashes, Errors and
// Exceptions — dismissed and muted events included, as the counters
// include them, and Show muted changing neither.
func TestDrillDownTotalsAreTheTiles(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	seedDrill(t, db)

	filters := map[string]AnalysisFilter{
		"none":         {},
		"android":      {Platform: "android"},
		"ios":          {Platform: "ios"},
		"version":      {Version: "5.24.7"},
		"os":           {OS: "14"},
		"device":       {Device: "iPhone15"},
		"from":         {From: 1500},
		"to":           {To: 2500},
		"window":       {From: 1500, To: 2500},
		"show muted":   {ShowMuted: true},
		"nothing":      {Version: "9.9.9"},
		"ios and 13":   {Platform: "ios", OS: "13"},
		"android 13":   {Platform: "android", OS: "13"},
		"muted+narrow": {Platform: "android", ShowMuted: true},
	}
	for name, f := range filters {
		sum, err := db.Summary(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			tile          string
			reports, evts int64
		}{
			{"crash", sum.WithCrashes, sum.Crashes},
			{"error", -1, sum.Errors},
			{"exception", -1, sum.Exceptions},
		} {
			page, err := db.DrillDown(ctx, f, DrillQuery{Kinds: TileKinds(c.tile), Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			if page.EventTotal != c.evts {
				t.Errorf("%s, %s: %d events, the tile says %d", name, c.tile, page.EventTotal, c.evts)
			}
			if c.reports >= 0 && page.ReportTotal != c.reports {
				t.Errorf("%s, %s: %d reports, the tile says %d", name, c.tile, page.ReportTotal, c.reports)
			}
			// the page lists what the totals count
			var listed int64
			for _, r := range page.Reports {
				listed += int64(len(r.Events))
				if len(r.Events) != r.Count {
					t.Errorf("%s, %s: report %s carries %d of its %d events", name, c.tile, r.Submission.ID, len(r.Events), r.Count)
				}
			}
			if int64(len(page.Reports)) != page.ReportTotal || listed != page.EventTotal {
				t.Errorf("%s, %s: lists %d reports and %d events, counts %d and %d", name, c.tile, len(page.Reports), listed, page.ReportTotal, page.EventTotal)
			}
		}
	}
}

// TestDrillDownFiltersAndPages: each filter narrows the list to the
// reports it names, newest upload first; a page holds Limit reports and
// the totals stay those of every page; each report carries PerReport of
// its events in line order, its rule's name and its signature's mute.
func TestDrillDownFiltersAndPages(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	seedDrill(t, db)
	crash := TileKinds("crash")
	ids := func(p DrillPage) []string {
		var out []string
		for _, r := range p.Reports {
			out = append(out, r.Submission.ID)
		}
		return out
	}

	for name, c := range map[string]struct {
		f    AnalysisFilter
		want []string
	}{
		"every report, newest first": {AnalysisFilter{}, []string{"01C", "01B", "01A"}},
		"platform":                   {AnalysisFilter{Platform: "android"}, []string{"01B", "01A"}},
		"version":                    {AnalysisFilter{Version: "5.24.7"}, []string{"01A"}},
		"os":                         {AnalysisFilter{OS: "17.2"}, []string{"01C"}},
		"device":                     {AnalysisFilter{Device: "Pixel 8"}, []string{"01B"}},
		"from":                       {AnalysisFilter{From: 2000}, []string{"01C", "01B"}},
		"to (exclusive)":             {AnalysisFilter{To: 2000}, []string{"01A"}},
		"nothing matches":            {AnalysisFilter{Device: "Nokia 3310"}, nil},
	} {
		page, err := db.DrillDown(ctx, c.f, DrillQuery{Kinds: crash})
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(page); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: reports %v, want %v", name, got, c.want)
		}
	}

	// paging: one report a page, the totals unchanged
	var walked []string
	for off := 0; off < 4; off++ {
		page, err := db.DrillDown(ctx, AnalysisFilter{}, DrillQuery{Kinds: crash, Limit: 1, Offset: off})
		if err != nil {
			t.Fatal(err)
		}
		if page.ReportTotal != 3 || page.EventTotal != 4 {
			t.Errorf("page at %d: totals %d reports, %d events, want 3 and 4", off, page.ReportTotal, page.EventTotal)
		}
		if len(page.Reports) > 1 {
			t.Fatalf("page at %d holds %d reports, want at most 1", off, len(page.Reports))
		}
		walked = append(walked, ids(page)...)
	}
	if want := []string{"01C", "01B", "01A"}; !reflect.DeepEqual(walked, want) {
		t.Errorf("the pages walk %v, want %v", walked, want)
	}

	// a report's events: in line order, logger before logcat, at most
	// PerReport of them, the count saying how many there are
	page, err := db.DrillDown(ctx, AnalysisFilter{Platform: "android"}, DrillQuery{Kinds: crash})
	if err != nil {
		t.Fatal(err)
	}
	a := page.Reports[1]
	if a.Submission.ID != "01A" || a.Submission.Model != "SM-G988B" || a.Submission.AppVersion != "5.24.7" || a.Count != 2 || len(a.Events) != 2 {
		t.Fatalf("report 01A = %+v", a)
	}
	if e := a.Events[0]; e.Kind != "crash" || e.RuleName != "Java crash" || !e.Muted || e.LineStart != 10 || e.Section != 0 || e.Summary != "FATAL EXCEPTION: main" {
		t.Errorf("01A's first event = %+v, want the muted Java crash on line 10", e)
	}
	if e := a.Events[1]; e.Kind != "anr" || e.Section != 1 || e.LineStart != 5 || e.Muted {
		t.Errorf("01A's second event = %+v, want the ANR on logcat line 5", e)
	}
	if !reflect.DeepEqual(a.ByKind, map[string]int{"crash": 1, "anr": 1}) {
		t.Errorf("01A's events by kind = %v, want a crash and an ANR", a.ByKind)
	}
	errs, err := db.DrillDown(ctx, AnalysisFilter{Device: "Pixel 8"}, DrillQuery{Kinds: TileKinds("error"), PerReport: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(errs.Reports) != 1 || errs.Reports[0].Count != 3 || len(errs.Reports[0].Events) != 2 ||
		errs.Reports[0].Events[0].Summary != "e1" || errs.Reports[0].Events[1].Summary != "e2" {
		t.Errorf("01B's errors, two a report = %+v", errs.Reports)
	}
	exc, err := db.DrillDown(ctx, AnalysisFilter{Version: "5.24.7"}, DrillQuery{Kinds: TileKinds("exception")})
	if err != nil {
		t.Fatal(err)
	}
	if len(exc.Reports) != 1 || len(exc.Reports[0].Events) != 1 || !exc.Reports[0].Events[0].Dismissed {
		t.Errorf("the dismissed exception is not listed, marked: %+v", exc.Reports)
	}

	// an unknown tile has no kinds and lists nothing
	if TileKinds("blocked") != nil {
		t.Error("TileKinds names kinds for a tile that does not exist")
	}
	if none, err := db.DrillDown(ctx, AnalysisFilter{}, DrillQuery{Kinds: TileKinds("nonsense")}); err != nil || len(none.Reports) != 0 || none.EventTotal != 0 {
		t.Errorf("no kinds = %+v, %v", none, err)
	}
}

// TestOSPlatforms names the platforms a bare OS version belongs to, over
// parsed reports only.
func TestOSPlatforms(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	seedDrill(t, db)
	for os, want := range map[string][]string{
		"13":   {"android", "ios"}, // 01A's Android 13 and 01E's iOS 13; 01D failed
		"14":   {"android"},
		"17.2": {"ios"},
		"99":   nil,
	} {
		got, err := db.OSPlatforms(ctx, os)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("OSPlatforms(%q) = %v, want %v", os, got, want)
		}
	}
}
