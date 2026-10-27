package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	Name  string // what the reader called themself (11.5), "" when unnamed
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
		role, name, err := m.Sessions.Lookup(r.Context(), token)
		if err != nil {
			http.Error(w, "Could not check the session; try again.", http.StatusInternalServerError)
			return
		}
		write := !readMethod(r.Method) || adminOnlyPath(r.URL.Path)
		switch {
		case role == RoleAdmin, !write && role == RoleViewer, !write && m.Viewer == AccessOpen,
			// a viewer names itself and reviews (11.5, 11.6): about who
			// looked, never about what a report holds
			role == RoleViewer && viewerWrite(r):
			ses := Session{Role: role, Name: name}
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
			// the API's one error shape: {"error": "<sentence>"} (task 8.22)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": refusal})
			return
		}
		q := url.Values{}
		if next := returnTo(r); next != "/" {
			q.Set("next", next)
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
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", target)
			http.Error(w, refusal, status)
			return
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}

// returnTo is the page signing in should lead back to. A read is the
// address itself. A write cannot be repeated by a redirect — landing on a
// POST-only route after signing in is Go's 405 — so it goes back to the
// page the write came from: the one htmx names in HX-Current-URL, or, for
// a plain form, the page its route belongs to (task 8.22).
func returnTo(r *http.Request) string {
	if cur := r.Header.Get("HX-Current-URL"); cur != "" {
		if u, err := url.Parse(cur); err == nil && (u.Host == "" || u.Host == r.Host) && strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") {
			return u.RequestURI()
		}
	}
	if r.Header.Get("HX-Request") == "true" {
		return "/" // an htmx address is a fragment, never a page to land on
	}
	if readMethod(r.Method) {
		return r.URL.RequestURI()
	}
	return pageOf(r.URL.Path)
}

// pageOf maps a write route onto the page that shows its result.
func pageOf(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case parts[0] == "rules":
		return "/rules"
	case p == "/rebuild-indexes" || p == "/rescan":
		return "/settings"
	case parts[0] == "mappings":
		return "/mappings"
	case (parts[0] == "submissions" || parts[0] == "signatures") && len(parts) >= 2:
		return "/" + parts[0] + "/" + parts[1]
	}
	return "/"
}

func readMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

// adminOnlyPath names the pages a viewer never sees even though they are
// read with GET: the Rules, Settings and Mappings pages, the index
// rebuild, a delete confirmation, which only precedes a delete, and the
// MinIO import's progress (11.14).
func adminOnlyPath(p string) bool {
	return p == "/settings" || p == "/rules" || strings.HasPrefix(p, "/rules/") || p == "/rebuild-indexes" || strings.HasSuffix(p, "/delete-confirm") || p == "/imports" || strings.HasPrefix(p, "/imports/") ||
		p == "/mappings" || strings.HasPrefix(p, "/mappings/")
}

// TokenFromContext returns the session token Require stored, or "".
func TokenFromContext(ctx context.Context) string {
	s, _ := ctx.Value(ctxKey{}).(Session)
	return s.Token
}

// NamePath is where a session is named (task 11.5), one of the two writes
// a viewer's session may make.
const NamePath = "/session/name"

// viewerWrite is a write a viewer's session may make: naming itself
// (11.5) and reviewing a report — starting, marking reviewed, reopening
// (11.6). Both record who looked; neither changes what a report holds,
// so everything else stays the admin's (task 1.2).
func viewerWrite(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	if r.URL.Path == NamePath {
		return true
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	return len(parts) == 3 && parts[0] == "submissions" && parts[1] != "" && parts[2] == "review"
}

// NameOf is the name the request's session carries (11.5), "" for an
// unnamed or anonymous reader.
func NameOf(ctx context.Context) string {
	s, _ := ctx.Value(ctxKey{}).(Session)
	return s.Name
}

// WithName is ctx with the session's name set, for the rest of a request
// that has just named its session.
func WithName(ctx context.Context, name string) context.Context {
	s, _ := ctx.Value(ctxKey{}).(Session)
	s.Name = name
	return context.WithValue(ctx, ctxKey{}, s)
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
