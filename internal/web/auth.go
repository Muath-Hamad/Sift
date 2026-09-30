package web

import (
	"context"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
)

// loginData feeds login.html. Copy is from docs/05-design-spec.md §7.1/§10.
type loginData struct {
	Name       string // the name this browser signed in with last (11.5)
	NameNeeded bool   // viewers sign in with a name (11.6)
	Open       bool   // reading needs no password: a name alone signs in (11.6)
	Next       string
	Notice     string // .notice-error
	Info       string // .notice-info
	Hint       string // what the password opens, by access mode (task 1.2)
	Blocked    bool
}

// hint is the line under the form that says who signs in here.
func (s *Server) hint() string {
	switch s.access() {
	case auth.AccessOpen:
		return "Reports can be read without a password. Give your name to be listed on what you read and to review; the admin password lets you add and change them."
	case auth.AccessPassword:
		return "The viewer password opens the reports, under your name; the admin password also lets you add and change them."
	}
	return ""
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	d := loginData{Next: safeNext(r.URL.Query().Get("next")), Hint: s.hint(), Name: nameCookie(r), NameNeeded: s.access() == auth.AccessPassword, Open: s.access() == auth.AccessOpen}
	switch r.URL.Query().Get("reason") {
	case "expired":
		d.Info = "Signed out after inactivity."
	case "admin":
		d.Info = "Only the admin can do that. Sign in with the admin password."
	}
	if blocked, left := s.limiter.Blocked(clientIP(r)); blocked {
		d.Blocked = true
		d.Notice = tooManyAttempts(left)
	}
	s.renderLogin(w, http.StatusOK, d)
}

func (s *Server) loginPost(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	d := loginData{Next: safeNext(r.FormValue("next")), Hint: s.hint(), Name: r.FormValue("name"), NameNeeded: s.access() == auth.AccessPassword, Open: s.access() == auth.AccessOpen}

	if blocked, left := s.limiter.Blocked(ip); blocked {
		d.Blocked, d.Notice = true, tooManyAttempts(left)
		s.renderLogin(w, http.StatusTooManyRequests, d)
		return
	}

	// the name comes first: a bad one is not a wrong password
	name, err := auth.CleanName(r.FormValue("name"))
	if err != nil {
		d.Notice = err.Error()
		s.renderLogin(w, http.StatusBadRequest, d)
		return
	}

	// open mode (11.6): anyone reads without a password, so a name alone
	// makes a reader a named viewer — listed on what it sees, able to
	// review. Only from this site: another page may not name a visitor.
	pw := r.FormValue("password")
	byName := pw == "" && s.access() == auth.AccessOpen
	if byName && r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Sign in from Sift's own page.", http.StatusForbidden)
		return
	}
	if byName && name == "" {
		d.Notice = "Give your name to be listed on what you read, or the admin password to sign in as the admin."
		s.renderLogin(w, http.StatusBadRequest, d)
		return
	}

	role := auth.RoleAdmin
	switch {
	case byName:
		role = auth.RoleViewer
	case !s.password.Check(pw):
		role = ""
		if s.access() == auth.AccessPassword && s.viewer.Check(pw) {
			role = auth.RoleViewer
		}
	}
	if role == "" {
		if s.limiter.Fail(ip) {
			_, left := s.limiter.Blocked(ip)
			d.Blocked, d.Notice = true, tooManyAttempts(left)
			slog.Warn("login rate limited", "ip", ip)
			s.renderLogin(w, http.StatusTooManyRequests, d)
			return
		}
		left := s.limiter.Remaining(ip)
		d.Notice = "Wrong password. " + strconv.Itoa(left) + " " + plural(left, "attempt", "attempts") + " left."
		slog.Info("login failed", "ip", ip, "attempts_left", left)
		s.renderLogin(w, http.StatusUnauthorized, d)
		return
	}

	// a viewer is known by name (11.6): what it sees and reviews says who
	if role == auth.RoleViewer && name == "" {
		d.Notice = "Viewers sign in with their name, so everyone knows who saw and reviewed each report."
		s.renderLogin(w, http.StatusBadRequest, d)
		return
	}

	s.limiter.Reset(ip)
	// a new sign-in replaces whatever session the cookie named, so a viewer
	// who signs in as the admin does not keep two
	if old := auth.TokenFromRequest(r); old != "" {
		_ = s.sessions.Delete(context.WithoutCancel(r.Context()), old)
	}
	token, expires, err := s.sessions.CreateNamed(r.Context(), role, name)
	if err != nil {
		slog.Error("create session", "err", err)
		d.Notice = "Could not start a session; try again."
		s.renderLogin(w, http.StatusInternalServerError, d)
		return
	}
	http.SetCookie(w, s.sessions.Cookie(token, expires))
	s.setNameCookie(w, name)
	slog.Info("login ok", "ip", ip, "role", role)
	target := d.Next
	if target == "" {
		target = "/"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// logout deletes the session (if any), clears the cookie, and lands on the
// login page. It sits outside Require so a stale cookie can still log out,
// but a live session must present the CSRF token or come from htmx.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	token := auth.TokenFromRequest(r)
	if ok, _ := s.sessions.Valid(r.Context(), token); ok {
		if r.Header.Get("HX-Request") != "true" && r.FormValue("_csrf") != auth.CSRFToken(token) {
			http.Error(w, "The form token is missing or stale; reload the page and try again.", http.StatusForbidden)
			return
		}
	}
	if err := s.sessions.Delete(context.WithoutCancel(r.Context()), token); err != nil {
		slog.Warn("delete session", "err", err)
	}
	http.SetCookie(w, s.sessions.ClearedCookie())
	// where a signed-out person lands: the reports, if anyone may read them
	target := "/login"
	if s.access() == auth.AccessOpen {
		target = "/"
	}
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", target)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) renderLogin(w http.ResponseWriter, status int, d loginData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := s.login.Execute(w, d); err != nil {
		slog.Error("render login", "err", err)
	}
}

