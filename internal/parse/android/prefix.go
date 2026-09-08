package android

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Prefix section parsers from docs/03-system-architecture.md §6.3. Every
// section's raw text is kept regardless; these add structure where the
// format has it. A line a parser cannot read becomes a warning and the
// rest of the section still parses. Unknown titles are raw only.

var (
	kvRe         = regexp.MustCompile(`^([^:]+?)\s*:\s?(.*)$`)
	permissionRe = regexp.MustCompile(`^(\S+): (YES|NO)$`)
	threadRe     = regexp.MustCompile(`^\[(\d+)\] (.*)$`)
	powerRe      = regexp.MustCompile(`^(\w{3} \w{3} \d\d \d\d:\d\d:\d\d \S+ \d{4}): (.*)$`)
	appRe        = regexp.MustCompile(`^(.+) (\d[\w.]*) \((\d+)`) // "Signal 5.24.7 (927, 92702) (0bc2d68f6)", or a fork's "App Chats 5.24.7.40 (9309, 930900) (52cc5a8ef)": the label may hold spaces, the version may have four parts
	androidRe    = regexp.MustCompile(`^(\S+)(?: \((.*)\))?$`)    // "11 (7477783, RQ3A.210905.001)"
)

// prefixState accumulates a Report while sections arrive.
type prefixState struct {
	rep        *parse.Report
	ordinal    int
	powerNaive []int64 // POWER history times parsed as if UTC; fixed once the offset is known
	sawLogcat  bool
	sawLogger  bool
	logcatFail bool
}

func (s *prefixState) warn(section string, line int, reason string) {
	s.rep.Warnings = append(s.rep.Warnings, parse.Warning{Section: section, Line: line, Reason: reason})
}

func (s *prefixState) kv(section, key, value string) {
	s.rep.KV = append(s.rep.KV, parse.KV{Section: section, Key: key, Value: value})
}

// section is the splitter's Section callback.
func (s *prefixState) section(title string, startLine int, body string) error {
	s.rep.Sections = append(s.rep.Sections, parse.RawSection{Ordinal: s.ordinal, Title: title, Body: body})
	s.ordinal++

	switch title {
	case "SYSINFO":
		s.sysinfo(startLine, body)
	case "JOBS":
		s.jobs(startLine, body)
	case "CONSTRAINTS", "PIN STATE", "KEY PREFERENCES":
		s.kvSection(title, title, startLine, body)
	case "CAPABILITIES", "FEATURE FLAGS":
		s.subsectionKV(title, startLine, body)
	case "LOCAL METRICS":
		s.metrics(startLine, body)
	case "POWER":
		s.power(startLine, body)
	case "NOTIFICATIONS":
		s.notifications(startLine, body)
	case "PERMISSIONS":
		s.permissions(startLine, body)
	case "TRACE":
		if t := strings.TrimSpace(body); strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") {
			s.rep.Fields.TraceURL = t
		}
	case "THREADS":
		s.threads(startLine, body)
	case "BLOCKED THREADS":
		if !isNone(body) {
			s.rep.Flags = append(s.rep.Flags, "blocked_threads_present")
		}
	}
	return nil
}

// isNone is the "None" empty marker (§6.3).
func isNone(body string) bool { return strings.TrimSpace(body) == "None" }

// bodyLines splits a body, keeping (fileLine, text) for non-empty lines.
type bodyLine struct {
	n    int
	text string
}

func bodyLines(startLine int, body string) []bodyLine {
	if body == "" {
		return nil
	}
	var out []bodyLine
	for i, l := range strings.Split(body, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, bodyLine{n: startLine + i, text: l})
		}
	}
	return out
}

// subsections groups lines under "-- name" headers. Lines before the first
// header go under "".
func subsections(startLine int, body string) (order []string, groups map[string][]bodyLine) {
	groups = map[string][]bodyLine{}
	cur := ""
	for _, bl := range bodyLines(startLine, body) {
		if rest, ok := strings.CutPrefix(bl.text, "-- "); ok {
			cur = strings.TrimSpace(rest)
			if _, seen := groups[cur]; !seen {
				order = append(order, cur)
				groups[cur] = nil
			}
			continue
		}
		if cur == "" {
			if _, seen := groups[""]; !seen {
				order = append([]string{""}, order...)
				groups[""] = nil
			}
		}
		groups[cur] = append(groups[cur], bl)
	}
	return order, groups
}

