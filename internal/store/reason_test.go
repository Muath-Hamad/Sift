package store

import (
	"context"
	"strings"
	"testing"
)

// TestFeedbackReason is task 10.2 in the store: migration 0008 fills the
// reason of the reports already on file from their "reason — comment"
// message and nothing else; a new report stores the reason ingest read;
// the list filters by it exactly and the filter bar offers the reasons on
// file.
func TestFeedbackReason(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.migrate(ctx, 7); err != nil {
		t.Fatal(err)
	}
	insert := func(id, platform, container, msg string) {
		t.Helper()
		if _, err := db.w.ExecContext(ctx, `INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, user_message, platform, parse_status)
			VALUES (?, 1, 'a', ?, ?, 1, NULLIF(?, ''), ?, 'ready')`, id, container, "sha-"+id, msg, platform); err != nil {
			t.Fatal(err)
		}
	}
	insert("01A", "android", "zip", "Something's not working — Messages arrive late unless I open the app")
	insert("01B", "android", "zip", "شيء لا يعمل — الرسائل تصل متأخرة")
	insert("01C", "android", "zip", "Other")                               // reason only: reads like a comment
	insert("01D", "ios", "zip", "Crashes — twice a day")                   // no feedback form on iOS
	insert("01E", "android", "text", "Pasted — by hand")                   // a bare log has no Feedback.txt
	insert("01F", "android", "zip", strings.Repeat("x", 61)+" — too long") // not a one-line category
	insert("01G", "android", "zip", "first line\nsecond — line")           // the dash is past a newline
	insert("01H", "android", "zip", " — nothing before the dash")          // no reason at all
	insert("01I", "android", "zip", "")

	if n, err := db.migrate(ctx, 8); err != nil || n != 1 {
		t.Fatalf("migrating from 0007 to 0008 applied %d (%v), want 0008 alone", n, err)
	}
	// the rest of the schema, which the store's reads expect
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"01A": "Something's not working", "01B": "شيء لا يعمل"}
	for _, id := range []string{"01A", "01B", "01C", "01D", "01E", "01F", "01G", "01H", "01I"} {
		s, err := db.GetSubmission(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if s.FeedbackReason != want[id] {
			t.Errorf("%s: backfilled reason = %q, want %q", id, s.FeedbackReason, want[id])
		}
	}

	// a new report keeps what ingest read
	if err := db.InsertSubmission(ctx, NewSubmission{ID: "01J", UploadedAt: 2, OriginalName: "b.zip", ContainerType: "zip", SHA256: "sha-01J",
		UserMessage: "Other — it crashed twice", FeedbackReason: "Other", Platform: "android"}); err != nil {
		t.Fatal(err)
	}
	if s, _ := db.GetSubmission(ctx, "01J"); s.FeedbackReason != "Other" {
		t.Errorf("inserted reason = %q", s.FeedbackReason)
	}

	// the filter is exact, and the select offers the reasons on file
	for reason, ids := range map[string]string{"Other": "01J", "Something's not working": "01A", "Something": "", "": "01J,01I,01H,01G,01F,01E,01D,01C,01B,01A"} {
		res, err := db.ListSubmissions(ctx, ListFilter{Reason: reason, PageSize: 50})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range res.Rows {
			got = append(got, r.ID)
		}
		if strings.Join(got, ",") != ids || res.Total != len(got) {
			t.Errorf("reason %q lists %v (total %d), want %s", reason, got, res.Total, ids)
		}
	}
	o, err := db.SubmissionFilterOptions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(o.Reasons, "|") != "Other|Something's not working|شيء لا يعمل" {
		t.Errorf("reasons offered = %q", o.Reasons)
	}
}
