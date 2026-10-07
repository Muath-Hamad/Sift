package store

import (
	"context"
	"strings"
	"testing"
)

// seedSortable inserts six submissions that between them order every
// column of the list differently (task 12.4): two platforms, a failed and
// a queued parse that have no device, span, version or severity, a span
// and an error count that tie, a device in lower case, and versions that
// sort wrong as text (5.9 against 5.10). The letter is the upload order,
// A the newest. Each report holds the signature with id 1.
func seedSortable(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	type row struct {
		id, platform, status, manu, model, os, app string
		uploaded, cs, ce                           int64
		crash, errs, exc                           int
		worst, review                              string
	}
	rows := []row{
		{"A", "android", "ready", "Google", "Pixel 4a", "11", "5.9.0", 6, 1000, 1100, 0, 2, 1, "medium", "reviewed"},
		{"B", "ios", "ready", "Apple", "iPhone 12", "15.1", "5.10.0", 5, 2000, 2500, 1, 2, 3, "critical", "reviewing"},
		{"C", "android", "failed", "", "", "", "", 4, 0, 0, 0, 0, 0, "", ""},
		{"D", "android", "ready", "samsung", "Galaxy S21", "12", "5.24.7.40", 3, 1500, 2000, 0, 5, 0, "", ""},
		{"E", "android", "queued", "", "", "", "", 2, 0, 0, 0, 0, 0, "", ""},
		{"F", "ios", "ready", "Apple", "iPhone 15", "17.2", "5.24.7", 1, 3000, 3050, 2, 0, 0, "low", "reviewed"},
	}
	if _, err := db.w.ExecContext(ctx, `INSERT INTO signatures (id, hash, section, level, tag, normalized, sample, file_count, total_count)
		VALUES (1, 'h-sorted', 0, 'E', 'Net', 'connect failed', 'connect failed', 6, 6)`); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if _, err := db.w.ExecContext(ctx, `INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes,
			platform, parse_status, manufacturer, model, os_version, app_version, content_start, content_end,
			crash_count, error_count, exception_count, worst_severity)
			VALUES (?, ?, ?, 'zip', ?, 1, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, 0), NULLIF(?, 0), ?, ?, ?, NULLIF(?, ''))`,
			r.id, r.uploaded, r.id+".zip", "sha-"+r.id, r.platform, r.status, r.manu, r.model, r.os, r.app, r.cs, r.ce,
			r.crash, r.errs, r.exc, r.worst); err != nil {
			t.Fatal(err)
		}
		if r.review != "" {
			if err := db.SetReview(ctx, r.id, r.review, "Reviewer", "", 1); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.w.ExecContext(ctx, `INSERT INTO signature_occurrences (signature_id, submission_id, count, first_line) VALUES (1, ?, 1, 1)`, r.id); err != nil {
			t.Fatal(err)
		}
	}
}

