package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/android"
	"github.com/Muath-Hamad/sift/internal/parse/ios"
	"github.com/Muath-Hamad/sift/internal/store"
)

const mockZipPath = "../../testdata/android/mock-submission.zip"
const iosMockZipPath = "../../testdata/ios/mock-submission.zip"

// newPipelineServer is the full stack: files, store, registry, pipeline
// with one worker, server.
func newPipelineServer(t *testing.T) (*Server, *http.Cookie) { return newPipelineServerWith(t, nil) }

// newPipelineServerWith is newPipelineServer with a hand on the
// configuration (viewer access, task 1.2).
func newPipelineServerWith(t *testing.T, mutate func(*config.Config)) (*Server, *http.Cookie) {
	t.Helper()
	dir, err := files.New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	reg := parse.NewRegistry()
	if err := android.Register(reg, android.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := ios.Register(reg, ios.Options{}); err != nil {
		t.Fatal(err)
	}
	pipe := ingest.New(db, dir, reg, 1, 64<<20, ingest.DefaultLimits)
	ctx, cancel := context.WithCancel(context.Background())
	if err := pipe.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		pipe.Stop(sctx)
		db.Close()
	})
	cfg := config.Defaults
	cfg.AdminPassword = testPassword
	if mutate != nil {
		mutate(&cfg)
	}
	imp := &ingest.Importer{Command: cfg.MinioCommand, Timeout: cfg.MinioTimeout, TmpDir: dir.TmpDir(), Receive: pipe.Receive, Base: ctx} // as main builds it (11.14)
	s, err := New(Deps{Config: cfg, DB: db, Files: dir, Pipeline: pipe, Importer: imp, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return s, login(t, s)
}

// multipartUpload builds a multipart body: optional _csrf first, then files.
func multipartUpload(t *testing.T, csrf string, filesByName map[string][]byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if csrf != "" {
		_ = mw.WriteField("_csrf", csrf)
	}
	for name, content := range filesByName {
		fw, err := mw.CreateFormFile("files[]", name)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(content)
	}
	mw.Close()
	return &buf, mw.FormDataContentType()
}

func postUpload(t *testing.T, s *Server, c *http.Cookie, body *bytes.Buffer, ctype string, headers map[string]string) *http.Response {
	t.Helper()
	req := httptest.NewRequest("POST", "/submissions", body)
	req.Header.Set("Content-Type", ctype)
	if c != nil { // an anonymous upload (task 1.2)
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec.Result()
}

func waitReady(t *testing.T, s *Server, id string) *store.Submission {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		sub, err := s.deps.DB.GetSubmission(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if sub.ParseStatus == "ready" || sub.ParseStatus == "failed" {
			return sub
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("submission %s never settled", id)
	return nil
}

func TestUploadMockZipEndToEnd(t *testing.T) {
	s, c := newPipelineServer(t)
	zipBytes, err := os.ReadFile(mockZipPath)
	if err != nil {
		t.Fatal(err)
	}

	// curl-style: htmx header for CSRF, JSON back
	body, ctype := multipartUpload(t, "", map[string][]byte{"mock-submission.zip": zipBytes})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	if res.StatusCode != 200 {
		t.Fatalf("upload = %d: %s", res.StatusCode, readBody(res))
	}
	var out []struct{ Name, Status, ID, Error string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Status != "queued" || out[0].ID == "" || out[0].Name != "mock-submission.zip" {
		t.Fatalf("results = %+v", out)
	}
	if res.Header.Get("HX-Trigger") != "submission-updated" {
		t.Error("missing HX-Trigger")
	}
	id := out[0].ID

	sub := waitReady(t, s, id)
	if sub.ParseStatus != "ready" {
		t.Fatalf("status %s: %s", sub.ParseStatus, sub.ParseError)
	}
	if sub.Model != "SM-G988B" || sub.AppVersion != "5.24.7.40" || sub.LineCount != 1068 || sub.EntryCount != 540 || sub.UserMessage == "" {
		t.Errorf("parsed submission = %+v", sub)
	}

	// the page now renders from real rows
	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	for _, want := range []string{
		"samsung SM-G988B · Android 13 · Signal 5.24.7.40 (9309)",
		// html/template writes the offset's "+" as an entity
		"Oct 23 2024 13:02:28 – 13:02:56 (UTC&#43;3)",
		`Sections <span class="count">13</span>`,
		// an Android report always has the tab; this one records no jobs
		`Jobs <span class="count">0</span>`,
		"No jobs were recorded in this report.",
		`<td class="kv-k">Manufacturer</td><td class="mono">samsung</td>`,
		// the reason and comment from Feedback.txt, html/template escaping the apostrophe
		"“Something&#39;s not working — Messages arrive late unless I open the app”",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if !strings.Contains(page, "<td class=\"mono\">cold-start-other</td>") {
		t.Error("metrics tab missing")
	}

	// the home page lists it
	home := readBody(do(t, s, "GET", "/", opts{cookie: c}))
	if !strings.Contains(home, "/submissions/"+id) || !strings.Contains(home, "SM-G988B") {
		t.Error("home page does not list the submission")
	}

	// uploading it again is a duplicate
	body, ctype = multipartUpload(t, "", map[string][]byte{"again.zip": zipBytes})
	res = postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true"})
	frag := readBody(res)
	if res.StatusCode != 200 || !strings.Contains(frag, "Already uploaded on") || !strings.Contains(frag, "/submissions/"+id) {
		t.Errorf("duplicate upload = %d %q", res.StatusCode, frag)
	}
}

// TestUploadIOSMockZipEndToEnd is 2i.6 at the HTTP layer: the iOS zip
// goes through the same handler, pipeline and page as the Android one.
func TestUploadIOSMockZipEndToEnd(t *testing.T) {
	s, c := newPipelineServer(t)
	zipBytes, err := os.ReadFile(iosMockZipPath)
	if err != nil {
		t.Fatal(err)
	}
	body, ctype := multipartUpload(t, "", map[string][]byte{"mock-submission.zip": zipBytes})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	if res.StatusCode != 200 {
		t.Fatalf("upload = %d: %s", res.StatusCode, readBody(res))
	}
	var out []struct{ Name, Status, ID, Error string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Status != "queued" || out[0].ID == "" {
		t.Fatalf("results = %+v", out)
	}
	id := out[0].ID

	sub := waitReady(t, s, id)
	if sub.ParseStatus != "ready" {
		t.Fatalf("status %s: %s", sub.ParseStatus, sub.ParseError)
	}
	if sub.Platform != "ios" || sub.Model != "iPhone18,1" || sub.OSVersion != "26.6.1" || sub.AppVersion != "5.21.27" || sub.LineCount != 600 || sub.EntryCount != 578 ||
		sub.UserMessage != "Notifications stop arriving until I open the app" {
		t.Errorf("parsed submission = %+v", sub)
	}

	// the page renders from the rows the launch block produced
	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	for _, want := range []string{
		"Apple iPhone18,1 · iOS 26.6.1 · Signal 5.21.27 (2)",
		"Sep 5 2026 13:26:53 – 13:46:50 (UTC&#43;0)", // html/template escapes the plus
		`Sections <span class="count">1</span>`,
		`<td class="kv-k">Device Model</td><td class="mono">iPhone (iPhone18,1; V53AP)</td>`,
		"“Notifications stop arriving until I open the app”",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	// 4.5: tabs the platform cannot fill are absent, and so is the Thread
	// filter of a lone file, which carries no thread
	for _, absent := range []string{`data-tab="logcat"`, `data-tab="jobs"`, `data-tab="metrics"`, `data-panel="jobs"`, `id="thread-select"`} {
		if strings.Contains(page, absent) {
			t.Errorf("an iOS submission's page has %s", absent)
		}
	}
	if fallback := readBody(do(t, s, "GET", "/submissions/"+id+"?tab=jobs", opts{cookie: c})); !strings.Contains(fallback, `data-tab="log" aria-selected="true"`) {
		t.Error("?tab=jobs on an iOS submission does not fall back to the log tab")
	}

	// the home page lists it as an iOS device
	home := readBody(do(t, s, "GET", "/", opts{cookie: c}))
	if !strings.Contains(home, "/submissions/"+id) || !strings.Contains(home, "iPhone18,1") || !strings.Contains(home, "iOS 26.6.1") {
		t.Error("home page does not list the iOS submission")
	}
}

func TestUploadPlainFormRedirectsAndNeedsToken(t *testing.T) {
	s, c := newPipelineServer(t)
	zipBytes, _ := os.ReadFile(mockZipPath)

	// no token, no htmx → 403 before any file is read
	body, ctype := multipartUpload(t, "", map[string][]byte{"a.zip": zipBytes})
	res := postUpload(t, s, c, body, ctype, nil)
	if res.StatusCode != 403 {
		t.Errorf("upload without token = %d, want 403", res.StatusCode)
	}
	if recent, _ := s.deps.DB.RecentSubmissions(context.Background(), 5); len(recent) != 0 {
		t.Error("a file was accepted despite the missing token")
	}

	// with the token first: one file → 303 to its page
	body, ctype = multipartUpload(t, auth.CSRFToken(c.Value), map[string][]byte{"a.zip": zipBytes})
	res = postUpload(t, s, c, body, ctype, nil)
	if res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), "/submissions/") {
		t.Errorf("plain form upload = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	id := strings.TrimPrefix(res.Header.Get("Location"), "/submissions/")
	waitReady(t, s, id)
}

func TestUploadRejectionAndRetry(t *testing.T) {
	s, c := newPipelineServer(t)
	body, ctype := multipartUpload(t, "", map[string][]byte{
		"notes.txt":  []byte("just notes\n"),
		"broken.txt": []byte("===== SYSINFO =====\nTime : 1\n"),
	})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true"})
	frag := readBody(res)
	// named for what it is, with what to upload instead (11.7)
	if !strings.Contains(frag, "This text file is not an Android or iOS debug log. In the app, send the debug log") {
		t.Errorf("rejection sentence missing: %q", frag)
	}
	if !strings.Contains(frag, "Queued") {
		t.Errorf("the sniffable file should be queued: %q", frag)
	}
	recent, _ := s.deps.DB.RecentSubmissions(context.Background(), 5)
	if len(recent) != 1 {
		t.Fatalf("recent = %d", len(recent))
	}
	id := recent[0].ID
	sub := waitReady(t, s, id)
	if sub.ParseStatus != "failed" || sub.ParseError != "The log has no LOGGER section." {
		t.Errorf("broken file = %q %q", sub.ParseStatus, sub.ParseError)
	}
	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	if !strings.Contains(page, "The log has no LOGGER section.") || !strings.Contains(page, `hx-post="/submissions/`+id+`/retry"`) {
		t.Error("failed page lacks the sentence or Retry")
	}

	res = do(t, s, "POST", "/submissions/"+id+"/retry", opts{cookie: c, htmx: true})
	if res.StatusCode != 200 || !strings.Contains(readBody(res), "hx-trigger=\"every 2s\"") {
		t.Errorf("retry = %d", res.StatusCode)
	}
	sub = waitReady(t, s, id)
	if sub.ParseStatus != "failed" {
		t.Errorf("after retry status = %s", sub.ParseStatus)
	}
	res = do(t, s, "POST", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/retry", opts{cookie: c, htmx: true})
	if res.StatusCode != 404 {
		t.Errorf("retry unknown = %d", res.StatusCode)
	}

	// n4: only a failed parse may be retried; anything else is a conflict
	// with a sentence, and the status is left alone
	if err := s.deps.DB.SetParseStatus(context.Background(), id, "ready", ""); err != nil {
		t.Fatal(err)
	}
	res = do(t, s, "POST", "/submissions/"+id+"/retry", opts{cookie: c, htmx: true})
	if body := readBody(res); res.StatusCode != 409 || !strings.Contains(body, "Only a submission whose parse failed can be retried.") {
		t.Errorf("retry of a ready submission = %d %q", res.StatusCode, body)
	}
	if st, _, _ := s.deps.DB.SubmissionStatus(context.Background(), id); st != "ready" {
		t.Errorf("status after the refused retry = %s", st)
	}
}

// TestOSColumnShowsThePlatform is c5: a log that names no OS version (an
// iOS log without a launch block) showed an empty OS column.
func TestOSColumnShowsThePlatform(t *testing.T) {
	for _, c := range []struct {
		platform, version, want string
	}{
		{"ios", "", "iOS"}, {"android", "", "Android"}, {"ios", "26.6.1", "iOS 26.6.1"}, {"android", "13", "Android 13"},
	} {
		if got := osLabel(&store.Submission{Platform: c.platform, OSVersion: c.version}); got != c.want {
			t.Errorf("osLabel(%s, %q) = %q, want %q", c.platform, c.version, got, c.want)
		}
	}
}

func TestUploadWithoutSessionRedirects(t *testing.T) {
	s, _ := newPipelineServer(t)
	body, ctype := multipartUpload(t, "", map[string][]byte{"a.txt": []byte("x")})
	req := httptest.NewRequest("POST", "/submissions", body)
	req.Header.Set("Content-Type", ctype)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Errorf("upload without session = %d", rec.Code)
	}
}

func readBody(res *http.Response) string {
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

// joinedIOSZip builds a zip shaped like the real iOS report from the mock:
// lines 1–300 as the main app, 301–450 as the share extension, 451–600 as
// the notification extension, plus the description (task 2i.7).
func joinedIOSZip(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/ios/debuglog-mock-5.21.27.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	dir := "iOS_Other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1/"
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, m := range []struct {
		name string
		body []byte
	}{
		{dir + "message_description_other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1.txt", []byte("Notifications stop arriving until I open the app")},
		{dir + "com.example.app 2026-09-05--13-26-53-658.log", bytes.Join(lines[:300], nil)},
		{dir + "com.example.app.shareextension 2026-09-07--10-36-07-198.log", bytes.Join(lines[300:450], nil)},
		{dir + "com.example.app.SignalNSE 2026-09-05--13-26-48-346.log", bytes.Join(lines[450:600], nil)},
	} {
		w, err := zw.Create(m.name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(m.body)
	}
	zw.Close()
	return buf.Bytes()
}

// TestJoinedIOSLogsCarryProcessThreads: a report of several logs shows
// each line's process in the viewer's thread column, offers the processes
// in the Thread filter, and lists its logs on the page (2i.7).
func TestJoinedIOSLogsCarryProcessThreads(t *testing.T) {
	s, c := newPipelineServer(t)
	body, ctype := multipartUpload(t, "", map[string][]byte{"report.zip": joinedIOSZip(t)})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID, Status, Error string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 || out[0].Status != "queued" {
		t.Fatalf("upload: %v %+v", err, out)
	}
	id := out[0].ID
	if sub := waitReady(t, s, id); sub.ParseStatus != "ready" || sub.LineCount != 603 || sub.EntryCount != 578 {
		t.Fatalf("submission = %+v", sub)
	}

	type item struct {
		N   int    `json:"n"`
		Thr string `json:"thr"`
		Tag string `json:"tag"`
	}
	lines := func(query string) []item {
		var resp struct {
			Lines []item `json:"lines"`
		}
		r := do(t, s, "GET", "/api/submissions/"+id+"/lines?section=logger&"+query, opts{cookie: c})
		if r.StatusCode != 200 {
			t.Fatalf("lines %s: %d %s", query, r.StatusCode, readBody(r))
		}
		if err := json.NewDecoder(r.Body).Decode(&resp); err != nil {
			t.Fatal(err)
		}
		return resp.Lines
	}
	if got := lines("offset=0&limit=2"); len(got) != 2 || got[0].N != 2 || got[0].Thr != "main" {
		t.Errorf("first lines = %+v, want line 2 in main", got)
	}
	if got := lines("line=310&limit=1"); len(got) == 0 || got[0].Thr != "SAE" {
		t.Errorf("line 310 = %+v, want the share extension", got)
	}
	if got := lines("line=600&limit=1"); len(got) == 0 || got[0].Thr != "NSE" {
		t.Errorf("line 600 = %+v, want the notification extension", got)
	}

	page := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c}))
	for _, want := range []string{
		`<span class="k">Log 1</span>`, `<span class="k">Log 3</span>`,
		"com.example.app.SignalNSE 2026-09-05--13-26-48-346.log · lines 454–603",
		"com.example.app 2026-09-05--13-26-53-658.log · lines 2–301",
		"Sections <span class=\"count\">4</span>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	// the processes go by name in the URL, in the anatomy's order (9.10, N18)
	if want := `<option value="">any</option><option value="main">main</option><option value="NSE">NSE</option><option value="SAE">SAE</option></select>`; !strings.Contains(page, want) {
		t.Errorf("the Thread filter should offer main, NSE, SAE by name and in that order; page has %s", between(page, `id="thread-select"`, `</select>`))
	}
	if got := lines("thread=NSE&offset=0&limit=1"); len(got) == 0 || got[0].Thr != "NSE" || got[0].N < 454 {
		t.Errorf("?thread=NSE = %+v, want the notification extension's first line", got)
	}
	if got := lines("thread=SAE&offset=0&limit=1"); len(got) == 0 || got[0].Thr != "SAE" || got[0].N < 302 {
		t.Errorf("?thread=SAE = %+v, want the share extension's first line", got)
	}
	if !strings.Contains(page, `<td class="kv-k">Process</td><td class="mono">NSE</td>`) {
		t.Error("the Sections tab does not render a FILE section's rows")
	}
}

// TestReportWithAStoredLogSaysSo (2.10): the upload row and the JSON
// answer say how many logs were skipped and link the submission that
// holds them; the new submission's page lists the skipped log.
func TestReportWithAStoredLogSaysSo(t *testing.T) {
	s, c := newPipelineServer(t)
	raw, _ := os.ReadFile("../../testdata/ios/debuglog-mock-5.21.27.txt")
	main := bytes.Join(bytes.SplitAfter(raw, []byte("\n"))[:300], nil)
	body, ctype := multipartUpload(t, "", map[string][]byte{"com.example.app 2026-09-05--13-26-53-658.log": main})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID, Status string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 || out[0].Status != "queued" {
		t.Fatalf("first upload: %v %+v", err, out)
	}
	first := out[0].ID
	waitReady(t, s, first)

	// the htmx row
	body, ctype = multipartUpload(t, "", map[string][]byte{"report.zip": joinedIOSZip(t)})
	frag := readBody(postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true"}))
	if !strings.Contains(frag, "Queued — ") || !strings.Contains(frag, "1 of 3 logs was already in <a href=\"/submissions/"+first+"\">an earlier submission</a> and skipped") {
		t.Errorf("upload row = %s", frag)
	}
	// the same report once more: everything is stored now
	body, ctype = multipartUpload(t, "", map[string][]byte{"again.zip": joinedIOSZip(t)})
	res = postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var dup []struct {
		Status      string `json:"status"`
		DuplicateOf string `json:"duplicate_of"`
	}
	if err := json.NewDecoder(res.Body).Decode(&dup); err != nil || len(dup) != 1 || dup[0].Status != "duplicate" || dup[0].DuplicateOf == "" {
		t.Errorf("repeat = %v %+v", err, dup)
	}
	// the JSON shape of a partial duplicate, and the page
	subs := s.deps.DB
	list, err := subs.ListSubmissions(context.Background(), store.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var second string
	for _, row := range list.Rows {
		if row.ID != first {
			second = row.ID
		}
	}
	if second == "" {
		t.Fatal("the report was not stored")
	}
	waitReady(t, s, second)
	page := readBody(do(t, s, "GET", "/submissions/"+second, opts{cookie: c}))
	if !strings.Contains(page, `already in <a href="/submissions/`+first+`">an earlier submission</a>, skipped`) || !strings.Contains(page, "lines 2–151") {
		t.Errorf("page does not list the skipped log: %s", clipPage(page))
	}
}

func clipPage(p string) string {
	if i := strings.Index(p, `class="meta logs"`); i >= 0 {
		end := i + 600
		if end > len(p) {
			end = len(p)
		}
		return p[i:end]
	}
	return "(no logs block)"
}

// between is the slice of s from the first from to the next to, for a
// failure message.
func between(s, from, to string) string {
	i := strings.Index(s, from)
	if i < 0 {
		return ""
	}
	j := strings.Index(s[i:], to)
	if j < 0 {
		return s[i:]
	}
	return s[i : i+j+len(to)]
}
