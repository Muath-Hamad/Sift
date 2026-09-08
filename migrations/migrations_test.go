package migrations

import (
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestMigrationsAreNumberedAndExplained (task 7.6): every file is
// NNNN_name.sql, the numbers run from 0001 without a gap, and each file
// opens with a comment that says what it is for — the append-only rule
// has no test, so the shape it relies on has one.
func TestMigrationsAreNumberedAndExplained(t *testing.T) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)
	var numbers []int
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		m := name.FindStringSubmatch(e.Name())
		if m == nil {
			t.Errorf("%s is not NNNN_name.sql", e.Name())
			continue
		}
		n, _ := strconv.Atoi(m[1])
		numbers = append(numbers, n)
		body, err := fs.ReadFile(FS, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(body), "-- ") {
			t.Errorf("%s does not open with a comment saying what it is for", e.Name())
		}
		if !strings.Contains(string(body), ";") {
			t.Errorf("%s holds no statement", e.Name())
		}
	}
	sort.Ints(numbers)
	if len(numbers) == 0 || numbers[0] != 1 {
		t.Fatalf("migrations start at %v, want 0001", numbers)
	}
	for i, n := range numbers {
		if n != i+1 {
			t.Errorf("migration numbers %v have a gap or a repeat at %04d", numbers, n)
			break
		}
	}
}