// listOrder is the ids a list shows, in order.
func listOrder(t *testing.T, db *DB, f ListFilter) string {
	t.Helper()
	res, err := db.ListSubmissions(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range res.Rows {
		ids = append(ids, s.ID)
	}
	return strings.Join(ids, "")
}

// TestListSortsByEveryColumn is task 12.4 in the store: each column's key
// in both directions, a value a row does not have last both ways, ties
// the newest upload first both ways, and a key not on the list the
// default order — never SQL of the address's making.
func TestListSortsByEveryColumn(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seedSortable(t, db)

	for _, c := range []struct {
		key        string
		desc, asc  string
		whatItTies string
	}{
		{"", "ABCDEF", "ABCDEF", "the default, whatever the direction"},
		{"uploaded", "ABCDEF", "FEDCBA", ""},
		{"device", "DAFBCE", "BFADCE", "samsung sorts as Samsung; no device last both ways"},
		{"os", "DACEFB", "ADCEBF", "Android before iOS either way; no version last within it"},
		{"app", "DFBACE", "ABFDCE", "5.9 before 5.10; no version last both ways"},
		{"span", "BDAFCE", "FADBCE", "B and D are both 500 ms long: by their start"},
		{"crash", "FBACDE", "ACDEBF", "four reports without a crash, newest first both ways"},
		{"err", "DABCEF", "CEFABD", "A and B have two errors each"},
		{"exc", "BACDEF", "CDEFAB", ""},
		{"status", "CEABDF", "ABDFEC", "failed, then queued, then ready"},
		{"severity", "BAFDCE", "DFABCE", "a report not parsed has no severity, last both ways"},
		{"review", "BAFCDE", "CDEAFB", "in review, then reviewed, then not reviewed"},
		{"bogus", "ABCDEF", "ABCDEF", "a key not on the list is the default"},
		{"uploaded_at; DROP TABLE submissions", "ABCDEF", "ABCDEF", "nor is anything else"},
	} {
		for _, asc := range []bool{false, true} {
			want := c.desc
			if asc {
				want = c.asc
			}
			if got := listOrder(t, db, ListFilter{Sort: Sort{Key: c.key, Asc: asc}}); got != want {
				t.Errorf("sort %q asc=%v lists %s, want %s (%s)", c.key, asc, got, want, c.whatItTies)
			}
			// the same order a page at a time: the tiebreak holds across pages
			var paged string
			for page := 1; page <= 3; page++ {
				paged += listOrder(t, db, ListFilter{Sort: Sort{Key: c.key, Asc: asc}, Page: page, PageSize: 2})
			}
			if paged != want {
				t.Errorf("sort %q asc=%v two at a time lists %s, want %s", c.key, asc, paged, want)
			}
		}
	}
	// a filter and a sort together
	if got := listOrder(t, db, ListFilter{Platform: "ios", Sort: Sort{Key: "span"}}); got != "BF" {
		t.Errorf("iOS by span lists %s, want BF", got)
	}
	// every key the web layer may send is one the store orders by
	for _, k := range SubmissionSorts {
		if submissionOrder(Sort{Key: k}, "s.") == submissionOrder(Sort{Key: "bogus"}, "s.") && k != "uploaded" {
			t.Errorf("key %q sorts the default way", k)
		}
	}
}

// TestSignatureSubmissionsSortLikeTheList: the signature page's report
// list has the list's columns and sorts the same way (12.4).
func TestSignatureSubmissionsSortLikeTheList(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seedSortable(t, db)
	for _, k := range append([]string{"", "bogus"}, SubmissionSorts...) {
		for _, asc := range []bool{false, true} {
			s := Sort{Key: k, Asc: asc}
			subs, err := db.SignatureSubmissions(ctx, 1, AnalysisFilter{}, s, 50)
			if err != nil {
				t.Fatalf("sort %q: %v", k, err)
			}
			var got string
			for _, r := range subs {
				got += r.ID
			}
			if want := listOrder(t, db, ListFilter{Sort: s}); got != want {
				t.Errorf("sort %q asc=%v: the signature's reports are %s, the list's %s", k, asc, got, want)
			}
		}
	}
	// a limit keeps the first of the order, not the first uploaded
	subs, err := db.SignatureSubmissions(ctx, 1, AnalysisFilter{}, Sort{Key: "span"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 2 || subs[0].ID != "B" || subs[1].ID != "D" {
		t.Errorf("the two longest are %+v, want B and D", subs)
	}
}

// TestVersionKeyOrdersByNumbers: 5.9 before 5.10, a missing part before
// a zero, a suffix read for its number, an empty version NULL.
func TestVersionKeyOrdersByNumbers(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	rows, err := db.r.QueryContext(ctx, `WITH v(s) AS (VALUES ('5.10'), (''), ('5.9.1'), ('10.0'), ('5.9'), ('7.0-beta'), ('5.9.0.2'), (NULL))
		SELECT COALESCE(s, 'null') FROM v ORDER BY `+versionKey("s")+` ASC NULLS LAST, s`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if want := "5.9 5.9.0.2 5.9.1 5.10 7.0-beta 10.0 null "; strings.Join(got, " ") != want {
		t.Errorf("versions sort as %q, want %q", strings.Join(got, " "), want)
	}
}

// TestRecurringProblemsSortByEveryColumn is the analysis page's top list
// sorted by each header (12.4), unfiltered (the counts kept on each
// signature) and filtered (the counts joined from the occurrences).
func TestRecurringProblemsSortByEveryColumn(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"01A", "01B", "01C"} {
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: 1, OriginalName: id, ContainerType: "text", SHA256: "sha-" + id, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
	}
	sig := func(name, level, tag string, count int) SignatureOcc {
		return SignatureOcc{Hash: "h-" + name, Level: level, Tag: tag, Normalized: name, Sample: name, Count: count, FirstLine: 1}
	}
	// 1 connect failed: 2 files, 6 lines · 2 buffer underrun: 1, 10 ·
	// 3 fatal crash: 1, 1, no tag · 4 about to start: 3, 6 · 5 Bad gateway: 1, 3
	write := func(id string, sigs ...SignatureOcc) {
		t.Helper()
		if err := db.WriteAnalysis(ctx, id, &Analysis{Signatures: sigs}); err != nil {
			t.Fatal(err)
		}
	}
	write("01A", sig("connect failed", "E", "Net", 5), sig("buffer underrun", "W", "audio", 10), sig("fatal crash", "F", "", 1), sig("about to start", "I", "Zeta", 2))
	write("01B", sig("connect failed", "E", "Net", 1), sig("about to start", "I", "Zeta", 2), sig("Bad gateway", "E", "net", 3))
	write("01C", sig("about to start", "I", "Zeta", 2))
	short := map[string]string{"connect failed": "1", "buffer underrun": "2", "fatal crash": "3", "about to start": "4", "Bad gateway": "5"}

	for _, f := range []AnalysisFilter{{}, {Platform: "android"}} {
		order := func(q SignatureQuery) string {
			t.Helper()
			q.Section, q.Limit = SectionAny, 10
			stats, _, err := db.TopSignatures(ctx, f, q)
			if err != nil {
				t.Fatal(err)
			}
			var out string
			for _, s := range stats {
				out += short[s.Normalized]
			}
			return out
		}
		for _, c := range []struct {
			key       string
			desc, asc string
		}{
			{"", "41253", "41253"},
			{"files", "41253", "35214"},
			{"total", "24153", "35142"},
			{"level", "31524", "42153"},     // F E W I; the two E by files
			{"tag", "41523", "21543"},       // Net and net tie, by files; no tag last both ways
			{"signature", "31254", "45213"}, // case does not count
			{"bogus", "41253", "41253"},
		} {
			for _, asc := range []bool{false, true} {
				want := c.desc
				if asc {
					want = c.asc
				}
				if got := order(SignatureQuery{Sort: Sort{Key: c.key, Asc: asc}}); got != want {
					t.Errorf("filter %+v: sort %q asc=%v gives %s, want %s", f, c.key, asc, got, want)
				}
			}
		}
	}
}
