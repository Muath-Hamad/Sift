package web

import (
	"runtime"
	"strings"
	"testing"
)

// TestAboutBuildRow pins 8.9 (n25): the release image has no .git, so the
// commit and its time reach Settings › About › Build through the -ldflags
// stamp. With the stamp the row reads "date time UTC · go version · short
// hash"; without it (go test stamps no vcs.* either) only the toolchain.
func TestAboutBuildRow(t *testing.T) {
	defer func(c, ts string) { buildCommit, buildCommitTime = c, ts }(buildCommit, buildCommitTime)

	buildCommit, buildCommitTime = "", ""
	if got := buildLine(); got != runtime.Version() {
		t.Errorf("unstamped build row = %q, want the Go version alone", got)
	}

	buildCommit = "94325cc4c3999d682ee127dfa4abf18ae018febd"
	buildCommitTime = "2026-09-19T16:21:45+03:00"
	want := "2026-09-19 13:21 UTC · " + runtime.Version() + " · 94325cc"
	if got := buildLine(); got != want {
		t.Errorf("stamped build row = %q, want %q", got, want)
	}

	// the row on the page, as the admin sees it
	s := newTestServer(t)
	body := readBody(do(t, s, "GET", "/settings", opts{cookie: login(t, s)}))
	if !strings.Contains(body, want) {
		t.Errorf("the settings page does not show the stamped build %q", want)
	}

	// a stamp with an unreadable time still names the commit
	buildCommitTime = "yesterday"
	if got := buildLine(); got != runtime.Version()+" · 94325cc" {
		t.Errorf("build row with a bad time = %q", got)
	}
}
