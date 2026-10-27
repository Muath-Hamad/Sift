package web

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Task 13.1: the Mappings tab, its upload and delete, and the report page,
// lines, search and related APIs reading with the mapping's names.

const (
	mapping37Path = "../../testdata/android/synthetic/mapping-5.24.7.37.txt"
	mapping40Path = "../../testdata/android/synthetic/mapping-5.24.7.40.txt"
)

// postMapping posts the Mappings form: _csrf, version, then the file.
func postMapping(t *testing.T, s *Server, c *http.Cookie, csrf, version, name string, content []byte) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if csrf != "" {
		_ = mw.WriteField("_csrf", csrf)
	}
	_ = mw.WriteField("version", version)
	if name != "" {
		fw, err := mw.CreateFormFile("mapping", name)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(content)
	}
	mw.Close()
	req := httptest.NewRequest("POST", "/mappings", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec.Result()
}

// waitMapped waits until no retrace is queued or running and the report's
// retrace holds every version given.
func waitMapped(t *testing.T, s *Server, id string, versions ...string) *store.Retrace {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		r, err := s.deps.DB.RetraceFor(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !s.deps.Pipeline.Retracing(id) {
			if len(versions) == 0 && r == nil {
				return nil
			}
			ok := r != nil
			for _, v := range versions {
				ok = ok && strings.Contains(r.Key, v+"@")
			}
			if ok && r != nil && len(strings.Split(r.Key, ",")) == len(versions) {
				return r
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	r, _ := s.deps.DB.RetraceFor(context.Background(), id)
	t.Fatalf("report %s never mapped with %v; it has %+v", id, versions, r)
	return nil
}

// newMappingServer is the analysis server: the analyzer records the
// versions a report's lines carry, which the retrace reads.
func newMappingServer(t *testing.T, mutate func(*config.Config)) (*Server, *http.Cookie) {
	t.Helper()
	return newDrillServer(t, mutate)
}

func TestMappingsPageOffersTheVersionsWithoutOne(t *testing.T) {
	s, c := newMappingServer(t, nil)

	// the tab, after Settings, and an empty page
	body := readBody(do(t, s, "GET", "/mappings", opts{cookie: c}))
	settings := strings.Index(body, `href="/settings"`)
	tab := strings.Index(body, `href="/mappings" aria-current="page"`)
	if settings < 0 || tab < settings {
		t.Errorf("the Mappings tab is not after Settings and current")
	}
	for _, want := range []string{"<h1>Mappings</h1>", `name="version" value=""`, "No Android reports yet", `name="_csrf" value="` + auth.CSRFToken(c.Value) + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the empty page lacks %q", want)
		}
	}

	id := uploadMock(t, s, c)
	body = readBody(do(t, s, "GET", "/mappings", opts{cookie: c}))
	// both versions the oracle's lines carry, the newest first, neither mapped
	for _, want := range []string{
		`name="version" value="5.24.7.40"`,
		`data-versions="5.24.7.40,5.24.7.37"`,
		`data-pick-version="5.24.7.40" aria-pressed="true"`,
		`data-pick-version="5.24.7.37" aria-pressed="false"`,
		`<option value="5.24.7.37">1 report, no mapping</option>`,
		`<tr data-version="5.24.7.40">`,
		"Upload for 5.24.7.37",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}

	// upload the older version's mapping: redirect, then the row and the report
	raw37, _ := os.ReadFile(mapping37Path)
	res := postMapping(t, s, c, auth.CSRFToken(c.Value), "5.24.7.37", "mapping.txt", raw37)
	if res.StatusCode != 303 || res.Header.Get("Location") != "/mappings?uploaded=5.24.7.37" {
		t.Fatalf("upload = %d %s %s", res.StatusCode, res.Header.Get("Location"), clip(readBody(res)))
	}
	waitMapped(t, s, id, "5.24.7.37")
	body = readBody(do(t, s, "GET", "/mappings?uploaded=5.24.7.37", opts{cookie: c}))
	for _, want := range []string{
		"The mapping for 5.24.7.37 is stored.",
		`name="version" value="5.24.7.40"`, // the one still without a mapping
		`data-versions="5.24.7.40"`,
		`<span class="mono" title="SHA-256 `,
		"7 classes",
		"R8 8.3.37",
		`<span class="mapping-done">`,
		"1 of 1",
		"Delete the 5.24.7.37 mapping",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("after the upload the page lacks %q", want)
		}
	}
	if strings.Contains(body, `hx-get="/mappings/table"`) {
		t.Error("the table polls with nothing left to do")
	}
	table := readBody(do(t, s, "GET", "/mappings/table", opts{cookie: c, htmx: true}))
	if !strings.HasPrefix(table, `<div class="mappings-table" id="mappings-table"`) || !strings.Contains(table, "5.24.7.37") {
		t.Errorf("the table fragment = %s", clip(table))
	}

	// with no version given, the file's name picks it
	raw40, _ := os.ReadFile(mapping40Path)
	res = postMapping(t, s, c, auth.CSRFToken(c.Value), "", "app-release-5.24.7.40-mapping.txt", raw40)
	if res.StatusCode != 303 || res.Header.Get("Location") != "/mappings?uploaded=5.24.7.40" {
		t.Fatalf("an upload named for its version = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	waitMapped(t, s, id, "5.24.7.37", "5.24.7.40")
	body = readBody(do(t, s, "GET", "/mappings", opts{cookie: c}))
	if !strings.Contains(body, "Every version your reports carry has a mapping") {
		t.Error("with every version mapped the page still offers one")
	}

	// refusals come back as the page with a sentence
	for _, c2 := range []struct {
		version, name string
		body          []byte
		status        int
		says          string
	}{
		{"5.24.7.40", "seeds.txt", []byte("a.b.C\n"), 422, "This file is not an R8 or ProGuard mapping"},
		{"", "mapping.txt", raw40, 422, "Pick the app version"},
		{"5.24.7.40", "", nil, 400, "Choose the mapping file to upload."},
	} {
		res := postMapping(t, s, c, auth.CSRFToken(c.Value), c2.version, c2.name, c2.body)
		page := readBody(res)
		if res.StatusCode != c2.status || !strings.Contains(page, c2.says) || !strings.Contains(page, `role="alert"`) {
			t.Errorf("%s/%s: %d, want %d with %q", c2.version, c2.name, res.StatusCode, c2.status, c2.says)
		}
	}
	// the token comes first, or the file is not read
	if res := postMapping(t, s, c, "stale", "5.24.7.40", "mapping.txt", raw40); res.StatusCode != 403 {
		t.Errorf("a stale token: %d", res.StatusCode)
	}

	// delete: back to the log's own names
	res = do(t, s, "POST", "/mappings/delete", opts{cookie: c, form: url.Values{"_csrf": {auth.CSRFToken(c.Value)}, "version": {"5.24.7.40"}}})
	if res.StatusCode != 303 || res.Header.Get("Location") != "/mappings?deleted=5.24.7.40" {
		t.Fatalf("delete = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	waitMapped(t, s, id, "5.24.7.37")
	if body := readBody(do(t, s, "GET", "/mappings?deleted=5.24.7.40", opts{cookie: c})); !strings.Contains(body, "The mapping for 5.24.7.40 is deleted.") {
		t.Error("no word that the mapping was deleted")
	}
	if body := readBody(do(t, s, "GET", "/mappings?uploaded=%3Cb%3Eno+such%3C%2Fb%3E", opts{cookie: c})); strings.Contains(body, "is stored") {
		t.Error("an address that names no version still says a mapping was stored")
	}
	res = do(t, s, "POST", "/mappings/delete", opts{cookie: c, form: url.Values{"_csrf": {auth.CSRFToken(c.Value)}, "version": {"9.9"}}})
	if res.StatusCode != 404 || !strings.Contains(readBody(res), "There is no mapping for 9.9.") {
		t.Errorf("deleting a mapping that is not there: %d", res.StatusCode)
	}
}

func TestMappingsAreTheAdminsAlone(t *testing.T) {
	s, admin := newMappingServer(t, func(cfg *config.Config) { cfg.ViewerAccess = "open" })
	if body := readBody(do(t, s, "GET", "/", opts{cookie: admin})); !strings.Contains(body, `href="/mappings"`) {
		t.Error("the admin's nav has no Mappings tab")
	}
	body := readBody(do(t, s, "GET", "/", opts{}))
	if strings.Contains(body, `href="/mappings"`) {
		t.Error("a viewer's nav shows the Mappings tab")
	}
	for _, path := range []string{"/mappings", "/mappings/table"} {
		if res := do(t, s, "GET", path, opts{}); res.StatusCode == 200 {
			t.Errorf("a viewer reads %s", path)
		}
	}
	raw, _ := os.ReadFile(mapping40Path)
	if res := postMapping(t, s, nil, "", "5.24.7.40", "mapping.txt", raw); res.StatusCode < 300 || res.StatusCode == http.StatusSeeOther && strings.Contains(res.Header.Get("Location"), "uploaded") {
		t.Errorf("a viewer uploaded a mapping: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if ms, _ := s.deps.DB.Mappings(context.Background()); len(ms) != 0 {
		t.Errorf("a viewer's upload stored %d mappings", len(ms))
	}
}

// TestReportReadsWithTheMapping: the report page says where its names come
// from and offers Names; the lines API reads frames, tags and sections
// with the mapping per version and as written with names=raw; search
// finds a line by either name; the related drawer reads mapped too.
func TestReportReadsWithTheMapping(t *testing.T) {
	s, c := newMappingServer(t, nil)
	id := uploadMock(t, s, c)

	// no mapping: no toggle, no names
	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	if strings.Contains(page, "data-names-toggle") || strings.Contains(page, `class="names-fact"`) {
		t.Error("a report with no mapping offers Names")
	}
	lines, _ := getLines(t, s, c, id, "section=logger&line=842&fold=0&limit=3")
	if lines.Mapped {
		t.Error("lines read mapped with no mapping")
	}

	raw37, _ := os.ReadFile(mapping37Path)
	raw40, _ := os.ReadFile(mapping40Path)
	postMapping(t, s, c, auth.CSRFToken(c.Value), "5.24.7.37", "m37.txt", raw37)
	postMapping(t, s, c, auth.CSRFToken(c.Value), "5.24.7.40", "m40.txt", raw40)
	waitMapped(t, s, id, "5.24.7.37", "5.24.7.40")

	page = readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	for _, want := range []string{`data-names-toggle`, `from the mapping for 5.24.7.37, 5.24.7.40`, `<use href="#i-map"/>`} {
		if !strings.Contains(page, want) {
			t.Errorf("the report page lacks %q", want)
		}
	}

	byN := func(r linesResponse) map[int]lineItem {
		m := map[int]lineItem{}
		for _, it := range r.Lines {
			m[it.N] = it
		}
		return m
	}
	mapped, st := getLines(t, s, c, id, "section=logger&line=840&fold=0&limit=20")
	if st != 200 || !mapped.Mapped {
		t.Fatalf("lines = %d, mapped %v", st, mapped.Mapped)
	}
	m := byN(mapped)
	if it := m[842]; it.Msg != "\tat org.thoughtcrime.securesms.jobs.UpdateApkJob.onRun(UpdateApkJob.java:113)" || !strings.Contains(it.Raw, "UpdateApkJob.onRun") {
		t.Errorf("line 842 = %q / %q", it.Msg, it.Raw)
	}
	// "p" is BaseJob in 5.24.7.37's mapping; the letters stay the tag
	if it := m[834]; it.Tag != "p" || it.TagName != "BaseJob" || !it.TagMapped {
		t.Errorf("line 834's tag = %q %q %v", it.Tag, it.TagName, it.TagMapped)
	}
	// where p logs onOpen() its own lines say nothing of x3.p: no name
	start, _ := getLines(t, s, c, id, "section=logger&line=670&fold=0&limit=1")
	if it := byN(start)[670]; it.Tag != "p" || it.TagMapped {
		t.Errorf("line 670's tag = %q, mapped %v; letters two classes share stay unnamed there", it.Tag, it.TagMapped)
	}
	raw, _ := getLines(t, s, c, id, "section=logger&line=840&fold=0&limit=20&names=raw")
	if raw.Mapped {
		t.Error("names=raw still reads mapped")
	}
	r := byN(raw)
	if it := r[842]; it.Msg != "\tat x3.g7.u(UpdateApkJob.java:3)" || it.TagMapped {
		t.Errorf("raw line 842 = %q, mapped tag %v", it.Msg, it.TagMapped)
	}

	// a 5.24.7.40 line's tag reads with 5.24.7.40's mapping
	late, _ := getLines(t, s, c, id, "section=logger&line=1026&fold=0&limit=1")
	if it := byN(late)[1026]; it.Tag != "u1" || it.TagName != "DynamicTheme" {
		t.Errorf("line 1026's tag = %q %q", it.Tag, it.TagName)
	}
	// LOGCAT runs the header's version
	logcat, _ := getLines(t, s, c, id, "section=logcat&line=586&fold=0&limit=1")
	if it := byN(logcat)[586]; !strings.Contains(it.Msg, "org.thoughtcrime.securesms.push.OAuthRefreshingTokensInterceptor.intercept") {
		t.Errorf("logcat 586 = %q", it.Msg)
	}

	// search finds the line by the source's name and by the letters, and
	// only by the letters with names=raw
	for _, c2 := range []struct {
		query string
		n     int
	}{
		{"section=logger&q=UpdateApkJob.onRun", 2},
		{"section=logger&q=x3.g7.u", 2},
		{"section=logger&q=UpdateApkJob.onRun&names=raw", 0},
	} {
		got, st, body := getSearch(t, s, c, id, c2.query)
		if st != 200 || got.Total != c2.n {
			t.Errorf("search %s = %d matches (%d %s), want %d", c2.query, got.Total, st, clip(body), c2.n)
		}
	}

	// the related drawer reads mapped lines too
	res := do(t, s, "GET", "/api/submissions/"+id+"/related?section=logger&job=JOB::a1906629-154b-4a9b-a751-e181d6de6b1c", opts{cookie: c})
	var rel struct {
		Lines []lineItem `json:"lines"`
	}
	if err := json.NewDecoder(res.Body).Decode(&rel); err != nil || len(rel.Lines) == 0 {
		t.Fatalf("related = %v %+v", err, rel)
	}
	if rel.Lines[0].Tag == "h0" && rel.Lines[0].TagName != "JobController" {
		t.Errorf("a related line's tag %q reads %q", rel.Lines[0].Tag, rel.Lines[0].TagName)
	}
}

func TestMappingHelpers(t *testing.T) {
	if !keyHas("5.24.7.37@a,5.24.7.40@b", "5.24.7.40@b") || keyHas("5.24.7.37@a", "5.24.7.37@b") {
		t.Error("keyHas")
	}
	if fmtBytes(2<<20) != "2.0 MB" {
		t.Errorf("fmtBytes = %q", fmtBytes(2<<20))
	}
}

// TestSectionsReadWithTheMapping: a prefix section's stack frames read
// with the header version's mapping on the Sections tab.
func TestSectionsReadWithTheMapping(t *testing.T) {
	s, c := newMappingServer(t, nil)
	raw, err := os.ReadFile("../../testdata/android/debuglog-mock-5.24.7.40.txt")
	if err != nil {
		t.Fatal(err)
	}
	blocked := bytes.Replace(raw, []byte("===== BLOCKED THREADS =====\nNone\n"),
		[]byte("===== BLOCKED THREADS =====\n-- [26] signal-JobRunner-2 (BLOCKED)\n    at b5.t.intercept(SourceFile:3)\n"), 1)
	if bytes.Equal(blocked, raw) {
		t.Fatal("the oracle's BLOCKED THREADS section moved")
	}
	path := t.TempDir() + "/blocked-mapped.txt"
	if err := os.WriteFile(path, blocked, 0o600); err != nil {
		t.Fatal(err)
	}
	id := uploadFile(t, s, c, path)
	raw40, _ := os.ReadFile(mapping40Path)
	postMapping(t, s, c, auth.CSRFToken(c.Value), "5.24.7.40", "m40.txt", raw40)
	waitMapped(t, s, id, "5.24.7.40")
	page := readBody(do(t, s, "GET", "/submissions/"+id+"?tab=sections", opts{cookie: c}))
	if !strings.Contains(page, "at org.thoughtcrime.securesms.push.OAuthRefreshingTokensInterceptor.intercept(OAuthRefreshingTokensInterceptor.java:20)") {
		t.Error("the BLOCKED THREADS frame does not read with the mapping")
	}
	if strings.Contains(page, "at b5.t.intercept(SourceFile:3)") {
		t.Error("the BLOCKED THREADS frame still reads as written")
	}
}
