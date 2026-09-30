package web

import (
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/store"
)

// TestHeaderUsesTheConfiguredAppName (task 10.7): with SIFT_APP_NAME set,
// a report's title and header put that name before the app version, and
// the settings page lists it; without a name the version stands alone.
func TestHeaderUsesTheConfiguredAppName(t *testing.T) {
	s, c := newPipelineServerWith(t, func(cfg *config.Config) { cfg.AppName = "App Chats" })
	id := uploadMock(t, s, c)
	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	const want = "samsung SM-G988B · Android 13 · App Chats 5.24.7.40 (9309)"
	if strings.Count(page, want) < 2 {
		t.Errorf("the title and the header should both read %q", want)
	}
	if strings.Contains(page, "Signal 5.24.7.40") {
		t.Error("the page still names Signal")
	}
	settings := readBody(do(t, s, "GET", "/settings", opts{cookie: c}))
	if !strings.Contains(settings, "SIFT_APP_NAME") || !strings.Contains(settings, "App Chats") {
		t.Error("the settings page does not list SIFT_APP_NAME and its value")
	}

	sub := &store.Submission{Manufacturer: "samsung", Model: "SM-G988B", OSVersion: "13", Platform: "android", AppVersion: "5.24.7.40", AppVersionCode: 9309}
	if got := heading(sub, ""); got != "samsung SM-G988B · Android 13 · 5.24.7.40 (9309)" {
		t.Errorf("heading with no name = %q", got)
	}
}