func tooManyAttempts(left time.Duration) string {
	m := int(math.Ceil(left.Minutes()))
	if m < 1 {
		m = 1
	}
	return "Too many attempts. Try again in " + strconv.Itoa(m) + " " + plural(m, "minute", "minutes") + "."
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// safeNext keeps redirects on this site: a path that starts with exactly
// one "/", with no scheme, no host, no control character anywhere and no
// backslash in the path. Browsers turn "\" into "/" and drop TAB, so
// "/\host" and "/<TAB>/host" would otherwise leave the site; the path is
// checked again percent-decoded for the same reason. The query and the
// fragment may hold a backslash (a regex search), never a control character.
func safeNext(next string) string {
	for _, r := range next {
		if r < 0x20 || r == 0x7f {
			return ""
		}
	}
	path := next
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	decoded, err := url.PathUnescape(path)
	if err != nil || !sameSitePath(path) || !sameSitePath(decoded) {
		return ""
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return ""
	}
	return next
}

// sameSitePath reports whether path can only name a page on this site.
func sameSitePath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, `\`) {
		return false
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// clientIP is the peer address; there is no proxy in the expected deployment.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// nameCookieName keeps the name a browser last signed in with, so the
// sign-in form can offer it again (11.5). It is not a credential.
const nameCookieName = "sift_name"

func nameCookie(r *http.Request) string {
	c, err := r.Cookie(nameCookieName)
	if err != nil {
		return ""
	}
	v, err := url.QueryUnescape(c.Value)
	if err != nil {
		return ""
	}
	name, err := auth.CleanName(v)
	if err != nil {
		return ""
	}
	return name
}

func (s *Server) setNameCookie(w http.ResponseWriter, name string) {
	c := &http.Cookie{Name: nameCookieName, Value: url.QueryEscape(name), Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.deps.Config.CookieSecure, MaxAge: 365 * 24 * 3600}
	if name == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// sessionName answers POST /session/name (task 11.5): the session takes
// the name, the browser keeps it for the next sign-in, and the reader
// goes back to where they were.
func (s *Server) sessionName(w http.ResponseWriter, r *http.Request) {
	name, err := auth.CleanName(r.FormValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.sessions.SetName(r.Context(), auth.TokenFromContext(r.Context()), name); err != nil {
		s.fail(w, "Could not keep the name.", err)
		return
	}
	s.setNameCookie(w, name)
	next := safeNext(r.FormValue("next"))
	if next == "" {
		next = "/"
	}
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}
