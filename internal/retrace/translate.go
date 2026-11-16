package retrace

import (
	"regexp"
	"strconv"
	"strings"
)

// frameRe is a Java stack frame anywhere in a line: "at x3.g7.u(SourceFile:3)".
// The class may have no package (R8's -repackageclasses ”), and the
// parenthesis holds "File:line", "File", "Unknown Source:2" or "Native
// Method".
var frameRe = regexp.MustCompile(`\bat ([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*)\.([\w$<>-]+)\(([^()]*)\)`)

// nameRe is a dotted Java name: a class ("x3.a", "org.signal.Foo$Bar") or
// a class and a method ("b5.t.intercept"). A version number does not match;
// it starts with a digit.
var nameRe = regexp.MustCompile(`[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)+`)

// NewWant is an empty Want.
func NewWant() *Want {
	return &Want{Classes: map[string]bool{}, Simple: map[string]bool{}}
}

// Line adds the class names one line of text mentions.
func (w *Want) Line(s string) {
	for _, m := range frameRe.FindAllStringSubmatch(s, -1) {
		w.Classes[m[1]] = true
	}
	for _, loc := range nameRe.FindAllStringIndex(s, -1) {
		if !tokenStart(s, loc[0]) {
			continue
		}
		tok := s[loc[0]:loc[1]]
		w.Classes[tok] = true
		w.Classes[tok[:strings.LastIndexByte(tok, '.')]] = true
	}
}

// Tag adds a tag's letters.
func (w *Want) Tag(tag string) {
	if tag != "" {
		w.Simple[tag] = true
	}
}

// tokenStart reports whether a name match at i starts a token: a match
// inside "foo-a.b" or after a dot is part of something longer.
func tokenStart(s string, i int) bool {
	if i == 0 {
		return true
	}
	c := s[i-1]
	return !(c == '.' || c == '$' || c == '_' || c == '-' || c == '/' ||
		c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}

// Text translates one line: every stack frame the mapping knows becomes the
// frame in the source, and every other class name it knows becomes the
// original name. It returns s itself when nothing changed.
func (m *Mapping) Text(s string) string {
	frames := frameRe.FindAllStringSubmatchIndex(s, -1)
	var b strings.Builder
	last := 0
	changed := false
	for _, f := range frames {
		gap := s[last:f[0]]
		if t := m.names(gap); t != gap {
			changed = true
			gap = t
		}
		frame := s[f[0]:f[1]]
		if t, ok := m.frame(s[f[2]:f[3]], s[f[4]:f[5]], s[f[6]:f[7]]); ok {
			changed = true
			frame = t
		}
		b.WriteString(gap)
		b.WriteString(frame)
		last = f[1]
	}
	rest := s[last:]
	if t := m.names(rest); t != rest {
		changed = true
		rest = t
	}
	if !changed {
		return s
	}
	b.WriteString(rest)
	return b.String()
}

// names replaces the class names in text that holds no frame.
func (m *Mapping) names(s string) string {
	locs := nameRe.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	changed := false
	for _, loc := range locs {
		if !tokenStart(s, loc[0]) {
			continue
		}
		tok := s[loc[0]:loc[1]]
		t, ok := m.name(tok)
		if !ok {
			continue
		}
		b.WriteString(s[last:loc[0]])
		b.WriteString(t)
		last = loc[1]
		changed = true
	}
	if !changed {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// name translates one dotted token: a class, or a class and a method.
func (m *Mapping) name(tok string) (string, bool) {
	if c, ok := m.classes[tok]; ok {
		return c.Orig, c.Orig != tok
	}
	dot := strings.LastIndexByte(tok, '.')
	c, ok := m.classes[tok[:dot]]
	if !ok {
		return "", false
	}
	meth := tok[dot+1:]
	cls, name := c.Orig, meth
	if names := uniqueNames(c.methodsNamed(meth)); len(names) == 1 {
		cls, name = splitQualified(names[0], c.Orig)
	}
	out := cls + "." + name
	return out, out != tok
}

// frame retraces "at cls.meth(src)"; false when the mapping does not know
// the class.
func (m *Mapping) frame(cls, meth, src string) (string, bool) {
	c, ok := m.classes[cls]
	if !ok {
		return "", false
	}
	file, line := splitSource(src)
	cands := c.methodsNamed(meth)

	type out struct {
		cls, name string
		line      int
	}
	var chain []out
	if line > 0 {
		for _, g := range c.groupAt(meth, line) {
			oc, on := splitQualified(g.Name, c.Orig)
			chain = append(chain, out{oc, on, g.origLine(line)})
		}
	}
	if chain == nil {
		pool := cands
		var unranged []Method
		for _, k := range cands {
			if k.ObfEnd == 0 {
				unranged = append(unranged, k)
			}
		}
		if len(unranged) > 0 {
			pool = unranged
		}
		oc, on := c.Orig, meth
		if names := uniqueNames(pool); len(names) == 1 {
			oc, on = splitQualified(names[0], c.Orig)
		} else if len(names) > 1 {
			// overloads that share an obfuscated name and say nothing
			// about lines: every candidate, as retrace prints them
			for i := range names {
				_, names[i] = splitQualified(names[i], c.Orig)
			}
			on = strings.Join(names, "|")
		}
		chain = []out{{oc, on, line}}
	}

	var b strings.Builder
	for i, f := range chain {
		if i == 0 {
			b.WriteString("at ")
		} else {
			// an inlined call: the frames R8 folded into one, outward,
			// kept on the line so the log keeps its line numbers
			b.WriteString(" ← inlined into ")
		}
		b.WriteString(f.cls)
		b.WriteByte('.')
		b.WriteString(f.name)
		b.WriteByte('(')
		b.WriteString(m.sourceFile(f.cls, c, file))
		if f.line > 0 {
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(f.line))
		}
		b.WriteByte(')')
	}
	t := b.String()
	return t, t != "at "+cls+"."+meth+"("+src+")"
}

// methodsNamed is the class's methods R8 renamed to obf.
func (c *Class) methodsNamed(obf string) []Method {
	var out []Method
	for _, k := range c.Methods {
		if k.Obf == obf {
			out = append(out, k)
		}
	}
	return out
}

// groupAt is the inline group whose obfuscated range holds line: the run
// of methods named obf that share the first matching range, innermost
// first. Empty when no range holds it.
func (c *Class) groupAt(obf string, line int) []Method {
	var out []Method
	for _, k := range c.Methods {
		if k.Obf != obf || k.ObfEnd == 0 || line < k.ObfStart || line > k.ObfEnd {
			if out != nil && k.Obf == obf {
				break // the group has ended
			}
			continue
		}
		if out != nil && (k.ObfStart != out[0].ObfStart || k.ObfEnd != out[0].ObfEnd) {
			break
		}
		out = append(out, k)
	}
	return out
}

// origLine is the original line for obfuscated line l.
func (k Method) origLine(l int) int {
	switch {
	case k.OrigStart == 0:
		return l // ProGuard: the range is the source's own
	case k.OrigEnd == 0:
		return k.OrigStart
	case k.OrigEnd-k.OrigStart == k.ObfEnd-k.ObfStart:
		return k.OrigStart + l - k.ObfStart
	}
	return k.OrigStart
}

// sourceFile is the file a retraced frame names: the one R8 recorded for
// the class, else the outer class's simple name with the extension the
// frame had (".java" when it had none worth keeping).
func (m *Mapping) sourceFile(cls string, frameClass *Class, file string) string {
	if file == "Native Method" {
		return file
	}
	if cls == frameClass.Orig && frameClass.File != "" {
		return frameClass.File
	}
	for _, c := range m.classes {
		if c.Orig == cls && c.File != "" {
			return c.File
		}
	}
	ext := ".java"
	if i := strings.LastIndexByte(file, '.'); i > 0 && file != "SourceFile" && file != "Unknown Source" {
		ext = file[i:]
	}
	outer := cls[strings.LastIndexByte(cls, '.')+1:]
	if i := strings.IndexByte(outer, '$'); i > 0 {
		outer = outer[:i]
	}
	return outer + ext
}

// splitSource reads "File:12" → ("File", 12); no line is 0.
func splitSource(src string) (string, int) {
	i := strings.LastIndexByte(src, ':')
	if i < 0 {
		return src, 0
	}
	n, err := strconv.Atoi(src[i+1:])
	if err != nil {
		return src, 0
	}
	return src[:i], n
}

// splitQualified splits a method name R8 qualified with the class it was
// inlined from; an unqualified one belongs to def.
func splitQualified(name, def string) (cls, meth string) {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return def, name
	}
	return name[:i], name[i+1:]
}

// uniqueNames is the distinct original names of ms, in mapping order.
func uniqueNames(ms []Method) []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range ms {
		if !seen[k.Name] {
			seen[k.Name] = true
			out = append(out, k.Name)
		}
	}
	return out
}

