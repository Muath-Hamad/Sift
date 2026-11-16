package web

import (
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/store"
)

// One tab per log (task 13.2). An iOS report zips several logs — rolled
// main-app files, the notification service extension, the share extension
// — and ingest joins them into one log.txt; submission_logs keeps where
// each one starts and how many lines it has. The viewer shows them as
// tabs, each a log of its own: ?file=N (Log N, as the report's header
// numbers them) narrows the lines, the search, the filters panel, the row
// menu's counts and the docked Events panel to that log's lines.

// fileTab is one log of a report that joined several.
type fileTab struct {
	N        int    // Log N: ?file=N
	Role     string // what wrote it: "Main app", "Notifications", "Share extension"
	When     string // when its first line was written, "Sep 4 09:12"; "" if unknown
	Name     string // the member's name: the tab's tooltip, with its lines
	Lines    int64
	From, To int64 // its lines in log.txt, both included
}

// processRole names a log by the process that wrote it, as the parser
// records it in the log's FILE section (anatomy §1): the app itself, its
// notification service extension, its share extension.
func processRole(proc string) string {
	switch proc {
	case "NSE":
		return "Notifications"
	case "SAE":
		return "Share extension"
	case "", "main":
		return "Main app"
	}
	return proc
}

// fileTabs are the tabs for the logs an upload joined, in the order they
// sit in log.txt, each named for the process that wrote it; nil when there
// is one log to show. A log skipped as a copy has no lines here and no
// tab. nameTabs gives them their times.
func fileTabs(logs []store.SubmissionLog, kv []store.KV) []fileTab {
	proc := map[string]string{} // member name → process
	for _, r := range kv {
		if name, ok := strings.CutPrefix(r.Section, "FILE "); ok && r.Key == "Process" {
			proc[name] = r.Value
		}
	}
	var tabs []fileTab
	for _, l := range logs {
		if l.DuplicateOf != "" || l.LineCount <= 0 {
			continue
		}
		tabs = append(tabs, fileTab{N: l.Ordinal + 1, Role: processRole(proc[l.Name]), Name: l.Name, Lines: l.LineCount, From: l.LineStart, To: l.LineStart + l.LineCount - 1})
	}
	if len(tabs) < 2 {
		return nil
	}
	return tabs
}

// nameTabs sets each tab's When from starts, the epoch ms of each log's
// first line (0 when unknown), in the log's own zone, as the report's
// header and its lines are shown (the owner's pick, 2026-10-28: "Main app
// · Sep 4 09:12"). Two tabs that would read alike show their seconds, and
// any still alike — no time, or the same second — are numbered in order.
func nameTabs(tabs []fileTab, starts []int64, zone *time.Location) {
	label := func(t fileTab) string { return t.Role + " · " + t.When }
	alike := func() map[string]int {
		n := map[string]int{}
		for _, t := range tabs {
			n[label(t)]++
		}
		return n
	}
	for i := range tabs {
		if starts[i] > 0 {
			tabs[i].When = time.UnixMilli(starts[i]).In(zone).Format("Jan 2 15:04")
		}
	}
	n := alike()
	for i := range tabs {
		if n[label(tabs[i])] > 1 && starts[i] > 0 {
			tabs[i].When = time.UnixMilli(starts[i]).In(zone).Format("Jan 2 15:04:05")
		}
	}
	n = alike()
	seen := map[string]int{}
	for i := range tabs {
		if l := label(tabs[i]); n[l] > 1 {
			seen[l]++
			tabs[i].Role += " " + strconv.Itoa(seen[l])
		}
	}
}

// firstTime is the time of the first entry that starts on lines from to
// to and has one, 0 when none does. The entries are in file order.
func firstTime(entries []files.EntryRec, from, to int64) int64 {
	i := sort.Search(len(entries), func(i int) bool { return int64(entries[i].LineStart) >= from })
	for ; i < len(entries) && int64(entries[i].LineStart) <= to; i++ {
		if entries[i].TSMs > 0 {
			return entries[i].TSMs
		}
	}
	return 0
}

// timeFileTabs names the page's tabs with when each log starts, read from
// the report's index. Without the index the tabs keep their roles alone:
// a page is not refused for a tab's time.
func (s *Server) timeFileTabs(r *http.Request, sub *store.Submission, tabs []fileTab) {
	starts := make([]int64, len(tabs))
	dir, err := s.deps.Files.SubmissionDir(sub.ID)
	var ix *files.Index
	if err == nil {
		ix, err = s.openIndex(r, sub.ID, dir)
	}
	if err != nil {
		slog.Warn("file tabs shown without their times", "id", sub.ID, "err", err)
	} else {
		for i, t := range tabs {
			starts[i] = firstTime(ix.Entries(), t.From, t.To)
		}
	}
	nameTabs(tabs, starts, time.FixedZone("", int(sub.UTCOffsetMin)*60))
}

// openFile is the tab the report opens on: ?file=N when it is one of the
// tabs, 0 for ?file=all, else the tab holding ?line= (a link to a line
// opens its log), else the first. Without tabs it is 0, every line.
func openFile(tabs []fileTab, q url.Values) int {
	if len(tabs) == 0 {
		return 0
	}
	if q.Get("file") == "all" {
		return 0
	}
	if n := intParam(q.Get("file"), 0); n > 0 {
		for _, t := range tabs {
			if t.N == n {
				return n
			}
		}
	}
	if line := int64(intParam(q.Get("line"), 0)); line > 0 {
		for _, t := range tabs {
			if line >= t.From && line <= t.To {
				return t.N
			}
		}
	}
	return tabs[0].N
}

// fileLines reads ?file=N for the viewer's APIs: Log N's lines, from and
// to, both included. A report of one log, "all", a log skipped as a copy,
// or an N the report does not have is every line: 0, 0.
func (s *Server) fileLines(r *http.Request, id string, q url.Values) (from, to int, err error) {
	n := intParam(q.Get("file"), 0)
	if n < 1 {
		return 0, 0, nil
	}
	logs, err := s.deps.DB.LogsFor(r.Context(), id)
	if err != nil || len(logs) < 2 {
		return 0, 0, err
	}
	for _, l := range logs {
		if l.Ordinal+1 == n && l.DuplicateOf == "" && l.LineCount > 0 {
			return int(l.LineStart), int(l.LineStart + l.LineCount - 1), nil
		}
	}
	return 0, 0, nil
}
