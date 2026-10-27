package retrace

import (
	"errors"
	"strings"
	"testing"
)

// mappingR8 is an R8 mapping in the shapes a release build writes: a
// header, a source-file comment, fields, ranged methods, an inlined call
// (two lines sharing one range), a method inlined from another class, an
// overload pair with no lines, and classes that reuse the letters "a" in
// two packages.
const mappingR8 = `# compiler: R8
# compiler_version: 8.5.35
# min_api: 21
# pg_map_id: 5b46fdc
# {"id":"com.android.tools.r8.mapping","version":"2.2"}
org.signal.jobs.UpdateApkJob -> x3.g7:
# {"id":"sourceFile","fileName":"UpdateApkJob.kt"}
    java.lang.String TAG -> a
    1:1:void <init>():12:12 -> <init>
    2:5:void onRun(int):40:43 -> u
    6:6:void checkHash():88:88 -> u
    6:6:void onRun(int):47 -> u
    7:7:void org.signal.core.Util.verify():30:30 -> u
    7:7:void onRun(int):49 -> u
    void cancel() -> c
    void cancel(boolean) -> c
    void stop() -> d
    void halt() -> d
org.signal.jobs.BaseJob -> x3.p:
    1:3:void run():20:22 -> a
org.signal.net.Socket -> y.p:
    1:1:void open():5:5 -> a
org.signal.net.Socket$Reader -> y.p$a:
    1:1:void read():9:9 -> a
org.signal.net.AuthInterceptor -> b5.t:
    1:2:okhttp3.Response intercept(okhttp3.Interceptor$Chain):18:19 -> intercept
org.signal.UpdateException -> x3.a:
org.signal.Kept -> org.signal.Kept:
    void keep() -> keep
`

