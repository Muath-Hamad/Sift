package ingest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/store"
)

// ---- task 8.12: ingest edge cases from the v1 acceptance screening ----

// TestSameNameInTwoFoldersIsNotSkipped is n2: skipped members were keyed by
// base name, so a new member that shared its name with a stored one in
// another folder was listed as skipped too and the member ranges slid.
func TestSameNameInTwoFoldersIsNotSkipped(t *testing.T) {
	h := newHarness(t, 1)
	main, _, nse := iosParts(t)
	first := ready(t, h, receiveFile(t, h, writeFile(t, iosMainName, main)))

	zipPath := writeZip(t,
		[2]string{"a/" + iosMainName, string(main)}, // stored before
		[2]string{"b/" + iosMainName, string(nse)},  // new, same name
	)
	rc := receiveFile(t, h, zipPath)
	if rc.Err != nil || rc.Duplicate || len(rc.Skipped) != 1 || rc.Skipped[0].Of != first.ID {
		t.Fatalf("receipt = %+v", rc)
	}
	sub := ready(t, h, rc)
	logs, err := h.db.LogsFor(context.Background(), sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 || logs[0].DuplicateOf != first.ID || logs[1].DuplicateOf != "" || logs[1].LineCount != 150 || logs[1].LineStart != 2 {
		t.Errorf("logs = %+v", logs)
	}
}

// TestPartialDuplicateKeepsTheHeader is n20: the member that carried the
// launch block was already stored and left out, so the new submission's
// log had no header and listed as "Unknown device". The header comes from
// the submission that holds the skipped member.
func TestPartialDuplicateKeepsTheHeader(t *testing.T) {
	h := newHarness(t, 1)
	main, _, _ := iosParts(t)
	first := ready(t, h, receiveFile(t, h, writeFile(t, iosMainName, main)))
	if first.OSVersion == "" {
		t.Fatal("the main member names no OS version; the fixture no longer tests this")
	}
	sub := ready(t, h, receiveFile(t, h, iosJoinedZip(t)))
	if sub.OSVersion != first.OSVersion || sub.Model != first.Model || sub.AppVersion == "" {
		t.Errorf("header = %q %q %q, want the stored member's %q %q", sub.OSVersion, sub.Model, sub.AppVersion, first.OSVersion, first.Model)
	}
}

// TestTooManyLogsInOneZipIsRefused is n40: a zip of thousands of logs was
// accepted; more than MaxLogMembers is refused with a sentence.
func TestTooManyLogsInOneZipIsRefused(t *testing.T) {
	main, _, _ := iosParts(t)
	var members [][2]string
	for i := 0; i <= MaxLogMembers; i++ {
		// each a distinct log: the line differs
		members = append(members, [2]string{"r/com.example.app " + strconv.Itoa(i) + ".log", string(main) + "2026/09/05 13:27:00:000  💙 [X.m:1 -[X y]]: " + strconv.Itoa(i) + "\n"})
	}
	_, err := Extract(writeZip(t, members...), bothPlatforms(t), DefaultLimits)
	if !errors.Is(err, ErrTooManyLogs) {
		t.Fatalf("Extract = %v, want ErrTooManyLogs", err)
	}
	if res, err := Extract(writeZip(t, members[:MaxLogMembers]...), bothPlatforms(t), DefaultLimits); err != nil || len(res.Members) != MaxLogMembers {
		t.Errorf("%d logs: %v", MaxLogMembers, err)
	} else {
		res.Close()
	}
	h := newHarness(t, 1)
	rc := h.p.Receive(context.Background(), "many.zip", mustOpen(t, writeZip(t, members...)))
	if rc.Err == nil || rc.Err.Error() != ErrTooManyLogs.Error() {
		t.Errorf("receipt = %+v", rc)
	}
	// one limit in the sentence, the one that was crossed (task 9.10, N22)
	if want := "Zip contains more than 16 logs, which is more than one report holds. Upload each report on its own."; ErrTooManyLogs.Error() != want {
		t.Errorf("the sentence = %q, want %q", ErrTooManyLogs, want)
	}
}

func mustOpen(t *testing.T, p string) *os.File {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// TestRetryOnlyRequeuesAFailedParse is n4: Retry of a ready (or queued, or
// parsing) submission would parse it again, concurrently with a running
// parse; it is refused with store.ErrNotFailed.
func TestRetryOnlyRequeuesAFailedParse(t *testing.T) {
	h := newHarness(t, 1)
	sub := ready(t, h, receiveFile(t, h, mockZip))
	if err := h.p.Retry(context.Background(), sub.ID); !errors.Is(err, store.ErrNotFailed) {
		t.Errorf("Retry of a ready submission = %v, want ErrNotFailed", err)
	}
	if err := h.p.Retry(context.Background(), files.NewULID()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Retry of an unknown id = %v, want ErrNotFound", err)
	}
	if st, _, _ := h.db.SubmissionStatus(context.Background(), sub.ID); st != "ready" {
		t.Errorf("status after the refused retry = %s", st)
	}
}

// TestStartSweepsOrphanDirectories is n37: a crash between filing the log
// and inserting its row left files/<id>/ that nothing ever removed. Start
// removes directories without a row and keeps the ones with one.
func TestStartSweepsOrphanDirectories(t *testing.T) {
	h := newHarness(t, 1)
	sub := ready(t, h, receiveFile(t, h, mockZip))
	orphan := files.NewULID()
	odir, _ := h.dir.SubmissionDir(orphan)
	if err := os.MkdirAll(odir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(odir, "log.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	stranger := filepath.Join(h.dir.FilesDir(), "not-a-ulid")
	if err := os.MkdirAll(stranger, 0o750); err != nil {
		t.Fatal(err)
	}

	n, err := h.p.SweepOrphans(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("SweepOrphans = %d, %v; want 1", n, err)
	}
	if _, err := os.Stat(odir); !os.IsNotExist(err) {
		t.Error("the orphan directory is still there")
	}
	kept, _ := h.dir.SubmissionDir(sub.ID)
	for _, p := range []string{kept, stranger} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
}
