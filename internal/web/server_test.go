package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/config"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	s, err := New(Deps{Config: config.Defaults, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(t *testing.T, s *Server, path string) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec.Result()
}

func TestHealthz(t *testing.T) {
	res := get(t, newTestServer(t), "/healthz")
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || string(body) != "ok" {
		t.Fatalf("GET /healthz = %d %q, want 200 ok", res.StatusCode, body)
	}
}

func TestStaticHtmxContentType(t *testing.T) {
	res := get(t, newTestServer(t), "/static/htmx.min.js")
	if res.StatusCode != 200 {
		t.Fatalf("GET /static/htmx.min.js = %d", res.StatusCode)
	}
	ct := res.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "text/javascript") && !strings.HasPrefix(ct, "application/javascript") {
		t.Errorf("Content-Type = %q, want a JavaScript type", ct)
	}
	body, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(body), "htmx") || len(body) < 10_000 {
		t.Errorf("htmx.min.js looks wrong: %d bytes", len(body))
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	s := newTestServer(t)
	for _, path := range []string{"/healthz", "/static/app.css", "/", "/analysis", "/nope"} {
		res := get(t, s, path)
		if got := res.Header.Get("Content-Security-Policy"); got != "default-src 'self'" {
			t.Errorf("%s: CSP = %q", path, got)
		}
		if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", path, got)
		}
		if got := res.Header.Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s: Referrer-Policy = %q", path, got)
		}
	}
}

func TestPagesRenderWithNav(t *testing.T) {
	s := newTestServer(t)
	for path, want := range map[string]string{
		"/":         "Submissions",
		"/analysis": "Analysis",
		"/rules":    "Rules",
		"/settings": "Settings",
	} {
		res := get(t, s, path)
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Errorf("GET %s = %d", path, res.StatusCode)
			continue
		}
		if !strings.Contains(string(body), "<title>"+want+" · Sift</title>") {
			t.Errorf("GET %s: title missing %q", path, want)
		}
		if !strings.Contains(string(body), `aria-current="page">`+want) {
			t.Errorf("GET %s: nav does not mark %q current", path, want)
		}
		if strings.Contains(string(body), "cdn.") || strings.Contains(string(body), "https://") {
			t.Errorf("GET %s: page references an external resource", path)
		}
	}
}

func TestAuthWrapsPagesButNotHealthOrStatic(t *testing.T) {
	calls := 0
	deny := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.WriteHeader(http.StatusUnauthorized)
		})
	}
	s, err := New(Deps{Config: config.Defaults, Auth: deny})
	if err != nil {
		t.Fatal(err)
	}
	if res := get(t, s, "/"); res.StatusCode != 401 {
		t.Errorf("/ with denying auth = %d, want 401", res.StatusCode)
	}
	if res := get(t, s, "/healthz"); res.StatusCode != 200 {
		t.Errorf("/healthz with denying auth = %d, want 200", res.StatusCode)
	}
	if res := get(t, s, "/static/app.css"); res.StatusCode != 200 {
		t.Errorf("/static/app.css with denying auth = %d, want 200", res.StatusCode)
	}
	if calls != 1 {
		t.Errorf("auth middleware invoked %d times, want 1 (pages only)", calls)
	}
}