func read(t *testing.T, text string, w *Want) *Mapping {
	t.Helper()
	m, _, err := Read(strings.NewReader(text), w)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func wantFor(lines []string, tags ...string) *Want {
	w := NewWant()
	for _, l := range lines {
		w.Line(l)
	}
	for _, t := range tags {
		w.Tag(t)
	}
	return w
}

func TestReadInfo(t *testing.T) {
	m, info, err := Read(strings.NewReader(mappingR8), nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.Classes != 7 || info.Compiler != "R8 8.5.35" {
		t.Errorf("info = %+v, want 7 classes from R8 8.5.35", info)
	}
	if m.Len() != 0 {
		t.Errorf("a nil Want kept %d classes", m.Len())
	}
	_, info, _ = Read(strings.NewReader("# compiler: ProGuard\na.B -> a:\n"), nil)
	if info.Compiler != "ProGuard" {
		t.Errorf("compiler without version = %q", info.Compiler)
	}
}

func TestReadRefuses(t *testing.T) {
	for name, text := range map[string]string{
		"empty":      "",
		"comments":   "# compiler: R8\n# nothing else\n",
		"a log":      "[5.24.7.37] [main ] 2024-10-23 13:02:28.702 GMT+03:00 I ApplicationContext: onCreate()\n",
		"long line":  "a.B -> a:\n    " + strings.Repeat("x", MaxLine+1) + "\n",
		"stray text": "a.B -> a:\nnot a class line\n",
	} {
		_, _, err := Read(strings.NewReader(text), nil)
		if err == nil {
			t.Errorf("%s: read as a mapping", name)
		}
		if (name == "empty" || name == "comments") && !errors.Is(err, ErrNotMapping) {
			t.Errorf("%s: err = %v, want ErrNotMapping", name, err)
		}
	}
}

func TestReadKeepsOnlyWhatIsWanted(t *testing.T) {
	m := read(t, mappingR8, wantFor([]string{"at x3.g7.u(SourceFile:3)"}))
	if _, ok := m.Class("x3.g7"); !ok {
		t.Fatal("x3.g7 was asked for and not kept")
	}
	if _, ok := m.Class("x3.p"); ok || m.Len() != 1 {
		t.Errorf("kept %d classes, want only x3.g7", m.Len())
	}
	c, _ := m.Class("x3.g7")
	if c.File != "UpdateApkJob.kt" || len(c.Methods) != 10 {
		t.Errorf("x3.g7 = file %q, %d methods; want UpdateApkJob.kt and 10 (fields skipped)", c.File, len(c.Methods))
	}
}

func TestText(t *testing.T) {
	lines := []struct{ in, want string }{
		// a ranged frame, the line offset within the range
		{"\tat x3.g7.u(SourceFile:3)", "\tat org.signal.jobs.UpdateApkJob.onRun(UpdateApkJob.kt:41)"},
		// an inlined call: innermost first, the frames it was folded into after
		{"\tat x3.g7.u(SourceFile:6)", "\tat org.signal.jobs.UpdateApkJob.checkHash(UpdateApkJob.kt:88) ← inlined into org.signal.jobs.UpdateApkJob.onRun(UpdateApkJob.kt:47)"},
		// a method of another class inlined here
		{"at x3.g7.u(SourceFile:7)", "at org.signal.core.Util.verify(Util.java:30) ← inlined into org.signal.jobs.UpdateApkJob.onRun(UpdateApkJob.kt:49)"},
		// a frame without a line: overloads of one name collapse to it
		{"at x3.g7.c(Unknown Source)", "at org.signal.jobs.UpdateApkJob.cancel(UpdateApkJob.kt)"},
		// two names behind one letter and no line to choose: both
		{"at x3.g7.d(SourceFile)", "at org.signal.jobs.UpdateApkJob.stop|halt(UpdateApkJob.kt)"},
		// a line no range holds falls back to the names
		{"at x3.p.a(SourceFile:9)", "at org.signal.jobs.BaseJob.run(BaseJob.java:9)"},
		// a method the mapping does not list keeps its name
		{"at x3.p.zz(SourceFile:1)", "at org.signal.jobs.BaseJob.zz(BaseJob.java:1)"},
		{"at y.p$a.a(SourceFile:1)", "at org.signal.net.Socket$Reader.read(Socket.java:9)"},
		{"at x3.p.a(Native Method)", "at org.signal.jobs.BaseJob.run(Native Method)"},
		// exception class names in messages
		{"x3.a: download failed", "org.signal.UpdateException: download failed"},
		{"Caused by: x3.a: hash", "Caused by: org.signal.UpdateException: hash"},
		// ART's monitor-contention line: a class and a method, no frame
		{"at okhttp3.Response b5.t.intercept(okhttp3.Interceptor$Chain)(OAuthRefreshingTokensInterceptor.java:20)", "at okhttp3.Response org.signal.net.AuthInterceptor.intercept(okhttp3.Interceptor$Chain)(OAuthRefreshingTokensInterceptor.java:20)"},
		// left alone: unknown classes, library frames, versions, a kept class,
		// a name inside a longer token
		{"\tat java.lang.Thread.run(Thread.java:1012)", "\tat java.lang.Thread.run(Thread.java:1012)"},
		{"[5.24.7.37] up to x3.b", "[5.24.7.37] up to x3.b"},
		{"org.signal.Kept.keep()", "org.signal.Kept.keep()"},
		{"file-x3.a.txt and ms-x3.a", "file-x3.a.txt and ms-x3.a"},
		{"no names at all", "no names at all"},
	}
	var all []string
	for _, l := range lines {
		all = append(all, l.in)
	}
	m := read(t, mappingR8, wantFor(all))
	for _, l := range lines {
		if got := m.Text(l.in); got != l.want {
			t.Errorf("Text(%q)\n got %q\nwant %q", l.in, got, l.want)
		}
	}
}

func TestTextMixesFramesAndNames(t *testing.T) {
	in := "x3.a: boom at x3.p.a(SourceFile:2) via b5.t"
	m := read(t, mappingR8, wantFor([]string{in}))
	want := "org.signal.UpdateException: boom at org.signal.jobs.BaseJob.run(BaseJob.java:21) via org.signal.net.AuthInterceptor"
	if got := m.Text(in); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestTag(t *testing.T) {
	m := read(t, mappingR8, wantFor(nil, "g7", "p", "a", "zz", "Kept", "p$a"))
	cases := []struct {
		tag  string
		seen map[string]bool
		want string
		ok   bool
	}{
		{"g7", nil, "UpdateApkJob", true},
		// "p" is BaseJob in one package and Socket in another: the log's
		// frames settle it, or nothing does
		{"p", nil, "", false},
		{"p", map[string]bool{"x3.p": true}, "BaseJob", true},
		{"p", map[string]bool{"y.p": true}, "Socket", true},
		{"p", map[string]bool{"x3.p": true, "y.p": true}, "", false},
		{"p", map[string]bool{"zz.p": true}, "", false},
		{"zz", nil, "", false},
		{"Kept", nil, "", false}, // a kept class reads as it is
		{"p$a", nil, "Reader", true},
	}
	if !m.Shared("p") || m.Shared("g7") || m.Shared("zz") {
		t.Error("Shared: p is two classes, g7 one, zz none")
	}
	for _, c := range cases {
		got, ok := m.Tag(c.tag, c.seen)
		if got != c.want || ok != c.ok {
			t.Errorf("Tag(%q, %v) = %q, %v; want %q, %v", c.tag, c.seen, got, ok, c.want, c.ok)
		}
	}
}

func TestProGuardRanges(t *testing.T) {
	// ProGuard's own format: the range is the source's, unchanged
	const pg = "com.example.Main -> a:\n    10:20:void main(java.lang.String[]) -> a\n"
	m := read(t, pg, wantFor([]string{"at a.a(SourceFile:14)"}))
	if got := m.Text("at a.a(SourceFile:14)"); got != "at com.example.Main.main(Main.java:14)" {
		t.Errorf("got %q", got)
	}
}

func TestParseMethodShapes(t *testing.T) {
	good := map[string]Method{
		"1:5:void run(int):20:24 -> a":                    {Obf: "a", Name: "run", ObfStart: 1, ObfEnd: 5, OrigStart: 20, OrigEnd: 24},
		"6:6:void org.signal.Util.check():40 -> a":        {Obf: "a", Name: "org.signal.Util.check", ObfStart: 6, ObfEnd: 6, OrigStart: 40},
		"void close() -> b":                               {Obf: "b", Name: "close"},
		"java.util.List items(int,java.lang.String) -> c": {Obf: "c", Name: "items"},
	}
	for in, want := range good {
		got, ok := parseMethod(in)
		if !ok || got != want {
			t.Errorf("parseMethod(%q) = %+v, %v; want %+v", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"int count -> a",                         // a field
		"void run() -> a b",                      // a space in the new name
		"1:void run() -> a",                      // half a range
		"void run():x -> a",                      // a range that is not a number
		"void run():1:2:3 -> a",                  // three numbers
		"void run():1:x -> a",                    // an end that is not a number
		"void run()junk -> a",                    // text after the parenthesis
		"run() -> a",                             // no return type
		"void run( -> a",                         // no closing parenthesis
		"void run() a",                           // no arrow
		"99999999999999999999:1:void run() -> a", // a range past int
	} {
		if got, ok := parseMethod(in); ok {
			t.Errorf("parseMethod(%q) = %+v, want refused", in, got)
		}
	}
}

func TestOrigLine(t *testing.T) {
	cases := []struct {
		m    Method
		l    int
		want int
	}{
		{Method{ObfStart: 1, ObfEnd: 5}, 3, 3},
		{Method{ObfStart: 1, ObfEnd: 5, OrigStart: 40}, 3, 40},
		{Method{ObfStart: 1, ObfEnd: 5, OrigStart: 40, OrigEnd: 44}, 3, 42},
		{Method{ObfStart: 1, ObfEnd: 5, OrigStart: 40, OrigEnd: 41}, 3, 40}, // sizes differ: the start
	}
	for _, c := range cases {
		if got := c.m.origLine(c.l); got != c.want {
			t.Errorf("%+v.origLine(%d) = %d, want %d", c.m, c.l, got, c.want)
		}
	}
}

func TestHelpers(t *testing.T) {
	if got := jsonString(`{"id":"sourceFile","fileName":"Foo.kt"}`, "fileName"); got != "Foo.kt" {
		t.Errorf("jsonString = %q", got)
	}
	for _, in := range []string{`{"id":"x"}`, `{"fileName": 3}`, `{"fileName":"open`} {
		if got := jsonString(in, "fileName"); got != "" {
			t.Errorf("jsonString(%s) = %q, want empty", in, got)
		}
	}
	if f, l := splitSource("Foo.java:12"); f != "Foo.java" || l != 12 {
		t.Errorf("splitSource = %q, %d", f, l)
	}
	if f, l := splitSource("Unknown Source:x"); f != "Unknown Source:x" || l != 0 {
		t.Errorf("splitSource with no number = %q, %d", f, l)
	}
	if got := origSimple("org.signal.Foo$1"); got != "Foo$1" {
		t.Errorf("anonymous class = %q", got)
	}
	if got := origSimple("Foo$"); got != "Foo$" {
		t.Errorf("trailing $ = %q", got)
	}
	if _, _, ok := parseClass("a.B -> :"); ok {
		t.Error("a class with no new name was read")
	}
	if _, _, ok := parseClass("a B -> c:"); ok {
		t.Error("a class name with a space was read")
	}
	if _, _, ok := cutInt("12"); ok {
		t.Error("a number with no colon was cut")
	}
	w := NewWant()
	w.Tag("")
	if len(w.Simple) != 0 {
		t.Error("an empty tag was wanted")
	}
}
