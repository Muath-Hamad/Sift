package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestErrorSurfacesAreSentences is 7.4's copy rule (design spec §10): every
// message this package hands to a notice, a failure page, a not-found page
// or an API error is a sentence a person can act on — never a bare Go
// error. It reads the sources, so a new call site is checked the moment it
// is written.
func TestErrorSurfacesAreSentences(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	// a literal followed by "+" is the head of a longer sentence built at
	// run time; its tail is checked by the reader, not here
	call := regexp.MustCompile(`(?:apiError|s\.notice|s\.fail|s\.notFound|s\.errorPage)\(\s*\w+,\s*(?:r,\s*)?(?:http\.\w+,\s*)?"((?:[^"\\]|\\.)*)"(\s*\+)?`)
	// a sentence starts with a capital (task 8.22: "section must be …" read
	// as a fragment of Go, not as something said to a person)
	capital := regexp.MustCompile(`^[A-Z]`)
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			n++
			msg := m[1]
			if m[2] == "" && !strings.HasSuffix(msg, ".") && !strings.HasSuffix(msg, "?") && !strings.HasSuffix(msg, "…") {
				t.Errorf("%s: %q is not a sentence", f, msg)
			}
			if !capital.MatchString(msg) {
				t.Errorf("%s: %q does not start a sentence", f, msg)
			}
			if strings.Contains(msg, "%v") || strings.Contains(msg, "%s") || strings.Contains(msg, "%w") {
				t.Errorf("%s: %q interpolates an error into what the admin sees", f, msg)
			}
		}
	}
	if n < 20 {
		t.Errorf("only %d error surfaces found; the pattern no longer matches the call sites", n)
	}
	t.Logf("%d error surfaces checked", n)
}
