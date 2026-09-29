package analyze

import (
	"context"
	"testing"

	"github.com/Muath-Hamad/sift/internal/store"
)

// TestVersionsALogCarries is task 10.5: the Android oracle's LOGGER runs
// on 5.24.7.37 from line 669 and on 5.24.7.40 from line 1017, after a
// restart; the iOS mock is one launch of one version. A rescan writes the
// same.
func TestVersionsALogCarries(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	sub := h.ingest(t, "mock.txt", readFile(t, mockPath))
	check := func(what string, got []store.VersionStart, want ...store.VersionStart) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: versions %+v, want %+v", what, got, want)
		}
		for i := range want {
			if got[i].Version != want[i].Version || got[i].Line != want[i].Line || got[i].TSMs == 0 {
				t.Errorf("%s: version %d = %+v, want %+v with its time", what, i, got[i], want[i])
			}
		}
	}
	check("the oracle", sub.Versions, store.VersionStart{Version: "5.24.7.37", Line: 669}, store.VersionStart{Version: "5.24.7.40", Line: 1017})
	if err := h.an.Analyze(ctx, sub.ID); err != nil {
		t.Fatal(err)
	}
	again, _ := h.db.GetSubmission(ctx, sub.ID)
	check("the oracle after a rescan", again.Versions, store.VersionStart{Version: "5.24.7.37", Line: 669}, store.VersionStart{Version: "5.24.7.40", Line: 1017})

	ios := h.ingest(t, "ios.txt", readFile(t, iosMockPath))
	if len(ios.Versions) != 1 || ios.Versions[0].Version != ios.AppVersion {
		t.Errorf("the iOS mock carries %+v, want its one version %s", ios.Versions, ios.AppVersion)
	}
}

// TestVersionsInTime: an iOS report joins its logs file by file, so a
// rolled file from before an update can come after the newer one; the
// versions read in the order they first wrote. Without every time, the
// file's order stands.
func TestVersionsInTime(t *testing.T) {
	joined := []store.VersionStart{{Version: "5.21.27", Line: 2, TSMs: 2000}, {Version: "5.21.26", Line: 900, TSMs: 1000}}
	if got := versionsInTime(joined); got[0].Version != "5.21.26" || got[1].Version != "5.21.27" || joined[0].Version != "5.21.27" {
		t.Errorf("in time = %+v (and the input must stay as it was: %+v)", got, joined)
	}
	untimed := []store.VersionStart{{Version: "b", Line: 2, TSMs: 2000}, {Version: "a", Line: 9}}
	if got := versionsInTime(untimed); got[0].Version != "b" {
		t.Errorf("without every time = %+v, want the file's order", got)
	}
	if got := versionsInTime(nil); got != nil {
		t.Errorf("no versions = %+v", got)
	}
}
