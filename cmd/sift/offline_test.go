package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestOnlyTheImportStartsPrograms pins the one exception to Sift's
// offline rule (task 11.14): the admin's import from MinIO runs a
// configured command, and nothing else in Sift starts another program.
// Every non-test source that imports os/exec must be the import's file.
func TestOnlyTheImportStartsPrograms(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := filepath.Join("internal", "ingest", "import.go")
	seen := false
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			switch rel {
			case "data", "e2e", "bin":
				return filepath.SkipDir
			}
			// .git, and the checkouts agents leave under .claude/worktrees,
			// which hold their own e2e/ (12.1)
			if rel != "." && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); path == "os/exec" {
				if rel != allowed {
					t.Errorf("%s starts programs (os/exec); only %s may, for the MinIO import", rel, allowed)
				}
				seen = seen || rel == allowed
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !seen {
		t.Errorf("%s no longer imports os/exec; update this test with the import's new home", allowed)
	}
}