// Shared reports whether the build gave several classes these letters as
// their simple name, so a tag that reads so needs its line's own stack to
// say which.
func (m *Mapping) Shared(tag string) bool { return len(m.bySimple[tag]) > 1 }

// Tag names the class a tag's letters stand for: an Android class logs
// under its simple name, so an obfuscated build's tags read "g7". seen is
// the full obfuscated class names the log's own text mentions; it settles
// which class is meant when the build reuses the letters in several
// packages: pass the classes one entry's own lines mention, or nil to name
// the letters only when every class that has them shares one name. False
// when the mapping does not know the letters, cannot tell which class they
// are, or names the tag as it already reads.
func (m *Mapping) Tag(tag string, seen map[string]bool) (string, bool) {
	cands := m.bySimple[tag]
	if len(cands) > 1 && seen != nil {
		var hit []*Class
		for _, c := range cands {
			if seen[c.Obf] {
				hit = append(hit, c)
			}
		}
		if len(hit) > 0 {
			cands = hit
		}
	}
	name := ""
	for _, c := range cands {
		n := origSimple(c.Orig)
		if name != "" && n != name {
			return "", false // two classes, two names
		}
		name = n
	}
	if name == "" || name == tag {
		return "", false
	}
	return name, true
}

// origSimple is what Class.getSimpleName() gives for an original class
// name: "org.signal.Foo$Bar" → "Bar"; an anonymous class keeps its outer
// name, "Foo$1".
func origSimple(full string) string {
	s := full[strings.LastIndexByte(full, '.')+1:]
	if i := strings.LastIndexByte(s, '$'); i >= 0 && i+1 < len(s) {
		inner := s[i+1:]
		if inner[0] < '0' || inner[0] > '9' {
			return inner
		}
	}
	return s
}
