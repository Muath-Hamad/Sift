package web

import "embed"

// staticFS holds everything served under /static/: the vendored htmx,
// app.css, and the JS modules. templatesFS holds the html/template
// pages and fragments. Both are compiled into the binary.
//
//go:embed static
var staticFS embed.FS

//go:embed templates/*.html
var templatesFS embed.FS
