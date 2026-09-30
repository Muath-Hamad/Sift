package files

import (
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// TestFacetsCountEachDimensionUnderTheOthers pins 11.1's facet counts on
// the oracle: every dimension is counted under all the filters but its
// own, so each count is what choosing that value would show — checked
// against the matcher the log window itself uses.
func TestFacetsCountEachDimensionUnderTheOthers(t *testing.T) {
	idxPath, _, _ := buildMockIndex(t)
	ix, err := OpenIndex(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	tagID := func(name string) uint16 {
		for id, tag := range ix.tags {
			if tag == name {
				return uint16(id)
			}
		}
		t.Fatalf("no tag %q in the index", name)
		return 0
	}
	versionID := func(v string) uint16 {
		for id, ver := range ix.versions {
			if ver == v {
				return uint16(id)
			}
		}
		t.Fatalf("no version %q in the index", v)
		return 0
	}
	logger := Filter{Section: parse.SectionLogger}

	// no filter: every count is the stream's own
	fc := ix.Facets(logger)
	if fc.Total != 340 || fc.Matched != 340 {
		t.Fatalf("unfiltered: total %d matched %d, want 340/340", fc.Total, fc.Matched)
	}
	if fc.Levels[parse.LevelW] != 24 || fc.Tags[tagID("JobRunner")] != 57 || fc.Threads[threadID(parse.SectionLogger, "9362")] != 30 || fc.Versions[versionID("5.24.7.37")] != 288 || fc.Versions[versionID("5.24.7.40")] != 52 {
		t.Errorf("unfiltered: W %d, JobRunner %d, thread 9362 %d, versions %d/%d; want 24, 57, 30, 288/52",
			fc.Levels[parse.LevelW], fc.Tags[tagID("JobRunner")], fc.Threads[threadID(parse.SectionLogger, "9362")], fc.Versions[versionID("5.24.7.37")], fc.Versions[versionID("5.24.7.40")])
	}

	// a level filter narrows the other dimensions, never its own counts
	w := logger
	w.Levels = LevelMask("W")
	fw := ix.Facets(w)
	if fw.Matched != 24 || fw.Total != 340 {
		t.Errorf("levels=W: total %d matched %d, want 340/24", fw.Total, fw.Matched)
	}
	if fw.Levels != fc.Levels {
		t.Errorf("levels=W changed the level counts: %v, unfiltered %v", fw.Levels, fc.Levels)
	}
	if fw.Tags[tagID("EmojiFiles")] != 2 {
		t.Errorf("levels=W: EmojiFiles counts %d, want the 2 W lines", fw.Tags[tagID("EmojiFiles")])
	}

	// the logcat section is counted apart
	if lc := ix.Facets(Filter{Section: parse.SectionLogcat}); lc.Total != 200 {
		t.Errorf("logcat total = %d, want 200", lc.Total)
	}

	// every count, under a spread of filters, is what the matcher lets
	// through once that dimension's own filter is lifted
	for _, f := range []Filter{
		logger, w,
		{Section: parse.SectionLogger, Tags: map[string]bool{"JobRunner": true}},
		{Section: parse.SectionLogger, Levels: LevelMask("IW"), Thread: "9362"},
		{Section: parse.SectionLogger, Version: "5.24.7.37", Tags: map[string]bool{"p": true, "JobRunner": true}},
		{Section: parse.SectionLogcat, Levels: LevelMask("E")},
	} {
		got := ix.Facets(f)
		noLevel, noTags, noThread, noVersion := f, f, f, f
		noLevel.Levels, noTags.Tags, noThread.Thread, noVersion.Version = 0, nil, "", ""
		all, byLevel, byTag, byThread, byVersion := ix.Matcher(f), ix.Matcher(noLevel), ix.Matcher(noTags), ix.Matcher(noThread), ix.Matcher(noVersion)
		var want Facets
		want.Tags, want.Threads, want.Versions = map[uint16]int{}, map[uint32]int{}, map[uint16]int{}
		for i, e := range ix.Entries() {
			if parse.Section(e.Section) != f.Section {
				continue
			}
			want.Total++
			if all(i, e) {
				want.Matched++
			}
			if byLevel(i, e) && e.Level <= uint8(parse.LevelE) {
				want.Levels[e.Level]++
			}
			if byTag(i, e) {
				want.Tags[e.TagID]++
			}
			if byThread(i, e) {
				want.Threads[e.ThreadID]++
			}
			if byVersion(i, e) {
				want.Versions[e.VersionID]++
			}
		}
		if got.Total != want.Total || got.Matched != want.Matched {
			t.Errorf("%+v: total/matched %d/%d, want %d/%d", f, got.Total, got.Matched, want.Total, want.Matched)
		}
		for l := parse.LevelV; l <= parse.LevelE; l++ {
			if got.Levels[l] != want.Levels[l] {
				t.Errorf("%+v: level %v counts %d, want %d", f, l, got.Levels[l], want.Levels[l])
			}
		}
		for _, m := range []struct {
			name      string
			got, want map[uint16]int
		}{{"tag", got.Tags, want.Tags}, {"version", got.Versions, want.Versions}} {
			for k, n := range m.want {
				if m.got[k] != n {
					t.Errorf("%+v: %s %d counts %d, want %d", f, m.name, k, m.got[k], n)
				}
			}
			for k, n := range m.got {
				if m.want[k] != n {
					t.Errorf("%+v: %s %d counts %d, the matcher lets %d through", f, m.name, k, n, m.want[k])
				}
			}
		}
		for k, n := range want.Threads {
			if got.Threads[k] != n {
				t.Errorf("%+v: thread %d counts %d, want %d", f, k, got.Threads[k], n)
			}
		}
		if len(got.Threads) != len(want.Threads) {
			t.Errorf("%+v: %d threads counted, want %d", f, len(got.Threads), len(want.Threads))
		}
	}
}
