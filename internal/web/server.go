package web

import (
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/config"
	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/ingest"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Deps is everything the HTTP layer needs from the rest of the program.
type Deps struct {
	Config   config.Config
	DB       *store.DB
	Files    *files.Dir
	Pipeline *ingest.Pipeline
	Importer *ingest.Importer // the admin's import from MinIO (11.14); off when nil or without a command
	Version  string

	// Auth, when set, replaces the session middleware built from Config
	// and DB. Tests use it; main leaves it nil.
	Auth func(http.Handler) http.Handler
}

// Server is the HTTP layer: an http.Handler plus the parsed templates.
type Server struct {
	deps      Deps
	mux       *http.ServeMux
	pages     map[string]*template.Template
	login     *template.Template
	fragments *template.Template

	password auth.Password
	viewer   auth.Password // the viewer password, when SIFT_VIEWER_ACCESS=password (task 1.2)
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
			return nil, fmt.Errorf("SIFT_ADMIN_PASSWORD: %v", err)
		}
		s.password = pw
		if deps.Config.ViewerAccess == string(auth.AccessPassword) {
			vp, err := auth.NewPassword(deps.Config.ViewerPassword)
			if err != nil {
				return nil, fmt.Errorf("SIFT_VIEWER_PASSWORD: %v", err)
			}
			s.viewer = vp
		}
		s.sessions = auth.NewSessions(deps.DB, deps.Config.SessionTTL, deps.Config.CookieSecure)
		s.limiter = auth.NewLimiter(5, 15*time.Minute)
		if n, err := s.sessions.PurgeExpired(context.Background()); err != nil {
			slog.Warn("purge expired sessions", "err", err)
		} else if n > 0 {
			slog.Info("purged expired sessions", "count", n)
		}
		if deps.Auth == nil {
			deps.Auth = (&auth.Middleware{Sessions: s.sessions, Viewer: s.access()}).Require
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
		// a session's name (11.5); a viewer's session may set its own
		s.mux.Handle("POST "+auth.NamePath, deps.Auth(auth.CSRF(http.HandlerFunc(s.sessionName))))
	}

	// Pages. Each is an empty shell until its phase-3+ task fills it.
	if deps.DB != nil {
		s.mux.Handle("GET /{$}", deps.Auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.submissionsPage(w, r, nil) })))
		s.mux.Handle("GET /submissions", deps.Auth(http.HandlerFunc(s.submissionsList))) // the list fragment (3.1)
	} else {
		s.mux.Handle("GET /{$}", deps.Auth(s.page("submissions")))
	}
	// analysis and signatures (6.1, 6.2)
	if deps.DB != nil {
		s.mux.Handle("GET /analysis", deps.Auth(http.HandlerFunc(s.analysis)))
		s.mux.Handle("GET /analysis/signatures", deps.Auth(http.HandlerFunc(s.analysisSignatures)))
		s.mux.Handle("GET /analysis/events", deps.Auth(http.HandlerFunc(s.analysisEvents))) // 12.5: the reports behind a summary tile
		s.mux.Handle("GET /signatures/{id}", deps.Auth(http.HandlerFunc(s.signature)))
		s.mux.Handle("POST /signatures/{id}/mute", deps.Auth(auth.CSRF(http.HandlerFunc(s.signatureMute))))
		s.mux.Handle("POST /signatures/{id}/unmute", deps.Auth(auth.CSRF(http.HandlerFunc(s.signatureUnmute))))
		// timeline API (3.3); /api/* answers 401, never a redirect
		s.mux.Handle("GET /api/timeline", deps.Auth(timed("api timeline", s.apiTimeline)))
		// the command palette's search (11.1)
		s.mux.Handle("GET /api/search", deps.Auth(timed("api find", s.apiFind)))
	} else {
		s.mux.Handle("GET /analysis", deps.Auth(s.page("analysis")))
	}
	// settings and housekeeping (7.3)
	s.mux.Handle("GET /settings", deps.Auth(http.HandlerFunc(s.settings)))
	if deps.Pipeline != nil {
		s.mux.Handle("POST /rebuild-indexes", deps.Auth(auth.CSRF(http.HandlerFunc(s.rebuildIndexes))))
	}

	// mapping files (13.1): the admin's alone, as Settings is
	if deps.DB != nil {
		s.mux.Handle("GET /mappings", deps.Auth(http.HandlerFunc(s.mappings)))
		s.mux.Handle("GET /mappings/table", deps.Auth(http.HandlerFunc(s.mappingsTable)))
		if deps.Pipeline != nil {
			// the upload checks its token itself: it is a multipart part
			s.mux.Handle("POST /mappings", deps.Auth(http.HandlerFunc(s.mappingUpload)))
			s.mux.Handle("POST /mappings/delete", deps.Auth(auth.CSRF(http.HandlerFunc(s.mappingDelete))))
		}
	}

	// rules page (5.5). §10's CRUD; built-ins refuse PUT and DELETE.
	s.mux.Handle("GET /rules", deps.Auth(http.HandlerFunc(s.rulesPage)))
	if deps.DB != nil {
		s.mux.Handle("POST /rules", deps.Auth(auth.CSRF(http.HandlerFunc(s.ruleCreate))))
		// the admin's import from MinIO (11.14); both are the admin's alone
		s.mux.Handle("POST /imports", deps.Auth(auth.CSRF(http.HandlerFunc(s.importStart))))
		s.mux.Handle("GET /imports/latest", deps.Auth(http.HandlerFunc(s.importLatest)))
		s.mux.Handle("PUT /rules/{id}", deps.Auth(auth.CSRF(http.HandlerFunc(s.ruleUpdate))))
		s.mux.Handle("DELETE /rules/{id}", deps.Auth(auth.CSRF(http.HandlerFunc(s.ruleDelete))))
		s.mux.Handle("GET /rules/{id}/delete-confirm", deps.Auth(http.HandlerFunc(s.ruleDeleteConfirm))) // asks first, as a submission's delete does (task 8.22)
		s.mux.Handle("POST /rules/{id}/toggle", deps.Auth(auth.CSRF(http.HandlerFunc(s.ruleToggle))))
		s.mux.Handle("POST /rules/{id}/clone", deps.Auth(auth.CSRF(http.HandlerFunc(s.ruleClone))))
	}

	// Submission page (4.1) and its actions. State-changing routes sit
	// behind CSRF as well as the session.
	if deps.DB != nil {
		s.mux.Handle("GET /submissions/{id}", deps.Auth(http.HandlerFunc(s.submission)))
		s.mux.Handle("GET /submissions/{id}/status", deps.Auth(http.HandlerFunc(s.submissionStatus)))
		s.mux.Handle("GET /submissions/{id}/download", deps.Auth(http.HandlerFunc(s.submissionDownload)))
		s.mux.Handle("GET /submissions/{id}/delete-confirm", deps.Auth(http.HandlerFunc(s.submissionDeleteConfirm)))
		// who has reviewed a report (11.5): the admin's write
		s.mux.Handle("POST /submissions/{id}/review", deps.Auth(auth.CSRF(http.HandlerFunc(s.reviewPost))))
		s.mux.Handle("DELETE /submissions/{id}", deps.Auth(auth.CSRF(http.HandlerFunc(s.submissionDelete))))

		// events tab, dismiss (5.6)
		s.mux.Handle("GET /submissions/{id}/events", deps.Auth(http.HandlerFunc(s.events)))
		// one page at a time for the docked panel, and ] / [ for the viewer (8.19)
		s.mux.Handle("GET /submissions/{id}/events/panel", deps.Auth(http.HandlerFunc(s.eventsPanel)))
		s.mux.Handle("GET /api/submissions/{id}/events/next", deps.Auth(timed("api next event", s.apiNextEvent)))
		s.mux.Handle("POST /events/{id}/dismiss", deps.Auth(auth.CSRF(http.HandlerFunc(s.eventDismiss))))
		s.mux.Handle("POST /events/{id}/undismiss", deps.Auth(auth.CSRF(http.HandlerFunc(s.eventUndismiss))))

		if deps.Pipeline != nil {
			// upload verifies CSRF itself: the token is a multipart part
			s.mux.Handle("POST /submissions", deps.Auth(http.HandlerFunc(s.upload)))
			s.mux.Handle("POST /submissions/{id}/retry", deps.Auth(auth.CSRF(http.HandlerFunc(s.retry))))
			// JSON API for the viewer (4.2); /api/* gets 401, not a redirect
			s.mux.Handle("GET /api/submissions/{id}/lines", deps.Auth(timed("api lines", s.apiLines)))
			s.mux.Handle("GET /api/submissions/{id}/search", deps.Auth(timed("api search", s.apiSearch)))
			s.mux.Handle("GET /api/submissions/{id}/related", deps.Auth(timed("api related", s.apiRelated)))
			// the viewer's facets panel (11.1)
			s.mux.Handle("GET /api/submissions/{id}/facets", deps.Auth(timed("api facets", s.apiFacets)))
			// the row menu's "Hide lines like this" (11.4)
			s.mux.Handle("GET /api/submissions/{id}/like", deps.Auth(timed("api like", s.apiLike)))
			// the Device tab's body, read from the stored log (11.3)
			s.mux.Handle("GET /submissions/{id}/device", deps.Auth(http.HandlerFunc(s.submissionDevice)))
			s.mux.Handle("GET /api/threads/{id}", deps.Auth(timed("api threads", s.apiThreads)))
			// rescan (5.4): analysis only, on the worker pool
			s.mux.Handle("POST /submissions/{id}/rescan", deps.Auth(auth.CSRF(http.HandlerFunc(s.rescan))))
			s.mux.Handle("POST /rescan", deps.Auth(auth.CSRF(http.HandlerFunc(s.rescanAll))))
			s.mux.Handle("GET /jobs", deps.Auth(http.HandlerFunc(s.jobs)))
		} else {
			s.mux.Handle("POST /submissions/{id}/retry", deps.Auth(auth.CSRF(s.submissionNotYet("Retry"))))
			s.mux.Handle("POST /submissions/{id}/rescan", deps.Auth(auth.CSRF(s.submissionNotYet("Rescan"))))
		}
	}

	return s, nil
}

