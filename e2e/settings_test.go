//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestSettings is task 7.3 in a browser: the page shows the variables Sift
// actually reads with the password redacted, and the two buttons work —
// "Rebuild missing indexes" answers a sentence, both when there is nothing
// to do and after a sidecar is corrupted underneath it.
func TestSettings(t *testing.T) {
	s := newSession(t)
	id := s.readyMock(t)

	s.run(t, "opening the settings page", chromedp.Navigate(s.URL+"/settings"))
	s.waitSelector(t, "the settings page", "#rebuild-indexes")

	for _, name := range []string{
		"SIFT_PORT", "SIFT_BIND", "SIFT_DATA_DIR", "SIFT_ADMIN_PASSWORD", "SIFT_SESSION_TTL",
		"SIFT_COOKIE_SECURE", "SIFT_MAX_UPLOAD_MB", "SIFT_PARSE_WORKERS", "SIFT_LOG_LEVEL",
		"SIFT_APP_PACKAGE_PREFIX", "SIFT_IOS_APP_PREFIX",
	} {
		s.mustContain(t, "the configuration table", name)
	}
	s.mustContain(t, "the environment-only sentence", "Configuration is read from environment variables")
	s.mustContain(t, "the storage table", "Signatures")
	s.mustContain(t, "the about table", "built-in")
	// the password cell is redacted, not merely absent from the page text
	pw := s.str(t, `[...document.querySelectorAll("td.kv-k")]`+
		`.find(td => td.textContent === "SIFT_ADMIN_PASSWORD")?.nextElementSibling.textContent`)
	if pw != "•••• (plain)" || strings.Contains(pw, adminPassword) {
		t.Errorf("SIFT_ADMIN_PASSWORD shows %q, want the redacted form", pw)
	}
	stage(t, s.tab, "settings")

	// nothing is broken yet
	s.click(t, "rebuilding the indexes", "#rebuild-indexes")
	s.waitFor(t, "the rebuild answer",
		`document.querySelector("#rebuild-notice")?.textContent.includes("Every index is present.")`)

	// corrupt the sidecar behind the server's back, then ask again
	dir, err := s.Files.SubmissionDir(id)
	if err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(dir, "log.idx")
	raw, err := os.ReadFile(idx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(idx, raw[:64], 0o600); err != nil {
		t.Fatal(err)
	}
	s.click(t, "rebuilding the corrupt index", "#rebuild-indexes")
	s.waitFor(t, "the rebuilt-one answer",
		`document.querySelector("#rebuild-notice")?.textContent.includes("Rebuilt 1 index.")`)
	stage(t, s.tab, "settings-rebuilt")

	// and "Rescan all" reaches the jobs fragment and settles
	s.click(t, "rescanning everything", "#rescan-all")
	s.waitFor(t, "the jobs fragment to settle",
		`document.querySelector("#jobs")?.textContent.includes("All jobs finished.")`)
}
