package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
)

// Middleware gates routes on a valid session.
type Middleware struct {
	Sessions *Sessions
}

type ctxKey struct{}

// Require allows the request through when its cookie names a live session
// and stores the token in the context. Otherwise: /api/* and htmx requests
// get 401 (htmx additionally gets HX-Redirect so the page navigates to
// login), and page requests are redirected to /login?next=… — with
// reason=expired when a cookie was present but no longer valid.
func (m *Middleware) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := TokenFromRequest(r)
		ok, err := m.Sessions.Valid(r.Context(), token)
		if err != nil {
			http.Error(w, "Could not check the session; try again.", http.StatusInternalServerError)
			return
		}
		if ok {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, token)))
			return
		}

		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.Error(w, "Not signed in.", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", "/login")
			http.Error(w, "Not signed in.", http.StatusUnauthorized)
			return
		}
		q := url.Values{}
		if r.URL.Path != "/" || r.URL.RawQuery != "" {
			q.Set("next", r.URL.RequestURI())
		}
		if token != "" {
			q.Set("reason", "expired")
		}
		target := "/login"
		if len(q) > 0 {
			target += "?" + q.Encode()
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}

// TokenFromContext returns the session token Require stored, or "".
func TokenFromContext(ctx context.Context) string {
	t, _ := ctx.Value(ctxKey{}).(string)
	return t
}

// CSRFToken derives the per-session form token from §11: state-changing
// requests that do not carry HX-Request: true must include it as _csrf.
func CSRFToken(sessionToken string) string {
	if sessionToken == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("csrf:" + sessionToken))
	return hex.EncodeToString(sum[:16])
}

// CSRF rejects a state-changing request unless it is an htmx request or
// carries the session's _csrf form token. Use after Require.
func CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("HX-Request") == "true" {
			next.ServeHTTP(w, r)
			return
		}
		want := CSRFToken(TokenFromContext(r.Context()))
		if want == "" || r.FormValue("_csrf") != want {
			http.Error(w, "The form token is missing or stale; reload the page and try again.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
