package files

import (
	"strconv"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// TestHiddenThreadsAndVersionsLeaveEveryCount is 12.2 in the index: the
// filters panel's Hide on a thread or a version drops its entries from the
// window, the positions and every facet count, as a hidden tag does (11.4),
// and Facets counts them as hidden.
func TestHiddenThreadsAndVersionsLeaveEveryCount(t *testing.T) {
	idxPath, _, _ := buildMockIndex(t)
	ix, err := OpenIndex(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	set := func(v ...string) map[string]bool {
		m := map[string]bool{}
		for _, s := range v {
			m[s] = true
		}
		return m
	}
	// the oracle's LOGGER: 340 entries, 86 on main, 30 on 9362, 288 of
	// 5.24.7.37 and 52 of 5.24.7.40
	for _, c := range []struct {
		what   string
		f      Filter
		hidden int
	}{
		{"one thread", Filter{HideThreads: set("9362")}, 30},
		{"main", Filter{HideThreads: set("main")}, 86},
		{"two threads", Filter{HideThreads: set("main", "9362")}, 86 + 30},
		{"a thread the log lacks", Filter{HideThreads: set("NSE")}, 0},
		{"one version", Filter{HideVersions: set("5.24.7.40")}, 52},
		{"both versions", Filter{HideVersions: set("5.24.7.37", "5.24.7.40")}, 340},
		{"a version the log lacks", Filter{HideVersions: set("1.0")}, 0},
		{"a tag, a thread and a version", Filter{HideTags: set("JobRunner"), HideThreads: set("9362"), HideVersions: set("5.24.7.40")}, -1},
	} {
		f := c.f
		f.Section = parse.SectionLogger
		// what the hide drops, entry by entry, from the records themselves
		want := 0
		for _, e := range ix.Entries() {
			if parse.Section(e.Section) != parse.SectionLogger {
				continue
			}
			if f.HideTags[ix.Tag(e.TagID)] || f.HideVersions[ix.Version(e.VersionID)] || hiddenThread(f, e) {
				want++
			}
		}
		if c.hidden >= 0 && want != c.hidden {
			t.Fatalf("%s: the records say %d are hidden, the oracle %d", c.what, want, c.hidden)
		}
		if _, matched := ix.Window(f, 0, 1); matched != 340-want {
			t.Errorf("%s: the window matches %d, want %d", c.what, matched, 340-want)
		}
		fc := ix.Facets(f)
		if fc.Total != 340 || fc.Hidden != want || fc.Matched != 340-want {
			t.Errorf("%s: facets total %d hidden %d matched %d, want 340, %d, %d", c.what, fc.Total, fc.Hidden, fc.Matched, want, 340-want)
		}
		// a hidden value counts nothing in its own facet
		for th := range f.HideThreads {
			if n := fc.Threads[threadID(parse.SectionLogger, th)]; n != 0 {
				t.Errorf("%s: hidden thread %s still counts %d", c.what, th, n)
			}
		}
		for id, n := range fc.Versions {
			if f.HideVersions[ix.Version(id)] && n != 0 {
				t.Errorf("%s: hidden version %s still counts %d", c.what, ix.Version(id), n)
			}
		}
		// every entry the matcher lets through is one no hide names
		match := ix.Matcher(f)
		for i, e := range ix.Entries() {
			if parse.Section(e.Section) != parse.SectionLogger {
				continue
			}
			hid := f.HideTags[ix.Tag(e.TagID)] || f.HideVersions[ix.Version(e.VersionID)] || hiddenThread(f, e)
			if match(i, e) == hid {
				t.Errorf("%s: entry %d hidden %v, the matcher says %v", c.what, i, hid, match(i, e))
				break
			}
		}
	}

	// a hidden thread or version outweighs picking it
	for _, f := range []Filter{
		{Section: parse.SectionLogger, Thread: "9362", HideThreads: set("9362")},
		{Section: parse.SectionLogger, Version: "5.24.7.40", HideVersions: set("5.24.7.40")},
	} {
		if _, matched := ix.Window(f, 0, 1); matched != 0 {
			t.Errorf("%+v: both picked and hidden shows %d", f, matched)
		}
	}

	// a logcat thread hides by its tid, as thread= picks it
	logcat := Filter{Section: parse.SectionLogcat}
	var tid uint32
	for id, n := range ix.Facets(logcat).Threads {
		if n > 0 && id != parse.MainThreadID {
			tid = id
			break
		}
	}
	value := strconv.FormatUint(uint64(tid), 10)
	picked := logcat
	picked.Thread = value
	_, only := ix.Window(picked, 0, 1)
	hid := logcat
	hid.HideThreads = set(value)
	if _, matched := ix.Window(hid, 0, 1); only == 0 || matched != 200-only {
		t.Errorf("logcat thread %s: %d picked, %d left when hidden; want them to add to 200", value, only, matched)
	}

	// a hidden thread leaves the positions as a hidden tag does
	_, before, _ := ix.Locate(Filter{Section: parse.SectionLogger}, 1000)
	h := Filter{Section: parse.SectionLogger, HideThreads: set("main")}
	_, pos, _ := ix.Locate(h, 1000)
	mainBefore := 0
	for _, e := range ix.Entries() {
		if parse.Section(e.Section) == parse.SectionLogger && e.LineStart < 1000 && e.ThreadID == parse.MainThreadID {
			mainBefore++
		}
	}
	if mainBefore == 0 || pos != before-mainBefore {
		t.Errorf("line 1000 sits at %d with main hidden, %d without, %d main entries before it", pos, before, mainBefore)
	}
}

func hiddenThread(f Filter, e EntryRec) bool {
	for t := range f.HideThreads {
		if threadID(f.Section, t) == e.ThreadID {
			return true
		}
	}
	return false
}