// ServeHTTP applies the security headers from §11 to every response,
// then dispatches.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	// Go's own answers for an address no route owns are "404 page not
	// found" and "Method Not Allowed"; say it in a sentence instead, in
	// the shape the asker reads (task 8.22).
	if _, pattern := s.mux.Handler(r); pattern == "" {
		s.noRoute(w, r)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// noRoute answers a request no route matches: 405 when the path exists
// under another method (with the mux's Allow header), 404 otherwise.
func (s *Server) noRoute(w http.ResponseWriter, r *http.Request) {
	probe := &statusProbe{header: http.Header{}}
	s.mux.ServeHTTP(probe, r)
	if probe.status == http.StatusMethodNotAllowed {
		if allow := probe.header.Get("Allow"); allow != "" {
			w.Header().Set("Allow", allow)
		}
		s.errorPage(w, r, http.StatusMethodNotAllowed, "That address does not take a "+r.Method+" request; open the page it belongs to and use its buttons.")
		return
	}
	s.errorPage(w, r, http.StatusNotFound, "There is no page at this address.")
}

// statusProbe records what the mux would answer without writing it.
type statusProbe struct {
	header http.Header
	status int
}

func (p *statusProbe) Header() http.Header         { return p.header }
func (p *statusProbe) Write(b []byte) (int, error) { return len(b), nil }
func (p *statusProbe) WriteHeader(code int) {
	if p.status == 0 {
		p.status = code
	}
}

// errorPage says one sentence with a status, in the shape the request
// reads: JSON for /api/*, the notice fragment for htmx, and a whole page —
// nav, title and language included — for a browser that navigated here.
func (s *Server) errorPage(w http.ResponseWriter, r *http.Request, status int, sentence string) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/"):
		apiError(w, status, sentence)
		return
	case r.Header.Get("HX-Request") == "true":
		s.fragmentStatus(w, status, "notice", map[string]any{"Kind": "error", "Text": sentence})
		return
	}
	title := "Not found"
	if status != http.StatusNotFound {
		title = "Not available"
	}
	admin, viewer, token := auth.IsAdmin(r.Context()), auth.IsViewer(r.Context()), auth.TokenFromContext(r.Context())
	// the catch-all runs outside the session middleware; read the cookie
	// here so the nav is the one the person normally sees
	name := auth.NameOf(r.Context())
	if s.sessions != nil && auth.RoleFromContext(r.Context()) == "" {
		if t := auth.TokenFromRequest(r); t != "" {
			if role, n, err := s.sessions.Lookup(r.Context(), t); err == nil && role != "" {
				admin, viewer, token, name = role == auth.RoleAdmin, role == auth.RoleViewer, t, n
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.pages["error"].ExecuteTemplate(w, "layout", errorPageData{
		pageData: pageData{Here: here(r), Title: title, Version: s.deps.Version, Admin: admin, Viewer: viewer, Name: name, CSRF: auth.CSRFToken(token)},
		Text:     sentence,
	}); err != nil {
		slog.Error("render", "page", "error", "err", err)
	}
}

// errorPageData feeds error.html.
type errorPageData struct {
	pageData
	Text string
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok"))
}

// pageData is what every page template receives; page-specific structs
// embed it so the layout's fields are promoted.
type pageData struct {
	Title   string
	Nav     string // which nav item is current
	Version string
	CSRF    string // form token for non-htmx POSTs (the logout form)
	Fixed   bool   // the page fills the viewport and does not scroll itself
	Admin   bool   // the request is the admin's: write controls, Rules, Settings, Log out
	Viewer  bool   // the request carries a viewer's session (task 1.2): Log out beside Sign in
	Here    string // the request's path and query: where Sign in comes back to (task 9.7)
	Name    string // the name the session carries (task 11.5), "" when unnamed
}

// here is the request's own URI, for the Sign in link's next.
func here(r *http.Request) string {
	if r == nil || r.URL == nil {
		return "/"
	}
	return r.URL.RequestURI()
}

// access is the configured read gate, admin when nothing was configured.
func (s *Server) access() auth.Access {
	if s.deps.Config.ViewerAccess == "" {
		return auth.AccessAdmin
	}
	return auth.Access(s.deps.Config.ViewerAccess)
}

var pageTitles = map[string]string{
	"submissions": "Submissions",
	"analysis":    "Analysis",
	"rules":       "Rules",
	"settings":    "Settings",
	"mappings":    "Mappings",
	"submission":  "Submission",
	"signature":   "Signature",
	"error":       "Not found", // a whole page carrying one sentence: an unknown address or id (task 8.22)

	"analysis_events": "Crashes and ANRs", // 12.5: the reports behind a summary tile
}

// parseTemplates builds one template set per page: layout.html, the icon
// sprite, the shared fragments and the page file, so each page can define
// "content" without name clashes. The login page stands alone.
func (s *Server) parseTemplates() error {
	base := func() *template.Template {
		return template.New("").Funcs(funcs).Funcs(template.FuncMap{
			"dict": dict,
			// reading needs no password (11.6): a reader without a session
			// may give a name in the top bar
			"openReads": func() bool { return s.access() == auth.AccessOpen },
		})
	}
	s.pages = make(map[string]*template.Template, len(pageTitles))
	for name := range pageTitles {
		t, err := base().ParseFS(templatesFS, "templates/layout.html", "templates/icons.html", "templates/fragments.html", "templates/"+name+".html")
		if err != nil {
			return err
		}
		s.pages[name] = t
	}
	login, err := base().ParseFS(templatesFS, "templates/login.html", "templates/icons.html")
	if err != nil {
		return err
	}
	if s.login = login.Lookup("login.html"); s.login == nil {
		return fmt.Errorf("templates/login.html did not define a template")
	}
	frags, err := base().ParseFS(templatesFS, "templates/icons.html", "templates/fragments.html")
	if err != nil {
		return err
	}
	s.fragments = frags
	return nil
}

// dict builds a map inside a template: {{template "x" (dict "A" 1 "B" 2)}}.
func dict(kv ...any) (map[string]any, error) {
	if len(kv)%2 != 0 {
		return nil, fmt.Errorf("dict: odd number of arguments")
	}
	m := make(map[string]any, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		k, ok := kv[i].(string)
		if !ok {
			return nil, fmt.Errorf("dict: key %v is not a string", kv[i])
		}
		m[k] = kv[i+1]
	}
	return m, nil
}

func (s *Server) page(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.renderPage(w, name, pageData{Here: here(r), Admin: auth.IsAdmin(r.Context()), Viewer: auth.IsViewer(r.Context()), Name: auth.NameOf(r.Context()),
			Title:   pageTitles[name],
			Nav:     name,
			Version: s.deps.Version,
			CSRF:    auth.CSRFToken(auth.TokenFromContext(r.Context())),
		})
	})
}

func (s *Server) renderPage(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.pages[name].ExecuteTemplate(w, "layout", data); err != nil {
		slog.Error("render", "page", name, "err", err)
	}
}

// renderFragment writes one named fragment with a 200.
func (s *Server) renderFragment(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	s.renderFragmentTo(w, name, data)
}

// The submissions page template needs the same fragments the page set
// has; parseTemplates includes fragments.html in every set.

// renderFragmentTo writes a fragment after the caller set the status.
func (s *Server) renderFragmentTo(w http.ResponseWriter, name string, data any) {
	if err := s.fragments.ExecuteTemplate(w, name, data); err != nil {
		slog.Error("render fragment", "name", name, "err", err)
	}
}
