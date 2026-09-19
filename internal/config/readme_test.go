package config

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestVarsFollowTheREADMETable pins the order Vars' doc comment promises
// (8.9, n24): the README's Environment table, row for row, so the settings
// page and the log line read in the order the operator's documentation does.
func TestVarsFollowTheREADMETable(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile("^\\| `(SIFT_[A-Z_]+)` \\|")
	var readme []string
	for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		if m := row.FindStringSubmatch(line); m != nil {
			readme = append(readme, m[1])
		}
	}
	var vars []string
	for _, v := range Defaults.Vars() {
		vars = append(vars, v.Name)
	}
	if strings.Join(readme, " ") != strings.Join(vars, " ") {
		t.Errorf("README's Environment table and Vars disagree:\nREADME: %v\nVars:   %v", readme, vars)
	}
}
