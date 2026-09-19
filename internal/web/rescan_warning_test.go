package web

import (
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/config"
)

const rescanWarning = "Rescanning re-creates events: dismissals and their notes are cleared. Mutes stay."

// TestRescanTriggersWarnThatDismissalsAreCleared pins 8.7 (SIF-83, owner:
// warn and waive): a rescan deletes and rewrites a submission's events, so
// each of its three triggers — Rules › Apply to existing submissions,
// Settings › Rescan all, a submission's Rescan — carries the sentence for
// the admin, and a viewer, who has no trigger, sees none of it.
func TestRescanTriggersWarnThatDismissalsAreCleared(t *testing.T) {
	s, c := newPipelineServerWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	id := uploadMock(t, s, c)
	waitReady(t, s, id)

	for _, p := range []struct{ path, trigger string }{
		{"/rules", "Apply to existing submissions"},
		{"/settings", "Rescan all"},
		{"/submissions/" + id, `/submissions/` + id + `/rescan"`},
	} {
		body := readBody(do(t, s, "GET", p.path, opts{cookie: c}))
		if !strings.Contains(body, p.trigger) {
			t.Fatalf("the admin's %s lacks its rescan trigger %q", p.path, p.trigger)
		}
		if strings.Count(body, rescanWarning) != 1 {
			t.Errorf("the admin's %s shows the rescan warning %d times, want once beside %q", p.path, strings.Count(body, rescanWarning), p.trigger)
		}
	}

	viewer := readBody(do(t, s, "GET", "/submissions/"+id, opts{}))
	if strings.Contains(viewer, "/rescan\"") || strings.Contains(viewer, "data-rescan-warning") {
		t.Error("a viewer's report page shows the rescan trigger or its warning")
	}
}

// TestSettingsWithoutWorkersShowsNoRescanWarning: with no worker pool the
// Settings page has no Rescan all, so it has nothing to warn about.
func TestSettingsWithoutWorkersShowsNoRescanWarning(t *testing.T) {
	s := newTestServer(t)
	if s.deps.Pipeline != nil {
		t.Skip("the plain test server has a pipeline; the case is covered elsewhere")
	}
	body := readBody(do(t, s, "GET", "/settings", opts{cookie: login(t, s)}))
	if strings.Contains(body, "rescan-all") || strings.Contains(body, "data-rescan-warning") {
		t.Error("settings without workers offers Rescan all or its warning")
	}
}