// kvSection parses "k : v" lines into kv rows under kvName.
func (s *prefixState) kvSection(title, kvName string, startLine int, body string) {
	for _, bl := range bodyLines(startLine, body) {
		s.kvLine(title, kvName, bl)
	}
}

func (s *prefixState) kvLine(title, kvName string, bl bodyLine) (key, value string, ok bool) {
	m := kvRe.FindStringSubmatch(bl.text)
	if m == nil {
		s.warn(title, bl.n, "line did not match key: value")
		return "", "", false
	}
	key, value = strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
	s.kv(kvName, key, value)
	return key, value, true
}

func (s *prefixState) subsectionKV(title string, startLine int, body string) {
	order, groups := subsections(startLine, body)
	if len(order) == 0 {
		return // single-line fallback: raw only
	}
	for _, name := range order {
		lines := groups[name]
		if len(lines) == 1 && isNone(lines[0].text) {
			continue
		}
		kvName := title
		if name != "" {
			kvName = title + "/" + name
		}
		for _, bl := range lines {
			s.kvLine(title, kvName, bl)
		}
	}
}

func (s *prefixState) sysinfo(startLine int, body string) {
	f := &s.rep.Fields
	for _, bl := range bodyLines(startLine, body) {
		key, value, ok := s.kvLine("SYSINFO", "SYSINFO", bl)
		if !ok {
			continue
		}
		switch key {
		case "Time":
			f.SysinfoTime = atoi64(value)
		case "Manufacturer":
			f.Manufacturer = value
		case "Model":
			f.Model = value
		case "Product":
			f.Product = value
		case "Android":
			if m := androidRe.FindStringSubmatch(value); m != nil {
				f.OSVersion, f.OSBuild = m[1], m[2]
			} else {
				f.OSVersion = value
			}
		case "App":
			if m := appRe.FindStringSubmatch(value); m != nil {
				f.AppVersion = m[2]
				f.AppVersionCode, _ = strconv.Atoi(m[3])
			} else {
				s.warn("SYSINFO", bl.n, "App value did not match 'Name version (code, …)'")
			}
		case "Build Variant":
			f.BuildVariant = value
		case "Locale":
			f.Locale = value
		case "Days Installed":
			f.DaysInstalled, _ = strconv.Atoi(value)
		case "First Version":
			f.FirstVersion, _ = strconv.Atoi(value)
		case "Package":
			f.Package, _, _ = strings.Cut(value, " ")
		}
	}
}

// jobs parses the three JOBS subsections; rows are "k: v | k: v | …".
func (s *prefixState) jobs(startLine int, body string) {
	_, groups := subsections(startLine, body)
	for _, bl := range groups["Jobs"] {
		if isNone(bl.text) {
			continue
		}
		row, ok := pipeRow(bl.text)
		if !ok || row["id"] == "" {
			s.warn("JOBS", bl.n, "job row did not parse")
			continue
		}
		s.rep.Jobs = append(s.rep.Jobs, parse.Job{
			ID:          row["id"],
			FactoryKey:  row["factoryKey"],
			QueueKey:    row["queueKey"],
			CreateTime:  atoi64(row["createTime"]),
			NextRun:     atoi64(row["nextRunAttemptTime"]),
			RunAttempt:  atoi(row["runAttempt"]),
			MaxAttempts: atoi(row["maxAttempts"]),
			Lifespan:    atoi64(row["lifespan"]),
			IsRunning:   row["isRunning"] == "true",
			MemoryOnly:  row["memoryOnly"] == "true",
		})
	}
	for _, bl := range groups["Constraints"] {
		if isNone(bl.text) {
			continue
		}
		row, ok := pipeRow(bl.text)
		if !ok || row["jobSpecId"] == "" {
			s.warn("JOBS", bl.n, "constraint row did not parse")
			continue
		}
		s.rep.Constraints = append(s.rep.Constraints, parse.JobConstraint{
			JobID: row["jobSpecId"], FactoryKey: row["factoryKey"], MemoryOnly: row["memoryOnly"] == "true",
		})
	}
	for _, bl := range groups["Dependencies"] {
		if isNone(bl.text) {
			continue
		}
		row, ok := pipeRow(bl.text)
		dep := firstNonEmpty(row["dependsOnJobSpecId"], row["dependsOn"])
		if !ok || row["jobSpecId"] == "" || dep == "" {
			s.warn("JOBS", bl.n, "dependency row did not parse")
			continue
		}
		s.rep.Dependencies = append(s.rep.Dependencies, parse.JobDependency{JobID: row["jobSpecId"], DependsOn: dep})
	}
}

