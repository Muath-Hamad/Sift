package analyze

import (
	"context"
	"reflect"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// TestTagNamesFromTheOracle is task 10.3's acceptance on the Android
// oracle: its frames name g7 (UpdateApkJob) and o5
// (RetrieveProfileAvatarJob), whose lines the log carries. They also name
// p (BaseJob), but p is a single letter, and the oracle shows why that
// is left out: its "I p: onOpen()" at start-up comes from another class
// the build also named p.
func TestTagNamesFromTheOracle(t *testing.T) {
	h := newHarness(t)
	sub := h.ingest(t, "mock.txt", readFile(t, mockPath))
	got, err := h.db.TagNamesFor(context.Background(), sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"g7": "UpdateApkJob", "o5": "RetrieveProfileAvatarJob"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("learned %v, want %v", got, want)
	}
	// the names are a reading aid: the signatures keep the tag as it is
	if n := h.count(t, `SELECT COUNT(*) FROM signatures WHERE tag IN ('UpdateApkJob', 'RetrieveProfileAvatarJob')`); n != 0 {
		t.Errorf("%d signatures are keyed on a learned name", n)
	}
	if n := h.count(t, `SELECT COUNT(*) FROM signatures`); n != mockAllSignatures {
		t.Errorf("signatures = %d, want the %d of TestMockEvents", n, mockAllSignatures)
	}

	// an iOS report has no Java frames and learns nothing
	ios := h.ingest(t, "ios.txt", readFile(t, iosMockPath))
	if got, err := h.db.TagNamesFor(context.Background(), ios.ID); err != nil || got != nil {
		t.Errorf("iOS learned %v (%v)", got, err)
	}
}

// TestTagLearner walks each rule that keeps a learned pair trustworthy.
func TestTagLearner(t *testing.T) {
	l := newTagLearner()
	entry := func(tag string, lines ...string) {
		e := &parse.Entry{Tag: tag}
		for _, s := range lines {
			e.Lines = append(e.Lines, parse.Line{Text: s})
		}
		l.entry(e)
	}
	for _, tag := range []string{"g7", "p", "k2", "m4", "s1", "t3", "u5", "JobRunner"} {
		entry(tag, "[5.24.7.37] [9361 ] 2024-10-23 13:02:29.916 GMT+03:00 I "+tag+": something")
	}
	entry("p", "W p: [JOB::x][g7] Encountered a failing exception.",
		"\tat x3.g7.u(UpdateApkJob.java:3)", // learned
		"\tat x3.p.m(BaseJob.java:3)",       // a single letter: reused in every package
		"\tat x3.k2.a(Alpha.java:1)",        // k2 in two packages
		"\tat y1.k2.b(Alpha.java:9)",
		"\tat x3.m4.a(Alpha.java:1)", // m4 from two files
		"\tat x3.m4.b(Beta.java:2)",
		"\tat x3.q9.a(Quiet.java:1)",      // q9 never tags a line
		"\tat x3.s1.a(SourceFile:12)",     // the build dropped the file name
		"\tat x3.s1.b(SourceFile.java:4)", // no better
		"\tat x3.v6$a.run(Outer.java:5)",  // an inner class is not a tag
		"\tat org.thoughtcrime.securesms.jobmanager.JobRunner.run(JobRunner.java:22)", // not obfuscated
	)
	// Kotlin, and a frame written as a full log line of its own
	entry("t3", "E t3: failed", "\tat x3.t3.invoke(Tracker.kt:40)")
	entry("u5", "[5.24.7.37] [9361 ] 2024-10-23 13:02:29.916 GMT+03:00 I p: \tat x3.u5.run(UploadJob.java:7)")
	want := map[string]string{"g7": "UpdateApkJob", "t3": "Tracker", "u5": "UploadJob"}
	if got := l.names(); !reflect.DeepEqual(got, want) {
		t.Errorf("names = %v, want %v", got, want)
	}
	if got := newTagLearner().names(); got != nil {
		t.Errorf("an empty pass learned %v", got)
	}

	// the tail of a cut entry is still read for frames
	eng, _ := NewEngine(nil)
	r := newRun(eng, &store.Submission{})
	if err := r.Entry(&parse.Entry{Tag: "g7", Lines: []parse.Line{{Text: "I g7: Checking for APK update..."}}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Entry(&parse.Entry{Tag: "p", Continued: true, Lines: []parse.Line{{Text: "\tat x3.g7.u(UpdateApkJob.java:3)"}}}); err != nil {
		t.Fatal(err)
	}
	if got := r.result().TagNames; got["g7"] != "UpdateApkJob" {
		t.Errorf("a continued entry's frame was not read: %v", got)
	}
}
