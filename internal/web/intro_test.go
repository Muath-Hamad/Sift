package web

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/config"
)

// TestEveryPageSaysWhatItIsFor is task 11.2: each page opens with one
// sentence under its title saying what it is for, the pages with more to
// explain fold a "How it works" note under it, and each report tab says
// in a line what it shows (the log tabs in their tooltip).
func TestEveryPageSaysWhatItIsFor(t *testing.T) {
	s, c := newPipelineServer(t)
	if _, err := s.deps.DB.SeedRules(context.Background(), analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	android := uploadMock(t, s, c)
	ios := uploadFile(t, s, c, iosMockZipPath)
	var sig int64
	queryRow(t, s, []any{&sig}, `SELECT id FROM signatures WHERE tag = 'p' AND level = 'W' AND is_exception = 1`)

	for _, p := range []struct {
		path string
		want []string
	}{
		{"/", []string{
			`<p class="subtitle">Debug-log reports from your testers and users, newest first.</p>`,
			`<details class="intro" data-intro="submissions">`, "How this page works",
			"<strong>Upload reports</strong> takes up to twenty at once",
		}},
		{"/analysis", []string{
			`<p class="subtitle">What recurs across the reports: the problems, the exceptions, the busiest tags and each version.</p>`,
			`<details class="intro" data-intro="analysis">`, "How to read this page",
			"Sift groups lines by their <strong>signature</strong>", "and to <strong>Mute</strong> it",
		}},
		{fmt.Sprintf("/signatures/%d", sig), []string{
			`<p class="page-lead">One kind of line, followed across every report that has it`,
		}},
		{"/rules", []string{
			`<p class="subtitle">Rules decide what Sift flags as a problem in a report.</p>`,
			`<details class="intro" data-intro="rules">`, "How rules work",
			"Every match becomes an <strong>event</strong> with the rule's <strong>severity</strong>",
			"<strong>Built-in</strong> rules come with Sift", "<strong>Clone</strong> it to change a copy of your own",
			"<strong>Apply to existing submissions</strong> checks the older reports again",
		}},
		{"/settings", []string{
			`<p class="subtitle">How this Sift is set up, what it stores, and upkeep for every report.</p>`,
			`<details class="intro" data-intro="settings">`,
			"Configuration is read from environment variables at start; there is nothing to edit here.",
			"<strong>Rescan all</strong> runs the rules again on every report",
		}},
		{"/submissions/" + android, []string{
			`title="Every line the app wrote, oldest first, coloured by level">Log</button>`,
			`title="Android's own system log for the same minutes, with other apps' lines">Logcat</button>`,
			`<p class="tab-intro">The problems the rules found in this report, in the order the log wrote them.`,
			"<em>Dismiss</em> marks one as checked",
			`<p class="tab-intro">The parts of the report around the log: the device and system (SYSINFO)`,
			`<p class="tab-intro">How long app start-up and common actions took on this device, in milliseconds`,
			`<p class="tab-intro">What the log says about the phone and the app build that wrote it: the model, Android, whether messages can reach the phone`,
		}},
		{"/submissions/" + ios, []string{
			`<p class="tab-intro">The facts each app launch writes into the log (LAUNCH)`,
		}},
	} {
		body := readBody(do(t, s, "GET", p.path, opts{cookie: c}))
		for _, want := range p.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %s", p.path, want)
			}
		}
	}
	// the iOS report is not told about Android's sections, nor the other way
	if body := readBody(do(t, s, "GET", "/submissions/"+ios, opts{cookie: c})); strings.Contains(body, "(SYSINFO)") {
		t.Error("the iOS report's Sections tab describes Android's sections")
	}
}

// TestIntroductionsTellAViewerOnlyWhatItCanDo: a viewer is not told about
// the admin's buttons — Upload, Mute, Dismiss.
func TestIntroductionsTellAViewerOnlyWhatItCanDo(t *testing.T) {
	s, c := newPipelineServerWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	id := uploadMock(t, s, c)
	for path, absent := range map[string]string{
		"/":                  "<strong>Upload reports</strong>",
		"/analysis":          "<strong>Mute</strong>",
		"/submissions/" + id: "<em>Dismiss</em>",
	} {
		body := readBody(do(t, s, "GET", path, opts{}))
		if !strings.Contains(body, `class="intro"`) && !strings.Contains(body, `class="tab-intro"`) {
			t.Errorf("a viewer's %s has no introduction", path)
		}
		if strings.Contains(body, absent) {
			t.Errorf("a viewer's %s explains %s, which it cannot use", path, absent)
		}
	}
}
