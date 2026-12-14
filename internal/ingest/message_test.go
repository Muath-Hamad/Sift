package ingest

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/store"
)

// The message-only fixtures are the mock reports' zips without their
// logs: the real folder and the real message member, byte for byte
// (task 13.4).
const (
	androidMessageZip = "../../testdata/android/message-only.zip"
	iosMessageZip     = "../../testdata/ios/message-only.zip"
)

func TestAMessageOnlyZipIsAReportWithoutALog(t *testing.T) {
	for _, c := range []struct {
		path, plat, message, reason, member string
	}{
		{androidMessageZip, "android", "Something's not working — Messages arrive late unless I open the app", "Something's not working", "Feedback.txt"},
		{iosMessageZip, "ios", "Notifications stop arriving until I open the app", "", "message_description_other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1.txt"},
	} {
		res, err := Extract(c.path, bothPlatforms(t), DefaultLimits)
		if err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if string(res.Platform) != c.plat || res.Message != c.message || res.Reason != c.reason || len(res.Members) != 0 || filepath.Base(res.MessagePath) != c.member || res.Container != Zip {
			t.Errorf("%s: %+v", c.path, res)
		}
		if err := res.Close(); err != nil {
			t.Error(err)
		}
	}

	// the app's zip zipped again is read through, as a report with a log is
	inner, err := os.ReadFile(iosMessageZip)
	if err != nil {
		t.Fatal(err)
	}
	p := writeFile(t, "again.zip", zipOf(t, [2]string{"report.zip", string(inner)}))
	res, err := Extract(p, bothPlatforms(t), DefaultLimits)
	if err != nil || res.Platform != "ios" || res.Message != "Notifications stop arriving until I open the app" {
		t.Fatalf("zipped again: %+v %v", res, err)
	}
	res.Close()
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".nested-*")); len(left) != 0 {
		t.Errorf("the inner copy outlived the result: %v", left)
	}
}

func TestAMessageWithoutAPlatformOrTextIsStillRefused(t *testing.T) {
	feedback := "======== FEEDBACK =========\nReason: Other\n"
	for _, c := range []struct {
		name string
		body []byte
		want string
	}{
		// a text file that is neither app's message says what it is
		{"notes.zip", zipOf(t, [2]string{"notes.txt", "call me back"}), "This zip holds no debug log, only notes.txt. "},
		// the app's message with nothing in it, or not text, is nothing to keep
		{"empty-feedback.zip", zipOf(t, [2]string{"r/Feedback.txt", "======== FEEDBACK =========\nReason:\nComment:\n"}), "This zip holds no debug log, and the tester's message in it (Feedback.txt) is empty or not text"},
		{"empty-ios.zip", zipOf(t, [2]string{"r/message_description_other_x.txt", ""}), "This zip holds no debug log, and the tester's message in it (message_description_other_x.txt) is empty or not text"},
		{"binary-ios.zip", zipOf(t, [2]string{"r/message_description_other_x.txt", "\xff\xfe\x00b"}), "This zip holds no debug log, and the tester's message in it (message_description_other_x.txt) is empty or not text"},
		{"huge-ios.zip", zipOf(t, [2]string{"r/message_description_other_x.txt", strings.Repeat("a", int(DefaultLimits.MaxMessage)+1)}), "This zip holds no debug log, and its one file (message_description_other_x.txt) is larger than 64 KB, more than a tester's message. "},
		// two members are not one message: the zip is refused as before
		{"message-and-picture.zip", zipOf(t, [2]string{"r/Feedback.txt", feedback}, [2]string{"r/shot.png", "\x89PNG"}), "This zip holds no debug log, only Feedback.txt and shot.png. "},
	} {
		_, err := Extract(writeFile(t, c.name, c.body), bothPlatforms(t), DefaultLimits)
		if !errors.Is(err, ErrNoLogInZip) || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%s: %v\n want %q…", c.name, err, c.want)
		}
	}

	// a Feedback.txt on its own, out of its zip, has no report around it
	_, err := Extract(writeFile(t, "Feedback.txt", []byte(feedback)), bothPlatforms(t), DefaultLimits)
	if !errors.Is(err, ErrNotLog) || !strings.Contains(err.Error(), "without the log") {
		t.Errorf("loose Feedback.txt: %v", err)
	}
}

