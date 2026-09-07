package ios

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// The launch-block parser (task 2i.2, anatomy §7). The splitter hands each
// launch block over as a section titled LAUNCH, LAUNCH 2, …; every block's
// "Key: value" rows become kv rows under that title, the first block also
// fills the denormalized submission fields, and a row that does not parse
// becomes a warning while the rest of the block still parses. A section
// with any other title is kept raw and nothing else happens to it.

var (
	kvRe = regexp.MustCompile(`^([^:]+?): ?(.*)$`)
	// "26.6.1 (23G83)" → version, build
	iosVersionRe = regexp.MustCompile(`^(\S+)(?: \((.*)\))?$`)
	// "iPhone (iPhone18,1; V53AP)" → marketing name, machine, model
	deviceModelRe = regexp.MustCompile(`^(.*?) \(([^;()]+); ([^()]+)\)$`)
)

// prefixState accumulates a Report while sections arrive.
type prefixState struct {
	rep     *parse.Report
	ordinal int
	filled  bool // the first launch block has set the fields
}

func (s *prefixState) warn(section string, line int, reason string) {
	s.rep.Warnings = append(s.rep.Warnings, parse.Warning{Section: section, Line: line, Reason: reason})
}

// section is the splitter's Section callback.
func (s *prefixState) section(title string, startLine int, body string) error {
	s.rep.Sections = append(s.rep.Sections, parse.RawSection{Ordinal: s.ordinal, Title: title, Body: body})
	s.ordinal++
	if title != launchTitle && !strings.HasPrefix(title, launchTitle+" ") {
		return nil // unknown title: raw only, no warning
	}
	s.launch(title, startLine, body)
	return nil
}

// file records a FILE section for a member banner (task 2i.7): the raw
// section and two kv rows say which process wrote the member and what it
// is called, so the Sections tab lists the files a joined log came from.
func (s *prefixState) file(name, proc string, line int) error {
	title := "FILE " + name
	s.rep.Sections = append(s.rep.Sections, parse.RawSection{Ordinal: s.ordinal, Title: title, Body: "Process: " + proc + "\nFile: " + name})
	s.ordinal++
	s.rep.KV = append(s.rep.KV,
		parse.KV{Section: title, Key: "Process", Value: proc},
		parse.KV{Section: title, Key: "File", Value: name})
	return nil
}

// launch parses one LAUNCH block: kv rows under the block's title, and,
// for the first block in the file, the submission fields (anatomy §7).
func (s *prefixState) launch(title string, startLine int, body string) {
	fill := !s.filled
	f := &s.rep.Fields
	for i, row := range strings.Split(body, "\n") {
		if strings.TrimSpace(row) == "" {
			continue
		}
		m := kvRe.FindStringSubmatch(row)
		if m == nil {
			s.warn(title, startLine+i, "line did not match key: value")
			continue
		}
		key, value := strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
		s.rep.KV = append(s.rep.KV, parse.KV{Section: title, Key: key, Value: value})
		if !fill {
			continue
		}
		switch key {
		case "currentAppReleaseVersion":
			f.AppVersion = value
		case "currentAppBuildVersion":
			n, err := strconv.Atoi(value)
			if err != nil {
				s.warn(title, startLine+i, "currentAppBuildVersion is not a whole number")
			}
			f.AppVersionCode = n
		case "iOS Version":
			if vm := iosVersionRe.FindStringSubmatch(value); vm != nil {
				f.OSVersion, f.OSBuild = vm[1], vm[2]
			} else {
				f.OSVersion = value
			}
		case "Locale Identifier":
			f.Locale = value
		case "Device Model":
			f.Manufacturer = "Apple"
			if dm := deviceModelRe.FindStringSubmatch(value); dm != nil {
				f.Model, f.Product = dm[2], dm[3]
			} else {
				f.Model = value
				s.warn(title, startLine+i, "Device Model did not match 'name (machine; model)'")
			}
		}
		// firstAppVersion is a dotted string and package is not in the
		// log (anatomy §11.4, §11.5): both stay in kv only.
	}
	s.filled = true
}
