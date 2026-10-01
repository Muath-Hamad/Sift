//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/config"
)

// cpImport is an import command that "fetches" the Android mock by copying
// it into the run's folder: cp stands in for mc, which the host does not
// have (11.14).
func cpImport(t *testing.T) func(*config.Config) {
	t.Helper()
	mock, err := filepath.Abs(mockZip)
	if err != nil {
		t.Fatal(err)
	}
	return func(cfg *config.Config) { cfg.MinioCommand = `cp "` + mock + `" "$SIFT_IMPORT_DIR/"` }
}

// TestImportFromMinIO is task 11.14 in the browser: the admin opens Import
// from MinIO, sees the command, imports the last 7 days, and the run reads
// what the command fetched as an upload; the list shows the report.
func TestImportFromMinIO(t *testing.T) {
	s := newSessionWith(t, cpImport(t))
	s.login(t)
	s.click(t, "opening the import", "[data-import-toggle]")
	s.waitFor(t, "the panel", `!document.querySelector("#import").hidden`)
	if got := s.str(t, `document.querySelector("#import .import-cmd code").textContent`); !strings.HasPrefix(got, `cp "`) || !strings.HasSuffix(got, `" "$SIFT_IMPORT_DIR/"`) {
		t.Errorf("the panel shows the command %q", got)
	}
	s.click(t, "the last 7 days", `#import .import-quick button[value="7"]`)
	s.waitFor(t, "the run's summary", `(document.querySelector("#import-run .import-state")?.textContent ?? "").includes("1 added, 0 already here, 0 refused")`)
	s.waitSelector(t, "the file's row", `#import-run .upload-row .result a[href^="/submissions/"]`)
	s.waitSelector(t, "the report on the list", `#submissions-list tr[data-id]`)
	stage(t, s.tab, "imported")
}