func TestReceiveKeepsAMessageOnlyReportApart(t *testing.T) {
	h := newHarness(t, 1)
	ctx := context.Background()
	rc := receiveFile(t, h, androidMessageZip)
	if rc.Err != nil || rc.ID == "" || rc.Duplicate || !rc.MessageOnly || rc.Logs != 0 {
		t.Fatalf("receipt = %+v", rc)
	}
	sub, err := h.db.GetSubmission(ctx, rc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sub.ParseStatus != store.StatusMessage || sub.Platform != "android" || sub.ContainerType != "zip" || sub.OriginalName != "message-only.zip" ||
		sub.UserMessage != "Something's not working — Messages arrive late unless I open the app" || sub.FeedbackReason != "Something's not working" || sub.SHA256 == "" {
		t.Errorf("submission = %+v", sub)
	}
	dir, _ := h.dir.SubmissionDir(rc.ID)
	for _, f := range []string{"original.zip", "message.txt"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s missing: %v", f, err)
		}
	}
	for _, f := range []string{"log.txt", "log.idx"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s exists for a report without a log: %v", f, err)
		}
	}
	orig, _ := os.ReadFile(filepath.Join(dir, "original.zip"))
	want, _ := os.ReadFile(androidMessageZip)
	if !bytes.Equal(orig, want) {
		t.Error("the upload was not filed byte for byte")
	}
	if logs, err := h.db.LogsFor(ctx, rc.ID); err != nil || len(logs) != 0 {
		t.Errorf("submission_logs = %v %v", logs, err)
	}

	// nothing parses, indexes, rescans or retraces it
	if ok, err := h.db.Claim(ctx, rc.ID); ok || err != nil {
		t.Errorf("a parse worker claimed it: %v %v", ok, err)
	}
	if ids, _ := h.db.QueuedIDs(ctx); len(ids) != 0 {
		t.Errorf("queued = %v", ids)
	}
	if ids, _ := h.db.ReadyIDs(ctx); len(ids) != 0 {
		t.Errorf("ready (rescan, index check) = %v", ids)
	}
	if checked, rebuilt, err := h.p.VerifyIndexes(ctx); checked != 0 || rebuilt != 0 || err != nil {
		t.Errorf("VerifyIndexes = %d %d %v", checked, rebuilt, err)
	}
	if n, err := h.p.RescanAll(ctx); n != 0 || err != nil {
		t.Errorf("RescanAll = %d %v", n, err)
	}
	if ts, err := h.db.RetraceTargets(ctx); len(ts) != 0 || err != nil {
		t.Errorf("RetraceTargets = %v %v", ts, err)
	}
	if s, err := h.db.Summary(ctx, store.AnalysisFilter{}); s.Submissions != 0 || err != nil {
		t.Errorf("Analysis counts it: %+v %v", s, err)
	}

	// the same report again, under any name, is the one already here
	b, _ := os.ReadFile(androidMessageZip)
	again := h.p.Receive(ctx, "Android_again", bytes.NewReader(b))
	if !again.Duplicate || again.DuplicateOf != rc.ID || again.Err != nil {
		t.Errorf("again = %+v", again)
	}

	// iOS too
	ios := receiveFile(t, h, iosMessageZip)
	if ios.Err != nil || !ios.MessageOnly {
		t.Fatalf("ios = %+v", ios)
	}
	if sub, _ := h.db.GetSubmission(ctx, ios.ID); sub.Platform != "ios" || sub.ParseStatus != store.StatusMessage {
		t.Errorf("ios submission = %+v", sub)
	}
}

// Two testers who picked the same reason and typed nothing sent the same
// text; their reports' folders differ, so both are kept (task 13.4).
func TestTheSameWordsFromTwoReportsAreTwoReports(t *testing.T) {
	h := newHarness(t, 1)
	feedback := "======== FEEDBACK =========\nReason: Something's not working\nComment:\n"
	a := h.p.Receive(context.Background(), "a.zip", bytes.NewReader(zipOf(t, [2]string{"Android_X_11111111-1111-1111-1111-111111111111_2026-11-24T14:12:18/Feedback.txt", feedback})))
	b := h.p.Receive(context.Background(), "b.zip", bytes.NewReader(zipOf(t, [2]string{"Android_X_22222222-2222-2222-2222-222222222222_2026-11-24T14:12:18/Feedback.txt", feedback})))
	if a.Err != nil || b.Err != nil || a.Duplicate || b.Duplicate || a.ID == b.ID {
		t.Fatalf("a = %+v\nb = %+v", a, b)
	}
	if messageKey("p", "m") == messageKey("p", "m ") || messageKey("a/b", "c") == messageKey("a", "b/c") {
		t.Error("messageKey runs path and text together")
	}
}
