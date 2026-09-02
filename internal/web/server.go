package web

import (
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Deps is everything the HTTP layer needs from the rest of the program.
type Deps struct {
	Config  config.Config
	DB      *store.DB
	Version string

	// Auth, when set, replaces the session middleware built from Config
	// and DB. Tests use it; main leaves it nil.
	Auth func(http.Handler) http.Handler
}

// Server is the HTTP layer: an http.Handler plus the parsed templates.
type Server struct {
	deps  Deps
	mux   *http.ServeMux
	pages map[string]*template.Template
	login *template.Template

	password auth.Password
	sessions *auth.Sessions
	limiter  *auth.Limiter
}

// New builds the router. Routes that never need a session — /healthz,
// /static/*, and the login/logout endpoints — are registered outside the
// session middleware.
func New(deps Deps) (*Server, error) {
	s := &Server{deps: deps, mux: http.NewServeMux()}
	if err := s.parseTemplates(); err != nil {
		return nil, err
	}

	if deps.DB != nil {
		pw, err := auth.NewPassword(deps.Config.AdminPassword)
		if err != nil {
			return nil, err
		}
		s.password = pw
		s.sessions = auth.NewSessions(deps.DB, deps.Config.SessionTTL, deps.Config.CookieSecure)
		s.limiter = auth.NewLimiter(5, 15*time.Minute)
		if n, err := s.sessions.PurgeExpired(context.Background()); err != nil {
			slog.Warn("purge expired sessions", "err", err)
		} else if n > 0 {
			slog.Info("purged expired sessions", "count", n)
		}
		if deps.Auth == nil {
			deps.Auth = (&auth.Middleware{Sessions: s.sessions}).Require
		}
	}
	if deps.Auth == nil {
		return nil, fmt.Errorf("web.New: no database and no Auth middleware; refusing to serve pages unauthenticated")
	}
	s.deps = deps

	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}

	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

	if s.sessions != nil {
		s.mux.HandleFunc("GET /login", s.loginPage)
		s.mux.HandleFunc("POST /login", s.loginPost)
		s.mux.HandleFunc("POST /logout", s.logout)
	}

	// Pages. Each is an empty shell until its phase-3+ task fills it.
	s.mux.Handle("GET /{$}", deps.Auth(s.page("submissions")))
	s.mux.Handle("GET /analysis", deps.Auth(s.page("analysis")))
	s.mux.Handle("GET /rules", deps.Auth(s.page("rules")))
	s.mux.Handle("GET /settings", deps.Auth(s.page("settings")))

	return s, nil
}

// ServeHTTP applies the security headers from §11 to every response,
// then dispatches.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok"))
}

// pageData is what every page template receives.
type pageData struct {
	Title   string
	Nav     string // which nav item is current
	Version string
	CSRF    string // form token for non-htmx POSTs (the logout form)
}

var pageTitles = map[string]string{
	"submissions": "Submissions",
	"analysis":    "Analysis",
	"rules":       "Rules",
	"settings":    "Settings",
}

// parseTemplates builds one template set per page: layout.html plus the
// page file, so each page can define "content" without name clashes. The
// login page stands alone — no nav, no session.
func (s *Server) parseTemplates() error {
	s.pages = make(map[string]*template.Template, len(pageTitles))
	for name := range pageTitles {
		t, err := template.ParseFS(templatesFS, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return err
		}
		s.pages[name] = t
	}
	login, err := template.ParseFS(templatesFS, "templates/login.html")
	if err != nil {
		return err
	}
	s.login = login
	return nil
}

func (s *Server) page(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.render(w, name, pageData{
			Title:   pageTitles[name],
			Nav:     name,
			Version: s.deps.Version,
			CSRF:    auth.CSRFToken(auth.TokenFromContext(r.Context())),
		})
	})
}

func (s *Server) render(w http.ResponseWriter, name string, data pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.pages[name].ExecuteTemplate(w, "layout", data); err != nil {
		slog.Error("render", "page", name, "err", err)
	}
}
