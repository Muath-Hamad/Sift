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

	// the 4.4 acceptance: the failing job's id → 4 LOGGER lines (827, 884,
	// 924, 935); the last two are two entries apart, the empty "p:" line
	// after the trace sitting between them
	f := open()
	m, trunc, err := ix.Scan(f, parse.SectionLogger, 500, func(l []byte) bool { return bytes.Contains(l, []byte("JOB::c0d2429f")) })
	f.Close()
	if err != nil || trunc || len(m) != 4 || m[0].N != 827 || m[1].N != 884 || m[2].N != 924 || m[3].N != 935 {
		t.Errorf("JOB::c0d2429f → %+v trunc=%v err=%v", m, trunc, err)
	}
	if !(m[0].E < m[1].E && m[1].E < m[2].E) || m[3].E != m[2].E+2 {
		t.Errorf("entry indices should follow the entries: %+v", m)
	}

	// regex Job (failed|finished) → 25
	re := regexp.MustCompile(`Job (failed|finished)`)
	f = open()
	m, _, _ = ix.Scan(f, parse.SectionLogger, 500, re.Match)
	f.Close()
	if len(m) != 25 {
		t.Errorf("regex → %d matches, want 25", len(m))
	}

	// frame lines inside the folded exception are found on their own
	// lines and report the entry (two overloads of one method, 926 and 927)
	f = open()
	m, _, _ = ix.Scan(f, parse.SectionLogger, 500, func(l []byte) bool { return bytes.Contains(l, []byte("PushServiceSocket.downloadProfileAvatar")) })
	f.Close()
	if len(m) != 2 || m[0].N != 926 || m[1].N != 927 || m[0].E != m[1].E {
		t.Errorf("frame lines → %+v", m)
	}

	// logcat scan only sees logcat lines: LOGGER's onCreate() lines must
	// not appear, and the E line at 467 does
	f = open()
	m, _, _ = ix.Scan(f, parse.SectionLogcat, 500, func(l []byte) bool { return bytes.Contains(l, []byte("onCreate")) })
	f.Close()
	if len(m) != 0 {
		t.Errorf("logcat onCreate → %+v (LOGGER's onCreate lines must not appear)", m)
	}
	f = open()
	m, _, _ = ix.Scan(f, parse.SectionLogcat, 500, func(l []byte) bool { return bytes.Contains(l, []byte("jdwp")) })
	f.Close()
	if len(m) != 1 || m[0].N != 467 {
		t.Errorf("logcat jdwp → %+v", m)
	}

	// limit and truncation
	f = open()
	m, trunc, _ = ix.Scan(f, parse.SectionLogger, 2, func([]byte) bool { return true })
	f.Close()
	if len(m) != 2 || !trunc {
		t.Errorf("limit 2 → %d trunc=%v", len(m), trunc)
	}

	// case folding: "Rate limit exceeded" heads the two I-level traces
	q := []byte("rate limit exceeded")
	f = open()
	m, _, _ = ix.Scan(f, parse.SectionLogger, 500, func(l []byte) bool { return ContainsFold(l, q) })
	f.Close()
	if len(m) != 2 || m[0].N != 834 || m[1].N != 971 {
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
