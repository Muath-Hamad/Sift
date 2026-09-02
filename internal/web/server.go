package web

import (
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Deps is everything the HTTP layer needs from the rest of the program.
type Deps struct {
	Config  config.Config
	DB      *store.DB
	Version string

	// Auth wraps every page and API route that requires a session. Until
	// task 1.1 supplies the real middleware it is a pass-through.
	Auth func(http.Handler) http.Handler
}

// Server is the HTTP layer: an http.Handler plus the parsed templates.
type Server struct {
	deps  Deps
	mux   *http.ServeMux
	pages map[string]*template.Template
}

// New builds the router. Routes that never need a session — /healthz,
// /static/*, and the login endpoints — are registered outside Auth.
func New(deps Deps) (*Server, error) {
	if deps.Auth == nil {
		deps.Auth = func(h http.Handler) http.Handler { return h }
	}
	s := &Server{deps: deps, mux: http.NewServeMux()}
	if err := s.parseTemplates(); err != nil {
		return nil, err
	}

	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}

	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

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
}

var pageTitles = map[string]string{
	"submissions": "Submissions",
	"analysis":    "Analysis",
	"rules":       "Rules",
	"settings":    "Settings",
}

// parseTemplates builds one template set per page: layout.html plus the
// page file, so each page can define "content" without name clashes.
func (s *Server) parseTemplates() error {
	s.pages = make(map[string]*template.Template, len(pageTitles))
	for name := range pageTitles {
		t, err := template.ParseFS(templatesFS, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return err
		}
		s.pages[name] = t
	}
	return nil
}

func (s *Server) page(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.render(w, name, pageData{Title: pageTitles[name], Nav: name, Version: s.deps.Version})
	})
}

func (s *Server) render(w http.ResponseWriter, name string, data pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.pages[name].ExecuteTemplate(w, "layout", data); err != nil {
		slog.Error("render", "page", name, "err", err)
	}
}
