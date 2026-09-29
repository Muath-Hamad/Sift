package analyze

import (
	"regexp"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Learned tag names (task 10.3). An obfuscated Android build gives its
// classes names of a letter or two — UpdateApkJob becomes x3.g7 — and a
// class logs under its simple name, so the log's tags read "g7", "o5",
// "p". A stack frame keeps the source file the build left in place:
// "at x3.g7.u(UpdateApkJob.java:3)" says the class x3.g7 was compiled
// from UpdateApkJob.java, so the log's g7 lines can read
// "g7 (UpdateApkJob)".
//
// The build names classes package by package, so one short name can
// belong to several classes: in the Android oracle `p` is BaseJob in x3,
// as its frames say, and another class in another package where it logs
// "onOpen()" at start-up. These rules keep the pairs a reader can trust:
//
//   - only names of two or three characters, a letter and then letters or
//     digits; single letters are reused in every package;
//   - only a source file that reads as a class name, never "SourceFile"
//     (what the build writes when it drops file names);
//   - a name the frames give two files, or place in two packages, is left
//     out;
//   - only tags the log carries.
//
// A name is a reading aid shown beside the tag, never part of a
// signature: whether a log happens to hold the revealing frame must not
// split one problem into two.

// namedFrameRe is a Java or Kotlin frame with its source file:
// "at <package>.<Class>.<method>(<File>.java:<line>)".
var namedFrameRe = regexp.MustCompile(`(?:^|\s)at ((?:[\w$]+\.)*)([\w$]+)\.[\w$<>]+\(([\w$]+)\.(?:java|kt):\d+\)`)

// learnableTag is the shape of a short obfuscated class name.
var learnableTag = regexp.MustCompile(`^[a-z][a-z0-9]{1,2}$`)

// fileClassRe is a source file name that reads as a class name.
var fileClassRe = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]*$`)

// tagLearner collects, over one pass, what the log's frames say about its
// short tags.
type tagLearner struct {
	seen  map[string]bool   // learnable tags the log carries
	file  map[string]string // short class name → the source file its frames name
	pkg   map[string]string // short class name → the package its frames name
	clash map[string]bool   // names the frames disagree about
}

func newTagLearner() *tagLearner {
	return &tagLearner{seen: map[string]bool{}, file: map[string]string{}, pkg: map[string]string{}, clash: map[string]bool{}}
}

// entry notes e's tag and every named frame among its lines.
func (l *tagLearner) entry(e *parse.Entry) {
	if learnableTag.MatchString(e.Tag) {
		l.seen[e.Tag] = true
	}
	for _, ln := range e.Lines {
		t := ln.Text
		if !strings.Contains(t, ".java:") && !strings.Contains(t, ".kt:") {
			continue
		}
		for _, m := range namedFrameRe.FindAllStringSubmatch(t, -1) {
			l.frame(m[1], m[2], m[3])
		}
	}
}

func (l *tagLearner) frame(pkg, cls, file string) {
	if !learnableTag.MatchString(cls) || !fileClassRe.MatchString(file) || file == "SourceFile" {
		return
	}
	if prev, ok := l.file[cls]; ok {
		if prev != file || l.pkg[cls] != pkg {
			l.clash[cls] = true
		}
		return
	}
	l.file[cls], l.pkg[cls] = file, pkg
}

// names is what the pass learned: every short tag the log carries whose
// frames name one source file in one package.
func (l *tagLearner) names() map[string]string {
	var out map[string]string
	for cls, file := range l.file {
		if !l.seen[cls] || l.clash[cls] {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[cls] = file
	}
	return out
}
