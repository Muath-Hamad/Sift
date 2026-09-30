package web

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/auth"
	"github.com/Muath-Hamad/sift/internal/ingest"
)

// The settings page (§7.7, task 7.3): what Sift is running with, what it is
// holding, and the two housekeeping actions. There is no form — the
// configuration is environment-only and the page says so in one sentence.

type settingsPage struct {
	pageData
	Config  []kvRow
	Storage []kvRow
	About   []kvRow
	Jobs    ingest.Status
	// CanAct is whether the worker pool is wired, so the two buttons have
	// something to do. A build without a pipeline shows the tables only.
	CanAct bool
}

// kvRow is one row of a two-column key/value table. Dim greys a value that
// is zero, unset, or otherwise nothing to look at.
type kvRow struct {
	K, V string
	Dim  bool
}

// settings renders GET /settings. Every number is read on demand: the page
// is opened rarely and a stale figure would be worse than a stat call.
func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	p := settingsPage{
		pageData: pageData{Here: here(r), Admin: auth.IsAdmin(r.Context()), Viewer: auth.IsViewer(r.Context()), Name: auth.NameOf(r.Context()),
			Title:   pageTitles["settings"],
			Nav:     "settings",
			Version: s.deps.Version,
			CSRF:    auth.CSRFToken(auth.TokenFromContext(r.Context())),
		},
		CanAct: s.deps.Pipeline != nil,
	}

	for _, v := range s.deps.Config.Vars() {
		p.Config = append(p.Config, kvRow{K: v.Name, V: v.Value, Dim: v.Unset})
	}

	if s.deps.Files != nil {
		db, logs, err := s.deps.Files.Usage()
		if err != nil {
			// A partly-read total is still worth showing; say the log has
			// the detail rather than blanking the page.
			slog.Warn("measuring the data directory", "err", err)
		}
		p.Storage = append(p.Storage,
			kvRow{K: "Database", V: fmtBytes(db), Dim: db == 0},
			kvRow{K: "Files", V: fmtBytes(logs), Dim: logs == 0},
		)
	}
	if s.deps.DB != nil {
		c, err := s.deps.DB.Counts(r.Context())
		if err != nil {
			s.fail(w, "Could not read what the database holds.", err)
			return
		}
		p.Storage = append(p.Storage,
			kvRow{K: "Submissions", V: fmtInt(c.Submissions), Dim: c.Submissions == 0},
			kvRow{K: "Signatures", V: fmtInt(c.Signatures), Dim: c.Signatures == 0},
			kvRow{K: "Events", V: fmtInt(c.Events), Dim: c.Events == 0},
		)
		p.About = append(p.About, kvRow{
			K: "Rules",
			V: fmt.Sprintf("%d built-in · %d custom", c.BuiltinRules, c.CustomRules),
		})
	}
	// Version and build first, rules after them.
	p.About = append([]kvRow{
		{K: "Version", V: s.deps.Version},
		{K: "Build", V: buildLine()},
	}, p.About...)

	if s.deps.Pipeline != nil {
		st, err := s.deps.Pipeline.Status(r.Context())
		if err != nil {
			slog.Warn("reading the job queue for the settings page", "err", err)
		}
		p.Jobs = st
	}

	s.renderPage(w, "settings", p)
}

// rebuildIndexes answers the "Rebuild missing indexes" button: every ready
// submission whose sidecar is missing or corrupt is rebuilt from log.txt
// (§17). It runs synchronously and logs how long it took — a healthy
// install rebuilds nothing, and a broken one has a handful, not a thousand.
// If that ever stops being true this becomes a job on the worker pool and
// answers with the same polling fragment "Rescan all" uses.
func (s *Server) rebuildIndexes(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	checked, rebuilt, err := s.deps.Pipeline.VerifyIndexes(r.Context())
	took := time.Since(start).Round(time.Millisecond)
	if err != nil {
		slog.Error("rebuild missing indexes", "checked", checked, "rebuilt", rebuilt, "took", took, "err", err)
		s.fragmentStatus(w, http.StatusInternalServerError, "rebuild-result", map[string]any{
			"Kind":  "error",
			"Text":  "Could not rebuild every index; the server log names the submission that failed.",
			"Retry": true,
		})
		return
	}
	slog.Info("rebuilt missing indexes", "checked", checked, "rebuilt", rebuilt, "took", took)

	kind, text := "info", "Every index is present."
	if rebuilt > 0 {
		kind = "ok"
		text = "Rebuilt " + strconv.Itoa(rebuilt) + " " + plural(rebuilt, "index", "indexes") + "."
	}
	s.renderFragment(w, "rebuild-result", map[string]any{"Kind": kind, "Text": text})
}

// buildCommit and buildCommitTime are stamped at link time by `make build`
// and the Dockerfile (-X …/internal/web.buildCommit=…, 8.9 n25): the
// image's build context has no .git (.dockerignore), so Go's own vcs.*
// stamp is empty there and the About row showed only the toolchain. The
// time is the commit's (git log -1 --format=%cI), not the build's.
var buildCommit, buildCommitTime string

// buildLine is the About table's build row: the commit's date and time
// (UTC), the Go toolchain that built the binary, and the commit's short
// hash — as much of that as the build stamped. The -ldflags stamp wins;
// without it Go's vcs.* build settings stand in (a plain `go build` in a
// checkout); `go run` and `go test` stamp neither and show only the
// toolchain.
func buildLine() string {
	rev, when := buildCommit, buildCommitTime
	if info, ok := debug.ReadBuildInfo(); ok && (rev == "" || when == "") {
		for _, set := range info.Settings {
			switch {
			case set.Key == "vcs.revision" && rev == "":
				rev = set.Value
			case set.Key == "vcs.time" && when == "":
				when = set.Value
			}
		}
	}
	var parts []string
	if t, err := time.Parse(time.RFC3339, when); err == nil {
		parts = append(parts, t.UTC().Format("2006-01-02 15:04 UTC"))
	}
	parts = append(parts, runtime.Version())
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if rev != "" {
		parts = append(parts, rev)
	}
	return strings.Join(parts, " · ")
}

// fmtBytes renders a size the way the design spec's storage table does:
// whole bytes and kilobytes, one decimal from megabytes up.
func fmtBytes(n int64) string {
	switch {
	case n < 1<<10:
		return strconv.FormatInt(n, 10) + " B"
	case n < 1<<20:
		return strconv.FormatInt((n+512)>>10, 10) + " KB"
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
}