// pipeRow parses "k: v | k: v".
func pipeRow(line string) (map[string]string, bool) {
	row := map[string]string{}
	for _, part := range strings.Split(line, " | ") {
		k, v, ok := strings.Cut(part, ": ")
		if !ok {
			k, v, ok = strings.Cut(part, ":")
			if !ok {
				return nil, false
			}
		}
		row[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return row, len(row) > 0
}

// metrics parses the indentation tree: event (col 0), its count/p50/p90/p99
// (col 2), split names (col 4), their p50/p90/p99 (col 6).
func (s *prefixState) metrics(startLine int, body string) {
	var event *parse.Metric
	var split *parse.Metric
	flush := func() {
		if split != nil {
			s.rep.Metrics = append(s.rep.Metrics, *split)
			split = nil
		}
	}
	for _, bl := range bodyLines(startLine, body) {
		indent := len(bl.text) - len(strings.TrimLeft(bl.text, " "))
		text := strings.TrimSpace(bl.text)
		switch {
		case indent == 0:
			flush()
			if event != nil {
				// the event row was appended when first seen; nothing to do
			}
			m := parse.Metric{Event: text}
			s.rep.Metrics = append(s.rep.Metrics, m)
			event = &s.rep.Metrics[len(s.rep.Metrics)-1]
		case event == nil:
			s.warn("LOCAL METRICS", bl.n, "indented line before any event")
		case indent == 2:
			k, v, ok := strings.Cut(text, ": ")
			if !ok {
				s.warn("LOCAL METRICS", bl.n, "expected 'count: n' or 'pNN: n'")
				continue
			}
			setMetric(event, k, v)
		case indent == 4:
			flush()
			split = &parse.Metric{Event: event.Event, Split: text}
		case indent == 6 && split != nil:
			k, v, ok := strings.Cut(text, ": ")
			if !ok {
				s.warn("LOCAL METRICS", bl.n, "expected 'pNN: n' under a split")
				continue
			}
			setMetric(split, k, v)
		default:
			s.warn("LOCAL METRICS", bl.n, "unexpected indentation")
		}
	}
	flush()
}

func setMetric(m *parse.Metric, k, v string) {
	n := atoi64(v)
	switch k {
	case "count":
		m.Count = n
	case "p50":
		m.P50 = n
	case "p90":
		m.P90 = n
	case "p99":
		m.P99 = n
	}
}

// power: three "k: v" lines, a blank, then Date.toString() history lines.
// History times are stored as if UTC and corrected once the offset is known.
func (s *prefixState) power(startLine int, body string) {
	for _, bl := range bodyLines(startLine, body) {
		if m := powerRe.FindStringSubmatch(bl.text); m != nil {
			naive, ok := javaDateNaiveMs(m[1])
			if !ok {
				s.warn("POWER", bl.n, "history date did not parse")
				continue
			}
			s.powerNaive = append(s.powerNaive, naive)
			s.rep.PowerHistory = append(s.rep.PowerHistory, parse.PowerEvent{At: naive, Event: m[2]})
			continue
		}
		s.kvLine("POWER", "POWER", bl)
	}
}

// notifications: header kv rows, then "-- channel" blocks of kv rows.
func (s *prefixState) notifications(startLine int, body string) {
	order, groups := subsections(startLine, body)
	for _, name := range order {
		kvName := "NOTIFICATIONS"
		if name != "" {
			kvName += "/" + name
		}
		for _, bl := range groups[name] {
			s.kvLine("NOTIFICATIONS", kvName, bl)
		}
	}
}

func (s *prefixState) permissions(startLine int, body string) {
	for _, bl := range bodyLines(startLine, body) {
		m := permissionRe.FindStringSubmatch(bl.text)
		if m == nil {
			s.warn("PERMISSIONS", bl.n, "expected 'permission: YES|NO'")
			continue
		}
		s.kv("PERMISSIONS", m[1], m[2])
	}
}

func (s *prefixState) threads(startLine int, body string) {
	for _, bl := range bodyLines(startLine, body) {
		m := threadRe.FindStringSubmatch(bl.text)
		if m == nil {
			s.warn("THREADS", bl.n, "expected '[id] name'")
			continue
		}
		id, _ := strconv.Atoi(m[1])
		s.rep.Threads = append(s.rep.Threads, parse.Thread{ID: id, Name: m[2]})
	}
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
