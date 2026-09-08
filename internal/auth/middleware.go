package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
)

// Access is how reads are gated (task 1.2, SIFT_VIEWER_ACCESS). Writes —
// anything that is not a GET or HEAD, and the Rules and Settings pages —
// always need the admin's session.
type Access string

const (
	// AccessAdmin is the original shape: every page behind the admin login.
	AccessAdmin Access = "admin"
	// AccessOpen lets anyone who reaches the service read; the admin signs
	// in to change anything.
	AccessOpen Access = "open"
	// AccessPassword lets a viewer sign in with the viewer password to
	// read; the admin password opens everything.
	AccessPassword Access = "password"
)

// Middleware gates routes on a session and its role.
type Middleware struct {
	Sessions *Sessions
	Viewer   Access
}

type ctxKey struct{}

// Session is what Require leaves in the context: the cookie's token and
// the role it names. An anonymous reader in open mode has neither.
type Session struct {
	Token string
	Role  string
}

// Require decides one request. An admin session passes everything. A read
// passes for a viewer session, or for anyone when reads are open. Anything
// else is refused the way it always was: /api/* and htmx requests get 401
// (htmx also gets HX-Redirect so the page goes to the login form), page
// requests are redirected to /login?next=… — with reason=expired when a
// cookie was present but no longer valid, and reason=admin when a viewer
// asked for something only the admin may do.
func (m *Middleware) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := TokenFromRequest(r)
		role, err := m.Sessions.Role(r.Context(), token)
		if err != nil {
			http.Error(w, "Could not check the session; try again.", http.StatusInternalServerError)
			return
		}
		write := !readMethod(r.Method) || adminOnlyPath(r.URL.Path)
		switch {
		case role == RoleAdmin, !write && role == RoleViewer, !write && m.Viewer == AccessOpen:
			ses := Session{Role: role}
			if role != "" {
				ses.Token = token
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, ses)))
			return
		}

		refusal, status := "Not signed in.", http.StatusUnauthorized
		if role == RoleViewer {
			refusal, status = "Only the admin can do that.", http.StatusForbidden
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.Error(w, refusal, status)
			return
		}
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", "/login")
			http.Error(w, refusal, status)
			return
		}
		q := url.Values{}
		if r.URL.Path != "/" || r.URL.RawQuery != "" {
			q.Set("next", r.URL.RequestURI())
		}
		switch {
		case role == RoleViewer:
			q.Set("reason", "admin")
		case token != "":
			q.Set("reason", "expired")
		}
		target := "/login"
		if len(q) > 0 {
			target += "?" + q.Encode()
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}

func readMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

// adminOnlyPath names the pages a viewer never sees even though they are
// read with GET: the Rules and Settings pages, the index rebuild, and a
// delete confirmation, which only precedes a delete.
func adminOnlyPath(p string) bool {
	return p == "/settings" || p == "/rules" || strings.HasPrefix(p, "/rules/") || p == "/rebuild-indexes" || strings.HasSuffix(p, "/delete-confirm")
}

// TokenFromContext returns the session token Require stored, or "".
func TokenFromContext(ctx context.Context) string {
	s, _ := ctx.Value(ctxKey{}).(Session)
	return s.Token
}

// RoleFromContext returns the role Require stored: RoleAdmin, RoleViewer,
// or "" for an anonymous reader.
func RoleFromContext(ctx context.Context) string {
	s, _ := ctx.Value(ctxKey{}).(Session)
	return s.Role
}

// IsAdmin says whether the request is the admin's.
func IsAdmin(ctx context.Context) bool { return RoleFromContext(ctx) == RoleAdmin }

// IsViewer says whether the request carries a viewer's session (not an
// anonymous read in open mode).
func IsViewer(ctx context.Context) bool { return RoleFromContext(ctx) == RoleViewer }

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
