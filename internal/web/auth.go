package web

import (
	"context"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
)

// loginData feeds login.html. Copy is from docs/05-design-spec.md §7.1/§10.
type loginData struct {
	Next    string
	Notice  string // .notice-error
	Info    string // .notice-info
	Blocked bool
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	d := loginData{Next: safeNext(r.URL.Query().Get("next"))}
	if r.URL.Query().Get("reason") == "expired" {
		d.Info = "Signed out after inactivity."
	}
	if blocked, left := s.limiter.Blocked(clientIP(r)); blocked {
		d.Blocked = true
		d.Notice = tooManyAttempts(left)
	}
	s.renderLogin(w, http.StatusOK, d)
}

func (s *Server) loginPost(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	d := loginData{Next: safeNext(r.FormValue("next"))}

	if blocked, left := s.limiter.Blocked(ip); blocked {
		d.Blocked, d.Notice = true, tooManyAttempts(left)
		s.renderLogin(w, http.StatusTooManyRequests, d)
		return
	}

	if !s.password.Check(r.FormValue("password")) {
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

	s.limiter.Reset(ip)
	token, expires, err := s.sessions.Create(r.Context())
	if err != nil {
		slog.Error("create session", "err", err)
		d.Notice = "Could not start a session; try again."
		s.renderLogin(w, http.StatusInternalServerError, d)
		return
	}
	http.SetCookie(w, s.sessions.Cookie(token, expires))
	slog.Info("login ok", "ip", ip)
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
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/login")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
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

// safeNext keeps redirects on this site: a relative path only, never a
// scheme or a protocol-relative URL.
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\r\n") {
		return ""
	}
	return next
}

// clientIP is the peer address; there is no proxy in the expected deployment.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
