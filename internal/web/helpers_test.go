package web

import (
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/store"
)

// The small pure helpers behind the pages (task 7.6): each one is a table.

func TestFieldForPlacesCompilerSentences(t *testing.T) {
	for msg, want := range map[string]string{
		"Message pattern: missing closing )":                          "msg",
		"Tag pattern: bad":                                            "tag",
		"Minimum count must be at least 1.":                           "min",
		"Platform must be android, ios, or empty for every platform.": "platform",
		"Kind must be one of crash, anr.":                             "",
	} {
		if got := fieldFor(msg); got != want {
			t.Errorf("fieldFor(%q) = %q, want %q", msg, got, want)
		}
	}
}

func TestTabTitleAndPluralize(t *testing.T) {
	for in, want := range map[string]string{"log": "Log", "events": "Events", "": ""} {
		if got := tabTitle(in); got != want {
			t.Errorf("tabTitle(%q) = %q", in, got)
		}
	}
	if pluralize(1, "job", "jobs") != "job" || pluralize(2, "job", "jobs") != "jobs" || pluralize(0, "job", "jobs") != "jobs" {
		t.Error("pluralize is wrong")
	}
}

func TestSearchForPrefersTheTag(t *testing.T) {
	long := "0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789"
	for _, c := range []struct {
		st   store.SignatureStat
		want string
	}{
		{store.SignatureStat{Tag: "JobRunner", Sample: "Job failed"}, "JobRunner"},
		{store.SignatureStat{Tag: " ", Sample: "Job failed\nsecond line"}, "Job failed"},
		{store.SignatureStat{Tag: "x", Sample: long}, long[:60]},
	} {
		if got := searchFor(c.st); got != c.want {
			t.Errorf("searchFor(%+v) = %q, want %q", c.st, got, c.want)
		}
	}
}

func TestTimeParamReadsMillisOrADay(t *testing.T) {
	day := time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC).UnixMilli()
	for in, want := range map[string]int64{"": 0, "1633453804011": 1633453804011, "2026-09-08": day, "yesterday": 0, "2026-13-40": 0} {
		if got := timeParam(in); got != want {
			t.Errorf("timeParam(%q) = %d, want %d", in, got, want)
		}
	}
	if oneOf("b", "a", "b") != "b" || oneOf("c", "a", "b") != "" {
		t.Error("oneOf is wrong")
	}
}

func TestHasFlagAndSectionKeys(t *testing.T) {
	if !hasFlag([]string{"logcat_missing", "x"}, "x") || hasFlag(nil, "x") || hasFlag([]string{"y"}, "x") {
		t.Error("hasFlag is wrong")
	}
	for n, want := range map[int]string{0: "logger", 1: "logcat", store.SectionAny: "all", 7: "logger"} {
		if got := sectionKey(n); got != want {
			t.Errorf("sectionKey(%d) = %q, want %q", n, got, want)
		}
	}
	for k, want := range map[string]int{"logcat": 1, "all": store.SectionAny, "logger": 0, "nonsense": 0} {
		if got := sectionFromKey(k); got != want {
			t.Errorf("sectionFromKey(%q) = %d, want %d", k, got, want)
		}
	}
}
