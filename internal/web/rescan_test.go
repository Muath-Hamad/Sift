package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/analyze"
	"github.com/Muath-Hamad/sift/internal/store"
)

// TestRescanOnMock is the 5.4 web surface: the per-submission rescan
// answers 202 with the polling fragment, the status fragment reports the
// rescan and then asks for a refresh, events come back under new ids,
// and rescan-all settles to idle.
func TestRescanOnMock(t *testing.T) {
	s, c := newPipelineServer(t)
	ctx := context.Background()
	// the production wiring the harness leaves out: rules and the analyzer
	if _, err := s.deps.DB.SeedRules(ctx, analyze.Builtins()); err != nil {
		t.Fatal(err)
	}
	s.deps.Pipeline.Analyzer = &analyze.Analyzer{DB: s.deps.DB, Files: s.deps.Files, Registry: s.deps.Pipeline.Registry}
	id := uploadMock(t, s, c)

	before, _, err := s.deps.DB.EventsFor(ctx, id, store.AllEvents)
	if err != nil || len(before) != 12 {
		t.Fatalf("events after upload = %d (%v)", len(before), err)
	}
	// the page shows them
	if body := readBody(do(t, s, "GET", "/submissions/"+id, opts{cookie: c})); !strings.Contains(body, `Events <span class="count">12</span>`) {
		t.Error("the submission page does not count the 12 events")
	}

	res := do(t, s, "POST", "/submissions/"+id+"/rescan", opts{cookie: c, htmx: true})
	body := readBody(res)
	if res.StatusCode != 202 || !strings.Contains(body, `data-fragment="job-status"`) || !strings.Contains(body, "Rescanning") {
		t.Fatalf("rescan = %d: %s", res.StatusCode, body)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		res := do(t, s, "GET", "/submissions/"+id+"/status", opts{cookie: c, htmx: true})
		if res.StatusCode == 204 {
			if res.Header.Get("HX-Refresh") != "true" {
				t.Error("settled status should ask for a refresh")
			}
			break
		}
		if b := readBody(res); res.StatusCode != 200 || !strings.Contains(b, "rescanning") {
			t.Fatalf("status while rescanning = %d: %s", res.StatusCode, b)
		}
		if time.Now().After(deadline) {
			t.Fatal("the rescan never finished")
		}
		time.Sleep(20 * time.Millisecond)
	}
	after, _, _ := s.deps.DB.EventsFor(ctx, id, store.AllEvents)
	if len(after) != 12 || after[0].ID <= before[len(before)-1].ID {
		t.Errorf("events after rescan: %+v", after)
	}

	res = do(t, s, "POST", "/rescan", opts{cookie: c, htmx: true})
	body = readBody(res)
	if res.StatusCode != 202 || !strings.Contains(body, `data-fragment="jobs"`) {
		t.Fatalf("rescan all = %d: %s", res.StatusCode, body)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		b := readBody(do(t, s, "GET", "/jobs", opts{cookie: c, htmx: true}))
		if strings.Contains(b, "All jobs finished.") {
			if strings.Contains(b, "hx-trigger") {
				t.Error("an idle jobs fragment must not keep polling")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("jobs never went idle: %s", b)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if res := do(t, s, "POST", "/submissions/01ARZ3NDEKTSV4RRFFQ69G5FAX/rescan", opts{cookie: c, htmx: true}); res.StatusCode != 404 {
		t.Errorf("unknown id = %d", res.StatusCode)
	}
	if res := do(t, s, "POST", "/submissions/"+id+"/rescan", opts{cookie: c}); res.StatusCode < 400 {
		t.Errorf("a plain POST without a CSRF token was accepted: %d", res.StatusCode)
	}
	if res := do(t, s, "POST", "/rescan", opts{}); res.StatusCode != 401 && res.StatusCode != 303 {
		t.Errorf("no session = %d", res.StatusCode)
	}
}
