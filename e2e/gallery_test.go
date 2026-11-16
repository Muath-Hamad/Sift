//go:build e2e

package e2e

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/config"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// TestGallery photographs every view of the app for a design review
// (task 11.1): the login page, the submissions list empty and full, an
// upload, every tab of a report, the viewer's search, stacks, drawer and
// keyboard help, the analysis and signature pages, rules, settings and
// the not-found page, at desktop and phone width, in each theme named by
// SIFT_E2E_GALLERY_THEMES (default: the page's own). It runs only when
// SIFT_E2E_GALLERY names the directory to write into — `make gallery`.
func TestGallery(t *testing.T) {
	dir, themes := galleryDir(t)
	s := newLongSession(t, 15*time.Minute)
	g := &gallery{t: t, s: s, dir: dir}
	g.viewport(1440, 900)

	// the first run: login, then the empty list
	g.theme(themes[0])
	s.run(t, "opening the login page", chromedp.Navigate(s.URL+"/login"), chromedp.WaitVisible("#password", chromedp.ByID))
	g.snapAll("01-login", false, themes)
	s.loginAs(t, "Reviewer A")
	s.run(t, "opening the empty list", chromedp.Navigate(s.URL+"/"))
	s.waitSelector(t, "the upload box", `form.upload input[type="file"]`)
	g.snapAll("02-submissions-empty", true, themes)

	// seven reports: the two mocks and the synthetic Android shapes
	fixtures := []string{mockZip, iosMockZip, syntheticRows,
		"../testdata/android/synthetic/crash.txt", "../testdata/android/synthetic/anr.txt",
		"../testdata/android/synthetic/blocked.txt", "../testdata/android/synthetic/storm-12.txt"}
	var abs []string
	for _, f := range fixtures {
		p, err := filepath.Abs(f)
		if err != nil {
			t.Fatal(err)
		}
		abs = append(abs, p)
	}
	s.run(t, "choosing seven reports",
		chromedp.Navigate(s.URL+"/?upload=1"),
		chromedp.WaitVisible(`form.upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`form.upload input[type="file"]`, abs, chromedp.ByQuery),
	)
	s.waitFor(t, "every upload row to link its report", `document.querySelectorAll('form.upload .upload-row .result a[href^="/submissions/"]').length === 7`)
	g.snapAll("03-upload-results", true, themes)

	// which report is which, and all of them ready
	ids := map[string]string{}
	rows, err := s.DB.Writer().QueryContext(context.Background(), `SELECT id, original_name, platform FROM submissions`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, name, platform string
		if err := rows.Scan(&id, &name, &platform); err != nil {
			t.Fatal(err)
		}
		if name == "mock-submission.zip" {
			name = platform + ".zip"
		}
		ids[name] = id
	}
	rows.Close()
	if len(ids) != 7 {
		t.Fatalf("reports on file: %v", ids)
	}
	for _, id := range ids {
		s.waitReady(t, id)
	}
	// spread over two weeks so the timeline has something to draw
	day := int64(24 * time.Hour / time.Millisecond)
	now := time.Now().UnixMilli()
	for i, name := range []string{"android.zip", "ios.zip", "crash.txt", "anr.txt", "prefix-rows.txt", "blocked.txt", "storm-12.txt"} {
		if _, err := s.DB.Writer().ExecContext(context.Background(), `UPDATE submissions SET uploaded_at = ? WHERE id = ?`,
			now-int64([]int{0, 1, 2, 4, 6, 9, 13}[i])*day-int64(i)*3_600_000, ids[name]); err != nil {
			t.Fatal(err)
		}
	}
	android, ios, jobs := ids["android.zip"], ids["ios.zip"], ids["prefix-rows.txt"]

	// one report reviewed, one in review (11.5), as a team would leave them
	for id, form := range map[string]string{ios: "state=reviewed&note=Known+notification+delay", ids["crash.txt"]: "state=reviewing"} {
		s.run(t, "setting a review", chromedp.Evaluate(`fetch("/submissions/`+id+`/review", {method: "POST", headers: {"HX-Request": "true", "Content-Type": "application/x-www-form-urlencoded"}, body: "`+form+`"}).then((r) => r.status)`, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }))
	}

	for _, th := range themes {
		g.theme(th)
		g.viewport(1440, 900)
		p := th + "-"
		g.page("/", "#submissions-list table")
		g.snap(p+"04-submissions", true)
		g.page("/?platform=android&severity=critical", "#submissions-list")
		g.snap(p+"05-submissions-filtered", true)

		g.report(android)
		g.snap(p+"06-report-log", false)
		// who has seen and reviewed it (11.5): the review panel, open
		s.run(t, "opening the review", chromedp.Evaluate(`document.querySelector(".review-pill").click()`, nil))
		s.waitFor(t, "the review panel", `!document.querySelector(".review-pop").hidden`)
		g.settle()
		g.snap(p+"06b-report-review", false)
		s.run(t, "closing it", chromedp.KeyEvent("\x1b"))
		s.run(t, "searching", chromedp.SendKeys("#search-input", "failed", chromedp.ByID))
		s.waitFor(t, "the matches", `(document.querySelector("#search-matches")?.textContent || "").includes("match")`)
		g.settle()
		g.snap(p+"07-report-search", false)

		// hide lines like this one (11.4): the row's menu, then the chip
		g.page("/submissions/"+android+"?line=743", `#viewer .rows .row[data-n="743"]`)
		s.run(t, "putting the cursor on line 743", chromedp.Evaluate(`document.querySelector('#viewer .rows .row[data-n="743"] .ts').click()`, nil))
		s.waitFor(t, "the cursor", `document.querySelector('#viewer .rows .row.cursor')?.dataset.n === "743"`)
		s.run(t, "opening the row's menu", chromedp.Evaluate(`document.querySelector('#viewer .rows .row.cursor [data-hide-row]').click()`, nil))
		s.waitSelector(t, "the menu", ".row-menu .rm-item")
		g.settle()
		g.snap(p+"07b-report-hide-menu", false)
		s.run(t, "hiding the tag", chromedp.Evaluate(`document.querySelectorAll('.row-menu .rm-item')[1].click()`, nil))
		s.waitFor(t, "the chip", `!!document.querySelector("#hide-chips .chip-tag .ch-n")`)
		g.settle()
		g.snap(p+"07c-report-hidden", false)

		g.page("/submissions/"+android+"?line=924", `#viewer .rows .row[data-n="924"]`)
		s.run(t, "expanding the stack", chromedp.Evaluate(`document.querySelector('#viewer .rows .row[data-n="924"] [data-fold]')?.click()`, nil))
		s.waitFor(t, "the frames", `document.querySelectorAll("#viewer .rows .row.frame").length > 3`)
		g.settle()
		g.snap(p+"08-report-stack", false)
		s.run(t, "opening a job's related lines", chromedp.Evaluate(`document.querySelector('#viewer .rows .row[data-n="924"] [data-id-token]')?.click()`, nil))
		s.waitFor(t, "the drawer", `document.querySelector(".drawer") !== null && !document.querySelector(".drawer").hidden`)
		g.settle()
		g.snap(p+"09-report-related", false)

		g.report(android)
		g.tab("logcat", "#viewer .rows .row")
		g.snap(p+"10-report-logcat", false)
		g.tab("events", "#events-tab .event-row")
		g.snap(p+"11-report-events", false)
		g.tab("sections", "#panel-sections")
		g.snap(p+"12-report-sections", false)
		g.tab("metrics", "#panel-metrics")
		g.snap(p+"14-report-metrics", false)
		g.report(jobs)
		g.tab("jobs", "#panel-jobs")
		g.snap(p+"13-report-jobs", false)

		g.report(android)
		s.run(t, "focusing the log", chromedp.Evaluate(`document.querySelector("#viewer").focus()`, nil))
		s.run(t, "asking for the keys", chromedp.KeyEvent("?"))
		s.waitFor(t, "the keyboard help", `document.querySelector(".kbd-overlay") !== null`)
		g.settle()
		g.snap(p+"15-report-keyboard", false)
		s.run(t, "closing the keyboard help", chromedp.KeyEvent("\x1b"))

		g.report(ios)
		g.snap(p+"16-report-ios", false)
		// what the log says about the phone (11.3)
		g.page("/submissions/"+ios+"?tab=device", "#device-facts .fact")
		g.snap(p+"16b-report-ios-device", false)
		// an Android phone (11.11); TestGalleryDeviceWarnings shows one
		// whose log has delivery problems
		g.page("/submissions/"+android+"?tab=device", "#device-facts .fact")
		g.snap(p+"16c-report-android-device", false)

		g.page("/analysis?range=all", "#analysis-filters")
		g.snap(p+"17-analysis", true)
		sig := s.str(t, `document.querySelector('a[href^="/signatures/"]')?.getAttribute("href") ?? ""`)
		if sig != "" {
			g.page(sig, "#signature-head")
			g.snap(p+"18-signature", true)
		}
		g.page("/rules", "#rules-list")
		g.snap(p+"19-rules", true)
		// what a rule is, opened (11.2)
		s.run(t, "opening How rules work", chromedp.Evaluate(`document.querySelector('details[data-intro="rules"]').open = true`, nil))
		g.settle()
		g.snap(p+"19b-rules-intro", false)
		g.page("/rules?edit=new", "#rule-editor form")
		g.snap(p+"20-rules-editor", true)
		g.page("/settings", ".settings-cols, main")
		g.snap(p+"21-settings", true)
		g.page("/no-such-page", "main")
		g.snap(p+"22-not-found", false)

		// the command palette, where the page has one
		g.page("/", "#submissions-list")
		if s.holds(`document.querySelector("[data-palette-open]") !== null`, 0) {
			s.run(t, "opening the command palette", ctrlKey("k"))
			s.waitFor(t, "the palette", `document.querySelector(".palette") !== null && !document.querySelector(".palette").hidden`)
			s.run(t, "typing in it", chromedp.SendKeys(".palette input", "sam", chromedp.ByQuery))
			g.settle()
			g.snap(p+"23-palette", false)
			s.run(t, "closing it", chromedp.KeyEvent("\x1b"))
		}

		g.viewport(390, 844)
		g.page("/", "#submissions-list")
		g.snap(p+"30-phone-submissions", true)
		g.report(android)
		g.snap(p+"31-phone-report", false)
		// the page scrolls on a phone; the log keeps a screenful below the header
		s.run(t, "scrolling to the log", chromedp.Evaluate(`document.querySelector("#tabs").scrollIntoView({ block: "start" })`, nil))
		g.settle()
		g.snap(p+"31b-phone-report-log", false)
		g.page("/analysis?range=all", "#analysis-filters")
		g.snap(p+"32-phone-analysis", true)
		g.page("/rules", "#rules-list")
		g.snap(p+"33-phone-rules", true)
	}

	// a wrong upload says what it was and how to upload it right (11.7)
	g.viewport(1440, 900)
	wrong := wrongUploads(t)
	s.run(t, "choosing four wrong files",
		chromedp.Navigate(s.URL+"/?upload=1"),
		chromedp.WaitVisible(`form.upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`form.upload input[type="file"]`, wrong, chromedp.ByQuery),
	)
	s.waitFor(t, "four refusals", `document.querySelectorAll(".upload-row .result.reject").length === 4`)
	s.run(t, "opening the guide", chromedp.Evaluate(`document.querySelector("details.upload-help").open = true`, nil))
	g.snapAll("24-upload-wrong", false, themes)
}

// TestGalleryViewers photographs what a viewer sees (11.5, 11.6): in open
// mode, a reader without a password adding a name, then reviewing.
func TestGalleryViewers(t *testing.T) {
	dir, themes := galleryDir(t)
	s := newSessionWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	g := &gallery{t: t, s: s, dir: dir}
	g.viewport(1440, 900)
	s.loginAs(t, "Reviewer A")
	id := s.uploadMock(t)
	s.waitReady(t, id)
	s.run(t, "signing out", chromedp.Evaluate(`document.querySelector('.nav form[action="/logout"]').submit()`, nil))
	s.waitFor(t, "signed out", `location.pathname === "/" && !!document.querySelector('.nav a[href^="/login"]')`)

	s.run(t, "opening the report without a password", chromedp.Navigate(s.URL+"/submissions/"+id))
	s.waitSelector(t, "the viewer", "#viewer .rows .row")
	s.run(t, "opening Add your name", chromedp.Evaluate(`document.querySelector(".nav-name").click()`, nil))
	s.waitFor(t, "the name form", `!document.querySelector(".name-pop").hidden`)
	g.snapAll("25-open-add-name", false, themes)

	s.run(t, "giving a name", chromedp.SetValue("#session-name", "Reviewer B", chromedp.ByID))
	s.click(t, "saving it", `.name-pop button[type="submit"]`)
	s.waitText(t, "named", `document.querySelector(".nav-name .nn")?.textContent ?? ""`, "Reviewer B")
	s.run(t, "opening the review", chromedp.Evaluate(`document.querySelector(".review-pill").click()`, nil))
	s.waitFor(t, "the review panel", `!document.querySelector(".review-pop").hidden`)
	g.snapAll("26-viewer-review", false, themes)
}

// TestGalleryDeviceWarnings photographs an Android report's Device tab
// whose log has five delivery problems turned on (11.11), on a server of
// its own so the main gallery's lists keep their seven reports.
func TestGalleryDeviceWarnings(t *testing.T) {
	dir, themes := galleryDir(t)
	s := newSession(t)
	g := &gallery{t: t, s: s, dir: dir}
	g.viewport(1440, 900)
	s.login(t)
	id := s.uploadZip(t, unhealthyAndroidLog(t))
	s.waitReady(t, id)
	g.page("/submissions/"+id+"?tab=device", "#device-facts .fact")
	g.snapAll("16d-report-android-device-warnings", false, themes)
}

// TestGalleryMappings photographs the Mappings tab (13.1) before and after
// a mapping, and a report read with it, on a server of its own so the main
// gallery's lists keep their seven reports.
func TestGalleryMappings(t *testing.T) {
	dir, themes := galleryDir(t)
	s := newSession(t)
	g := &gallery{t: t, s: s, dir: dir}
	g.viewport(1440, 900)
	id := s.readyMock(t)
	g.page("/mappings", "[data-mapping-form]")
	g.snapAll("28-mappings-offered", true, themes)

	file, err := filepath.Abs("../testdata/android/synthetic/mapping-5.24.7.37.txt")
	if err != nil {
		t.Fatal(err)
	}
	s.run(t, "choosing the mapping", chromedp.SetUploadFiles("#mapping-file", []string{file}, chromedp.ByQuery))
	s.waitText(t, "the version from the name", `document.querySelector("#mapping-version").value`, "5.24.7.37")
	s.run(t, "uploading", chromedp.Evaluate(`document.querySelector("[data-mapping-form]").requestSubmit()`, nil))
	s.waitFor(t, "the stored notice", `document.body.innerText.includes("The mapping for 5.24.7.37 is stored.")`)
	for !s.truth(t, `!!document.querySelector('tr[data-version="5.24.7.37"] .mapping-done')`) {
		g.page("/mappings?uploaded=5.24.7.37", "#mappings-table")
	}
	g.snapAll("29-mappings-stored", true, themes)

	g.page("/submissions/"+id+"?line=842", `#viewer .rows .row[data-n="842"]`)
	g.snapAll("30-report-read-with-the-mapping", false, themes)
}

// TestGalleryImport photographs the admin's import from MinIO (11.14): a
// run that fetched the mock, and the README's mc command on a machine
// without mc, which is the sentence an owner without mc meets first.
func TestGalleryImport(t *testing.T) {
	dir, themes := galleryDir(t)
	s := newSessionWith(t, cpImport(t))
	g := &gallery{t: t, s: s, dir: dir}
	g.viewport(1440, 900)
	s.login(t)
	s.click(t, "opening the import", "[data-import-toggle]")
	s.click(t, "the last 7 days", `#import .import-quick button[value="7"]`)
	s.waitSelector(t, "the file's row", `#import-run .upload-row .result a[href^="/submissions/"]`)
	g.snapAll("27-import-from-minio", false, themes)

	s = newSessionWith(t, func(cfg *config.Config) {
		cfg.MinioCommand = `mc cp --recursive --newer-than "$SIFT_NEWER_THAN" --older-than "$SIFT_OLDER_THAN" minio/debuglogs/ "$SIFT_IMPORT_DIR/"`
	})
	g = &gallery{t: t, s: s, dir: dir}
	g.viewport(1440, 900)
	s.login(t)
	s.click(t, "opening the import", "[data-import-toggle]")
	s.click(t, "the last 7 days", `#import .import-quick button[value="7"]`)
	s.waitSelector(t, "the failure", `#import-run .notice-error`)
	g.snapAll("28-import-without-mc", false, themes)
}

// TestGalleryAcrossAndNew photographs 11.12 and 11.13 at their best, on a
// server of its own so the main gallery's lists keep seven reports: two
// reports sharing a line, its row menu counting both, and a list new to a
// reader who has opened neither.
func TestGalleryAcrossAndNew(t *testing.T) {
	dir, themes := galleryDir(t)
	s := newSessionWith(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	g := &gallery{t: t, s: s, dir: dir}
	g.viewport(1440, 900)
	s.loginAs(t, "Reviewer A")
	id := s.uploadMock(t)
	s.waitReady(t, s.uploadZip(t, unhealthyAndroidLog(t)))
	s.waitReady(t, id)

	g.page("/submissions/"+id+"?line=743", `#viewer .rows .row[data-n="743"]`)
	s.clickUntil(t, "putting the cursor on line 743", `#viewer .rows .row[data-n="743"] .ts`,
		`document.querySelector('#viewer .rows .row.cursor')?.dataset.n === "743"`)
	s.run(t, "pressing h", chromedp.KeyEvent("h"))
	s.waitFor(t, "the item with both reports", `document.querySelector(".row-menu .rm-across .rm-s")?.textContent === "in 2 reports · 6 lines"`)
	g.snapAll("07d-report-across-all-reports", false, themes)

	s.run(t, "signing out", chromedp.Evaluate(`document.querySelector('.nav form[action="/logout"]').submit()`, nil))
	s.waitFor(t, "signed out", `location.pathname === "/" && !!document.querySelector('.nav a[href^="/login"]')`)
	s.run(t, "giving a name", chromedp.Evaluate(`document.querySelector(".nav-name").click()`, nil))
	s.run(t, "as Reviewer C", chromedp.SetValue("#session-name", "Reviewer C", chromedp.ByID))
	s.click(t, "saving it", `.name-pop button[type="submit"]`)
	s.waitText(t, "both new to C", `document.querySelector(".check.new-only .badge-count")?.textContent ?? ""`, "2")
	g.snapAll("29-new-to-you", false, themes)
}

// TestGalleryFileTabs photographs an iOS report of four logs (13.2): the
// first log's tab, and the notification extension's at desktop and phone
// width, on a server of its own so the main gallery's lists keep seven
// reports.
func TestGalleryFileTabs(t *testing.T) {
	dir, themes := galleryDir(t)
	s := newSession(t)
	g := &gallery{t: t, s: s, dir: dir}
	g.viewport(1440, 900)
	s.login(t)
	zipPath, _ := iosFilesZip(t)
	id := s.uploadZip(t, zipPath)
	s.waitReady(t, id)
	g.page("/submissions/"+id, "#viewer .rows .row[data-e]")
	g.snapAll("16e-report-ios-files", false, themes)
	g.page("/submissions/"+id+"?file=3", "#viewer .rows .row[data-e]")
	g.snapAll("16f-report-ios-files-nse", false, themes)
	// on a phone the row of tabs scrolls sideways above the log
	g.viewport(390, 844)
	g.page("/submissions/"+id+"?file=3", "#viewer .rows .row[data-e]")
	s.run(t, "scrolling to the log", chromedp.Evaluate(`document.querySelector("#tabs").scrollIntoView({ block: "start" })`, nil))
	g.settle()
	g.snapAll("16g-phone-report-ios-files", false, themes)
}

// galleryDir is where make gallery wants the pictures and in which themes;
// a run without SIFT_E2E_GALLERY skips the photographing.
func galleryDir(t *testing.T) (dir string, themes []string) {
	t.Helper()
	dir = os.Getenv("SIFT_E2E_GALLERY")
	if dir == "" {
		t.Skip("set SIFT_E2E_GALLERY to a directory (make gallery) to photograph every view")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	themes = strings.Split(os.Getenv("SIFT_E2E_GALLERY_THEMES"), ",")
	if len(themes) == 0 || themes[0] == "" {
		themes = []string{"default"}
	}
	return dir, themes
}

type gallery struct {
	t   *testing.T
	s   *session
	dir string
}

func (g *gallery) viewport(w, h int64) {
	g.s.run(g.t, "sizing the window", chromedp.EmulateViewport(w, h))
}

// theme picks a theme the way a viewer would, for pages that have them.
func (g *gallery) theme(th string) {
	if th == "default" {
		return
	}
	g.s.run(g.t, "opening the app for the theme", chromedp.Navigate(g.s.URL+"/login"))
	g.s.run(g.t, "choosing the "+th+" theme", chromedp.Evaluate(`(() => { try { localStorage.setItem("sift-theme", `+quote(th)+`); } catch (e) {} return true; })()`, nil))
}

func (g *gallery) page(path, ready string) {
	g.t.Helper()
	g.s.run(g.t, "opening "+path, chromedp.Navigate(g.s.URL+path))
	g.s.waitSelector(g.t, path, ready)
	g.settle()
}

func (g *gallery) report(id string) {
	g.t.Helper()
	g.page("/submissions/"+id, "#viewer")
	g.s.waitFor(g.t, "the log rows", `document.querySelectorAll("#viewer .rows .row").length > 0`)
	g.settle()
}

func (g *gallery) tab(name, ready string) {
	g.t.Helper()
	g.s.click(g.t, "the "+name+" tab", `#tabs [data-tab="`+name+`"]`)
	g.s.waitSelector(g.t, "the "+name+" tab's content", ready)
	g.settle()
}

// settle lets transitions, htmx swaps and fonts finish before a picture.
func (g *gallery) settle() {
	time.Sleep(350 * time.Millisecond)
}

// snapAll takes one picture per theme of a page that exists only once in
// the run (login, the empty list, the upload rows).
func (g *gallery) snapAll(name string, full bool, themes []string) {
	g.t.Helper()
	cur, _ := url.Parse(g.s.location(g.t))
	for _, th := range themes {
		if th != "default" {
			g.s.run(g.t, "choosing the "+th+" theme", chromedp.Evaluate(`(() => { try { localStorage.setItem("sift-theme", `+quote(th)+`); } catch (e) {} document.documentElement.dataset.theme = `+quote(th)+`; return true; })()`, nil))
			g.settle()
		}
		g.snap(th+"-"+name, full)
	}
	_ = cur
}

func (g *gallery) snap(name string, full bool) {
	g.t.Helper()
	var buf []byte
	action := chromedp.CaptureScreenshot(&buf)
	if full {
		action = chromedp.FullScreenshot(&buf, 100)
	}
	ctx, cancel := context.WithTimeout(g.s.ctx, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, action); err != nil {
		g.t.Fatalf("photographing %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(g.dir, name+".png"), buf, 0o644); err != nil {
		g.t.Fatal(err)
	}
}

// newLongSession is newSession with a longer browser deadline: the
// gallery walks every view, several times.
func newLongSession(t *testing.T, d time.Duration) *session {
	t.Helper()
	exe := FindBrowser()
	if exe == "" {
		t.Skip(NoBrowserHint)
	}
	a := startAppWith(t, nil)
	opts := AllocatorOptions(exe, viewportW, viewportH)
	if u, err := url.Parse(a.URL); err == nil && u.Port() != "" {
		opts = append(opts, chromedp.Flag("explicitly-allowed-ports", u.Port()))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	tab, cancelTab := chromedp.NewContext(allocCtx)
	ctx, cancelCtx := context.WithTimeout(tab, d)
	t.Cleanup(func() {
		cancelCtx()
		cancelTab()
		cancelAlloc()
	})
	s := &session{app: a, ctx: ctx, tab: tab}
	t.Cleanup(func() {
		if t.Failed() {
			shot(t, s.tab, "failure")
		}
	})
	return s
}
