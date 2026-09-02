package files

import (
	"bytes"
	"os"
	"regexp"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

func TestScanOnMock(t *testing.T) {
	idxPath, _, _ := buildMockIndex(t)
	ix, err := OpenIndex(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	open := func() *os.File {
		f, err := os.Open(mockPath)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}

	// the 4.4 acceptance: JOB::b8e2c4d6 → 3 LOGGER lines (379, 380, 385)
	f := open()
	m, trunc, err := ix.Scan(f, parse.SectionLogger, 500, func(l []byte) bool { return bytes.Contains(l, []byte("JOB::b8e2c4d6")) })
	f.Close()
	if err != nil || trunc || len(m) != 3 || m[0].N != 379 || m[1].N != 380 || m[2].N != 385 {
		t.Errorf("JOB::b8e2c4d6 → %+v trunc=%v err=%v", m, trunc, err)
	}
	if m[1].E != m[0].E+1 || m[2].E != m[1].E+1 {
		t.Errorf("entry indices should be consecutive entries: %+v", m)
	}

	// regex Job (failed|finished) → 2
	re := regexp.MustCompile(`Job (failed|finished)`)
	f = open()
	m, _, _ = ix.Scan(f, parse.SectionLogger, 500, re.Match)
	f.Close()
	if len(m) != 2 {
		t.Errorf("regex → %d matches, want 2", len(m))
	}

	// a frame line inside the folded exception is found on its own line
	f = open()
	m, _, _ = ix.Scan(f, parse.SectionLogger, 500, func(l []byte) bool { return bytes.Contains(l, []byte("PushServiceSocket.downloadFromCdn")) })
	f.Close()
	if len(m) != 1 || m[0].N != 382 {
		t.Errorf("frame line → %+v", m)
	}

	// logcat scan only sees logcat lines
	f = open()
	m, _, _ = ix.Scan(f, parse.SectionLogcat, 500, func(l []byte) bool { return bytes.Contains(l, []byte("onCreate")) })
	f.Close()
	if len(m) != 1 || m[0].N != 342 {
		t.Errorf("logcat onCreate → %+v (LOGGER's onCreate lines must not appear)", m)
	}

	// limit and truncation
	f = open()
	m, trunc, _ = ix.Scan(f, parse.SectionLogger, 2, func([]byte) bool { return true })
	f.Close()
	if len(m) != 2 || !trunc {
		t.Errorf("limit 2 → %d trunc=%v", len(m), trunc)
	}

	// case folding
	q := []byte("experienced exception")
	f = open()
	m, _, _ = ix.Scan(f, parse.SectionLogger, 500, func(l []byte) bool { return ContainsFold(l, q) })
	f.Close()
	if len(m) != 1 || m[0].N != 380 {
		t.Errorf("fold → %+v", m)
	}
}

func TestContainsFold(t *testing.T) {
	cases := []struct {
		hay, needle string
		want        bool
	}{
		{"Hello World", "world", true}, {"Hello World", "WORLD", false}, {"abc", "", true}, {"", "a", false},
		{"JobRunner", "runner", true}, {"Job", "jobs", false}, {"xxABCxx", "abc", true}, {"aaab", "aab", true},
	}
	for _, c := range cases {
		needle := bytes.ToLower([]byte(c.needle))
		if c.needle == "WORLD" {
			needle = []byte("WORLD") // an upper-case needle never matches: callers lower-case it
		}
		if got := ContainsFold([]byte(c.hay), needle); got != c.want {
			t.Errorf("ContainsFold(%q, %q) = %v", c.hay, c.needle, got)
		}
	}
}
