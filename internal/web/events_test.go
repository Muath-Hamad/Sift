package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/analyze"
)

// TestEventsTabDismissAndMute is 5.6's acceptance over the real pipeline:
// the mock uploads to six events; dismissing one hides it from the tab,
// from the viewer's gutter and from the tab strip's count until
// show_dismissed=1; muting a signature hides its event the same way; both
// are reversible and the events table never changes size (§8.5). Since
// 8.19 a dismiss or restore answers with its own row only, plus the
// counts out of band.
func TestEventsTabDismissAndMute(t *testing.T) {
	s, c := newPipelineServer(t)
	ctx := context.Background()
	if _, err := s.deps.DB.SeedRules(ctx, analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	id := uploadMock(t, s, c)

	rows := func() int {
		t.Helper()
		var n int
		if err := s.deps.DB.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	tab := func(query string) string {
		t.Helper()
		res := do(t, s, "GET", "/submissions/"+id+"/events"+query, opts{cookie: c, htmx: true})
		if res.StatusCode != 200 {
			t.Fatalf("GET events%s = %d", query, res.StatusCode)
		}
		return readBody(res)
	}
	page := func(query string) string {
		t.Helper()
		return readBody(do(t, s, "GET", "/submissions/"+id+query, opts{cookie: c}))
	}
	countRows := func(body string) int { return strings.Count(body, `data-event-row=`) }
	// gutter is what the lines API marks on line n: the viewer's gutter
	gutter := func(n int) string {
		t.Helper()
		res := do(t, s, "GET", "/api/submissions/"+id+"/lines?section=logger&limit=1&line="+strconv.Itoa(n), opts{cookie: c})
		var got linesResponse
		if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		for _, it := range got.Lines {
			if it.N == n {
				return fmt.Sprint(it.Ev)
			}
		}
		t.Fatalf("line %d is not in its own window", n)
		return ""
	}

	const events = 10 // four of 5.3 left after 10.4, and the six 10.1's rules add (lines 743–754)
	if n := rows(); n != events {
		t.Fatalf("the mock produced %d events, want %d", n, events)
	}

	// The tab lists all ten, each with a line link and a Dismiss button;
	// the two LOGCAT lines Android writes itself (467, 609) are not among
	// them since 10.4.
	first := tab("")
	if got := countRows(first); got != events {
		t.Fatalf("the events tab lists %d events, want %d:\n%s", got, events, first)
	}
	for _, want := range []string{
		`data-fragment="events-list"`,
		`data-line="924"`, `data-line="935"`, `data-line="744"`,
		`>line 924</button>`,
		`rule “Job failed”`,
		`name="note"`,
		`hx-post="/events/`,
		`>Dismiss</button>`,
	} {
		if !strings.Contains(first, want) {
			t.Errorf("the events tab lacks %q", want)
		}
	}
	if strings.Contains(first, `data-line="467"`) || strings.Contains(first, `data-line="609"`) {
		t.Error("the events tab still lists Android's own start-up noise")
	}
	if strings.Contains(first, ` style="`) {
		t.Error("inline style attribute present; CSP default-src 'self' blocks them")
	}

	// The Job failed event, by the rule that produced it.
	var jobFailed, signature int64
	if err := s.deps.DB.Reader().QueryRowContext(ctx,
		`SELECT e.id, COALESCE(e.signature_id,0) FROM events e JOIN rules r ON r.id = e.rule_id
		 WHERE e.submission_id = ? AND r.name = 'Job failed'`, id).Scan(&jobFailed, &signature); err != nil {
		t.Fatal(err)
	}
	if signature == 0 {
		t.Fatal("the Job failed event has no signature; 5.6 cannot mute it")
	}
	dismiss := "/events/" + itoa(jobFailed) + "/dismiss"

	if g := gutter(935); g != fmt.Sprintf("[%d]", jobFailed) {
		t.Fatalf("the gutter on line 935 = %s, want the Job failed event", g)
	}

	// Dismissing it with a note takes it off the tab and out of the count.
	res := do(t, s, "POST", dismiss, opts{cookie: c, htmx: true, form: url.Values{"note": {"known flake"}}})
	body := readBody(res)
	if res.StatusCode != 200 {
		t.Fatalf("dismiss = %d: %s", res.StatusCode, body)
	}
	if trig := res.Header.Get("HX-Trigger"); !strings.Contains(trig, "submission-updated") {
		t.Errorf("HX-Trigger = %q, want submission-updated", trig)
	} else {
		for _, want := range []string{`"hidden_dismissed":1`, `"default_count":9`, `"shown":false`, fmt.Sprintf(`"event":%d`, jobFailed)} {
			if !strings.Contains(trig, want) {
				t.Errorf("HX-Trigger = %q, want %s", trig, want)
			}
		}
	}
	// the answer replaces the row with nothing: the default view hides it
	if got := countRows(body); got != 0 {
		t.Errorf("after dismissing, the answer holds %d rows, want none", got)
	}
	if !strings.Contains(body, `id="events-tab-total" hx-swap-oob="true">9<`) {
		t.Errorf("the list's own count was not refreshed to 9:\n%s", body)
	}
	if got := countRows(tab("")); got != events-1 {
		t.Errorf("after dismissing, the tab lists %d events, want %d", got, events-1)
	}
	if !strings.Contains(body, "1 dismissed event hidden") || !strings.Contains(body, ">Show</button>") {
		t.Errorf("the tab does not offer to show the dismissed event:\n%s", body)
	}
	if strings.Contains(body, `data-line="935"`) {
		t.Error("the dismissed event is still listed")
	}
	if !strings.Contains(body, `hx-swap-oob="innerHTML:#events-tab-button .count">9<`) {
		t.Error("the tab strip's count was not refreshed to 9")
	}

	// It is gone from the viewer's gutter and from the tab strip too.
	p := page("")
	if g := gutter(935); g != "[]" {
		t.Errorf("the dismissed event is still in the gutter: %s", g)
	}
	if !strings.Contains(p, `Events <span class="count">9</span>`) {
		t.Error("the tab strip still counts the dismissed event")
	}
	if n := rows(); n != events {
		t.Fatalf("dismissing changed the events table: %d rows", n)
	}

	// show_dismissed=1 brings it back, greyed, with its note and Restore.
	shown := tab("?show_dismissed=1")
	if got := countRows(shown); got != events {
		t.Errorf("with show_dismissed the tab lists %d events, want %d", got, events)
	}
	for _, want := range []string{"event-row dismissed", "known flake", ">Restore</button>", "1 dismissed event shown", ">Hide</button>"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the tab with show_dismissed lacks %q", want)
		}
	}
	// The page reached the same way agrees, and still hides it from the viewer.
	pd := page("?tab=events&show_dismissed=1")
	if !strings.Contains(pd, ">Restore</button>") {
		t.Error("?show_dismissed=1 on the page did not open the tab with dismissed events")
	}
	if strings.Count(pd, `data-event="`+itoa(jobFailed)+`" data-line="935" data-section="0">`) != 0 {
		t.Error("?show_dismissed=1 also unhid the event in the docked panel")
	}

	// Restoring from the show_dismissed view keeps the row, now plain.
	body = readBody(do(t, s, "POST", "/events/"+itoa(jobFailed)+"/undismiss?show_dismissed=1", opts{cookie: c, htmx: true}))
	if got := countRows(body); got != 1 || strings.Contains(body, "event-row dismissed") || strings.Contains(body, "dismissed event hidden") {
		t.Errorf("after restoring, the answer is:\n%s", body)
	}
	if countRows(tab("")) != events {
		t.Error("the restored event is not back in the tab")
	}
	if g := gutter(935); g != fmt.Sprintf("[%d]", jobFailed) {
		t.Errorf("the restored event did not come back to the gutter: %s", g)
	}

	// Muting its signature hides the same event, without dismissing it.
	if _, err := s.deps.DB.Writer().ExecContext(ctx, `UPDATE signatures SET muted = 1, muted_note = 'noise' WHERE id = ?`, signature); err != nil {
		t.Fatal(err)
	}
	muted := tab("")
	if got := countRows(muted); got != events-1 {
		t.Errorf("with the signature muted the tab lists %d events, want %d", got, events-1)
	}
	if !strings.Contains(muted, "1 event on muted signatures hidden") {
		t.Errorf("the tab does not say why the event is missing:\n%s", muted)
	}
	if g := gutter(935); g != "[]" {
		t.Errorf("a muted signature's event stayed in the gutter: %s", g)
	}
	if s := tab("?show_muted=1"); countRows(s) != events || !strings.Contains(s, "muted signature") {
		t.Errorf("show_muted did not reveal the muted event:\n%s", s)
	}
	if _, err := s.deps.DB.Writer().ExecContext(ctx, `UPDATE signatures SET muted = 0 WHERE id = ?`, signature); err != nil {
		t.Fatal(err)
	}
	if got := countRows(tab("")); got != events {
		t.Errorf("after unmuting the tab lists %d events, want %d", got, events)
	}

	// Nothing was ever deleted.
	if n := rows(); n != events {
		t.Fatalf("the events table ends with %d rows, want %d", n, events)
	}

	// Guards.
	if res := do(t, s, "POST", "/events/999999/dismiss", opts{cookie: c, htmx: true}); res.StatusCode != 404 {
		t.Errorf("dismissing an unknown event = %d", res.StatusCode)
	}
	if res := do(t, s, "POST", dismiss, opts{cookie: c}); res.StatusCode < 400 {
		t.Errorf("a plain POST without a CSRF token was accepted: %d", res.StatusCode)
	}
	if res := do(t, s, "GET", "/submissions/"+id+"/events", opts{}); res.StatusCode != 401 && res.StatusCode != 303 {
		t.Errorf("no session = %d", res.StatusCode)
	}
	if res := do(t, s, "GET", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/events", opts{cookie: c, htmx: true}); res.StatusCode != 404 {
		t.Errorf("events for an unknown submission = %d", res.StatusCode)
	}
}

// TestEventsTabEmpty is the copy from §10 when a submission is clean.
func TestEventsTabEmpty(t *testing.T) {
	s, c := newSubmissionServer(t)
	if _, err := s.deps.DB.Writer().Exec(`DELETE FROM events`); err != nil {
		t.Fatal(err)
	}
	body := readBody(do(t, s, "GET", "/submissions/"+subID+"/events", opts{cookie: c, htmx: true}))
	if !strings.Contains(body, "No problems detected.") {
		t.Errorf("an empty events tab reads: %s", body)
	}
}

// TestEventsTabSectionScopeHasNoLineLink: a section-scope event (blocked
// threads) has line_start 0 and no place in the log to jump to — see the
// decision of 2026-09-02 in docs/DECISIONS.md.
func TestEventsTabSectionScopeHasNoLineLink(t *testing.T) {
	s, c := newSubmissionServer(t)
	if _, err := s.deps.DB.Writer().Exec(`DELETE FROM events`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.deps.DB.Writer().Exec(`INSERT INTO events (submission_id, kind, severity, section, line_start, line_end, summary, dismissed)
		VALUES (?, 'blocked', 'high', 0, 0, 0, '3 blocked threads', 0)`, subID); err != nil {
		t.Fatal(err)
	}
	body := readBody(do(t, s, "GET", "/submissions/"+subID+"/events", opts{cookie: c, htmx: true}))
	if strings.Contains(body, `data-line="0"`) || strings.Contains(body, ">line 0<") {
		t.Errorf("a section-scope event was given a line link:\n%s", body)
	}
	for _, want := range []string{"3 blocked threads", "whole section", ">Dismiss</button>"} {
		if !strings.Contains(body, want) {
			t.Errorf("the section-scope row lacks %q", want)
		}
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
