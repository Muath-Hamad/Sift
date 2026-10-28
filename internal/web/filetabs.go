package web

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/Muath-Hamad/sift/internal/store"
)

// One tab per log (task 13.2). An iOS report zips several logs — rolled
// main-app files, the notification service extension, the share extension
// — and ingest joins them into one log.txt; submission_logs keeps where
// each one starts and how many lines it has. The viewer shows them as
// tabs, each a log of its own: ?file=N (Log N, as the report's header
// numbers them) narrows the lines, the search, the filters panel and the
// row menu's counts to that log's lines.

// fileTab is one log of a report that joined several.
type fileTab struct {
	N        int    // Log N: ?file=N
	Label    string // "Signal NSE 2"
	Name     string // the member's name: the tab's tooltip
	Lines    int64
	From, To int64 // its lines in log.txt, both included
}

// processLabel names a log by the process that wrote it, as the parser
// records it in the log's FILE section (anatomy §1): the app itself, its
// notification extension, its share extension.
func processLabel(proc, appName string) string {
	switch proc {
	case "NSE":
		return appName + " NSE"
	case "SAE":
		return appName + " Share"
	case "", "main":
		return appName
	}
	return appName + " " + proc
}

// fileTabs are the tabs for the logs an upload joined, in the order they
// sit in log.txt; nil when there is one log to show. A process that wrote
// more than one log numbers them ("Signal 1", "Signal 2"). A log skipped
// as a copy has no lines here and no tab.
func fileTabs(logs []store.SubmissionLog, kv []store.KV, appName string) []fileTab {
	proc := map[string]string{} // member name → process
	for _, r := range kv {
		if r.Key == "Process" && len(r.Section) > len("FILE ") && r.Section[:len("FILE ")] == "FILE " {
			proc[r.Section[len("FILE "):]] = r.Value
		}
	}
	var tabs []fileTab
	per := map[string]int{}
	for _, l := range logs {
		if l.DuplicateOf != "" || l.LineCount <= 0 {
			continue
		}
		label := processLabel(proc[l.Name], appName)
		per[label]++
		tabs = append(tabs, fileTab{N: l.Ordinal + 1, Label: label, Name: l.Name, Lines: l.LineCount, From: l.LineStart, To: l.LineStart + l.LineCount - 1})
	}
	if len(tabs) < 2 {
		return nil
	}
	seen := map[string]int{}
	for i := range tabs {
		if per[tabs[i].Label] > 1 {
			seen[tabs[i].Label]++
			tabs[i].Label += " " + strconv.Itoa(seen[tabs[i].Label])
		}
	}
	return tabs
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
