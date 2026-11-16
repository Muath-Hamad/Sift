package ingest

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

const (
	mapping37 = "../../testdata/android/synthetic/mapping-5.24.7.37.txt"
	mapping40 = "../../testdata/android/synthetic/mapping-5.24.7.40.txt"
)

// versionsAnalyzer records the versions a log's lines carry, which the
// real analysis pass writes (task 10.5) and the retrace reads.
type versionsAnalyzer struct{ h *harness }

func (a versionsAnalyzer) Analyze(ctx context.Context, id string) error {
	dir, _ := a.h.dir.SubmissionDir(id)
	ix, err := files.OpenIndex(filepath.Join(dir, "log.idx"))
	if err != nil {
		return err
	}
	var vs []store.VersionStart
	for _, v := range ix.Versions() {
		if v != "" {
			vs = append(vs, store.VersionStart{Version: v})
		}
	}
	return a.h.db.WriteAnalysis(ctx, id, &store.Analysis{Versions: vs})
}

// waitRetraced waits for the report's retrace to reach the key.
func (h *harness) waitRetraced(t *testing.T, id, key string) *store.Retrace {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		r, err := h.db.RetraceFor(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if key == "" && r == nil && !h.p.Retracing(id) {
			return nil
		}
		if r != nil && r.Key == key && !h.p.Retracing(id) {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	r, _ := h.db.RetraceFor(context.Background(), id)
	t.Fatalf("retrace of %s never reached key %q; it is %+v", id, key, r)
	return nil
}

func uploadMapping(t *testing.T, h *harness, version, path string) *store.Mapping {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := h.p.ReceiveMapping(context.Background(), version, filepath.Base(path), f, "Reviewer A")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func openSidecar(t *testing.T, h *harness, id string) *files.Retrace {
	t.Helper()
	dir, _ := h.dir.SubmissionDir(id)
	rt, err := files.OpenRetrace(filepath.Join(dir, files.RetraceFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	return rt
}

// TestRetraceFollowsTheMappings is task 13.1 end to end on the Android
// oracle, whose lines run on 5.24.7.37 and then 5.24.7.40: a mapping that
// arrives after the report retraces it at once, a report that arrives
// after the mapping is retraced when it is parsed, each version's lines
// read with their own mapping, a replaced mapping retraces again, and a
// deleted one puts the log back as it was written.
func TestRetraceFollowsTheMappings(t *testing.T) {
	h := newHarness(t, 2)
	h.p.Analyzer = versionsAnalyzer{h}
	ctx := context.Background()

	rc := receiveFile(t, h, mockZip)
	if st := h.waitDone(t, rc.ID); st != "ready" {
		t.Fatalf("status = %s", st)
	}
	if r, _ := h.db.RetraceFor(ctx, rc.ID); r != nil {
		t.Fatalf("a report with no mapping was retraced: %+v", r)
	}

	// the mapping for the older version arrives: the report is retraced
	m37 := uploadMapping(t, h, "5.24.7.37", mapping37)
	if m37.Classes != 7 || m37.Compiler != "R8 8.3.37" || m37.FileName != "mapping-5.24.7.37.txt" || m37.UploadedBy != "Reviewer A" {
		t.Errorf("mapping row = %+v", m37)
	}
	key37 := "5.24.7.37@" + m37.SHA256
	r := h.waitRetraced(t, rc.ID, key37)
	if r.State != store.RetraceDone || r.Lines != 6 {
		t.Errorf("retrace = %+v; want done with the six obfuscated frames changed", r)
	}

	rt := openSidecar(t, h, rc.ID)
	wantLines := map[int]string{
		842: "[5.24.7.37] [9361 ] 2024-10-23 13:02:29.916 GMT+03:00 I p: \tat org.thoughtcrime.securesms.jobs.UpdateApkJob.onRun(UpdateApkJob.java:113)",
		843: "[5.24.7.37] [9361 ] 2024-10-23 13:02:29.916 GMT+03:00 I p: \tat org.thoughtcrime.securesms.jobs.BaseJob.logFailure(BaseJob.java:95) ← inlined into org.thoughtcrime.securesms.jobs.BaseJob.run(BaseJob.java:61)",
		930: "[5.24.7.37] [9362 ] 2024-10-23 13:02:30.485 GMT+03:00 W p: \tat org.thoughtcrime.securesms.jobs.RetrieveProfileAvatarJob.onRun(RetrieveProfileAvatarJob.java:90)",
	}
	for n, want := range wantLines {
		got, ok, err := rt.Line(n)
		if err != nil || !ok || got != want {
			t.Errorf("line %d:\n got %q (%v %v)\nwant %q", n, got, ok, err, want)
		}
	}
	// the LOGCAT line runs the header's 5.24.7.40, which has no mapping yet
	if _, ok, _ := rt.Line(586); ok {
		t.Error("the LOGCAT line was translated with the 5.24.7.37 mapping")
	}
	// letters one class has are named on every 5.24.7.37 line
	for tag, want := range map[string]string{"g7": "UpdateApkJob", "b0": "NotificationChannels", "h0": "JobController"} {
		if got, ok := rt.Tag("5.24.7.37", tag); !ok || got != want {
			t.Errorf("tag %s in 5.24.7.37 = %q, %v; want %s", tag, got, ok, want)
		}
	}
	// "p" is BaseJob in x3 and SqlUtil in y: it is named only on the entry
	// whose own frames run through x3.p, not where it logs onOpen()
	if got, ok := rt.Tag("5.24.7.37", "p"); ok {
		t.Errorf("p is named %q on every line though two classes share it", got)
	}
	dir, _ := h.dir.SubmissionDir(rc.ID)
	ix, err := files.OpenIndex(filepath.Join(dir, "log.idx"))
	if err != nil {
		t.Fatal(err)
	}
	e, _ := ix.EntryAt(843)
	rec, _ := ix.Entry(e)
	if got, ok := rt.EntryTag(int(rec.LineStart)); !ok || got != "BaseJob" {
		t.Errorf("the entry at line %d (frames through x3.p) names p %q, %v", rec.LineStart, got, ok)
	}
	if got, ok := rt.EntryTag(670); ok {
		t.Errorf("p's onOpen() line at 670 is named %q", got)
	}
	// report-wide, a tag is named only when every version it logs in agrees:
	// g7 logs in 5.24.7.37 alone; p logs once in 5.24.7.40, unmapped
	names, _ := h.db.TagNamesFor(ctx, rc.ID)
	if names["g7"] != "UpdateApkJob" {
		t.Errorf("report-wide names = %v", names)
	}
	if _, ok := names["p"]; ok {
		t.Error("p has a report-wide name though it also logs in unmapped 5.24.7.40 lines")
	}
	if _, ok := names["b0"]; ok {
		t.Error("b0 has a report-wide name though its 5.24.7.40 lines have no mapping")
	}
	// close the sidecar before the next retrace replaces it: Windows will
	// not rename over, or remove, a file someone holds open
	rt.Close()

	// the newer version's mapping: both versions now, and the LOGCAT line
	m40 := uploadMapping(t, h, "5.24.7.40", mapping40)
	key := "5.24.7.37@" + m37.SHA256 + ",5.24.7.40@" + m40.SHA256
	h.waitRetraced(t, rc.ID, key)
	rt = openSidecar(t, h, rc.ID)
	if got, ok, _ := rt.Line(586); !ok || !strings.Contains(got, "okhttp3.Response org.thoughtcrime.securesms.push.OAuthRefreshingTokensInterceptor.intercept(okhttp3.Interceptor$Chain)") {
		t.Errorf("LOGCAT line 586 = %q, %v", got, ok)
	}
	if got, _ := rt.Tag("5.24.7.40", "u1"); got != "DynamicTheme" {
		t.Errorf("u1 in 5.24.7.40 = %q", got)
	}
	names, _ = h.db.TagNamesFor(ctx, rc.ID)
	if names["b0"] != "NotificationChannels" {
		t.Errorf("b0, named alike in both versions, has no report-wide name: %v", names)
	}
	if _, ok := names["u1"]; ok {
		t.Error("u1 has a report-wide name though only one version's mapping names it")
	}
	rt.Close()

	// a report that arrives after its mappings is retraced as it parses
	raw, _ := os.ReadFile(mockTxt)
	rc2 := h.p.Receive(ctx, "again.txt", bytes.NewReader(append(raw, []byte("\n[5.24.7.40] [main ] 2024-10-23 13:03:00.000 GMT+03:00 I x: one more\n")...)))
	if rc2.Err != nil {
		t.Fatal(rc2.Err)
	}
	if st := h.waitDone(t, rc2.ID); st != "ready" {
		t.Fatalf("second report: %s", st)
	}
	h.waitRetraced(t, rc2.ID, key)

	// the same file for a third version, then deleting one of the two that
	// share it keeps the file
	m3 := uploadMapping(t, h, "5.30.0", mapping40)
	if m3.SHA256 != m40.SHA256 {
		t.Fatal("the same file hashed differently")
	}
	if err := h.p.DeleteMapping(ctx, "5.30.0"); err != nil {
		t.Fatal(err)
	}
	if fp, _ := h.dir.MappingPath(m40.SHA256); !exists(fp) {
		t.Error("deleting one of two versions that share a file removed it")
	}

	// a replaced mapping retraces again, and its old file goes
	edited, _ := os.ReadFile(mapping37)
	edited = bytes.Replace(edited, []byte("UpdateApkJob -> x3.g7"), []byte("UpdateApkJobV2 -> x3.g7"), 1)
	m37b, err := h.p.ReceiveMapping(ctx, "5.24.7.37", "mapping.txt", bytes.NewReader(edited), "")
	if err != nil {
		t.Fatal(err)
	}
	key = "5.24.7.37@" + m37b.SHA256 + ",5.24.7.40@" + m40.SHA256
	h.waitRetraced(t, rc.ID, key)
	if fp, _ := h.dir.MappingPath(m37.SHA256); exists(fp) {
		t.Error("the replaced mapping's file is still on disk")
	}
	rt = openSidecar(t, h, rc.ID)
	if got, _ := rt.Tag("5.24.7.37", "g7"); got != "UpdateApkJobV2" {
		t.Errorf("after the replace g7 = %q", got)
	}
	rt.Close()

	// deleting both puts the logs back as written
	for _, v := range []string{"5.24.7.37", "5.24.7.40"} {
		if err := h.p.DeleteMapping(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{rc.ID, rc2.ID} {
		h.waitRetraced(t, id, "")
		dir, _ := h.dir.SubmissionDir(id)
		if exists(filepath.Join(dir, files.RetraceFile)) {
			t.Errorf("%s keeps its sidecar with no mapping", id)
		}
	}
	if names, _ := h.db.TagNamesFor(ctx, rc.ID); names != nil {
		t.Errorf("names after the mappings went: %v", names)
	}
	if err := h.p.DeleteMapping(ctx, "5.24.7.37"); err != store.ErrNotFound {
		t.Errorf("deleting a missing mapping: %v", err)
	}
}

// TestRetraceResumesAtStart: a mapping recorded while no worker ran is
// picked up by the reconcile at start.
func TestRetraceResumesAtStart(t *testing.T) {
	h := newHarness(t, 1)
	h.p.Analyzer = versionsAnalyzer{h}
	ctx := context.Background()
	rc := receiveFile(t, h, mockZip)
	if st := h.waitDone(t, rc.ID); st != "ready" {
		t.Fatalf("status = %s", st)
	}
	// write the mapping behind the pipeline's back, as a process killed
	// between storing it and queueing the retrace would leave it
	raw, _ := os.ReadFile(mapping40)
	sha := sha256hex(raw)
	fp, _ := h.dir.MappingPath(sha)
	if err := os.WriteFile(fp, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.PutMapping(ctx, store.Mapping{Version: "5.24.7.40", SHA256: sha, Size: int64(len(raw)), Classes: 3, FileName: "m.txt", UploadedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if n := h.p.ReconcileRetraces(ctx); n != 1 {
		t.Errorf("reconcile queued %d", n)
	}
	h.waitRetraced(t, rc.ID, "5.24.7.40@"+sha)
	if n := h.p.ReconcileRetraces(ctx); n != 0 {
		t.Errorf("a second reconcile queued %d though nothing moved", n)
	}
}

// TestRetraceFailsInASentence: a mapping file gone from disk fails the
// retrace with a sentence and no sidecar.
func TestRetraceFailsInASentence(t *testing.T) {
	h := newHarness(t, 1)
	h.p.Analyzer = versionsAnalyzer{h}
	ctx := context.Background()
	rc := receiveFile(t, h, mockZip)
	h.waitDone(t, rc.ID)
	m := uploadMapping(t, h, "5.24.7.40", mapping40)
	key := "5.24.7.40@" + m.SHA256
	h.waitRetraced(t, rc.ID, key)

	fp, _ := h.dir.MappingPath(m.SHA256)
	if err := os.Remove(fp); err != nil {
		t.Fatal(err)
	}
	if err := h.db.ClearRetrace(ctx, rc.ID); err != nil {
		t.Fatal(err)
	}
	h.p.ReconcileRetraces(ctx)
	r := h.waitRetraced(t, rc.ID, key)
	if r.State != store.RetraceFailed || !strings.Contains(r.Error, "mapping file for 5.24.7.40 is missing") {
		t.Errorf("retrace = %+v", r)
	}
	dir, _ := h.dir.SubmissionDir(rc.ID)
	if exists(filepath.Join(dir, files.RetraceFile)) {
		t.Error("a failed retrace left a sidecar")
	}
}

func TestReceiveMappingShapes(t *testing.T) {
	h := newHarness(t, 1)
	ctx := context.Background()
	raw, err := os.ReadFile(mapping40)
	if err != nil {
		t.Fatal(err)
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	zipOf := func(members map[string][]byte) []byte {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for name, body := range members {
			f, _ := w.Create(name)
			_, _ = f.Write(body)
		}
		_ = w.Close()
		return b.Bytes()
	}
	good := map[string][]byte{
		"plain":         raw,
		"gzip":          gz.Bytes(),
		"zip named":     zipOf(map[string][]byte{"out/mapping.txt": raw, "out/seeds.txt": []byte("a.B\n")}),
		"zip only file": zipOf(map[string][]byte{"release-mapping.txt": raw, "__MACOSX/._x": []byte("junk")}),
	}
	for name, body := range good {
		m, err := h.p.ReceiveMapping(ctx, "5.24.7.40", name, bytes.NewReader(body), "")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if m.Classes != 3 || m.SHA256 != sha256hex(raw) {
			t.Errorf("%s: %+v", name, m)
		}
	}
	bad := []struct {
		name, version string
		body          []byte
		says          string
	}{
		{"no version", "", raw, "Pick the app version"},
		{"a version with a space", "5.24 beta", raw, "Pick the app version"},
		{"a path as a version", "../x", raw, "Pick the app version"},
		{"empty", "1.0", nil, "The file is empty"},
		{"a log", "1.0", []byte("[5.24.7.37] [main ] 2024-10-23 13:02:28.702 GMT+03:00 I ApplicationContext: onCreate()\n"), "neither a class nor a member"},
		{"comments only", "1.0", []byte("# compiler: R8\n"), "not an R8 or ProGuard mapping"},
		{"bad gzip", "1.0", []byte{0x1F, 0x8B, 0, 0}, "The .gz file is damaged"},
		{"bad zip", "1.0", []byte("PK\x03\x04junk"), "The zip is damaged"},
		{"zip without mapping", "1.0", zipOf(map[string][]byte{"a.txt": raw, "b.txt": raw}), "no mapping.txt"},
		{"zip with two", "1.0", zipOf(map[string][]byte{"a/mapping.txt": raw, "b/mapping.txt": raw}), "more than one mapping.txt"},
		{"gzip of junk", "1.0", gzipOf([]byte("not a mapping at all\n")), "This file is not an R8 or ProGuard mapping"},
	}
	for _, c := range bad {
		_, err := h.p.ReceiveMapping(ctx, c.version, c.name, bytes.NewReader(c.body), "")
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: err = %v, want it to say %q", c.name, err, c.says)
		}
	}
	// nothing a refusal staged stays behind
	ents, _ := os.ReadDir(h.dir.MappingsDir())
	if len(ents) != 1 {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Errorf("the mappings directory holds %v; want the one stored file", names)
	}
}

func TestValidVersion(t *testing.T) {
	for _, v := range []string{"5.24.7.40", "7.20.3", "5.24.7.40-beta", "1"} {
		if !ValidVersion(v) {
			t.Errorf("%q refused", v)
		}
	}
	for _, v := range []string{"", ".5", "5 1", "a/b", strings.Repeat("1", 65)} {
		if ValidVersion(v) {
			t.Errorf("%q accepted", v)
		}
	}
}

func TestReadLineSkipsGiants(t *testing.T) {
	long := strings.Repeat("x", maxRetraceLine+10)
	path := filepath.Join(t.TempDir(), "log.txt")
	if err := os.WriteFile(path, []byte("one\n"+long+"\nthree"), 0o600); err != nil {
		t.Fatal(err)
	}
	ix := &files.Index{}
	var got []string
	err := eachLine(context.Background(), path, ix, func(files.EntryRec) string { return "" }, "1.0", func(n, _ int, _, text string, _ parse.Section) error {
		got = append(got, text)
		return nil
	})
	if err != nil || len(got) != 2 || got[0] != "one" || got[1] != "three" {
		t.Errorf("lines = %q, %v", got, err)
	}
}

func sha256hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func gzipOf(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}
