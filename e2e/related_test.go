//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

const jobToken = "JOB::b8e2c4d6-1a3f-4b5c-9d7e-2f4a6b8c0d1e"

// TestRelatedDrawer clicks the JOB:: id inside a log row and checks the
// drawer that opens: the job spec from the JOBS section and the four
// lines in this log that name that id. The real export records no jobs,
// so this runs on the synthetic prefix fixture (see e2e/README.md).
func TestRelatedDrawer(t *testing.T) {
	s := newSession(t)
	s.login(t)
	id := s.uploadZip(t, syntheticRows)
	s.waitReady(t, id)

	// Open the log filtered to warnings. The viewer reads its filters from
	// the URL, so the row carrying the id is the first one on screen and
	// nothing has to be scrolled — a scroll would rebuild the rows under
	// the click.
	s.run(t, "opening the log filtered to warnings",
		chromedp.Navigate(s.URL+"/submissions/"+id+"?levels=W"))
	s.waitSelector(t, "the log viewer", "#viewer")
	s.waitRows(t, "the two warning rows", 2, `true`)

	const token = `#viewer .rows .row:first-child [data-id-token^="JOB::b8e2c4d6"]`
	s.waitSelector(t, "the first row to carry the job id", token)
	s.clickUntil(t, "opening the related-lines drawer", token,
		`document.querySelector("#viewer-wrap .drawer") !== null`)
	s.waitFor(t, "the drawer to finish loading",
		`!document.querySelector(".drawer .drawer-body").textContent.includes("Loading…")`)
	stage(t, s.tab, "related-drawer")

	if got := s.str(t, `document.querySelector(".drawer .drawer-head h2").textContent`); got != jobToken {
		t.Errorf("drawer title = %q, want %q", got, jobToken)
	}
	if got := s.str(t, `document.querySelector(".drawer .drawer-section h3").textContent`); got != "4 lines in this log" {
		t.Errorf("drawer heading = %q, want %q", got, "4 lines in this log")
	}

	var lines []string
	s.jsonEval(t, `[...document.querySelectorAll(".drawer .viewer.mini .row .n")].map(n => n.textContent)`, &lines)
	if strings.Join(lines, ",") != "520,521,522,523" {
		t.Errorf("drawer lines = %v, want [520 521 522 523]", lines)
	}

	// The job spec from the JOBS section, with its constraint.
	body := s.str(t, `document.querySelector(".drawer").innerText`)
	for _, want := range []string{"Job spec from JOBS section", "AttachmentDownloadJob", "NetworkConstraint"} {
		if !strings.Contains(body, want) {
			t.Errorf("the drawer does not mention %q; it reads: %s", want, clip(body, 500))
		}
	}

	// Clicking a drawer line jumps the viewer to it.
	s.clickUntil(t, "jumping to a related line", `.drawer .viewer.mini .row:nth-child(4)`,
		`document.querySelector("#viewer .rows .row.cursor")?.dataset.n === "523"`)

	// And the drawer closes.
	s.clickUntil(t, "closing the drawer", `.drawer .drawer-head button`,
		`document.querySelector(".drawer") === null`)
}
