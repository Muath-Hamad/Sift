package store

import (
	"context"
	"strings"
	"testing"
)

// TestFindSubmissionsForThePalette is 11.1's report search: a substring
// of the device, the app or OS version, the file name, the message or
// the reason, or the whole id in any case; LIKE's wildcards are literal;
// newest first, at most limit.
func TestFindSubmissionsForThePalette(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for i, s := range []NewSubmission{
		{ID: "01AAA", OriginalName: "report.zip", UserMessage: "Messages arrive late", FeedbackReason: "Something's not working", Platform: "android"},
		{ID: "01BBB", OriginalName: "100%_done.txt", Platform: "android"},
		{ID: "01CCC", OriginalName: "ios.zip", UserMessage: "Notifications stop", Platform: "ios"},
	} {
		s.UploadedAt, s.ContainerType, s.SHA256 = int64(i+1), "zip", "sha-"+s.ID
		if err := db.InsertSubmission(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for id, dev := range map[string][4]string{
		"01AAA": {"samsung", "SM-G988B", "5.24.7.40", "13"},
		"01CCC": {"Apple", "iPhone18,1", "5.21.27", "26.6.1"},
	} {
		if _, err := db.w.ExecContext(ctx, `UPDATE submissions SET manufacturer = ?, model = ?, app_version = ?, os_version = ? WHERE id = ?`, dev[0], dev[1], dev[2], dev[3], id); err != nil {
			t.Fatal(err)
		}
	}
	for q, want := range map[string]string{
		"samsung sm":    "01AAA", // the device as the list names it
		"IPHONE":        "01CCC", // any case
		"5.2":           "01CCC,01AAA",
		"26.6":          "01CCC",
		"arrive":        "01AAA",
		"not working":   "01AAA", // the reason
		"100%":          "01BBB", // % is a character, not a wildcard
		"_":             "01BBB", // and so is _
		"01ccc":         "01CCC", // the id
		"01C":           "",      // an id is matched whole
		"no such thing": "",
		"  ":            "",
	} {
		got, err := db.FindSubmissions(ctx, q, 10)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		var ids []string
		for _, s := range got {
			ids = append(ids, s.ID)
		}
		if strings.Join(ids, ",") != want {
			t.Errorf("FindSubmissions(%q) = %v, want %s", q, ids, want)
		}
	}
	if got, _ := db.FindSubmissions(ctx, "zip", 1); len(got) != 1 || got[0].ID != "01CCC" {
		t.Errorf("limit 1 gives %d, want the newest zip", len(got))
	}
}
